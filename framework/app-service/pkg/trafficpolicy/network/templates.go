// Package network compiles the release's native NetworkPolicy templates.
// Only the executor writes the resulting objects.
package network

import (
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/netip"
	"path"
	"slices"
	"strings"

	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

//go:embed templates
var templates embed.FS

const (
	GatewayIngress  = "app-gateway-incluster-caller-ingress-np"
	UpstreamIngress = "app-gateway-shared-ingress-np"
	ProxyIngress    = "shared-linkerd-mesh-ingress-np"
	KeysIngress     = "allow-app-gateway-caller-jwt-jwks"
	SameNamespace   = "same-namespace"
)

type Catalog struct {
	profiles   map[string]policyProfile
	policies   map[string]net.NetworkPolicy
	components map[string][]net.NetworkPolicy
	Digest     string
}

func Load() (*Catalog, error) { return load(templates) }

func digest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	} // only typed API values and strings
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func load(files fs.FS) (*Catalog, error) {
	c := &Catalog{profiles: required, policies: make(map[string]net.NetworkPolicy)}
	err := fs.WalkDir(files, "templates", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		raw, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		var p net.NetworkPolicy
		if err = yaml.UnmarshalStrict(raw, &p); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		key := path.Join(p.Namespace, p.Name)
		_, known := required[key]
		if _, dup := c.policies[key]; dup || !known || path.Base(name) != p.Name+".yaml" ||
			(p.Namespace != "" && name != "templates/static/"+key+".yaml") || strings.Contains(string(raw), "\n---") {
			return fmt.Errorf("unexpected or duplicate template %s", name)
		}
		if err = validate(&p); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		c.policies[key] = p
		return nil
	})
	if err != nil {
		return nil, err
	}
	for k := range required {
		if _, ok := c.policies[k]; !ok {
			return nil, fmt.Errorf("missing template %s", k)
		}
	}
	c.Digest = digest(c.policies)
	return c, nil
}

func validate(p *net.NetworkPolicy) error {
	if p.APIVersion != net.SchemeGroupVersion.String() || p.Kind != "NetworkPolicy" || len(validation.IsDNS1123Subdomain(p.Name)) != 0 ||
		len(p.OwnerReferences)+len(p.Finalizers)+len(p.Annotations)+len(p.Labels) > 0 || p.UID != "" || p.ResourceVersion != "" {
		return fmt.Errorf("invalid template metadata")
	}
	return validateSpec(p)
}

func validateSpec(p *net.NetworkPolicy) error {
	s := p.Spec
	if _, err := meta.LabelSelectorAsSelector(&s.PodSelector); err != nil {
		return err
	}
	if !ingressOnly(s) {
		return fmt.Errorf("only ingress policies are supported")
	}
	for _, r := range s.Ingress {
		if p.Name == "middleware-np" && len(r.From) == 0 && len(r.Ports) == 0 {
			continue
		} // existing middleware baseline
		if err := checkRule(r.From, r.Ports); err != nil {
			return err
		}
	}
	return nil
}

func checkRule(peers []net.NetworkPolicyPeer, ports []net.NetworkPolicyPort) error {
	if len(peers) == 0 {
		return fmt.Errorf("unrestricted peer list")
	}
	for _, p := range peers {
		if p.IPBlock != nil {
			prefix, err := netip.ParsePrefix(p.IPBlock.CIDR)
			if err != nil || p.NamespaceSelector != nil || p.PodSelector != nil {
				return fmt.Errorf("invalid IP block")
			}
			for _, x := range p.IPBlock.Except {
				sub, err := netip.ParsePrefix(x)
				if err != nil || !prefix.Contains(sub.Addr()) || sub.Bits() <= prefix.Bits() {
					return fmt.Errorf("invalid exception")
				}
			}
		} else if p.NamespaceSelector == nil && p.PodSelector == nil {
			return fmt.Errorf("empty peer")
		}
		for _, sel := range []*meta.LabelSelector{p.NamespaceSelector, p.PodSelector} {
			if sel != nil {
				if _, err := meta.LabelSelectorAsSelector(sel); err != nil {
					return err
				}
			}
		}
	}
	for _, p := range ports {
		if p.Protocol != nil && !slices.Contains([]string{"TCP", "UDP", "SCTP"}, string(*p.Protocol)) || p.Port == nil {
			return fmt.Errorf("invalid transport port")
		}
		if p.Port.Type == intstr.String && p.EndPort == nil && len(validation.IsValidPortName(p.Port.StrVal)) == 0 {
			continue
		}
		if p.Port.Type != intstr.Int || p.Port.IntVal < 1 || p.Port.IntVal > 65535 ||
			p.EndPort != nil && (*p.EndPort < p.Port.IntVal || *p.EndPort > 65535) {
			return fmt.Errorf("invalid transport port")
		}
	}
	return nil
}

// Copy before binding runtime inputs. Never mutate a shared selector map.
func (c *Catalog) fixed(ns string, jwksPort int32) ([]net.NetworkPolicy, error) {
	var out []net.NetworkPolicy
	for k := range required {
		v := c.policies[k]
		if ns == "" || v.Namespace != ns {
			continue
		}
		p := v.DeepCopy()
		if p.Name == KeysIngress {
			if !validJWKSPort(jwksPort) {
				return nil, fmt.Errorf("invalid JWKS port")
			}
			p.Spec.Ingress[0].Ports[0].Port.IntVal = jwksPort
		}
		out = append(out, *p)
	}
	for i := range c.components[ns] {
		// Only adopted Helm grants need a name distinct from the original.
		p := c.components[ns][i].DeepCopy()
		p.Name = componentPrefix + p.Name
		out = append(out, *p)
	}
	return out, nil
}
