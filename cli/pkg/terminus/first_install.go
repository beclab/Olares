package terminus

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/beclab/Olares/cli/pkg/common"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/releaseutil"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"
)

// Helm retries a failed install as an upgrade. Only a complete history of
// failed attempts can supply the original, randomly generated identities.
func failedBootstrap(store *storage.Storage, name, ns, chart string, vals map[string]any) (*release.Release, error) {
	history, err := store.History(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	root, _ := vals[common.HelmValuesKeyOlaresRootFSPath].(string)
	var last *release.Release
	seen := make([]bool, len(history)+1)
	for _, r := range history {
		if r == nil || r.Info == nil {
			return nil, fmt.Errorf("invalid %s history", name)
		}
		if r.Info.Status != release.StatusFailed {
			return nil, nil
		}
		if root == "" || r.Version < 1 || r.Version > len(history) || seen[r.Version] ||
			r.Namespace != ns || r.Name != name || r.Chart == nil || r.Chart.Metadata == nil ||
			r.Chart.Name() != chart || r.Config[common.HelmValuesKeyOlaresRootFSPath] != root {
			return nil, fmt.Errorf("cannot verify %s installation history", name)
		}
		seen[r.Version] = true
		if r.Version == len(history) {
			last = r
		}
	}
	return last, nil
}

func bootstrapObject(r *release.Release, api, kind, name string) ([]byte, error) {
	var found []byte
	for _, doc := range releaseutil.SplitManifests(r.Manifest) {
		if !strings.Contains(doc, name) {
			continue
		}
		var obj meta.PartialObjectMetadata
		if yaml.Unmarshal([]byte(doc), &obj) != nil {
			return nil, fmt.Errorf("invalid %s manifest", r.Name)
		}
		if obj.Kind != kind || obj.Name != name {
			continue
		}
		if found != nil || obj.Namespace != r.Namespace || obj.APIVersion != api {
			return nil, fmt.Errorf("ambiguous %s identity", name)
		}
		found = []byte(doc)
	}
	if found == nil {
		return nil, fmt.Errorf("missing %s in %s manifest", name, r.Name)
	}
	return found, nil
}

// Restore only a missing Secret, never rotate credentials or copy them into Helm values.
func resumeAuth(ctx context.Context, k kubernetes.Interface, store *storage.Storage, vals map[string]any) error {
	const name = "authelia-secrets"
	api := k.CoreV1().Secrets(common.NamespaceOsFramework)
	if _, err := api.Get(ctx, name, meta.GetOptions{}); !apierrors.IsNotFound(err) {
		return err
	}
	r, err := failedBootstrap(store, common.ChartNameOSFramework, common.NamespaceOsFramework, "system", vals)
	if err != nil || r == nil {
		return err
	}
	old, _ := r.Config["traffic"].(map[string]any)
	current, _ := vals["traffic"].(map[string]any)
	uid, _ := current["installationUID"].(string)
	if uid == "" || old["installationUID"] != uid {
		return errors.New("Auth installation changed")
	}
	doc, err := bootstrapObject(r, "v1", "Secret", name)
	if err != nil {
		return err
	}
	var secret core.Secret
	keys := []string{"jwt_secret", "session_secret", "hmac_secret", "encryption_key", "redis_password", "pg_password", "nats_password", "probe_secret"}
	if yaml.Unmarshal(doc, &secret) != nil || secret.Type != core.SecretTypeOpaque || len(secret.Data) != len(keys) || len(secret.StringData) != 0 {
		return errors.New("invalid Auth bootstrap secret")
	}
	for _, key := range keys {
		size := 16
		if key == "encryption_key" {
			size = 32
		}
		if len(secret.Data[key]) != size {
			return errors.New("incomplete Auth bootstrap secret")
		}
	}
	secret.ObjectMeta = meta.ObjectMeta{Name: name, Namespace: r.Namespace,
		Labels:      map[string]string{"app.kubernetes.io/managed-by": "Helm"},
		Annotations: map[string]string{"meta.helm.sh/release-name": r.Name, "meta.helm.sh/release-namespace": r.Namespace}}
	_, err = api.Create(ctx, &secret, meta.CreateOptions{})
	return err
}

func resumeLauncher(store *storage.Storage, name, ns string, vals map[string]any) error {
	r, err := failedBootstrap(store, name, ns, "launcher", vals)
	if err != nil || r == nil {
		return err
	}
	doc, err := bootstrapObject(r, "apps/v1", "StatefulSet", "bfl")
	if err != nil {
		return err
	}
	var sts meta.PartialObjectMetadata
	bfl, _ := vals["bfl"].(map[string]any)
	user, _ := bfl["username"].(string)
	old, _ := r.Config["bfl"].(map[string]any)
	if yaml.Unmarshal(doc, &sts) != nil || user == "" || old["username"] != user || old["admin_user"] != true || sts.Annotations["username"] != user {
		return errors.New("invalid launcher bootstrap owner")
	}
	for _, volume := range []string{"userspace", "appcache", "dbdata"} {
		key := volume + "_rand16"
		seed := sts.Annotations[key]
		suffix := volume + "-" + user + "-" + seed
		if len(seed) != 16 || sts.Annotations[volume+"_pv"] != "pv-"+suffix || sts.Annotations[volume+"_pvc"] != "pvc-"+suffix {
			return errors.New("invalid launcher bootstrap volume")
		}
		bfl[key] = seed
	}
	bfl["resumeRevision"] = r.Version + 1
	return nil
}
