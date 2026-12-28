package nets

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadThunderbolt(t *testing.T) {
	const (
		host = "DEVTYPE=thunderbolt_device"
		dock = "DRIVER=x\nDEVTYPE=thunderbolt_device"
		peer = "DEVTYPE=thunderbolt_xdomain"
	)
	bus := func(devices map[string]map[string]string) string {
		root := t.TempDir()
		for name, files := range devices {
			if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
				t.Fatal(err)
			}
			for file, content := range files {
				if err := os.WriteFile(filepath.Join(root, name, file), []byte(content+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		return root
	}
	self := map[string]string{"uevent": host, "device_name": "Host Router"}
	domain := map[string]string{"uevent": "DEVTYPE=thunderbolt_domain"}

	for name, c := range map[string]struct {
		devices map[string]map[string]string
		want    ThunderboltPort
	}{
		"nothing": {map[string]map[string]string{"0-0": self, "domain0": domain}, ThunderboltPort{State: ThunderboltEmpty}},
		"dock": {map[string]map[string]string{"0-0": self, "domain0": domain,
			"0-0:1.1": {"uevent": "DEVTYPE=thunderbolt_retimer"},
			"0-1":     {"uevent": dock, "device_name": "Dock", "rx_speed": "40.0 Gb/s", "rx_lanes": "2"}},
			ThunderboltPort{State: ThunderboltDevice, Peer: "Dock", Gbps: 80}},
		"computer behind a dock": {map[string]map[string]string{"0-0": self, "domain0": domain,
			"0-1":     {"uevent": dock, "device_name": "Dock", "rx_speed": "40.0 Gb/s", "rx_lanes": "2"},
			"0-301":   {"uevent": peer, "device_name": "olares-2", "rx_speed": "20.0 Gb/s", "rx_lanes": "2"},
			"0-301.0": {"uevent": "DEVTYPE=thunderbolt_service"}},
			ThunderboltPort{State: ThunderboltNoAddress, Peer: "olares-2", Gbps: 40}},
	} {
		if got := readThunderbolt(bus(c.devices)); got == nil || *got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}

	if got := readThunderbolt(filepath.Join(t.TempDir(), "missing")); got != nil {
		t.Errorf("without Thunderbolt: %+v", got)
	}
}
