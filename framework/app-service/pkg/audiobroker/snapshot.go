package audiobroker

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Snapshot is rewritten after every successful discovery and re-stamped
// periodically while that discovery is still current. GeneratedAt lets readers
// such as the device plugin detect a broker that stopped refreshing.
type Snapshot struct {
	SchemaVersion int        `json:"schemaVersion"`
	GeneratedAt   time.Time  `json:"generatedAt"`
	Endpoints     []Endpoint `json:"endpoints,omitempty"`
}

type Endpoint struct {
	ID              string   `json:"id"`
	Adapter         string   `json:"adapter"`
	Address         string   `json:"address"`
	DisplayName     string   `json:"displayName,omitempty"`
	Backend         string   `json:"backend"`
	SessionManager  string   `json:"sessionManager"`
	ClientProtocols []string `json:"clientProtocols"`
	Directions      []string `json:"directions"`
	Profiles        []string `json:"profiles,omitempty"`
	Online          bool     `json:"online"`
	Selectable      bool     `json:"selectable"`
	Reason          string   `json:"reason,omitempty"`
	CaptureTargets  []string `json:"-"`
	PlaybackTargets []string `json:"-"`
}

type pulseCard struct {
	Name          string                  `json:"name"`
	Properties    map[string]string       `json:"properties"`
	Profiles      map[string]pulseProfile `json:"profiles"`
	ActiveProfile string                  `json:"active_profile"`
}

type pulseProfile struct {
	Sinks     int             `json:"sinks"`
	Sources   int             `json:"sources"`
	Available json.RawMessage `json:"available"`
}

type pulseObject struct {
	Name       string            `json:"name"`
	Properties map[string]string `json:"properties"`
}

// PulseProfileForDirection chooses a Bluetooth card profile that can expose
// the requested stream direction. Capture prefers the bidirectional headset
// profiles; playback prefers A2DP and then falls back to a headset profile.
// The returned names are suitable for `pactl set-card-profile`.
func PulseProfileForDirection(cardsJSON []byte, address, direction string) (string, string, error) {
	var cards []pulseCard
	if err := json.Unmarshal(cardsJSON, &cards); err != nil {
		return "", "", fmt.Errorf("decode PulseAudio cards: %w", err)
	}
	address = normalizeAddress(address)
	for _, card := range cards {
		if normalizeAddress(addressFrom(card.Name, card.Properties["device.string"])) != address {
			continue
		}
		bestName, bestScore := "", -1
		for name, profile := range card.Profiles {
			if !profileAvailable(profile.Available) {
				continue
			}
			score := pulseProfileDirectionScore(name, profile, direction)
			if score > bestScore || (score == bestScore && score >= 0 && name < bestName) {
				bestName, bestScore = name, score
			}
		}
		if bestScore >= 0 {
			return card.Name, bestName, nil
		}
		return "", "", fmt.Errorf("Bluetooth card %s has no available %s profile", card.Name, direction)
	}
	return "", "", fmt.Errorf("Bluetooth card for %s was not found", address)
}

func pulseProfileDirectionScore(name string, profile pulseProfile, direction string) int {
	lower := strings.ToLower(strings.ReplaceAll(name, "-", "_"))
	switch direction {
	case "capture":
		if profile.Sources <= 0 {
			return -1
		}
		if strings.Contains(lower, "handsfree") || strings.Contains(lower, "headset") {
			return 30
		}
		return 10
	case "playback":
		if profile.Sinks <= 0 {
			return -1
		}
		if strings.Contains(lower, "a2dp") {
			return 30
		}
		if strings.Contains(lower, "handsfree") || strings.Contains(lower, "headset") {
			return 20
		}
		return 10
	default:
		return -1
	}
}

type pipeWireObject struct {
	ID   int    `json:"id"`
	Type string `json:"type"`
	Info struct {
		Props map[string]interface{} `json:"props"`
	} `json:"info"`
}

var bluezDevicePath = regexp.MustCompile(`/org/bluez/(hci[0-9]+)/dev_([0-9A-Fa-f_]{17})`)
var addressPattern = regexp.MustCompile(`(?i)([0-9a-f]{2}(?:[_:-][0-9a-f]{2}){5})`)

func BlueZAdapters(tree string) map[string]string {
	result := make(map[string]string)
	for _, match := range bluezDevicePath.FindAllStringSubmatch(tree, -1) {
		result[normalizeAddress(match[2])] = match[1]
	}
	return result
}

func PulseAudioEndpoints(cardsJSON, sourcesJSON, sinksJSON []byte, adapters map[string]string) ([]Endpoint, error) {
	var cards []pulseCard
	if err := json.Unmarshal(cardsJSON, &cards); err != nil {
		return nil, fmt.Errorf("decode PulseAudio cards: %w", err)
	}
	var sources, sinks []pulseObject
	if len(sourcesJSON) > 0 {
		if err := json.Unmarshal(sourcesJSON, &sources); err != nil {
			return nil, fmt.Errorf("decode PulseAudio sources: %w", err)
		}
	}
	if len(sinksJSON) > 0 {
		if err := json.Unmarshal(sinksJSON, &sinks); err != nil {
			return nil, fmt.Errorf("decode PulseAudio sinks: %w", err)
		}
	}
	var result []Endpoint
	for _, card := range cards {
		if !strings.HasPrefix(card.Name, "bluez_card.") && card.Properties["device.bus"] != "bluetooth" {
			continue
		}
		address := addressFrom(card.Name, card.Properties["device.string"])
		adapter := adapters[address]
		if address == "" || adapter == "" {
			continue
		}
		directions, profiles := pulseDirections(card.Profiles)
		if len(directions) == 0 {
			continue
		}
		online := pulseEndpointPresent(address, sources, sinks)
		result = append(result, Endpoint{
			ID: "pulse:" + card.Name, Adapter: adapter, Address: address,
			DisplayName: card.Properties["device.description"], Backend: "pulseaudio", SessionManager: "pulseaudio",
			ClientProtocols: []string{"pulse"}, Directions: directions, Profiles: profiles,
			Online: true, Selectable: true,
			CaptureTargets:  pulseCaptureObjectNames(address, card.ActiveProfile, sources),
			PlaybackTargets: pulseObjectNames(address, card.ActiveProfile, sinks),
		})
		if !online {
			result[len(result)-1].Reason = "profileAvailable"
		}
	}
	return normalizeEndpoints(result), nil
}

func AttachPulseTargets(endpoints []Endpoint, cardsJSON, sourcesJSON, sinksJSON []byte) ([]Endpoint, error) {
	var cards []pulseCard
	if len(cardsJSON) > 0 {
		if err := json.Unmarshal(cardsJSON, &cards); err != nil {
			return nil, fmt.Errorf("decode PulseAudio cards: %w", err)
		}
	}
	activeProfiles := make(map[string]string, len(cards))
	for _, card := range cards {
		if address := addressFrom(card.Name, card.Properties["device.string"]); address != "" && card.ActiveProfile != "" {
			activeProfiles[address] = card.ActiveProfile
		}
	}
	var sources, sinks []pulseObject
	if len(sourcesJSON) > 0 {
		if err := json.Unmarshal(sourcesJSON, &sources); err != nil {
			return nil, fmt.Errorf("decode PulseAudio sources: %w", err)
		}
	}
	if len(sinksJSON) > 0 {
		if err := json.Unmarshal(sinksJSON, &sinks); err != nil {
			return nil, fmt.Errorf("decode PulseAudio sinks: %w", err)
		}
	}
	for i := range endpoints {
		activeProfile := activeProfiles[normalizeAddress(endpoints[i].Address)]
		endpoints[i].CaptureTargets = pulseCaptureObjectNames(endpoints[i].Address, activeProfile, sources)
		endpoints[i].PlaybackTargets = pulseObjectNames(endpoints[i].Address, activeProfile, sinks)
	}
	return endpoints, nil
}

func PipeWireEndpoints(dump []byte, adapters map[string]string, wirePlumber bool) ([]Endpoint, error) {
	var objects []pipeWireObject
	if err := json.Unmarshal(dump, &objects); err != nil {
		return nil, fmt.Errorf("decode PipeWire registry: %w", err)
	}
	type aggregate struct {
		address, adapter, name string
		directions             map[string]struct{}
		profiles               map[string]struct{}
	}
	byAddress := make(map[string]*aggregate)
	for _, object := range objects {
		props := object.Info.Props
		address := addressFrom(stringProp(props, "api.bluez5.address"), stringProp(props, "device.string"), stringProp(props, "node.name"))
		adapter := adapters[address]
		if address == "" || adapter == "" || (stringProp(props, "device.api") != "bluez5" && !strings.Contains(stringProp(props, "node.name"), "bluez")) {
			continue
		}
		entry := byAddress[address]
		if entry == nil {
			entry = &aggregate{address: address, adapter: adapter, directions: map[string]struct{}{}, profiles: map[string]struct{}{}}
			byAddress[address] = entry
		}
		if entry.name == "" {
			entry.name = stringProp(props, "device.description")
		}
		switch stringProp(props, "media.class") {
		case "Audio/Source":
			entry.directions["capture"] = struct{}{}
		case "Audio/Sink":
			entry.directions["playback"] = struct{}{}
		}
		if profile := stringProp(props, "api.bluez5.profile"); profile != "" {
			entry.profiles[profile] = struct{}{}
		}
	}
	var result []Endpoint
	for _, entry := range byAddress {
		directions := mapKeys(entry.directions)
		if len(directions) == 0 {
			continue
		}
		endpoint := Endpoint{ID: "pipewire:" + entry.address, Adapter: entry.adapter, Address: entry.address, DisplayName: entry.name,
			Backend: "pipewire", SessionManager: "wireplumber", ClientProtocols: []string{"pipewire", "pulse"},
			Directions: directions, Profiles: mapKeys(entry.profiles), Online: true, Selectable: wirePlumber}
		if !wirePlumber {
			endpoint.Reason = "unsupportedSessionManager"
		}
		result = append(result, endpoint)
	}
	return normalizeEndpoints(result), nil
}

func SelectEndpoints(pipewire, pulse []Endpoint) []Endpoint {
	selected := make(map[string]Endpoint, len(pipewire)+len(pulse))
	for _, endpoint := range pulse {
		selected[endpoint.Adapter+"\x00"+endpoint.Address] = endpoint
	}
	for _, endpoint := range pipewire {
		key := endpoint.Adapter + "\x00" + endpoint.Address
		current, exists := selected[key]
		if !exists || endpoint.Selectable || !current.Selectable {
			selected[key] = endpoint
		}
	}
	result := make([]Endpoint, 0, len(selected))
	for _, endpoint := range selected {
		result = append(result, endpoint)
	}
	return normalizeEndpoints(result)
}

func pulseDirections(profiles map[string]pulseProfile) ([]string, []string) {
	directions := map[string]struct{}{}
	profileNames := map[string]struct{}{}
	for name, profile := range profiles {
		lower := strings.ToLower(name)
		if !profileAvailable(profile.Available) || (!strings.Contains(lower, "headset") && !strings.Contains(lower, "handsfree") && !strings.Contains(lower, "a2dp")) {
			continue
		}
		if profile.Sources > 0 {
			directions["capture"] = struct{}{}
		}
		if profile.Sinks > 0 {
			directions["playback"] = struct{}{}
		}
		profileNames[name] = struct{}{}
	}
	return mapKeys(directions), mapKeys(profileNames)
}

func profileAvailable(raw json.RawMessage) bool {
	value := strings.Trim(strings.ToLower(string(raw)), `"`)
	return value != "false" && value != "no" && value != "not available"
}

func pulseEndpointPresent(address string, groups ...[]pulseObject) bool {
	needle := strings.ReplaceAll(address, ":", "_")
	for _, group := range groups {
		for _, object := range group {
			if strings.Contains(strings.ToUpper(object.Name), needle) || normalizeAddress(object.Properties["device.string"]) == address {
				return true
			}
		}
	}
	return false
}

// pulseObjectNames returns the sinks or sources of one peripheral. While a
// profile switch is in flight the sound server can still list the nodes of the
// previous profile, so a node whose profile is known and differs from the
// card's active profile is not a target. Nodes without profile information are
// kept.
func pulseObjectNames(address, activeProfile string, objects []pulseObject) []string {
	needle := strings.ReplaceAll(normalizeAddress(address), ":", "_")
	result := make([]string, 0)
	for _, object := range objects {
		if !strings.Contains(strings.ToUpper(object.Name), needle) && normalizeAddress(object.Properties["device.string"]) != normalizeAddress(address) {
			continue
		}
		if activeProfile != "" && !pulseProfileMatches(pulseObjectProfile(object), activeProfile) {
			continue
		}
		result = append(result, object.Name)
	}
	sort.Strings(result)
	return result
}

// pulseObjectProfile reports the Bluetooth profile a node belongs to. PulseAudio
// sets bluetooth.protocol and suffixes node names with the profile; PipeWire
// sets api.bluez5.profile and numbers its nodes instead.
func pulseObjectProfile(object pulseObject) string {
	for _, key := range []string{"bluetooth.protocol", "api.bluez5.profile"} {
		if profile := object.Properties[key]; profile != "" {
			return profile
		}
	}
	if index := strings.LastIndex(object.Name, "."); index >= 0 {
		suffix := strings.ToLower(object.Name[index+1:])
		if strings.Contains(suffix, "a2dp") || strings.Contains(suffix, "head_unit") || strings.Contains(suffix, "head-unit") {
			return suffix
		}
	}
	return ""
}

// pulseProfileMatches compares a node profile with the card's active profile.
// PipeWire card profiles may carry a codec suffix (a2dp-sink-aac) that node
// profiles (a2dp-sink) do not, and the two servers spell names with _ or -.
func pulseProfileMatches(nodeProfile, activeProfile string) bool {
	if nodeProfile == "" {
		return true
	}
	normalize := func(value string) string { return strings.ReplaceAll(strings.ToLower(value), "_", "-") }
	node, active := normalize(nodeProfile), normalize(activeProfile)
	return node == active || strings.HasPrefix(active, node+"-")
}

// PulseAudio exposes every sink monitor through the sources API. A Bluetooth
// sink monitor carries the same device address as the headset microphone, so
// matching by address alone can select the playback loopback and return
// silence instead of microphone PCM. Capture must only use real sound sources.
func pulseCaptureObjectNames(address, activeProfile string, objects []pulseObject) []string {
	filtered := make([]pulseObject, 0, len(objects))
	for _, object := range objects {
		if object.Properties["device.class"] == "monitor" || strings.HasSuffix(object.Name, ".monitor") {
			continue
		}
		filtered = append(filtered, object)
	}
	return pulseObjectNames(address, activeProfile, filtered)
}

func addressFrom(values ...string) string {
	for _, value := range values {
		if match := addressPattern.FindString(value); match != "" {
			return normalizeAddress(match)
		}
	}
	return ""
}

func normalizeAddress(value string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(value, "_", ":"), "-", ":"))
}
func stringProp(props map[string]interface{}, key string) string {
	value, _ := props[key].(string)
	return value
}
func mapKeys(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
func normalizeEndpoints(result []Endpoint) []Endpoint {
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}
