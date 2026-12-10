package deviceaccess

import "time"

const (
	SchemaVersion = 1

	OperationAuthorizeWatch        = "authorize.watch"
	OperationBluetoothSessionEvent = "bluetooth.session.event"

	ResourceBluetoothAudio = "bluetooth.audio"

	MessageTypeAuthorizationSnapshot = "authorization.snapshot"
	MessageTypeSessionAccepted       = "bluetooth.session.accepted"
	MessageTypeHeartbeat             = "heartbeat"
	MessageTypeError                 = "error"

	ErrorCodeInvalidRequest   = "INVALID_REQUEST"
	ErrorCodeUnauthenticated  = "UNAUTHENTICATED"
	ErrorCodePermissionDenied = "PERMISSION_DENIED"
	ErrorCodeConflict         = "CONFLICT"
	ErrorCodeInternal         = "INTERNAL"
	ErrorCodeExhausted        = "RESOURCE_EXHAUSTED"
)

// Request is the common envelope accepted by the node-local device access
// agent. Operation selects the concrete payload fields that are required.
type Request struct {
	SchemaVersion int    `json:"schemaVersion"`
	Operation     string `json:"operation"`
	Resource      string `json:"resource,omitempty"`
	Token         string `json:"token"`

	Sequence    int64     `json:"sequence,omitempty"`
	Action      string    `json:"action,omitempty"`
	AdapterRef  string    `json:"adapterRef,omitempty"`
	Adapter     string    `json:"adapter,omitempty"`
	Address     string    `json:"address,omitempty"`
	ObjectPath  string    `json:"objectPath,omitempty"`
	RequestedAt time.Time `json:"requestedAt,omitempty"`
}

// Capability is one audio direction currently authorized for the calling Pod.
type Capability struct {
	SessionRef     string   `json:"sessionRef"`
	HolderEpoch    int64    `json:"holderEpoch"`
	Ref            string   `json:"ref"`
	AdapterRef     string   `json:"adapterRef"`
	Adapter        string   `json:"adapter"`
	Address        string   `json:"address"`
	Direction      string   `json:"direction"`
	Backend        string   `json:"backend,omitempty"`
	SessionManager string   `json:"sessionManager,omitempty"`
	Profiles       []string `json:"profiles,omitempty"`
	Ticket         string   `json:"ticket"`
}

// Response is one framed server message. AuthorizationSnapshot responses are
// always complete snapshots; clients must replace, not merge, their state.
type Response struct {
	SchemaVersion int          `json:"schemaVersion"`
	Type          string       `json:"type"`
	Revision      string       `json:"revision,omitempty"`
	Node          string       `json:"node,omitempty"`
	PodUID        string       `json:"podUID,omitempty"`
	Capabilities  []Capability `json:"capabilities"`
	Time          *time.Time   `json:"time,omitempty"`

	AcceptedSequence int64  `json:"acceptedSequence,omitempty"`
	Code             string `json:"code,omitempty"`
	Message          string `json:"message,omitempty"`
	Retryable        bool   `json:"retryable,omitempty"`
}
