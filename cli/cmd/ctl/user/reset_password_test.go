package user

import (
	"io"
	"net/http"
	"strings"
	"testing"

	authv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
)

func TestResetServiceAuthority(t *testing.T) {
	http := corev1.ServicePort{Name: "server", Protocol: corev1.ProtocolTCP, Port: 8090}
	other := corev1.ServicePort{Name: "metrics", Protocol: corev1.ProtocolTCP, Port: 9090}
	udp := http
	udp.Protocol = corev1.ProtocolUDP
	for _, tc := range []struct {
		ip    string
		ports []corev1.ServicePort
		want  string
	}{
		{"10.0.0.8", []corev1.ServicePort{other, http}, "10.0.0.8:8090"},
		{"fd00::8", []corev1.ServicePort{http}, "[fd00::8]:8090"},
		{"127.0.0.1", []corev1.ServicePort{http}, ""},
		{"0.0.0.0", []corev1.ServicePort{http}, ""},
		{"None", []corev1.ServicePort{http}, ""},
		{"10.0.0.8", nil, ""},
		{"10.0.0.8", []corev1.ServicePort{other}, ""},
		{"10.0.0.8", []corev1.ServicePort{udp}, ""},
	} {
		svc := &corev1.Service{Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: tc.ip, Ports: tc.ports}}
		got, err := resetServiceAuthority(svc)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("ip=%s ports=%v: got %q, %v", tc.ip, tc.ports, got, err)
		}
	}
}

func TestResetTransportAndTenant(t *testing.T) {
	c := resetHTTPClient()
	if c.Transport.(*http.Transport).Proxy != nil || c.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("password reset must not use a proxy or follow a redirect")
	}
	for _, name := range []string{"", "../alice", "alice/bob", "name?query", strings.Repeat("a", 52)} {
		o := resetPasswordOptions{username: name, password: "test"}
		if o.Validate() == nil {
			t.Errorf("accepted invalid tenant %q", name)
		}
	}
	o := resetPasswordOptions{username: "alice", password: "test"}
	if err := o.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := resetServiceAuthority(nil); err == nil {
		t.Fatal("accepted missing service")
	}
}

type resetTransport func(*http.Request) (*http.Response, error)

func (f resetTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestResetProviderRequest(t *testing.T) {
	for _, code := range []int{0, 200, 307, 403} {
		svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: resetServiceName, Namespace: resetNamespace}, Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.0.0.8"}}
		if code != 0 {
			svc.Spec.Ports = []corev1.ServicePort{{Name: "server", Port: 8090, Protocol: corev1.ProtocolTCP}}
		}
		c := fake.NewSimpleClientset(svc)
		minted, calls := 0, 0
		c.PrependReactor("create", "serviceaccounts", func(a kt.Action) (bool, runtime.Object, error) {
			minted++
			req := a.(kt.CreateAction).GetObject().(*authv1.TokenRequest)
			if a.GetSubresource() != "token" || a.GetNamespace() != "os-framework" || *req.Spec.ExpirationSeconds != 600 {
				t.Fatal("unexpected credential request")
			}
			return true, &authv1.TokenRequest{Status: authv1.TokenRequestStatus{Token: "fixture"}}, nil
		})
		h := resetHTTPClient()
		h.Transport = resetTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "POST" || r.URL.String() != "http://10.0.0.8:8090/cli/api/reset/alice/password" || r.Header.Get("X-Forwarded-Host") != "auth-provider-svc.os-framework:8090" || r.Header.Get(cliAuthHeader) != "Bearer fixture" {
				t.Fatal("unexpected reset destination or identity")
			}
			return &http.Response{StatusCode: code, Header: http.Header{"Location": {"http://elsewhere.invalid/"}}, Body: io.NopCloser(strings.NewReader("private-upstream-body"))}, nil
		})
		o := resetPasswordOptions{username: "alice", password: "test"}
		err := o.sendReset(t.Context(), c, h)
		want := 1
		if code == 0 {
			want = 0
		}
		if (err == nil) != (code == 200) || minted != want || calls != want || err != nil && strings.Contains(err.Error(), "private-upstream-body") {
			t.Errorf("unexpected reset result for status %d, minted %d, calls %d", code, minted, calls)
		}
	}
}
