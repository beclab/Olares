package admission

import (
	"context"
	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/emicklei/go-restful/v3"
	admission "k8s.io/api/admission/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func (h *Handler) accessValidate(req *restful.Request, resp *restful.Response) {
	var review admission.AdmissionReview
	answer := &admission.AdmissionResponse{}
	if req.ReadEntity(&review) == nil && review.Request != nil && review.Request.UID != "" && review.APIVersion == "admission.k8s.io/v1" && review.Kind == "AdmissionReview" {
		answer.UID = review.Request.UID
		answer.Allowed = h.allowAccess(req.Request.Context(), *review.Request)
	}
	_ = resp.WriteAsJson(admission.AdmissionReview{TypeMeta: meta.TypeMeta{Kind: "AdmissionReview", APIVersion: "admission.k8s.io/v1"}, Response: answer})
}

func (h *Handler) allowAccess(ctx context.Context, req admission.AdmissionRequest) bool {
	if h.mode != "manual" && h.mode != "automatic" || req.Namespace != access.Namespace {
		return false
	}
	ns, err := h.access.Client.CoreV1().Namespaces().Get(ctx, access.Namespace, meta.GetOptions{})
	if err != nil || ns.DeletionTimestamp != nil || ns.Labels[access.Group+"/managed"] != "true" {
		return false
	}
	writers := access.WriterGuard{access.Executor: types.UID(ns.Annotations[access.Group+"/executor-uid"]), access.Registrar: types.UID(ns.Annotations[access.Group+"/registrar-uid"])}
	r := access.RequestReconciler{Registry: h.access, Installation: ns.UID, Executor: writers[access.Executor], Automatic: h.mode == "automatic"}
	return r.AdmitRequest(ctx, req, writers)
}
