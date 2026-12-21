package trafficpolicy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/html"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

const wizardPin = "access.olares.io/wizard-entry"

// Register only the initial, release-owned listener after the access
// handoff. Neither a tenant chart nor a Service label grants LAN access.
func (r *Rollout) RegisterWizard(ctx context.Context, k kubernetes.Interface, user, localIP string) error {
	ns := "user-space-" + user
	get := meta.GetOptions{}
	space, err := k.CoreV1().Namespaces().Get(ctx, ns, get)
	if err != nil {
		return err
	}
	svc, err := k.CoreV1().Services(ns).Get(ctx, "wizard", get)
	if err != nil {
		return err
	}
	d, err := k.AppsV1().Deployments(ns).Get(ctx, "wizard", get)
	if err != nil {
		return err
	}
	sa, err := k.CoreV1().ServiceAccounts(ns).Get(ctx, "bfl-wizard", get)
	if err != nil {
		return err
	}
	for _, o := range []meta.Object{svc, d, sa} {
		if o.GetUID() == "" || o.GetDeletionTimestamp() != nil || o.GetAnnotations()["meta.helm.sh/release-name"] != "wizard" || o.GetAnnotations()["meta.helm.sh/release-namespace"] != ns || o.GetLabels()["app.kubernetes.io/managed-by"] != "Helm" {
			return fmt.Errorf("unverified initial Wizard release")
		}
	}
	if r.uid == "" || space.UID == "" || space.Labels[tenantUID] == "" || space.Labels["bytetrade.io/ns-owner"] != user || d.Spec.Template.Spec.ServiceAccountName != sa.Name || svc.Spec.Type != core.ServiceTypeNodePort || len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].NodePort != 30180 {
		return fmt.Errorf("invalid Wizard entry registration")
	}
	nodes, err := k.CoreV1().Nodes().List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	var target string
	for _, node := range nodes.Items {
		p, err := netip.ParsePrefix(node.Annotations["projectcalico.org/IPv4Address"])
		if err != nil || p.Addr().String() != localIP || !p.Addr().IsPrivate() || !p.Addr().Is4() || p.Bits() < 16 || p.Bits() > 30 || node.UID == "" || node.DeletionTimestamp != nil {
			continue
		}
		if target != "" {
			return fmt.Errorf("ambiguous Wizard network")
		}
		target = string(node.UID) + "@" + p.String()
	}
	if target == "" {
		return fmt.Errorf("no eligible private Wizard management network for %s", localIP)
	}
	pin := strings.Join([]string{string(r.uid), string(space.UID), space.Labels[tenantUID], string(svc.UID), string(d.UID), string(sa.UID), target}, "/")
	if old := svc.Annotations[wizardPin]; old != "" && old != pin {
		return fmt.Errorf("Wizard registration changed")
	}
	if svc.Annotations[wizardPin] != pin || svc.Spec.ExternalTrafficPolicy != core.ServiceExternalTrafficPolicyLocal {
		svc.Annotations[wizardPin] = pin
		svc.Spec.ExternalTrafficPolicy = core.ServiceExternalTrafficPolicyLocal
		if _, err = k.CoreV1().Services(ns).Update(ctx, svc, meta.UpdateOptions{}); err != nil {
			return err
		}
	}
	var last error
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	err = wait.PollUntilContextCancel(ctx, 3*time.Second, true, func(ctx context.Context) (bool, error) {
		p, err := k.NetworkingV1().NetworkPolicies(ns).Get(ctx, "wizard-entry", get)
		if apierrors.IsNotFound(err) {
			last = fmt.Errorf("waiting for wizard-entry NetworkPolicy and accepted Linkerd routes")
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if p.DeletionTimestamp != nil || p.Annotations[installation] != string(r.uid) || p.Labels["access.olares.io/network-uid"] != string(space.UID) {
			return false, fmt.Errorf("unverified Wizard entry policy")
		}
		last = probeWizard(ctx, client, "http://"+localIP+":30180")
		return last == nil, nil
	})
	if err != nil {
		return fmt.Errorf("Wizard entry not ready (%v): %w", last, err)
	}
	return nil
}

// A successful probe of / alone does not exercise Linkerd's asset routes.
func probeWizard(ctx context.Context, c *http.Client, base string) error {
	get := func(path string) (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", base+path, nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == 200 && path != "/" {
			ct := strings.ToLower(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
			if (strings.HasPrefix(path, "/css/") && ct != "text/css") ||
				(strings.HasPrefix(path, "/js/") && ct != "application/javascript" && ct != "text/javascript") {
				resp.Body.Close()
				return nil, fmt.Errorf("Wizard asset %s: unexpected media type %q", path, ct)
			}
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return nil, fmt.Errorf("Wizard %s: HTTP %d", path, resp.StatusCode)
		}
		return resp.Body, nil
	}
	body, err := get("/")
	if err != nil {
		return err
	}
	defer body.Close()
	z := html.NewTokenizer(io.LimitReader(body, 256<<10))
	files := map[string]bool{}
	var js, css bool
	for {
		token := z.Next()
		if token == html.ErrorToken {
			if z.Err() != io.EOF {
				return z.Err()
			}
			break
		}
		if token != html.StartTagToken && token != html.SelfClosingTagToken {
			continue
		}
		t := z.Token()
		for _, a := range t.Attr {
			path := a.Val
			switch {
			case t.Data == "script" && a.Key == "src" && strings.HasPrefix(path, "/js/"):
				js = true
			case t.Data == "link" && a.Key == "href" && strings.HasPrefix(path, "/css/"):
				css = true
			default:
				continue
			}
			files[path] = true
		}
	}
	if !js || !css || len(files) > 32 {
		return fmt.Errorf("unexpected Wizard application shell")
	}
	for path := range files {
		asset, err := get(path)
		if err != nil {
			return err
		}
		asset.Close()
	}
	return nil
}
