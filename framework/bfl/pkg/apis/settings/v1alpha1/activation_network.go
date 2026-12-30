package v1alpha1

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"

	"bytetrade.io/web3os/bfl/pkg/constants"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	apply "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const activationKey = "activation.json"

// Members already read the network switch. Publish only connection parameters
// there. Neither the owner's ConfigMap nor its credentials leave the namespace.
type activationNetwork struct {
	Owner  types.UID `json:"ownerUID"`
	Mode   string    `json:"mode"`
	Server string    `json:"server,omitempty"`
	Port   int       `json:"port,omitempty"`
	Auth   string    `json:"auth,omitempty"`
	Off    bool      `json:"off,omitempty"`
}

func validFRPHost(host string) bool {
	if server, ok := strings.CutPrefix(host, "https://"); ok {
		host = server
	} else {
		host = strings.TrimPrefix(host, "http://")
	}
	return net.ParseIP(host) != nil || len(validation.IsDNS1123Subdomain(strings.ToLower(host))) == 0
}

func publishActivationNetwork(ctx context.Context, k kubernetes.Interface, user *iam.User, conf *ReverseProxyConfig) error {
	if user.Annotations[constants.UserAnnotationOwnerRole] != constants.RoleOwner {
		return nil
	}
	if user.UID == "" || user.Name != constants.Username || user.DeletionTimestamp != nil {
		return errors.New("invalid network owner")
	}
	d := activationNetwork{Owner: user.UID, Mode: constants.ReverseProxyTypePublic, Off: conf.ExternalNetworkOff}
	switch {
	case conf.EnableFRP:
		if !validFRPHost(conf.FRPServer) || conf.FRPPort < 0 || conf.FRPPort > 65535 || conf.EnableCloudFlareTunnel ||
			(conf.FRPAuthMethod != FRPAuthMethodJWS && conf.FRPAuthMethod != FRPAuthMethodToken && conf.FRPAuthMethod != "") {
			d.Mode = constants.ReverseProxyTypeNone
		} else {
			d.Mode, d.Server, d.Port, d.Auth = constants.ReverseProxyTypeFRP, conf.FRPServer, conf.FRPPort, conf.FRPAuthMethod
		}
	case conf.EnableCloudFlareTunnel:
		d.Mode = constants.ReverseProxyTypeCloudflare
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	name, ns := constants.ExternalNetworkSwitchConfigMapName, constants.OSSystemNamespace
	maps := k.CoreV1().ConfigMaps(ns)
	current, err := maps.Get(ctx, name, meta.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err == nil && current.Data[activationKey] == string(raw) {
		return nil
	}
	_, err = maps.Apply(ctx, apply.ConfigMap(name, ns).WithData(map[string]string{activationKey: string(raw)}), meta.ApplyOptions{FieldManager: "bfl-activation"})
	return err
}

func inheritedNetwork(owner *iam.User, cm *core.ConfigMap, local *ReverseProxyConfig) (*ReverseProxyConfig, error) {
	var d activationNetwork
	if owner == nil || owner.UID == "" || owner.DeletionTimestamp != nil || owner.Annotations[constants.UserAnnotationOwnerRole] != constants.RoleOwner ||
		cm == nil || cm.DeletionTimestamp != nil || json.Unmarshal([]byte(cm.Data[activationKey]), &d) != nil || d.Owner != owner.UID {
		return nil, errors.New("owner network settings are not ready")
	}
	conf := &ReverseProxyConfig{ExternalNetworkOff: d.Off}
	switch d.Mode {
	case constants.ReverseProxyTypePublic:
	case constants.ReverseProxyTypeCloudflare:
		conf.EnableCloudFlareTunnel = true
	case constants.ReverseProxyTypeFRP:
		if !validFRPHost(d.Server) || d.Port < 0 || d.Port > 65535 {
			return nil, errors.New("invalid network endpoint")
		}
		conf.EnableFRP = true
		conf.FRPServer, conf.FRPPort, conf.FRPAuthMethod = d.Server, d.Port, d.Auth
		switch d.Auth {
		case FRPAuthMethodJWS, "":
		case FRPAuthMethodToken:
			// A private FRP server requires a credential for this tenant.
			if local == nil || !local.EnableFRP || local.FRPAuthMethod != d.Auth || local.FRPServer != d.Server || local.FRPPort != d.Port || local.FRPAuthToken == "" {
				return nil, errors.New("tenant FRP credential required")
			}
			conf.FRPAuthToken = local.FRPAuthToken
		default:
			return nil, errors.New("invalid network authentication mode")
		}
	default:
		return nil, errors.New("owner network settings are not ready")
	}
	return conf, nil
}

// SyncExternalNetwork changes only this launcher's effective switch. Before
// activation the namespace has no proxy config and must not start DNS setup.
func SyncExternalNetwork(ctx context.Context, k kubernetes.Interface, off bool) error {
	maps := k.CoreV1().ConfigMaps(constants.Namespace)
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, err := maps.Get(ctx, constants.ReverseProxyConfigMapName, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		want := ""
		if off {
			want = ReverseProxyConfigValueTrue
		}
		if cm.DeletionTimestamp != nil || cm.Data[ReverseProxyConfigKeyExternalNetworkOff] == want {
			return nil
		}
		if cm.Data == nil {
			cm.Data = make(map[string]string)
		}
		cm.Data[ReverseProxyConfigKeyExternalNetworkOff] = want
		_, err = maps.Update(ctx, cm, meta.UpdateOptions{FieldManager: constants.ApplyPatchFieldManager})
		return err
	})
}
