package apiserver

import (
	"sort"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/emicklei/go-restful/v3"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type BluetoothSessionCapabilityResponse struct {
	Type      string                               `json:"type"`
	Direction string                               `json:"direction,omitempty"`
	Ref       string                               `json:"ref,omitempty"`
	State     appv1alpha1.BluetoothCapabilityState `json:"state"`
}

type BluetoothSessionResponse struct {
	ID               string                               `json:"id"`
	Workload         string                               `json:"workload"`
	AdapterRef       string                               `json:"adapterRef"`
	PeripheralRef    string                               `json:"peripheralRef,omitempty"`
	Address          string                               `json:"address"`
	Phase            appv1alpha1.BluetoothSessionPhase    `json:"phase"`
	Paired           bool                                 `json:"paired"`
	Connected        bool                                 `json:"connected"`
	ServicesResolved bool                                 `json:"servicesResolved"`
	Capabilities     []BluetoothSessionCapabilityResponse `json:"capabilities"`
}

type BluetoothSessionsResponse struct {
	Sessions []BluetoothSessionResponse `json:"sessions"`
}

func (h *Handler) getBluetoothSessions(req *restful.Request, resp *restful.Response) {
	app, err := getAppByName(req, resp)
	if err != nil {
		return
	}
	var sessions appv1alpha1.BluetoothSessionList
	if err := h.ctrlClient.List(req.Request.Context(), &sessions, client.InNamespace(app.Spec.Namespace)); err != nil {
		api.HandleError(resp, req, err)
		return
	}
	result := BluetoothSessionsResponse{Sessions: []BluetoothSessionResponse{}}
	for _, session := range sessions.Items {
		if session.Spec.AppName != app.Spec.Name || session.Spec.Owner != app.Spec.Owner {
			continue
		}
		capabilities := make([]BluetoothSessionCapabilityResponse, 0, len(session.Status.Capabilities))
		for _, capability := range session.Status.Capabilities {
			capabilities = append(capabilities, BluetoothSessionCapabilityResponse{
				Type: capability.Type, Direction: capability.Direction, Ref: capability.Ref, State: capability.State,
			})
		}
		result.Sessions = append(result.Sessions, BluetoothSessionResponse{
			ID: session.Name, Workload: session.Spec.Workload, AdapterRef: session.Spec.AdapterRef,
			PeripheralRef: session.Status.PeripheralRef, Address: session.Spec.Address, Phase: session.Status.Phase,
			Paired: session.Status.Paired, Connected: session.Status.Connected,
			ServicesResolved: session.Status.ServicesResolved, Capabilities: capabilities,
		})
	}
	sort.Slice(result.Sessions, func(i, j int) bool { return result.Sessions[i].ID < result.Sessions[j].ID })
	if err := resp.WriteAsJson(&result); err != nil {
		api.HandleInternalError(resp, req, err)
	}
}
