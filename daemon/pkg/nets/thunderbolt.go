package nets

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// What a Thunderbolt port is doing. A port never carries the host's address,
// so it is described apart from the network interfaces.
const (
	ThunderboltEmpty     = "empty"
	ThunderboltConnected = "connected"  // another computer, and this end has an address
	ThunderboltNoAddress = "no-address" // another computer, and it cannot be reached yet
	ThunderboltDevice    = "device"     // a dock or a disk
)

// ThunderboltPort is what is plugged into the machine's Thunderbolt port.
type ThunderboltPort struct {
	State string `json:"state"`
	// Peer is the name the other computer or the device gives itself.
	Peer  string `json:"peer,omitempty"`
	Gbps  int    `json:"gbps,omitempty"`
	Iface string `json:"iface,omitempty"`
	// Address and Mask are this machine's own on the link.
	Address string `json:"address,omitempty"`
	Mask    string `json:"mask,omitempty"`
}

const thunderboltDevices = "/sys/bus/thunderbolt/devices"

// The thunderbolt-net driver names its interfaces itself.
var thunderboltIface = regexp.MustCompile(`^thunderbolt[0-9]+$`)

// GetThunderboltPort returns nil on a machine without Thunderbolt.
func GetThunderboltPort() *ThunderboltPort {
	port := readThunderbolt(thunderboltDevices)
	if port == nil || port.State != ThunderboltNoAddress {
		return port
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return port
	}
	for _, iface := range ifaces {
		if !thunderboltIface.MatchString(iface.Name) {
			continue
		}
		port.Iface = iface.Name
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP.To4() != nil {
				port.State = ThunderboltConnected
				port.Address = ipnet.IP.String()
				port.Mask = net.IP(ipnet.Mask).String()
				return port
			}
		}
	}
	return port
}

// readThunderbolt looks at what the kernel found on the bus. Another computer
// wins over a device, because a dock may sit between the two.
func readThunderbolt(root string) *ThunderboltPort {
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) == 0 {
		return nil
	}
	port := &ThunderboltPort{State: ThunderboltEmpty}
	for _, entry := range entries {
		// "0-0" is this machine's own router.
		if strings.HasSuffix(entry.Name(), "-0") {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		read := func(name string) string {
			raw, _ := os.ReadFile(filepath.Join(dir, name))
			return strings.TrimSpace(string(raw))
		}
		state := ""
		for _, line := range strings.Split(read("uevent"), "\n") {
			switch line {
			case "DEVTYPE=thunderbolt_xdomain":
				state = ThunderboltNoAddress
			case "DEVTYPE=thunderbolt_device":
				state = ThunderboltDevice
			}
		}
		if state == "" || port.State == ThunderboltNoAddress ||
			(state == ThunderboltDevice && port.State == ThunderboltDevice) {
			continue
		}
		port.State = state
		port.Peer = read("device_name")
		port.Gbps = laneSpeed(read("rx_speed")) * max(1, atoi(read("rx_lanes")))
	}
	return port
}

// laneSpeed reads the "40.0 Gb/s" the kernel writes.
func laneSpeed(text string) int {
	value, _, _ := strings.Cut(text, " ")
	speed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}
	return int(speed)
}

func atoi(text string) int {
	n, _ := strconv.Atoi(text)
	return n
}
