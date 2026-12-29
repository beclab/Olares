package access

import (
	"encoding/hex"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

func decision(req *unstructured.Unstructured) (Receipt, error) {
	var rec Receipt
	rec.ApproverUID = types.UID(stringAt(req, "status", "decision", "approverUID"))
	rec.Reference = stringAt(req, "status", "decision", "receiptRef")
	raw, err := hex.DecodeString(stringAt(req, "status", "decision", "scopeDigest"))
	if err != nil || len(raw) != len(rec.Scope) || rec.Reference == "" || rec.ApproverUID == "" {
		return Receipt{}, fmt.Errorf("invalid approval receipt")
	}
	copy(rec.Scope[:], raw)
	return rec, nil
}

// Issued reads one atomic request snapshot. Recheck scope and revocation before use.
func Issued(req *unstructured.Unstructured) (Issuance, error) {
	if !Current(req, "AppAccessRequest") || stringAt(req, "status", "decision", "outcome") != "Approved" {
		return Issuance{}, fmt.Errorf("missing request")
	}
	rec, err := decision(req)
	if err != nil {
		return Issuance{}, err
	}
	phase := stringAt(req, "status", "issuance", "phase")
	uid := types.UID(stringAt(req, "status", "issuance", "policyUID"))
	if phase != "Revoked" && (phase != "Bound" || uid == "") {
		return Issuance{}, fmt.Errorf("uncommitted issuance")
	}
	return Issuance{Receipt: rec, PolicyUID: uid, Revoked: phase == "Revoked"}, nil
}
