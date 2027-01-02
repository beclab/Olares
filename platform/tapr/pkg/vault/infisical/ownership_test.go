package infisical

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	testOrg      = "00000000-0000-0000-0000-0000000000a1"
	testOtherOrg = "00000000-0000-0000-0000-0000000000a2"

	testAlice = "00000000-0000-0000-0000-0000000000b1"
	testBob   = "00000000-0000-0000-0000-0000000000b2"
	testGhost = "00000000-0000-0000-0000-0000000000b3"

	testUID      = "00000000-0000-0000-0000-0000000000c1"
	testOtherUID = "00000000-0000-0000-0000-0000000000c2"
)

// The subset of the Infisical schema that ownership reads and writes.
const testSchema = `
CREATE TABLE users (id uuid PRIMARY KEY, username text UNIQUE NOT NULL, email text,
  "isGhost" boolean NOT NULL DEFAULT false, "createdAt" timestamptz NOT NULL);
CREATE TABLE user_encryption_keys ("userId" uuid NOT NULL REFERENCES users(id));
CREATE TABLE auth_token_sessions ("userId" uuid NOT NULL REFERENCES users(id));
CREATE TABLE org_memberships ("userId" uuid REFERENCES users(id), "orgId" uuid NOT NULL);
CREATE TABLE projects (id varchar(36) PRIMARY KEY, "orgId" uuid NOT NULL, name text);
CREATE TABLE project_environments (id uuid PRIMARY KEY, "projectId" varchar(255) REFERENCES projects(id) ON DELETE CASCADE);
CREATE TABLE secret_folders (id uuid PRIMARY KEY, "envId" uuid REFERENCES project_environments(id) ON DELETE CASCADE);
CREATE TABLE secrets (id uuid PRIMARY KEY, version int NOT NULL, "folderId" uuid REFERENCES secret_folders(id) ON DELETE CASCADE);
CREATE TABLE secret_versions ("secretId" uuid NOT NULL, version int NOT NULL, "folderId" uuid NOT NULL,
  id uuid PRIMARY KEY DEFAULT gen_random_uuid());
CREATE TABLE secret_snapshots ("folderId" uuid NOT NULL, id uuid PRIMARY KEY DEFAULT gen_random_uuid());
CREATE TABLE secret_snapshot_secrets ("secretVersionId" uuid REFERENCES secret_versions(id) ON DELETE CASCADE,
  "snapshotId" uuid REFERENCES secret_snapshots(id) ON DELETE CASCADE);
CREATE INDEX ON secret_snapshot_secrets("snapshotId");
CREATE TABLE project_memberships ("userId" uuid NOT NULL REFERENCES users(id),
  "projectId" varchar(255) NOT NULL REFERENCES projects(id) ON DELETE CASCADE);
INSERT INTO users VALUES
  ('` + testAlice + `', 'alice', 'alice@example.com', false, now() - interval '1 year'),
  ('` + testBob + `', 'bob', 'bob@example.com', false, now() - interval '1 year'),
  ('` + testGhost + `', 'ghost', null, true, now() - interval '1 year');
INSERT INTO org_memberships VALUES
  ('` + testAlice + `', '` + testOrg + `'), ('` + testBob + `', '` + testOrg + `'), ('` + testGhost + `', '` + testOrg + `');
`

// Every table lives in pg_temp on a single connection, so the test neither
// sees nor changes anything else in the database it is pointed at.
func ownershipDB(t *testing.T) *PostgresClient {
	t.Helper()
	dsn := os.Getenv("TAPR_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TAPR_TEST_POSTGRES_DSN is not set")
	}
	c, err := NewClient(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.DB.DB.SetMaxOpenConns(1)
	mustExec(t, c, "SET search_path TO pg_temp")
	mustExec(t, c, testSchema)
	if err := c.InitOwnership(context.Background()); err != nil {
		t.Fatal(err)
	}
	previous := Org
	Org = testOrg
	t.Cleanup(func() { Org = previous })
	return c
}

func mustExec(t *testing.T, c *PostgresClient, query string, args ...any) {
	t.Helper()
	if _, err := c.DB.DB.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func addWorkspace(t *testing.T, c *PostgresClient, id, org string, members ...string) {
	t.Helper()
	mustExec(t, c, `INSERT INTO projects(id,"orgId") VALUES ($1,$2)`, id, org)
	for _, m := range members {
		mustExec(t, c, `INSERT INTO project_memberships VALUES ($1,$2)`, m, id)
	}
}

func enroll(c *PostgresClient, uid, name, email, account string) error {
	return c.Enroll(context.Background(), uid, name, email, account)
}

func TestEnrollReusesOlderAccount(t *testing.T) {
	c := ownershipDB(t)
	for range 2 {
		if err := enroll(c, testUID, "alice", "alice@example.com", testAlice); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEnrollRejectsMismatch(t *testing.T) {
	for name, tc := range map[string]struct {
		org, uid, name, email, account string
	}{
		"username":     {testOrg, testUID, "bob", "alice@example.com", testAlice},
		"email":        {testOrg, testUID, "alice", "bob@example.com", testAlice},
		"account":      {testOrg, testUID, "alice", "alice@example.com", testBob},
		"organization": {testOtherOrg, testUID, "alice", "alice@example.com", testAlice},
		"empty uid":    {testOrg, "", "alice", "alice@example.com", testAlice},
	} {
		t.Run(name, func(t *testing.T) {
			c := ownershipDB(t)
			Org = tc.org
			if err := enroll(c, tc.uid, tc.name, tc.email, tc.account); !errors.Is(err, ErrOwnership) {
				t.Fatalf("got %v, want ErrOwnership", err)
			}
		})
	}
}

func TestEnrollRejectsUnavailableAccount(t *testing.T) {
	for name, tc := range map[string]struct {
		owner    string
		deleting bool
	}{
		"owned by another uid": {testOtherUID, false},
		"being deleted":        {testUID, true},
	} {
		t.Run(name, func(t *testing.T) {
			c := ownershipDB(t)
			mustExec(t, c, `INSERT INTO olares_vault_owners(tenant,account,organization,deleting) VALUES ($1,$2,$3,$4)`,
				tc.owner, testAlice, testOrg, tc.deleting)
			if err := enroll(c, testUID, "alice", "alice@example.com", testAlice); !errors.Is(err, ErrOwnership) {
				t.Fatalf("got %v, want ErrOwnership", err)
			}
		})
	}
}

func TestRemovalIncludesUnrecordedWorkspaces(t *testing.T) {
	c := ownershipDB(t)
	ctx := context.Background()
	mustExec(t, c, `INSERT INTO olares_vault_owners(tenant,account,organization) VALUES ($1,$2,$3)`, testUID, testAlice, testOrg)
	addWorkspace(t, c, "legacy", testOrg, testAlice, testGhost)
	addWorkspace(t, c, "recorded", testOrg, testAlice, testGhost)
	addWorkspace(t, c, "shared", testOrg, testAlice, testBob, testGhost)
	addWorkspace(t, c, "settings-alice", testOrg, testBob, testGhost)
	addWorkspace(t, c, "other-org", testOtherOrg, testAlice)
	if err := c.RecordWorkspace(testAlice, "recorded"); err != nil {
		t.Fatal(err)
	}

	r, err := c.StartRemoval(ctx, testUID, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"legacy", "recorded"}; !slices.Equal(r.Workspaces, want) {
		t.Fatalf("got %v, want %v", r.Workspaces, want)
	}

	// A retry after a partial failure only sees what is left.
	mustExec(t, c, `DELETE FROM projects WHERE id='legacy'`)
	if r, err = c.StartRemoval(ctx, testUID, false); err != nil {
		t.Fatal(err)
	}
	if want := []string{"recorded"}; !slices.Equal(r.Workspaces, want) {
		t.Fatalf("got %v, want %v", r.Workspaces, want)
	}
}

func own(t *testing.T, c *PostgresClient, uid, account string) {
	t.Helper()
	mustExec(t, c, `INSERT INTO olares_vault_owners(tenant,account,organization) VALUES ($1,$2,$3)`, uid, account, testOrg)
}

func TestMarkedAccountGivesUpItsName(t *testing.T) {
	c := ownershipDB(t)
	ctx := context.Background()
	own(t, c, testUID, testAlice)

	if _, err := c.StartRemoval(ctx, testUID, true); err == nil {
		t.Fatal("an unmarked account must not be removable without a deletion event")
	}
	if err := c.MarkOwner(ctx, testUID, "bob", false); !errors.Is(err, ErrOwnership) {
		t.Fatalf("got %v, want ErrOwnership for another name", err)
	}
	if err := c.MarkOwner(ctx, testUID, "alice", false); err != nil {
		t.Fatal(err)
	}
	first := owner(t, c, testUID)
	if first.MarkedAt == nil || first.Name != "alice" || first.Email != "alice@example.com" {
		t.Fatalf("unexpected owner %+v", first)
	}

	// The same name comes back with another UID. Marking again must keep the
	// original time and free the name.
	for range 2 {
		if err := c.MarkOwner(ctx, testUID, "alice", true); err != nil {
			t.Fatal(err)
		}
	}
	again := owner(t, c, testUID)
	if !again.MarkedAt.Equal(*first.MarkedAt) || again.Name != "alice" || again.Email != "alice@example.com" {
		t.Fatalf("unexpected owner %+v", again)
	}
	mustExec(t, c, `INSERT INTO users VALUES ($1,'alice','alice@example.com',false,now())`, testOtherUID)

	r, err := c.StartRemoval(ctx, testUID, true)
	if err != nil {
		t.Fatal(err)
	}
	if r.Account != testAlice || r.Email != "retired-"+testUID+"@invalid" {
		t.Fatalf("unexpected removal %+v", r)
	}
}

func TestUnmarkRestoresName(t *testing.T) {
	c := ownershipDB(t)
	ctx := context.Background()
	own(t, c, testUID, testAlice)
	if err := c.MarkOwner(ctx, testUID, "alice", true); err != nil {
		t.Fatal(err)
	}
	if err := c.UnmarkOwner(ctx, testUID, "alice"); err != nil {
		t.Fatal(err)
	}
	if o := owner(t, c, testUID); o.MarkedAt != nil {
		t.Fatalf("still marked: %+v", o)
	}
	if err := enroll(c, testUID, "alice", "alice@example.com", testAlice); err != nil {
		t.Fatal(err)
	}
}

func owner(t *testing.T, c *PostgresClient, uid string) VaultOwner {
	t.Helper()
	owners, err := c.ListOwners(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range owners {
		if o.UID == uid {
			return o
		}
	}
	t.Fatalf("owner %s is not listed", uid)
	return VaultOwner{}
}

func TestPurgeHistory(t *testing.T) {
	c := ownershipDB(t)
	ctx := context.Background()
	own(t, c, testUID, testAlice)
	own(t, c, testOtherUID, testBob)
	folders := map[string]string{}
	for project, name := range map[string]string{"s-alice": "settings-alice", "i-alice": "integration-alice", "i-bob": "integration-bob"} {
		member := testAlice
		if project == "i-bob" {
			member = testBob
		}
		addWorkspace(t, c, project, testOrg, member, testGhost)
		env, folder := uuid.NewString(), uuid.NewString()
		mustExec(t, c, `UPDATE projects SET name=$2 WHERE id=$1`, project, name)
		mustExec(t, c, `INSERT INTO project_environments VALUES ($1,$2)`, env, project)
		mustExec(t, c, `INSERT INTO secret_folders VALUES ($1,$2)`, folder, env)
		kept := uuid.NewString()
		mustExec(t, c, `INSERT INTO secrets VALUES ($1,2,$2)`, kept, folder)
		mustExec(t, c, `INSERT INTO secret_versions VALUES ($1,1,$3),($1,2,$3),($2,1,$3)`, kept, uuid.NewString(), folder)
		mustExec(t, c, `INSERT INTO secret_snapshots VALUES ($1)`, folder)
		folders[project] = folder
	}
	count := func(project string) (versions, snapshots int) {
		t.Helper()
		if err := c.DB.GetContext(ctx, &versions, `SELECT count(*) FROM secret_versions WHERE "folderId"=$1`, folders[project]); err != nil {
			t.Fatal(err)
		}
		if err := c.DB.GetContext(ctx, &snapshots, `SELECT count(*) FROM secret_snapshots WHERE "folderId"=$1`, folders[project]); err != nil {
			t.Fatal(err)
		}
		return
	}

	for workspace, want := range map[string]struct {
		project string
		purged  int64
		left    int
	}{"integration": {"i-alice", 2, 1}, "settings": {"s-alice", 1, 2}} {
		if n, err := c.PurgeHistory(ctx, testUID, workspace); err != nil || n != want.purged {
			t.Fatalf("%s: purged %d, %v", workspace, n, err)
		}
		if versions, snapshots := count(want.project); versions != want.left || snapshots != 0 {
			t.Fatalf("%s: %d versions and %d snapshots left", workspace, versions, snapshots)
		}
	}
	if versions, snapshots := count("i-bob"); versions != 3 || snapshots != 1 {
		t.Fatal("another user's history was touched")
	}
	if err := c.PurgeWorkspace(ctx, "i-bob"); err != nil {
		t.Fatal(err)
	}
	if versions, snapshots := count("i-bob"); versions != 0 || snapshots != 0 {
		t.Fatal("history of a removed workspace is left behind")
	}
}

// Every version is looked up in the snapshots, where Infisical has no index.
func TestPurgeOfALongHistory(t *testing.T) {
	c := ownershipDB(t)
	own(t, c, testUID, testAlice)
	addWorkspace(t, c, "long", testOrg, testAlice)
	env, folder, other := uuid.NewString(), uuid.NewString(), uuid.NewString()
	mustExec(t, c, `INSERT INTO project_environments VALUES ($1,'long')`, env)
	mustExec(t, c, `INSERT INTO secret_folders VALUES ($1,$3),($2,$3)`, folder, other, env)
	mustExec(t, c, `INSERT INTO secret_versions SELECT gen_random_uuid(),1,$1 FROM generate_series(1,20000)`, folder)
	mustExec(t, c, `INSERT INTO secret_snapshots VALUES ($1)`, uuid.NewString())
	mustExec(t, c, `INSERT INTO secret_snapshot_secrets SELECT v.id,s.id FROM secret_versions v, secret_snapshots s, generate_series(1,10)`)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.PurgeWorkspace(ctx, "long"); err != nil {
		t.Fatal(err)
	}
}
