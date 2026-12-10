package deviceaccess

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/bindings"
	deviceaccessticket "github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/ticket"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

const (
	AgentTokenAudience = "olares-device-access"
	// AgentClientGID is the group of the unprivileged audio proxy sidecar and
	// owns the agent socket; the gateway sidecar and host broker run as root.
	AgentClientGID = 65532

	defaultHeartbeat   = 30 * time.Second
	requestReadTimeout = 10 * time.Second
	// agentCallTimeout bounds the API calls made while a client holds a slot.
	agentCallTimeout = 10 * time.Second

	defaultWriteTimeout         = 10 * time.Second
	defaultMaxConnections       = 256
	defaultMaxConnectionsPerPod = 8
	// The host broker is the only bindings watcher; a few cover its restarts.
	defaultMaxBindingsWatches = 4

	maxSessionEventFutureSkew = 30 * time.Second
)

type PodIdentity struct {
	Namespace string
	PodName   string
	PodUID    types.UID
}

type IdentityReviewer interface {
	Review(context.Context, string) (PodIdentity, error)
}

// KubernetesIdentityReviewer authenticates a projected service-account token
// and verifies that its bound Pod still exists on this agent's node.
type KubernetesIdentityReviewer struct {
	Client   kubernetes.Interface
	NodeName string
}

func (r *KubernetesIdentityReviewer) Review(ctx context.Context, token string) (PodIdentity, error) {
	review, err := r.Client.AuthenticationV1().TokenReviews().Create(ctx, &authenticationv1.TokenReview{
		Spec: authenticationv1.TokenReviewSpec{Token: token, Audiences: []string{AgentTokenAudience}},
	}, metav1.CreateOptions{})
	if err != nil {
		return PodIdentity{}, fmt.Errorf("review device access token: %w", err)
	}
	if !review.Status.Authenticated || !stringSliceContains(review.Status.Audiences, AgentTokenAudience) {
		return PodIdentity{}, errors.New("device access token was not authenticated for the required audience")
	}
	username := strings.Split(review.Status.User.Username, ":")
	if len(username) != 4 || username[0] != "system" || username[1] != "serviceaccount" {
		return PodIdentity{}, errors.New("device access token is not a service account token")
	}
	podName := tokenExtra(review.Status.User.Extra, "authentication.kubernetes.io/pod-name")
	podUID := types.UID(tokenExtra(review.Status.User.Extra, "authentication.kubernetes.io/pod-uid"))
	if podName == "" || podUID == "" {
		return PodIdentity{}, errors.New("device access token is not bound to a Pod")
	}
	pod, err := r.Client.CoreV1().Pods(username[2]).Get(ctx, podName, metav1.GetOptions{})
	if err != nil {
		return PodIdentity{}, fmt.Errorf("get token Pod: %w", err)
	}
	if pod.UID != podUID || pod.Spec.NodeName != r.NodeName {
		return PodIdentity{}, errors.New("device access token does not identify a live Pod on this node")
	}
	return PodIdentity{Namespace: username[2], PodName: podName, PodUID: podUID}, nil
}

// GrantStore is the informer-backed in-memory view used by socket handlers.
// Grants are keyed by object name: while the controller replaces a Pod's
// grant, the old and new objects briefly coexist and their informer events may
// arrive in any order. Exactly one grant per Pod is effective at a time.
type GrantStore struct {
	mu             sync.RWMutex
	grants         map[string]*appv1alpha1.DeviceAccessGrant
	subscribers    map[string]map[chan struct{}]struct{}
	allSubscribers map[chan struct{}]struct{}
}

func NewGrantStore() *GrantStore {
	return &GrantStore{
		grants:         make(map[string]*appv1alpha1.DeviceAccessGrant),
		subscribers:    make(map[string]map[chan struct{}]struct{}),
		allSubscribers: make(map[chan struct{}]struct{}),
	}
}

func (s *GrantStore) Upsert(grant *appv1alpha1.DeviceAccessGrant) {
	key := grantObjectKey(grant.Namespace, grant.Name)
	s.mu.Lock()
	defer s.mu.Unlock()
	if previous := s.grants[key]; previous != nil && previous.Spec.PodUID != grant.Spec.PodUID {
		s.notifyLocked(grantStoreKey(previous.Namespace, previous.Spec.PodUID))
	}
	s.grants[key] = grant.DeepCopy()
	s.notifyLocked(grantStoreKey(grant.Namespace, grant.Spec.PodUID))
}

// Delete removes one grant object; other grants of the same Pod stay.
func (s *GrantStore) Delete(namespace, name string) {
	key := grantObjectKey(namespace, name)
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.grants[key]
	if previous == nil {
		return
	}
	delete(s.grants, key)
	s.notifyLocked(grantStoreKey(previous.Namespace, previous.Spec.PodUID))
}

// Get returns the Pod's effective grant. Grants are never merged, since a
// superseded grant may carry permissions the current one has dropped.
func (s *GrantStore) Get(namespace string, podUID types.UID) *appv1alpha1.DeviceAccessGrant {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var effective *appv1alpha1.DeviceAccessGrant
	for _, grant := range s.grants {
		if grant.Namespace == namespace && grant.Spec.PodUID == podUID && supersedes(grant, effective) {
			effective = grant
		}
	}
	if effective == nil {
		return nil
	}
	return effective.DeepCopy()
}

// supersedes prefers the most recently created grant, which is the one the
// controller maintains; the name breaks ties deterministically.
func supersedes(candidate, current *appv1alpha1.DeviceAccessGrant) bool {
	if current == nil {
		return true
	}
	if !candidate.CreationTimestamp.Equal(&current.CreationTimestamp) {
		return current.CreationTimestamp.Before(&candidate.CreationTimestamp)
	}
	return candidate.Name > current.Name
}

func (s *GrantStore) Subscribe(namespace string, podUID types.UID) (<-chan struct{}, func()) {
	key := grantStoreKey(namespace, podUID)
	updates := make(chan struct{}, 1)
	s.mu.Lock()
	if s.subscribers[key] == nil {
		s.subscribers[key] = make(map[chan struct{}]struct{})
	}
	s.subscribers[key][updates] = struct{}{}
	s.mu.Unlock()
	return updates, func() {
		s.mu.Lock()
		delete(s.subscribers[key], updates)
		if len(s.subscribers[key]) == 0 {
			delete(s.subscribers, key)
		}
		s.mu.Unlock()
	}
}

// SubscribeAll notifies on a change to any grant on the node.
func (s *GrantStore) SubscribeAll() (<-chan struct{}, func()) {
	updates := make(chan struct{}, 1)
	s.mu.Lock()
	s.allSubscribers[updates] = struct{}{}
	s.mu.Unlock()
	return updates, func() {
		s.mu.Lock()
		delete(s.allSubscribers, updates)
		s.mu.Unlock()
	}
}

// AudioBindings returns the binding keys of every Ready audio capability on
// the node, matching the claims of the tickets issued for them.
func (s *GrantStore) AudioBindings() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	effective := make(map[string]*appv1alpha1.DeviceAccessGrant)
	for _, grant := range s.grants {
		pod := grantStoreKey(grant.Namespace, grant.Spec.PodUID)
		if supersedes(grant, effective[pod]) {
			effective[pod] = grant
		}
	}
	keys := make([]string, 0)
	for _, grant := range effective {
		for _, capability := range grant.Spec.Capabilities {
			if capability.State != appv1alpha1.DeviceAccessCapabilityStateReady {
				continue
			}
			keys = append(keys, bindings.Key(grant.Namespace, string(grant.Spec.PodUID),
				capability.SessionRef, capability.HolderEpoch, capability.Ref, string(capability.Direction)))
		}
	}
	sort.Strings(keys)
	return keys
}

func (s *GrantStore) notifyLocked(key string) {
	for updates := range s.subscribers[key] {
		select {
		case updates <- struct{}{}:
		default:
		}
	}
	for updates := range s.allSubscribers {
		select {
		case updates <- struct{}{}:
		default:
		}
	}
}

func grantStoreKey(namespace string, podUID types.UID) string {
	return namespace + "\x00" + string(podUID)
}

func grantObjectKey(namespace, name string) string {
	return namespace + "/" + name
}

type AgentServerConfig struct {
	NodeName       string
	SocketPath     string
	PrivateKeyPath string
	PublicKeyPath  string
	TicketTTL      time.Duration
	RenewBefore    time.Duration
	Heartbeat      time.Duration
	Now            func() time.Time
	// SocketGroup, when set, owns the socket so its non-root clients can
	// connect; the socket is never writable by other users.
	SocketGroup *int
	// WriteTimeout bounds each frame written to a client, so a peer that stops
	// reading cannot pin a handler and its subscription.
	WriteTimeout time.Duration
	// MaxConnections caps all open connections, including unauthenticated
	// ones; further connections are closed on accept.
	MaxConnections int
	// MaxConnectionsPerPod caps the authenticated connections of one Pod.
	MaxConnectionsPerPod int
	// MaxBindingsWatches caps the tokenless bindings watches.
	MaxBindingsWatches int
}

type AgentServer struct {
	config     AgentServerConfig
	reviewer   IdentityReviewer
	store      *GrantStore
	sessions   SessionEventWriter
	privateKey ed25519.PrivateKey
	limiter    connectionLimiter
}

// connectionLimiter counts open connections per key.
type connectionLimiter struct {
	mu     sync.Mutex
	counts map[string]int
}

func (l *connectionLimiter) acquire(key string, limit int) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.counts[key] >= limit {
		return nil, false
	}
	if l.counts == nil {
		l.counts = make(map[string]int)
	}
	l.counts[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.counts[key]--; l.counts[key] <= 0 {
				delete(l.counts, key)
			}
		})
	}, true
}

func NewAgentServer(config AgentServerConfig, reviewer IdentityReviewer, store *GrantStore) (*AgentServer, error) {
	return NewAgentServerWithSessions(config, reviewer, store, nil)
}

func NewAgentServerWithSessions(config AgentServerConfig, reviewer IdentityReviewer, store *GrantStore, sessions SessionEventWriter) (*AgentServer, error) {
	if config.NodeName == "" || config.SocketPath == "" || config.PrivateKeyPath == "" || config.PublicKeyPath == "" {
		return nil, errors.New("node name, socket path, private key path and public key path are required")
	}
	if reviewer == nil || store == nil {
		return nil, errors.New("identity reviewer and grant store are required")
	}
	if config.TicketTTL == 0 {
		config.TicketTTL = deviceaccessticket.DefaultTicketTTL
	}
	if config.RenewBefore == 0 {
		config.RenewBefore = deviceaccessticket.DefaultTicketRenewBefore
	}
	if config.Heartbeat == 0 {
		config.Heartbeat = defaultHeartbeat
	}
	if config.WriteTimeout == 0 {
		config.WriteTimeout = defaultWriteTimeout
	}
	if config.MaxConnections == 0 {
		config.MaxConnections = defaultMaxConnections
	}
	if config.MaxConnectionsPerPod == 0 {
		config.MaxConnectionsPerPod = defaultMaxConnectionsPerPod
	}
	if config.MaxBindingsWatches == 0 {
		config.MaxBindingsWatches = defaultMaxBindingsWatches
	}
	if config.TicketTTL <= config.RenewBefore || config.Heartbeat <= 0 {
		return nil, errors.New("ticket TTL must exceed renew-before and heartbeat must be positive")
	}
	if config.WriteTimeout < 0 || config.MaxConnections < 0 || config.MaxConnectionsPerPod < 0 || config.MaxBindingsWatches < 0 {
		return nil, errors.New("write timeout and connection limits must be positive")
	}
	privateKey, err := deviceaccessticket.LoadOrCreateSigningKey(config.PrivateKeyPath)
	if err != nil {
		return nil, err
	}
	if err := deviceaccessticket.WritePublicKey(config.PublicKeyPath, privateKey.Public().(ed25519.PublicKey)); err != nil {
		return nil, err
	}
	return &AgentServer{config: config, reviewer: reviewer, store: store, sessions: sessions, privateKey: privateKey}, nil
}

func (s *AgentServer) Run(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.config.SocketPath), 0o755); err != nil {
		return fmt.Errorf("create agent runtime directory: %w", err)
	}
	if info, err := os.Lstat(s.config.SocketPath); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("refuse to remove non-socket at %s", s.config.SocketPath)
		}
		if err := os.Remove(s.config.SocketPath); err != nil {
			return fmt.Errorf("remove stale agent socket: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect agent socket: %w", err)
	}
	listener, err := net.Listen("unix", s.config.SocketPath)
	if err != nil {
		return fmt.Errorf("listen on device access socket: %w", err)
	}
	defer listener.Close()
	defer os.Remove(s.config.SocketPath)
	if s.config.SocketGroup != nil {
		if err := os.Chown(s.config.SocketPath, -1, *s.config.SocketGroup); err != nil {
			return fmt.Errorf("set device access socket group: %w", err)
		}
	}
	if err := os.Chmod(s.config.SocketPath, 0o660); err != nil {
		return fmt.Errorf("set device access socket mode: %w", err)
	}
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()
	slots := make(chan struct{}, s.config.MaxConnections)
	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept device access connection: %w", err)
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				s.handleConnection(ctx, connection)
			}()
		default:
			// Answering would let a flood stall the accept loop; clients treat
			// the closed connection as retryable.
			_ = connection.Close()
		}
	}
}

func (s *AgentServer) handleConnection(ctx context.Context, connection net.Conn) {
	defer connection.Close()
	_ = connection.SetReadDeadline(time.Now().Add(requestReadTimeout))
	var request Request
	if err := ReadFrameLimit(connection, &request, MaxRequestSize); err != nil {
		_ = s.writeError(connection, ErrorCodeInvalidRequest, err.Error(), false)
		return
	}
	_ = connection.SetReadDeadline(time.Time{})
	if request.SchemaVersion == bindings.SchemaVersion && request.Operation == bindings.OperationWatch {
		release, ok := s.limiter.acquire("bindings", s.config.MaxBindingsWatches)
		if !ok {
			_ = s.writeError(connection, ErrorCodeExhausted, "too many bindings watches", true)
			return
		}
		defer release()
		s.handleBindingsWatch(ctx, connection)
		return
	}
	if request.SchemaVersion != SchemaVersion || request.Token == "" {
		_ = s.writeError(connection, ErrorCodeInvalidRequest, "unsupported authorization watch request", false)
		return
	}
	reviewCtx, cancel := context.WithTimeout(ctx, agentCallTimeout)
	identity, err := s.reviewer.Review(reviewCtx, request.Token)
	cancel()
	if err != nil {
		_ = s.writeError(connection, ErrorCodeUnauthenticated, err.Error(), false)
		return
	}
	release, ok := s.limiter.acquire("pod\x00"+string(identity.PodUID), s.config.MaxConnectionsPerPod)
	if !ok {
		_ = s.writeError(connection, ErrorCodeExhausted, "too many device access connections from this Pod", true)
		return
	}
	defer release()
	switch request.Operation {
	case OperationAuthorizeWatch:
		if request.Resource != ResourceBluetoothAudio {
			_ = s.writeError(connection, ErrorCodeInvalidRequest, "unsupported authorization resource", false)
			return
		}
		s.handleAuthorizationWatch(ctx, connection, identity)
	case OperationBluetoothSessionEvent:
		s.handleBluetoothSessionEvent(ctx, connection, identity, request)
	default:
		_ = s.writeError(connection, ErrorCodeInvalidRequest, "unsupported device access operation", false)
	}
}

func (s *AgentServer) handleAuthorizationWatch(ctx context.Context, connection net.Conn, identity PodIdentity) {
	updates, unsubscribe := s.store.Subscribe(identity.Namespace, identity.PodUID)
	defer unsubscribe()
	if err := s.writeSnapshot(connection, identity); err != nil {
		return
	}

	closed := peerClosed(connection)
	heartbeat := time.NewTicker(s.config.Heartbeat)
	defer heartbeat.Stop()
	refresh := time.NewTicker(s.config.TicketTTL - s.config.RenewBefore)
	defer refresh.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-closed:
			return
		case <-updates:
			if err := s.writeSnapshot(connection, identity); err != nil {
				return
			}
		case now := <-heartbeat.C:
			if err := s.writeFrame(connection, Response{SchemaVersion: SchemaVersion, Type: MessageTypeHeartbeat, Time: &now}); err != nil {
				return
			}
		case <-refresh.C:
			if err := s.writeSnapshot(connection, identity); err != nil {
				return
			}
		}
	}
}

// handleBindingsWatch serves the host audio broker. It needs no token because
// the snapshot only carries digests. A read-only mount does not stop a Pod
// from connecting to the socket, so these watches have their own small cap.
func (s *AgentServer) handleBindingsWatch(ctx context.Context, connection net.Conn) {
	updates, unsubscribe := s.store.SubscribeAll()
	defer unsubscribe()
	closed := peerClosed(connection)
	heartbeat := time.NewTicker(s.config.Heartbeat)
	defer heartbeat.Stop()
	for {
		if err := s.writeFrame(connection, bindings.Snapshot{
			SchemaVersion: bindings.SchemaVersion, Type: bindings.MessageTypeSnapshot,
			Node: s.config.NodeName, Bindings: s.store.AudioBindings(), Time: s.now(),
		}); err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-closed:
			return
		case <-updates:
		case <-heartbeat.C:
		}
	}
}

func (s *AgentServer) now() time.Time {
	if s.config.Now != nil {
		return s.config.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *AgentServer) handleBluetoothSessionEvent(ctx context.Context, connection net.Conn, identity PodIdentity, request Request) {
	if s.sessions == nil {
		_ = s.writeError(connection, ErrorCodeInternal, "Bluetooth session event writer is unavailable", true)
		return
	}
	grant := s.store.Get(identity.Namespace, identity.PodUID)
	if grant == nil || grant.Spec.Node != s.config.NodeName || grant.Spec.PodName != identity.PodName || grant.Spec.PodUID != identity.PodUID {
		_ = s.writeError(connection, ErrorCodePermissionDenied, "Pod has no active device access grant", false)
		return
	}
	if err := ValidateSessionEvent(grant, &request); err != nil {
		_ = s.writeError(connection, ErrorCodePermissionDenied, err.Error(), false)
		return
	}
	// RequestedAt orders events across Pods, so a future timestamp would pin
	// the session holder. The gateway shares this node's clock.
	if request.RequestedAt.After(s.now().Add(maxSessionEventFutureSkew)) {
		_ = s.writeError(connection, ErrorCodeInvalidRequest, "Bluetooth event requestedAt is in the future", false)
		return
	}
	persistCtx, cancel := context.WithTimeout(ctx, agentCallTimeout)
	accepted, err := s.sessions.Persist(persistCtx, grant, request)
	cancel()
	if err != nil {
		code := ErrorCodeInternal
		if errors.Is(err, ErrStaleSessionSequence) || errors.Is(err, ErrConflictingSessionSequence) || errors.Is(err, ErrSupersededSessionEvent) {
			code = ErrorCodeConflict
		}
		_ = s.writeError(connection, code, err.Error(), code == ErrorCodeInternal)
		return
	}
	_ = s.writeFrame(connection, Response{SchemaVersion: SchemaVersion, Type: MessageTypeSessionAccepted, AcceptedSequence: accepted})
}

func (s *AgentServer) writeSnapshot(connection net.Conn, identity PodIdentity) error {
	response := Response{
		SchemaVersion: SchemaVersion, Type: MessageTypeAuthorizationSnapshot,
		Node: s.config.NodeName, PodUID: string(identity.PodUID), Capabilities: []Capability{},
	}
	grant := s.store.Get(identity.Namespace, identity.PodUID)
	if grant == nil {
		response.Revision = emptyGrantRevision(identity)
		return s.writeFrame(connection, response)
	}
	if grant.Spec.Node != s.config.NodeName || grant.Spec.PodName != identity.PodName || grant.Spec.PodUID != identity.PodUID {
		return s.writeError(connection, ErrorCodePermissionDenied, "grant does not match the authenticated Pod", false)
	}
	revision, err := grantRevision(grant.Spec)
	if err != nil {
		return s.writeError(connection, ErrorCodeInternal, err.Error(), true)
	}
	response.Revision = revision
	now := s.now()
	for _, capability := range grant.Spec.Capabilities {
		if capability.State != appv1alpha1.DeviceAccessCapabilityStateReady {
			continue
		}
		claims, err := deviceaccessticket.NewTicketClaims(deviceaccessticket.ClaimsInput{
			Node: grant.Spec.Node, Namespace: grant.Namespace, PodName: grant.Spec.PodName,
			PodUID: string(grant.Spec.PodUID), Workload: grant.Spec.Workload,
			AdapterRef: capability.AdapterRef, Adapter: capability.Adapter, Address: capability.Address,
			Ref: capability.Ref, Direction: string(capability.Direction), GrantRevision: revision,
			SessionRef: capability.SessionRef, HolderEpoch: capability.HolderEpoch,
		}, now, s.config.TicketTTL)
		if err != nil {
			return s.writeError(connection, ErrorCodeInternal, err.Error(), true)
		}
		signedTicket, err := deviceaccessticket.SignTicket(s.privateKey, claims)
		if err != nil {
			return s.writeError(connection, ErrorCodeInternal, err.Error(), true)
		}
		response.Capabilities = append(response.Capabilities, Capability{
			SessionRef: capability.SessionRef, HolderEpoch: capability.HolderEpoch,
			Ref: capability.Ref, AdapterRef: capability.AdapterRef, Adapter: capability.Adapter,
			Address: capability.Address, Direction: string(capability.Direction), Backend: capability.Backend,
			SessionManager: capability.SessionManager, Profiles: append([]string(nil), capability.Profiles...), Ticket: signedTicket,
		})
	}
	return s.writeFrame(connection, response)
}

func (s *AgentServer) writeFrame(connection net.Conn, value any) error {
	if err := connection.SetWriteDeadline(time.Now().Add(s.config.WriteTimeout)); err != nil {
		return err
	}
	return WriteFrame(connection, value)
}

// peerClosed reports when a watch client hangs up. Watch clients send nothing
// after their request, so any read result ends the watch; without this a
// departed client would hold its slot until the next heartbeat write fails.
func peerClosed(connection net.Conn) <-chan struct{} {
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		var buffer [1]byte
		_, _ = connection.Read(buffer[:])
	}()
	return closed
}

func (s *AgentServer) writeError(connection net.Conn, code, message string, retryable bool) error {
	return s.writeFrame(connection, Response{
		SchemaVersion: SchemaVersion, Type: MessageTypeError, Code: code, Message: message, Retryable: retryable,
	})
}

func grantRevision(spec appv1alpha1.DeviceAccessGrantSpec) (string, error) {
	payload, err := json.Marshal(spec)
	if err != nil {
		return "", fmt.Errorf("marshal grant revision: %w", err)
	}
	digest := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

func emptyGrantRevision(identity PodIdentity) string {
	digest := sha256.Sum256([]byte(identity.Namespace + "\x00" + string(identity.PodUID) + "\x00empty"))
	return "sha256:" + hex.EncodeToString(digest[:])
}

func tokenExtra(extra map[string]authenticationv1.ExtraValue, key string) string {
	if values := extra[key]; len(values) > 0 {
		return values[0]
	}
	return ""
}

func stringSliceContains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

// PodIsRunning is shared by future session-event validation.
func PodIsRunning(pod *corev1.Pod) bool {
	return pod.DeletionTimestamp == nil && pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed
}
