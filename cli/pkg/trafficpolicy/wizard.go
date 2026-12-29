package trafficpolicy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

const wizardPin = "access.olares.io/wizard-entry"

// Register only the initial, release-owned listener after the access
// handoff. Neither a tenant chart nor a Service label grants external access.
func (r *Rollout) RegisterWizard(ctx context.Context, k kubernetes.Interface, user, localIP string) error {
	if r.activated {
		return nil
	}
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
	if r.uid == "" || space.UID == "" || r.owner == "" || r.sources[ns] != space.UID || space.Labels["bytetrade.io/ns-owner"] != user || d.Spec.Template.Spec.ServiceAccountName != sa.Name || svc.Spec.Type != core.ServiceTypeNodePort || len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].NodePort != 30180 {
		return fmt.Errorf("invalid Wizard entry registration")
	}
	nodes, err := k.CoreV1().Nodes().List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	current, err := wizardTarget(nodes, localIP)
	if err != nil {
		return err
	}
	if r.wizard == nil || *r.wizard != *current {
		return fmt.Errorf("Wizard network changed during installation")
	}
	target := current.Pin
	pin := strings.Join([]string{string(r.uid), string(space.UID), string(r.owner), string(svc.UID), string(d.UID), string(sa.UID), target}, "/")
	if old := svc.Annotations[wizardPin]; old != "" && old != pin {
		// Refresh only the address of the same node and same Helm objects.
		prefix, _, _ := strings.Cut(pin, "@")
		prev, raw, ok := strings.Cut(old, "@")
		if _, err := netip.ParsePrefix(raw); !ok || prev != prefix || err != nil {
			return fmt.Errorf("Wizard registration changed")
		}
	}
	// Restore the default NodePort forwarding mode on retries of a Local release.
	if svc.Annotations[wizardPin] != pin || svc.Spec.ExternalTrafficPolicy != core.ServiceExternalTrafficPolicyCluster {
		svc.Annotations[wizardPin] = pin
		svc.Spec.ExternalTrafficPolicy = core.ServiceExternalTrafficPolicyCluster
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
		if !r.owned(p, space.UID) {
			return false, fmt.Errorf("unverified Wizard entry policy")
		}
		// A node-local probe also succeeds against the previous LAN-only rule.
		if len(p.Spec.Ingress) != 1 || len(p.Spec.Ingress[0].From) == 0 {
			return false, fmt.Errorf("invalid Wizard entry rule")
		}
		external := p.Spec.Ingress[0].From[0].IPBlock
		if external == nil || external.CIDR != "0.0.0.0/0" || len(external.Except) == 0 {
			last = fmt.Errorf("waiting for external Wizard access")
			return false, nil
		}
		last = probeWizard(ctx, client, "http://"+localIP+":30180")
		return last == nil, nil
	})
	if err != nil {
		return fmt.Errorf("Wizard entry not ready (%v): %w", last, err)
	}
	return nil
}

// Exercise the actual entry without depending on the frontend build layout.
func probeWizard(ctx context.Context, c *http.Client, base string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/", nil)
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("Wizard: HTTP %d", res.StatusCode)
	}
	if !strings.EqualFold(strings.TrimSpace(strings.SplitN(res.Header.Get("Content-Type"), ";", 2)[0]), "text/html") {
		return fmt.Errorf("unexpected Wizard response")
	}
	var first [1]byte
	_, err = io.ReadFull(res.Body, first[:])
	return err
}
