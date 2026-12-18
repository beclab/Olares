package linkerd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Install is only used by the new-install pipeline. A rerun can complete
// interrupted bootstrap jobs but must never adopt another release's objects.
func Install(ctx context.Context, c client.Client, cfg *action.Configuration, dir string) error {
	ch, err := loader.Load(filepath.Join(dir, Name))
	if err != nil {
		return err
	}
	target, err := render(ch)
	if err != nil {
		return fmt.Errorf("validate Linkerd package: %w", err)
	}
	return exclusive(ctx, c, func(ctx context.Context) error {
		r, err := cfg.Releases.Last(Name)
		fresh := errors.Is(err, driver.ErrReleaseNotFound)
		if !fresh {
			if err != nil {
				return err
			}
			if err := validateRelease(r, ch.Metadata.Version); err != nil {
				return err
			}
		}
		if fresh || r.Info.Status == release.StatusFailed {
			if !fresh {
				if _, err := cfg.Releases.Deployed(Name); !errors.Is(err, driver.ErrNoDeployedReleases) {
					return fmt.Errorf("cannot retry bootstrap over an existing Linkerd deployment")
				}
			}
			if err := checkBootstrap(ctx, c, !fresh); err != nil {
				return err
			}
			if fresh {
				i := action.NewInstall(cfg)
				i.Namespace, i.ReleaseName = Namespace, Name
				i.Timeout = 5 * time.Minute
				_, err = i.RunWithContext(ctx, ch, nil)
			} else {
				// Helm reserves the release name after a failed first install.
				u := action.NewUpgrade(cfg)
				u.Namespace = Namespace
				u.Timeout = 5 * time.Minute
				_, err = u.RunWithContext(ctx, Name, ch, nil)
			}
			if err != nil {
				return err
			}
		}
		if err := await(ctx, c, target); err != nil {
			return err
		}
		for k := range managed {
			o, err := readObject(ctx, c, k)
			if err != nil {
				return err
			}
			if !owned(o) {
				return fmt.Errorf("foreign Linkerd resource %s", k)
			}
		}
		if _, err := trust(ctx, c); err != nil {
			return err
		}
		deployed, err := cfg.Releases.Last(Name)
		if err != nil {
			return err
		}
		if err := validateRelease(deployed, ch.Metadata.Version); err != nil {
			return err
		}
		if deployed.Info.Status != release.StatusDeployed {
			return fmt.Errorf("Linkerd installation did not complete")
		}
		return nil
	})
}

func validateRelease(r *release.Release, version string) error {
	if r == nil || r.Info == nil || r.Namespace != Namespace || r.Name != Name || r.Chart == nil ||
		r.Chart.Metadata == nil || r.Chart.Name() != Name || r.Chart.Metadata.Version != version {
		return fmt.Errorf("unexpected Linkerd release")
	}
	if r.Info.Status != release.StatusDeployed && r.Info.Status != release.StatusFailed {
		return fmt.Errorf("Linkerd release is %s", r.Info.Status)
	}
	_, err := collect(r.Manifest)
	return err
}

func owned(o *unstructured.Unstructured) bool {
	a := o.GetAnnotations()
	return o.GetLabels()["app.kubernetes.io/managed-by"] == "Helm" && a[releaseName] == Name && a[releaseNamespace] == Namespace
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

// Allow a clean reinstall to reuse a complete retained PKI. A failed first
// install may also have stopped part way through its initialization jobs.
func checkBootstrap(ctx context.Context, c client.Reader, retry bool) error {
	var ca core.Secret
	err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: vault}, &ca)
	empty := apierrors.IsNotFound(err)
	if err != nil && !empty {
		return err
	}
	for k := range managed {
		o, err := readObject(ctx, c, k)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !retry || empty || !owned(o) {
			return fmt.Errorf("unexpected existing Linkerd object %s", k)
		}
	}
	if !empty {
		_, err := credentials(ctx, c, false, retry)
		return err
	}
	for _, name := range append([]string{"linkerd-identity-issuer"}, webhookSecrets()...) {
		var secret core.Secret
		err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: name}, &secret)
		if err == nil {
			return fmt.Errorf("orphaned Linkerd certificate %s", name)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
	}
	var roots core.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: "linkerd-identity-trust-roots"}, &roots); !apierrors.IsNotFound(err) {
		return fmt.Errorf("cannot confirm empty Linkerd trust store")
	}
	return nil
}

func webhookSecrets() []string {
	var names []string
	for _, name := range webhooks {
		names = append(names, name+"-k8s-tls")
	}
	return names
}
