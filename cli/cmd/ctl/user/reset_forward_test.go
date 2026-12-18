package user

import (
	"bufio"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"k8s.io/client-go/tools/clientcmd"
	config "k8s.io/client-go/tools/clientcmd/api"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	kt "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/portforward"
)

func TestResetViaAuthenticatedProvider(t *testing.T) {
	for _, tc := range []string{"ok", "cli", "redirect", "denied", "wrong-sa", "wrong-owner", "not-ready", "old-release", "missing-proxy", "cancel"} {
		t.Run(tc, func(t *testing.T) {
			svc := &core.Service{ObjectMeta: metav1.ObjectMeta{Name: resetServiceName, Namespace: resetNamespace}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, ClusterIP: "10.0.0.8", Selector: map[string]string{"app": "system-provider"}, Ports: []core.ServicePort{{Name: "server", Port: 28080, Protocol: core.ProtocolTCP}}}}
			d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "system-provider", Namespace: resetNamespace, UID: "d"}}
			d.Spec.Template.Spec.ServiceAccountName = "provider-sa"
			d.Spec.Template.Annotations = map[string]string{"linkerd.io/inject": "enabled", "config.linkerd.io/default-inbound-policy": "all-authenticated"}
			rs := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "provider-rs", Namespace: resetNamespace, UID: "rs", OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(d, apps.SchemeGroupVersion.WithKind("Deployment"))}}}
			p := &core.Pod{ObjectMeta: metav1.ObjectMeta{Name: "provider-pod", Namespace: resetNamespace, UID: "p", Labels: map[string]string{"app": "system-provider", "linkerd.io/control-plane-ns": "os-mesh"}, OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind("ReplicaSet"))}}}
			p.Spec.ServiceAccountName = "provider-sa"
			p.Spec.Containers = []core.Container{{Name: "provider-proxy"}}
			p.Spec.InitContainers = []core.Container{{Name: "linkerd-proxy"}}
			p.Status.Phase = core.PodRunning
			p.Status.Conditions = []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}}
			switch tc {
			case "wrong-sa":
				p.Spec.ServiceAccountName = "other"
			case "wrong-owner":
				rs.OwnerReferences[0].UID = "other"
			case "not-ready":
				p.Status.Conditions = nil
			case "missing-proxy":
				p.Spec.InitContainers = nil
			case "old-release":
				d.Spec.Template.Annotations = nil
			}
			var forwards, requests atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc == "cli" && !strings.HasSuffix(r.URL.Path, "/portforward") {
					if r.Header.Get("Authorization") != "Bearer operator" {
						t.Error("missing operator credential")
					}
					var result any
					switch r.URL.Path {
					case "/apis/apps/v1/namespaces/os-framework/deployments/system-provider":
						result = d
					case "/apis/apps/v1/namespaces/os-framework/replicasets/provider-rs":
						result = rs
					case "/api/v1/namespaces/os-framework/pods":
						result = &core.PodList{Items: []core.Pod{*p}}
					case "/api/v1/namespaces/os-framework/services/auth-provider-svc":
						result = svc
					case "/api/v1/namespaces/os-framework/serviceaccounts/olares-cli-sa/token":
						if r.Method != http.MethodPost {
							t.Error("expected token request")
						}
						result = &auth.TokenRequest{Status: auth.TokenRequestStatus{Token: "fixture"}}
					default:
						t.Errorf("unexpected API path %s", r.URL.Path)
						w.WriteHeader(404)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					if err := json.NewEncoder(w).Encode(result); err != nil {
						t.Error(err)
					}
					return
				}
				if r.URL.Path != "/api/v1/namespaces/os-framework/pods/provider-pod/portforward" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer operator" || r.Header.Get(cliAuthHeader) != "" {
					t.Error("unexpected tunnel target or credentials")
					w.WriteHeader(400)
					return
				}
				forwards.Add(1)
				if tc == "denied" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				if _, err := httpstream.Handshake(r, w, []string{portforward.PortForwardProtocolV1Name}); err != nil {
					t.Error(err)
					return
				}
				streams := make(chan httpstream.Stream, 2)
				conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(s httpstream.Stream, _ <-chan struct{}) error { streams <- s; return nil })
				if conn == nil {
					t.Error("missing connection")
					return
				}
				defer conn.Close()
				for _, kind := range []string{core.StreamTypeError, core.StreamTypeData} {
					select {
					case s := <-streams:
						if s.Headers().Get(core.StreamType) != kind || s.Headers().Get(core.PortHeader) != "28080" {
							t.Error("wrong stream")
							return
						}
						if kind == core.StreamTypeError {
							continue
						}
						req, err := http.ReadRequest(bufio.NewReader(s))
						if err != nil {
							t.Error(err)
							return
						}
						body, err := io.ReadAll(req.Body)
						req.Body.Close()
						requests.Add(1)
						if err != nil || req.Method != "POST" || req.URL.Path != "/cli/api/reset/alice/password" || req.Header.Get(cliAuthHeader) != "Bearer fixture" || req.Header.Get("Authorization") != "Bearer fixture" || req.Header.Get("X-Forwarded-Host") != "auth-provider-svc.os-framework:28080" || !strings.Contains(string(body), saltedMD5("test")) {
							t.Error("incorrect provider request")
						}
						if tc != "cancel" {
							code := 200
							if tc == "redirect" {
								code = 307
							}
							fmt.Fprintf(s, "HTTP/1.1 %d status\r\nLocation: http://elsewhere.invalid/\r\nContent-Length: 0\r\n\r\n", code)
							s.Close()
						}
					case <-time.After(3 * time.Second):
						t.Error("missing streams")
						return
					}
				}
				select {
				case <-conn.CloseChan():
				case <-time.After(4 * time.Second):
					t.Error("connection leaked")
				}
			}))
			defer server.Close()
			cfg := &rest.Config{Host: server.URL, BearerToken: "operator", TLSClientConfig: rest.TLSClientConfig{CAData: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})}}
			if tc == "cli" {
				path := filepath.Join(t.TempDir(), "fixture")
				kube := config.Config{
					CurrentContext: "test", Contexts: map[string]*config.Context{"test": {Cluster: "local", AuthInfo: "cli"}},
					Clusters:  map[string]*config.Cluster{"local": {Server: cfg.Host, CertificateAuthorityData: cfg.CAData}},
					AuthInfos: map[string]*config.AuthInfo{"cli": {Token: "operator"}},
				}
				require.NoError(t, clientcmd.WriteToFile(kube, path))
				o := resetPasswordOptions{username: "alice", password: "test", kubeConfig: path}
				require.NoError(t, o.Run(t.Context()))
				require.EqualValues(t, 1, forwards.Load())
				require.EqualValues(t, 1, requests.Load())
				return
			}
			k := fake.NewSimpleClientset(d, rs, p, svc)
			k.PrependReactor("create", "serviceaccounts", func(kt.Action) (bool, runtime.Object, error) {
				return true, &auth.TokenRequest{Status: auth.TokenRequestStatus{Token: "fixture"}}, nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			c, err := providerClient(ctx, k, cfg)
			if tc == "old-release" {
				require.NoError(t, err)
				require.IsType(t, &http.Transport{}, c.Transport)
				return
			}
			if tc == "wrong-sa" || tc == "wrong-owner" || tc == "not-ready" || tc == "missing-proxy" {
				require.Error(t, err)
				require.Zero(t, forwards.Load())
				return
			}
			require.NoError(t, err)
			if tc == "cancel" {
				c.Timeout = 500 * time.Millisecond
			}
			o := resetPasswordOptions{username: "alice", password: "test"}
			err = o.sendReset(ctx, k, c)
			if tc == "ok" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.EqualValues(t, 1, forwards.Load())
			if tc == "denied" {
				require.Zero(t, requests.Load())
			} else {
				require.EqualValues(t, 1, requests.Load())
			}
		})
	}
}
