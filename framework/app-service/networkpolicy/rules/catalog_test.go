package rules

import (
	"testing"

	"sigs.k8s.io/yaml"
)

func copyCatalog(c *catalog) error {
	raw, err := yaml.Marshal(current())
	if err != nil {
		return err
	}
	return yaml.UnmarshalStrict(raw, c)
}

func TestRejectUnsafeProtectedCall(t *testing.T) {
	for name, alter := range map[string]func(*HTTPCall){
		"fixed tenant identity": func(c *HTTPCall) { c.Caller = "user-space-bob/reporter" },
		"default identity":      func(c *HTTPCall) { c.Caller = "os-framework/default" },
		"wildcard identity":     func(c *HTTPCall) { c.Caller = "os-framework/*" },
		"unscoped workloads":    func(c *HTTPCall) { c.Selector = nil },
		"missing listener":      func(c *HTTPCall) { c.Listener = "unused" },
		"all methods":           func(c *HTTPCall) { c.Method = "" },
		"unanchored regex":      func(c *HTTPCall) { c.PathType = "RegularExpression"; c.Path = "/middleware/.*" },
	} {
		t.Run(name, func(t *testing.T) {
			var c catalog
			if err := copyCatalog(&c); err != nil {
				t.Fatal(err)
			}
			alter(&c.ProtectedHTTP[0])
			if err := c.validate(); err == nil {
				t.Fatal("unsafe protected route was accepted")
			}
		})
	}
}

func TestEnrolledReceiverRequiresDedicatedTransport(t *testing.T) {
	var c catalog
	if err := copyCatalog(&c); err != nil {
		t.Fatal(err)
	}
	const name = "report-api"
	c.Listeners[name] = Listener{Enrollment: "os-platform", Port: 8091, Selector: map[string]string{
		"app": "report-api", "linkerd.io/control-plane-ns": "os-mesh", "traffic.olares.io/protected-http": "required",
	}}
	c.ProtectedHTTP = append(c.ProtectedHTTP, HTTPCall{Name: "report-summary", Listener: name, Method: "GET",
		Path: "/summary", Caller: "os-framework/report-reader", Selector: map[string]string{"app": "report-reader"}})
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	delete(c.Listeners[name].Selector, "traffic.olares.io/protected-http")
	if err := c.validate(); err == nil {
		t.Fatal("enrolled receiver could inherit the namespace transport allow")
	}
}

func TestTransportFlowRejectsInvalidCallerOrDestination(t *testing.T) {
	for _, change := range []func(*flow){
		func(r *flow) { r.Caller = "missing" }, func(r *flow) { r.DirectTarget = "missing" },
		func(r *flow) { r.LegacyOnly = true; r.DirectTarget = r.Target },
	} {
		var c catalog
		if err := copyCatalog(&c); err != nil {
			t.Fatal(err)
		}
		change(&c.TransportFlows["tenant"][0])
		if c.validate() == nil {
			t.Fatal("invalid native transport grant accepted")
		}
	}
}

func TestColdStartHasNoImplicitReceiver(t *testing.T) {
	before := live.Swap(nil)
	defer live.Store(before)
	if len(Operations("desktop-settings")) != 0 || len(ProtectedCalls("auth-backend-http")) != 0 || len(TenantAuth("alice")) != 0 || AutomaticApproval().Enabled || Version() != "" {
		t.Fatal("uninitialized controller still has authorization data")
	}
	if _, err := Parse([]byte("{}")); err == nil {
		t.Fatal("empty CR activated a default catalog")
	}
}
