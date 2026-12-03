package apiserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/emicklei/go-restful/v3"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type BluetoothAudioAdapterAuthorization struct {
	Ref         string   `json:"ref"`
	Adapter     string   `json:"adapter"`
	Permissions []string `json:"permissions"`
}

type BluetoothAudioCapabilityAuthorization struct {
	Ref            string   `json:"ref"`
	AdapterRef     string   `json:"adapterRef"`
	Adapter        string   `json:"adapter"`
	Address        string   `json:"address"`
	Direction      string   `json:"direction"`
	Backend        string   `json:"backend"`
	SessionManager string   `json:"sessionManager"`
	Profiles       []string `json:"profiles,omitempty"`
}

type BluetoothAudioAuthorizationsResponse struct {
	Node         string                                  `json:"node"`
	PodUID       types.UID                               `json:"podUID"`
	Workload     string                                  `json:"workload"`
	Adapters     []BluetoothAudioAdapterAuthorization    `json:"adapters"`
	Capabilities []BluetoothAudioCapabilityAuthorization `json:"capabilities"`
}

func (h *Handler) getBluetoothAudioAuthorizations(req *restful.Request, resp *restful.Response) {
	ctx := req.Request.Context()
	token, err := bearerToken(req.Request.Header.Get("Authorization"))
	if err != nil {
		writeBluetoothEventError(resp, http.StatusUnauthorized, err)
		return
	}
	identity, err := h.reviewBluetoothGatewayToken(ctx, token)
	if err != nil {
		writeBluetoothEventError(resp, http.StatusUnauthorized, err)
		return
	}

	var pod corev1.Pod
	if err := h.ctrlClient.Get(ctx, types.NamespacedName{Namespace: identity.Namespace, Name: identity.PodName}, &pod); err != nil {
		writeBluetoothEventError(resp, http.StatusForbidden, fmt.Errorf("get token pod: %w", err))
		return
	}
	if pod.UID != identity.PodUID {
		writeBluetoothEventError(resp, http.StatusForbidden, errors.New("audio token pod UID no longer matches the live pod"))
		return
	}
	workload, err := h.bluetoothPodWorkload(ctx, &pod)
	if err != nil {
		writeBluetoothEventError(resp, http.StatusForbidden, err)
		return
	}

	var applications appv1alpha1.ApplicationList
	if err := h.ctrlClient.List(ctx, &applications); err != nil {
		writeBluetoothEventError(resp, http.StatusInternalServerError, fmt.Errorf("list applications: %w", err))
		return
	}
	application, attachments := bluetoothAudioAttachments(applications.Items, pod.Namespace, pod.Spec.NodeName, workload)
	if application == nil || len(attachments) == 0 {
		writeBluetoothEventError(resp, http.StatusForbidden, errors.New("pod has no Bluetooth audio grant"))
		return
	}

	var node corev1.Node
	if err := h.ctrlClient.Get(ctx, types.NamespacedName{Name: pod.Spec.NodeName}, &node); err != nil {
		writeBluetoothEventError(resp, http.StatusInternalServerError, fmt.Errorf("get audio node: %w", err))
		return
	}
	var inventory deviceinventory.Inventory
	if err := json.Unmarshal([]byte(node.Annotations[deviceinventory.Annotation]), &inventory); err != nil {
		writeBluetoothEventError(resp, http.StatusServiceUnavailable, errors.New("node audio inventory is unavailable"))
		return
	}

	var sessions appv1alpha1.BluetoothSessionList
	if err := h.ctrlClient.List(ctx, &sessions, client.InNamespace(pod.Namespace)); err != nil {
		writeBluetoothEventError(resp, http.StatusInternalServerError, fmt.Errorf("list Bluetooth sessions: %w", err))
		return
	}
	result := buildBluetoothAudioAuthorizations(&pod, workload, application, attachments, sessions.Items, inventory)
	if err := resp.WriteHeaderAndEntity(http.StatusOK, result); err != nil {
		writeBluetoothEventError(resp, http.StatusInternalServerError, err)
	}
}

func bluetoothAudioAttachments(applications []appv1alpha1.Application, namespace, node, workload string) (*appv1alpha1.Application, []appv1alpha1.Attachment) {
	for i := range applications {
		application := &applications[i]
		if application.Spec.Namespace != namespace {
			continue
		}
		var result []appv1alpha1.Attachment
		for _, attachment := range application.Spec.Attachments {
			if attachment.Type != "device.bluetooth" || attachment.Workload != workload || attachment.Node != node {
				continue
			}
			if containsString(attachment.Permissions, appv1alpha1.AttachmentPermissionAudioCapture) || containsString(attachment.Permissions, appv1alpha1.AttachmentPermissionAudioPlayback) {
				result = append(result, attachment)
			}
		}
		if len(result) > 0 {
			return application, result
		}
	}
	return nil, nil
}

func buildBluetoothAudioAuthorizations(pod *corev1.Pod, workload string, application *appv1alpha1.Application, attachments []appv1alpha1.Attachment, sessions []appv1alpha1.BluetoothSession, inventory deviceinventory.Inventory) BluetoothAudioAuthorizationsResponse {
	result := BluetoothAudioAuthorizationsResponse{
		Node: pod.Spec.NodeName, PodUID: pod.UID, Workload: workload,
		Adapters: []BluetoothAudioAdapterAuthorization{}, Capabilities: []BluetoothAudioCapabilityAuthorization{},
	}
	adapterNames := make(map[string]string, len(inventory.Bluetooth))
	for _, adapter := range inventory.Bluetooth {
		adapterNames[adapter.ResourceName] = adapter.Adapter
	}
	grants := make(map[string]map[string]struct{}, len(attachments))
	for _, attachment := range attachments {
		permissions := make(map[string]struct{}, len(attachment.Permissions))
		for _, permission := range attachment.Permissions {
			if permission == appv1alpha1.AttachmentPermissionAudioCapture || permission == appv1alpha1.AttachmentPermissionAudioPlayback {
				permissions[permission] = struct{}{}
			}
		}
		grants[attachment.Ref] = permissions
		result.Adapters = append(result.Adapters, BluetoothAudioAdapterAuthorization{
			Ref: attachment.Ref, Adapter: adapterNames[attachment.Ref], Permissions: sortedSet(permissions),
		})
	}
	audioByRef := make(map[string]deviceinventory.Item, len(inventory.Audio))
	for _, item := range inventory.Audio {
		if item.Transport == "bluetooth" {
			audioByRef[item.ResourceName] = item
		}
	}
	seen := make(map[string]struct{})
	for _, session := range sessions {
		if session.Spec.Owner != application.Spec.Owner || session.Spec.AppName != application.Spec.Name || session.Spec.Workload != workload || session.Spec.PodUID != pod.UID {
			continue
		}
		permissions, granted := grants[session.Spec.AdapterRef]
		if !granted {
			continue
		}
		for _, capability := range session.Status.Capabilities {
			if capability.Type != "device.audio" || capability.State != appv1alpha1.BluetoothCapabilityStateReady {
				continue
			}
			if _, allowed := permissions["audio."+capability.Direction]; !allowed {
				continue
			}
			item, exists := audioByRef[capability.Ref]
			if !exists || item.AdapterRef != session.Spec.AdapterRef || normalizeBluetoothAudioAddress(item.Address) != normalizeBluetoothAudioAddress(session.Spec.Address) || !item.Online || !item.Selectable {
				continue
			}
			key := capability.Ref + "\x00" + capability.Direction
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			result.Capabilities = append(result.Capabilities, BluetoothAudioCapabilityAuthorization{
				Ref: capability.Ref, AdapterRef: session.Spec.AdapterRef, Adapter: session.Spec.Adapter,
				Address: normalizeBluetoothAudioAddress(session.Spec.Address), Direction: capability.Direction,
				Backend: item.Backend, SessionManager: item.SessionManager, Profiles: append([]string(nil), item.Profiles...),
			})
		}
	}
	sort.Slice(result.Adapters, func(i, j int) bool { return result.Adapters[i].Ref < result.Adapters[j].Ref })
	sort.Slice(result.Capabilities, func(i, j int) bool {
		if result.Capabilities[i].Ref != result.Capabilities[j].Ref {
			return result.Capabilities[i].Ref < result.Capabilities[j].Ref
		}
		return result.Capabilities[i].Direction < result.Capabilities[j].Direction
	})
	return result
}

func normalizeBluetoothAudioAddress(address string) string {
	return strings.ToUpper(strings.TrimSpace(address))
}

func sortedSet(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
