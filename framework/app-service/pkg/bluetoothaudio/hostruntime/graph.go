package hostruntime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/bluetoothaudio"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
)

const (
	deviceType   = "PipeWire:Interface:Device"
	nodeType     = "PipeWire:Interface:Node"
	portType     = "PipeWire:Interface:Port"
	clientType   = "PipeWire:Interface:Client"
	coreType     = "PipeWire:Interface:Core"
	factoryType  = "PipeWire:Interface:Factory"
	accessEngine = "org.olares.bluetooth-audio"
)

var bluezPath = regexp.MustCompile("^/org/bluez/(hci[0-9]+)/dev_([0-9A-Fa-f]{2}(?:_[0-9A-Fa-f]{2}){5})$")

type graphObject struct {
	ID   int    `json:"id"`
	Type string `json:"type"`
	Info struct {
		Props  map[string]any `json:"props"`
		Params struct {
			ActiveProfiles []struct {
				Name string `json:"name"`
			} `json:"Profile"`
			Profiles []struct {
				Available string          `json:"available"`
				Classes   json.RawMessage `json:"classes"`
			} `json:"EnumProfile"`
		} `json:"params"`
	} `json:"info"`
}

func (object graphObject) property(name string) string {
	switch value := object.Info.Props[name].(type) {
	case string:
		return value
	case bool:
		return strconv.FormatBool(value)
	case json.Number:
		return value.String()
	default:
		return ""
	}
}

func (object graphObject) parent(name string) (int, bool) {
	id, err := strconv.Atoi(object.property(name))
	return id, err == nil && id > 0
}

type graph map[int]graphObject

func decodeGraph(data []byte) (graph, error) {
	var objects []graphObject
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	if err := decoder.Decode(&objects); err != nil {
		return nil, err
	}
	result := make(graph, len(objects))
	for _, object := range objects {
		if _, exists := result[object.ID]; exists || object.ID < 0 {
			return nil, fmt.Errorf("invalid PipeWire object ID %d", object.ID)
		}
		result[object.ID] = object
	}
	if result[0].Type != coreType {
		return nil, fmt.Errorf("no PipeWire Core in graph")
	}
	return result, nil
}

func (objects graph) devicePath(node graphObject) string {
	if node.Type != nodeType {
		return ""
	}
	deviceID, ok := node.parent("device.id")
	if !ok {
		return ""
	}
	device := objects[deviceID]
	if device.Type != deviceType || device.property("device.api") != "bluez5" {
		return ""
	}
	// The protocol supplies client.id. Never accept a client-created node
	// which only claims to be the child of a BlueZ hardware device.
	owner, haveOwner := device.parent("client.id")
	nodeOwner, haveNodeOwner := node.parent("client.id")
	if !haveOwner || !haveNodeOwner || !objects.sameHostProcess(owner, nodeOwner) {
		return ""
	}
	return device.property("api.bluez5.path")
}

func (objects graph) sameHostProcess(firstID, secondID int) bool {
	if firstID == secondID {
		return true
	}
	first, second := objects[firstID], objects[secondID]
	if first.Type != clientType || second.Type != clientType {
		return false
	}
	pid, uid := first.property("pipewire.sec.pid"), first.property("pipewire.sec.uid")
	return pid != "" && uid != "" && pid == second.property("pipewire.sec.pid") &&
		uid == second.property("pipewire.sec.uid")
}

func profileDirections(raw json.RawMessage) (capture, playback bool) {
	// SPA emits nested tuples [media class, count, property, devices].
	var classes [][]json.RawMessage
	if json.Unmarshal(raw, &classes) != nil {
		return false, false
	}
	for _, class := range classes {
		if len(class) < 2 {
			continue
		}
		var name string
		var count int
		if json.Unmarshal(class[0], &name) != nil || json.Unmarshal(class[1], &count) != nil || count < 1 {
			continue
		}
		capture = capture || name == "Audio/Source"
		playback = playback || name == "Audio/Sink"
	}
	return capture, playback
}

type endpoint struct {
	bluezPath string
}

type inventory struct {
	report   deviceinventory.BluetoothAudioInventory
	byAccess map[bluetoothaudio.Access]endpoint
}

func (objects graph) inventory(node string, adapters map[string]string, now time.Time) inventory {
	result := inventory{
		report:   deviceinventory.BluetoothAudioInventory{SchemaVersion: 1, ReportedAt: now.UTC()},
		byAccess: make(map[bluetoothaudio.Access]endpoint),
	}
	counts := make(map[string]int)
	for _, device := range objects {
		if device.Type == deviceType && device.property("device.api") == "bluez5" {
			counts[device.property("api.bluez5.path")]++
		}
	}
	for _, device := range objects {
		if device.Type != deviceType || device.property("device.api") != "bluez5" {
			continue
		}
		path := device.property("api.bluez5.path")
		parts := bluezPath.FindStringSubmatch(path)
		if len(parts) != 3 || counts[path] != 1 {
			continue
		}
		address := strings.ToUpper(strings.ReplaceAll(parts[2], "_", ":"))
		if own := device.property("api.bluez5.address"); own != "" && !strings.EqualFold(own, address) {
			continue
		}
		identity := path
		if adapter := adapters[parts[1]]; adapter != "" {
			identity = adapter + "/" + address
		}
		id := sha256.Sum256([]byte(identity))
		name := device.property("device.description")
		if name == "" {
			name = address
		}
		item := deviceinventory.Item{
			UID: hex.EncodeToString(id[:]), ResourceName: "bluetooth-audio-" + hex.EncodeToString(id[:]),
			DisplayName: name, Online: true, Selectable: true, Adapter: parts[1], Address: address,
			AccessMode: "shared", Node: node,
		}
		var capture, playback bool
		for _, profile := range device.Info.Params.Profiles {
			if profile.Available == "no" {
				continue
			}
			input, output := profileDirections(profile.Classes)
			capture = capture || input
			playback = playback || output
		}
		for _, candidate := range objects {
			if objects.devicePath(candidate) != path || candidate.property("api.bluez5.internal") == "true" {
				continue
			}
			capture = capture || candidate.property("media.class") == "Audio/Source"
			playback = playback || candidate.property("media.class") == "Audio/Sink"
		}
		if capture {
			item.Type = bluetoothaudio.Capture
			result.report.Capture = append(result.report.Capture, item)
			result.byAccess[bluetoothaudio.Access{Type: item.Type, Ref: item.ResourceName}] = endpoint{bluezPath: path}
		}
		if playback {
			item.Type = bluetoothaudio.Playback
			result.report.Playback = append(result.report.Playback, item)
			result.byAccess[bluetoothaudio.Access{Type: item.Type, Ref: item.ResourceName}] = endpoint{bluezPath: path}
		}
	}
	sortItems := func(items []deviceinventory.Item) {
		slices.SortFunc(items, func(a, b deviceinventory.Item) int { return strings.Compare(a.ResourceName, b.ResourceName) })
	}
	sortItems(result.report.Capture)
	sortItems(result.report.Playback)
	return result
}

// scope is serialized only into properties of the trusted SecurityContext
// listener. Its contents are a list of directional BlueZ paths.
type scope struct {
	id      string
	allowed map[string]struct{}
}

func (inventory inventory) scope(grant bluetoothaudio.Grant) (scope, error) {
	dir, err := grant.SocketDirectory()
	if err != nil {
		return scope{}, err
	}
	result := scope{id: dir[strings.LastIndexByte(dir, '/')+1:], allowed: make(map[string]struct{})}
	for _, access := range grant.Access {
		target, ok := inventory.byAccess[access]
		if !ok {
			return scope{}, fmt.Errorf("Bluetooth device %q is no longer available for %s", access.Ref, access.Type)
		}
		direction := "r"
		if access.Type == bluetoothaudio.Playback {
			direction = "w"
		}
		result.allowed[direction+target.bluezPath] = struct{}{}
	}
	return result, nil
}

type deviceState struct {
	Profile string `json:"profile"`
}

func (scope scope) deviceState(objects graph) map[string]deviceState {
	result := make(map[string]deviceState)
	for _, device := range objects {
		if device.Type != deviceType || device.property("device.api") != "bluez5" {
			continue
		}
		path := device.property("api.bluez5.path")
		if _, capture := scope.allowed["r"+path]; !capture {
			if _, playback := scope.allowed["w"+path]; !playback {
				continue
			}
		}
		if len(device.Info.Params.ActiveProfiles) == 1 {
			result[path] = deviceState{Profile: device.Info.Params.ActiveProfiles[0].Name}
		}
	}
	return result
}

func (scope scope) metadata() string {
	keys := make([]string, 0, len(scope.allowed))
	for key := range scope.allowed {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return strings.Join(keys, ",")
}
