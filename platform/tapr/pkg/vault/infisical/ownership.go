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
 )`)
	return err
}

func (c *PostgresClient) EnsureOwner(ctx context.Context, uid, name, email string, created time.Time) error {
	account, err := c.GetUser(ctx, email)
	if err != nil {
		return err
	}
	if account == nil {
		return InsertKsUserToPostgres(ctx, c, uid, name, email, Password)
	}
	return c.Enroll(ctx, uid, name, email, account.UserID, created)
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

// Existing installations have no UID record. Only a live, authenticated
// tenant predating its backend account can enroll the existing exact pair.
// A deletion callback can never establish ownership.
func (c *PostgresClient) Enroll(ctx context.Context, uid, name, email, account string, created time.Time) error {
	if created.IsZero() || uid == "" || name == "" || email == "" || account == "" {
		return ErrOwnership
	}
	_, err := c.DB.DB.ExecContext(ctx, `INSERT INTO olares_vault_owners (tenant,account,organization)
 SELECT $1,u.id,m."orgId" FROM users u JOIN org_memberships m ON u.id=m."userId"
 WHERE u.username=$2 AND u.email=$3 AND u."createdAt">=$4 AND m."orgId"=$5 AND u.id=$6 AND NOT EXISTS (SELECT 1 FROM olares_vault_owners WHERE tenant=$1)
 ON CONFLICT DO NOTHING`, uid, name, email, created, Org, account)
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
	Done       bool
	Workspaces []string
}

// Mark the account before making external calls. A failed operation can be
// replayed with the same UID, but cannot be redirected to a replacement user.
func (c *PostgresClient) StartRemoval(ctx context.Context, uid, name, email string) (Removal, error) {
	var r Removal
	err := c.DB.QueryRowContext(ctx, `UPDATE olares_vault_owners o SET deleting=true
 WHERE tenant=$1 AND organization=$4 AND (deleted OR EXISTS
 (SELECT 1 FROM users u WHERE u.id=o.account AND u.username=$2 AND u.email=$3
 AND NOT EXISTS(SELECT 1 FROM org_memberships m WHERE m."userId"=u.id AND m."orgId"<>o.organization)))
 RETURNING account,deleted`, uid, name, email, Org).Scan(&r.Account, &r.Done)
	if err != nil || r.Done {
		return r, err
	}
	err = c.DB.SelectContext(ctx, &r.Workspaces, "SELECT workspace FROM olares_vault_workspaces WHERE account=$1 ORDER BY workspace", r.Account)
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
