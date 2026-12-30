package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/exp/maps"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/appinstaller"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/images"
	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/users"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"

	"github.com/emicklei/go-restful/v3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (h *Handler) systemDefaultInstall(req *restful.Request, resp *restful.Response) {
	tenant := req.PathParameter("tenant")
	owner, _ := req.Attribute(constants.UserContextAttribute).(string)
	if tenant == "" || owner != tenant {
		api.HandleForbidden(resp, req, errors.New("tenant does not match the application owner"))
		return
	}
	app := req.PathParameter(ParamAppName)
	listed, err := h.defaultAppListed(req.Request.Context(), app)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	if !listed {
		api.HandleForbidden(resp, req, errors.New("application is not a platform default"))
		return
	}
	h.installV2(req, resp)
}

func (h *Handler) defaultAppListed(ctx context.Context, app string) (bool, error) {
	if h.ctrlClient == nil || app == "" {
		return false, errors.New("default application list is unavailable")
	}
	var cm corev1.ConfigMap
	if err := h.ctrlClient.Get(ctx, types.NamespacedName{Namespace: "os-framework", Name: "market-default-apps"}, &cm); err != nil {
		klog.Errorf("default application list lookup failed: %v", err)
		return false, restful.ServiceError{Code: http.StatusServiceUnavailable, Message: "default application list is unavailable"}
	}
	return cm.Data[app] == "true", nil
}

func (h *Handler) systemStatus(req *restful.Request, resp *restful.Response) {
	tenant := req.PathParameter("tenant")
	owner, _ := req.Attribute(constants.UserContextAttribute).(string)
	if tenant == "" || owner != tenant {
		api.HandleForbidden(resp, req, errors.New("tenant does not match the application owner"))
		return
	}
	h.status(req, resp)
}

func (h *Handler) status(req *restful.Request, resp *restful.Response) {
	app := req.PathParameter(ParamAppName)
	owner := req.Attribute(constants.UserContextAttribute).(string)

	// Resolve the AM name to whichever lifecycle variant currently exists
	// (shared cluster-wide vs per-user). Falling back to the per-user name
	// directly via FmtAppMgrName loses sight of shared apps any admin
	// installed under a different owner.
	name, _, err := apputils.ResolveAppMgrName(req.Request.Context(), app, owner)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}

	var am v1alpha1.ApplicationManager
	e := h.ctrlClient.Get(req.Request.Context(), types.NamespacedName{Name: name}, &am)
	if e != nil {
		if apierrors.IsNotFound(e) {
			api.HandleNotFound(resp, req, e)
			return
		}
		api.HandleError(resp, req, e)
		return
	}
	if tenant := req.PathParameter("tenant"); tenant != "" && am.Spec.AppOwner != tenant {
		api.HandleNotFound(resp, req, apierrors.NewNotFound(schema.GroupResource{Group: "app.bytetrade.io", Resource: "applicationmanagers"}, app))
		return
	}
	now := metav1.Now()
	// While a download is in flight, am.Status.Progress is not refreshed
	// (progress is published out-of-band over NATS). Compute it live from the
	// ImageManager CR so pollers of this endpoint see real download progress.
	// Pure read; no status write, so it triggers no reconcile or etcd write.
	progress := am.Status.Progress
	switch am.Status.State {
	case v1alpha1.Downloading, v1alpha1.UpgradeDownloading, v1alpha1.Upgrading:
		if p, found, e := images.GetDownloadProgress(req.Request.Context(), h.ctrlClient, &am); e == nil && found {
			progress = strconv.FormatFloat(p, 'f', 2, 64)
		}
	}
	sts := appinstaller.Status{
		Name:              am.Spec.AppName,
		AppID:             appcfg.AppName(am.Spec.AppName).GetAppID(),
		Namespace:         am.Spec.AppNamespace,
		CreationTimestamp: now,
		Source:            am.Spec.Source,
		AppStatus: v1alpha1.ApplicationStatus{
			State:      am.Status.State.String(),
			Progress:   progress,
			StatusTime: &now,
			UpdateTime: &now,
		},
	}

	resp.WriteAsJson(sts)
}

func (h *Handler) appsStatus(req *restful.Request, resp *restful.Response) {
	owner := req.Attribute(constants.UserContextAttribute).(string)
	isSysApp := req.QueryParameter("issysapp")
	state := req.QueryParameter("state")
	ss := make([]string, 0)
	if state != "" {
		ss = strings.Split(state, "|")
	}
	all := make([]string, 0)
	for _, a := range domain.AllStates {
		all = append(all, a.String())
	}
	stateSet := sets.NewString(all...)
	if len(ss) > 0 {
		stateSet = sets.String{}
	}
	for _, s := range ss {
		stateSet.Insert(s)
	}

	// filter by application's owner
	filteredApps := make([]appinstaller.Status, 0)

	appAms, err := h.appmgrLister.List(labels.Everything())
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	for _, am := range appAms {
		// Shared apps are visible to every authenticated user (admin
		// operations are still admin-gated elsewhere). Per-user apps —
		// including v3+per-user — are owner-only.
		if !(am.Spec.AppOwner == owner || appcfg.IsShared(am)) {
			continue
		}
		if !stateSet.Has(am.Status.State.String()) {
			continue
		}
		if len(isSysApp) > 0 && isSysApp == "true" && !userspace.IsSysApp(am.Spec.AppName) {
			continue
		}
		now := metav1.Now()
		status := appinstaller.Status{
			Name:              am.Spec.AppName,
			AppID:             appcfg.AppName(am.Spec.AppName).GetAppID(),
			Namespace:         am.Spec.AppNamespace,
			CreationTimestamp: now,
			Source:            am.Spec.Source,
			AppStatus: v1alpha1.ApplicationStatus{
				State:      am.Status.State.String(),
				Progress:   am.Status.Progress,
				StatusTime: &now,
				UpdateTime: &now,
			},
		}

		filteredApps = append(filteredApps, status)
	}

	// sort by create time desc
	sort.Slice(filteredApps, func(i, j int) bool {
		return filteredApps[j].CreationTimestamp.Before(&filteredApps[i].CreationTimestamp)
	})

	resp.WriteAsJson(map[string]interface{}{"result": filteredApps})
}

func (h *Handler) operate(req *restful.Request, resp *restful.Response) {
	app := req.PathParameter(ParamAppName)
	owner := req.Attribute(constants.UserContextAttribute).(string)

	var am v1alpha1.ApplicationManager
	// Lifecycle operations (start/stop/uninstall) must dispatch against the
	// actual AM, not the deterministic per-user name — otherwise any admin
	// trying to operate a shared app installed by someone else would hit a
	// spurious "not found".
	name, _, err := apputils.ResolveAppMgrName(req.Request.Context(), app, owner)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	err = h.ctrlClient.Get(req.Request.Context(), types.NamespacedName{Name: name}, &am)
	if err != nil {
		if apierrors.IsNotFound(err) {
			api.HandleNotFound(resp, req, err)
			return
		}
		api.HandleError(resp, req, err)
		return
	}
	operate := appinstaller.Operate{
		AppName:           am.Spec.AppName,
		AppNamespace:      am.Spec.AppNamespace,
		AppOwner:          am.Spec.AppOwner,
		OpType:            am.Status.OpType,
		OpID:              am.Status.OpID,
		ResourceType:      am.Spec.Type.String(),
		State:             am.Status.State,
		Message:           am.Status.Message,
		CreationTimestamp: am.CreationTimestamp,
		Source:            am.Spec.Source,
		Progress:          am.Status.Progress,
	}

	resp.WriteAsJson(operate)
}

func (h *Handler) appsOperate(req *restful.Request, resp *restful.Response) {
	owner := req.Attribute(constants.UserContextAttribute).(string)

	ams, err := h.appmgrLister.List(labels.Everything())
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}

	// filter by application's owner; shared apps are visible to all.
	filteredOperates := make([]appinstaller.Operate, 0)
	for _, am := range ams {
		if am.Spec.Type != v1alpha1.App {
			continue
		}

		if !(am.Spec.AppOwner == owner || appcfg.IsShared(am)) {
			continue
		}
		operate := appinstaller.Operate{
			AppName:           am.Spec.AppName,
			AppNamespace:      am.Spec.AppNamespace,
			AppOwner:          am.Spec.AppOwner,
			State:             am.Status.State,
			OpType:            am.Status.OpType,
			OpID:              am.Status.OpID,
			ResourceType:      am.Spec.Type.String(),
			Message:           am.Status.Message,
			CreationTimestamp: am.CreationTimestamp,
			Source:            am.Spec.Source,
			Progress:          am.Status.Progress,
		}
		filteredOperates = append(filteredOperates, operate)
	}

	// sort by create time desc
	sort.Slice(filteredOperates, func(i, j int) bool {
		return filteredOperates[j].CreationTimestamp.Before(&filteredOperates[i].CreationTimestamp)
	})

	resp.WriteAsJson(map[string]interface{}{"result": filteredOperates})
}

func (h *Handler) allAppManagers(req *restful.Request, resp *restful.Response) {
	ams, err := h.appmgrLister.List(labels.Everything())
	if err != nil {
		klog.Errorf("failed to get appmgr list %v", err)
		api.HandleError(resp, req, err)
		return
	}
	ret := make([]v1alpha1.ApplicationManager, 0, len(ams))
	for _, am := range ams {
		if am.Spec.Type != v1alpha1.App && am.Spec.Type != v1alpha1.Middleware {
			continue
		}
		if userspace.IsSysApp(am.Spec.AppName) {
			continue
		}
		// Listers return shared informer objects used by the lifecycle runner.
		view := am.DeepCopy()
		view.ManagedFields = nil
		delete(view.Annotations, api.AppTokenKey)
		delete(view.Annotations, constants.ApplicationImageLabel)
		delete(view.Annotations, "kubectl.kubernetes.io/last-applied-configuration")
		view.Spec.Config = ""
		view.Status.OpRecords = []v1alpha1.OpRecord{}
		ret = append(ret, *view)
	}
	resp.WriteAsJson(ret)
}

func (h *Handler) apps(req *restful.Request, resp *restful.Response) {
	owner := req.Attribute(constants.UserContextAttribute).(string)
	isSysApp := req.QueryParameter("issysapp")
	state := req.QueryParameter("state")

	ss := make([]string, 0)
	if state != "" {
		ss = strings.Split(state, "|")
	}
	all := make([]string, 0)
	for _, a := range domain.AllStates {
		all = append(all, a.String())
	}
	stateSet := sets.NewString(all...)
	if len(ss) > 0 {
		stateSet = sets.String{}
	}
	for _, s := range ss {
		stateSet.Insert(s)
	}
	filteredApps := make([]v1alpha1.Application, 0)
	appsMap := make(map[string]*v1alpha1.Application)
	appsEntranceMap := make(map[string]*v1alpha1.Application)

	// get pending app's from app managers
	ams, err := h.appmgrLister.List(labels.Everything())
	if err != nil {
		klog.Infof("get app manager list failed %v", err)
		api.HandleError(resp, req, err)
		return
	}
	vis, err := h.newListVisibilityCtx(req.Request.Context(), owner)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}

	for _, am := range ams {
		if am.Spec.Type != v1alpha1.App {
			continue
		}
		if !vis.VisibleAM(am) {
			continue
		}
		if len(isSysApp) > 0 && isSysApp == "true" {
			continue
		}
		if userspace.IsSysApp(am.Spec.AppName) {
			continue
		}
		if !stateSet.Has(am.Status.State.String()) {
			continue
		}

		var appconfig appcfg.ApplicationConfig
		err = json.Unmarshal([]byte(am.Spec.Config), &appconfig)
		if err != nil {
			api.HandleError(resp, req, err)
			return
		}
		for i := range appconfig.Entrances {
			if appconfig.Entrances[i].AuthLevel == "" {
				appconfig.Entrances[i].AuthLevel = "private"
			}
		}
		appLabels := map[string]string{}
		if appcfg.IsV3(am) {
			appLabels[constants.AppApiVersionLabel] = constants.AppVersionV3
		}
		if appcfg.IsShared(am) {
			appLabels[constants.AppSharedLabel] = constants.AppSharedTrue
		}
		// Mirror the AM's clone-origin label onto the synthesized Application
		// so it is visible before the real Application CR exists.
		if v, ok := am.Labels[constants.AppClonedFromKey]; ok {
			appLabels[constants.AppClonedFromKey] = v
		}
		if v, ok := am.Labels[constants.AppChartOwnerKey]; ok {
			appLabels[constants.AppChartOwnerKey] = v
		}
		now := metav1.Now()
		name, _ := apputils.FmtAppMgrName(am.Spec.AppName, owner, appconfig.Namespace)
		app := &v1alpha1.Application{
			TypeMeta: metav1.TypeMeta{},
			ObjectMeta: metav1.ObjectMeta{
				Name:              name,
				Labels:            appLabels,
				CreationTimestamp: am.CreationTimestamp,
			},
			Spec: v1alpha1.ApplicationSpec{
				Name:            am.Spec.AppName,
				RawAppName:      am.Spec.RawAppName,
				Appid:           appcfg.AppName(am.Spec.AppName).GetAppID(),
				IsSysApp:        appcfg.AppName(am.Spec.AppName).IsSysApp(),
				Namespace:       am.Spec.AppNamespace,
				Owner:           am.Spec.AppOwner,
				Entrances:       appconfig.Entrances,
				SharedEntrances: appconfig.SharedEntrances,
				Ports:           appconfig.Ports,
				Icon:            appconfig.Icon,
				Settings: map[string]string{
					"title":         am.Annotations[constants.ApplicationTitleLabel],
					"market_source": am.Annotations[constants.AppMarketSourceKey],
					"version":       am.Annotations[api.AppVersionKey],
				},
			},
			Status: v1alpha1.ApplicationStatus{
				State:      am.Status.State.String(),
				Progress:   am.Status.Progress,
				StatusTime: &now,
				UpdateTime: &now,
			},
		}
		appsMap[app.Name] = app
	}

	allApps, err := h.appLister.List(labels.Everything())
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}

	for _, a := range allApps {
		// Visibility for the underlying Application:
		//   • owner equals viewer → legacy v1/v2 path,
		//   • shared app + admin / granted viewer → v3 fan-out.
		if !(a.Spec.Owner == owner || vis.VisibleApp(a)) {
			continue
		}
		if len(isSysApp) > 0 && isSysApp == "true" && strconv.FormatBool(a.Spec.IsSysApp) != isSysApp {
			continue
		}
		appsEntranceMap[a.Name] = a

		if a.Spec.IsSysApp {
			appsMap[a.Name] = a
			continue
		}
		if v, ok := appsMap[a.Name]; ok {
			// title and market_source come from AM annotations and may not
			// be present in the Application CR's Settings. Fall back to the
			// synthesized values so they are not lost on overwrite.
			title := v.Spec.Settings["title"]
			marketSource := v.Spec.Settings["market_source"]
			version := v.Spec.Settings["version"]

			v.Spec.Settings = a.EffectiveSettings(owner)
			if v.Spec.Settings == nil {
				v.Spec.Settings = map[string]string{}
			}
			if _, ok := v.Spec.Settings["title"]; !ok {
				v.Spec.Settings["title"] = title
			}
			if _, ok := v.Spec.Settings["market_source"]; !ok {
				v.Spec.Settings["market_source"] = marketSource
			}
			if v.Spec.Settings["version"] != version && version != "" {
				v.Spec.Settings["version"] = version
			}
			v.Spec.Entrances = a.EffectiveEntrances(owner)
			v.Spec.Ports = a.Spec.Ports
			v.Labels = a.Labels
		}
	}
	for _, app := range appsMap {
		if v, ok := appsEntranceMap[app.Name]; ok {
			app.Status.EntranceStatuses = v.Status.EntranceStatuses
		}
		filterEntranceView(app, owner)
		filteredApps = append(filteredApps, *app)
	}

	// sort by create time desc
	sort.Slice(filteredApps, func(i, j int) bool {
		return filteredApps[i].CreationTimestamp.Before(&filteredApps[j].CreationTimestamp)
	})

	resp.WriteAsJson(filteredApps)
}

func (h *Handler) pendingOrInstallingApps(req *restful.Request, resp *restful.Response) {
	ams, err := apputils.GetPendingOrRunningTask(req.Request.Context())
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	resp.WriteAsJson(ams)
}

func (h *Handler) terminusVersion(req *restful.Request, resp *restful.Response) {
	terminus, err := utils.GetTerminus(req.Request.Context(), h.ctrlClient)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	resp.WriteAsJson(map[string]interface{}{"version": terminus.Spec.Version})
}

func (h *Handler) nodes(req *restful.Request, resp *restful.Response) {
	var nodes corev1.NodeList
	err := h.ctrlClient.List(req.Request.Context(), &nodes, &client.ListOptions{})
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	resp.WriteAsJson(map[string]interface{}{"result": nodes.Items})
}

//func toProcessing(state v1alpha1.ApplicationManagerState) v1alpha1.ApplicationManagerState {
//	if state == v1alpha1.Installing || state == v1alpha1.Uninstalling ||
//		state == v1alpha1.Upgrading || state == v1alpha1.Resuming ||
//		state == v1alpha1.Canceling || state == v1alpha1.Pending {
//		return v1alpha1.Processing
//	}
//	return state
//}

func (h *Handler) operateRecommend(req *restful.Request, resp *restful.Response) {
	app := req.PathParameter(ParamWorkflowName)
	owner := req.Attribute(constants.UserContextAttribute).(string)

	var am v1alpha1.ApplicationManager
	name, err := apputils.FmtAppMgrName(app, owner, "")
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	err = h.ctrlClient.Get(req.Request.Context(), types.NamespacedName{Name: name}, &am)

	if err != nil {
		if apierrors.IsNotFound(err) {
			api.HandleNotFound(resp, req, err)
			return
		}
		api.HandleError(resp, req, err)
		return
	}
	operate := appinstaller.Operate{
		AppName:           am.Spec.AppName,
		AppOwner:          am.Spec.AppOwner,
		OpType:            am.Status.OpType,
		ResourceType:      am.Spec.Type.String(),
		State:             am.Status.State,
		Message:           am.Status.Message,
		CreationTimestamp: am.CreationTimestamp,
		Source:            am.Spec.Source,
	}
	resp.WriteAsJson(operate)
}

func (h *Handler) operateRecommendList(req *restful.Request, resp *restful.Response) {
	owner := req.Attribute(constants.UserContextAttribute).(string)

	ams, err := h.appmgrLister.List(labels.Everything())
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	filteredOperates := make([]appinstaller.Operate, 0)
	for _, am := range ams {
		if am.Spec.AppOwner == owner && am.Spec.Type == v1alpha1.Recommend {
			operate := appinstaller.Operate{
				AppName:           am.Spec.AppName,
				AppOwner:          am.Spec.AppOwner,
				State:             am.Status.State,
				OpType:            am.Status.OpType,
				ResourceType:      am.Spec.Type.String(),
				Message:           am.Status.Message,
				CreationTimestamp: am.CreationTimestamp,
				Source:            am.Spec.Source,
			}
			filteredOperates = append(filteredOperates, operate)
		}
	}
	// sort by create time desc
	sort.Slice(filteredOperates, func(i, j int) bool {
		return filteredOperates[j].CreationTimestamp.Before(&filteredOperates[i].CreationTimestamp)
	})

	resp.WriteAsJson(map[string]interface{}{"result": filteredOperates})
}

func (h *Handler) allUsersApps(req *restful.Request, resp *restful.Response) {
	h.listUsersApps(req, resp, "")
}

func (h *Handler) controlHubApps(req *restful.Request, resp *restful.Response) {
	caller, ok := h.activeCaller(req, resp)
	if !ok {
		return
	}
	switch caller.Annotations[users.UserAnnotationOwnerRole] {
	case "owner", "admin":
		h.listUsersApps(req, resp, "")
	case "normal":
		h.listUsersApps(req, resp, caller.Name)
	default:
		api.HandleForbidden(resp, req, fmt.Errorf("caller cannot list applications"))
	}
}

func (h *Handler) listUsersApps(req *restful.Request, resp *restful.Response, owner string) {
	isSysApp := req.QueryParameter("issysapp")
	state := req.QueryParameter("state")

	ss := make([]string, 0)
	if state != "" {
		ss = strings.Split(state, "|")
	}
	all := make([]string, 0)
	for _, a := range domain.AllStates {
		all = append(all, a.String())
	}
	stateSet := sets.NewString(all...)
	if len(ss) > 0 {
		stateSet = sets.String{}
	}
	for _, s := range ss {
		stateSet.Insert(s)
	}

	filteredApps := make([]v1alpha1.Application, 0)
	appsMap := make(map[string]*v1alpha1.Application)
	appsEntranceMap := make(map[string]*v1alpha1.Application)
	viewer, _ := req.Attribute(constants.UserContextAttribute).(string)
	listUser := owner
	if listUser == "" {
		listUser = viewer
	}
	// get pending app's from app managers
	ams, err := h.appmgrLister.List(labels.Everything())
	if err != nil {
		klog.Error(err)
		api.HandleError(resp, req, err)
		return
	}

	for _, am := range ams {
		if am.Spec.Type != v1alpha1.App || (owner != "" && am.Spec.AppOwner != owner) {
			continue
		}

		if !stateSet.Has(am.Status.State.String()) {
			continue
		}
		if len(isSysApp) > 0 && isSysApp == "true" {
			continue
		}
		if userspace.IsSysApp(am.Spec.AppName) {
			continue
		}

		if am.Spec.Config == "" {
			continue
		}

		var appconfig appcfg.ApplicationConfig
		err = json.Unmarshal([]byte(am.Spec.Config), &appconfig)
		if err != nil {
			api.HandleError(resp, req, err)
			return
		}
		for i := range appconfig.Entrances {
			if appconfig.Entrances[i].AuthLevel == "" {
				appconfig.Entrances[i].AuthLevel = "private"
			}
		}

		now := metav1.Now()
		// Stamp marker labels on the synthesized Application so the
		// per-user fan-out and visibility checks below can identify
		// shared / v3 apps without re-checking the AM. The shared label
		// is what drives broad visibility; the api-version label is the
		// schema marker (also stamped on v3+per-user AMs).
		appLabels := map[string]string{}
		if appcfg.IsV3(am) {
			appLabels[constants.AppApiVersionLabel] = constants.AppVersionV3
		}
		if appcfg.IsShared(am) {
			appLabels[constants.AppSharedLabel] = constants.AppSharedTrue
		}
		// Mirror the AM's clone-origin label onto the synthesized Application
		// so it is visible before the real Application CR exists.
		if v, ok := am.Labels[constants.AppClonedFromKey]; ok {
			appLabels[constants.AppClonedFromKey] = v
		}
		if v, ok := am.Labels[constants.AppChartOwnerKey]; ok {
			appLabels[constants.AppChartOwnerKey] = v
		}
		app := v1alpha1.Application{
			TypeMeta: metav1.TypeMeta{},
			ObjectMeta: metav1.ObjectMeta{
				Name:              am.Name,
				Labels:            appLabels,
				CreationTimestamp: am.CreationTimestamp,
			},
			Spec: v1alpha1.ApplicationSpec{
				Name:            am.Spec.AppName,
				RawAppName:      am.Spec.RawAppName,
				Appid:           appcfg.AppName(am.Spec.AppName).GetAppID(),
				IsSysApp:        appcfg.AppName(am.Spec.AppName).IsSysApp(),
				Namespace:       am.Spec.AppNamespace,
				Owner:           am.Spec.AppOwner,
				Entrances:       appconfig.Entrances,
				TailScale:       appconfig.TailScale,
				Ports:           appconfig.Ports,
				SharedEntrances: appconfig.SharedEntrances,
				Icon:            appconfig.Icon,
				Settings: map[string]string{
					"title":         am.Annotations[constants.ApplicationTitleLabel],
					"market_source": am.Annotations[constants.AppMarketSourceKey],
					"version":       am.Annotations[api.AppVersionKey],
				},
			},
			Status: v1alpha1.ApplicationStatus{
				State:      am.Status.State.String(),
				StatusTime: &now,
				UpdateTime: &now,
			},
		}
		appsMap[am.Name] = &app
	}

	allApps, err := h.appLister.List(labels.Everything())
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}

	for _, a := range allApps {
		if owner != "" && a.Spec.Owner != owner {
			continue
		}
		if len(isSysApp) > 0 && strconv.FormatBool(a.Spec.IsSysApp) != isSysApp {
			continue
		}
		appsEntranceMap[a.Name] = a

		if a.Spec.IsSysApp {
			appsMap[a.Name] = a.DeepCopy()
			continue
		}
		if v, ok := appsMap[a.Name]; ok {
			// title and market_source come from AM annotations and may not
			// be present in the Application CR's Settings. Fall back to the
			// synthesized values so they are not lost on overwrite.
			title := v.Spec.Settings["title"]
			marketSource := v.Spec.Settings["market_source"]
			version := v.Spec.Settings["version"]
			v.Spec.Settings = maps.Clone(a.Spec.Settings)
			if v.Spec.Settings == nil {
				v.Spec.Settings = map[string]string{}
			}
			if _, ok := v.Spec.Settings["title"]; !ok {
				v.Spec.Settings["title"] = title
			}
			if _, ok := v.Spec.Settings["market_source"]; !ok {
				v.Spec.Settings["market_source"] = marketSource
			}
			if v.Spec.Settings["version"] != version && version != "" {
				v.Spec.Settings["version"] = version
			}
			v.Spec.Entrances = a.EffectiveEntrances(listUser)
			v.Spec.Ports = a.Spec.Ports
			v.Labels = a.Labels
		}
	}

	for _, app := range appsMap {
		entrances, err := appcfg.GenEntranceURLForUser(req.Request.Context(), app, listUser)
		if err != nil {
			api.HandleError(resp, req, err)
			return
		}
		app.Spec.Entrances = entrances

		sharedEntrances, err := appcfg.GenSharedEntranceURL(req.Request.Context(), app)
		if err != nil {
			api.HandleError(resp, req, err)
			return
		}
		app.Spec.SharedEntrances = sharedEntrances

		if v, ok := appsEntranceMap[app.Name]; ok {
			app.Status.EntranceStatuses = v.Status.EntranceStatuses
		}

		filterEntranceView(app, listUser)
		filteredApps = append(filteredApps, *app)
	}

	// sort by create time desc
	sort.Slice(filteredApps, func(i, j int) bool {
		return filteredApps[j].CreationTimestamp.Before(&filteredApps[i].CreationTimestamp)
	})

	resp.WriteAsJson(filteredApps)
}

func (h *Handler) getAllUser() ([]string, error) {
	users := make([]string, 0)
	gvr := schema.GroupVersionResource{
		Group:    "iam.kubesphere.io",
		Version:  "v1alpha2",
		Resource: "users",
	}
	dClient, err := dynamic.NewForConfig(h.kubeConfig)
	if err != nil {
		return users, err
	}
	user, err := dClient.Resource(gvr).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return users, err
	}
	for _, u := range user.Items {
		if u.Object == nil {
			continue
		}
		users = append(users, u.GetName())
	}
	return users, nil
}

func (h *Handler) adminUsername(req *restful.Request, resp *restful.Response) {
	config, err := ctrl.GetConfig()
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}

	username, err := kubesphere.GetAdminUsername(req.Request.Context(), config)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	resp.WriteEntity(api.AdminUsernameResponse{
		Response: api.Response{Code: 200},
		Data:     api.AdminUsernameRespData{Username: username},
	})
}

func (h *Handler) ownerOrAdminList(req *restful.Request, resp *restful.Response) {
	config, err := ctrl.GetConfig()
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}

	adminList, err := kubesphere.GetOwnerOrAdminList(req.Request.Context(), config)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	admins := make([]string, 0, len(adminList))
	for _, a := range adminList {
		admins = append(admins, a.Name)
	}
	resp.WriteEntity(api.AdminListResponse{
		Response: api.Response{Code: 200},
		Data:     admins,
	})
}

func (h *Handler) oamValues(req *restful.Request, resp *restful.Response) {
	values := map[string]interface{}{
		"admin": "admin",
		"bfl": map[string]string{
			"username": "admin",
		},
	}

	var nodes corev1.NodeList
	err := h.ctrlClient.List(req.Request.Context(), &nodes, &client.ListOptions{})
	if err != nil {
		klog.Errorf("list node failed %v", err)
		api.HandleError(resp, req, err)
		return
	}
	gpuTypes, err := utils.GetAllGpuTypesFromNodes(&nodes)
	if err != nil {
		klog.Errorf("get gpu type failed %v", err)
		api.HandleError(resp, req, err)
		return
	}

	gpuType := utils.CPUType
	selectedGpuType := req.QueryParameter("gputype")
	if selectedGpuType != "" {
		if _, ok := gpuTypes[selectedGpuType]; !ok && selectedGpuType != utils.CPUType {
			err := fmt.Errorf("selected gpu type %s not found in cluster", selectedGpuType)
			klog.Error(err)
			api.HandleError(resp, req, err)
			return
		}
		gpuType = selectedGpuType
	} else if len(gpuTypes) == 1 {
		// Single-GPU-flavour cluster: auto-pick it so legacy charts that
		// switch behaviour on .Values.GPU.Type render correctly without the
		// caller having to plumb ?gputype= through.
		gpuType = maps.Keys(gpuTypes)[0]
	}
	// Multi-flavour cluster with no explicit selection (e.g. the chart-repo
	// "Rendered Chart Verification" path) falls through to CPU. Charts that
	// declare spec.resources[] for multiple modes still validate fine because
	// the matrix is consumed by app-service post-install, not by helm render.

	values["GPU"] = appinstaller.GPUValues(gpuType, nil)
	values["user"] = map[string]interface{}{
		"zone": "user-zone",
	}
	values["schedule"] = map[string]interface{}{
		"nodeName": "node",
	}
	values["oidc"] = map[string]interface{}{
		"client": map[string]interface{}{},
		"issuer": "issuer",
	}
	values["userspace"] = map[string]interface{}{
		"appCache": "appcache",
		"userData": "userspace/Home",
	}
	values["os"] = map[string]interface{}{
		"appKey":    "appKey",
		"appSecret": "appSecret",
	}

	values["domain"] = map[string]string{}
	values["cluster"] = map[string]string{}
	values["dep"] = map[string]interface{}{}
	values["postgres"] = map[string]interface{}{
		"databases": map[string]interface{}{},
	}
	values["mariadb"] = map[string]interface{}{
		"databases": map[string]interface{}{},
	}
	values["mysql"] = map[string]interface{}{
		"databases": map[string]interface{}{},
	}
	values["minio"] = map[string]interface{}{
		"buckets": map[string]interface{}{},
	}
	values["rabbitmq"] = map[string]interface{}{
		"vhosts": map[string]interface{}{},
	}
	values["elasticsearch"] = map[string]interface{}{
		"indexes": map[string]interface{}{},
	}
	values["redis"] = map[string]interface{}{}
	values["mongodb"] = map[string]interface{}{
		"databases": map[string]interface{}{},
	}
	values["clickhouse"] = map[string]interface{}{
		"databases": map[string]interface{}{},
	}
	values["svcs"] = map[string]interface{}{}
	values["exposePorts"] = map[string]interface{}{}
	values["nats"] = map[string]interface{}{
		"subjects": map[string]interface{}{},
		"refs":     map[string]interface{}{},
	}
	resp.WriteAsJson(values)
}
