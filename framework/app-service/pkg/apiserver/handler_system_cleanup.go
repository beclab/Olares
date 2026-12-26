package apiserver

import (
	"errors"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/appdatacleanup"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/emicklei/go-restful/v3"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (h *Handler) systemDepartedCleanup(req *restful.Request, resp *restful.Response) {
	uid := req.PathParameter("uid")
	if uid == "" || h.ctrlClient == nil || h.kubeClient == nil {
		api.HandleBadRequest(resp, req, errors.New("departed user uid is required"))
		return
	}
	var managers appv1alpha1.ApplicationManagerList
	if err := h.ctrlClient.List(req.Request.Context(), &managers); err != nil {
		klog.Errorf("departed user cleanup list failed uid=%s: %v", uid, err)
		api.HandleError(resp, req, err)
		return
	}
	for i := range managers.Items {
		am := &managers.Items[i]
		if am.Annotations[appdatacleanup.OwnerUIDAnnotation()] != uid {
			continue
		}
		rec, err := h.departedCleanupRecord(req, am.Spec.AppOwner, am.Spec.AppName, uid)
		if err != nil {
			api.HandleError(resp, req, err)
			return
		}
		if err := appdatacleanup.Save(req.Request.Context(), h.kubeClient, rec); err != nil {
			api.HandleError(resp, req, err)
			return
		}
		if err := appdatacleanup.Finish(req.Request.Context(), h.kubeClient, rec); err != nil {
			api.HandleError(resp, req, err)
			return
		}
	}
	resp.WriteEntity(map[string]string{"status": "ok"})
}

func (h *Handler) departedCleanupRecord(req *restful.Request, owner, app, uid string) (appdatacleanup.Record, error) {
	var zero appdatacleanup.Record
	if saved, err := appdatacleanup.Load(req.Request.Context(), h.kubeClient, owner, app); err != nil {
		return zero, err
	} else if saved != nil && saved.UID == uid && saved.Userspace != "" {
		return *saved, nil
	}
	var sts appsv1.StatefulSet
	err := h.ctrlClient.Get(req.Request.Context(), client.ObjectKey{Namespace: "user-space-" + owner, Name: "bfl"}, &sts)
	if err != nil {
		klog.Errorf("departed user cleanup directory lookup failed owner=%s app=%s: %v", owner, app, err)
		if apierrors.IsNotFound(err) {
			return zero, errors.New("directory name is not recorded")
		}
		return zero, err
	}
	userspace := sts.Annotations["userspace_pvc"]
	if userspace == "" {
		return zero, errors.New("directory name is not recorded")
	}
	return appdatacleanup.Record{
		Owner: owner, App: app, UID: uid,
		Userspace: userspace, Appcache: sts.Annotations["appcache_pvc"],
	}, nil
}
