package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/beclab/Olares/daemon/pkg/cluster/clusterop"
)

// The display reads this without a credential, so it must hold nothing about
// who asked and nothing written for a log.
func TestLatestClusterOperationSaysOnlyWhatTheDisplayShows(t *testing.T) {
	op := sampleOperation()
	op.Scope = clusterop.ScopeCluster
	op.Status = clusterop.StatusFailed
	op.Code = clusterop.CodePrecheckFailed
	op.Error = "secret detail"
	op.Nodes = []clusterop.NodeResult{{NodeName: "worker-1", Status: clusterop.NodeFailed, Code: clusterop.CodeNodeUnreachable, Error: "secret detail"}}
	withClusterOperations(t, &fakeOperations{latest: op})
	withClusterID(t, "cluster-test", nil)
	asMaster(t)

	resp, body := callRegistered(t, "/system/cluster-operation", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
	var env struct {
		Data latestClusterOperation `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	got := env.Data
	if got.ClusterID != "cluster-test" || got.Operation == nil || got.Operation.ID != "op-1" ||
		got.Operation.Code != clusterop.CodePrecheckFailed || len(got.Operation.Nodes) != 1 ||
		got.Operation.Nodes[0].Code != clusterop.CodeNodeUnreachable {
		t.Fatalf("got %s", body)
	}
	for _, leaked := range []string{"secret detail", testOwner} {
		if strings.Contains(string(body), leaked) {
			t.Errorf("the answer carries %q", leaked)
		}
	}
}

func TestLatestClusterOperationNamesTheClusterBeforeAnyOperation(t *testing.T) {
	withClusterOperations(t, &fakeOperations{})
	withClusterID(t, "cluster-test", nil)
	asMaster(t)
	resp, body := callRegistered(t, "/system/cluster-operation", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"clusterId":"cluster-test"`) || strings.Contains(string(body), "operation\"") {
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
}

func TestLatestClusterOperationIsRefusedOnAWorker(t *testing.T) {
	withClusterOperations(t, &fakeOperations{latest: sampleOperation()})
	asWorker(t)
	if resp, body := callRegistered(t, "/system/cluster-operation", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
}
