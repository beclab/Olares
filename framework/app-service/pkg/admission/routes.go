package admission

import (
	restfulspec "github.com/emicklei/go-restful-openapi/v2"
	"github.com/emicklei/go-restful/v3"
	"net/http"
)

var MODULE_TAGS = []string{"app-admission"}

func Routes(handler *Handler) *restful.Container {
	c := restful.NewContainer()
	ws := new(restful.WebService)
	ws.Path("/app-service/v1").Produces(restful.MIME_JSON)
	validator := handler.sidecarWebhook.AccessValidator()
	ws.Route(ws.POST("/access/validate").To(func(req *restful.Request, resp *restful.Response) {
		validator.ServeHTTP(resp.ResponseWriter, req.Request)
	}).Consumes(restful.MIME_JSON))
	ws.Route(ws.POST("/sandbox/inject").
		To(handler.sandboxInject).
		Doc("mutating webhook for sandbox sidecar injection ").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "Success to inject", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/appns/validate").
		To(handler.appNamespaceValidate).
		Doc("validating webhook for validate app install namespace").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "App namespace validated success", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/tls-replica-mount/validate").
		To(handler.tlsReplicaMountValidate).
		Doc("validating webhook denying cross-tenant tls-replica private-key bypass mounts").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "Pod tls-replica mount validated success", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/runasuser/inject").
		To(handler.handleRunAsUser).
		Doc("mutating webhook for inject runasuser 1000 for third party app's pod").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "inject runasuser success", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/clicredential/inject").
		To(handler.handleCliCredential).
		Doc("mutating webhook for mounting the olares-cli credential into an app pod").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "inject olares-cli credential success", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/workflow/inject").
		To(handler.cronWorkflowInject).
		Doc("mutating webhook for cron workflow").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "cron workflow inject success", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/workflow/validate").
		To(handler.argoResourcesValidate).
		Doc("validating webhook for argo workflow resources namespace").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "argo workflow resources validate success", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/gpulimit/inject").
		To(handler.gpuLimitInject).
		Doc("add resources limits for deployment/statefulset").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "add limit success", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/app-label/inject").
		To(handler.appLabelInject).
		Doc("add resources limits for deployment/statefulset").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "add limit success", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/macvlan-init/inject").
		To(handler.macvlanInitInject).
		Doc("mutating webhook to inject macvlan reply-via-eth0 init container").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "Success to inject", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/macvlan-init/validate").
		To(handler.macvlanAnnotationValidate).
		Doc("validating webhook to prevent direct underlay macvlan annotations").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "Success to validate", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/podarch/inject").
		To(handler.podArchInject).
		Doc("mutating webhook to inject kubernetes.io/arch nodeSelector for single-arch apps").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "Success to inject", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/provider-registry/validate").
		To(handler.providerRegistryValidate).
		Doc("validating webhook for validate app install namespace").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "provider registry validated success", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/user/validate").
		To(handler.userValidate).
		Doc("validating webhook for validate user creation").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "user validated success", nil)).
		Consumes(restful.MIME_JSON)

	ws.Route(ws.POST("/applicationmanager/validate").
		To(handler.applicationManagerValidate).
		Doc("validating webhook for validate user creation").
		Metadata(restfulspec.KeyOpenAPITags, MODULE_TAGS).
		Returns(http.StatusOK, "user validated success", nil)).
		Consumes(restful.MIME_JSON)
	c.Add(ws)
	return c
}
