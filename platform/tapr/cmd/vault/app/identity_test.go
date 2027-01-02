package app

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"bytetrade.io/web3os/tapr/pkg/kubesphere"
	"bytetrade.io/web3os/tapr/pkg/vault/infisical"
	"github.com/gofiber/fiber/v2"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

const (
	aliceUID = "00000000-0000-0000-0000-0000000000a1"
	ownerUID = "00000000-0000-0000-0000-0000000000b1"
	otherUID = "00000000-0000-0000-0000-0000000000c1"
)

type cluster struct {
	users            map[string]*kubesphere.User
	getErr, listErr  error
	crdMissing       bool
	marked, unmarked []string
	removed          []bool
}

func user(name, uid, role string) *kubesphere.User {
	u := &kubesphere.User{ObjectMeta: meta.ObjectMeta{Name: name, UID: types.UID(uid), Annotations: map[string]string{}}}
	u.Spec.Email = name + "@example.com"
	if role != "" {
		u.Annotations[kubesphere.UserAnnotationOwnerRole] = role
	}
	return u
}

func newCluster(users ...*kubesphere.User) *cluster {
	c := &cluster{users: map[string]*kubesphere.User{}}
	for _, u := range users {
		c.users[u.Name] = u
	}
	return c
}

func (c *cluster) verifier() verifier {
	notFound := apierrors.NewNotFound(schema.GroupResource{Resource: "users"}, "user")
	kube := fake.NewSimpleClientset()
	for name, u := range c.users {
		ns := "user-space-" + name
		_ = kube.Tracker().Add(&v1.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns, UID: types.UID("ns-" + name),
			Labels: map[string]string{"bytetrade.io/ns-owner": name, "bytetrade.io/ns-type": "user-space"}}, Status: v1.NamespaceStatus{Phase: v1.NamespaceActive}})
		_ = kube.Tracker().Add(&v1.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "entry-" + ns, Namespace: "os-app-access", UID: "pin",
			Annotations: map[string]string{"access.olares.io/namespace-uid": "ns-" + name, "access.olares.io/owner-uid": string(u.UID)}}})
	}
	return verifier{kube: kube,
		user: func(_ context.Context, name string) (*kubesphere.User, error) {
			if c.getErr != nil {
				return nil, c.getErr
			}
			if u := c.users[name]; u != nil && !c.crdMissing {
				return u, nil
			}
			return nil, notFound
		},
		users: func(context.Context) ([]*kubesphere.User, error) {
			if c.crdMissing {
				return nil, notFound
			}
			var all []*kubesphere.User
			for _, u := range c.users {
				all = append(all, u)
			}
			return all, c.listErr
		},
	}
}

func (c *cluster) EnsureOwner(context.Context, string, string, string) error { return nil }
func (c *cluster) StartRemoval(_ context.Context, _ string, onlyMarked bool) (infisical.Removal, error) {
	c.removed = append(c.removed, onlyMarked)
	return infisical.Removal{Done: true}, nil
}
func (c *cluster) FinishRemoval(context.Context, string, string) error { return nil }
func (c *cluster) ListOwners(context.Context) ([]infisical.VaultOwner, error) {
	return []infisical.VaultOwner{}, nil
}
func (c *cluster) MarkOwner(_ context.Context, uid, _ string, replaced bool) error {
	if replaced {
		uid += " replaced"
	}
	c.marked = append(c.marked, uid)
	return nil
}
func (c *cluster) UnmarkOwner(_ context.Context, uid, _ string) error {
	c.unmarked = append(c.unmarked, uid)
	return nil
}
func (c *cluster) PurgeHistory(context.Context, string, string) (int64, error) { return 3, nil }
func (c *cluster) PurgeWorkspace(context.Context, string) error                { return nil }

func (c *cluster) app() *fiber.App {
	verify := c.verifier()
	events := lifecycle{verifier: verify, owners: c}
	app := fiber.New()
	ok := func(c *fiber.Ctx) error { return c.SendString("ok") }
	for path, op := range map[string]string{"/CreateSecret": "create", "/DeleteSecret": "delete", "/UpdateSecret": "update", "/RetrieveSecret": "retrieve", "/ListSecret": "list"} {
		app.Post(path, verify.guard(path, op, ok))
	}
	app.Post("/user/create", verify.guard("/user/create", "user-create", ok))
	app.Post("/user/delete", verify.guard("/user/delete", "user-delete", events.remove(ok)))
	app.Post("/owners/list", verify.guard("/owners/list", ownersList, events.list))
	app.Post("/owners/mark", verify.guard("/owners/mark", ownerMark, events.mark))
	app.Post("/owners/unmark", verify.guard("/owners/unmark", ownerUnmark, events.unmark))
	app.Post("/history/purge", verify.guard("/history/purge", historyPurge, events.purge))
	return app
}

func post(t *testing.T, app *fiber.App, peer, url, body string, headers ...string) int {
	t.Helper()
	r := httptest.NewRequest("POST", url, strings.NewReader(body))
	r.Header.Set("l5d-client-id", peer)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	resp, err := app.Test(r)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

func TestIntegrationWorkspaceScope(t *testing.T) {
	app := newCluster(user("alice", aliceUID, "owner")).app()
	desktop := "system-frontend.user-space-alice" + peerSuffix
	body := func(name string, value bool) string {
		s := `{"env":"prod","tenant":"alice"`
		if name != "" {
			s += `,"name":"` + name + `"`
		}
		if value {
			s += `,"value":"v"`
		}
		return s + "}"
	}
	for name, tc := range map[string]struct {
		peer, url, body string
		want            int
	}{
		"create record":            {integrationPeer, "/CreateSecret?workspace=integration", body("c_01abc", true), 200},
		"update record":            {integrationPeer, "/UpdateSecret?workspace=integration", body("c_01abc", true), 200},
		"delete record":            {integrationPeer, "/DeleteSecret?workspace=integration", body("c_01abc", false), 200},
		"list records":             {integrationPeer, "/ListSecret?workspace=integration", body("", false), 200},
		"list damaged records":     {integrationPeer, "/ListSecret?workspace=settings", `{"env":"prod","tenant":"alice","include":"unreadable"}`, 200},
		"list something else":      {integrationPeer, "/ListSecret?workspace=settings", `{"env":"prod","tenant":"alice","include":"all"}`, 403},
		"read damaged record":      {integrationPeer, "/RetrieveSecret?workspace=integration", `{"env":"prod","tenant":"alice","name":"c_01abc","include":"unreadable"}`, 403},
		"record name with domain":  {integrationPeer, "/CreateSecret?workspace=integration", body("cookie:.example.com", true), 403},
		"record name with path":    {integrationPeer, "/CreateSecret?workspace=integration", body("c_1/../x", true), 403},
		"unknown workspace":        {integrationPeer, "/ListSecret?workspace=otmoic", body("", false), 403},
		"second workspace":         {integrationPeer, "/ListSecret?workspace=integration&workspace=settings", body("", false), 403},
		"no workspace":             {integrationPeer, "/ListSecret", body("", false), 403},
		"list legacy":              {integrationPeer, "/ListSecret?workspace=settings", body("", false), 200},
		"read legacy account":      {integrationPeer, "/RetrieveSecret?workspace=settings", body("integration-account:google", false), 200},
		"read backup password":     {integrationPeer, "/RetrieveSecret?workspace=settings", body("settings-backup-plan", false), 200},
		"read other setting":       {integrationPeer, "/RetrieveSecret?workspace=settings", body("other", false), 403},
		"delete legacy cookie":     {integrationPeer, "/DeleteSecret?workspace=settings", body("cookie:.example.com:alice", false), 200},
		"delete backup password":   {integrationPeer, "/DeleteSecret?workspace=settings", body("settings-backup-plan", false), 403},
		"write settings":           {integrationPeer, "/CreateSecret?workspace=settings", body("integration-account:google:a", true), 403},
		"unknown user":             {integrationPeer, "/ListSecret?workspace=integration", `{"env":"prod","tenant":"bob"}`, 403},
		"desktop in integration":   {desktop, "/ListSecret?workspace=integration", `{}`, 403},
		"desktop owner operations": {desktop, "/owners/list", `{}`, 403},
		"sysevent owner list":      {eventPeer, "/owners/list", `{}`, 403},
		"integration creates user": {integrationPeer, "/user/create", `{}`, 403},
	} {
		t.Run(name, func(t *testing.T) {
			if got := post(t, app, tc.peer, tc.url, tc.body); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestOwnerMaintenanceNeedsProof(t *testing.T) {
	alice := `{"uid":"` + aliceUID + `","name":"alice","email":"alice@example.com"}`
	owner := user("root", ownerUID, "owner")
	rebuilt := `{"uid":"` + otherUID + `","name":"root","email":"root@example.com"}`
	for name, tc := range map[string]struct {
		cluster *cluster
		body    string
		want    int
		marked  string
	}{
		"gone":               {newCluster(owner), alice, 200, aliceUID},
		"recreated":          {newCluster(owner, user("alice", otherUID, "")), alice, 200, aliceUID + " replaced"},
		"still there":        {newCluster(owner, user("alice", aliceUID, "")), alice, 403, ""},
		"same uid, new name": {newCluster(owner, user("alice2", aliceUID, "")), alice, 403, ""},
		"api unavailable":    {&cluster{users: newCluster(owner).users, getErr: errors.New("timeout")}, alice, 503, ""},
		"api forbidden":      {&cluster{users: newCluster(owner).users, getErr: apierrors.NewForbidden(schema.GroupResource{}, "", nil)}, alice, 503, ""},
		"list fails":         {&cluster{users: newCluster(owner).users, listErr: errors.New("timeout")}, alice, 503, ""},
		"empty list":         {newCluster(), alice, 503, ""},
		"no owner":           {newCluster(user("bob", otherUID, "")), alice, 503, ""},
		"crd missing":        {&cluster{users: newCluster(owner).users, crdMissing: true}, alice, 503, ""},
		"owner uid changed":  {newCluster(owner), rebuilt, 503, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := post(t, tc.cluster.app(), integrationPeer, "/owners/mark", tc.body); got != tc.want {
				t.Fatalf("mark: got %d, want %d", got, tc.want)
			}
			if got := strings.Join(tc.cluster.marked, ","); got != tc.marked {
				t.Fatalf("marked %q, want %q", got, tc.marked)
			}
			if got := post(t, tc.cluster.app(), integrationPeer, "/user/delete", tc.body); got != tc.want {
				t.Fatalf("delete: got %d, want %d", got, tc.want)
			}
			if tc.want == 200 && (len(tc.cluster.removed) != 1 || !tc.cluster.removed[0]) {
				t.Fatal("removal without a deletion event must require a mark")
			}
			if tc.want != 200 && len(tc.cluster.removed) != 0 {
				t.Fatal("account removed without proof")
			}
		})
	}
}

func TestUnmarkNeedsLiveUser(t *testing.T) {
	body := `{"uid":"` + aliceUID + `","name":"alice"}`
	c := newCluster(user("alice", otherUID, ""))
	if got := post(t, c.app(), integrationPeer, "/owners/unmark", body); got != 403 || len(c.unmarked) != 0 {
		t.Fatalf("got %d, %v", got, c.unmarked)
	}
	c = newCluster(user("alice", aliceUID, ""))
	if got := post(t, c.app(), integrationPeer, "/owners/unmark", body); got != 200 || len(c.unmarked) != 1 {
		t.Fatalf("got %d, %v", got, c.unmarked)
	}
}

func TestPurgeWorkspaceIsClosed(t *testing.T) {
	c := newCluster(user("alice", aliceUID, "owner"))
	for workspace, want := range map[string]int{"settings": 200, "integration": 200, "otmoic": 403, "": 403} {
		if got := post(t, c.app(), integrationPeer, "/history/purge", `{"uid":"`+aliceUID+`","name":"alice","workspace":"`+workspace+`"}`); got != want {
			t.Fatalf("%q: got %d, want %d", workspace, got, want)
		}
	}
}
