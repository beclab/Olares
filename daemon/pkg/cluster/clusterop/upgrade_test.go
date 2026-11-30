package clusterop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/beclab/Olares/daemon/pkg/cluster/inventory"
	"github.com/beclab/Olares/daemon/pkg/cluster/nodestatus"
)

// upgradeHarness drives a whole cluster upgrade with no cluster, no network,
// no clock and no olares-cli.
type upgradeHarness struct {
	t    *testing.T
	deps Deps

	mu sync.Mutex
	// started records every (node, stage) the orchestrator dispatched, in
	// order, which is what the ordering assertions read.
	started []string
	// stageStates is the state each (node, stage) reports.
	stageStates map[string]*UpgradeStageState
	// failAt makes one (node, stage) fail.
	failAt map[string]bool
	// unreachable makes a node refuse to accept a stage at all.
	unreachable map[string]bool
	// startFailsLeft is how many more times Start on this node should fail
	// with a transport error before answering. Distinct from unreachable:
	// that one also fails the readiness probe, so the upgrade never reaches
	// dispatch.
	startFailsLeft map[string]int
	// startAlwaysFails keeps Start on this node returning a transport error.
	startAlwaysFails map[string]bool
	// startAttempts counts Start calls per node, including the ones that
	// failed.
	startAttempts map[string]int
	// restartOnce makes a node report, once, that its own stage restarted the
	// olaresd running it — what node-prepare and reboot-nodes really do.
	restartOnce map[string]bool
	// restartPending is the half of that the status read answers with.
	restartPending map[string]bool
	// goingDown, by node name, makes that node's stage record say the machine
	// is on its way down — what a node whose GPU driver changed reports.
	goingDown map[string]bool
	// observed is what the cluster reports about each node, for the stages
	// that wait for machines to come back.
	observed map[string]inventory.Observation
	// readiness overrides what a node answers the readiness probe with. An
	// olaresd from before upgrade stages existed serves no such route, which
	// is expressed here as an error rather than a negative answer.
	readiness map[string]UpgradeReadiness

	plan UpgradePlan

	// onStart, when set, runs while a node is inside a stage. It is how a test
	// observes how many of them are in there at the same time.
	onStart func(node, stage string)
}

// readyOn is what a node running this version's olaresd and olares-cli answers.
func readyOn(version string) UpgradeReadiness {
	return UpgradeReadiness{Supported: true, CLIVersion: version, DaemonVersion: version, Bootstrap: true}
}

func stageKey(node, stage string) string { return node + "/" + stage }

func newUpgradeHarness(t *testing.T, plan UpgradePlan, nodes []inventory.Node) *upgradeHarness {
	t.Helper()
	h := &upgradeHarness{
		t:                t,
		stageStates:      map[string]*UpgradeStageState{},
		failAt:           map[string]bool{},
		unreachable:      map[string]bool{},
		startFailsLeft:   map[string]int{},
		startAlwaysFails: map[string]bool{},
		startAttempts:    map[string]int{},
		readiness:        map[string]UpgradeReadiness{},
		restartOnce:      map[string]bool{},
		restartPending:   map[string]bool{},
		goingDown:        map[string]bool{},
		observed:         map[string]inventory.Observation{},
		plan:             plan,
	}

	start := func(node string, req UpgradeStageRequest) (UpgradeStageState, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.startAttempts[node]++
		if h.startAlwaysFails[node] {
			return UpgradeStageState{}, errors.New("node did not answer")
		}
		if n := h.startFailsLeft[node]; n > 0 {
			h.startFailsLeft[node] = n - 1
			return UpgradeStageState{}, errors.New("node did not answer")
		}
		if h.unreachable[node] {
			return UpgradeStageState{}, errors.New("node did not answer")
		}
		key := stageKey(node, req.Stage)
		if existing, ok := h.stageStates[key]; ok && existing.Phase == UpgradeStagePhaseSucceeded {
			return *existing, nil
		}
		h.started = append(h.started, key)
		ranOn := h.observed[node].BootID
		if h.restartOnce[key] {
			// Accepted and then interrupted: the stage took the daemon that
			// was running it down with it.
			delete(h.restartOnce, key)
			h.restartPending[key] = true
			state := &UpgradeStageState{
				OperationID: req.OperationID, Stage: req.Stage,
				Version: req.Version, Phase: UpgradeStagePhaseRunning,
			}
			h.stageStates[key] = state
			return *state, nil
		}
		if h.onStart != nil {
			h.mu.Unlock()
			h.onStart(node, req.Stage)
			h.mu.Lock()
		}

		state := &UpgradeStageState{
			OperationID:    req.OperationID,
			Stage:          req.Stage,
			Version:        req.Version,
			Phase:          UpgradeStagePhaseSucceeded,
			RestartPending: h.goingDown[node],
		}
		if state.RestartPending {
			// The boot it ran on, which is what the control node proves a
			// restart against.
			state.BootID = ranOn
		}
		if h.failAt[key] {
			state.Phase = UpgradeStagePhaseFailed
			state.Code = CodeStageFailed
		}
		h.stageStates[key] = state
		return *state, nil
	}

	h.deps = Deps{
		Inventory: func(context.Context) ([]inventory.Node, error) { return nodes, nil },
		Observe: func(context.Context) (map[string]inventory.Observation, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if len(h.observed) == 0 {
				return nil, nil
			}
			out := make(map[string]inventory.Observation, len(h.observed))
			for k, v := range h.observed {
				out[k] = v
			}
			return out, nil
		},
		// Required by the power operations this manager also serves; an
		// upgrade never reaches it, and says so if it does.
		Inspect: func(context.Context, inventory.Node, Credentials) (nodestatus.Status, error) {
			t.Error("an upgrade read a node's status instead of its readiness")
			return nodestatus.Status{}, nil
		},
		LocalPowerSupport: func(Type) error { return nil },
		HostBootID:        func() (string, error) { return "boot", nil },
		PowerSelf: func(context.Context, Type) error {
			t.Error("an upgrade powered a machine")
			return nil
		},
		Dispatch: func(context.Context, []inventory.Node, PeerRequest, Credentials) []DispatchOutcome {
			t.Error("an upgrade dispatched a power command")
			return nil
		},

		Upgrade: &UpgradeDeps{
			CheckSource: func(context.Context) error { return nil },
			Plan:        func(context.Context) (UpgradePlan, error) { return h.plan, nil },
			Auth:        func(context.Context, string) (string, error) { return "test-token", nil },
			Local:       &harnessRunner{h: h, node: selfNameOf(nodes), start: start},
			Start: func(_ context.Context, n inventory.Node, req UpgradeStageRequest, token string) (UpgradeStageState, error) {
				if token != "test-token" {
					return UpgradeStageState{}, fmt.Errorf("worker got token %q", token)
				}
				return start(n.NodeName, req)
			},
			Status: func(_ context.Context, n inventory.Node, opID, stageName, _ string) (UpgradeStageState, error) {
				h.mu.Lock()
				defer h.mu.Unlock()
				key := stageKey(n.NodeName, stageName)
				if h.restartPending[key] {
					delete(h.restartPending, key)
					return UpgradeStageState{
						OperationID: opID, Stage: stageName,
						Phase: UpgradeStagePhaseFailed, Code: CodeDaemonRestarted,
					}, nil
				}
				state, ok := h.stageStates[key]
				if !ok {
					return UpgradeStageState{}, errors.New("no such stage")
				}
				return *state, nil
			},
			// By default every node is an olaresd that understands stages and
			// holds the version being rolled out. The tests that care about
			// the opposite replace this.
			Readiness: func(_ context.Context, n inventory.Node, _, _ string) (UpgradeReadiness, error) {
				h.mu.Lock()
				defer h.mu.Unlock()
				if h.unreachable[n.NodeName] {
					return UpgradeReadiness{}, errors.New("node did not answer")
				}
				if r, ok := h.readiness[n.NodeName]; ok {
					return r, nil
				}
				return readyOn(h.plan.Version), nil
			},
		},

		Sleep:    func(context.Context, time.Duration) error { return nil },
		Timeouts: Timeouts{Poll: time.Millisecond, Stage: time.Minute},
	}
	return h
}

func selfNameOf(nodes []inventory.Node) string {
	for _, n := range nodes {
		if n.IsSelf {
			return n.NodeName
		}
	}
	return ""
}

// harnessRunner stands in for the control node's own stage runner.
type harnessRunner struct {
	h     *upgradeHarness
	node  string
	start func(string, UpgradeStageRequest) (UpgradeStageState, error)
}

func (r *harnessRunner) Start(_ context.Context, req UpgradeStageRequest) (UpgradeStageState, error) {
	return r.start(r.node, req)
}

func (r *harnessRunner) Status(operationID, stageName string) (UpgradeStageState, bool) {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	state, ok := r.h.stageStates[stageKey(r.node, stageName)]
	if !ok {
		return UpgradeStageState{}, false
	}
	return *state, true
}

func (h *upgradeHarness) order() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.started...)
}

func (h *upgradeHarness) attempts(node string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.startAttempts[node]
}

func twoNodeCluster() []inventory.Node {
	return []inventory.Node{
		{NodeName: "worker-1", Role: inventory.RoleWorker, IP: "10.0.0.12", Ready: true},
		{NodeName: "master-1", Role: inventory.RoleMaster, IP: "10.0.0.11", Ready: true, IsSelf: true},
	}
}

func samplePlan() UpgradePlan {
	return UpgradePlan{
		Version: "1.12.8",
		Stages: []UpgradeStage{
			bootstrapStage(),
			{Name: "01-master", Placement: PlacementAdmin, Tasks: []string{"PublishMarketEnsureApps"}},
			{Name: "02-all-nodes", Placement: PlacementAllNodes, MaxParallel: 1, Tasks: []string{"MigrateContainerdConfigV3"}},
			{Name: "03-master", Placement: PlacementAdmin, Tasks: []string{"UpgradeSystemComponents"}},
		},
	}
}

func bootstrapStage() UpgradeStage {
	return UpgradeStage{Name: StageBootstrap, Placement: PlacementAllNodes, Runner: RunnerOlaresd,
		Tasks: []string{"InstallOlaresCLI", "BootstrapNode"}}
}

// newTestStore is an operation store in a directory this test owns.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "operations"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return store
}

func runUpgradeOperation(t *testing.T, h *upgradeHarness) Operation {
	t.Helper()
	h.deps.Store = newTestStore(t)
	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "req-1", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return waitForTerminal(t, m, op.ID)
}

func TestUpgradeRejectsPlanForAnotherVersion(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Store = newTestStore(t)
	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatal(err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.7-target-b",
		Scope: ScopeCluster, ClusterID: "cluster-1", Owner: "alice@olares.com",
		UpgradeVersion: "1.12.7",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := waitForTerminal(t, m, op.ID)
	if got.Code != CodePlanUnavailable {
		t.Fatalf("outcome = %s/%s, want plan_unavailable", got.Status, got.Code)
	}
	if starts := h.order(); len(starts) != 0 {
		t.Fatalf("started stages for wrong plan: %v", starts)
	}
}

func TestUpgradeRejectsUnsupportedSourceBeforeBootstrap(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Upgrade.CheckSource = func(context.Context) error { return errors.New("incompatible source release") }
	op := runUpgradeOperation(t, h)
	if op.Code != CodeUpgradeUnsupported || len(h.order()) != 0 {
		t.Fatalf("code = %s, stages dispatched = %v", op.Code, h.order())
	}
}

func waitForTerminal(t *testing.T, m *Manager, id string) Operation {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		op, ok := m.Get(id)
		if ok && op.Status.Terminal() {
			return op
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("operation %s never settled", id)
	return Operation{}
}

// The barrier is the whole point: a stage does not start on any node until the
// previous stage has finished on every node it was scheduled on.
func TestUpgradeRunsStagesInOrderWorkersBeforeAdmin(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	op := runUpgradeOperation(t, h)

	if op.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", op.Status, op.Code, op.Error)
	}
	want := []string{
		// Every node is bootstrapped before anything else runs, all at once.
		"master-1/" + StageBootstrap,
		"worker-1/" + StageBootstrap,
		"master-1/01-master",
		// The all-nodes stage puts the compute node first: the control node
		// is running the orchestrator and may restart olaresd.
		"worker-1/02-all-nodes",
		"master-1/02-all-nodes",
		"master-1/03-master",
	}
	got := h.order()
	if len(got) != len(want) {
		t.Fatalf("dispatched %v, want %v", got, want)
	}
	sort.Strings(got[:2])
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("dispatched %v, want %v", got, want)
		}
	}
}

func TestUpgradeRevokesTokenOnSuccessAndFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
		h.failAt[stageKey("worker-1", "02-all-nodes")] = fail
		revoked := make(chan string, 1)
		h.deps.Upgrade.Revoke = func(_ context.Context, id string) error { revoked <- id; return nil }
		op := runUpgradeOperation(t, h)
		select {
		case id := <-revoked:
			if id != op.ID {
				t.Fatalf("revoked %s, expected %s", id, op.ID)
			}
		default:
			t.Fatalf("token not revoked after %s", op.Status)
		}
	}
}

// Each stage records its own per-node results, so a node that failed at one
// stage is still recorded as having failed there after the run moves on.
func TestUpgradeRecordsPerStagePerNodeResults(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	op := runUpgradeOperation(t, h)

	byName := map[string]Step{}
	for _, s := range op.Steps {
		byName[s.Name] = s
	}
	stage, ok := byName["02-all-nodes"]
	if !ok {
		t.Fatalf("no record of stage 02-all-nodes in %+v", op.Steps)
	}
	if stage.Placement != string(PlacementAllNodes) || stage.MaxParallel != 1 {
		t.Errorf("stage fanout = %q maxParallel = %d", stage.Placement, stage.MaxParallel)
	}
	if len(stage.Nodes) != 2 {
		t.Fatalf("stage recorded %d nodes, want both", len(stage.Nodes))
	}
	for _, n := range stage.Nodes {
		if n.Status != NodeSucceeded {
			t.Errorf("node %s = %s (%s)", n.NodeName, n.Status, n.Code)
		}
	}
}

func TestUpgradeFailureIncludesNodeStageAndRedactedCLIDetail(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	start := h.deps.Upgrade.Start
	h.deps.Upgrade.Start = func(ctx context.Context, node inventory.Node, req UpgradeStageRequest, token string) (UpgradeStageState, error) {
		if req.Stage == "02-all-nodes" {
			return UpgradeStageState{OperationID: req.OperationID, Stage: req.Stage, Version: req.Version,
				Phase: UpgradeStagePhaseFailed, Code: CodeStageFailed,
				Error: "exit status 1: Error: registry unavailable token=private-value"}, nil
		}
		return start(ctx, node, req, token)
	}
	op := runUpgradeOperation(t, h)
	for _, want := range []string{"worker-1", "02-all-nodes", "registry unavailable"} {
		if !strings.Contains(op.Error, want) {
			t.Fatalf("missing %q in upgrade error %q", want, op.Error)
		}
	}
	if strings.Contains(op.Error, "private-value") {
		t.Fatalf("unredacted error: %s", op.Error)
	}
}

func TestWorkerDownloadFailureBeforeNotifyStart(t *testing.T) {
	plan := UpgradePlan{Version: "1.12.9", Stages: []UpgradeStage{
		bootstrapStage(),
		{Name: StageDownload, Placement: PlacementAllNodes, Runner: RunnerOlaresd, Tasks: []string{"DownloadWizard"}},
		{Name: StageNotifyStart, Placement: PlacementAdmin},
	}}
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.failAt[stageKey("worker-1", StageDownload)] = true

	op := runUpgradeOperation(t, h)
	if got := stepNamed(t, op, StageBootstrap).Status; got != StepSucceeded {
		t.Fatalf("bootstrap = %s, want succeeded", got)
	}
	if op.Status != StatusFailed || op.Committed || !strings.Contains(op.Error, "stage download on node worker-1") {
		t.Fatalf("status = %s, committed = %t, error = %q", op.Status, op.Committed, op.Error)
	}
}

// A failed stage stops the upgrade there. Nothing later runs, and the record
// says partially_failed because earlier stages really did change the cluster.
func TestUpgradeStopsAtAFailedStage(t *testing.T) {
	plan := samplePlan()
	plan.Stages = slices.Insert(plan.Stages, 1, UpgradeStage{Name: StageNotifyStart, Placement: PlacementAdmin})
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.failAt[stageKey("worker-1", "02-all-nodes")] = true

	op := runUpgradeOperation(t, h)

	if op.Status != StatusPartiallyFailed {
		t.Fatalf("status = %s, want partially_failed (%s: %s)", op.Status, op.Code, op.Error)
	}
	for _, key := range h.order() {
		if key == "master-1/03-master" {
			t.Error("the upgrade carried on to a later stage after one failed")
		}
	}
	// The control node was never asked to run the stage the worker failed:
	// serial means stop, not carry on into the next machine.
	for _, key := range h.order() {
		if key == "master-1/02-all-nodes" {
			t.Error("a serial stage carried on to the next node after a failure")
		}
	}
}

// A stage with a limit takes that many nodes at a time and no more.
func TestBoundedStageRunsAtMostMaxParallelNodes(t *testing.T) {
	nodes := []inventory.Node{
		{NodeName: "worker-1", Role: inventory.RoleWorker, IP: "10.0.0.12", Ready: true},
		{NodeName: "worker-2", Role: inventory.RoleWorker, IP: "10.0.0.13", Ready: true},
		{NodeName: "worker-3", Role: inventory.RoleWorker, IP: "10.0.0.14", Ready: true},
		{NodeName: "worker-4", Role: inventory.RoleWorker, IP: "10.0.0.15", Ready: true},
		{NodeName: "master-1", Role: inventory.RoleMaster, IP: "10.0.0.11", Ready: true, IsSelf: true},
	}
	plan := UpgradePlan{
		Version: "1.12.8",
		Stages: []UpgradeStage{
			bootstrapStage(),
			{Name: "01-all-nodes", Placement: PlacementAllNodes, MaxParallel: 2,
				Tasks: []string{"MigrateContainerdConfigV3"}},
		},
	}

	h := newUpgradeHarness(t, plan, nodes)

	var mu sync.Mutex
	var inFlight, peak int

	// Each node waits inside the stage until a second one joins it, so the
	// result does not depend on how quickly goroutines get scheduled: with a
	// limit of two both arrive and leave at once, and with a limit of one the
	// wait times out and the peak stays at one.
	h.onStart = func(_, stage string) {
		if stage != "01-all-nodes" {
			return
		}
		mu.Lock()
		inFlight++
		if inFlight > peak {
			peak = inFlight
		}
		mu.Unlock()

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			// The peak, not the count: the first of a pair to leave would
			// otherwise strand the other until the deadline.
			joined := peak >= 2
			mu.Unlock()
			if joined {
				break
			}
			time.Sleep(time.Millisecond)
		}

		mu.Lock()
		inFlight--
		mu.Unlock()
	}

	if op := runUpgradeOperation(t, h); op.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", op.Status, op.Code, op.Error)
	}

	mu.Lock()
	defer mu.Unlock()
	t.Logf("peak=%d started=%v", peak, h.order())
	if peak > 2 {
		t.Errorf("%d nodes were inside a maxParallel=2 stage at once", peak)
	}
	if peak < 2 {
		t.Errorf("peak concurrency was %d: the limit was not being used at all", peak)
	}
}

// An upgrade that failed can be asked for again.
//
// Its request id comes from the target version, so the same id arrives every
// time the watcher retries. Without RetryAfterFailure the first failure would
// be handed back for ever and the only way out would be deleting the record
// off disk.
func TestFailedUpgradeIsRetriedUnderTheSameRequestID(t *testing.T) {
	plan := samplePlan()
	plan.Stages = slices.Insert(plan.Stages, 1, UpgradeStage{Name: StageNotifyStart, Placement: PlacementAdmin})
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.failAt[stageKey("worker-1", "02-all-nodes")] = true
	h.deps.Store = newTestStore(t)

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	req := CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	}

	first, err := m.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	failed := waitForTerminal(t, m, first.ID)
	if failed.Status != StatusPartiallyFailed {
		t.Fatalf("first run = %s, want partially_failed", failed.Status)
	}

	// Whatever broke has been dealt with; the same request arrives again.
	h.mu.Lock()
	delete(h.failAt, stageKey("worker-1", "02-all-nodes"))
	h.mu.Unlock()

	second, err := m.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("second Create: %v", err)
	}
	if second.ID == first.ID {
		t.Fatal("the retry was answered with the failed operation instead of a new one")
	}
	if got := waitForTerminal(t, m, second.ID); got.Status != StatusSucceeded {
		t.Fatalf("retry = %s (%s: %s)", got.Status, got.Code, got.Error)
	}

	// The failure is still on record, and the request id now finds the retry.
	if _, ok := m.Get(first.ID); !ok {
		t.Error("the superseded operation was discarded")
	}
	if op, ok := m.GetByRequest(req.RequestID); !ok || op.ID != second.ID {
		t.Errorf("request id resolves to %+v, want the retry %s", op.ID, second.ID)
	}
}

// A cancellation outlives the daemon that was asked for it.
//
// Cancelling an upgrade and having it carry on is the one outcome a cancel
// must not produce, and an upgrade restarts olaresd as part of its own work —
// so a stop held only in the manager's memory would be forgotten by the
// process that resumes the run.
func TestAStopRequestSurvivesADaemonRestart(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Store = newTestStore(t)

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	// Asked while a node is inside the first stage, so the record is
	// certainly still running: a stop is only meaningful before the operation
	// settles, and a test that raced it into a settled one would prove
	// nothing.
	inside := make(chan struct{}, 1)
	var once sync.Once
	h.onStart = func(_, _ string) {
		once.Do(func() { inside <- struct{}{} })
	}

	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	select {
	case <-inside:
	case <-time.After(5 * time.Second):
		t.Fatal("no stage ever started")
	}
	if !m.RequestStop(op.ID) {
		t.Fatal("a running upgrade refused to be stopped")
	}

	settled := waitForTerminal(t, m, op.ID)
	if settled.Code != CodeUpgradeCancelled {
		t.Errorf("stopped upgrade settled as %s/%s, want %s",
			settled.Status, settled.Code, CodeUpgradeCancelled)
	}

	restarted, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	if !restarted.StopRequested(op.ID) {
		t.Error("the daemon that came back did not know the upgrade had been cancelled")
	}
}

// A cancelled upgrade stays cancelled.
//
// Every other way an upgrade ends is worth another attempt, and the watcher
// makes one on a timer. A cancel is not: the operator asked for it to stop,
// and answering that by starting the whole thing again is the one outcome a
// cancel must not produce. Removing the upgrade target normally stops the
// watcher too, so on the real path both halves agree — this pins the half that
// does not depend on the other one having worked, which is what a cluster
// upgrade did when it was cancelled on a live two-node cluster: it settled as
// cancelled and the next tick started it over.
func TestACancelledUpgradeIsNotStartedAgain(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Store = newTestStore(t)

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	inside := make(chan struct{}, 1)
	var once sync.Once
	h.onStart = func(_, _ string) { once.Do(func() { inside <- struct{}{} }) }

	req := CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	}
	op, err := m.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	select {
	case <-inside:
	case <-time.After(5 * time.Second):
		t.Fatal("no stage ever started")
	}
	if !m.RequestStop(op.ID) {
		t.Fatal("a running upgrade refused to be stopped")
	}
	settled := waitForTerminal(t, m, op.ID)
	if settled.Code != CodeUpgradeCancelled {
		t.Fatalf("settled as %s/%s, want %s", settled.Status, settled.Code, CodeUpgradeCancelled)
	}

	// The watcher's next tick.
	again, err := m.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("second Create: %v", err)
	}
	if again.ID != op.ID {
		t.Fatalf("the cancelled upgrade was started again as %s", again.ID)
	}
	if again.Code != CodeUpgradeCancelled {
		t.Errorf("second Create answered with %s/%s, want the cancelled record",
			again.Status, again.Code)
	}
}

// The upgrade target names the run. Once it is gone the version is gone too,
// and GetByRequest has nothing to look up. ActiveOfType is what still finds
// the run so it can be stopped.
func TestTheActiveUpgradeCanBeFoundWithoutItsRequestID(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Store = newTestStore(t)

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	inside := make(chan struct{}, 1)
	var once sync.Once
	h.onStart = func(_, _ string) { once.Do(func() { inside <- struct{}{} }) }

	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	select {
	case <-inside:
	case <-time.After(5 * time.Second):
		t.Fatal("no stage ever started")
	}

	got, ok := m.ActiveOfType(TypeUpgrade)
	if !ok {
		t.Fatal("no active upgrade, want the one just started")
	}
	if got.ID != op.ID {
		t.Errorf("active upgrade = %s, want %s", got.ID, op.ID)
	}
	if _, ok := m.ActiveOfType(TypeShutdown); ok {
		t.Error("reported a shutdown while an upgrade was running")
	}

	if !m.RequestStop(got.ID) {
		t.Fatal("the run ActiveOfType named refused to be stopped")
	}
	settled := waitForTerminal(t, m, op.ID)
	if settled.Code != CodeUpgradeCancelled {
		t.Fatalf("settled as %s/%s, want %s", settled.Status, settled.Code, CodeUpgradeCancelled)
	}
	if _, ok := m.ActiveOfType(TypeUpgrade); ok {
		t.Error("still reported an active upgrade after it settled")
	}
}

// One step per name, however many attempts it took.
//
// A resumed run walks its steps again, and appending a second record for each
// left the operation describing two of everything: one abandoned mid-flight,
// one real. It was not merely untidy. The writers searched the step list from
// opposite ends, so the per-node results of the resumed stage were written
// onto the abandoned copy while the live one still reported every node as
// pending — which is exactly what a two-node cluster showed after its
// orchestrator was killed in the middle of a stage.
func TestAResumedStageKeepsOneStepPerName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "operations")
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	at := time.Now()
	interrupted := Operation{
		ID: "op-onestep-1", Type: TypeUpgrade, RequestID: "req-1", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
		Status: StatusRunning, CreatedAt: at, UpdatedAt: at, StartedAt: &at,
		Steps: []Step{
			{Name: StepPrecheck, Status: StepSucceeded},
			{Name: StepPlan, Status: StepSucceeded},
			// Caught mid-flight, with the nodes it had reached recorded.
			{
				Name: "02-all-nodes", Status: StepRunning,
				Placement: string(PlacementAllNodes),
				Nodes: []NodeResult{
					{NodeName: "worker-1", Status: NodeRunning},
					{NodeName: "master-1", Status: NodePending},
				},
			},
		},
	}
	if err := store.Save(interrupted); err != nil {
		t.Fatalf("Save: %v", err)
	}

	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Store = store

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op := waitForTerminal(t, m, interrupted.ID)
	if op.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", op.Status, op.Code, op.Error)
	}

	seen := map[string]int{}
	for _, s := range op.Steps {
		seen[s.Name]++
	}
	for name, n := range seen {
		if n > 1 {
			t.Errorf("step %q recorded %d times, want once", name, n)
		}
	}

	var stage *Step
	for i := range op.Steps {
		if op.Steps[i].Name == "02-all-nodes" {
			stage = &op.Steps[i]
		}
	}
	if stage == nil {
		t.Fatal("the resumed stage is not on the record at all")
	}
	if stage.Status != StepSucceeded {
		t.Errorf("resumed stage = %s, want succeeded", stage.Status)
	}
	for _, n := range stage.Nodes {
		if n.Status != NodeSucceeded {
			t.Errorf("node %s = %s on the stage that succeeded, want succeeded",
				n.NodeName, n.Status)
		}
	}
}

// A daemon restarts after a retry and comes back.
//
// The retry leaves two records for one request id, and everything that reads
// that id assumes at most one: the loader refused to start at all, which — now
// that a daemon unable to record operations exits — meant olaresd crash-looped
// from the moment anybody retried an upgrade. The superseded record has to
// stop claiming the request before the retry starts claiming it, on disk and
// not only in memory.
func TestDaemonStartsAgainAfterAnUpgradeWasRetried(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.failAt[stageKey("worker-1", "02-all-nodes")] = true
	store := newTestStore(t)
	h.deps.Store = store

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	req := CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	}

	first, err := m.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitForTerminal(t, m, first.ID)

	h.mu.Lock()
	delete(h.failAt, stageKey("worker-1", "02-all-nodes"))
	h.mu.Unlock()

	second, err := m.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	waitForTerminal(t, m, second.ID)

	// The daemon restarts over the records both attempts left behind.
	restarted, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("a daemon that had retried an upgrade could not start: %v", err)
	}
	op, ok := restarted.GetByRequest(req.RequestID)
	if !ok {
		t.Fatal("the request id resolves to nothing after a restart")
	}
	if op.ID != second.ID {
		t.Errorf("request id resolves to %s, want the retry %s", op.ID, second.ID)
	}
	if _, ok := restarted.Get(first.ID); !ok {
		t.Error("the superseded attempt was lost across the restart")
	}
}

// A succeeded upgrade is not run again just because someone asked twice.
func TestSucceededUpgradeIsNotRerun(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Store = newTestStore(t)

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	req := CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	}

	first, err := m.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := waitForTerminal(t, m, first.ID); got.Status != StatusSucceeded {
		t.Fatalf("first run = %s", got.Status)
	}

	second, err := m.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("second Create: %v", err)
	}
	if second.ID != first.ID {
		t.Error("a completed upgrade was started again")
	}
}

// Nothing is dispatched at all when a node the upgrade needs is not Ready:
// skipping it would leave the cluster running two versions with nothing
// recording which node is on which.
//
// It is given a moment first — see awaitNodeReady, and the resumed runs that
// meet a worker on its way back rather than broken. This node never comes
// back, so the moment is made a short one.
func TestUpgradeRefusesANotReadyNode(t *testing.T) {
	nodes := twoNodeCluster()
	nodes[0].Ready = false
	h := newUpgradeHarness(t, samplePlan(), nodes)
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Ready: 20 * time.Millisecond}

	op := runUpgradeOperation(t, h)

	if op.Status != StatusFailed || op.Code != CodeNodeNotReady {
		t.Fatalf("status = %s code = %s, want failed/%s", op.Status, op.Code, CodeNodeNotReady)
	}
	if len(h.order()) != 0 {
		t.Errorf("dispatched %v after refusing the precheck", h.order())
	}
}

// A workers-scoped stage on a single-node cluster is recorded as skipped, not
// dropped: a plan whose stages disappear cannot be checked against the plan it
// came from.
func TestUpgradeSkipsAWorkerStageOnASingleNode(t *testing.T) {
	plan := samplePlan()
	plan.Stages = append(plan.Stages, UpgradeStage{
		Name: "04-workers", Placement: PlacementWorkers, Tasks: []string{"RestartAgent"},
	})
	single := []inventory.Node{
		{NodeName: "master-1", Role: inventory.RoleMaster, IP: "10.0.0.11", Ready: true, IsSelf: true},
	}
	h := newUpgradeHarness(t, plan, single)

	op := runUpgradeOperation(t, h)

	if op.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", op.Status, op.Code, op.Error)
	}
	var found bool
	for _, s := range op.Steps {
		if s.Name == "04-workers" {
			found = true
			if s.Status != StepSkipped {
				t.Errorf("stage 04-workers = %s, want skipped", s.Status)
			}
		}
	}
	if !found {
		t.Error("the worker stage vanished from the record instead of being skipped")
	}
}

// A node that cannot be reached to start a stage fails that stage rather than
// being quietly left behind.
func TestUpgradeFailsAnUnreachableNode(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.unreachable["worker-1"] = true

	op := runUpgradeOperation(t, h)

	if op.Status != StatusPartiallyFailed && op.Status != StatusFailed {
		t.Fatalf("status = %s, want a failure", op.Status)
	}
	for _, s := range op.Steps {
		if s.Name != "02-all-nodes" {
			continue
		}
		for _, n := range s.Nodes {
			if n.NodeName == "worker-1" && n.Status != NodeFailed {
				t.Errorf("unreachable node recorded as %s", n.Status)
			}
		}
	}
}

// A node that misses the first few dispatches is retried inside the same
// operation, so a worker whose olaresd is still coming back from the previous
// stage does not fail the whole upgrade.
func TestUpgradeRetriesABrieflyUnreachableDispatch(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.startFailsLeft["worker-1"] = 3

	op := runUpgradeOperation(t, h)

	if op.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", op.Status, op.Code, op.Error)
	}
	if got := h.attempts("worker-1"); got <= 3 {
		t.Fatalf("Start on worker-1 called %d times, want more than the 3 failures", got)
	}
}

// A node that never answers is still failed, after the stage deadline, not
// on the first missed POST.
func TestUpgradeGivesUpWhenDispatchNeverAnswers(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.startAlwaysFails["worker-1"] = true

	now := time.Now()
	var clockMu sync.Mutex
	h.deps.Now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	h.deps.Sleep = func(context.Context, time.Duration) error {
		clockMu.Lock()
		defer clockMu.Unlock()
		now = now.Add(24 * time.Hour)
		return nil
	}

	op := runUpgradeOperation(t, h)

	if op.Status != StatusPartiallyFailed && op.Status != StatusFailed {
		t.Fatalf("status = %s, want a failure", op.Status)
	}
	if got := h.attempts("worker-1"); got < 2 {
		t.Fatalf("Start on worker-1 called %d times, want at least one retry", got)
	}
}

// A node whose olaresd does not answer at all is refused before any stage
// runs. Only a 404 — an olaresd too old to serve the route — is a node the
// legacy bootstrap can still reach.
func TestUpgradeRefusesANodeThatDoesNotAnswer(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Upgrade.Readiness = func(_ context.Context, n inventory.Node, _, _ string) (UpgradeReadiness, error) {
		if n.NodeName == "worker-1" {
			return UpgradeReadiness{}, errors.New("connection refused")
		}
		return readyOn(h.plan.Version), nil
	}

	op := runUpgradeOperation(t, h)

	if op.Status != StatusFailed || op.Code != CodeUpgradeUnsupported {
		t.Fatalf("status = %s code = %s, want failed/%s", op.Status, op.Code, CodeUpgradeUnsupported)
	}
	if len(h.order()) != 0 {
		t.Errorf("dispatched %v before finding out a node could not take part", h.order())
	}
}

// bootstrapNodeResult is what the bootstrap stage recorded for one node.
func bootstrapNodeResult(t *testing.T, op Operation, node string) NodeResult {
	t.Helper()
	for _, s := range op.Steps {
		if s.Name != StageBootstrap {
			continue
		}
		for _, n := range s.Nodes {
			if n.NodeName == node {
				return n
			}
		}
	}
	t.Fatalf("no bootstrap record for %s in %+v", node, op.Steps)
	return NodeResult{}
}

func assertOnlyBootstrapRan(t *testing.T, h *upgradeHarness) {
	t.Helper()
	for _, key := range h.order() {
		if !strings.HasSuffix(key, "/"+StageBootstrap) {
			t.Errorf("dispatched %q after a node failed its bootstrap", key)
		}
	}
}

// A bootstrap that says it finished is not taken at its word. The node is let
// through only when it reports the target olaresd and the target olares-cli,
// because every later stage name is resolved by that olares-cli on that
// olaresd.
func TestUpgradeRefusesANodeThatDoesNotReachTheTargetVersions(t *testing.T) {
	for name, answer := range map[string]UpgradeReadiness{
		"old olares-cli": {Supported: true, Bootstrap: true, CLIVersion: "1.12.7", DaemonVersion: "1.12.8"},
		"old olaresd":    {Supported: true, Bootstrap: true, CLIVersion: "1.12.8", DaemonVersion: "1.12.7"},
		"no versions":    {Supported: true, Bootstrap: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
			h.deps.Timeouts.Stage = 20 * time.Millisecond
			h.readiness["worker-1"] = answer

			op := runUpgradeOperation(t, h)

			if op.Status.Terminal() && op.Status == StatusSucceeded {
				t.Fatal("the upgrade went on past a node that did not reach the target")
			}
			if got := bootstrapNodeResult(t, op, "worker-1"); got.Status != NodeFailed || got.Code != CodeVersionMismatch {
				t.Errorf("worker-1 bootstrap = %s/%s, want failed/%s", got.Status, got.Code, CodeVersionMismatch)
			}
			assertOnlyBootstrapRan(t, h)
		})
	}
}

// A node that could not be bootstrapped stops the upgrade before any later
// stage runs anywhere.
func TestUpgradeThatFailsBootstrappingANodeIsNotPartiallyApplied(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.failAt[stageKey("worker-1", StageBootstrap)] = true

	op := runUpgradeOperation(t, h)

	if op.Status != StatusFailed && op.Status != StatusPartiallyFailed {
		t.Fatalf("status = %s, want failed (%s: %s)", op.Status, op.Code, op.Error)
	}
	assertOnlyBootstrapRan(t, h)
}

// A single-node cluster has no hop to check, so none of the above applies: the
// control node runs its own stages in process.
func TestUpgradeOnASingleNodeNeedsNoReadinessCheck(t *testing.T) {
	single := []inventory.Node{
		{NodeName: "master-1", Role: inventory.RoleMaster, IP: "10.0.0.11", Ready: true, IsSelf: true},
	}
	h := newUpgradeHarness(t, samplePlan(), single)
	h.deps.Upgrade.Readiness = func(context.Context, inventory.Node, string, string) (UpgradeReadiness, error) {
		t.Error("a single-node upgrade probed a node over the network")
		return UpgradeReadiness{}, nil
	}
	h.deps.Upgrade.Auth = func(context.Context, string) (string, error) {
		t.Error("a single-node upgrade minted a token for a hop that does not exist")
		return "", nil
	}

	op := runUpgradeOperation(t, h)
	if op.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", op.Status, op.Code, op.Error)
	}
}

// The token that authorizes a worker is not the owner's signature: no
// credential from the create request reaches the hop.
func TestUpgradeAuthorizesWorkersWithTheOperationToken(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())

	var sawToken string
	h.deps.Upgrade.Start = func(_ context.Context, n inventory.Node, req UpgradeStageRequest, token string) (UpgradeStageState, error) {
		sawToken = token
		h.mu.Lock()
		defer h.mu.Unlock()
		h.started = append(h.started, stageKey(n.NodeName, req.Stage))
		state := &UpgradeStageState{OperationID: req.OperationID, Stage: req.Stage, Phase: UpgradeStagePhaseSucceeded}
		h.stageStates[stageKey(n.NodeName, req.Stage)] = state
		return *state, nil
	}

	op := runUpgradeOperation(t, h)
	if op.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", op.Status, op.Code, op.Error)
	}
	if sawToken != "test-token" {
		t.Errorf("worker was given %q, want the operation token", sawToken)
	}
}

// An upgrade must not begin while a reboot is in flight, and vice versa. They
// share one lock because they are the same kind of thing to the cluster.
func TestUpgradeAndPowerOperationsExcludeEachOther(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Store = newTestStore(t)
	// Hold the first operation open so the second one meets it.
	release := make(chan struct{})
	h.deps.Upgrade.Plan = func(context.Context) (UpgradePlan, error) {
		<-release
		return h.plan, nil
	}

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	held, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "req-1", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create upgrade: %v", err)
	}
	// The upgrade persists its record as it settles, so it is released and
	// waited for here: unblocking it in a bare defer leaves that write racing
	// the store's temp directory being removed.
	defer func() {
		close(release)
		awaitTerminal(t, m, held.ID)
	}()

	_, err = m.Create(context.Background(), CreateRequest{
		Type: TypeReboot, RequestID: "req-2", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("a reboot was accepted during an upgrade: %v", err)
	}
}

// While an upgrade is running the cluster is in maintenance, which is what the
// phase already means. It is not "restarting": nothing has gone down.
func TestUpgradeReportsMaintenancePhase(t *testing.T) {
	op := &Operation{Type: TypeUpgrade, Status: StatusRunning}
	phase, ok := PhaseFor(op)
	if !ok || string(phase) != "maintenance" {
		t.Fatalf("phase = %q ok = %t, want maintenance", phase, ok)
	}
}

// A node that restarted running its own stage is asked again, in the same
// operation.
//
// Several stages are meant to restart olaresd on the node running them:
// node-prepare installs the new daemon, reboot-nodes takes the machine down.
// The node marks its own record failed on the way back up, because nothing
// about the half-finished run can be recovered — but the stage can be, since
// every task in one is reentrant. Reading that as a failure meant the first
// real upgrade of any worker failed at node-prepare and only got through
// because the watcher started a whole new operation.
func TestNodeRestartedByItsOwnStageIsAskedAgain(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.restartOnce[stageKey("worker-1", "02-all-nodes")] = true
	h.deps.Store = newTestStore(t)

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	settled := waitForTerminal(t, m, op.ID)
	if settled.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s), want the restart to have been ridden out",
			settled.Status, settled.Code, settled.Error)
	}
	if settled.ID != op.ID {
		t.Errorf("the upgrade continued as %s, want the same operation %s", settled.ID, op.ID)
	}

	// Asked twice, and only that node.
	var asked int
	for _, key := range h.order() {
		if key == stageKey("worker-1", "02-all-nodes") {
			asked++
		}
	}
	if asked != 2 {
		t.Errorf("the restarted stage was dispatched %d times, want 2", asked)
	}

	step := stepNamed(t, settled, "02-all-nodes")
	for _, n := range step.Nodes {
		if n.Status != NodeSucceeded {
			t.Errorf("node %s = %s/%s, want succeeded", n.NodeName, n.Status, n.Code)
		}
	}
}

// A stage whose tasks may take the machine down is not over when olares-cli
// exits.
//
// The reboot task issues the command and returns a moment before the machine
// stops answering. Without a wait the orchestrator reads that as the node
// being finished: on a serial stage it reboots the next node while the
// previous one is still coming up, and an upgrade whose last node never came
// back still ends as succeeded — which is what a two-node cluster did when
// its worker failed to boot.
func TestARebootStageWaitsForNodesToComeBack(t *testing.T) {
	plan := samplePlan()
	for i := range plan.Stages {
		if plan.Stages[i].Name == "02-all-nodes" {
			plan.Stages[i].AwaitRestart = true
		}
	}
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	// Both nodes are up on the boot they started on, and stay there: nothing
	// went down, so nothing has to come back.
	h.observed = map[string]inventory.Observation{
		"worker-1": {BootID: "boot-a", Ready: true},
		"master-1": {BootID: "boot-a", Ready: true},
	}
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Stage: time.Minute,
		Down: 10 * time.Millisecond, Ready: time.Second}
	h.deps.Store = newTestStore(t)

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := waitForTerminal(t, m, op.ID); got.Status != StatusSucceeded {
		t.Fatalf("a stage that rebooted nothing = %s (%s: %s)", got.Status, got.Code, got.Error)
	}
}

// The same stage, with a node that goes down and does not return.
func TestARebootStageFailsANodeThatNeverReturns(t *testing.T) {
	plan := samplePlan()
	for i := range plan.Stages {
		if plan.Stages[i].Name == "02-all-nodes" {
			plan.Stages[i].AwaitRestart = true
		}
	}
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	// Both nodes are up when the stage starts — a node about to be rebooted
	// has to be, or there is no boot to prove it left. worker-1 says it is
	// going down, then leaves the cluster's view and never comes back;
	// master-1 has nothing to reboot for.
	h.observed = map[string]inventory.Observation{
		"worker-1": {BootID: "boot-a", Ready: true},
		"master-1": {BootID: "boot-a", Ready: true},
	}
	h.goingDown["worker-1"] = true
	h.onStart = func(node, stage string) {
		if node != "worker-1" || stage != "02-all-nodes" {
			return
		}
		h.mu.Lock()
		delete(h.observed, "worker-1")
		h.mu.Unlock()
	}
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Stage: time.Minute,
		Down: time.Millisecond, Ready: 50 * time.Millisecond}
	h.deps.Store = newTestStore(t)

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	settled := waitForTerminal(t, m, op.ID)
	if settled.Status == StatusSucceeded {
		t.Fatal("the upgrade succeeded with a node that never came back from its reboot")
	}

	step := stepNamed(t, settled, "02-all-nodes")
	var found bool
	for _, n := range step.Nodes {
		if n.NodeName == "worker-1" && n.Code == CodeRestartTimeout {
			found = true
		}
	}
	if !found {
		t.Errorf("worker-1 is not recorded as having failed to come back: %+v", step.Nodes)
	}
}

func stepNamed(t *testing.T, op Operation, name string) Step {
	t.Helper()
	for i := len(op.Steps) - 1; i >= 0; i-- {
		if op.Steps[i].Name == name {
			return op.Steps[i]
		}
	}
	t.Fatalf("no step named %q on the record", name)
	return Step{}
}

// A serial stage that reboots waits for one machine before touching the next.
//
// The wait has to live inside the node's slot. Put it after every node has
// been given the stage instead and MaxParallel stops meaning anything for the
// one kind of work it matters most for: every node is told to reboot, they all
// go down together, and only then does anything start counting them back.
func TestASerialRebootStageWaitsBeforeTheNextNode(t *testing.T) {
	plan := samplePlan()
	for i := range plan.Stages {
		if plan.Stages[i].Name == "02-all-nodes" {
			plan.Stages[i].AwaitRestart = true
			plan.Stages[i].MaxParallel = 1
		}
	}
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.observed = map[string]inventory.Observation{
		"worker-1": {BootID: "boot-a", Ready: true},
		"master-1": {BootID: "boot-a", Ready: true},
	}
	// Only worker-1 reboots. master-1 runs the same stage and says nothing is
	// coming, so it is not waited for at all — what is being asserted is that
	// it does not even start until worker-1 is back.
	h.goingDown["worker-1"] = true
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Stage: time.Minute,
		Down: 200 * time.Millisecond, Ready: 5 * time.Second}
	h.deps.Store = newTestStore(t)

	var mu sync.Mutex
	workerBack := false
	startedAfterWorkerBack := true

	h.onStart = func(node, stage string) {
		if stage != "02-all-nodes" {
			return
		}
		switch node {
		case "worker-1":
			// It reboots: gone from the cluster's view, then back on a new
			// boot a moment later.
			h.mu.Lock()
			delete(h.observed, "worker-1")
			h.mu.Unlock()
			go func() {
				time.Sleep(30 * time.Millisecond)
				h.mu.Lock()
				h.observed["worker-1"] = inventory.Observation{BootID: "boot-b", Ready: true}
				h.mu.Unlock()
				mu.Lock()
				workerBack = true
				mu.Unlock()
			}()
		case "master-1":
			mu.Lock()
			startedAfterWorkerBack = workerBack
			mu.Unlock()
		}
	}

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := waitForTerminal(t, m, op.ID); got.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", got.Status, got.Code, got.Error)
	}

	mu.Lock()
	defer mu.Unlock()
	if !startedAfterWorkerBack {
		t.Error("the control node was given the reboot stage while the compute node was still down")
	}
}

// A resumed upgrade waits for the cluster to come back rather than failing
// because it is not there yet.
//
// The control node reboots as part of the upgrade, and systemd brings olaresd
// up alongside k3s rather than after it. On a real two-worker cluster the
// resumed run asked for the node directory 34ms after starting, while k3s was
// still printing "Starting", got inventory_unavailable, and failed the whole
// operation — and because the version had already been flipped by then, the
// watcher removed the upgrade target instead of retrying, so the upgrade ended
// quietly on a failure nobody looked at.
func TestAResumedUpgradeWaitsForTheClusterToComeBack(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Store = newTestStore(t)

	// Unreadable for the first few asks, the way an apiserver that is still
	// starting is.
	var mu sync.Mutex
	attempts := 0
	nodes := twoNodeCluster()
	h.deps.Inventory = func(context.Context) ([]inventory.Node, error) {
		mu.Lock()
		defer mu.Unlock()
		attempts++
		if attempts <= 3 {
			return nil, errors.New("connection refused")
		}
		return nodes, nil
	}

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	settled := waitForTerminal(t, m, op.ID)
	if settled.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s), want the upgrade to have waited out the restart",
			settled.Status, settled.Code, settled.Error)
	}

	mu.Lock()
	defer mu.Unlock()
	if attempts < 4 {
		t.Errorf("the node directory was asked for %d times, want it retried until readable", attempts)
	}
}

// It does not wait for ever: a cluster that never comes back still settles.
func TestAnUpgradeGivesUpOnAClusterThatNeverComesBack(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Store = newTestStore(t)
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Stage: time.Minute,
		Down: time.Millisecond, Ready: 20 * time.Millisecond}
	h.deps.Inventory = func(context.Context) ([]inventory.Node, error) {
		return nil, errors.New("connection refused")
	}

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	settled := waitForTerminal(t, m, op.ID)
	if settled.Code != CodeInventoryUnavailable {
		t.Errorf("settled as %s/%s, want %s", settled.Status, settled.Code, CodeInventoryUnavailable)
	}
}

// A reboot stage does not wait for machines that are not rebooting.
//
// The GPU driver upgrade reboots only the nodes whose driver it changed, so on
// most releases most nodes run this stage and go nowhere. Before the node
// reported what it was doing there was no telling those from a node that had
// simply not begun going down yet, and each one cost a full Down timeout,
// serially: measured at three minutes a node on a real cluster, nine minutes
// for three nodes that all stayed up.
//
// Down here is far longer than the test could tolerate, which is the point —
// if any node is waited out, this does not finish.
func TestARebootStageDoesNotWaitForNodesThatAreNotRebooting(t *testing.T) {
	plan := samplePlan()
	for i := range plan.Stages {
		if plan.Stages[i].Name == "02-all-nodes" {
			plan.Stages[i].AwaitRestart = true
			plan.Stages[i].MaxParallel = 1
		}
	}
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.observed = map[string]inventory.Observation{
		"worker-1": {BootID: "boot-a", Ready: true},
		"master-1": {BootID: "boot-a", Ready: true},
	}
	// Nothing is going down: no node sets goingDown.
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Stage: time.Minute,
		Down: 30 * time.Second, Ready: time.Minute}
	h.deps.Store = newTestStore(t)

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	started := time.Now()
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := waitForTerminal(t, m, op.ID); got.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", got.Status, got.Code, got.Error)
	}
	if waited := time.Since(started); waited > 5*time.Second {
		t.Errorf("the stage took %s with nothing to reboot, want it not to wait out Down (%s) per node",
			waited, h.deps.Timeouts.Down)
	}
}

// The node is what decides, so a node that says a restart is coming is waited
// for even though every other node in the same stage is not.
func TestARebootStageWaitsForTheNodeThatSaysItIsGoingDown(t *testing.T) {
	plan := samplePlan()
	for i := range plan.Stages {
		if plan.Stages[i].Name == "02-all-nodes" {
			plan.Stages[i].AwaitRestart = true
			plan.Stages[i].MaxParallel = 1
		}
	}
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.observed = map[string]inventory.Observation{
		"worker-1": {BootID: "boot-a", Ready: true},
		"master-1": {BootID: "boot-a", Ready: true},
	}
	h.goingDown["worker-1"] = true
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Stage: time.Minute,
		Down: time.Second, Ready: 5 * time.Second}
	h.deps.Store = newTestStore(t)

	var mu sync.Mutex
	var cameBack bool
	h.onStart = func(node, stage string) {
		if node != "worker-1" || stage != "02-all-nodes" {
			return
		}
		h.mu.Lock()
		delete(h.observed, "worker-1")
		h.mu.Unlock()
		go func() {
			time.Sleep(30 * time.Millisecond)
			h.mu.Lock()
			h.observed["worker-1"] = inventory.Observation{BootID: "boot-b", Ready: true}
			h.mu.Unlock()
			mu.Lock()
			cameBack = true
			mu.Unlock()
		}()
	}

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := waitForTerminal(t, m, op.ID); got.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", got.Status, got.Code, got.Error)
	}
	mu.Lock()
	defer mu.Unlock()
	if !cameBack {
		t.Error("the stage finished without waiting for the node that said it was rebooting")
	}
}

// The release locations reach the nodes being prepared.
//
// Only the control node has an upgrade target, so only it knows the operator
// named a private mirror instead of the CDN. A worker told just the version
// downloads from the CDN, which on an air-gapped or mirrored install is a
// machine that cannot be reached — the upgrade works on the control node and
// fails on every other one.
func TestTheReleaseLocationsReachTheNodesFetchingIt(t *testing.T) {
	plan := samplePlan()
	plan.Stages = append(plan.Stages[:1], append([]UpgradeStage{{Name: StageDownload, Placement: PlacementAllNodes,
		Runner: RunnerOlaresd, Tasks: []string{"DownloadWizard"}}}, plan.Stages[1:]...)...)
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.deps.Store = newTestStore(t)
	h.deps.Upgrade.Locations = func() UpgradeLocations {
		return UpgradeLocations{
			CliURL:    "https://mirror.internal/olares-cli.tar.gz",
			WizardURL: "https://mirror.internal/wizard.tar.gz",
			CDN:       "https://cdn.olares.cn",
		}
	}

	var mu sync.Mutex
	seen := map[string]UpgradeStageRequest{}
	inner := h.deps.Upgrade.Start
	h.deps.Upgrade.Start = func(ctx context.Context, node inventory.Node,
		req UpgradeStageRequest, token string) (UpgradeStageState, error) {
		mu.Lock()
		seen[req.Stage] = req
		mu.Unlock()
		return inner(ctx, node, req, token)
	}

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := waitForTerminal(t, m, op.ID); got.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", got.Status, got.Code, got.Error)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, stage := range []string{StageBootstrap, StageDownload} {
		req, ok := seen[stage]
		if !ok {
			t.Fatalf("no node was given stage %s", stage)
		}
		if req.CliURL != "https://mirror.internal/olares-cli.tar.gz" {
			t.Errorf("%s carried cliURL %q, want the operator's mirror", stage, req.CliURL)
		}
		if req.WizardURL != "https://mirror.internal/wizard.tar.gz" {
			t.Errorf("%s carried wizardURL %q, want the operator's mirror", stage, req.WizardURL)
		}
		if req.CDN != "https://cdn.olares.cn" {
			t.Errorf("%s carried CDN %q, want the control node's", stage, req.CDN)
		}
	}

	// Nothing else downloads a release, so nothing else is told where one is.
	for stage, req := range seen {
		if stage == StageBootstrap || stage == StageDownload {
			continue
		}
		if req.CliURL != "" || req.WizardURL != "" {
			t.Errorf("stage %s was sent release locations it has no use for", stage)
		}
	}
}

// A daemon wired without the seam still upgrades: no override means the CDN,
// which is where every node looked before there was anywhere else to look.
func TestAnUpgradeWithoutNamedLocationsStillRuns(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.deps.Store = newTestStore(t)
	h.deps.Upgrade.Locations = nil

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := waitForTerminal(t, m, op.ID); got.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", got.Status, got.Code, got.Error)
	}
}

// A node already back on another boot is not waited for again.
//
// This is what a resumed run meets: reboot-nodes took the control node down,
// and the orchestrator that comes back re-runs the stage against a record
// saying a restart was pending. It was, once. Proving it against the boot the
// node recorded rather than against an observation this run made — it has none
// from before its own start — is what lets it see the restart already
// happened and move on instead of waiting out a boot that is in the past.
func TestANodeAlreadyBackOnAnotherBootIsNotWaitedForAgain(t *testing.T) {
	plan := samplePlan()
	for i := range plan.Stages {
		if plan.Stages[i].Name == "02-all-nodes" {
			plan.Stages[i].AwaitRestart = true
			plan.Stages[i].MaxParallel = 1
		}
	}
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.deps.Store = newTestStore(t)
	// Both nodes are up, on a boot later than the one the stage ran on.
	h.observed = map[string]inventory.Observation{
		"worker-1": {BootID: "boot-b", Ready: true},
		"master-1": {BootID: "boot-b", Ready: true},
	}
	// worker-1 already ran the stage, on the boot before, and said it was
	// going down. It has since done so and come back.
	h.stageStates[stageKey("worker-1", "02-all-nodes")] = &UpgradeStageState{
		OperationID: "", Stage: "02-all-nodes", Phase: UpgradeStagePhaseSucceeded,
		RestartPending: true, BootID: "boot-a",
	}
	// Long enough that waiting for anything would outlast the test.
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Stage: time.Minute,
		Down: 30 * time.Second, Ready: time.Minute}

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	started := time.Now()
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := waitForTerminal(t, m, op.ID); got.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", got.Status, got.Code, got.Error)
	}
	if waited := time.Since(started); waited > 5*time.Second {
		t.Errorf("took %s, want the restart recognised as already done rather than waited out (Down is %s)",
			waited, h.deps.Timeouts.Down)
	}
}

// And the other half: a node that said it was going down and is back but not
// yet Ready is still waited for, because a serialised reboot stage may not
// take the next machine down while this one is still coming up.
func TestANodeBackButNotReadyIsStillWaitedFor(t *testing.T) {
	plan := samplePlan()
	for i := range plan.Stages {
		if plan.Stages[i].Name == "02-all-nodes" {
			plan.Stages[i].AwaitRestart = true
			plan.Stages[i].MaxParallel = 1
		}
	}
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.deps.Store = newTestStore(t)
	h.observed = map[string]inventory.Observation{
		"worker-1": {BootID: "boot-a", Ready: true},
		"master-1": {BootID: "boot-a", Ready: true},
	}
	h.goingDown["worker-1"] = true
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Stage: time.Minute,
		Down: time.Second, Ready: 5 * time.Second}

	var mu sync.Mutex
	var becameReady bool
	h.onStart = func(node, stage string) {
		if node != "worker-1" || stage != "02-all-nodes" {
			return
		}
		// Back on a new boot almost at once, but not Ready for a while after.
		h.mu.Lock()
		h.observed["worker-1"] = inventory.Observation{BootID: "boot-b", Ready: false}
		h.mu.Unlock()
		go func() {
			time.Sleep(60 * time.Millisecond)
			h.mu.Lock()
			h.observed["worker-1"] = inventory.Observation{BootID: "boot-b", Ready: true}
			h.mu.Unlock()
			mu.Lock()
			becameReady = true
			mu.Unlock()
		}()
	}

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := waitForTerminal(t, m, op.ID); got.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", got.Status, got.Code, got.Error)
	}
	mu.Lock()
	defer mu.Unlock()
	if !becameReady {
		t.Error("the stage released the slot while the rebooted node was back but not yet Ready")
	}
}

// A node that said it was going down and then never did fails the stage.
//
// The reboot command is issued without its error being read, so a machine can
// report the restart as owed and never take it. Treating that as done would
// release a serialised stage onto the next machine and finish the upgrade over
// a node whose new GPU driver is installed and not loaded — the exact state
// the reboot exists to get out of.
func TestANodeThatPromisedARestartAndStayedUpFailsTheStage(t *testing.T) {
	plan := samplePlan()
	for i := range plan.Stages {
		if plan.Stages[i].Name == "02-all-nodes" {
			plan.Stages[i].AwaitRestart = true
			plan.Stages[i].MaxParallel = 1
		}
	}
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.deps.Store = newTestStore(t)
	h.observed = map[string]inventory.Observation{
		"worker-1": {BootID: "boot-a", Ready: true},
		"master-1": {BootID: "boot-a", Ready: true},
	}
	// It says a restart is coming and then stays exactly where it is.
	h.goingDown["worker-1"] = true
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Stage: time.Minute,
		Down: 30 * time.Millisecond, Ready: 5 * time.Second}

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	settled := waitForTerminal(t, m, op.ID)
	if settled.Status == StatusSucceeded {
		t.Fatal("the upgrade succeeded over a reboot that never happened")
	}

	step := stepNamed(t, settled, "02-all-nodes")
	var found bool
	for _, n := range step.Nodes {
		if n.NodeName == "worker-1" && n.Code == CodeNodeDidNotGoDown {
			found = true
		}
	}
	if !found {
		t.Errorf("worker-1 is not recorded as having stayed up: %+v", step.Nodes)
	}
	// The stage is serialised, so nothing else may have been reached.
	for _, key := range h.order() {
		if key == "master-1/02-all-nodes" {
			t.Error("the next machine was started after a reboot went missing")
		}
	}
}

// A worker that is briefly NotReady does not fail a resumed upgrade.
//
// The stages this upgrade runs are themselves what makes a node NotReady for a
// moment — the container runtime restarts in one, k3s in another — so an
// orchestrator killed during either comes back to a worker on its way back
// rather than a broken one. Refusing there fails an operation whose later
// stages were already done, and the retry starts a new one that runs the whole
// upgrade again.
func TestATransientlyNotReadyWorkerDoesNotFailTheUpgrade(t *testing.T) {
	nodes := twoNodeCluster()
	nodes[0].Ready = false // the directory caught it mid-restart
	h := newUpgradeHarness(t, samplePlan(), nodes)
	h.deps.Store = newTestStore(t)
	h.observed = map[string]inventory.Observation{
		"worker-1": {BootID: "boot-a", Ready: false},
		"master-1": {BootID: "boot-a", Ready: true},
	}
	h.deps.Timeouts = Timeouts{Poll: time.Millisecond, Stage: time.Minute,
		Down: time.Second, Ready: 5 * time.Second}

	go func() {
		time.Sleep(40 * time.Millisecond)
		h.mu.Lock()
		h.observed["worker-1"] = inventory.Observation{BootID: "boot-a", Ready: true}
		h.mu.Unlock()
	}()

	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "olares-upgrade-1.12.8", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := waitForTerminal(t, m, op.ID); got.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s), want the worker's return to have been waited for",
			got.Status, got.Code, got.Error)
	}
}

// Past notify-start the upgrade has changed the system, and stopping between
// two of the stages after it leaves the cluster half one version and half the
// other. A stop request that arrives there is not refused — the watcher uses
// the same call to tidy up — but the run finishes anyway.
func TestAStopAfterNotifyStartDoesNotStopTheUpgrade(t *testing.T) {
	plan := samplePlan()
	plan.Stages = append(plan.Stages[:1], append([]UpgradeStage{{Name: StageNotifyStart, Placement: PlacementAdmin,
		Tasks: []string{"NotifyUpgradeStart"}}}, plan.Stages[1:]...)...)
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.deps.Store = newTestStore(t)
	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatal(err)
	}
	var stopOnce sync.Once
	h.onStart = func(_, stage string) {
		if stage != StageNotifyStart {
			return
		}
		stopOnce.Do(func() {
			op, _ := m.ActiveOfType(TypeUpgrade)
			if !m.RequestStop(op.ID) {
				t.Error("the stop request was refused")
			}
		})
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "req-1", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := waitForTerminal(t, m, op.ID)
	if got.Status != StatusSucceeded || !got.Committed {
		t.Fatalf("status = %s committed = %t (%s: %s)", got.Status, got.Committed, got.Code, got.Error)
	}
	if last := h.order(); last[len(last)-1] != "master-1/03-master" {
		t.Errorf("the last stage did not run: %v", last)
	}
}

// A stop requested before notify-start still stops the upgrade there, before
// anything has changed the system.
func TestAStopBeforeNotifyStartStopsBeforeIt(t *testing.T) {
	plan := samplePlan()
	plan.Stages = append(plan.Stages[:1], append([]UpgradeStage{{Name: StageNotifyStart, Placement: PlacementAdmin,
		Tasks: []string{"NotifyUpgradeStart"}}}, plan.Stages[1:]...)...)
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.deps.Store = newTestStore(t)
	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatal(err)
	}
	var stopOnce sync.Once
	h.onStart = func(_, stage string) {
		if stage != StageBootstrap {
			return
		}
		stopOnce.Do(func() {
			op, _ := m.ActiveOfType(TypeUpgrade)
			m.RequestStop(op.ID)
		})
	}
	op, err := m.Create(context.Background(), CreateRequest{
		Type: TypeUpgrade, RequestID: "req-1", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := waitForTerminal(t, m, op.ID)
	if got.Code != CodeUpgradeCancelled || got.Committed {
		t.Fatalf("outcome = %s/%s committed = %t, want cancelled before notify-start", got.Status, got.Code, got.Committed)
	}
	for _, key := range h.order() {
		if !strings.HasSuffix(key, "/"+StageBootstrap) {
			t.Errorf("dispatched %q after the stop", key)
		}
	}
}

// Bootstrap replaces olaresd on the node running it, so the daemon that
// accepted the stage is not the one that finishes it. The new one reports the
// restart, and the stage is asked again rather than failed.
func TestBootstrapThatRestartsOlaresdIsAskedAgain(t *testing.T) {
	h := newUpgradeHarness(t, samplePlan(), twoNodeCluster())
	h.restartOnce[stageKey("worker-1", StageBootstrap)] = true

	op := runUpgradeOperation(t, h)
	if op.Status != StatusSucceeded {
		t.Fatalf("status = %s (%s: %s)", op.Status, op.Code, op.Error)
	}
	var asked int
	for _, key := range h.order() {
		if key == stageKey("worker-1", StageBootstrap) {
			asked++
		}
	}
	if asked != 2 {
		t.Errorf("bootstrap was dispatched to worker-1 %d times, want 2", asked)
	}
}

// On a single node there is no readiness call to ask; the control node reads
// its own binaries. Bootstrap that left either one behind is a failure, not a
// stage to move past.
func TestSingleNodeBootstrapChecksItsOwnBinaries(t *testing.T) {
	single := []inventory.Node{
		{NodeName: "master-1", Role: inventory.RoleMaster, IP: "10.0.0.11", Ready: true, IsSelf: true},
	}
	for _, tc := range []struct {
		name, daemon, cli string
		want              Status
	}{
		{"both on the target", "1.12.8", "1.12.8", StatusSucceeded},
		{"release daemon version", "v1.12.8", "1.12.8", StatusSucceeded},
		{"olaresd left behind", "1.12.7", "1.12.8", StatusFailed},
		{"olares-cli left behind", "1.12.8", "1.12.7", StatusFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newUpgradeHarness(t, samplePlan(), single)
			h.deps.Timeouts.Stage = 50 * time.Millisecond
			h.deps.Upgrade.LocalVersions = func(context.Context) (string, string, error) {
				return tc.daemon, tc.cli, nil
			}
			op := runUpgradeOperation(t, h)
			if op.Status != tc.want {
				t.Fatalf("status = %s (%s: %s), want %s", op.Status, op.Code, op.Error, tc.want)
			}
			if tc.want == StatusFailed {
				if got := bootstrapNodeResult(t, op, "master-1"); got.Code != CodeVersionMismatch {
					t.Errorf("master-1 bootstrap = %s/%s, want failed/%s", got.Status, got.Code, CodeVersionMismatch)
				}
				for _, key := range h.order() {
					if !strings.HasSuffix(key, "/"+StageBootstrap) {
						t.Errorf("dispatched %q after bootstrap failed", key)
					}
				}
			}
		})
	}
}

// A retry of an upgrade that failed after notify-start resumes a system that
// has already changed. It is committed from the start, so nobody can cancel
// it before it reaches the point the first attempt was past.
func TestARetryAfterNotifyStartIsCommittedFromTheStart(t *testing.T) {
	plan := samplePlan()
	plan.Stages = append(plan.Stages[:1], append([]UpgradeStage{{Name: StageNotifyStart, Placement: PlacementAdmin,
		Tasks: []string{"NotifyUpgradeStart"}}}, plan.Stages[1:]...)...)
	h := newUpgradeHarness(t, plan, twoNodeCluster())
	h.failAt[stageKey("master-1", "03-master")] = true
	h.deps.Store = newTestStore(t)
	m, err := NewManager(h.deps)
	if err != nil {
		t.Fatal(err)
	}
	req := CreateRequest{
		Type: TypeUpgrade, RequestID: "req-1", Scope: ScopeCluster,
		ClusterID: "cluster-1", Owner: "alice@olares.com",
	}
	first, err := m.Create(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := waitForTerminal(t, m, first.ID); got.Status == StatusSucceeded || !got.Committed {
		t.Fatalf("first attempt = %s committed = %t, want failed after notify-start", got.Status, got.Committed)
	}

	h.mu.Lock()
	delete(h.failAt, stageKey("master-1", "03-master"))
	h.started = nil
	// The production runner keys these records by operation ID.
	h.stageStates = map[string]*UpgradeStageState{}
	h.mu.Unlock()
	retry, err := m.Create(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if retry.ID == first.ID {
		t.Fatal("the failed attempt was returned instead of retried")
	}
	if !retry.Committed {
		t.Error("the retry was cancellable before it had run a stage")
	}
	if got := waitForTerminal(t, m, retry.ID); got.Status != StatusSucceeded {
		t.Fatalf("retry = %s (%s: %s)", got.Status, got.Code, got.Error)
	}
	if got := h.order(); len(got) != 1 || got[0] != stageKey("master-1", "03-master") {
		t.Fatalf("retry ran %v, want only the failed stage", got)
	}
}
