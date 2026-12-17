package access

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

// ErrSourceNotAllowed is a definitive denial, not a transient read failure.
var ErrSourceNotAllowed = errors.New("source not eligible for capability")

// A selector limits eligibility; it never replaces the live Application,
// workload, ServiceAccount and installation UID checks.
type sourceRule struct {
	kind, application, account, namespace string
}

type capability struct {
	match   HTTPMatch
	sources map[sourceRule]struct{}
}

func allowedSources(def map[string]any) (map[sourceRule]struct{}, error) {
	raw, present := def["allowedSources"]
	if !present {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return nil, fmt.Errorf("allowedSources must be a non-empty list")
	}
	rules := make(map[sourceRule]struct{}, len(items))
	for _, item := range items {
		fields, _ := item.(map[string]any)
		rule := sourceRule{}
		rule.kind, _ = fields["type"].(string)
		rule.application, _ = fields["application"].(string)
		rule.account, _ = fields["serviceAccount"].(string)
		rule.namespace, _ = fields["namespace"].(string)
		valid := false
		switch rule.kind {
		case "AnySystemApp":
			valid = len(fields) == 1
		case "SystemApp", "AppInstance":
			valid = len(validation.IsDNS1123Subdomain(rule.application)) == 0 &&
				len(validation.IsDNS1123Subdomain(rule.account)) == 0 && rule.account != "default"
			if rule.kind == "SystemApp" {
				valid = valid && len(fields) == 3
			} else {
				valid = valid && len(fields) == 4 && len(validation.IsDNS1123Label(rule.namespace)) == 0
			}
		}
		if _, duplicate := rules[rule]; !valid || duplicate {
			return nil, fmt.Errorf("invalid or duplicate allowed source")
		}
		rules[rule] = struct{}{}
	}
	return rules, nil
}

func (c capability) allows(source sourceRule) bool {
	if c.sources == nil {
		return true
	}
	_, exact := c.sources[source]
	_, system := c.sources[sourceRule{kind: "AnySystemApp"}]
	return exact || (system && source.kind == "SystemApp")
}

// Multiple capability names or catalogs can feed one mesh listener. Do not
// merge identities for routes with different eligibility. Regex intersection
// is not proven here, so conservatively reject ambiguous pairs.
func (c capability) conflicts(other capability) bool {
	a, b := c.match, other.match
	if a.Method != b.Method || maps.Equal(c.sources, other.sources) {
		return false
	}
	// For a literal and an anchored RE2 expression the intersection can
	// be decided exactly. Otherwise remain conservative on patterns.
	if a.PathType == "RegularExpression" && b.PathType == "" {
		ok, err := regexp.MatchString(a.Path, b.Path)
		return err != nil || ok
	}
	if b.PathType == "RegularExpression" && a.PathType == "" {
		ok, err := regexp.MatchString(b.Path, a.Path)
		return err != nil || ok
	}
	return a.Path == b.Path || a.PathType == "RegularExpression" || b.PathType == "RegularExpression" ||
		(a.PathType == "PathPrefix" && strings.HasPrefix(b.Path, a.Path+"/")) ||
		(b.PathType == "PathPrefix" && strings.HasPrefix(a.Path, b.Path+"/"))
}

func restrictedOverlap(left, right map[string]capability) bool {
	// Legacy unrestricted catalogs require no pairwise comparisons.
	for _, c := range left {
		if c.sources == nil {
			continue
		}
		for _, other := range right {
			if c.conflicts(other) {
				return true
			}
		}
	}
	return false
}

// CheckSources checks the destination, including aliases for the same workload port.
// Pending objects must never displace a published catalog.
func (c Catalog) CheckSources(set *unstructured.Unstructured, target Receiver) error {
	index, err := capabilityIndex(set)
	if err != nil {
		return err
	}
	if restrictedOverlap(index, index) {
		return fmt.Errorf("conflicting source restrictions in %s", set.GetName())
	}
	for name, other := range c.Sets {
		if name == set.GetName() || (Published(set) && !Published(other)) {
			continue
		}
		if stringAt(other, "spec", "target", "namespace") != target.Namespace ||
			stringAt(other, "spec", "target", "service") != target.Service {
			continue
		}
		if stringAt(other, "spec", "target", "portName") != target.PortName {
			receiver, err := PublishedReceiver(other)
			if err != nil || receiver.TargetPort != target.TargetPort {
				continue
			}
		}
		peer, err := capabilityIndex(other)
		if err != nil {
			return err
		}
		if restrictedOverlap(index, peer) || restrictedOverlap(peer, index) {
			return fmt.Errorf("conflicting source restrictions in %s and %s", set.GetName(), name)
		}
	}
	return nil
}

func (r Registry) checkSources(ctx context.Context, set *unstructured.Unstructured, target Receiver) bool {
	list, err := r.resource("appcapabilitysets").List(ctx, metav1.ListOptions{})
	if err != nil || list == nil || list.GetContinue() != "" {
		return false
	}
	c := Catalog{Sets: make(map[string]*unstructured.Unstructured, len(list.Items))}
	for j := range list.Items {
		other := &list.Items[j]
		if !Current(other, "AppCapabilitySet") {
			return false
		}
		c.Sets[other.GetName()] = other
	}
	return c.CheckSources(set, target) == nil
}
