package appinstaller

import (
	"reflect"
	"strings"
	"testing"
	"text/template"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
)

func TestNoProviderDeclarationsNeedNoRegistrationEndpoint(t *testing.T) {
	h := &HelmOps{app: &appcfg.ApplicationConfig{}}
	if err := h.RegisterProviderAccess(); err != nil {
		t.Fatal(err)
	}
}

// buildExposePortsValues is how a chart learns the host port the platform
// allocated for a `ports[]` entry. The map is keyed by port name and holds
// the exposePort exactly as SetExposePorts left it on the app config.
func TestBuildExposePortsValues(t *testing.T) {
	cases := []struct {
		name  string
		ports []appcfg.ServicePort
		want  map[string]interface{}
	}{
		{name: "no ports", ports: nil, want: map[string]interface{}{}},
		{
			name: "allocated and pinned ports",
			ports: []appcfg.ServicePort{
				{Name: "rtc", Host: "lares", Port: 7882, Protocol: "udp", ExposePort: 47882},
				{Name: "rtc-tcp", Host: "lares", Port: 7881, Protocol: "tcp", ExposePort: 31234},
			},
			want: map[string]interface{}{"rtc": int32(47882), "rtc-tcp": int32(31234)},
		},
		{
			name:  "not yet allocated renders as zero",
			ports: []appcfg.ServicePort{{Name: "game", Host: "server", Port: 7777, Protocol: "udp"}},
			want:  map[string]interface{}{"game": int32(0)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildExposePortsValues(tc.ports); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("buildExposePortsValues() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestGPUValues(t *testing.T) {
	t.Setenv("OLARES_SYSTEM_CUDA_VERSION", "12.8")
	chosen := map[string]string{"moss": "nvidia", "aligner": "intel-gpu"}
	got := GPUValues("", chosen)
	want := map[string]interface{}{
		"Type":  "",
		"Types": map[string]interface{}{"moss": "nvidia", "aligner": "intel-gpu"},
		"Cuda":  "12.8",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GPUValues() = %#v, want %#v", got, want)
	}
	chosen["moss"] = "cpu"
	if got["Types"].(map[string]interface{})["moss"] != "nvidia" {
		t.Fatal("GPUValues must copy the selection, not alias it")
	}

	legacy := GPUValues("nvidia", nil)
	if legacy["Type"] != "nvidia" || !reflect.DeepEqual(legacy["Types"], map[string]interface{}{}) {
		t.Fatalf("legacy GPUValues() = %#v", legacy)
	}
}

// A chart reads a consumer's mode by workload name, and one that is not in
// the selection renders empty so the chart can fall back to GPU.Type.
func TestGPUTypesRenderInTemplate(t *testing.T) {
	tpl := template.Must(template.New("t").Parse(
		`{{ or .Values.GPU.Types.moss "" }}|{{ or .Values.GPU.Types.vad .Values.GPU.Type "cpu" }}`))
	for _, tc := range []struct {
		gpu  map[string]interface{}
		want string
	}{
		{GPUValues("", map[string]string{"moss": "intel-gpu"}), "intel-gpu|cpu"},
		{GPUValues("nvidia", nil), "|nvidia"},
	} {
		var out strings.Builder
		if err := tpl.Execute(&out, map[string]interface{}{"Values": map[string]interface{}{"GPU": tc.gpu}}); err != nil {
			t.Fatal(err)
		}
		if out.String() != tc.want {
			t.Fatalf("rendered %q, want %q", out.String(), tc.want)
		}
	}
}

// The value must render as a plain number so a chart can pass it straight
// into a container argument or env var.
func TestExposePortsValuesRenderInTemplate(t *testing.T) {
	values := map[string]interface{}{
		"exposePorts": buildExposePortsValues([]appcfg.ServicePort{{Name: "rtc", Port: 7882, Protocol: "udp", ExposePort: 47882}}),
	}
	tpl := template.Must(template.New("t").Parse(`--rtc.udp_port={{ .Values.exposePorts.rtc }}`))
	var out strings.Builder
	if err := tpl.Execute(&out, map[string]interface{}{"Values": values}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "--rtc.udp_port=47882" {
		t.Fatalf("rendered %q", out.String())
	}
}
