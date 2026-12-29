package linkerd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const journal = "olares-linkerd-transfer"

type identity struct {
	UID       types.UID
	ClusterIP string
	Kept      bool
}

// The checkpoint precedes the first metadata write. Rollout progress is
// derived from the two release manifests and the pinned objects on retry.
type checkpoint struct {
	Source  int
	Target  string
	Trust   string
	Objects map[string]identity
}

func owner(o *unstructured.Unstructured, name, ns string) bool {
	a := o.GetAnnotations()
	return o.GetLabels()["app.kubernetes.io/managed-by"] == "Helm" && a[releaseName] == name && a[releaseNamespace] == ns
}

func readObject(ctx context.Context, c client.Reader, k string) (*unstructured.Unstructured, error) {
	ref := managed[k]
	o := ref.DeepCopy()
	if err := c.Get(ctx, client.ObjectKeyFromObject(o), o); err != nil {
		return nil, err
	}
	if o.GetUID() == "" || o.GetResourceVersion() == "" || o.GetDeletionTimestamp() != nil || key(o) != k {
		return nil, fmt.Errorf("invalid Linkerd resource %s", k)
	}
	return o, nil
}

func identify(o *unstructured.Unstructured) identity {
	ip, _, _ := unstructured.NestedString(o.Object, "spec", "clusterIP")
	return identity{o.GetUID(), ip, o.GetAnnotations()[keep] == "keep"}
}

func snapshot(ctx context.Context, c client.Reader, source int) (*checkpoint, error) {
	trustID, err := trust(ctx, c)
	if err != nil {
		return nil, err
	}
	cp := &checkpoint{Source: source, Trust: trustID, Objects: map[string]identity{}}
	for k := range managed {
		o, err := readObject(ctx, c, k)
		if err != nil {
			return nil, err
		}
		if source > 0 && !owner(o, framework, framework) || source == 0 && !owner(o, Name, Namespace) {
			return nil, fmt.Errorf("foreign Linkerd resource %s", k)
		}
		if v := o.GetAnnotations()[keep]; v != "" && v != "keep" {
			return nil, fmt.Errorf("unexpected retention policy on %s", k)
		}
		cp.Objects[k] = identify(o)
	}
	return cp, nil
}

func loadCheckpoint(ctx context.Context, c client.Reader) (*checkpoint, *core.ConfigMap, error) {
	var cm core.ConfigMap
	err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: journal}, &cm)
	if apierrors.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var cp checkpoint
	if cm.DeletionTimestamp != nil || cm.Labels["app.kubernetes.io/managed-by"] != "olares-cli" || cm.Immutable == nil || !*cm.Immutable ||
		json.Unmarshal([]byte(cm.Data["transfer"]), &cp) != nil || cp.Source < 1 || cp.Target == "" || cp.Trust == "" || len(cp.Objects) != len(managed) {
		return nil, nil, fmt.Errorf("invalid Linkerd transfer checkpoint")
	}
	for k := range managed {
		if cp.Objects[k].UID == "" {
			return nil, nil, fmt.Errorf("missing Linkerd pin for %s", k)
		}
	}
	return &cp, &cm, nil
}

func (cp *checkpoint) persist(ctx context.Context, c client.Client) error {
	b, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	immutable := true
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Namespace: Namespace, Name: journal, Labels: map[string]string{"app.kubernetes.io/managed-by": "olares-cli"}}, Immutable: &immutable, Data: map[string]string{"transfer": string(b)}}
	return c.Create(ctx, cm)
}

func (cp *checkpoint) checkTrust(ctx context.Context, c client.Reader) error {
	id, err := trust(ctx, c)
	if err != nil {
		return err
	}
	if cp.Trust != id {
		return fmt.Errorf("Linkerd certificates changed during transfer")
	}
	return nil
}

func (cp *checkpoint) read(ctx context.Context, c client.Reader, k string) (*unstructured.Unstructured, error) {
	o, err := readObject(ctx, c, k)
	if err != nil {
		return nil, err
	}
	pin := cp.Objects[k]
	if id := identify(o); id.UID != pin.UID || id.ClusterIP != pin.ClusterIP {
		return nil, fmt.Errorf("Linkerd resource replaced: %s", k)
	}
	return o, nil
}

func (cp *checkpoint) verify(ctx context.Context, c client.Reader, protected bool) error {
	if err := cp.checkTrust(ctx, c); err != nil {
		return err
	}
	for k := range managed {
		o, err := cp.read(ctx, c, k)
		if err != nil {
			return err
		}
		if !owner(o, Name, Namespace) || protected && o.GetAnnotations()[keep] != "keep" {
			return fmt.Errorf("unprotected or foreign Linkerd resource %s", k)
		}
	}
	return nil
}

// Optimistic locking protects the owner and UID read above. No spec, secret,
// status, pod template, or other writer's annotations are included in the patch.
func patchOwner(ctx context.Context, c client.Client, o *unstructured.Unstructured, detach bool) error {
	before := o.DeepCopy()
	a := o.GetAnnotations()
	if detach {
		delete(a, keep)
	} else {
		a[keep] = "keep"
		a[releaseName] = Name
		a[releaseNamespace] = Namespace
	}
	o.SetAnnotations(a)
	return c.Patch(ctx, o, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}

func (cp *checkpoint) transfer(ctx context.Context, c client.Client) error {
	if err := cp.checkTrust(ctx, c); err != nil {
		return err
	}
	// Validate the entire inventory before starting or resuming a partial handoff.
	var pending []*unstructured.Unstructured
	for _, k := range slices.Sorted(maps.Keys(managed)) {
		o, err := cp.read(ctx, c, k)
		if err != nil {
			return err
		}
		if owner(o, Name, Namespace) && o.GetAnnotations()[keep] == "keep" {
			continue
		}
		if !owner(o, framework, framework) || identify(o) != cp.Objects[k] {
			return fmt.Errorf("unexpected Linkerd owner or retention: %s", k)
		}
		pending = append(pending, o)
	}
	for _, o := range pending {
		if err := patchOwner(ctx, c, o, false); err != nil {
			return fmt.Errorf("transfer %s: %w", key(o), err)
		}
	}
	return cp.verify(ctx, c, true)
}

// Only called after a deployed os-framework revision no longer lists any
// Linkerd objects. Retain any keep annotations that predate our handoff.
func (cp *checkpoint) finish(ctx context.Context, c client.Client, cm *core.ConfigMap) error {
	if err := cp.verify(ctx, c, false); err != nil {
		return err
	}
	for k, pin := range cp.Objects {
		if pin.Kept {
			continue
		}
		o, err := cp.read(ctx, c, k)
		if err != nil {
			return err
		}
		if !owner(o, Name, Namespace) {
			return fmt.Errorf("Linkerd owner changed: %s", k)
		}
		if o.GetAnnotations()[keep] == "keep" {
			if err := patchOwner(ctx, c, o, true); err != nil {
				return err
			}
		}
	}
	return c.Delete(ctx, cm, client.Preconditions{UID: &cm.UID, ResourceVersion: &cm.ResourceVersion})
}

func targetID(version, appVersion string, target resources) (string, error) {
	raw, err := json.Marshal(target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%s/%x", version, appVersion, sha256.Sum256(raw)), nil
}
