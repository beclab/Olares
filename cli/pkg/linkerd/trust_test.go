package linkerd

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart/loader"
	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func config(t *testing.T, k *cluster) core.ConfigMap {
	t.Helper()
	var cm core.ConfigMap
	must(t, k.c.Get(t.Context(), client.ObjectKey{Namespace: Namespace, Name: "linkerd-config"}, &cm))
	return cm
}

func assertPublicBundles(t *testing.T, k *cluster) {
	t.Helper()
	ctx := t.Context()
	cm := config(t, k)
	raw := cm.Data["values"]
	if strings.Contains(raw, "PRIVATE KEY") {
		t.Fatal("private material in public values")
	}
	read := func(s string) map[string]any {
		var v map[string]any
		must(t, yaml.Unmarshal([]byte(s), &v))
		return v
	}
	got := read(raw)
	ch, err := loader.Load(filepath.Join(k.dir, Name))
	must(t, err)
	target, err := render(ch)
	must(t, err)
	original, ok, err := unstructured.NestedString(target["ConfigMap/os-mesh/linkerd-config"].Object, "data", "values")
	must(t, err)
	if !ok {
		t.Fatal("missing chart values")
	}
	for section, name := range map[string]string{"proxyInjector": "linkerd-proxy-injector", "profileValidator": "linkerd-sp-validator", "policyValidator": "linkerd-policy-validator"} {
		var sec core.Secret
		must(t, k.c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: name + "-k8s-tls"}, &sec))
		expected := string(sec.Data[core.TLSCertKey])
		hook, err := webhookConfig(ctx, k.c, name)
		must(t, err)
		part := got[section].(map[string]any)
		if expected == "" || part["caBundle"] != expected || string(hook.CABundle) != expected {
			t.Fatalf("bundle mismatch for %s", section)
		}
		part["caBundle"] = ""
	}
	if !reflect.DeepEqual(got, read(original)) {
		t.Fatal("other settings changed")
	}
	r, err := k.mesh.Releases.Last(Name)
	must(t, err)
	stored, err := collect(r.Manifest, false)
	must(t, err)
	if !reflect.DeepEqual(stored, target) || strings.Contains(r.Manifest, "PRIVATE KEY") {
		t.Fatal("certificate material in Helm manifest")
	}
}

func TestBundleRepair(t *testing.T) {
	k := setup(t)
	ctx := t.Context()
	must(t, k.install(ctx))
	assertPublicBundles(t, k)
	cm := config(t, k)
	cm.Data["extra"] = "preserve"
	var v map[string]any
	must(t, yaml.Unmarshal([]byte(cm.Data["values"]), &v))
	v["proxyInjector"].(map[string]any)["caBundle"] = "stale"
	raw, err := yaml.Marshal(v)
	must(t, err)
	cm.Data["values"] = string(raw)
	must(t, k.c.Update(ctx, &cm))
	must(t, k.install(ctx))
	assertPublicBundles(t, k)
	cm = config(t, k)
	must(t, k.install(ctx))
	if got := config(t, k); got.ResourceVersion != cm.ResourceVersion || got.Data["extra"] != "preserve" || k.jobs != 2 {
		t.Fatal("replay wrote credentials or unrelated data")
	}
	cm.Data["values"] = "invalid: true"
	must(t, k.c.Update(ctx, &cm))
	if err := k.install(ctx); err == nil || !strings.Contains(err.Error(), "caBundle") {
		t.Fatalf("invalid values accepted: %v", err)
	}
}

func TestUntrustedBundleNeverPublished(t *testing.T) {
	for _, mode := range []string{"mismatched webhook", "extra PEM block"} {
		t.Run(mode, func(t *testing.T) {
			k := setup(t)
			ctx := t.Context()
			must(t, k.install(ctx))
			before := config(t, k)
			var wh admission.MutatingWebhookConfiguration
			must(t, k.c.Get(ctx, client.ObjectKey{Name: "linkerd-proxy-injector-webhook-config"}, &wh))
			if mode == "extra PEM block" {
				var secret core.Secret
				must(t, k.c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: "linkerd-proxy-injector-k8s-tls"}, &secret))
				secret.Data[core.TLSCertKey] = append(secret.Data[core.TLSCertKey], secret.Data[core.TLSPrivateKeyKey]...)
				must(t, k.c.Update(ctx, &secret))
				wh.Webhooks[0].ClientConfig.CABundle = secret.Data[core.TLSCertKey]
			} else {
				wh.Webhooks[0].ClientConfig.CABundle = nil
			}
			must(t, k.c.Update(ctx, &wh))
			if err := k.install(ctx); err == nil {
				t.Fatal("untrusted input accepted")
			}
			if got := config(t, k); got.ResourceVersion != before.ResourceVersion || !reflect.DeepEqual(got.Data, before.Data) {
				t.Fatal("published untrusted certificate")
			}
		})
	}
}
