package infisical

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Keep ownership outside the upstream schema. Deleting the live KubeSphere
// object must not discard the only proof of which backend IDs may be removed.
func (c *PostgresClient) InitOwnership(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := c.DB.DB.ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS olares_vault_owners (
    tenant uuid PRIMARY KEY, account uuid UNIQUE NOT NULL, organization uuid NOT NULL,
    deleting boolean NOT NULL DEFAULT false, deleted boolean NOT NULL DEFAULT false
 );
 CREATE TABLE IF NOT EXISTS olares_vault_workspaces (
    workspace text PRIMARY KEY, account uuid NOT NULL REFERENCES olares_vault_owners(account)
 );
 ALTER TABLE olares_vault_owners ADD COLUMN IF NOT EXISTS marked_at timestamptz,
    ADD COLUMN IF NOT EXISTS former_username text, ADD COLUMN IF NOT EXISTS former_email text`)
	return err
}

func (c *PostgresClient) EnsureOwner(ctx context.Context, uid, name, email string) error {
	account, err := c.GetUser(ctx, email)
	if err != nil {
		return err
	}
	if account == nil {
		return InsertKsUserToPostgres(ctx, c, uid, name, email, Password)
	}
	return c.Enroll(ctx, uid, name, email, account.UserID)
}

func (c *PostgresClient) saveOwner(ctx context.Context, uid string, user *UserPG, key *UserEncryptionKeysPG) error {
	tx, err := c.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id, err := insertRow(ctx, tx, "users", user, func(u *UserPG, id string) *UserPG { u.ID = &id; return u })
	if err != nil {
		return err
	}
	key.UserID = id
	if _, err = insertRow(ctx, tx, "user_encryption_keys", key, func(k *UserEncryptionKeysPG, id string) *UserEncryptionKeysPG { k.ID = &id; return k }); err != nil {
		return err
	}
	membership := &OrgMembershipsPG{OrgId: Org, UserId: id, Role: "admin", Status: "accepted"}
	if _, err = insertRow(ctx, tx, "org_memberships", membership, func(m *OrgMembershipsPG, id string) *OrgMembershipsPG { m.ID = &id; return m }); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO olares_vault_owners(tenant,account,organization) VALUES ($1,$2,$3)", uid, id, Org); err != nil {
		return err
	}
	return tx.Commit()
}

var ErrOwnership = errors.New("vault ownership mismatch")

// Existing installations have no UID record, so a live, authenticated tenant
// enrolls the account matching its name and email. Before 1.12.9 deleting a user
// left its account behind, so the account may be older than the tenant: a user
// recreated under the same name takes over what the previous one stored.
// A deletion callback can never establish ownership.
func (c *PostgresClient) Enroll(ctx context.Context, uid, name, email, account string) error {
	if uid == "" || name == "" || email == "" || account == "" {
		return ErrOwnership
	}
	_, err := c.DB.DB.ExecContext(ctx, `INSERT INTO olares_vault_owners (tenant,account,organization)
 SELECT $1,u.id,m."orgId" FROM users u JOIN org_memberships m ON u.id=m."userId"
 WHERE u.username=$2 AND u.email=$3 AND m."orgId"=$4 AND u.id=$5 AND NOT EXISTS (SELECT 1 FROM olares_vault_owners WHERE tenant=$1)
 ON CONFLICT DO NOTHING`, uid, name, email, Org, account)
	if err != nil {
		return err
	}
	var valid bool
	err = c.DB.GetContext(ctx, &valid, `SELECT EXISTS(SELECT 1 FROM olares_vault_owners o JOIN users u ON u.id=o.account
 WHERE o.tenant=$1 AND u.username=$2 AND u.email=$3 AND o.organization=$4 AND o.account=$5 AND NOT o.deleting)`, uid, name, email, Org, account)
	if err != nil {
		return err
	}
	if !valid {
		return ErrOwnership
	}
	return nil
}

// Remember only backend IDs returned by the authenticated create operation.
// Never derive a destructive target from a workspace suffix.
func (c *PostgresClient) RecordWorkspace(account, workspace string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if account == "" || workspace == "" {
		return ErrOwnership
	}
	result, err := c.DB.DB.ExecContext(ctx, `INSERT INTO olares_vault_workspaces(account,workspace)
 SELECT account,$2 FROM olares_vault_owners WHERE account=$1 AND NOT deleting FOR UPDATE
 ON CONFLICT(workspace) DO UPDATE SET account=EXCLUDED.account WHERE olares_vault_workspaces.account=EXCLUDED.account`, account, workspace)
	return exactlyOne(result, err)
}

func exactlyOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return ErrOwnership
	}
	return nil
}

type Removal struct {
	Account    string
	Email      string
	Done       bool
	Workspaces []string
}

// Mark the account before making external calls. A failed operation can be
// replayed with the same UID, but cannot be redirected to a replacement user.
// The UID alone selects the account, whose name may have been given up.
func (c *PostgresClient) StartRemoval(ctx context.Context, uid string, onlyMarked bool) (Removal, error) {
	var r Removal
	err := c.DB.QueryRowContext(ctx, `UPDATE olares_vault_owners o SET deleting=true
 WHERE tenant=$1 AND organization=$2 AND (deleted OR (
 (NOT $3 OR o.marked_at IS NOT NULL) AND EXISTS
 (SELECT 1 FROM users u WHERE u.id=o.account
 AND NOT EXISTS(SELECT 1 FROM org_memberships m WHERE m."userId"=u.id AND m."orgId"<>o.organization))))
 RETURNING account,deleted,COALESCE((SELECT u.email FROM users u WHERE u.id=o.account),'')`, uid, Org, onlyMarked).Scan(&r.Account, &r.Done, &r.Email)
	if err != nil || r.Done {
		return r, err
	}
	// Workspaces created before 1.12.9 were never recorded. Membership decides
	// whose they are; one shared with another real user is left alone.
	err = c.DB.SelectContext(ctx, &r.Workspaces, `SELECT workspace FROM olares_vault_workspaces WHERE account=$1
 UNION
 SELECT p.id FROM projects p WHERE p."orgId"=$2
 AND EXISTS (SELECT 1 FROM project_memberships m WHERE m."projectId"=p.id AND m."userId"=$1)
 AND NOT EXISTS (SELECT 1 FROM project_memberships m JOIN users u ON u.id=m."userId"
  WHERE m."projectId"=p.id AND u.id<>$1 AND NOT u."isGhost")
 ORDER BY workspace`, r.Account, Org)
	return r, err
}

func (c *PostgresClient) FinishRemoval(ctx context.Context, uid, account string) error {
	tx, err := c.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = exactlyOne(tx.ExecContext(ctx, `UPDATE olares_vault_owners SET deleted=true
 WHERE tenant=$1 AND account=$2 AND organization=$3 AND deleting AND NOT deleted`, uid, account, Org)); err != nil {
		return err
	}
	for _, q := range []string{
		`DELETE FROM olares_vault_workspaces WHERE account=$1`,
		`DELETE FROM auth_token_sessions WHERE "userId"=$1`,
		`DELETE FROM user_encryption_keys WHERE "userId"=$1`,
	} {
		if _, err = tx.ExecContext(ctx, q, account); err != nil {
			return err
		}
	}
	if err = exactlyOne(tx.ExecContext(ctx, `DELETE FROM org_memberships WHERE "userId"=$1 AND "orgId"=$2`, account, Org)); err != nil {
		return err
	}
	if err = exactlyOne(tx.ExecContext(ctx, "DELETE FROM users WHERE id=$1", account)); err != nil {
		return err
	}
	return tx.Commit()
}

// VaultOwner is one enrolled account, named after the User it was created for even
// if the account has since been renamed.
type VaultOwner struct {
	UID      string     `db:"tenant" json:"uid"`
	Name     string     `db:"name" json:"name"`
	Email    string     `db:"email" json:"email"`
	MarkedAt *time.Time `db:"marked_at" json:"marked_at,omitempty"`
}

func (c *PostgresClient) ListOwners(ctx context.Context) ([]VaultOwner, error) {
	owners := []VaultOwner{}
	err := c.DB.SelectContext(ctx, &owners, `SELECT o.tenant, COALESCE(o.former_username,u.username) AS name,
 COALESCE(o.former_email,u.email,'') AS email, o.marked_at
 FROM olares_vault_owners o JOIN users u ON u.id=o.account
 WHERE NOT o.deleted AND o.organization=$1 ORDER BY name`, Org)
	return owners, err
}

// MarkOwner records when the account was found without a User. With rename it
// also gives up the username and email, so that a User recreated under the same
// name can have an account of its own.
func (c *PostgresClient) MarkOwner(ctx context.Context, uid, name string, rename bool) error {
	tx, err := c.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = exactlyOne(tx.ExecContext(ctx, `UPDATE olares_vault_owners o SET marked_at=COALESCE(o.marked_at,now())
 FROM users u WHERE u.id=o.account AND o.tenant=$1 AND o.organization=$3 AND NOT o.deleted
 AND COALESCE(o.former_username,u.username)=$2`, uid, name, Org)); err != nil {
		return err
	}
	if rename {
		if _, err = tx.ExecContext(ctx, `UPDATE olares_vault_owners o SET former_username=u.username, former_email=u.email
 FROM users u WHERE u.id=o.account AND o.tenant=$1 AND o.former_username IS NULL`, uid); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE users u SET username='retired-'||o.tenant, email='retired-'||o.tenant||'@invalid'
 FROM olares_vault_owners o WHERE o.account=u.id AND o.tenant=$1`, uid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (c *PostgresClient) UnmarkOwner(ctx context.Context, uid, name string) error {
	tx, err := c.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE users u SET username=o.former_username, email=o.former_email
 FROM olares_vault_owners o WHERE o.account=u.id AND o.tenant=$1 AND o.former_username=$2 AND NOT o.deleting`, uid, name); err != nil {
		return err
	}
	if err = exactlyOne(tx.ExecContext(ctx, `UPDATE olares_vault_owners o SET marked_at=NULL, former_username=NULL, former_email=NULL
 FROM users u WHERE u.id=o.account AND o.tenant=$1 AND u.username=$2 AND o.organization=$3 AND NOT o.deleting`, uid, name, Org)); err != nil {
		return err
	}
	return tx.Commit()
}

// Infisical keeps every past value of a secret, also after the secret or its
// workspace is deleted. Nothing links those rows to the workspace but folderId.
func (c *PostgresClient) PurgeWorkspace(ctx context.Context, workspace string) error {
	_, err := c.purge(ctx, `SELECT f.id FROM secret_folders f JOIN project_environments e ON e.id=f."envId" WHERE e."projectId"=$1`,
		`true`, workspace)
	return err
}

// PurgeHistory keeps one version per record in the credential workspace. In
// other workspaces it only drops versions whose secret no longer exists.
func (c *PostgresClient) PurgeHistory(ctx context.Context, uid, workspace string) (int64, error) {
	obsolete := `NOT EXISTS (SELECT 1 FROM secrets s WHERE s.id=v."secretId")`
	if workspace == IntegrationWorkspace {
		obsolete = `NOT EXISTS (SELECT 1 FROM secrets s WHERE s.id=v."secretId" AND s.version=v.version)`
	}
	return c.purge(ctx, `SELECT f.id FROM secret_folders f JOIN project_environments e ON e.id=f."envId"
 JOIN projects p ON p.id=e."projectId" JOIN project_memberships m ON m."projectId"=p.id
 JOIN olares_vault_owners o ON o.account=m."userId" JOIN users u ON u.id=o.account
 WHERE o.tenant=$1 AND p.name=$2||'-'||COALESCE(o.former_username,u.username)`, obsolete, uid, workspace)
}

func (c *PostgresClient) purge(ctx context.Context, folders, obsolete string, args ...any) (int64, error) {
	// Infisical does not index this foreign key. Without an index every deleted
	// version scans the whole table, and a long history never gets purged.
	if _, err := c.DB.DB.ExecContext(ctx, `DO $$ BEGIN
 IF to_regclass('secret_snapshot_secrets') IS NOT NULL THEN
  CREATE INDEX IF NOT EXISTS olares_snapshot_secrets_version ON secret_snapshot_secrets("secretVersionId");
 END IF; END $$`); err != nil {
		return 0, err
	}
	tx, err := c.DB.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM secret_snapshots WHERE "folderId" IN (`+folders+`)`, args...); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM secret_versions v WHERE v."folderId" IN (`+folders+`) AND `+obsolete, args...)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
