package apiserver

import (
	"errors"
	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/appdatacleanup"
	"github.com/emicklei/go-restful/v3"
)

// Only retry recorded cleanup. A rebuilt account may already own the old name.
func (h *Handler) systemDepartedCleanup(req *restful.Request, resp *restful.Response) {
	uid, ok := systemDepartedCleanup(req.Request)
	if !ok || uid != req.PathParameter("uid") || h.kubeClient == nil || req.Request.Header.Get("L5d-Client-Id") != marketPeer {
		api.HandleForbidden(resp, req, errors.New("invalid cleanup request"))
		return
	}
	if err := appdatacleanup.RetryDeparted(req.Request.Context(), h.kubeClient, uid); err != nil {
		api.HandleError(resp, req, err)
		return
	}
	resp.WriteEntity(map[string]string{"status": "ok"})
}
