package access

import (
	"fmt"
	"strings"
)

const (
	RequestPending   = "Pending"
	RequestApproved  = "Approved"
	RequestDenied    = "Denied"
	RequestWithdrawn = "Withdrawn"
	RequestExpired   = "Expired"
)

// AccessRequestDecision is a terminal or pending decision on AppAccessRequest.
type AccessRequestDecision struct {
	Current string
	Next    string
}

// ValidateDecisionTransition enforces one-shot terminal transitions for confirm/review.
func ValidateDecisionTransition(d AccessRequestDecision) error {
	cur := d.Current
	if cur == "" {
		cur = RequestPending
	}
	next := d.Next
	switch cur {
	case RequestPending:
		switch next {
		case RequestApproved, RequestDenied, RequestWithdrawn, RequestExpired:
			return nil
		default:
			return fmt.Errorf("pending request cannot transition to %q", next)
		}
	case RequestApproved, RequestDenied, RequestWithdrawn, RequestExpired:
		if next != cur {
			return fmt.Errorf("terminal state %q cannot change to %q", cur, next)
		}
		return nil
	default:
		return fmt.Errorf("unknown request state %q", cur)
	}
}

// ValidateCapabilityExpansion requires re-review when match scope widens.
func ValidateCapabilityExpansion(oldRules, newRules []HTTPRule, reReviewed bool) error {
	if err := ValidateHTTPRules(newRules); err != nil {
		return err
	}
	if !reReviewed && scopeWidened(oldRules, newRules) {
		return fmt.Errorf("widening path match requires artifact re-review and user re-confirmation")
	}
	return nil
}

func scopeWidened(oldRules, newRules []HTTPRule) bool {
	if len(newRules) > len(oldRules) {
		return true
	}
	normalize := func(rule HTTPRule) HTTPRule {
		rule.Method = strings.ToUpper(rule.Method)
		if rule.PathType == "" {
			rule.PathType = PathTypeExact
		}
		return rule
	}
	old := make(map[HTTPRule]struct{}, len(oldRules))
	for _, rule := range oldRules {
		old[normalize(rule)] = struct{}{}
	}
	for _, rule := range newRules {
		match := normalize(rule)
		if _, known := old[match]; !known {
			return true
		}
		if match.PathType == PathTypePrefix || match.PathType == PathTypeRegularExpression {
			// Retaining a broader match alongside a former exact match requires review.
			match.PathType = PathTypeExact
			if _, hadExact := old[match]; hadExact {
				return true
			}
		}
	}
	return false
}
