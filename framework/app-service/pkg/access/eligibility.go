package access

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"regexp/syntax"
	"strings"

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

func allowedSources(def map[string]any, standalone bool) (map[sourceRule]struct{}, error) {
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
		if rule.kind == "AppInstance" {
			rule.account = accountName(rule.namespace, rule.account)
			// The v1alpha1 Platform selector has a closed namespace enum.
			// Other installed peers use an exact instance selector, verified
			// as a platform principal, never as an AnyUserApp candidate.
			if standalone && requestPlatform(rule.namespace, rule.application, rule.account) &&
				!platformIdentity(rule.namespace, rule.application, rule.account) {
				rule.kind = "Platform"
			}
		}
		valid := false
		switch rule.kind {
		case "AnySystemApp", "AnyUserApp":
			valid = len(fields) == 1
		case "SystemApp", "AppInstance", "Platform":
			valid = len(validation.IsDNS1123Subdomain(rule.application)) == 0 &&
				len(validation.IsDNS1123Subdomain(rule.account)) == 0 && (rule.account != "default" || rule.kind == "AppInstance" && applicationAccount(rule.namespace, rule.application))
			if rule.kind == "Platform" {
				valid = valid && len(fields) == 4 && len(validation.IsDNS1123Label(rule.namespace)) == 0 &&
					(platformIdentity(rule.namespace, rule.application, rule.account) || standalone && requestPlatform(rule.namespace, rule.application, rule.account))
			} else if rule.kind == "SystemApp" {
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
	if _, wildcard := rules[sourceRule{kind: "AnyUserApp"}]; wildcard {
		for r := range rules {
			if r.kind == "AppInstance" {
				return nil, fmt.Errorf("AnyUserApp cannot be combined with AppInstance")
			}
		}
	}
	return rules, nil
}

func (c capability) allows(source sourceRule) bool {
	if c.sources == nil {
		return source.kind != "Platform" && source.account != "default"
	}
	_, exact := c.sources[source]
	_, system := c.sources[sourceRule{kind: "AnySystemApp"}]
	_, user := c.sources[sourceRule{kind: "AnyUserApp"}]
	return exact || source.account != "default" && (system && source.kind == "SystemApp" || user && source.kind == "AppInstance")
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
	if a.PathType == "RegularExpression" && b.PathType == "RegularExpression" {
		ap, as, ax := literalBounds(a.Path)
		bp, bs, bx := literalBounds(b.Path)
		// With a single variable segment, crossing literal prefixes and
		// suffixes leave at most one candidate (e.g. /providers/status).
		if ax && bx {
			if strings.Count(ap, "/")+strings.Count(as, "/") != strings.Count(bp, "/")+strings.Count(bs, "/") {
				return false
			}
			if strings.Count(ap, "/") != strings.Count(bp, "/") {
				if len(ap) < len(bp) {
					ap, as, bp, bs = bp, bs, ap, as
				}
				if strings.Count(ap, "/") == strings.Count(bp, "/")+1 && strings.HasSuffix(ap, "/") && strings.HasPrefix(bs, "/") {
					path := strings.TrimSuffix(ap, "/") + bs
					left, e1 := regexp.MatchString(a.Path, path)
					right, e2 := regexp.MatchString(b.Path, path)
					return e1 != nil || e2 != nil || left && right
				}
			}
		}
		if (!strings.HasPrefix(ap, bp) && !strings.HasPrefix(bp, ap)) || (!strings.HasSuffix(as, bs) && !strings.HasSuffix(bs, as)) {
			return false
		}
	}
	return a.Path == b.Path || a.PathType == "RegularExpression" || b.PathType == "RegularExpression" ||
		(a.PathType == "PathPrefix" && strings.HasPrefix(b.Path, a.Path+"/")) ||
		(b.PathType == "PathPrefix" && strings.HasPrefix(a.Path, b.Path+"/"))
}

// Disjoint mandatory prefixes or suffixes prove two anchored routes cannot
// intersect. Never reason about optional, folded or alternative fragments.
func literalBounds(path string) (string, string, bool) {
	tree, err := syntax.Parse(path, syntax.Perl)
	if err != nil || tree.Op != syntax.OpConcat || len(tree.Sub) < 3 || tree.Sub[0].Op != syntax.OpBeginText || tree.Sub[len(tree.Sub)-1].Op != syntax.OpEndText {
		return "", "", false
	}
	literal := func(r *syntax.Regexp) string {
		if r.Op != syntax.OpLiteral || r.Flags&syntax.FoldCase != 0 {
			return ""
		}
		return string(r.Rune)
	}
	prefix := literal(tree.Sub[1])
	last := len(tree.Sub) - 2
	if last == 1 {
		return prefix, prefix, false
	}
	suffix := literal(tree.Sub[last])
	if suffix != "" {
		last--
	}
	single := strings.HasSuffix(prefix, "/") && (suffix == "" || strings.HasPrefix(suffix, "/"))
	for i := 2; single && i <= last; i++ {
		single = !matchesSlash(tree.Sub[i])
	}
	return prefix, suffix, single
}

func matchesSlash(r *syntax.Regexp) bool {
	switch r.Op {
	case syntax.OpEmptyMatch:
		return false
	case syntax.OpCharClass:
		for j := 0; j < len(r.Rune); j += 2 {
			if r.Rune[j] <= '/' && '/' <= r.Rune[j+1] {
				return true
			}
		}
	case syntax.OpLiteral:
		return strings.ContainsRune(string(r.Rune), '/')
	case syntax.OpConcat, syntax.OpAlternate, syntax.OpRepeat, syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpCapture:
		for _, sub := range r.Sub {
			if matchesSlash(sub) {
				return true
			}
		}
	default:
		return true
	}
	return false
}

func restrictedOverlap(left, right map[string]capability) bool {
	// Index exact paths by method. Large literal catalogs must not require
	// comparing every pair, even when each capability restricts its callers.
	exact := make(map[HTTPMatch][]capability)
	patterns := make(map[string][]capability)
	for _, c := range right {
		if c.match.PathType == "" {
			exact[c.match] = append(exact[c.match], c)
		} else {
			patterns[c.match.Method] = append(patterns[c.match.Method], c)
		}
	}
	for _, c := range left {
		if c.sources == nil {
			continue
		}
		if c.match.PathType != "" {
			for _, other := range right {
				if c.conflicts(other) {
					return true
				}
			}
			continue
		}
		for _, other := range exact[c.match] {
			if c.conflicts(other) {
				return true
			}
		}
		for _, other := range patterns[c.match.Method] {
			if c.conflicts(other) {
				return true
			}
		}
	}
	return false
}

// Catalog is a reconciler snapshot. Never enumerate it on an authorization request.
type Catalog struct {
	Sets, Policies, Requests map[string]*unstructured.Unstructured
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
		if stringAt(other, "spec", "target", "namespace") != target.Namespace {
			continue
		}
		if stringAt(other, "spec", "target", "service") != target.Service || stringAt(other, "spec", "target", "portName") != target.PortName {
			receiver, err := PublishedReceiver(other)
			if err != nil || receiver.NamespaceUID != target.NamespaceUID || receiver.WorkloadUID != target.WorkloadUID || receiver.TargetPort != target.TargetPort {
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
