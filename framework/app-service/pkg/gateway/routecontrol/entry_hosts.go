package routecontrol

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const entryProxy = "l4-bfl-proxy"

var entryProxyImage = regexp.MustCompile("^beclab/l4-bfl-proxy@sha256:[a-f0-9]{64}$")

var entryProxyTag = regexp.MustCompile("^beclab/l4-bfl-proxy:[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$")

// The 1.12.9 CLI updates the Deployment by tag. Only advertise nodes
// actually running the digest the installer resolved for that tag.
func proxyDigest(status core.PodStatus, image string) bool {
	for _, container := range status.ContainerStatuses {
		if container.Name == "proxy" {
			id := strings.TrimPrefix(container.ImageID, "docker-pullable://")
			return strings.TrimPrefix(id, "docker.io/") == image || id == strings.TrimPrefix(image, "beclab/l4-bfl-proxy@")
		}
	}
	return false
}

func proxySpec(p *core.PodSpec, image string) bool {
	if !p.HostNetwork || p.ServiceAccountName != entryProxy || len(p.Containers) != 1 {
		return false
	}
	proxy := p.Containers[0]
	if proxy.Name != "proxy" || proxy.Image != image || len(proxy.Command) == 0 || proxy.Command[0] != "/l4-bfl-proxy" {
		return false
	}
	enabled := false
	for _, v := range proxy.Env {
		if v.Name == "TRAFFIC_ENTRY_MTLS" {
			if enabled || v.Value != "true" || v.ValueFrom != nil {
				return false
			}
			enabled = true
		}
	}
	return enabled
}

func entryHosts(ctx context.Context, c client.Reader, pin types.UID) ([]string, error) {
	var release core.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: authNamespace, Name: "olares-entry-release"}, &release); err != nil {
		return nil, err
	}
	image := release.Data["proxyImage"]
	if release.DeletionTimestamp != nil || release.UID == "" || release.Annotations[access.InstallationKey] != string(pin) || release.Annotations["meta.helm.sh/release-name"] != authNamespace || release.Annotations["meta.helm.sh/release-namespace"] != authNamespace || !entryProxyImage.MatchString(image) {
		return nil, fmt.Errorf("invalid Entry release")
	}
	const ns = "os-network"
	var deploy apps.Deployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: entryProxy}, &deploy); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	ref := image
	if tag := release.Data["proxyTag"]; tag != "beclab/l4-bfl-proxy:latest" && entryProxyTag.MatchString(tag) && proxySpec(&deploy.Spec.Template.Spec, tag) {
		ref = tag
	}
	if deploy.UID == "" || deploy.DeletionTimestamp != nil || !proxySpec(&deploy.Spec.Template.Spec, ref) {
		return nil, nil
	}
	var list core.PodList
	if err := c.List(ctx, &list, client.InNamespace(ns), client.MatchingLabels{"app": entryProxy}); err != nil {
		return nil, err
	}
	if list.Continue != "" {
		return nil, fmt.Errorf("incomplete Entry inventory")
	}
	var hosts []string
	for i := range list.Items {
		p := &list.Items[i]
		if p.UID == "" || p.DeletionTimestamp != nil || p.Status.Phase != core.PodRunning || p.Spec.NodeName == "" || p.Status.HostIP == "" || p.Status.HostIP != p.Status.PodIP || !proxySpec(&p.Spec, ref) || (ref != image && !proxyDigest(p.Status, image)) {
			continue
		}
		ref := meta.GetControllerOf(p)
		if ref == nil || ref.Kind != "ReplicaSet" || ref.APIVersion != "apps/v1" || ref.UID == "" {
			continue
		}
		var rs apps.ReplicaSet
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: ref.Name}, &rs); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		if rs.UID != ref.UID || rs.DeletionTimestamp != nil || !meta.IsControlledBy(&rs, &deploy) {
			continue
		}
		hosts = append(hosts, p.Status.HostIP)
	}
	if _, err := access.EntryIngress(hosts); err != nil {
		return nil, err
	}
	slices.Sort(hosts)
	return slices.Compact(hosts), nil
}
