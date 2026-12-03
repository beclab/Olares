package audiobroker

const (
	OperationList     = "list"
	OperationCapture  = "capture"
	OperationPlayback = "playback"
)

type BrokerRequest struct {
	Token     string `json:"token"`
	Operation string `json:"operation"`
	Ref       string `json:"ref,omitempty"`
	Direction string `json:"direction,omitempty"`
}

type BrokerResponse struct {
	OK            bool                                  `json:"ok"`
	Error         string                                `json:"error,omitempty"`
	Authorization *BluetoothAudioAuthorizationsResponse `json:"authorization,omitempty"`
}

type BluetoothAudioAdapterAuthorization struct {
	Ref         string   `json:"ref"`
	Adapter     string   `json:"adapter"`
	Permissions []string `json:"permissions"`
}

type BluetoothAudioCapabilityAuthorization struct {
	Ref            string   `json:"ref"`
	AdapterRef     string   `json:"adapterRef"`
	Adapter        string   `json:"adapter"`
	Address        string   `json:"address"`
	Direction      string   `json:"direction"`
	Backend        string   `json:"backend"`
	SessionManager string   `json:"sessionManager"`
	Profiles       []string `json:"profiles,omitempty"`
}

type BluetoothAudioAuthorizationsResponse struct {
	Node         string                                  `json:"node"`
	PodUID       string                                  `json:"podUID"`
	Workload     string                                  `json:"workload"`
	Adapters     []BluetoothAudioAdapterAuthorization    `json:"adapters"`
	Capabilities []BluetoothAudioCapabilityAuthorization `json:"capabilities"`
}
