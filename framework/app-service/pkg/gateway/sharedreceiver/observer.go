package sharedreceiver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/distribution/reference"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/utils/ptr"
)

const (
	legacyObserver   = "mesh-out-observer"
	ObserverAudience = "urn:olares:shared-observer"
	caEnv            = "RECEIVER_WEBHOOK_CA"
	socketVolume     = containerName + "-admin"
	credentialVolume = containerName + "-token"
)

func validObserverImage(image string) bool {
	const repo = "beclab/app-service"
	if !strings.HasPrefix(image, repo+":") && !strings.HasPrefix(image, repo+"@sha256:") {
		return false
	}
	ref, err := reference.ParseDockerRef(image)
	return err == nil && ref.Name() == "docker.io/"+repo && ref.String() == "docker.io/"+image && image != repo+":latest" && image != repo+":unpublished"
}

// Keep the admin socket and audience-restricted credential out of application
// containers. The caller compares the complete receiver spec on reinjection.
func injectObserver(t *core.PodTemplateSpec, envoy *core.Container, ca string) error {
	image := os.Getenv(observerImageEnv)
	if !validObserverImage(image) || !x509.NewCertPool().AppendCertsFromPEM([]byte(ca)) {
		return errProbe
	}
	socket := core.Volume{Name: socketVolume, VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}
	token := core.Volume{Name: credentialVolume, VolumeSource: core.VolumeSource{Projected: &core.ProjectedVolumeSource{DefaultMode: ptr.To(int32(0444)), Sources: []core.VolumeProjection{{ServiceAccountToken: &core.ServiceAccountTokenProjection{Audience: ObserverAudience, ExpirationSeconds: ptr.To(int64(600)), Path: "token"}}}}}}
	envoy.Image = image
	envoy.Command = []string{"/olares-mesh-receiver"}
	envoy.Args = nil
	envoy.Env = []core.EnvVar{{Name: caEnv, Value: ca}}
	for _, field := range []string{"namespace", "name"} {
		envoy.Env = append(envoy.Env, core.EnvVar{Name: "pod_" + field, ValueFrom: &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata." + field}}})
	}
	envoy.VolumeMounts[1].Name = credentialVolume
	envoy.VolumeMounts = append(envoy.VolumeMounts, core.VolumeMount{Name: socketVolume, MountPath: adminDir})
	seen := map[string]bool{}
	for _, v := range t.Spec.Volumes {
		if v.Name == socketVolume || v.Name == credentialVolume {
			if seen[v.Name] || (!reflect.DeepEqual(v, socket) && !reflect.DeepEqual(v, token)) {
				return errProbe
			}
			seen[v.Name] = true
		} else if v.Projected != nil {
			for _, s := range v.Projected.Sources {
				if s.ServiceAccountToken != nil && s.ServiceAccountToken.Audience == ObserverAudience {
					return errProbe
				}
			}
		}
	}
	hasEnvoy := false
	for _, group := range [][]core.Container{t.Spec.Containers, t.Spec.InitContainers} {
		for _, c := range group {
			switch c.Name {
			case legacyObserver:
				return errProbe
			case containerName:
				hasEnvoy = true
			default:
				for _, m := range c.VolumeMounts {
					if m.Name == socketVolume || m.Name == credentialVolume {
						return errProbe
					}
				}
			}
		}
	}
	if hasEnvoy != seen[socketVolume] || hasEnvoy != seen[credentialVolume] {
		return errProbe
	}
	if !hasEnvoy {
		t.Spec.Volumes = append(t.Spec.Volumes, socket, token)
	}
	return nil
}

type Sample struct {
	Namespace, Pod string
	Digest         [32]byte
	Challenge      string
}

func observeLoop(ctx context.Context, confirm func(time.Time)) error {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(os.Getenv(caEnv))) {
		return errProbe
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, MaxResponseHeaderBytes: 8192, IdleConnTimeout: 30 * time.Second}
	defer tr.CloseIdleConnections()
	// Stable releases only need a bounded recheck for sibling restarts.
	// Never reuse an acknowledgement for another mounted generation.
	var acknowledged [32]byte
	var recheck time.Time
	wait.JitterUntilWithContext(ctx, func(ctx context.Context) {
		if time.Now().Before(recheck) {
			if data, err := os.ReadFile(mount + "/listener.json"); err == nil && sha256.Sum256(data) == acknowledged {
				return
			}
		}
		recheck = time.Time{}
		run, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if digest, active := sampleOnce(run, tr, mount+"/listener.json", tokenPath+"/token", adminPath); active {
			acknowledged = digest
			confirm(time.Now())
			recheck = time.Now().Add(9 * time.Second)
		}
	}, 10*time.Second, 0.25, true)
	return nil
}

func sampleOnce(ctx context.Context, tr http.RoundTripper, listenerFile, credentialFile, socket string) (digest [32]byte, active bool) {
	data, err := os.ReadFile(listenerFile)
	if err != nil || len(data) > 1<<20 {
		return
	}
	token, err := os.ReadFile(credentialFile)
	if err != nil || len(token) == 0 {
		return
	}
	sample := Sample{Namespace: os.Getenv("pod_namespace"), Pod: os.Getenv("pod_name"), Digest: sha256.Sum256(data)}
	for phase := 0; phase < 2; phase++ {
		body, _ := json.Marshal(sample)
		req, err := http.NewRequestWithContext(ctx, "POST", "https://app-admission.os-framework.svc:6081/app-service/v1/receiver/observe", bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+string(token))
		req.Header.Set("Content-Type", "application/json")
		res, err := tr.RoundTrip(req)
		if err != nil {
			return
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 8193))
		res.Body.Close()
		if phase == 1 && err == nil && res.StatusCode == http.StatusNoContent {
			return sample.Digest, true
		}
		if phase == 1 || err != nil || len(raw) > 8192 || res.StatusCode != 200 {
			return
		}
		var challenge struct{ Challenge, Probe string }
		if json.Unmarshal(raw, &challenge) != nil || challenge.Challenge == "" || probeLocal(ctx, socket, data, challenge.Probe) != nil {
			return
		}
		sample.Challenge = challenge.Challenge
	}
	return
}
