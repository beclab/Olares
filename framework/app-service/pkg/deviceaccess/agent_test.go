package deviceaccess

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/bindings"
	deviceaccessticket "github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/ticket"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

type staticIdentityReviewer struct {
	identity PodIdentity
}

type recordingSessionWriter struct {
	request Request
}

func (w *recordingSessionWriter) Persist(_ context.Context, _ *appv1alpha1.DeviceAccessGrant, request Request) (int64, error) {
	w.request = request
	return request.Sequence, nil
}

func (r staticIdentityReviewer) Review(context.Context, string) (PodIdentity, error) {
	return r.identity, nil
}

func TestAgentAcceptsAuthorizedBluetoothSessionEvent(t *testing.T) {
	directory := t.TempDir()
	identity := PodIdentity{Namespace: "demo-alice", PodName: "demo-1", PodUID: types.UID("pod-uid")}
	store := NewGrantStore()
	store.Upsert(&appv1alpha1.DeviceAccessGrant{
		ObjectMeta: metav1.ObjectMeta{Name: "dag-1", Namespace: identity.Namespace},
		Spec: appv1alpha1.DeviceAccessGrantSpec{
			Owner: "alice", AppName: "demo", Workload: "demo", PodName: identity.PodName,
			PodUID: identity.PodUID, Node: "node-a",
			Adapters: []appv1alpha1.DeviceAccessAdapterGrant{{Ref: "adapter-1", Adapter: "hci0", Permissions: []appv1alpha1.DeviceAccessPermission{appv1alpha1.DeviceAccessPermissionAudioPlayback}}},
		},
	})
	writer := &recordingSessionWriter{}
	server, err := NewAgentServerWithSessions(AgentServerConfig{
		NodeName: "node-a", SocketPath: filepath.Join(directory, "agent.sock"),
		PrivateKeyPath: filepath.Join(directory, "state", "ticket.key"), PublicKeyPath: filepath.Join(directory, "runtime", "ticket.pub"),
	}, staticIdentityReviewer{identity: identity}, store, writer)
	if err != nil {
		t.Fatal(err)
	}
	client, agent := net.Pipe()
	go server.handleConnection(context.Background(), agent)
	request := Request{
		SchemaVersion: SchemaVersion, Operation: OperationBluetoothSessionEvent, Token: "token",
		Sequence: 7, Action: "connect", AdapterRef: "adapter-1", Adapter: "hci0", Address: "93:bd:9a:61:cd:dd",
		ObjectPath: "/org/bluez/hci0/dev_93_BD_9A_61_CD_DD", RequestedAt: time.Now(),
	}
	if err := WriteFrame(client, request); err != nil {
		t.Fatal(err)
	}
	var response Response
	if err := ReadFrame(client, &response); err != nil {
		t.Fatal(err)
	}
	if response.Type != MessageTypeSessionAccepted || response.AcceptedSequence != 7 || writer.request.Address != "93:BD:9A:61:CD:DD" {
		t.Fatalf("unexpected session response=%#v request=%#v", response, writer.request)
	}
	_ = client.Close()

	future, agent := net.Pipe()
	go server.handleConnection(context.Background(), agent)
	request.Sequence = 8
	request.RequestedAt = time.Now().Add(time.Hour)
	if err := WriteFrame(future, request); err != nil {
		t.Fatal(err)
	}
	if err := ReadFrame(future, &response); err != nil {
		t.Fatal(err)
	}
	if response.Type != MessageTypeError || response.Retryable || writer.request.Sequence != 7 {
		t.Fatalf("future-dated event was accepted: response=%#v persisted=%d", response, writer.request.Sequence)
	}
	_ = future.Close()
}

func TestAgentAuthorizationWatchSignsAndRevokesCapability(t *testing.T) {
	directory := t.TempDir()
	now := time.Unix(1_796_600_000, 0)
	identity := PodIdentity{Namespace: "demo-alice", PodName: "demo-1", PodUID: types.UID("pod-uid")}
	store := NewGrantStore()
	store.Upsert(&appv1alpha1.DeviceAccessGrant{
		ObjectMeta: metav1.ObjectMeta{Name: "dag-1", Namespace: identity.Namespace},
		Spec: appv1alpha1.DeviceAccessGrantSpec{
			Owner: "alice", AppName: "demo", Workload: "demo", PodName: identity.PodName,
			PodUID: identity.PodUID, Node: "node-a",
			Adapters: []appv1alpha1.DeviceAccessAdapterGrant{{Ref: "adapter-1", Adapter: "hci0", Permissions: []appv1alpha1.DeviceAccessPermission{appv1alpha1.DeviceAccessPermissionAudioCapture}}},
			Capabilities: []appv1alpha1.DeviceAccessCapability{{
				SessionRef: "bt-session", HolderEpoch: 1,
				Type: appv1alpha1.DeviceAccessCapabilityTypeAudio, Ref: "audio-1", AdapterRef: "adapter-1",
				Adapter: "hci0", Address: "93:BD:9A:61:CD:DD", Direction: appv1alpha1.DeviceAccessDirectionCapture,
				State: appv1alpha1.DeviceAccessCapabilityStateReady,
			}},
		},
	})
	server, err := NewAgentServer(AgentServerConfig{
		NodeName: "node-a", SocketPath: filepath.Join(directory, "agent.sock"),
		PrivateKeyPath: filepath.Join(directory, "state", "ticket.key"), PublicKeyPath: filepath.Join(directory, "runtime", "ticket.pub"),
		Now: func() time.Time { return now }, Heartbeat: time.Hour,
	}, staticIdentityReviewer{identity: identity}, store)
	if err != nil {
		t.Fatal(err)
	}
	client, agent := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go server.handleConnection(ctx, agent)
	if err := WriteFrame(client, Request{SchemaVersion: SchemaVersion, Operation: OperationAuthorizeWatch, Resource: ResourceBluetoothAudio, Token: "token"}); err != nil {
		t.Fatal(err)
	}
	var snapshot Response
	if err := ReadFrame(client, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Type != MessageTypeAuthorizationSnapshot || len(snapshot.Capabilities) != 1 {
		t.Fatalf("unexpected snapshot: %#v", snapshot)
	}
	publicKey, err := deviceaccessticket.LoadPublicKey(server.config.PublicKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := deviceaccessticket.VerifyTicket(publicKey, snapshot.Capabilities[0].Ticket, deviceaccessticket.VerifyOptions{
		Now: now, Node: "node-a", Ref: "audio-1", Direction: "capture",
	})
	if err != nil {
		t.Fatal(err)
	}
	if claims.PodUID != string(identity.PodUID) || claims.SessionRef != "bt-session" || claims.HolderEpoch != 1 || len(publicKey) != ed25519.PublicKeySize {
		t.Fatalf("unexpected ticket claims: %#v", claims)
	}

	store.Delete(identity.Namespace, "dag-1")
	if err := ReadFrame(client, &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Capabilities) != 0 {
		t.Fatalf("revoked snapshot still has capabilities: %#v", snapshot)
	}
	_ = client.Close()
}

type rejectingIdentityReviewer struct{}

func (rejectingIdentityReviewer) Review(context.Context, string) (PodIdentity, error) {
	return PodIdentity{}, errors.New("no token expected")
}

func TestAgentBindingsWatchPushesTicketBindingsAndRevocation(t *testing.T) {
	directory := t.TempDir()
	store := NewGrantStore()
	grant := &appv1alpha1.DeviceAccessGrant{
		ObjectMeta: metav1.ObjectMeta{Name: "dag-1", Namespace: "demo-alice"},
		Spec: appv1alpha1.DeviceAccessGrantSpec{
			PodName: "demo-1", PodUID: types.UID("pod-uid"), Node: "node-a",
			Capabilities: []appv1alpha1.DeviceAccessCapability{
				{SessionRef: "bt-session", HolderEpoch: 2, Ref: "audio-1", Direction: appv1alpha1.DeviceAccessDirectionCapture, State: appv1alpha1.DeviceAccessCapabilityStateReady},
				{SessionRef: "bt-session", HolderEpoch: 2, Ref: "audio-1", Direction: appv1alpha1.DeviceAccessDirectionPlayback, State: appv1alpha1.DeviceAccessCapabilityStateOffline},
			},
		},
	}
	store.Upsert(grant)
	server, err := NewAgentServer(AgentServerConfig{
		NodeName: "node-a", SocketPath: filepath.Join(directory, "agent.sock"),
		PrivateKeyPath: filepath.Join(directory, "state", "ticket.key"), PublicKeyPath: filepath.Join(directory, "runtime", "ticket.pub"),
		Heartbeat: time.Hour,
	}, rejectingIdentityReviewer{}, store)
	if err != nil {
		t.Fatal(err)
	}
	client, agent := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go server.handleConnection(ctx, agent)
	if err := WriteFrame(client, bindings.Request{SchemaVersion: bindings.SchemaVersion, Operation: bindings.OperationWatch}); err != nil {
		t.Fatal(err)
	}
	var snapshot bindings.Snapshot
	if err := ReadFrame(client, &snapshot); err != nil {
		t.Fatal(err)
	}
	want := bindings.Key("demo-alice", "pod-uid", "bt-session", 2, "audio-1", "capture")
	if snapshot.Type != bindings.MessageTypeSnapshot || snapshot.Node != "node-a" || len(snapshot.Bindings) != 1 || snapshot.Bindings[0] != want {
		t.Fatalf("unexpected bindings snapshot: %#v", snapshot)
	}

	store.Delete(grant.Namespace, grant.Name)
	if err := ReadFrame(client, &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Bindings) != 0 {
		t.Fatalf("revoked grant is still bound: %#v", snapshot)
	}
	_ = client.Close()
}
