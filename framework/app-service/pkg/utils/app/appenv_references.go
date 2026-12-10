package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ResolveAppEnvReferences updates the in-memory environment used for Helm values
// and upgrade admission. The AppEnv controller uses the same source precedence.
func ResolveAppEnvReferences(ctx context.Context, c client.Reader, appEnv *sysv1alpha1.AppEnv) (bool, error) {
	if !slices.ContainsFunc(appEnv.Envs, func(env sysv1alpha1.AppEnvVar) bool { return env.ValueFrom != nil }) {
		return false, nil
	}
	// Get SystemEnv values
	var systemEnvList sysv1alpha1.SystemEnvList
	if err := c.List(ctx, &systemEnvList); err != nil {
		return false, fmt.Errorf("list SystemEnvs: %w", err)
	}
	systemEnvMap := make(map[string]*sysv1alpha1.SystemEnv)
	for _, sysEnv := range systemEnvList.Items {
		systemEnvMap[sysEnv.EnvName] = &sysEnv
	}

	// Get UserEnv values from user-space-{appOwner} namespace
	var userEnvList sysv1alpha1.UserEnvList
	userNamespace := utils.UserspaceName(appEnv.AppOwner)
	if err := c.List(ctx, &userEnvList, client.InNamespace(userNamespace)); err != nil {
		return false, fmt.Errorf("list UserEnvs in namespace %s: %w", userNamespace, err)
	}
	userEnvMap := make(map[string]*sysv1alpha1.UserEnv)
	for _, userEnv := range userEnvList.Items {
		userEnvMap[userEnv.EnvName] = &userEnv
	}

	updated := false
	for i := range appEnv.Envs {
		envVar := &appEnv.Envs[i]
		ref := envVar.ValueFrom
		if ref == nil {
			continue
		}
		var source *sysv1alpha1.EnvVarSpec
		sysEnv := systemEnvMap[ref.EnvName]
		if userEnv := userEnvMap[ref.EnvName]; userEnv != nil {
			source = &userEnv.EnvVarSpec
			if sysEnv != nil {
				klog.Warningf("AppEnv %s/%s references %s in both UserEnv and SystemEnv; using UserEnv", appEnv.Namespace, appEnv.Name, ref.EnvName)
			}
		} else if sysEnv != nil {
			source = &sysEnv.EnvVarSpec
		}
		if source == nil {
			// Keep the last resolved value when its source disappears.
			if ref.Status != constants.EnvRefStatusNotFound {
				ref.Status = constants.EnvRefStatusNotFound
				updated = true
			}
			continue
		}
		value := source.GetEffectiveValue()
		if envVar.Value == value && envVar.Type == source.Type && ref.Status == constants.EnvRefStatusSynced {
			continue
		}
		envVar.Value = value
		envVar.Type = source.Type
		ref.Status = constants.EnvRefStatusSynced
		if envVar.ApplyOnChange {
			appEnv.NeedApply = true
		}
		updated = true
	}

	return updated, nil
}
