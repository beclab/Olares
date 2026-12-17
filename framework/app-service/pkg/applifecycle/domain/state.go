// Package domain is the pure core of the application-lifecycle state machine.
//
// This package MUST NOT import any of the following, directly or transitively:
//
//   - sigs.k8s.io/controller-runtime/pkg/client
//   - k8s.io/client-go (except the CRD type re-exports via appsv1)
//   - helm.sh/helm/v3
//   - github.com/nats-io/nats.go
//
// The only Kubernetes-adjacent import allowed is the CRD type package
// (github.com/beclab/api/api/app.bytetrade.io/v1alpha1) because
// ApplicationManager / ApplicationManagerStatus / OpRecord are our domain
// aggregate root and are needed to express PatchAM effects. See CONTRACT.md
// for the full list of handler rules.
package domain

import (
	appsv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/api/pkg/applifecycle"
)

// State is a type alias for the CRD state enum. Kept as an alias so
// handlers and adapters can pass values freely between domain and CRD
// boundaries without conversion.
type State = appsv1.ApplicationManagerState

// OpType is a type alias for the CRD operation enum. Same rationale as
// State.
type OpType = appsv1.OpType

// InitialState represents an ApplicationManager that has just been created
// and has not been written by the state machine yet. handler_installer_install.go
// writes Pending against this sentinel via apputils.UpdateAppMgrStatus.
const InitialState State = ""

// AllStates enumerates every declared state, plus the empty sentinel. The
// states come from the shared table in github.com/beclab/api/pkg/applifecycle,
// which is where a state is added or removed.
var AllStates = append([]State{InitialState}, applifecycle.States()...)

// AllOps enumerates every declared operation type.
var AllOps = applifecycle.Ops()
