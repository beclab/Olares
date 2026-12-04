package bluetoothaudio

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
)

const (
	Capture       = "device.bluetooth.capture"
	Playback      = "device.bluetooth.playback"
	InventoryKey  = "app.bytetrade.io/bluetooth-audio-inventory"
	GrantsKey     = "app.bytetrade.io/bluetooth-audio-grants"
	HostDirectory = "/run/olares/bluetooth-audio"
	MountPath     = "/run/olares/audio"
	Remote        = "pipewire-0"
)

func IsCapability(name string) bool { return name == Capture || name == Playback }

// Access identifies one direction on a headset in the node's audio inventory.
type Access struct {
	Type string `json:"type"`
	Ref  string `json:"ref"`
}

// Grant is the scope that admission injects and the node provider enforces.
// A provider must authenticate this scope against the live Application and
// admitted Workload, and withdraw its native PipeWire endpoint on revocation.
type Grant struct {
	ApplicationUID string   `json:"applicationUID"`
	Workload       string   `json:"workload"`
	Container      string   `json:"container"`
	Node           string   `json:"node"`
	Access         []Access `json:"access"`
}

// SocketDirectory identifies a grant, not a credential. Sorting keeps the
// path stable when an attachments update reorders grants for a container.
func (g Grant) SocketDirectory() (string, error) {
	if g.ApplicationUID == "" || g.Workload == "" || g.Container == "" || g.Node == "" || len(g.Access) == 0 {
		return "", fmt.Errorf("Bluetooth audio grant has no workload identity or device access")
	}
	g.Access = append([]Access(nil), g.Access...)
	sort.Slice(g.Access, func(i, j int) bool {
		if g.Access[i].Type != g.Access[j].Type {
			return g.Access[i].Type < g.Access[j].Type
		}
		return g.Access[i].Ref < g.Access[j].Ref
	})
	for i, item := range g.Access {
		if !IsCapability(item.Type) || item.Ref == "" || (i > 0 && g.Access[i-1] == item) {
			return "", fmt.Errorf("invalid Bluetooth audio access %q/%q", item.Type, item.Ref)
		}
	}
	encoded, err := json.Marshal(g)
	if err != nil {
		return "", err
	}
	id := sha256.Sum256(encoded)
	return filepath.Join(HostDirectory, hex.EncodeToString(id[:])), nil
}
