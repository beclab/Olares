package apiserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"

	restfulspec "github.com/emicklei/go-restful-openapi/v2"
	"github.com/emicklei/go-restful/v3"
	"github.com/go-openapi/spec"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var apiHandler *Handler

// APIServer represents an API server for system.
type APIServer struct {
	Server *http.Server

	// RESTful Server
	container *restful.Container

	serverCtx context.Context
}

// New returns an APIServer.
func New(ctx context.Context) (*APIServer, error) {
	server := &http.Server{
		Addr: constants.APIServerListenAddress,
	}

	return &APIServer{
		Server:    server,
		container: newRESTContainer(),
		serverCtx: ctx,
	}, nil
}

// PrepareRun do prepares for API server.
func (s *APIServer) PrepareRun(ksHost string, kubeConfig *rest.Config, client client.Client, stopCh <-chan struct{}) (err error) {
	// use the server context for goroutine in background
	apiHandlerBuilder := &handlerBuilder{}
	apiHandlerBuilder.WithContext(s.serverCtx).
		WithKubesphereConfig(ksHost).
		WithKubernetesConfig(kubeConfig).
		WithCtrlClient(client).
		WithAppInformer()
	apiHandler, err = apiHandlerBuilder.Build()
	if err != nil {
		return err
	}
	go apiHandler.opController.run()

	err = apiHandler.Run(stopCh)
	if err != nil {
		return err
	}
	return s.configureHandlers(apiHandler)
}

func newRESTContainer() *restful.Container {
	container := restful.NewContainer()
	container.Filter(logRequestAndResponse)
	container.Router(restful.CurlyRouter{})
	container.RecoverHandler(func(panicReason interface{}, httpWriter http.ResponseWriter) {
		logStackOnRecover(panicReason, httpWriter)
	})
	return container
}

func (s *APIServer) configureHandlers(handler *Handler) error {
	if err := addServiceToContainer(s.container, handler); err != nil {
		return err
	}

	s.installAPIDocs()

	s.Server.Handler = s.container

	return nil
}

// Run serves the application API independently of admission.
func (s *APIServer) Run() error {
	go func() {
		<-s.serverCtx.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = s.Server.Shutdown(ctx)
	}()
	err := s.Server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *APIServer) installAPIDocs() {
	config := restfulspec.Config{
		WebServices:                   s.container.RegisteredWebServices(), // you control what services are visible
		APIPath:                       "/app-service/v1/apidocs.json",
		PostBuildSwaggerObjectHandler: enrichSwaggerObject}
	s.container.Add(restfulspec.NewOpenAPIService(config))
}

func enrichSwaggerObject(swo *spec.Swagger) {
	swo.Info = &spec.Info{
		InfoProps: spec.InfoProps{
			Title:       "app-service",
			Description: "application service, running in background",
			Contact: &spec.ContactInfo{
				ContactInfoProps: spec.ContactInfoProps{
					Name:  "bytetrade",
					Email: "dev@bytetrade.io",
					URL:   "http://bytetrade.io",
				},
			},
			License: &spec.License{
				LicenseProps: spec.LicenseProps{
					Name: "Apache License 2.0",
					URL:  "http://www.apache.org/licenses/LICENSE-2.0",
				},
			},
			Version: "0.1.0",
		},
	}
	swo.Tags = []spec.Tag{{TagProps: spec.TagProps{
		Name:        "app-service",
		Description: "Web 3 OS app-service"}}}
}
