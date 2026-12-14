package platform

import (
	"context"
	"fmt"
	"slices"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	netv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// HTTPStatus verifies actual receiver policies independently of the write loop.
// A shared L4 permission alone cannot attest to a particular method or path.
func HTTPStatus(ctx context.Context, dc dynamic.Interface, kube kubernetes.Interface) ([]any, error) {
	out := []any{}
	for _, ns := range []string{"os-platform", "os-framework"} {
		parents := rules.AdditionalReceivers(ns)
		special := "tapr-http"
		if ns == frameworkmesh.Namespace {
			special = frameworkmesh.AuthServer
		}
		parents = append(parents, special)
		index := map[string]*unstructured.Unstructured{}
		var all []unstructured.Unstructured
		for _, kind := range []string{"Server", "HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
			gvr, _ := frameworkmesh.Resource(kind)
			list, err := dc.Resource(gvr).Namespace(ns).List(ctx, meta.ListOptions{LabelSelector: catalog.OwnerLabel + "=" + catalog.Owner})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			for i := range list.Items {
				o := &list.Items[i]
				all = append(all, *o)
				if o.GetLabels()[catalog.OwnerLabel] == catalog.Owner {
					index[kind+"/"+o.GetName()] = o
				}
			}
		}
		read := func(kind, name string) (*unstructured.Unstructured, error) {
			if o := index[kind+"/"+name]; o != nil {
				return o, nil
			}
			return nil, fmt.Errorf("missing managed %s/%s", kind, name)
		}
		desired := map[string]netv1.NetworkPolicy{}
		for _, p := range catalog.MeshPolicies(ns, all) {
			desired[p.Name] = p
		}
		for _, parent := range parents {
			calls := rules.ProtectedCalls(parent)
			if len(calls) == 0 {
				continue
			}
			accepted := frameworkmesh.AcceptedCalls(parent, read)
			name := "http-" + parent
			if parent == frameworkmesh.AuthServer {
				name = "auth-backend-http-mesh"
			}
			transport := false
			if p, ok := desired[name]; ok {
				live, err := kube.NetworkingV1().NetworkPolicies(ns).Get(ctx, catalog.Prefix+name, meta.GetOptions{})
				if err != nil && !apierrors.IsNotFound(err) {
					return nil, err
				}
				transport = err == nil && live.DeletionTimestamp == nil && live.Labels[catalog.OwnerLabel] == catalog.Owner && equality.Semantic.DeepEqual(live.Spec, p.Spec)
			}
			for _, call := range calls {
				mesh := slices.ContainsFunc(accepted, func(v rules.HTTPCall) bool { return v.Name == call.Name })
				out = append(out, map[string]any{"id": call.Name, "namespace": ns, "listener": parent, "networkPolicy": catalog.Prefix + name, "meshAccepted": mesh, "transportReady": mesh && transport})
			}
		}
	}
	return out, nil
}

const maxHTTPDetails = 64

// A bounded diagnostic sample is independent of the installation receipts.
// Keep failures visible first. Count the whole selection even when the list
// is truncated, and never describe HTTP checks as global readiness.
func summarizeHTTP(rows []any, generation int64, digest string) ([]any, document) {
	failed, ready := []any{}, []any{}
	var accepted, connected int64
	for _, row := range rows {
		r, _ := row.(document)
		if r["meshAccepted"] == true {
			accepted++
			if r["transportReady"] == true {
				connected++
				if len(ready) < maxHTTPDetails {
					ready = append(ready, row)
				}
				continue
			}
		}
		if len(failed) < maxHTTPDetails {
			failed = append(failed, row)
		}
	}
	sample := append(failed, ready[:min(len(ready), maxHTTPDetails-len(failed))]...)
	return sample, document{"generation": generation, "digest": digest, "total": int64(len(rows)), "meshAccepted": accepted, "transportReady": connected, "truncated": len(rows) > len(sample)}
}
