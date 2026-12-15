package bundle_test

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Keep the migration oracle independent of candidate policies. In particular,
// the desktop RPC does not inherit the wizard's preflight permission.
func TestActivationBoundary(t *testing.T) {
	c, err := systemrules.Decode(systemrules.Release())
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Routes) != 2 || c.Sources["desktop"].Account != "system-frontend" || c.Sources["wizard"].Account != "bfl-wizard" ||
		c.Receivers["vault"].Account != "bfl-vault" {
		t.Fatal("unexpected activation principals")
	}
	want := map[string]string{
		"activation-vault/wizard": "POST", "activation-vault/desktop": "POST",
		"activation-vault-preflight/wizard": "OPTIONS",
	}
	got := map[string]string{}
	for _, r := range c.Routes {
		if r.Receiver != "vault" || r.Parent != "vault-public-rpc" || r.Port != 3000 || r.Service != "vault-server" ||
			!slices.Equal(r.Paths, []string{"/server", "/server/"}) || len(r.Methods) != 1 {
			t.Fatalf("unexpected activation target %q", r.Name)
		}
		for _, s := range r.Sources {
			if c.Sources[s].Namespace != "tenant" {
				t.Fatal("unbound activation caller")
			}
			got[r.Name+"/"+s] = r.Methods[0]
		}
	}
	if !maps.Equal(got, want) {
		t.Fatalf("activation permissions changed: %v", got)
	}
}

func TestNativeLastHops(t *testing.T) {
	want := map[string]string{"app-service-hami-dashboard": "kube-system/hami-webui:3000", "app-service-headscale-desktop": "os-network/headscale-desktop:8002"}
	for _, f := range rules.TransportFlows("platform", true) {
		target, ok := want[f.Name]
		if !ok {
			continue
		}
		mode := rules.FlowForwarding(f.Name)
		if mode.Forwarding != "native" || !mode.Unmeshed || !mode.NativeIngress || f.Caller.Namespace != "os-framework" ||
			!maps.Equal(f.Caller.Selector, map[string]string{"linkerd.io/control-plane-ns": "os-mesh", "tier": "app-service"}) ||
			f.Target.Port != f.Target.TargetPort || fmt.Sprintf("%s/%s:%d", f.Target.Namespace, f.Target.Service, f.Target.Port) != target {
			t.Fatalf("native boundary changed for %s", f.Name)
		}
		delete(want, f.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing native dependencies: %v", want)
	}
}

func TestFilesSurfaces(t *testing.T) {
	back, err := (frameworkmesh.FilesProfile{}).Objects()
	if err != nil || len(back) != 1 {
		t.Fatalf("unexpected compatibility grants: %v", err)
	}
	spec := back[0].Object["spec"].(map[string]any)
	if spec["accessPolicy"] != "cluster-authenticated" || spec["port"] != int64(80) || rules.Receiver("files-desktop-http").Port != 8189 {
		t.Fatal("backend and desktop boundaries changed")
	}
	for entry, want := range map[string][]string{
		"private":  {"/api", "/provider", "/share_link", "/upload", "/seafhttp", "/seahub"},
		"desktop":  {"/seahub"},
		"settings": {"/api/resources", "/api/nodes"},
		"share":    {"/api", "/upload", "/videos"},
		"client": {
			"GET /seahub/api/v2.1/search-file/", "GET /system/configuration/encoding", "POST /system/configuration/encoding",
			"GET /api/share/smb_share_user/", "POST /api/share/smb_share_user/", "DELETE /api/share/smb_share_user/",
			"GET /api/search/get_directory/", "POST /api/search/sync_search/", "POST /provider/get_search_folder_status",
			"POST /provider/update_search_folder_paths", "POST /provider/get_dataset_folder_status", "POST /provider/update_dataset_folder_paths",
		},
	} {
		t.Run(entry, func(t *testing.T) {
			objects := frameworkmesh.DesktopFilesGrant("alice", entry)
			if len(objects) != 3 {
				t.Fatal("missing Files grant")
			}
			rs, _, err := unstructured.NestedSlice(objects[0].Object, "spec", "rules")
			if err != nil || len(rs) != 1 {
				t.Fatal("unexpected route")
			}
			var got []string
			for _, raw := range rs[0].(map[string]any)["matches"].([]any) {
				m := raw.(map[string]any)
				headers := []any{map[string]any{"name": "l5d-client-id", "type": "Exact", "value": "system-frontend.user-space-alice.serviceaccount.identity.os-mesh.cluster.local"},
					map[string]any{"name": "X-Olares-Files-Entry", "type": "Exact", "value": entry}}
				path := m["path"].(map[string]any)
				v := path["value"].(string)
				if entry == "client" {
					if path["type"] != "Exact" {
						t.Fatal("client path widened")
					}
					v = m["method"].(string) + " " + v
				} else if path["type"] != "PathPrefix" || m["method"] != nil {
					t.Fatal("unexpected frontend method or prefix")
				}
				if !reflect.DeepEqual(m["headers"], headers) {
					t.Fatal("missing tenant or entry discriminator")
				}
				got = append(got, v)
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("unexpected paths: %v", got)
			}
		})
	}
	if len(frameworkmesh.DesktopFilesGrant("alice", "other")) != 0 || len(frameworkmesh.DesktopFilesGrant("bad.tenant", "private")) != 0 {
		t.Fatal("unexpected Files grant")
	}
}

func TestFilesLifecycleOnlyInstaller(t *testing.T) {
	objects, err := (frameworkmesh.Framework{DirectAuth: true, Phase: frameworkmesh.StrictMarket, Tenants: []frameworkmesh.Tenant{{Name: "alice"}}}).Objects()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, o := range objects {
		name := o.GetName()
		if name == "files-lifecycle-http" {
			t.Fatal("obsolete Files server")
		}
		if name != "files-desktop-http" && name != "files-lifecycle-data" && name != "files-lifecycle-cache" {
			continue
		}
		spec := o.Object["spec"].(map[string]any)
		found[o.GetKind()+"/"+name] = true
		switch o.GetKind() {
		case "Server":
			if spec["accessPolicy"] != "deny" || spec["port"] != int64(8189) {
				t.Fatal(spec)
			}
		case "HTTPRoute":
			match := map[string]any{"method": "DELETE", "path": map[string]any{"type": "Exact", "value": "/internal/lifecycle/" + name[len("files-lifecycle-"):]}}
			if !reflect.DeepEqual(spec["rules"], []any{map[string]any{"matches": []any{match}}}) || spec["parentRefs"].([]any)[0].(map[string]any)["name"] != "files-desktop-http" {
				t.Fatal(spec)
			}
		case "MeshTLSAuthentication":
			if !reflect.DeepEqual(spec["identityRefs"], []any{map[string]any{"kind": "ServiceAccount", "namespace": "os-framework", "name": "app-service-runtime"}}) {
				t.Fatal(spec)
			}
		case "AuthorizationPolicy":
			refs := spec["requiredAuthenticationRefs"].([]any)
			if len(refs) != 1 || refs[0].(map[string]any)["name"] != name || spec["targetRef"].(map[string]any)["name"] != name {
				t.Fatal(spec)
			}
		}
	}
	if len(found) != 7 {
		t.Fatalf("incomplete Files lifecycle policy: %v", found)
	}
}
