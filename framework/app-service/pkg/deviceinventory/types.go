package deviceinventory

// Annotation is the Node annotation populated by generic-device-plugin.
const Annotation = "bytetrade.io/devices"

// Item is one logical platform device. Node, Type and Reason are populated by
// app-service when it presents the inventory to callers; the remaining fields
// are published by generic-device-plugin.
type Item struct {
	UID              string   `json:"uid"`
	ResourceName     string   `json:"resourceName"`
	DisplayName      string   `json:"displayName,omitempty"`
	Online           bool     `json:"online"`
	Selectable       bool     `json:"selectable"`
	KernelPaths      []string `json:"kernelPaths,omitempty"`
	PortUnstable     bool     `json:"portUnstable,omitempty"`
	IdentityUnstable bool     `json:"identityUnstable,omitempty"`
	Adapter          string   `json:"adapter,omitempty"`
	Address          string   `json:"address,omitempty"`
	AccessMode       string   `json:"accessMode,omitempty"`
	Transport        string   `json:"transport,omitempty"`
	Backend          string   `json:"backend,omitempty"`
	SessionManager   string   `json:"sessionManager,omitempty"`
	ClientProtocols  []string `json:"clientProtocols,omitempty"`
	ParentRef        string   `json:"parentRef,omitempty"`
	AdapterRef       string   `json:"adapterRef,omitempty"`
	Directions       []string `json:"directions,omitempty"`
	Profiles         []string `json:"profiles,omitempty"`
	Paired           bool     `json:"paired,omitempty"`
	Connected        bool     `json:"connected,omitempty"`
	Trusted          bool     `json:"trusted,omitempty"`
	ServicesResolved bool     `json:"servicesResolved,omitempty"`
	UUIDs            []string `json:"uuids,omitempty"`
	Node             string   `json:"node"`
	Type             string   `json:"type"`
	Reason           string   `json:"reason,omitempty"`
}

// Inventory is schemaVersion 1 of the generic-device-plugin Node annotation.
type Inventory struct {
	SchemaVersion    int    `json:"schemaVersion"`
	Serial           []Item `json:"serial,omitempty"`
	Video            []Item `json:"video,omitempty"`
	Audio            []Item `json:"audio,omitempty"`
	HID              []Item `json:"hid,omitempty"`
	Bluetooth        []Item `json:"bluetooth,omitempty"`
	BluetoothDevices []Item `json:"bluetoothDevices,omitempty"`
	Gamepad          []Item `json:"gamepad,omitempty"`
	Truncated        bool   `json:"truncated,omitempty"`
}
