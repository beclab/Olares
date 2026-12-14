// Package platform translates the public cluster policy into immutable compiler inputs.
package platform

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	netv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

const Name = "platform"

var Resource = schema.GroupVersionResource{Group: "traffic.olares.io", Version: "v1alpha1", Resource: "platformtrafficpolicies"}

func Seed() (*unstructured.Unstructured, error) {
	var spec map[string]any
	if err := yaml.UnmarshalStrict(rules.Seed(), &spec); err != nil {
		return nil, err
	}
	var activation map[string]any
	if err := json.Unmarshal([]byte(spec["activation"].(string)), &activation); err != nil {
		return nil, err
	}
	spec["activation"] = activation
	for _, key := range []string{"ingressManifests", "meshManifests"} {
		for name, value := range spec[key].(map[string]any) {
			raw := value.(string)
			if key == "meshManifests" && rules.IsDynamicProfile(name) {
				spec[key].(map[string]any)[name] = map[string]any{"definition": raw}
				continue
			}
			decoder := kyaml.NewYAMLOrJSONDecoder(strings.NewReader(raw), 4096)
			var objects []any
			for {
				var o map[string]any
				err := decoder.Decode(&o)
				if err == io.EOF {
					break
				}
				if err != nil {
					return nil, err
				}
				if len(o) > 0 {
					objects = append(objects, o)
				}
			}
			spec[key].(map[string]any)[name] = map[string]any{"objects": objects}
		}
	}
	callers := map[string]any{}
	for _, v := range spec["protectedHTTP"].([]any) {
		row := v.(map[string]any)
		ns, sa, _ := strings.Cut(row["caller"].(string), "/")
		ref := sa
		identity := map[string]any{"namespace": ns, "serviceAccount": sa, "selector": row["selector"]}
		if previous, found := callers[ref]; found && !reflect.DeepEqual(previous, identity) {
			return nil, fmt.Errorf("conflicting release identities for %s", ref)
		}
		callers[ref] = identity
		pathType, ok := row["pathType"].(string)
		if !ok {
			pathType = "Exact"
		}
		row["id"], row["callerRef"], row["listenerRef"], row["path"] = row["name"], ref, row["listener"], map[string]any{"type": pathType, "value": row["path"]}
		for _, key := range []string{"name", "caller", "listener", "selector", "pathType"} {
			delete(row, key)
		}
	}
	spec["callers"] = callers
	// Normalize numeric fields to Kubernetes' unstructured representation.
	raw, err := json.Marshal(map[string]any{"apiVersion": Resource.GroupVersion().String(), "kind": "PlatformTrafficPolicy", "metadata": map[string]any{"name": Name}, "spec": spec})
	o := &unstructured.Unstructured{}
	if err == nil {
		err = o.UnmarshalJSON(raw)
	}
	return o, err
}

type caller struct {
	Namespace, ServiceAccount string
	Selector                  map[string]string
}
type call struct {
	ID, CallerRef, ListenerRef, Method string
	Path                               struct{ Type, Value string }
}
type manifest struct {
	Definition string
	Objects    []unstructured.Unstructured
}

func strict(raw json.RawMessage, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

func Compile(o *unstructured.Unstructured) (*rules.Revision, string, error) {
	raw, err := json.Marshal(o.Object["spec"])
	if err != nil {
		return nil, "", err
	}
	var spec map[string]json.RawMessage
	if err = json.Unmarshal(raw, &spec); err != nil {
		return nil, "", err
	}
	input := map[string]any{}
	for k, v := range spec {
		input[k] = v
	}
	var files frameworkmesh.FilesProfile
	if err := strict(spec["files"], &files); err != nil {
		return nil, "", err
	}
	if err := files.Validate(); err != nil {
		return nil, "", err
	}
	var callers map[string]caller
	var calls []call
	if err = strict(spec["callers"], &callers); err != nil {
		return nil, "", err
	}
	for id, c := range callers {
		if len(validation.IsDNS1123Label(id)) != 0 || !rules.ValidPlatformCaller(c.Namespace, c.ServiceAccount, c.Selector) {
			return nil, "", fmt.Errorf("invalid caller %s", id)
		}
	}
	if err = strict(spec["protectedHTTP"], &calls); err != nil {
		return nil, "", err
	}
	rows := make([]rules.HTTPCall, 0, len(calls))
	for _, v := range calls {
		c, ok := callers[v.CallerRef]
		if !ok {
			return nil, "", fmt.Errorf("unknown caller for %s", v.ID)
		}
		rows = append(rows, rules.HTTPCall{Name: v.ID, Listener: v.ListenerRef, Method: v.Method, Path: v.Path.Value, PathType: v.Path.Type, Caller: c.Namespace + "/" + c.ServiceAccount, Selector: c.Selector})
	}
	delete(input, "callers")
	input["protectedHTTP"] = rows
	system, err := systemrules.Decode(string(spec["activation"]))
	if err != nil {
		return nil, "", err
	}
	required := []string{"activation-vault", "activation-vault-preflight"}
	if len(system.Receivers) == 0 {
		required = append(required, "activation-login")
	}
	for _, name := range required {
		found := false
		for _, r := range system.Routes {
			if r.Name == name {
				found = true
				break
			}
		}
		if !found {
			return nil, "", fmt.Errorf("missing activation route %s", name)
		}
	}
	input["activation"] = string(spec["activation"])
	for _, key := range []string{"ingressManifests", "meshManifests"} {
		var profiles map[string]manifest
		if err = strict(spec[key], &profiles); err != nil {
			return nil, "", err
		}
		compiled := map[string]string{}
		names := map[string]bool{}
		for name, m := range profiles {
			if m.Definition != "" {
				if key != "meshManifests" || len(m.Objects) != 0 {
					return nil, "", fmt.Errorf("invalid built-in profile %s", name)
				}
				if err := rules.ValidateProfile(name, m.Definition); err != nil {
					return nil, "", err
				}
				compiled[name] = "definition:" + m.Definition
				continue
			}
			var docs []string
			for _, obj := range m.Objects {
				if err = validateManifest(key, obj); err != nil {
					return nil, "", fmt.Errorf("%s: %w", name, err)
				}
				id := obj.GetKind() + "/" + obj.GetNamespace() + "/" + obj.GetName()
				if names[id] {
					return nil, "", fmt.Errorf("duplicate policy object %s", id)
				}
				names[id] = true
				b, err := obj.MarshalJSON()
				if err != nil {
					return nil, "", err
				}
				b, err = yaml.JSONToYAML(b)
				if err != nil {
					return nil, "", err
				}
				docs = append(docs, string(b))
			}
			if len(docs) == 0 {
				return nil, "", fmt.Errorf("empty profile %s", name)
			}
			compiled[name] = strings.Join(docs, "\n---\n")
		}
		input[key] = compiled
	}
	data, err := json.Marshal(input)
	if err != nil {
		return nil, "", err
	}
	rev, err := rules.Parse(data)
	return rev, fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), err
}

func validateManifest(key string, o unstructured.Unstructured) error {
	if len(validation.IsDNS1123Subdomain(o.GetName())) != 0 || len(validation.IsDNS1123Label(o.GetNamespace())) != 0 {
		return fmt.Errorf("invalid policy name or namespace")
	}
	for k := range o.Object {
		if k != "apiVersion" && k != "kind" && k != "metadata" && k != "spec" {
			return fmt.Errorf("unexpected policy field %s", k)
		}
	}
	md, _, _ := unstructured.NestedMap(o.Object, "metadata")
	for k := range md {
		if k != "name" && k != "namespace" && k != "labels" {
			return fmt.Errorf("unexpected policy metadata %s", k)
		}
	}
	if _, ok := o.Object["spec"].(map[string]any); !ok {
		return fmt.Errorf("missing policy spec")
	}
	if key == "ingressManifests" {
		if o.GetAPIVersion() != "networking.k8s.io/v1" || o.GetKind() != "NetworkPolicy" {
			return fmt.Errorf("expected ingress NetworkPolicy")
		}
		b, err := o.MarshalJSON()
		if err != nil {
			return err
		}
		var p netv1.NetworkPolicy
		if err = strict(b, &p); err != nil {
			return err
		}
		if len(p.Spec.PolicyTypes) != 1 || p.Spec.PolicyTypes[0] != netv1.PolicyTypeIngress || len(p.Spec.Egress) > 0 {
			return fmt.Errorf("expected ingress-only policy")
		}
		return nil
	}
	gvs := map[string]string{"Server": "policy.linkerd.io/v1beta3", "MeshTLSAuthentication": "policy.linkerd.io/v1alpha1", "AuthorizationPolicy": "policy.linkerd.io/v1alpha1", "HTTPRoute": "gateway.networking.k8s.io/v1"}
	if gvs[o.GetKind()] != o.GetAPIVersion() || o.GetAPIVersion() == "" {
		return fmt.Errorf("unsupported mesh object %s", o.GetKind())
	}
	return nil
}

// ValidateMeshObject checks the final document before a release writer uses its delegated permissions.
func ValidateMeshObject(o unstructured.Unstructured) error {
	return validateManifest("meshManifests", o)
}
