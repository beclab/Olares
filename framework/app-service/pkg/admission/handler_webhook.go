package admission

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/routecontrol"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/compute"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/provider"
	"github.com/beclab/Olares/framework/app-service/pkg/users"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	"github.com/beclab/Olares/framework/app-service/pkg/webhook"
	"github.com/beclab/Olares/framework/app-service/pkg/webhook/clicredential"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	wfv1alpha1 "github.com/argoproj/argo-workflows/v3/pkg/apis/workflow/v1alpha1"
	appcfg_mod "github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"github.com/distribution/reference"
	"github.com/emicklei/go-restful/v3"
	"github.com/google/uuid"
	admissionv1 "k8s.io/api/admission/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

var (
	errNilAdmissionRequest = fmt.Errorf("nil admission request")
)

const (
	deployment         = "Deployment"
	statefulSet        = "StatefulSet"
	applicationNameKey = "applications.app.bytetrade.io/name"
)

func (h *Handler) sandboxInject(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received mutating webhook request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionRequestBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}

	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionRequestBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decoding admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.mutate(req.Request.Context(), admissionReq.Request, proxyUUID)
	}

	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}

	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Errorf("Failed to write response admin review namespace=%s err=%v", requestForNamespace, err)
		return
	}

	klog.Infof("Done responding to admission request for pod with UUID=%s namespace=%s", proxyUUID, requestForNamespace)
}

func (h *Handler) mutate(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Errorf("Failed to get admission request, err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	var err error
	// Decode the Pod spec from the request
	var pod corev1.Pod
	if err = json.Unmarshal(req.Object.Raw, &pod); err != nil {
		klog.Errorf("Failed to unmarshal admission request object raw to pod with UUID=%s namespace=%s", proxyUUID, req.Namespace)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	// Start building the response
	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}
	if pod.Spec.HostNetwork && !strings.HasPrefix(req.Namespace, "user-space-") {
		klog.Errorf("Pod with uid=%s namespace=%s has HostNetwork enabled, that's DENIED", proxyUUID, req.Namespace)
		return h.sidecarWebhook.AdmissionError(req.UID, errors.New("HostNetwork Enabled Unsupported"))
	}
	var (
		injectPolicy, injectMeshInAgent, injectMeshOutAgent bool
		injectSharedPod                                     *bool
		appMgr                                              *v1alpha1.ApplicationManager
		appCfg                                              *appcfg_mod.ApplicationConfig
		perms                                               []appcfg.ProviderPermission
	)
	if injectPolicy, injectMeshInAgent, injectMeshOutAgent, injectSharedPod, perms, appCfg, appMgr, err = h.sidecarWebhook.MustInject(ctx, &pod, req.Namespace); err != nil {
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	klog.Infof("injectPolicy=%v, injectMeshInAgent=%v, injectMeshOutAgent=%v, injectSharedPod=%v, perms=%v", injectPolicy, injectMeshInAgent, injectMeshOutAgent, injectSharedPod, perms)

	shared := appCfg != nil && appCfg.IsShared()
	if shared && req.Operation == admissionv1.Create {
		injected, err := routecontrol.InjectPrivate(ctx, h.ctrlClient, req.Namespace, &pod)
		if err != nil {
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		if injected {
			injectSharedPod = ptr.To(true)
		}
	}
	nothingToInject := !injectPolicy && !injectMeshInAgent && !injectMeshOutAgent && injectSharedPod == nil && len(perms) == 0

	// Shared apps historically skipped CreatePatch (label-only) to avoid oes on
	// pure callees. Composite Shared callers with mesh-in/mesh-out must use
	// CreatePatch; ShouldSkipOesForSharedCaller still drops oes when appropriate.
	if shared && !sharedAppNeedsSidecarPatch(injectMeshInAgent, injectMeshOutAgent) {
		if injectSharedPod != nil {
			patchBytes, err := patchSharedEntranceLabel(req, &pod, *injectSharedPod)
			if err != nil {
				klog.Errorf("Failed to patch shared-entrance label for shared-app pod uuid=%s name=%s namespace=%s err=%v",
					proxyUUID, pod.Name, req.Namespace, err)
				return h.sidecarWebhook.AdmissionError(req.UID, err)
			}
			h.sidecarWebhook.PatchAdmissionResponse(resp, patchBytes)
			klog.Infof("Patched shared-entrance label for shared-app pod uuid=%s namespace=%s injectSharedPod=%v",
				proxyUUID, req.Namespace, *injectSharedPod)
		} else {
			klog.Infof("Skipping sidecar injection for shared-app pod with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		}
		return resp
	}

	if nothingToInject {
		// Still harden linkerd admin probes when proxy was injected by an earlier webhook.
		patchBytes, patched, err := h.sidecarWebhook.PatchLinkerdAdminProbesOnly(ctx, req, &pod)
		if err != nil {
			klog.Errorf("Failed to harden linkerd probes uuid=%s namespace=%s err=%v", proxyUUID, req.Namespace, err)
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		if patched {
			h.sidecarWebhook.PatchAdmissionResponse(resp, patchBytes)
			klog.Infof("Hardened linkerd-proxy probes for pod uuid=%s namespace=%s (nothing else to inject)", proxyUUID, req.Namespace)
			return resp
		}
		klog.Infof("Skipping sidecar injection for pod with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		return resp
	}

	patchBytes, err := h.sidecarWebhook.CreatePatch(ctx, &pod, req, proxyUUID, injectPolicy, injectMeshInAgent, injectMeshOutAgent, injectSharedPod, appMgr, appCfg, perms)
	if err != nil {
		klog.Errorf("Failed to create patch for pod uuid=%s name=%s namespace=%s err=%v", proxyUUID, pod.Name, req.Namespace, err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	h.sidecarWebhook.PatchAdmissionResponse(resp, patchBytes)
	klog.Infof("Success to create patch admission response for pod with uuid=%s namespace=%s", proxyUUID, req.Namespace)

	return resp
}

// sharedAppNeedsSidecarPatch reports whether a Shared app must run CreatePatch
// (mesh-in / mesh-out) instead of the label-only shared-entrance path.
func sharedAppNeedsSidecarPatch(injectMeshInAgent, injectMeshOutAgent bool) bool {
	return injectMeshInAgent || injectMeshOutAgent
}

// patchSharedEntranceLabel applies only the shared-entrance pod label, without
// sidecar injection. Used for Shared callees that do not declare outbound mesh-in.
func patchSharedEntranceLabel(req *admissionv1.AdmissionRequest, pod *corev1.Pod, inject bool) ([]byte, error) {
	if inject {
		if pod.Labels == nil {
			pod.Labels = make(map[string]string)
		}
		pod.Labels[constants.AppSharedEntrancesLabel] = "true"
	} else if pod.Labels != nil {
		delete(pod.Labels, constants.AppSharedEntrancesLabel)
	}

	current, err := json.Marshal(pod)
	if err != nil {
		return nil, err
	}
	patchResp := admission.PatchResponseFromRaw(req.Object.Raw, current)
	return json.Marshal(patchResp.Patches)
}

func (h *Handler) appNamespaceValidate(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received validate webhook request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionReqBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	//owner := req.Attribute(constants.UserContextAttribute)
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionReqBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decode admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.validate(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}
	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Errorf("Failed to write response validate review in namespace=%s err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done responding to admission[validate app namespace] request with uuid=%s namespace=%s", proxyUUID, requestForNamespace)
}

func (h *Handler) validate(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission request err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	klog.Infof("Enter validate logic namespace=%s name=%s, kind=%s", req.Namespace, req.Name, req.Kind.Kind)
	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}

	// fast path to return if req.Namespace is not in private namespaces.
	if !isInPrivateNamespace(req.Namespace) {
		klog.Infof("Skip validate namespace=%s", req.Namespace)
		return resp
	}

	// Decode the Object spec from the request.
	object := struct {
		metav1.ObjectMeta `json:"metadata,omitempty"`
	}{}
	raw := req.Object.Raw
	err := json.Unmarshal(raw, &object)
	if err != nil {
		klog.Errorf("Failed to unmarshal request object raw with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	if userspace.IsGeneratedApp(object.GetName()) {
		klog.Infof("Generated deployment validated success")
		return resp
	}

	labels := object.GetLabels()
	author := labels[constants.ApplicationAuthorLabel]
	if author != constants.ByteTradeAuthor {
		resp.Allowed = false
		klog.Errorf("You don't have permission to deploy with UID=%s in protected namespace, that's DENIED", object.GetUID())
		resp.Result = &metav1.Status{Message: fmt.Sprintf("You don't have permission to deploy in namespace=%s", object.Namespace)}
		return resp
	}
	klog.Infof("Done validate with UID=%s in protected namespace, that's APPROVE", object.GetUID())
	return resp
}

// tlsReplicaMountValidate is the validating admission entrypoint that blocks
// tls-replica private-key bypass mounts. Decode/unmarshal failures fail closed.
func (h *Handler) tlsReplicaMountValidate(req *restful.Request, resp *restful.Response) {
	admissionReqBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	if _, _, err := webhook.Deserializer.Decode(admissionReqBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decode tls-replica-mount admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.validateTLSReplicaMount(req.Request.Context(), admissionReq.Request)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind
	if err := resp.WriteAsJson(&admissionResp); err != nil {
		klog.Errorf("Failed to write tls-replica-mount admission response err=%v", err)
	}
}

func (h *Handler) validateTLSReplicaMount(ctx context.Context, req *admissionv1.AdmissionRequest) *admissionv1.AdmissionResponse {
	if req == nil {
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	var pod corev1.Pod
	if err := json.Unmarshal(req.Object.Raw, &pod); err != nil {
		klog.Errorf("Failed to unmarshal pod for tls-replica-mount validate namespace=%s err=%v", req.Namespace, err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	allowed, code := h.sidecarWebhook.ValidateTLSReplicaMount(ctx, &pod, req.Namespace)
	respObj := &admissionv1.AdmissionResponse{
		Allowed: allowed,
		UID:     req.UID,
	}
	if !allowed {
		respObj.Result = &metav1.Status{Message: code}
	}
	return respObj
}

func (h *Handler) gpuLimitInject(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received mutating webhook[gpu-limit inject] request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionRequestBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionRequestBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decode admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.gpuLimitMutate(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}
	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Errorf("Failed to write response[gpu-limit inject] admin review in namespace=%s err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done[gpu-limit inject] with uuid=%s in namespace=%s", proxyUUID, requestForNamespace)
}

func (h *Handler) gpuLimitMutate(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission Request, err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	klog.Infof("Enter gpuLimitMutate namespace=%s name=%s kind=%s", req.Namespace, req.Name, req.Kind.Kind)

	object := struct {
		metav1.ObjectMeta `json:"metadata,omitempty"`
	}{}
	raw := req.Object.Raw
	err := json.Unmarshal(raw, &object)
	if err != nil {
		klog.Errorf("Error unmarshalling request with UUID %s in namespace %s, error %v ", proxyUUID, req.Namespace, err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	var tpl *corev1.PodTemplateSpec
	var replicas *int32
	annotations := make(map[string]string)

	switch req.Kind.Kind {
	case "Deployment":
		var d *appsv1.Deployment
		if err = json.Unmarshal(req.Object.Raw, &d); err != nil {
			klog.Errorf("Error unmarshaling request with UUID %s in namespace %s, %v", proxyUUID, req.Namespace, err)
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		tpl = &d.Spec.Template
		replicas = d.Spec.Replicas
		annotations = d.Annotations
	case "StatefulSet":
		var s *appsv1.StatefulSet
		if err = json.Unmarshal(req.Object.Raw, &s); err != nil {
			klog.Errorf("Error unmarshaling request with UUID %s in namespace %s, %v", proxyUUID, req.Namespace, err)
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		tpl = &s.Spec.Template
		replicas = s.Spec.Replicas
		annotations = s.Annotations
	}

	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}
	var attachmentPatch []byte

	// cleanupAndReturn emits remove patches for any GPU-related fields the
	// gpu-limit webhook may have injected on a prior install/upgrade. We
	// call this on every "no GPU injection" branch below, so that Helm 3-way
	// strategic merge can drop the previously-injected GPU keys (otherwise
	// they survive as "live-only" fields because the chart template never
	// declared them).
	cleanupAndReturn := func() *admissionv1.AdmissionResponse {
		if tpl == nil {
			return resp
		}
		patchBytes, cleanupErr := webhook.CreateCleanupPatchForDeployment(tpl)
		if cleanupErr != nil {
			klog.Errorf("create gpu cleanup patch error %v", cleanupErr)
			return h.sidecarWebhook.AdmissionError(req.UID, cleanupErr)
		}
		if len(patchBytes) > 0 {
			klog.Infof("[gpu-limit] emitting cleanup patch namespace=%s name=%s kind=%s patch=%s",
				req.Namespace, req.Name, req.Kind.Kind, string(patchBytes))
			h.sidecarWebhook.PatchAdmissionResponse(resp, combineJSONPatches(attachmentPatch, patchBytes))
		}
		return resp
	}

	_, appcfg, _, _, err := h.sidecarWebhook.GetAppConfig(req.Namespace)
	if err != nil {
		klog.Error(err)
		return resp
	}

	if appcfg == nil {
		klog.Error("get appcfg is empty")
		return resp
	}
	attachmentPatch, err = h.createAttachmentPatch(ctx, req, tpl, appcfg)
	if err != nil {
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	if len(attachmentPatch) > 0 {
		h.sidecarWebhook.PatchAdmissionResponse(resp, attachmentPatch)
	}

	appName := appcfg.AppName
	if len(appName) == 0 {
		return resp
	}

	if appcfg.HasGPUConsumers() {
		if tpl == nil {
			return resp
		}
		patchBytes, inject, err := h.consumerGPUPatch(ctx, req.Name, tpl, replicas, appcfg)
		if err != nil {
			klog.Errorf("[gpu-limit] consumer patch for %s/%s failed: %v", req.Namespace, req.Name, err)
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		if !inject {
			strip, err := staleConsumerLabelsPatch(tpl)
			if err != nil {
				return h.sidecarWebhook.AdmissionError(req.UID, err)
			}
			if len(strip) > 0 {
				attachmentPatch = combineJSONPatches(attachmentPatch, strip)
				h.sidecarWebhook.PatchAdmissionResponse(resp, attachmentPatch)
			}
			return cleanupAndReturn()
		}
		if len(patchBytes) > 0 {
			h.sidecarWebhook.PatchAdmissionResponse(resp, combineJSONPatches(attachmentPatch, patchBytes))
		}
		return resp
	}

	computeReq, ok := compute.SelectedRequirement(appcfg)
	if !ok {
		// app declares no compute resource mode at all (e.g., legacy app
		// dropped its GPU declaration). Clean up any stale GPU keys.
		return cleanupAndReturn()
	}
	GPUType := computeReq.Mode
	// A zero RequiredGPU means "app dropped its GPU need" ONLY for nvidia
	// discrete/HAMi mode (installed with requiredGpu>0, then upgraded to 0),
	// so we clean up the previously-injected GPU keys. The unified-memory
	// modes (nvidia-gb10/amd/intel/apple-m/moore-soc) legitimately carry
	// RequiredGPU==0 by design (their manifests must not declare requiredGpu),
	// and must still fall through to be injected (gb10 -> nvidia.com/gpu) or
	// get their nodeSelector, so they must NOT be cleaned up here.
	if computeReq.RequiredGPU == 0 && GPUType == utils.NvidiaCardType {
		return cleanupAndReturn()
	}

	// app is CPU-only (no GPU mode selected). Clean up any GPU keys that
	// might still be on the live workload from a previous GPU-mode install.
	if GPUType == "" || GPUType == utils.CPUType {
		return cleanupAndReturn()
	}

	var injectContainer []string
	injectAll := false
	// TODO: when a pod has only a single container, we can drop the
	// applicationGpuInjectKey opt-in and derive injection purely from
	// spec.resources. The annotation exists today to keep multi-container pods
	// from getting GPU resource limits attached to every container (which would
	// make the scheduler think each container needs its own GPU).
	if injectValue, ok := annotations[constants.ApplicationGPUInjectAnnotation]; !ok || injectValue == "false" || injectValue == "" {
		return resp
	} else {
		if injectValue != "true" {
			injectToken := strings.Split(injectValue, ",")
			for _, token := range injectToken {
				c := strings.TrimSpace(token)
				if c != "" {
					injectContainer = append(injectContainer, c)
				}
			}
		} else {
			injectAll = true
		}
	}

	envs := []webhook.EnvKeyValue{
		{
			Key:   constants.EnvGPUType,
			Value: GPUType,
		},
	}

	capability := compute.CapabilityFor(GPUType)
	var hamiGpuMemory *string
	if capability.HAMI && computeReq.RequiredGPU > 0 {
		gpuRequiredValue := computeReq.RequiredGPU / 1024 / 1024 // HAMi gpu memory format
		hamiFormatGpuRequired := resource.NewQuantity(gpuRequiredValue, resource.DecimalSI)
		hamiGpuMemory = ptr.To(hamiFormatGpuRequired.String())
	}
	gpuResourceKey, err := h.resolveIntelDriverResource(ctx, GPUType)
	if err != nil {
		klog.Errorf("resolve intel driver resource error %v", err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	patchBytes, err := webhook.CreatePatchForDeployment(
		tpl,
		injectAll,
		injectContainer,
		webhook.GPUResources{
			Resource:       gpuResourceKey,
			MemoryResource: capability.MemoryResource,
			Memory:         hamiGpuMemory,
			RuntimeClass:   capability.RuntimeClass,
		},
		envs,
	)
	if err != nil {
		klog.Errorf("create patch error %v", err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	if !compute.UsesGPUExtendedResource(GPUType) && GPUType != utils.CPUType {
		allocations, err := compute.FindAllocationsForApp(ctx, h.ctrlClient, appName, appcfg.OwnerName)
		if err != nil {
			klog.Errorf("find compute allocation for app %s failed %v", appName, err)
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		if len(allocations) == 0 || allocations[0].NodeName == "" {
			klog.Warningf("compute allocation for app %s is not found", appName)
			return resp
			// err := fmt.Errorf("compute allocation for app %s is not found", appName)
			// klog.Error(err)
			// return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		if existing := tpl.Spec.NodeSelector[corev1.LabelHostname]; existing != "" && existing != allocations[0].NodeName {
			return h.sidecarWebhook.AdmissionError(req.UID, fmt.Errorf("attachment node %s conflicts with compute allocation node %s", existing, allocations[0].NodeName))
		}
		patchBytes, err = appendNodeSelectorPatch(patchBytes, tpl, allocations[0].NodeName)
		if err != nil {
			klog.Errorf("append node selector patch error %v", err)
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
	}
	klog.Info("patchBytes:", string(patchBytes))
	if len(patchBytes) > 0 {
		h.sidecarWebhook.PatchAdmissionResponse(resp, combineJSONPatches(attachmentPatch, patchBytes))
	}
	return resp
}

func (h *Handler) getGPUResourceTypeKey(gpuType string) string {
	if gpuType == utils.CPUType {
		klog.Info("CPU type is selected, no GPU resource will be injected")
	}
	return compute.CapabilityFor(gpuType).ExtendedResource
}

// resolveIntelDriverResource picks the correct Intel extended resource
// (gpu.intel.com/i915 vs gpu.intel.com/xe) for the integrated Intel mode by
// reading the real bound driver from the cluster's node register annotations
// (bytetrade.io/node-intel-register), because an iGPU can be bound to either
// driver. Discrete Intel cards are scheduled by HAMi as intel.com/vgpu
// regardless of the driver.
//
// For other modes it delegates to getGPUResourceTypeKey. When no matching
// card is found in the cluster, it falls back to the legacy mapping so
// behaviour degrades gracefully rather than dropping the resource. Listing the
// nodes is a hard dependency, so a list failure is returned as an error rather
// than silently resolved to a possibly-wrong resource.
func (h *Handler) resolveIntelDriverResource(ctx context.Context, mode string) (string, error) {
	if mode != utils.IntelType {
		return h.getGPUResourceTypeKey(mode), nil
	}
	wantKind := utils.IntelGPUKindIntegrated

	var nodes corev1.NodeList
	if err := h.ctrlClient.List(ctx, &nodes); err != nil {
		return "", fmt.Errorf("[gpu-limit] list nodes for intel driver resolution (mode %s) failed: %w", mode, err)
	}

	resource, distinct := selectIntelDriverResource(nodes.Items, wantKind)
	if resource == "" {
		klog.Warningf("[gpu-limit] no intel %s (mode %s) card found in cluster register; falling back to legacy mapping", wantKind, mode)
		return h.getGPUResourceTypeKey(mode), nil
	}

	if len(distinct) > 1 {
		klog.Warningf("[gpu-limit] intel %s cards use multiple drivers %v across the cluster; a single extended resource can't express both, picking deterministically -> %s", wantKind, distinct, resource)
	}

	return resource, nil
}

// selectIntelDriverResource scans node register entries for cards of the given
// kind (igpu/dgpu) and returns the extended resource for the chosen driver plus
// the sorted set of distinct drivers seen (len>1 means a mixed cluster). The
// driver is picked by a fixed priority (xe then i915) so the decision is stable
// across scheduling passes. It returns ("", nil) when no matching card exists.
func selectIntelDriverResource(nodes []corev1.Node, wantKind string) (string, []string) {
	seen := make(map[string]struct{})
	for i := range nodes {
		entries, err := utils.IntelRegisterFromNode(&nodes[i])
		if err != nil {
			klog.Warningf("[gpu-limit] node %s has malformed %s annotation: %v", nodes[i].Name, constants.NodeIntelRegisterKey, err)
			continue
		}
		for _, e := range entries {
			if e.Kind == wantKind {
				seen[e.Driver] = struct{}{}
			}
		}
	}

	if len(seen) == 0 {
		return "", nil
	}

	distinct := make([]string, 0, len(seen))
	// Fixed priority so both the returned resource and the reported set order
	// are deterministic.
	for _, drv := range []string{utils.IntelDriverXe, utils.IntelDriverI915} {
		if _, ok := seen[drv]; ok {
			distinct = append(distinct, drv)
		}
	}

	return intelDriverResource(distinct[0]), distinct
}

// intelDriverResource maps a bound Intel kernel driver to its extended resource.
func intelDriverResource(driver string) string {
	switch driver {
	case utils.IntelDriverI915:
		return constants.IntelIGPU
	case utils.IntelDriverXe:
		return constants.IntelGPU
	default:
		return ""
	}
}

func appendNodeSelectorPatch(patchBytes []byte, tpl *corev1.PodTemplateSpec, nodeName string) ([]byte, error) {
	var patches []map[string]any
	if len(patchBytes) > 0 {
		if err := json.Unmarshal(patchBytes, &patches); err != nil {
			return nil, err
		}
	}
	if len(tpl.Spec.NodeSelector) == 0 {
		patches = append(patches, map[string]any{
			"op":   constants.PatchOpAdd,
			"path": "/spec/template/spec/nodeSelector",
			"value": map[string]string{
				"kubernetes.io/hostname": nodeName,
			},
		})
	} else {
		op := constants.PatchOpAdd
		if _, ok := tpl.Spec.NodeSelector["kubernetes.io/hostname"]; ok {
			op = constants.PatchOpReplace
		}
		patches = append(patches, map[string]any{
			"op":    op,
			"path":  "/spec/template/spec/nodeSelector/kubernetes.io~1hostname",
			"value": nodeName,
		})
	}
	return json.Marshal(patches)
}

func (h *Handler) providerRegistryValidate(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received provider registry validate webhook request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionReqBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionReqBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decode admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.validateProviderRegistry(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}
	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Errorf("Failed to write response validate review[provider registry] in namespace=%s err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done responding to admission[validate provider registry] request with uuid=%s namespace=%s", proxyUUID, requestForNamespace)
}

func (h *Handler) validateProviderRegistry(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission request err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	klog.Infof("Enter validate logic namespace=%s name=%s, kind=%s", req.Namespace, req.Name, req.Kind.Kind)
	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}

	// Decode the Object spec from the request.
	obj := &unstructured.Unstructured{}
	raw := req.Object.Raw
	err := json.Unmarshal(raw, &obj)
	if err != nil {
		klog.Errorf("Failed to unmarshal request object raw to unstructured with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	if obj.Object == nil {
		klog.Errorf("Failed to get object")
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	dataTypeReq, _, _ := unstructured.NestedString(obj.Object, "spec", "dataType")
	groupReq, _, _ := unstructured.NestedString(obj.Object, "spec", "group")
	versionReq, _, _ := unstructured.NestedString(obj.Object, "spec", "version")
	kindReq, _, _ := unstructured.NestedString(obj.Object, "spec", "kind")

	dClient, err := dynamic.NewForConfig(h.kubeConfig)
	if err != nil {
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	prClient := provider.NewRegistryRequest(dClient)
	prs, err := prClient.List(ctx, req.Namespace, metav1.ListOptions{})
	if err != nil {
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	for _, pr := range prs.Items {
		if pr.GetName() == obj.GetName() {
			continue
		}
		if pr.GetDeletionTimestamp() != nil {
			continue
		}
		dataType, _, _ := unstructured.NestedString(pr.Object, "spec", "dataType")
		group, _, _ := unstructured.NestedString(pr.Object, "spec", "group")
		version, _, _ := unstructured.NestedString(pr.Object, "spec", "version")
		kind, _, _ := unstructured.NestedString(pr.Object, "spec", "version")

		if dataType == dataTypeReq && group == groupReq && version == versionReq && kindReq == "provider" && kindReq == kind {
			resp.Allowed = false
			resp.Result = &metav1.Status{Message: fmt.Sprintf("duplicated provider registry with same dataType,group,version, name=%s", pr.GetName())}
			return resp
		}
	}

	return resp
}

func (h *Handler) cronWorkflowInject(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received cron workflow mutating webhook request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionRequestBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		klog.Errorf("Failed to get admission request body")
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionRequestBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decoding admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.cronWorkflowMutate(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}

	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Infof("cron workflow: write response failed namespace=%s, err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done cron workflow injection admission request with uuid=%s, namespace=%s", proxyUUID, requestForNamespace)
}

// argoResourcesValidate validates that certain Argo Workflow resources are only created in
// allowed namespaces
func (h *Handler) argoResourcesValidate(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received argo resources validating webhook request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionReqBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionReqBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decoding admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.validateArgoResources(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}
	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Errorf("Failed to write response for argo resources validating admission in namespace=%s err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done responding to argo resources validating admission with uuid=%s namespace=%s", proxyUUID, requestForNamespace)
}

func (h *Handler) validateArgoResources(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission request err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	klog.Infof("Enter argo resources validate logic namespace=%s name=%s, kind=%s", req.Namespace, req.Name, req.Kind.Kind)

	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}

	// Only validate for these Argo Workflow related kinds
	kinds := map[string]struct{}{
		"CronWorkflow":           {},
		"WorkflowArtifactGCTask": {},
		"WorkflowEventBinding":   {},
		"Workflow":               {},
		"WorkflowTaskResult":     {},
		"WorkflowTaskSet":        {},
		"WorkflowTemplate":       {},
	}
	if _, ok := kinds[req.Kind.Kind]; !ok {
		return resp
	}

	// Only validate on create operations
	if req.Operation != admissionv1.Create {
		return resp
	}

	// Decode the Object spec from the request.
	object := struct {
		metav1.ObjectMeta `json:"metadata,omitempty"`
	}{}
	raw := req.Object.Raw
	err := json.Unmarshal(raw, &object)
	if err != nil {
		klog.Errorf("Failed to unmarshal request object raw with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	appNamespace := req.Namespace
	if !apputils.IsProtectedNamespace(appNamespace) {
		return resp
	}

	resp.Allowed = false
	resp.Result = &metav1.Status{Message: "namespace " + req.Namespace + " is not allowed for " + req.Kind.Kind}
	klog.Errorf("Argo resource validation failed for uid=%s namespace=%s kind=%s", proxyUUID, req.Namespace, req.Kind.Kind)
	return resp
}

func (h *Handler) cronWorkflowMutate(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission request err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}

	var wf wfv1alpha1.CronWorkflow
	err := json.Unmarshal(req.Object.Raw, &wf)
	if err != nil {
		klog.Errorf("Failed to unmarshal request object raw with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		return resp
	}
	for i, t := range wf.Spec.WorkflowSpec.Templates {
		if t.Container == nil || t.Container.Image == "" {
			continue
		}
		ref, err := reference.ParseDockerRef(t.Container.Image)
		if err != nil {
			continue
		}
		// Keep the registry namespace so the scheduled node's containerd can
		// apply that registry's mirrors, credentials, TLS and fallback settings.
		wf.Spec.WorkflowSpec.Templates[i].Container.Image = ref.String()
	}
	original := req.Object.Raw
	current, err := json.Marshal(wf)
	if err != nil {
		klog.Errorf("Failed to marshal cron workflow err=%v", err)
		return resp
	}
	admissionResponse := admission.PatchResponseFromRaw(original, current)
	patchBytes, err := json.Marshal(admissionResponse.Patches)
	if err != nil {
		klog.Errorf("Failed to marshal cron workflow patch bytes err=%v", err)
		return resp
	}
	h.sidecarWebhook.PatchAdmissionResponse(resp, patchBytes)
	return resp
}

func (h *Handler) handleRunAsUser(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received run as user mutate webhook request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionRequestBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		klog.Errorf("Failed to get admission request body")
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionRequestBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decoding admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.handleRunAsUserMutate(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}

	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Infof("handleRunAsUserMutate: write response failed namespace=%s, err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done handleRunAsUserMutate admission request with uuid=%s, namespace=%s", proxyUUID, requestForNamespace)
}

func (h *Handler) handleRunAsUserMutate(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission request err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}
	var pod corev1.Pod
	err := json.Unmarshal(req.Object.Raw, &pod)
	if err != nil {
		klog.Errorf("Failed to unmarshal request object raw with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	curPod, err := h.runAsUserInject(ctx, &pod, req.Namespace)
	if err != nil {
		klog.Infof("run runAsUserInject err=%v", err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	current, err := json.Marshal(curPod)
	if err != nil {
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	admissionResp := admission.PatchResponseFromRaw(req.Object.Raw, current)
	patchBytes, err := json.Marshal(admissionResp.Patches)
	if err != nil {
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	h.sidecarWebhook.PatchAdmissionResponse(resp, patchBytes)
	return resp
}

// runAsUserInject pins a user application's pod to the userspace
// identity and makes sure the directories it mounts are owned by that
// identity.
//
// The decision is made per namespace rather than per workload. Resolving
// the pod's owner chain only ever reached the app's main Deployment or
// StatefulSet -- the two workloads that carry the runasuser label -- so
// a second Deployment, a Job, a CronJob, a DaemonSet or a bare Pod in
// the same application silently ran as root. The namespace, by
// contrast, identifies the application no matter which workload created
// the pod.
//
// Identity and directory preparation are injected together, and never
// separately: a pod whose process dropped to 1000 while its directories
// stayed root:root cannot write anything, so giving up on both at once
// is the only safe way to give up.
//
// A namespace that belongs to no application is not a failure: it is
// most of the cluster, and it skips. An unreadable namespace is, and it
// denies. Resolution reads the API server directly, so a read that fails
// leaves us unable to tell whether this pod needed the identity, and
// admitting it unchanged would start it as root against directories that
// a later pod of the same app will expect to own.
func (h *Handler) runAsUserInject(ctx context.Context, pod *corev1.Pod, namespace string) (*corev1.Pod, error) {
	if pod == nil {
		return pod, nil
	}
	// The user's own space and the system namespaces host platform
	// workloads (bfl and friends) that must not be reshaped.
	if strings.HasPrefix(namespace, constants.OwnerNamespacePrefix+"-") ||
		strings.HasPrefix(namespace, "user-system-") {
		return pod, nil
	}

	_, cfg, _, _, err := h.sidecarWebhook.GetAppConfig(namespace)
	if err != nil {
		if errors.Is(err, api.ErrApplicationManagerNotFound) {
			return pod, nil
		}
		klog.Errorf("runasuser: resolve app config for namespace=%s err=%v", namespace, err)
		return nil, err
	}
	if cfg == nil || !cfg.RunAsUser {
		return pod, nil
	}

	applyUserspaceIdentity(pod)

	if err := h.injectUserspacePrepare(ctx, pod, cfg); err != nil {
		klog.Errorf("runasuser: prepare-userspace inject failed ns=%s app=%s err=%v", namespace, cfg.AppName, err)
		return nil, err
	}
	return pod, nil
}

func (h *Handler) handleCliCredential(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received olares-cli credential mutate webhook request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionRequestBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		klog.Errorf("Failed to get admission request body")
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionRequestBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decoding admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.handleCliCredentialMutate(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}

	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Infof("handleCliCredentialMutate: write response failed namespace=%s, err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done handleCliCredentialMutate admission request with uuid=%s, namespace=%s", proxyUUID, requestForNamespace)
}

func (h *Handler) handleCliCredentialMutate(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission Request, err =", errNilAdmissionRequest)
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}
	var pod corev1.Pod
	err := json.Unmarshal(req.Object.Raw, &pod)
	if err != nil {
		klog.Errorf("Failed to unmarshal request object raw with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	curPod, err := h.cliCredentialInject(&pod, req.Namespace)
	if err != nil {
		klog.Infof("run cliCredentialInject err=%v", err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	current, err := json.Marshal(curPod)
	if err != nil {
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	admissionResp := admission.PatchResponseFromRaw(req.Object.Raw, current)
	patchBytes, err := json.Marshal(admissionResp.Patches)
	if err != nil {
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	h.sidecarWebhook.PatchAdmissionResponse(resp, patchBytes)
	return resp
}

// cliCredentialInject mounts the long-lived Olares credential for apps that
// declared permission.loginOlaresCLI. It is a separate admission path from
// runAsUserInject: an app can ask for the credential without running as
// uid 1000, and the other way around.
func (h *Handler) cliCredentialInject(pod *corev1.Pod, namespace string) (*corev1.Pod, error) {
	if pod == nil {
		return pod, nil
	}
	if strings.HasPrefix(namespace, constants.OwnerNamespacePrefix+"-") ||
		strings.HasPrefix(namespace, "user-system-") {
		return pod, nil
	}

	_, cfg, _, _, err := h.sidecarWebhook.GetAppConfig(namespace)
	if err != nil {
		if errors.Is(err, api.ErrApplicationManagerNotFound) {
			return pod, nil
		}
		klog.Errorf("clicredential: resolve app config for namespace=%s err=%v", namespace, err)
		return nil, err
	}
	if cfg == nil || !cfg.LoginOlaresCLI {
		return pod, nil
	}

	// The Secret is provisioned before the chart is installed or upgraded, so
	// a pod reaching admission for an app that asked for the credential should
	// always find it. Mounting it unconditionally (rather than checking the
	// Secret first) keeps the pod from silently coming up logged out: without
	// the Secret kubelet holds the pod in ContainerCreating, which is visible,
	// instead of starting an app whose login never happened.
	clicredential.Inject(pod)
	return pod, nil
}

// applyUserspaceIdentity pins the pod-level identity to 1000:1000.
//
// Only pod-level fields are written. Container-level securityContext
// wins over them in kubernetes, so the fix-permissions init containers
// that charts declare with runAsUser: 0 keep working untouched, and the
// platform needs no exemption list to keep them running.
func applyUserspaceIdentity(pod *corev1.Pod) {
	uid := constants.UserspaceUID
	gid := constants.UserspaceGID
	if pod.Spec.SecurityContext == nil {
		pod.Spec.SecurityContext = &corev1.PodSecurityContext{}
	}
	sc := pod.Spec.SecurityContext
	sc.RunAsUser = &uid
	// Without this the process keeps the image's gid, so the files it
	// creates land as 1000:<image gid> and stop matching the 1000:1000
	// directories the prepare container just handed it.
	sc.RunAsGroup = &gid
	// FSGroup is deliberately left alone. kubelet does not manage
	// hostPath ownership, so it would not help the directories this is
	// all about, and setting it would make kubelet walk every PVC in the
	// pod on each start -- the whole-tree chown this design removes.
}

func (h *Handler) podArchInject(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received mutating webhook[pod-arch inject] request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionRequestBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionRequestBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decode admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.podArchMutate(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}
	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Errorf("Failed to write response[pod-arch inject] admin review in namespace=%s err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done[pod-arch inject] with uuid=%s in namespace=%s", proxyUUID, requestForNamespace)
}

// podArchMutate injects a kubernetes.io/arch nodeSelector into the pod when its
// owning app's OlaresManifest declares exactly one spec.supportArch. Apps that
// declare zero or multiple architectures are left untouched, as are pods whose
// namespace has no resolvable app config or that already pin an arch selector.
func (h *Handler) podArchMutate(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission request err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}
	var pod corev1.Pod
	if err := json.Unmarshal(req.Object.Raw, &pod); err != nil {
		klog.Errorf("Failed to unmarshal request object raw to pod with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	_, appCfg, _, _, _ := h.sidecarWebhook.GetAppConfig(req.Namespace)
	if appCfg == nil {
		return resp
	}
	// len==0: covers apps installed before the SupportArch field existed, whose
	// ApplicationManager.Spec.Config has no supportArch — leave them
	// unpinned for backward compatibility. len==2: dual-arch (amd64+arm64),
	// no single node arch to select.
	if len(appCfg.SupportArch) == 0 || len(appCfg.SupportArch) == 2 {
		return resp
	}

	arch := appCfg.SupportArch[0]
	if _, ok := pod.Spec.NodeSelector[constants.ArchLabelKey]; ok {
		// Respect an explicit arch nodeSelector already set by the chart.
		return resp
	}
	if pod.Spec.NodeSelector == nil {
		pod.Spec.NodeSelector = make(map[string]string)
	}
	pod.Spec.NodeSelector[constants.ArchLabelKey] = arch

	current, err := json.Marshal(&pod)
	if err != nil {
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	admissionResp := admission.PatchResponseFromRaw(req.Object.Raw, current)
	patchBytes, err := json.Marshal(admissionResp.Patches)
	if err != nil {
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	h.sidecarWebhook.PatchAdmissionResponse(resp, patchBytes)
	klog.Infof("Injected arch nodeSelector=%s for pod uuid=%s namespace=%s", arch, proxyUUID, req.Namespace)
	return resp
}

func (h *Handler) appLabelInject(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received mutating webhook[app-label inject] request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionRequestBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionRequestBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decode admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.appLabelMutate(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}
	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Errorf("Failed to write response[app-label inject] admin review in namespace=%s err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done[app-label inject] with uuid=%s in namespace=%s", proxyUUID, requestForNamespace)
}

func (h *Handler) appLabelMutate(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission Request, err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	klog.Infof("Enter appLabelMutate namespace=%s name=%s kind=%s", req.Namespace, req.Name, req.Kind.Kind)

	object := struct {
		metav1.ObjectMeta `json:"metadata,omitempty"`
	}{}
	raw := req.Object.Raw
	err := json.Unmarshal(raw, &object)
	if err != nil {
		klog.Errorf("Error unmarshalling request with UUID %s in namespace %s, error %v ", proxyUUID, req.Namespace, err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}

	_, appCfg, _, _, _ := h.sidecarWebhook.GetAppConfig(req.Namespace)
	if appCfg == nil {
		klog.Error("get appcfg is empty")
		return resp
	}

	//if isShared {
	//	klog.Infof("Skip app label inject for shared namespace=%s", req.Namespace)
	//	return resp
	//}

	appName := appCfg.AppName
	if len(appName) == 0 {
		return resp
	}

	fixedMAC := false
	if req.Kind.Kind == "Deployment" {
		var d appsv1.Deployment
		if err := json.Unmarshal(req.Object.Raw, &d); err != nil {
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		pod := &corev1.Pod{ObjectMeta: d.Spec.Template.ObjectMeta, Spec: d.Spec.Template.Spec}
		if pod.Labels == nil {
			pod.Labels = map[string]string{}
		}
		pod.Labels[constants.ApplicationNameLabel], pod.Labels[constants.ApplicationOwnerLabel] = appCfg.AppName, appCfg.OwnerName
		enabled, err := h.sidecarWebhook.ShouldInjectMacvlanInit(ctx, pod, req.Namespace)
		if err != nil {
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		fixedMAC = enabled
	}
	patchBytes, err := makePatches(req, appCfg, fixedMAC)
	if err != nil {
		klog.Errorf("make patches err=%v", patchBytes)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	klog.Info("patchBytes:", string(patchBytes))
	h.sidecarWebhook.PatchAdmissionResponse(resp, patchBytes)
	return resp
}

func makePatches(req *admissionv1.AdmissionRequest, appCfg *appcfg.ApplicationConfig, fixedMAC ...bool) ([]byte, error) {
	original := req.Object.Raw
	var patchBytes []byte
	var tpl *corev1.PodTemplateSpec
	var gpuPolicy string
	computeReq, ok := compute.SelectedRequirement(appCfg)
	// Consumer apps get their GPU labels from the gpu-limit webhook.
	requiresGPU := ok && computeReq.Mode != utils.CPUType && !appCfg.HasGPUConsumers()
	if requiresGPU {
		switch p := strings.TrimSpace(appCfg.PodGPUConsumePolicy); p {
		case "all", "single":
			gpuPolicy = p
		case "":
			if computeReq.SupportMultiNodes {
				// Multi-node deployments should let each replica consume one binding.
				gpuPolicy = "single"
			} else if computeReq.SupportMultiCards {
				gpuPolicy = "all"
			}
		}
	}

	switch req.Kind.Kind {
	case "Deployment":
		var deploy *appsv1.Deployment
		if err := json.Unmarshal(req.Object.Raw, &deploy); err != nil {
			klog.Errorf("Error unmarshal request in namespace %s, %v", req.Namespace, err)
			return []byte{}, err
		}
		tpl = &deploy.Spec.Template
		if tpl.ObjectMeta.Labels == nil {
			tpl.ObjectMeta.Labels = make(map[string]string)
		}
		tpl.ObjectMeta.Labels["io.bytetrade.app"] = "true"
		tpl.ObjectMeta.Labels[constants.ApplicationNameLabel] = appCfg.AppName
		tpl.ObjectMeta.Labels[constants.ApplicationOwnerLabel] = appCfg.OwnerName
		tpl.ObjectMeta.Labels[constants.ApplicationRawAppNameLabel] = appCfg.RawAppName
		if gpuPolicy != "" {
			tpl.ObjectMeta.Labels[constants.AppPodGPUConsumePolicy] = gpuPolicy
		}
		if len(fixedMAC) != 0 && fixedMAC[0] {
			if deploy.Spec.Replicas != nil && *deploy.Spec.Replicas > 1 {
				return nil, fmt.Errorf("fixed MAC requires a single-replica Deployment")
			}
			deploy.Spec.Strategy = appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
		}
		current, err := json.Marshal(deploy)
		if err != nil {
			return []byte{}, err
		}
		admissionResponse := admission.PatchResponseFromRaw(original, current)
		patchBytes, err = json.Marshal(admissionResponse.Patches)
		if err != nil {
			return []byte{}, err
		}
	case "StatefulSet":
		var sts *appsv1.StatefulSet
		if err := json.Unmarshal(req.Object.Raw, &sts); err != nil {
			klog.Errorf("Error unmarshaling request in namespace %s, %v", req.Namespace, err)
			return []byte{}, err
		}
		tpl = &sts.Spec.Template
		if tpl.ObjectMeta.Labels == nil {
			tpl.ObjectMeta.Labels = make(map[string]string)
		}
		tpl.ObjectMeta.Labels["io.bytetrade.app"] = "true"
		tpl.ObjectMeta.Labels[constants.ApplicationNameLabel] = appCfg.AppName
		tpl.ObjectMeta.Labels[constants.ApplicationOwnerLabel] = appCfg.OwnerName
		tpl.ObjectMeta.Labels[constants.ApplicationRawAppNameLabel] = appCfg.RawAppName

		if gpuPolicy != "" {
			tpl.ObjectMeta.Labels[constants.AppPodGPUConsumePolicy] = gpuPolicy
		}
		current, err := json.Marshal(sts)
		if err != nil {
			return []byte{}, err
		}
		admissionResponse := admission.PatchResponseFromRaw(original, current)
		patchBytes, err = json.Marshal(admissionResponse.Patches)
		if err != nil {
			return []byte{}, err
		}
	}
	return patchBytes, nil
}

func (h *Handler) userValidate(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received user validate webhook request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionReqBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionReqBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decode admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.validateUser(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}
	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Errorf("Failed to write response validate review[user] in namespace=%s err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done responding to admission[validate user] request with uuid=%s namespace=%s", proxyUUID, requestForNamespace)
}

func (h *Handler) validateUser(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission request err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	klog.Infof("Enter validate user logic namespace=%s name=%s, kind=%s", req.Namespace, req.Name, req.Kind.Kind)
	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}

	// Decode the User spec from the request.
	var user iamv1alpha2.User
	raw := req.Object.Raw
	if req.Operation == admissionv1.Delete {
		raw = req.OldObject.Raw
	}
	err := json.Unmarshal(raw, &user)
	if err != nil {
		klog.Errorf("Failed to unmarshal request object raw to user with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	if req.Operation == admissionv1.Delete {
		if user.Annotations[users.UserAnnotationOwnerRole] == "owner" {
			return rejectUserChange(req, fmt.Sprintf("owner %s cannot be deleted", user.Name))
		}
		if isDirectoryUser(&user) || user.Annotations[users.UserAnnotationSyncToLldapKey] == "true" {
			if !validDirectoryUUID(user.Annotations[users.DirectoryUUIDAnnotation]) {
				return rejectUserChange(req, "directory users require a linked LLDAP UUID before deletion")
			}
			if !slices.Contains(user.Finalizers, users.UserFinalizer) {
				return rejectUserChange(req, "directory users require the app-service finalizer before deletion")
			}
		}
		return resp
	}
	if req.Operation == admissionv1.Update {
		var old iamv1alpha2.User
		if err := json.Unmarshal(req.OldObject.Raw, &old); err != nil {
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		if reason := userUpdateDenial(req.UserInfo.Username, &old, &user); reason != "" {
			return rejectUserChange(req, reason)
		}
		return resp
	}
	if reason := userCreateDenial(req, &user); reason != "" {
		return rejectUserChange(req, reason)
	}

	// Check if user already exists
	existingUsers := &iamv1alpha2.UserList{}
	err = h.ctrlClient.List(ctx, existingUsers)
	if err != nil {
		klog.Errorf("Failed to list existing users: %v", err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	for _, existingUser := range existingUsers.Items {
		if existingUser.Name == user.Name {
			resp.Allowed = false
			resp.Result = &metav1.Status{
				Message: fmt.Sprintf("User with name '%s' already exists", user.Name),
			}
			return resp
		}
	}
	if v, _ := user.Annotations[users.UserAnnotationIsEphemeral]; v == "false" || v == "" {
		return resp
	}
	if v, _ := user.Annotations[users.UserAnnotationSyncedToLldapKeyy]; v == "true" {
		return resp
	}

	if len(user.Spec.InitialPassword) < 8 {
		resp.Allowed = false
		resp.Result = &metav1.Status{
			Message: "invalid initial password lenth must greater than 8 char",
		}
		return resp
	}

	ownerRole := user.Annotations[users.UserAnnotationOwnerRole]

	creator := user.Annotations[users.AnnotationUserCreator]
	isValidCreator := false
	if creator == "cli" {
		isValidCreator = true
	} else {
		for _, existingUser := range existingUsers.Items {
			if existingUser.Name == creator {
				isValidCreator = true
			}
		}
	}

	if !isValidCreator {
		resp.Allowed = false
		resp.Result = &metav1.Status{
			Message: fmt.Sprintf("invalid creator %s", creator),
		}
		return resp
	}

	if ownerRole != "owner" && ownerRole != "admin" && ownerRole != "normal" {
		resp.Allowed = false
		resp.Result = &metav1.Status{
			Message: fmt.Sprintf("invalid owner role: %s", ownerRole),
		}
		return resp
	}

	klog.Infof("User validation passed for user=%s with UID=%s", user.Name, user.UID)
	return resp
}

func isInPrivateNamespace(namespace string) bool {
	return strings.HasPrefix(namespace, "user-space-") || strings.HasPrefix(namespace, "user-system-")
}

func (h *Handler) applicationManagerValidate(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received user validate webhook request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionReqBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionReqBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decode admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.validateApplicationManager(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}
	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Errorf("Failed to write response validate review[user] in namespace=%s err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done responding to admission[validate user] request with uuid=%s namespace=%s", proxyUUID, requestForNamespace)
}

func (h *Handler) validateApplicationManager(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission request err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	klog.Infof("Enter validate application manager logic namespace=%s name=%s, kind=%s", req.Namespace, req.Name, req.Kind.Kind)
	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}

	// Decode the User spec from the request.
	var am v1alpha1.ApplicationManager
	raw := req.OldObject.Raw
	err := json.Unmarshal(raw, &am)
	if err != nil {
		klog.Errorf("Failed to unmarshal request object raw to application manager with uuid=%s namespace=%s", proxyUUID, req.Namespace)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	if domain.DefaultTable.IsOperating(am.Status.State) {
		resp.Allowed = false
		return h.sidecarWebhook.AdmissionError(req.UID, errors.New("ing state application manager can not be delete"))
	}

	klog.Infof("User validation passed for application manager=%s with UID=%s", am.Name, am.UID)
	return resp
}

// macvlanInitInject is the HTTP entrypoint for the macvlan-init mutating webhook.
// It deserializes the AdmissionReview, runs macvlanInitMutate and writes the response.
func (h *Handler) macvlanInitInject(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received mutating webhook[macvlan-init inject] request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionRequestBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionRequestBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decode admission request body err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.macvlanInitMutate(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind

	requestForNamespace := "unknown"
	if admissionReq.Request != nil {
		requestForNamespace = admissionReq.Request.Namespace
	}
	err := resp.WriteAsJson(&admissionResp)
	if err != nil {
		klog.Errorf("Failed to write response[macvlan-init inject] admin review in namespace=%s err=%v", requestForNamespace, err)
		return
	}
	klog.Infof("Done[macvlan-init inject] with uuid=%s in namespace=%s", proxyUUID, requestForNamespace)
}

// macvlanAnnotationValidate is the validating entrypoint for direct
// underlay-macvlan annotations. It is invoked only when the admission
// configuration's CEL match condition sees the underlay selection.
func (h *Handler) macvlanAnnotationValidate(req *restful.Request, resp *restful.Response) {
	klog.Infof("Received validating webhook[macvlan annotation] request: Method=%v, URL=%v", req.Request.Method, req.Request.URL)
	admissionRequestBody, ok := h.sidecarWebhook.GetAdmissionRequestBody(req, resp)
	if !ok {
		return
	}
	var admissionReq, admissionResp admissionv1.AdmissionReview
	proxyUUID := uuid.New()
	if _, _, err := webhook.Deserializer.Decode(admissionRequestBody, nil, &admissionReq); err != nil {
		klog.Errorf("Failed to decode macvlan annotation admission request err=%v", err)
		admissionResp.Response = h.sidecarWebhook.AdmissionError("", err)
	} else {
		admissionResp.Response = h.macvlanAnnotationValidateMutate(req.Request.Context(), admissionReq.Request, proxyUUID)
	}
	admissionResp.TypeMeta = admissionReq.TypeMeta
	admissionResp.Kind = admissionReq.Kind
	if err := resp.WriteAsJson(&admissionResp); err != nil {
		klog.Errorf("Failed to write macvlan annotation admission response err=%v", err)
	}
}

func (h *Handler) macvlanAnnotationValidateMutate(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	var pod corev1.Pod
	if err := json.Unmarshal(req.Object.Raw, &pod); err != nil {
		klog.Errorf("Failed to unmarshal macvlan annotation pod uuid=%s err=%v", proxyUUID, err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	pod.Namespace = req.Namespace
	allowed := &admissionv1.AdmissionResponse{Allowed: true, UID: req.UID}
	if req.Operation == admissionv1.Update && len(req.OldObject.Raw) > 0 {
		var oldPod corev1.Pod
		if err := json.Unmarshal(req.OldObject.Raw, &oldPod); err != nil {
			klog.Errorf("Failed to unmarshal previous macvlan annotation pod uuid=%s err=%v", proxyUUID, err)
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		if !webhook.MacvlanSelectionAnnotationsChanged(&oldPod, &pod) {
			return allowed
		}
	}
	dryRun := req.DryRun != nil && *req.DryRun
	if err := h.sidecarWebhook.ValidateMacvlanAnnotation(ctx, &pod, req.Namespace, dryRun); err != nil {
		klog.Errorf("Rejected macvlan network selection pod=%s/%s uuid=%s err=%v", req.Namespace, pod.Name, proxyUUID, err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	return allowed
}

// macvlanInitMutate is the core mutation logic for the macvlan-init webhook.
// Pods whose Application enabled the Overlay Gateway get the platform network
// selection and init containers; every other pod that declares a network
// selection of its own has it removed but is still admitted.
func (h *Handler) macvlanInitMutate(ctx context.Context, req *admissionv1.AdmissionRequest, proxyUUID uuid.UUID) *admissionv1.AdmissionResponse {
	if req == nil {
		klog.Error("Failed to get admission request err=admission request is nil")
		return h.sidecarWebhook.AdmissionError("", errNilAdmissionRequest)
	}
	resp := &admissionv1.AdmissionResponse{
		Allowed: true,
		UID:     req.UID,
	}

	var pod corev1.Pod
	if err := json.Unmarshal(req.Object.Raw, &pod); err != nil {
		klog.Errorf("Failed to unmarshal request object raw to pod with uuid=%s namespace=%s err=%v", proxyUUID, req.Namespace, err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}

	ns := req.Namespace
	dryRun := req.DryRun != nil && *req.DryRun
	appName := pod.Labels[constants.ApplicationNameLabel]

	// Authorization is decided by the application's Overlay Gateway switch
	// alone; the label and any chart-authored annotation only decide whether
	// this handler is reached.
	shouldInject, err := h.sidecarWebhook.ShouldInjectMacvlanInit(ctx, &pod, ns)
	if err != nil {
		klog.Errorf("Failed to evaluate macvlan-init injection for pod=%s/%s err=%v", req.Namespace, pod.Name, err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	if !shouldInject {
		if !webhook.HasMacvlanSelectionAnnotations(&pod) {
			return resp
		}
		patchBytes, removed, err := h.sidecarWebhook.StripMacvlanAnnotations(req, &pod)
		if err != nil {
			klog.Errorf("Failed to strip macvlan network selection from pod=%s/%s err=%v", req.Namespace, pod.Name, err)
			return h.sidecarWebhook.AdmissionError(req.UID, err)
		}
		if len(patchBytes) > 0 {
			h.sidecarWebhook.PatchAdmissionResponse(resp, patchBytes)
		}
		klog.Warningf("macvlan-init: stripped network selection %v from pod=%s/%s app=%q uuid=%s (Overlay Gateway not enabled)", removed, req.Namespace, pod.Name, appName, proxyUUID)
		reason, message := webhook.EventReasonOverlayGatewayDisabled,
			fmt.Sprintf("Application %q declares a LAN network attachment, but Overlay Gateway is not enabled for it; the attachment was removed. Enable Overlay Gateway in the application settings to allow it.", appName)
		if len(removed) == 1 && removed[0] == "v1.multus-cni.io/default-network" {
			reason, message = webhook.EventReasonDefaultNetworkNotAllowed,
				fmt.Sprintf("Application %q tried to replace the pod default network; the override was removed.", appName)
		}
		h.sidecarWebhook.RecordMacvlanEvent(ctx, &pod, ns, reason, message, dryRun)
		return resp
	}

	previousSelection := pod.Annotations["k8s.v1.cni.cncf.io/networks"]
	_, hadDefaultNetwork := pod.Annotations["v1.multus-cni.io/default-network"]
	patchBytes, err := h.sidecarWebhook.CreateMacvlanInitPatchWithContext(ctx, req, &pod)
	if err != nil {
		klog.Errorf("Failed to create macvlan-init patch for pod=%s/%s err=%v", req.Namespace, pod.Name, err)
		return h.sidecarWebhook.AdmissionError(req.UID, err)
	}
	if len(patchBytes) > 0 {
		h.sidecarWebhook.PatchAdmissionResponse(resp, patchBytes)
	}
	if hadDefaultNetwork {
		klog.Warningf("macvlan-init: removed default network override from pod=%s/%s app=%q uuid=%s", req.Namespace, pod.Name, appName, proxyUUID)
		h.sidecarWebhook.RecordMacvlanEvent(ctx, &pod, ns, webhook.EventReasonDefaultNetworkNotAllowed,
			fmt.Sprintf("Application %q tried to replace the pod default network; the override was removed.", appName), dryRun)
	}
	if previousSelection != "" && previousSelection != pod.Annotations["k8s.v1.cni.cncf.io/networks"] {
		klog.Warningf("macvlan-init: rebuilt chart-authored network selection for pod=%s/%s app=%q uuid=%s", req.Namespace, pod.Name, appName, proxyUUID)
		h.sidecarWebhook.RecordMacvlanEvent(ctx, &pod, ns, webhook.EventReasonOverlayNetworkRebuilt,
			fmt.Sprintf("Application %q wrote its own LAN network selection; it was replaced by the platform-managed selection.", appName), dryRun)
	}
	klog.Infof("macvlan-init: injected init container for pod=%s/%s uuid=%s", req.Namespace, pod.Name, proxyUUID)
	return resp
}
