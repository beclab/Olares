package access

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kt "k8s.io/client-go/testing"
)

// Exercise the approval and issuance protocol with independent writers.
func (r Registry) approve(ctx context.Context, a Application, rec Receipt, approver types.UID, now time.Time) error {
	req, err := r.currentRequest(ctx, a.Request)
	if err != nil {
		return err
	}
	a.Request = req
	digest, err := a.Scope()
	if err != nil || digest != rec.Scope || rec.ApproverUID != approver || approver == "" || rec.Reference == "" {
		return fmt.Errorf("approval scope changed")
	}
	if stringAt(req, "status", "decision", "outcome") != "" {
		prior, err := decision(req)
		if err != nil || prior != rec || !a.Approved(rec, approver, now) {
			return fmt.Errorf("decision is final")
		}
		return nil
	}
	d := map[string]any{"outcome": "Approved", "receiptRef": rec.Reference, "approverUID": string(approver), "scopeDigest": hex.EncodeToString(digest[:])}
	if err = unstructured.SetNestedMap(req.Object, d, "status", "decision"); err != nil {
		return err
	}
	if !a.Approved(rec, approver, now) {
		return fmt.Errorf("approval expired")
	}
	_, err = r.status(ctx, "appaccessrequests", req, "decision", d)
	return err
}

func (r Registry) issueOnce(ctx context.Context, a Application, approver types.UID, now time.Time) error {
	req, err := r.currentRequest(ctx, a.Request)
	if err != nil {
		return err
	}
	a.Request = req
	rec, err := decision(req)
	if err != nil {
		return err
	}
	want, err := a.Issue(rec, approver, now, nil)
	if err != nil {
		return err
	}
	if stringAt(req, "status", "issuance", "phase") != "" {
		issued, err := Issued(req)
		if err != nil {
			return err
		}
		live, err := r.Read(ctx, "appaccesspolicies", want.GetName())
		if err != nil {
			return err
		}
		_, err = a.InstanceScope(live, issued, approver, now)
		return err
	}
	// A lost create response is never permission to adopt a namesake.
	reserved, err := r.status(ctx, "appaccessrequests", req, "issuance", map[string]any{"phase": "Reserved"})
	if err != nil {
		return err
	}
	live, err := r.create(ctx, "appaccesspolicies", want)
	if err != nil {
		return err
	}
	_, err = r.status(ctx, "appaccessrequests", reserved, "issuance", map[string]any{"phase": "Bound", "policyUID": string(live.GetUID())})
	return err
}

func (r Registry) revoke(ctx context.Context, request *unstructured.Unstructured) error {
	req, err := r.currentRequest(ctx, request)
	if err != nil {
		return err
	}
	phase := stringAt(req, "status", "issuance", "phase")
	if phase == "" {
		return fmt.Errorf("missing issuance reservation")
	}
	pinned := stringAt(req, "status", "issuance", "policyUID")
	if phase != "Revoked" {
		state := map[string]any{"phase": "Revoked"}
		if pinned != "" {
			state["policyUID"] = pinned
		}
		if _, err = r.status(ctx, "appaccessrequests", req, "issuance", state); err != nil {
			return err
		}
	}
	if pinned == "" {
		return nil
	}
	p, err := r.Read(ctx, "appaccesspolicies", "request-"+string(req.GetUID()))
	if err != nil || p == nil {
		return err
	}
	if string(p.GetUID()) != pinned {
		return fmt.Errorf("issued policy replaced")
	}
	if stringAt(p, "spec", "desiredState") == "Revoked" {
		return nil
	}
	if err = unstructured.SetNestedField(p.Object, "Revoked", "spec", "desiredState"); err != nil {
		return err
	}
	_, err = r.resource("appaccesspolicies").Update(ctx, p, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
	return err
}

func TestDecisionLifecycle(t *testing.T) {
	ctx := t.Context()
	r, k, dc := testRegistry(t)
	a, receipt, now := applicationFixture(t)
	issued := func() (Issuance, error) {
		req, err := r.currentRequest(ctx, a.Request)
		require.NoError(t, err)
		return Issued(req)
	}
	pending := a.Request.DeepCopy()
	delete(pending.Object, "status")
	require.NoError(t, dc.Tracker().Add(pending))
	approve := func(receipt Receipt) error { return r.approve(ctx, a, receipt, "approver", now) }
	issue := func() error { return r.issueOnce(ctx, a, "approver", now) }
	require.Error(t, issue())
	require.Error(t, r.revoke(ctx, a.Request))
	require.NoError(t, approve(receipt))
	require.NoError(t, approve(receipt))
	other := receipt
	other.Reference = "other"
	require.Error(t, approve(other))
	other.Scope[0]++
	require.Error(t, approve(other))
	require.NoError(t, issue())
	record, err := issued()
	require.NoError(t, err)
	require.Equal(t, receipt, record.Receipt)
	require.EqualValues(t, "new-request-req", record.PolicyUID)
	k.ClearActions()
	dc.ClearActions()
	require.NoError(t, issue())
	for _, a := range append(k.Actions(), dc.Actions()...) {
		require.Equal(t, "get", a.GetVerb())
	}
	fail := errors.New("offline")
	dc.PrependReactor("update", "appaccesspolicies", func(kt.Action) (bool, runtime.Object, error) { return fail != nil, nil, fail })
	require.ErrorIs(t, r.revoke(ctx, a.Request), fail)
	require.Error(t, issue())
	record, err = issued()
	require.NoError(t, err)
	require.True(t, record.Revoked)
	fail = nil
	require.NoError(t, r.revoke(ctx, a.Request))
	require.NoError(t, r.revoke(ctx, a.Request))
	p, err := r.Read(ctx, "appaccesspolicies", "request-req")
	require.NoError(t, err)
	state, _, _ := unstructured.NestedString(p.Object, "spec", "desiredState")
	require.Equal(t, "Revoked", state)
	require.Error(t, issue())
	require.NoError(t, r.resource("appaccesspolicies").Delete(ctx, p.GetName(), metav1.DeleteOptions{}))
	require.Error(t, issue())
	require.NoError(t, r.revoke(ctx, a.Request))
	require.NoError(t, unstructured.SetNestedField(a.Request.Object, "Withdrawn", "status", "decision", "outcome"))
	_, err = r.resource("appaccessrequests").UpdateStatus(ctx, a.Request, metav1.UpdateOptions{})
	require.NoError(t, err)
	require.Error(t, approve(receipt))
	require.Error(t, issue())
}

func TestInterruptedIssuance(t *testing.T) {
	ctx := t.Context()
	r, _, dc := testRegistry(t)
	a, receipt, now := applicationFixture(t)
	pending := a.Request.DeepCopy()
	delete(pending.Object, "status")
	require.NoError(t, dc.Tracker().Add(pending))
	require.NoError(t, r.approve(ctx, a, receipt, "approver", now))
	var creates int
	dc.PrependReactor("create", "appaccesspolicies", func(kt.Action) (bool, runtime.Object, error) {
		creates++
		return true, nil, errors.New("timeout")
	})
	for range 2 {
		require.Error(t, r.issueOnce(ctx, a, "approver", now))
	}
	require.Equal(t, 1, creates)
	require.NoError(t, r.revoke(ctx, a.Request))
	require.Error(t, r.issueOnce(ctx, a, "approver", now))
	require.Equal(t, 1, creates)
	a.Request.SetUID("new")
	require.Error(t, r.approve(ctx, a, receipt, "approver", now))
	require.Error(t, r.issueOnce(ctx, a, "approver", now))
}
