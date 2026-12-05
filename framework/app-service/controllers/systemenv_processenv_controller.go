package controllers

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/beclab/Olares/framework/app-service/pkg/systemenv"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	utilerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// SystemEnvProcessEnvController shares the process environment reconciler with app-admission.
type SystemEnvProcessEnvController = systemenv.ProcessEnvController

const migrationAnnotationKey = "sys.bytetrade.io/systemenv-migrated"

func InitializeSystemEnvProcessEnv(ctx context.Context, c client.Client) error {
	var list sysv1alpha1.SystemEnvList
	if err := c.List(ctx, &list); err != nil {
		return fmt.Errorf("failed to list SystemEnvs: %v", err)
	}

	var errs []error
	var getSysCRerr error
	var isCNDomain bool
	var once sync.Once
	checkDomainRegion := func() {
		sysCR := &sysv1alpha1.Terminus{}
		getSysCRerr = c.Get(ctx, client.ObjectKey{Name: "terminus"}, sysCR)
		if getSysCRerr != nil {
			klog.Errorf("get sysinfo failed: %v", getSysCRerr)
			return
		}
		domainName := sysCR.Spec.Settings["domainName"]
		if strings.HasSuffix(domainName, ".cn") {
			isCNDomain = true
		}
	}
	for i := range list.Items {
		se := &list.Items[i]

		migrated := se.Annotations != nil && se.Annotations[migrationAnnotationKey] == "true"
		if !migrated {
			if alias, ok := systemenv.LegacyAlias(se.EnvName); ok && alias != "" {
				if legacyVal, ok := os.LookupEnv(alias); ok && legacyVal != "" {
					if err := se.ValidateValue(legacyVal); err != nil {
						klog.Warningf("Skip migrating SystemEnv %s: legacy alias %s value invalid for type %s: %v", se.EnvName, alias, se.Type, err)
					} else if se.Default != legacyVal {
						original := se.DeepCopy()
						se.Default = legacyVal
						if se.Annotations == nil {
							se.Annotations = make(map[string]string)
						}
						se.Annotations[migrationAnnotationKey] = "true"
						if err := c.Patch(ctx, se, client.MergeFrom(original)); err != nil {
							errs = append(errs, fmt.Errorf("patch SystemEnv %s default from legacy alias failed: %w", se.EnvName, err))
						}
					}
				}
			} else {
				once.Do(checkDomainRegion)
				if getSysCRerr != nil {
					return fmt.Errorf("get sysinfo failed: %w", getSysCRerr)
				}

				var newDefaultVal string
				switch se.EnvName {
				case "OLARES_SYSTEM_DOCKERHUB_SERVICE":
					newDefaultVal = "https://mirrors.olares.com"
					if isCNDomain {
						newDefaultVal = "https://mirrors.olares.cn"
					}
				case "OLARES_SYSTEM_REMOTE_SERVICE":
					newDefaultVal = "https://api.olares.com"
					if isCNDomain {
						newDefaultVal = "https://api.olares.cn"
					}
				case "OLARES_SYSTEM_CDN_SERVICE":
					newDefaultVal = "https://cdn.olares.com"
					if isCNDomain {
						newDefaultVal = "https://cdn.olares.cn"
					}
				case "OLARES_SYSTEM_HUGGINGFACE_SERVICE":
					newDefaultVal = "https://huggingface.co/"
					if isCNDomain {
						newDefaultVal = "https://hf-mirror.com"
					}

				}
				if newDefaultVal != "" && se.Default != newDefaultVal {
					original := se.DeepCopy()
					se.Default = newDefaultVal
					if se.Annotations == nil {
						se.Annotations = make(map[string]string)
					}
					se.Annotations[migrationAnnotationKey] = "true"
					if err := c.Patch(ctx, se, client.MergeFrom(original)); err != nil {
						errs = append(errs, fmt.Errorf("patch SystemEnv %s default failed: %w", se.EnvName, err))
					}
				}
			}

			if err := systemenv.SetEnvAndAlias(se.EnvName, se.GetEffectiveValue()); err != nil {
				errs = append(errs, fmt.Errorf("set process env for %s failed: %w", se.EnvName, err))
			}
		}
	}

	var userEnvList sysv1alpha1.UserEnvList
	if err := c.List(ctx, &userEnvList); err != nil {
		return fmt.Errorf("failed to list UserEnvs: %v", err)
	}
	for i := range userEnvList.Items {
		userEnv := &userEnvList.Items[i]
		if userEnv.Annotations != nil && userEnv.Annotations[migrationAnnotationKey] == "true" {
			continue
		}
		once.Do(checkDomainRegion)
		if getSysCRerr != nil {
			return fmt.Errorf("get sysinfo failed: %w", getSysCRerr)
		}
		var newDefaultVal string
		switch userEnv.EnvName {
		case "OLARES_USER_HUGGINGFACE_SERVICE":
			newDefaultVal = "https://huggingface.co/"
			if isCNDomain {
				newDefaultVal = "https://hf-mirror.com"
			}
		}
		if newDefaultVal != "" && userEnv.Default != newDefaultVal {
			original := userEnv.DeepCopy()
			userEnv.Default = newDefaultVal
			if userEnv.Annotations == nil {
				userEnv.Annotations = make(map[string]string)
			}
			userEnv.Annotations[migrationAnnotationKey] = "true"
			if err := c.Patch(ctx, userEnv, client.MergeFrom(original)); err != nil {
				errs = append(errs, fmt.Errorf("patch UserEnv %s default failed: %w", userEnv.EnvName, err))
			}
		}
	}

	return utilerrors.NewAggregate(errs)
}
