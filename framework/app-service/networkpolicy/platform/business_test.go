package platform

import (
	"encoding/json"
	"strings"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

func businessSpec() document {
	return document{"service": "svc-reports", "rules": document{"http": document{
		"namespace": "os-platform", "port": int64(8123), "grants": []any{
			document{"name": "read", "source": "svc-reader", "namespace": "os-platform", "method": "GET", "path": "/v1/report"},
			document{"name": "other", "source": "svc-reader", "namespace": "os-framework", "method": "GET", "path": "/v1/report"},
		},
	}}}
}

func compileBusiness(t *testing.T, extra document, edit func(string, document)) (*rules.Revision, error) {
	t.Helper()
	base, err := reviewed()
	if err != nil {
		t.Fatal(err)
	}
	names, err := serviceNames()
	if err != nil {
		t.Fatal(err)
	}
	if extra != nil {
		names = append([]string{"svc-reports"}, names...)
	}
	return compileServices(names, func(id string) (string, bool) {
		part := extra
		if id != "svc-reports" {
			part = runtime.DeepCopyJSON(base[id])
		}
		if edit != nil {
			edit(id, part["rules"].(document))
		}
		b, e := json.Marshal(part)
		return string(b), e == nil
	})
}

func TestBusinessReceiverLifecycle(t *testing.T) {
	base, err := compileBusiness(t, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Activate()
	spec := businessSpec()
	http := spec["rules"].(document)["http"].(document)
	for n := 2; n >= 0; n-- {
		grants := http["grants"].([]any)[:n]
		http["grants"] = grants
		if n == 1 {
			grants[0].(document)["path"] = "/v1/revised"
		}
		rev, err := compileBusiness(t, spec, nil)
		if err != nil {
			t.Fatal(err)
		}
		rev.Activate()
		objects := frameworkmesh.TAPRObjects(true)
		routes, policies, servers := 0, 0, 0
		for i := range objects {
			o := &objects[i]
			if !strings.HasPrefix(o.GetName(), "svc-") {
				continue
			}
			switch o.GetKind() {
			case "Server":
				servers++
				mode, _, _ := unstructured.NestedString(o.Object, "spec", "accessPolicy")
				if mode != "deny" {
					t.Fatal("receiver default not deny")
				}
			case "AuthorizationPolicy":
				policies++
			case "HTTPRoute":
				routes++
				raw, _ := o.MarshalJSON()
				if !strings.Contains(string(raw), grants[0].(document)["path"].(string)) {
					t.Fatal("stale route")
				}
				o.SetGeneration(2)
				o.Object["status"] = document{"parents": []any{document{"controllerName": "linkerd.io/policy-controller", "parentRef": document{"kind": "Server", "group": "policy.linkerd.io", "name": "svc-reports"}, "conditions": []any{document{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}}}}}
			}
		}
		if servers != 1 || policies != n || routes != min(n, 1) {
			t.Fatalf("invalid projection: %d %d %d", servers, policies, routes)
		}
		peers := 0
		for _, p := range catalog.LiveMeshPolicies("os-platform", objects, true) {
			if p.Name == "http-svc-reports" {
				peers = len(p.Spec.Ingress[0].From)
				if p.Spec.Ingress[0].Ports[0].Port.IntVal != 4143 {
					t.Fatal("bypassed mTLS")
				}
			}
		}
		if peers != n {
			t.Fatalf("wrong L4 peer count %d want %d", peers, n)
		}
	}
	base.Activate()
	if rules.HasReceiver("svc-reports") {
		t.Fatal("removed receiver survived")
	}
}

func TestBusinessCannotBorrowPrivileges(t *testing.T) {
	for _, test := range []struct {
		field string
		value any
	}{
		{"namespace", "user-space-alice"}, {"namespace", "kube-system"}, {"source", "os-internal"}, {"source", "default"}, {"path", "/"}, {"path", "/a/../b"}, {"path", "/a%2fb"}, {"path", "/a?opt"}, {"path", "/x//b"}, {"method", "*"}, {"selector", document{}}, {"name", ""},
	} {
		spec := businessSpec()
		http := spec["rules"].(document)["http"].(document)
		http["grants"].([]any)[0].(document)[test.field] = test.value
		if _, err := compileBusiness(t, spec, nil); err == nil {
			t.Errorf("accepted %v", test)
		}
	}
	for _, port := range []int64{0, 4143, 28080, 65536} {
		spec := businessSpec()
		spec["rules"].(document)["http"].(document)["port"] = port
		if _, err := compileBusiness(t, spec, nil); err == nil {
			t.Error("unsafe listener", port)
		}
	}
}

func TestReviewedDesktopReadExtensions(t *testing.T) {
	base, err := compileBusiness(t, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Activate()
	op := document{"name": "ext-new-report", "method": "GET", "path": "/app-store/api/v2/market/report", "pathType": "Exact"}
	edit := func(id string, fields document) {
		if id == "market" {
			groups := fields["frameworkHTTP"].(document)
			groups["market-desktop-read"] = append(groups["market-desktop-read"].([]any), op)
		}
		if id == "files" {
			groups := fields["receiverHTTP"].(document)
			groups["files-client"] = append(groups["files-client"].([]any), document{"method": "GET", "path": "/seahub/api/report", "pathType": "Exact"})
		}
	}
	rev, err := compileBusiness(t, nil, edit)
	if err != nil {
		t.Fatal(err)
	}
	rev.Activate()
	for _, tenant := range []string{"alice", "bob"} {
		for _, objects := range [][]unstructured.Unstructured{frameworkmesh.DesktopMarketGrant(tenant, false), frameworkmesh.DesktopFilesGrant(tenant, "client")} {
			b, _ := json.Marshal(objects)
			if !strings.Contains(string(b), "/report") || !strings.Contains(string(b), "user-space-"+tenant) {
				t.Fatal("missing tenant grant")
			}
		}
	}
	for _, p := range []string{"/app-store/api/v2/market/../apps", "/app-store/api/v2/market/pages", "/app-store/api/v2/settings", "/app-store/api/v2/market/anything/secret"} {
		op["path"] = p
		if _, err := compileBusiness(t, nil, edit); err == nil {
			t.Error("permitted", p)
		}
	}
}
