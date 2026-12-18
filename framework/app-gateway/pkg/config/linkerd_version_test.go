package config

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
)

func TestLinkerdRelease(t *testing.T) {
	const version = "edge-26.9.1"
	const controller = "cr.l5d.io/linkerd/controller:" + version
	const proxy = "cr.l5d.io/linkerd/proxy:" + version
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile("../../.olares/" + path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte("edge-26.5.1")) {
			t.Fatalf("%s still references the previous release", path)
		}
		return b
	}
	pack := string(read("Olares.yaml"))
	for _, image := range []string{controller, proxy} {
		if !strings.Contains(pack, "name: "+image+"\n") {
			t.Fatalf("offline package is missing %s", image)
		}
	}
	want := map[string]bool{"linkerd-config": true, "linkerd-identity": true, "linkerd-destination": true, "linkerd-proxy-injector": true}
	docs := kyaml.NewYAMLOrJSONDecoder(bytes.NewReader(read("config/linkerd/templates/linkerd-control-plane.yaml")), 4096)
	for {
		var obj struct {
			appsv1.Deployment
			Data map[string]string
		}
		err := docs.Decode(&obj)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !want[obj.Name] {
			continue
		}
		switch obj.Kind {
		case "ConfigMap":
			if obj.Name != "linkerd-config" {
				continue
			}
			var values struct {
				LinkerdVersion string `yaml:"linkerdVersion"`
				Proxy          struct {
					NativeSidecar bool `yaml:"nativeSidecar"`
				}
			}
			if err := yaml.Unmarshal([]byte(obj.Data["values"]), &values); err != nil || values.LinkerdVersion != version || !values.Proxy.NativeSidecar {
				t.Fatalf("unexpected injector defaults: %+v, error %v", values, err)
			}
		case "Deployment":
			if obj.Name == "linkerd-config" {
				continue
			}
			pod := obj.Spec.Template
			if obj.Labels["app.kubernetes.io/version"] != version || obj.Annotations["linkerd.io/created-by"] != "linkerd/helm "+version ||
				pod.Annotations["linkerd.io/created-by"] != "linkerd/helm "+version || pod.Annotations["linkerd.io/proxy-version"] != version {
				t.Fatalf("%s metadata differs from release %s", obj.Name, version)
			}
			init := pod.Spec.InitContainers
			if len(init) != 2 || init[0].Name != "linkerd-init" || init[0].Image != proxy || init[1].Name != "linkerd-proxy" || init[1].Image != proxy ||
				init[1].RestartPolicy == nil || *init[1].RestartPolicy != corev1.ContainerRestartPolicyAlways || init[1].StartupProbe != nil {
				t.Fatalf("%s must bootstrap interception and the native sidecar before the control plane", obj.Name)
			}
			if len(pod.Spec.Containers) == 0 {
				t.Fatalf("%s has no controller", obj.Name)
			}
			for _, c := range pod.Spec.Containers {
				if c.Name == "linkerd-proxy" || c.Image != controller {
					t.Fatalf("%s has unexpected container %s (%s)", obj.Name, c.Name, c.Image)
				}
			}
		default:
			continue
		}
		delete(want, obj.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing Linkerd resources: %v", want)
	}
}
