package utils

import (
	"encoding/json"
	"encoding/xml"
	"testing"
)

func TestNvidiaGpuInfoUnmarshalPowerReadings(t *testing.T) {
	tests := []struct {
		name              string
		xmlData           string
		wantID            string
		wantProductName   string
		wantUUID          string
		wantTemp          string
		wantPowerState    string
		wantPowerMgmt     string
		wantPowerDraw     string
		wantPowerLimit    string
		wantDefaultLimit  string
		wantEnforcedLimit string
		wantMinPowerLimit string
		wantMaxPowerLimit string
	}{
		{
			name: "nvidia 575+ prefers average_power_draw and current_power_limit",
			xmlData: `<?xml version="1.0" ?>
<!DOCTYPE nvidia_smi_log SYSTEM "nvsmi_device_v12.dtd">
<nvidia_smi_log>
	<driver_version>575.57.08</driver_version>
	<cuda_version>12.9</cuda_version>
	<attached_gpus>1</attached_gpus>
	<gpu id="00000000:01:00.0">
		<product_name>NVIDIA GeForce RTX 5090</product_name>
		<uuid>GPU-1234</uuid>
		<temperature>
			<gpu_temp>54 C</gpu_temp>
		</temperature>
		<gpu_power_readings>
			<power_state>P0</power_state>
			<power_management>Supported</power_management>
			<average_power_draw>312.45 W</average_power_draw>
			<instant_power_draw>325.10 W</instant_power_draw>
			<current_power_limit>575.00 W</current_power_limit>
			<requested_power_limit>575.00 W</requested_power_limit>
			<default_power_limit>575.00 W</default_power_limit>
			<min_power_limit>400.00 W</min_power_limit>
			<max_power_limit>600.00 W</max_power_limit>
		</gpu_power_readings>
	</gpu>
</nvidia_smi_log>`,
			wantID:            "00000000:01:00.0",
			wantProductName:   "NVIDIA GeForce RTX 5090",
			wantUUID:          "GPU-1234",
			wantTemp:          "54 C",
			wantPowerState:    "P0",
			wantPowerMgmt:     "Supported",
			wantPowerDraw:     "312.45 W",
			wantPowerLimit:    "575.00 W",
			wantDefaultLimit:  "575.00 W",
			wantEnforcedLimit: "575.00 W",
			wantMinPowerLimit: "400.00 W",
			wantMaxPowerLimit: "600.00 W",
		},
		{
			name: "nvidia 575+ falls back to instant_power_draw when average_power_draw is N/A",
			xmlData: `<nvidia_smi_log>
	<driver_version>575.51.02</driver_version>
	<gpu id="00000000:02:00.0">
		<product_name>NVIDIA RTX 4090</product_name>
		<gpu_power_readings>
			<power_state>P2</power_state>
			<average_power_draw>N/A</average_power_draw>
			<instant_power_draw>88.20 W</instant_power_draw>
			<current_power_limit>[N/A]</current_power_limit>
			<power_limit>450.00 W</power_limit>
		</gpu_power_readings>
	</gpu>
</nvidia_smi_log>`,
			wantID:          "00000000:02:00.0",
			wantProductName: "NVIDIA RTX 4090",
			wantPowerState:  "P2",
			wantPowerDraw:   "88.20 W",
			wantPowerLimit:  "450.00 W",
		},
		{
			name: "all unavailable power values resolve to empty string",
			xmlData: `<nvidia_smi_log>
	<driver_version>575.57.08</driver_version>
	<gpu id="00000000:03:00.0">
		<product_name>NVIDIA T4</product_name>
		<gpu_power_readings>
			<power_state>P8</power_state>
			<power_management>Not Supported</power_management>
			<average_power_draw>N/A</average_power_draw>
			<instant_power_draw>[N/A]</instant_power_draw>
			<power_draw>Not Supported</power_draw>
			<current_power_limit>N/A</current_power_limit>
			<power_limit>[Not Supported]</power_limit>
		</gpu_power_readings>
	</gpu>
</nvidia_smi_log>`,
			wantID:          "00000000:03:00.0",
			wantProductName: "NVIDIA T4",
			wantPowerState:  "P8",
			wantPowerMgmt:   "Not Supported",
			wantPowerDraw:   "",
			wantPowerLimit:  "",
		},
		{
			name: "pre-575 gpu_power_readings with power_draw",
			xmlData: `<nvidia_smi_log>
	<driver_version>550.54.15</driver_version>
	<gpu id="00000000:04:00.0">
		<product_name>NVIDIA A100</product_name>
		<gpu_power_readings>
			<power_state>P0</power_state>
			<power_draw>145.00 W</power_draw>
			<current_power_limit>300.00 W</current_power_limit>
			<requested_power_limit>300.00 W</requested_power_limit>
		</gpu_power_readings>
	</gpu>
</nvidia_smi_log>`,
			wantID:            "00000000:04:00.0",
			wantProductName:   "NVIDIA A100",
			wantPowerState:    "P0",
			wantPowerDraw:     "145.00 W",
			wantPowerLimit:    "300.00 W",
			wantEnforcedLimit: "300.00 W",
		},
		{
			name: "legacy pre-535 power_readings fallback",
			xmlData: `<nvidia_smi_log>
	<driver_version>525.105.17</driver_version>
	<gpu id="00000000:05:00.0">
		<product_name>NVIDIA GeForce RTX 3090</product_name>
		<power_readings>
			<power_state>P0</power_state>
			<power_management>Supported</power_management>
			<power_draw>210.50 W</power_draw>
			<power_limit>350.00 W</power_limit>
			<default_power_limit>350.00 W</default_power_limit>
			<enforced_power_limit>350.00 W</enforced_power_limit>
			<min_power_limit>100.00 W</min_power_limit>
			<max_power_limit>370.00 W</max_power_limit>
		</power_readings>
	</gpu>
</nvidia_smi_log>`,
			wantID:            "00000000:05:00.0",
			wantProductName:   "NVIDIA GeForce RTX 3090",
			wantPowerState:    "P0",
			wantPowerMgmt:     "Supported",
			wantPowerDraw:     "210.50 W",
			wantPowerLimit:    "350.00 W",
			wantDefaultLimit:  "350.00 W",
			wantEnforcedLimit: "350.00 W",
			wantMinPowerLimit: "100.00 W",
			wantMaxPowerLimit: "370.00 W",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var info NvidiaGpuInfo
			if err := xml.Unmarshal([]byte(tt.xmlData), &info); err != nil {
				t.Fatalf("xml.Unmarshal failed: %v", err)
			}
			if len(info.GPUS) != 1 {
				t.Fatalf("expected 1 GPU, got %d", len(info.GPUS))
			}
			gpu := info.GPUS[0]
			if gpu.ID != tt.wantID {
				t.Errorf("ID = %q, want %q", gpu.ID, tt.wantID)
			}
			if gpu.ProductName != tt.wantProductName {
				t.Errorf("ProductName = %q, want %q", gpu.ProductName, tt.wantProductName)
			}
			if gpu.UUID != tt.wantUUID {
				t.Errorf("UUID = %q, want %q", gpu.UUID, tt.wantUUID)
			}
			if gpu.GpuTemp != tt.wantTemp {
				t.Errorf("GpuTemp = %q, want %q", gpu.GpuTemp, tt.wantTemp)
			}
			if gpu.PowerState != tt.wantPowerState {
				t.Errorf("PowerState = %q, want %q", gpu.PowerState, tt.wantPowerState)
			}
			if gpu.PowerManagement != tt.wantPowerMgmt {
				t.Errorf("PowerManagement = %q, want %q", gpu.PowerManagement, tt.wantPowerMgmt)
			}
			if gpu.PowerDraw != tt.wantPowerDraw {
				t.Errorf("PowerDraw = %q, want %q", gpu.PowerDraw, tt.wantPowerDraw)
			}
			if gpu.PowerLimit != tt.wantPowerLimit {
				t.Errorf("PowerLimit = %q, want %q", gpu.PowerLimit, tt.wantPowerLimit)
			}
			if gpu.DefaultPowerLimit != tt.wantDefaultLimit {
				t.Errorf("DefaultPowerLimit = %q, want %q", gpu.DefaultPowerLimit, tt.wantDefaultLimit)
			}
			if gpu.EnforcedPowerLimit != tt.wantEnforcedLimit {
				t.Errorf("EnforcedPowerLimit = %q, want %q", gpu.EnforcedPowerLimit, tt.wantEnforcedLimit)
			}
			if gpu.MinPowerLimit != tt.wantMinPowerLimit {
				t.Errorf("MinPowerLimit = %q, want %q", gpu.MinPowerLimit, tt.wantMinPowerLimit)
			}
			if gpu.MaxPowerLimit != tt.wantMaxPowerLimit {
				t.Errorf("MaxPowerLimit = %q, want %q", gpu.MaxPowerLimit, tt.wantMaxPowerLimit)
			}
		})
	}
}

func TestNvidiaGpuInfoJSONFieldsPreserved(t *testing.T) {
	xmlData := `<nvidia_smi_log>
	<gpu id="00000000:01:00.0">
		<product_name>NVIDIA GeForce RTX 5090</product_name>
		<gpu_power_readings>
			<average_power_draw>312.45 W</average_power_draw>
			<current_power_limit>575.00 W</current_power_limit>
		</gpu_power_readings>
	</gpu>
</nvidia_smi_log>`

	var info NvidiaGpuInfo
	if err := xml.Unmarshal([]byte(xmlData), &info); err != nil {
		t.Fatalf("xml.Unmarshal failed: %v", err)
	}
	raw, err := json.Marshal(info.GPUS[0])
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if m["power_draw"] != "312.45 W" {
		t.Errorf("json power_draw = %v, want %q", m["power_draw"], "312.45 W")
	}
	if m["power_limit"] != "575.00 W" {
		t.Errorf("json power_limit = %v, want %q", m["power_limit"], "575.00 W")
	}
}
