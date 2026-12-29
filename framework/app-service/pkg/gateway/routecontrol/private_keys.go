package routecontrol

import (
	"context"
	"crypto/ed25519"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/sharedreceiver"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	privateKeyEnv  = "TRAFFIC_SHARED_JWKS_UID"
	privateKeyName = "shared-user-auth-jwks"
)

// Never trust a public key just because its thumbprint matches its kid.
// Auth owns the pinned projection. A staged key may be absent from the
// previous listener while Auth is still signing with the previous key.
func verifiedKeys(ctx context.Context, c client.Reader, uid, pin types.UID, raw string, now, until time.Time) (map[string]ed25519.PublicKey, error) {
	cm, err := readProjection(ctx, c, uid, pin)
	if err != nil {
		return nil, err
	}
	return checkProjection(cm, raw, now, until)
}

func readProjection(ctx context.Context, c client.Reader, uid, pin types.UID) (*core.ConfigMap, error) {
	if uid == "" || pin == "" {
		return nil, errPrivateRelease
	}
	var cm core.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: access.Namespace, Name: privateKeyName}, &cm); err != nil {
		return nil, err
	}
	if cm.UID != uid || cm.DeletionTimestamp != nil || cm.Annotations[sharedInstall] != string(pin) || len(cm.Data) != 3 || len(cm.BinaryData) != 0 {
		return nil, errPrivateRelease
	}
	return &cm, nil
}

func checkProjection(cm *core.ConfigMap, raw string, now, until time.Time) (map[string]ed25519.PublicKey, error) {
	end, err := time.Parse(time.RFC3339, cm.Data["until"])
	if err != nil || !now.Before(until) || until.After(end) || end.After(now.Add(10*time.Minute+2*time.Second)) {
		return nil, errPrivateRelease
	}
	trusted, err := sharedreceiver.ParseAuthKeys(cm.Data["jwks"])
	if err != nil {
		return nil, err
	}
	keys := trusted
	if raw != cm.Data["jwks"] {
		keys, err = sharedreceiver.ParseAuthKeys(raw)
		if err != nil {
			return nil, err
		}
		for id, key := range keys {
			if !key.Equal(trusted[id]) {
				return nil, errPrivateRelease
			}
		}
	}
	if keys[cm.Data["current"]] == nil {
		return nil, errPrivateRelease
	}
	return keys, nil
}

// TPC starts before Auth. Bind once to the empty Helm-owned object and
// reject replacements for the lifetime of this controller.
func ownedProjection(cm *core.ConfigMap, pin types.UID) bool {
	a := cm.Annotations
	return pin != "" && cm.Namespace == access.Namespace && cm.Name == privateKeyName && cm.UID != "" && cm.DeletionTimestamp == nil &&
		cm.Labels["app.kubernetes.io/managed-by"] == "Helm" && a["meta.helm.sh/release-name"] == "traffic-policy-controller" &&
		a["meta.helm.sh/release-namespace"] == access.Namespace && a[sharedInstall] == string(pin)
}
