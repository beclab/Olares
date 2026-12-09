package appinstaller

import (
	"context"
	"fmt"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// RegisterProviderAccess runs after Helm creates workloads. The Application
// controller may still be publishing the instance when the chart returns.
func (h *HelmOps) RegisterProviderAccess() error {
	var requests []access.CapabilityRequest
	for _, p := range ParseAppPermission(h.app.Permission) {
		permissions, ok := p.([]appcfg.ProviderPermission)
		if !ok {
			continue
		}
		for _, perm := range permissions {
			if len(perm.PodSelectors) > 0 || perm.AppName == "" || perm.ProviderName == "" {
				return fmt.Errorf("provider request requires a named capability and a dedicated workload identity")
			}
			if perm.AppName == constants.OLARES_APP_NAME && perm.Namespace == "" {
				perm.Namespace = "user-space"
			}
			requests = append(requests, access.CapabilityRequest{AppName: perm.AppName, Namespace: appcfg.ProviderPermissionNamespace(&perm, h.app.OwnerName), Capability: perm.ProviderName})
		}
	}
	if len(requests)+len(h.app.Provider) == 0 {
		return nil
	}
	var declarations []access.ProviderDeclaration
	for _, prov := range h.app.Provider {
		found := false
		for _, entry := range h.app.Entrances {
			if entry.Name != prov.Entrance {
				continue
			}
			if found || entry.Host == "" || entry.Port <= 0 {
				return fmt.Errorf("invalid provider entrance %q", prov.Entrance)
			}
			rules, err := access.ManifestProviderRules(prov.Verbs, prov.Paths)
			if err != nil {
				return err
			}
			declarations = append(declarations, access.ProviderDeclaration{ID: prov.Name, Service: entry.Host, Port: int32(entry.Port), Rules: rules})
			found = true
		}
		if !found {
			return fmt.Errorf("missing provider entrance %q", prov.Entrance)
		}
	}
	digest, err := apputils.InstalledChartDigest(h.app.ChartsName)
	if err != nil {
		return err
	}
	c, err := client.New(h.kubeConfig, client.Options{})
	if err != nil {
		return err
	}
	var lastErr error
	err = wait.PollUntilContextTimeout(h.ctx, time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		lastErr = access.RegisterRelease(ctx, c, h.app.Namespace, h.app.AppName, h.app.OwnerName, h.app.AppID, h.app.Version, digest, declarations, requests)
		if apierrors.IsNotFound(lastErr) || apierrors.IsConflict(lastErr) {
			return false, nil
		}
		return lastErr == nil, lastErr
	})
	if err != nil && lastErr != nil {
		return fmt.Errorf("register provider access: %w (%v)", err, lastErr)
	}
	return err
}

func (h *HelmOps) RevokeProviderAccess(namespace, name string) error {
	return h.waitForProviderWithdrawal(func(ctx context.Context, c client.Client) (bool, error) {
		return access.RevokeRelease(ctx, c, namespace, name, h.app.OwnerName)
	})
}

func (h *HelmOps) PrepareProviderUpgrade() error {
	// Legacy charts may lack a digest marker. Only a verified match may reuse grants.
	digest, err := apputils.InstalledChartDigest(h.app.ChartsName)
	if err != nil {
		digest = ""
	}
	return h.waitForProviderWithdrawal(func(ctx context.Context, c client.Client) (bool, error) {
		return access.PrepareReleaseUpgrade(ctx, c, h.app.Namespace, h.app.AppName, h.app.OwnerName, h.app.AppID, h.app.Version, digest)
	})
}

func (h *HelmOps) waitForProviderWithdrawal(check func(context.Context, client.Client) (bool, error)) error {
	c, err := client.New(h.kubeConfig, client.Options{})
	if err != nil {
		return err
	}
	return wait.PollUntilContextTimeout(h.ctx, time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		done, err := check(ctx, c)
		if apierrors.IsConflict(err) {
			return false, nil
		}
		return done, err
	})
}
