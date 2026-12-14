package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Internal Gateway routes have a per-grant Host and two different identities.
// Only direct receiver matches have no Host, headers, filters or query terms.
func sharedDirect(p PolicySpec) bool {
	return p.RouteMode == RouteModeDirect && p.ServerID != "" && p.ProjectionID != "" && p.Namespace != internalNamespace
}

func normalized(rule HTTPRule) HTTPRule {
	rule.Method = strings.ToUpper(rule.Method)
	if rule.PathType == "" {
		rule.PathType = PathTypeExact
	}
	return rule
}

func matchID(server string, rule HTTPRule) string {
	data, _ := json.Marshal(struct {
		Parent string
		Match  HTTPRule
	}{server, normalized(rule)})
	return fmt.Sprintf("match-%x", sha256.Sum256(data))[:38]
}

func overlaps(a, b HTTPRule) bool {
	a, b = normalized(a), normalized(b)
	if a.Method != b.Method || a == b {
		return false
	}
	if a.PathType == PathTypeRegularExpression || b.PathType == PathTypeRegularExpression {
		return true
	}
	prefix := func(a, b HTTPRule) bool {
		return a.PathType == PathTypePrefix && strings.HasPrefix(b.Path+"/", strings.TrimSuffix(a.Path, "/")+"/")
	}
	return prefix(a, b) || prefix(b, a)
}

// Render a separate authorization per (grant, match), never a product of the
// union of principals and the union of paths. Equal matches share one route.
func directObjects(p PolicySpec) ([]linkerdObjects, error) {
	if !sharedDirect(p) {
		return nil, fmt.Errorf("expected a direct workload binding")
	}
	if err := ValidateHTTPRules(p.Rules); err != nil {
		return nil, err
	}
	if err := ValidateManagedObjectBudget(3 + 2*len(p.Rules)); err != nil {
		return nil, err
	}
	var out []linkerdObjects
	for i, r := range p.Rules {
		for _, prior := range p.Rules[:i] {
			if normalized(prior) == normalized(r) || overlaps(prior, r) {
				return nil, fmt.Errorf("ambiguous permission on %s", p.ServerID)
			}
		}
		single := p
		single.Rules = []HTTPRule{r}
		plan, err := CompilePolicy(single, true)
		if err != nil {
			return nil, err
		}
		if len(p.Rules) > 1 {
			plan.AuthorizationPolicyName = p.ProjectionID + "-" + plan.HTTPRouteName[6:26] + "-authz"
		}
		o, err := renderLinkerd(plan, single)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

func pruneDirectAllows(ctx context.Context, c client.Client, p PolicySpec, keep map[string]bool) error {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(authorizationGVK.GroupVersion().WithKind("AuthorizationPolicyList"))
	if err := c.List(ctx, &list, client.InNamespace(p.Namespace), client.MatchingLabels{ManagedByLabel: ManagedByAccessPolicy, PolicyNameLabel: p.ProjectionID}); err != nil {
		return err
	}
	var result error
	for i := range list.Items {
		o := &list.Items[i]
		if keep[o.GetName()] {
			continue
		}
		if !strings.HasPrefix(o.GetName(), p.ProjectionID+"-") || !strings.HasSuffix(o.GetName(), "-authz") || len(o.GetOwnerReferences()) != 0 {
			result = errors.Join(result, fmt.Errorf("unrecognized receiver permission %s", o.GetName()))
			continue
		}
		marker := projection(authorizationGVK, p.Namespace, o.GetName(), p.ProjectionID, nil)
		marker.Delete = true
		result = errors.Join(result, applyProjections(ctx, c, []DesiredObject{marker}))
	}
	return result
}

func (b boundPolicy) publishDirect(ctx context.Context, c client.Client) error {
	groups, err := directObjects(b.policy)
	if err != nil {
		return errors.Join(err, pruneDirectAllows(ctx, c, b.policy, nil))
	}
	wanted := map[string]bool{}
	base := []DesiredObject{groups[0].server, groups[0].identity}
	var grants []DesiredObject
	for _, o := range groups {
		base = append(base, o.route)
		grants = append(grants, o.authorization)
		wanted[o.authorization.Name] = true
	}
	if err = pruneDirectAllows(ctx, c, b.policy, wanted); err != nil {
		return err
	}
	if err = applyProjections(ctx, c, base); err != nil {
		return errors.Join(err, pruneDirectAllows(ctx, c, b.policy, nil))
	}
	for _, o := range groups {
		ok, e := routeReady(ctx, c, o.route, "policy.linkerd.io", "Server", b.policy.Namespace, o.server.Name, "")
		if e != nil || !ok {
			return errors.Join(e, fmt.Errorf("target route is not accepted for its current generation"), pruneDirectAllows(ctx, c, b.policy, nil))
		}
	}
	if err = b.stillActive(ctx, c); err == nil {
		err = applyProjections(ctx, c, grants)
	}
	if err != nil {
		return errors.Join(err, pruneDirectAllows(ctx, c, b.policy, nil))
	}
	return nil
}

// Rebuild target ownership from persisted approvals on each elected pass.
// A newly discovered overlap quarantines both sides before either can write.
func checkDirectTargets(ctx context.Context, c client.Client, policies []unstructured.Unstructured) (map[string]bool, error) {
	type contribution struct {
		p    PolicySpec
		rule HTTPRule
	}
	byServer := map[string][]contribution{}
	blocked := map[string]bool{}
	grants := map[string]PolicySpec{}
	for i := range policies {
		u := &policies[i]
		if u.GetDeletionTimestamp() != nil || objectMap(u.Object, "spec", "binding", "systemRuleRef") != nil {
			continue
		}
		b, err := readBinding(u)
		if err != nil || b.policy.DesiredState != DesiredActive || !sharedDirect(b.policy) {
			continue
		}
		grants[b.uid] = b.policy
		if err = b.resolve(ctx, c); err != nil {
			blocked[b.policy.ProjectionID] = true
			continue
		}
		if _, err = directObjects(b.policy); err != nil {
			blocked[b.policy.ProjectionID] = true
			continue
		}
		p := b.policy
		for _, rule := range p.Rules {
			for _, peer := range byServer[p.ServerID] {
				if overlaps(rule, peer.rule) {
					blocked[p.ProjectionID] = true
					blocked[peer.p.ProjectionID] = true
				}
			}
			byServer[p.ServerID] = append(byServer[p.ServerID], contribution{p, rule})
		}
	}
	var pending error
	for _, p := range grants {
		if blocked[p.ProjectionID] {
			pending = errors.Join(pending, pruneDirectAllows(ctx, c, p, nil))
		}
	}
	if pending != nil {
		return blocked, pending
	}
	keep := map[client.ObjectKey]bool{}
	for server, group := range byServer {
		for _, entry := range group {
			if !blocked[entry.p.ProjectionID] {
				keep[client.ObjectKey{Namespace: entry.p.Namespace, Name: matchID(server, entry.rule)}] = true
			}
		}
	}
	var routes unstructured.UnstructuredList
	routes.SetGroupVersionKind(routeGVK.GroupVersion().WithKind("HTTPRouteList"))
	if err := c.List(ctx, &routes, client.MatchingLabels{ManagedByLabel: ManagedByAccessPolicy}); err != nil {
		return blocked, err
	}
	for i := range routes.Items {
		o := &routes.Items[i]
		owner := o.GetLabels()[PolicyNameLabel]
		if !strings.HasPrefix(owner, "workload-") || !strings.HasPrefix(o.GetName(), "match-") || keep[client.ObjectKeyFromObject(o)] {
			continue
		}
		parents, _, _ := unstructured.NestedSlice(o.Object, "spec", "parentRefs")
		if len(parents) != 1 || len(o.GetOwnerReferences()) != 0 {
			continue
		}
		parent, _ := parents[0].(map[string]any)
		if parent["name"] != owner+"-server" || parent["kind"] != "Server" || parent["group"] != "policy.linkerd.io" {
			continue
		}
		marker := projection(routeGVK, o.GetNamespace(), o.GetName(), owner, nil)
		marker.Delete = true
		pending = errors.Join(pending, applyProjections(ctx, c, []DesiredObject{marker}))
	}
	return blocked, pending
}
