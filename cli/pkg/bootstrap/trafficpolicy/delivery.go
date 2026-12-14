package trafficpolicy

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/beclab/Olares/cli/pkg/bootstrap/trafficpolicy/releasefiles"
	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/yaml"
)

type delivery struct {
	kube       kubernetes.Interface
	files      map[string]string
	installer  string
	proxyImage string
}

func prepare(ctx context.Context, cfg *rest.Config, dir string) (*delivery, error) {
	files, err := releasefiles.Read(dir)
	if err != nil {
		return nil, err
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	me, err := kube.AuthenticationV1().SelfSubjectReviews().Create(ctx, &auth.SelfSubjectReview{}, meta.CreateOptions{})
	if err != nil {
		return nil, err
	}
	user := me.Status.UserInfo
	if user.Username == "" || user.Username == "system:anonymous" || user.Username == controllerUser ||
		!(slices.Contains(user.Groups, "system:masters") || slices.Contains(user.Groups, "kubeadm:cluster-admins") || slices.Contains(user.Groups, "olares:traffic-installers")) {
		return nil, fmt.Errorf("installer must use a trusted installation identity")
	}
	// A retry with different bytes must stop before rewriting CRDs, RBAC
	// or the admission policies. Stage checks the identity again after reads.
	record, err := kube.CoreV1().ConfigMaps("kube-system").Get(ctx, controllerName, meta.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, err
	}
	if err == nil && record.Annotations[platform.ReleaseDigest] != platform.DeliveryDigest(files) {
		return nil, fmt.Errorf("cannot resume with a different traffic release")
	}
	proxy, err := activationProxyImage(dir)
	if err != nil {
		return nil, err
	}
	return &delivery{kube: kube, files: files, installer: user.Username, proxyImage: proxy}, nil
}

// Use the very same launcher release input as the BFL chart. The
// activation SA cannot choose an alternative image for the host proxy.
func activationProxyImage(dir string) (string, error) {
	path := filepath.Join(dir, "wizard/config/launcher/l4-proxy-release.yaml")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 {
		return "", fmt.Errorf("missing or unsafe L4 proxy release")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var spec struct {
		Output struct{ Containers []struct{ Name string } }
	}
	if err = yaml.Unmarshal(raw, &spec); err != nil || len(spec.Output.Containers) != 1 {
		return "", fmt.Errorf("invalid L4 proxy release")
	}
	image := spec.Output.Containers[0].Name
	if !regexp.MustCompile("^beclab/l4-bfl-proxy@sha256:[0-9a-f]{64}$").MatchString(image) {
		return "", fmt.Errorf("activation requires a pinned L4 proxy")
	}
	return image, nil
}

// Publish the record last. On retry never re-create a missing pinned object
// or overwrite request/receipt keys written by another bootstrap phase.
func (d *delivery) stage(ctx context.Context, record *unstructured.Unstructured, existing *unstructured.Unstructured) error {
	cms := d.kube.CoreV1().ConfigMaps("kube-system")
	pins := map[string]types.UID{}
	if existing != nil {
		cm, err := cms.Get(ctx, controllerName, meta.GetOptions{})
		if err != nil {
			return err
		}
		if cm.UID == "" || cm.UID != existing.GetUID() {
			return fmt.Errorf("installation record replaced")
		}
		if cm.Annotations[platform.ReleaseDigest] != platform.DeliveryDigest(d.files) {
			return fmt.Errorf("cannot resume with a different traffic release")
		}
		pins, err = platform.SeedPins(cm)
		if err != nil {
			return err
		}
		switch cm.Annotations[platform.BootstrapMarker] {
		case "pending":
		case "":
			return fmt.Errorf("missing installation marker")
		default:
			if cm.Annotations[platform.FirstDigest] == "" {
				return fmt.Errorf("incomplete enrollment")
			}
			return nil
		}
	}
	for _, id := range slices.Sorted(maps.Keys(d.files)) {
		name := platform.SeedPrefix + id
		cm, err := cms.Get(ctx, name, meta.GetOptions{})
		if existing == nil && apierrors.IsNotFound(err) {
			cm, err = cms.Create(ctx, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: "kube-system", Labels: map[string]string{catalog.OwnerLabel: controllerName}}, Immutable: ptr.To(true), Data: map[string]string{platform.SeedKey: d.files[id]}}, meta.CreateOptions{})
		}
		if err != nil {
			return err
		}
		if err = platform.CheckSeed(cm, id, d.files[id]); err != nil {
			return err
		}
		if existing != nil && pins[id] != cm.UID {
			return fmt.Errorf("delivery identity changed for %s", id)
		}
		pins[id] = cm.UID
	}
	raw, err := json.Marshal(pins)
	if err != nil {
		return err
	}
	record.SetAnnotations(map[string]string{platform.BootstrapMarker: "pending", platform.Pins: string(raw), platform.ReleaseDigest: platform.DeliveryDigest(d.files)})
	return nil
}

func clearDelivery(ctx context.Context, cfg *rest.Config, kube kubernetes.Interface) error {
	cms := kube.CoreV1().ConfigMaps("kube-system")
	cm, err := cms.Get(ctx, controllerName, meta.GetOptions{})
	if err != nil {
		return err
	}
	pins, err := platform.SeedPins(cm)
	if err != nil {
		return err
	}
	if err = platform.Read(ctx, cfg); err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(pins)) {
		uid := pins[id]
		err = cms.Delete(ctx, platform.SeedPrefix+id, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid}})
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

type object = map[string]any

const (
	controllerUser = "system:serviceaccount:kube-system:" + controllerName
	rbacGroup      = "rbac.authorization.k8s.io"
	policyGroup    = "traffic.olares.io"
)

func values(names ...string) []any {
	out := make([]any, len(names))
	for i, s := range names {
		out[i] = s
	}
	return out
}

func resource(gv, kind, name string, fields object) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: fields}
	o.SetAPIVersion(gv)
	o.SetKind(kind)
	o.SetName(name)
	return o
}

func schemaObject(required []any, fields object) object {
	return object{"type": "object", "required": required, "properties": fields}
}

func selectionSchema() object {
	name := object{"type": "string", "maxLength": int64(63), "pattern": "^[a-z0-9]([-a-z0-9]*[a-z0-9])?$"}
	ref := schemaObject(values("service", "name", "uid", "digest"), object{
		"service": name, "name": name, "uid": object{"type": "string", "minLength": int64(1), "maxLength": int64(64)},
		"digest": object{"type": "string", "pattern": "^sha256:[a-f0-9]{64}$"},
	})
	return schemaObject(values("defaultDeny", "services"), object{"defaultDeny": object{"type": "boolean", "enum": []any{true}}, "services": object{"type": "array", "minItems": int64(1), "maxItems": int64(64), "items": ref}})
}

func definition(kind, plural string, spec object) *unstructured.Unstructured {
	properties := object{"spec": spec}
	version := object{"name": "v1alpha1", "served": true, "storage": true, "schema": object{"openAPIV3Schema": schemaObject(values("spec"), properties)}}
	return resource("apiextensions.k8s.io/v1", "CustomResourceDefinition", plural+"."+policyGroup, object{"spec": object{
		"group": policyGroup, "scope": "Cluster", "names": object{"kind": kind, "plural": plural, "singular": strings.ToLower(kind)}, "versions": []any{version},
	}})
}

func (d *delivery) definitions(root *unstructured.Unstructured) []*unstructured.Unstructured {
	version := root.Object["spec"].(object)["versions"].([]any)[0].(object)
	properties := version["schema"].(object)["openAPIV3Schema"].(object)["properties"].(object)
	rules := properties["spec"].(object)
	delete(rules, "required")
	op := schemaObject(values("method", "path", "pathType"), object{"method": object{"type": "string", "maxLength": int64(16)}, "path": object{"type": "string", "maxLength": int64(2048)}, "pathType": object{"type": "string", "enum": values("Exact", "PathPrefix")}})
	rules["properties"].(object)["receiverHTTP"] = object{"type": "object", "additionalProperties": object{"type": "array", "maxItems": int64(512), "items": op}}
	names := slices.DeleteFunc(slices.Sorted(maps.Keys(d.files)), func(s string) bool { return s == "root" })
	business := object{"type": "string", "maxLength": int64(40), "pattern": "^svc-[a-z0-9]([-a-z0-9]*[a-z0-9])?$"}
	ns := object{"type": "string", "enum": values("os-framework", "os-platform")}
	permission := schemaObject(values("name", "source", "namespace", "method", "path"), object{
		"name": object{"type": "string", "maxLength": int64(63)}, "source": business, "namespace": ns,
		"method": object{"type": "string", "enum": values("GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS")},
		"path":   object{"type": "string", "maxLength": int64(512)},
	})
	rules["properties"].(object)["http"] = schemaObject(values("namespace", "port", "grants"), object{
		"namespace": ns, "port": object{"type": "integer", "minimum": int64(1024), "maximum": int64(65535)},
		"grants": object{"type": "array", "maxItems": int64(128), "items": permission},
	})
	service := object{"type": "string", "maxLength": int64(40), "pattern": "^(" + strings.Join(names, "|") + "|svc-[a-z0-9]([-a-z0-9]*[a-z0-9])?)$"}
	svc := schemaObject(values("service", "rules"), object{"service": service, "rules": rules})
	properties["spec"] = selectionSchema()
	change := object{"selection": selectionSchema(), "generation": object{"type": "integer", "format": "int64", "minimum": int64(1)}, "action": object{"type": "string", "enum": values("Switch", "Repair")}}
	for _, k := range []string{"installation", "root", "previous", "digest", "requester"} {
		change[k] = object{"type": "string", "minLength": int64(1), "maxLength": int64(256)}
	}
	return []*unstructured.Unstructured{
		definition("ServiceTrafficPolicy", platform.ServiceResource.Resource, svc),
		definition("PlatformTrafficChange", platform.ChangeResource.Resource, schemaObject(values(slices.Sorted(maps.Keys(change))...), change)),
	}
}

func grant(group, resource string, verbs ...string) object {
	return object{"apiGroups": values(group), "resources": values(resource), "verbs": values(verbs...)}
}

func (d *delivery) roles() []*unstructured.Unstructured {
	var result []*unstructured.Unstructured
	gv := rbacGroup + "/v1"
	add := func(kind, name string, subjects, rules []any) {
		role := resource(gv, kind, name, object{"rules": rules})
		binding := resource(gv, kind+"Binding", name, object{"roleRef": object{"apiGroup": rbacGroup, "kind": kind, "name": name}, "subjects": subjects})
		if kind == "Role" {
			role.SetNamespace("kube-system")
			binding.SetNamespace("kube-system")
		}
		result = append(result, role, binding)
	}
	var seeds []any
	// RBAC grants create only. The admission policy additionally requires
	// membership in the specific receiver's publisher group.
	publishers := []any{object{"apiGroup": rbacGroup, "kind": "Group", "name": "olares:traffic-service-publishers"}}
	group := func(name string) object { return object{"apiGroup": rbacGroup, "kind": "Group", "name": name} }
	for _, id := range slices.Sorted(maps.Keys(d.files)) {
		seeds = append(seeds, platform.SeedPrefix+id)
		if id != "root" {
			publishers = append(publishers, group("olares:traffic-publishers:"+id))
		}
	}
	get := grant("", "configmaps", "get")
	get["resourceNames"] = seeds
	add("Role", "olares-traffic-delivery", []any{object{"kind": "ServiceAccount", "name": controllerName, "namespace": "kube-system"}}, []any{get})
	add("ClusterRole", "olares-traffic-publisher", publishers, []any{grant(policyGroup, "servicetrafficpolicies", "create", "get")})
	add("ClusterRole", "olares-traffic-reviewer", []any{group("olares:traffic-reviewers")}, []any{grant(policyGroup, "platformtrafficchanges", "get", "patch", "update"), grant(policyGroup, "servicetrafficpolicies", "get"), grant(policyGroup, "platformtrafficpolicies", "get")})
	add("ClusterRole", "olares-traffic-reader", []any{group("olares:traffic-readers")}, []any{grant(policyGroup, "servicetrafficpolicies", "get", "list", "watch"), grant(policyGroup, "platformtrafficpolicies", "get", "list", "watch"), grant(policyGroup, "platformtrafficchanges", "get", "list", "watch")})
	return result
}

func (d *delivery) transform(o *unstructured.Unstructured) []*unstructured.Unstructured {
	var extra []*unstructured.Unstructured
	switch o.GetKind() {
	case "CustomResourceDefinition":
		extra = d.definitions(o)
	case "ClusterRole":
		rules := o.Object["rules"].([]any)
		if o.GetName() == controllerName {
			update := grant(policyGroup, "platformtrafficpolicies", "update")
			update["resourceNames"] = values("platform")
			rules = append(rules, grant(policyGroup, "servicetrafficpolicies", "create", "get"), grant(policyGroup, "platformtrafficchanges", "get"), update)
			extra = d.roles()
		} else {
			rules = append(rules, grant(policyGroup, "platformtrafficchanges", "create", "get"), grant(policyGroup, "servicetrafficpolicies", "get"))
		}
		o.Object["rules"] = rules
	case "ValidatingAdmissionPolicy":
		if o.GetName() == "olares-platform-traffic-policy" {
			extra = d.guard(o)
		}
	case "Deployment":
		containers := o.Object["spec"].(object)["template"].(object)["spec"].(object)["containers"].([]any)
		container := containers[0].(object)
		container["env"] = append(container["env"].([]any), object{"name": platform.RequiredEnv, "value": "true"})
	}
	return append([]*unstructured.Unstructured{o}, extra...)
}

func extraResources(resources map[string]schema.GroupVersionResource) {
	for _, k := range []string{"Role", "RoleBinding"} {
		resources[k] = schema.GroupVersionResource{Group: rbacGroup, Version: "v1", Resource: strings.ToLower(k) + "s"}
	}
}
