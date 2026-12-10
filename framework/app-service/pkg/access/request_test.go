package access

import "testing"

func TestValidateDecisionTransition(t *testing.T) {
	if err := ValidateDecisionTransition(AccessRequestDecision{Current: RequestPending, Next: RequestApproved}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateDecisionTransition(AccessRequestDecision{Current: RequestApproved, Next: RequestDenied}); err == nil {
		t.Fatal("terminal must stick")
	}
}

func TestValidateCapabilityExpansion(t *testing.T) {
	old := []HTTPRule{{Method: "GET", Path: "/state", PathType: PathTypeExact}}
	wider := []HTTPRule{{Method: "GET", Path: "/state", PathType: PathTypePrefix}}
	if err := ValidateCapabilityExpansion(old, wider, false); err == nil {
		t.Fatal("expected re-review requirement")
	}
	if err := ValidateCapabilityExpansion(old, wider, true); err != nil {
		t.Fatal(err)
	}
}

func TestCapabilityExpansionWithOverlappingRules(t *testing.T) {
	exact := HTTPRule{Method: "get", Path: "/state"}
	prefix := HTTPRule{Method: "GET", Path: "/state", PathType: PathTypePrefix}
	old := []HTTPRule{exact, prefix}
	if err := ValidateCapabilityExpansion(old, []HTTPRule{prefix}, false); err == nil {
		t.Fatal("retaining the overlapping prefix requires review")
	}
	if err := ValidateCapabilityExpansion([]HTTPRule{prefix}, []HTTPRule{prefix}, false); err != nil {
		t.Fatalf("unchanged prefix: %v", err)
	}
	if err := ValidateCapabilityExpansion(old, []HTTPRule{{Method: "GET", Path: "/state", PathType: PathTypeExact}}, false); err != nil {
		t.Fatalf("equivalent exact rule: %v", err)
	}
}
