package apiserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"

	restfulspec "github.com/emicklei/go-restful-openapi/v2"
	"github.com/emicklei/go-restful/v3"
	"github.com/go-openapi/spec"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	defaultCertPath = "/etc/certs/server.crt"
	defaultKeyPath  = "/etc/certs/server.key"
	tlsCertEnv      = "WEBHOOK_TLS_CERT"
	tlsKeyEnv       = "WEBHOOK_TLS_KEY"
)

var apiHandler *Handler

// APIServer represents an API server for system.
type APIServer struct {
	Server    *http.Server
	SSLServer *http.Server

	// RESTful Server
	container *restful.Container

	serverCtx context.Context
}

// New returns an APIServer.
func New(ctx context.Context) (*APIServer, error) {
	server := &http.Server{
		Addr: constants.APIServerListenAddress,
	}
	sslServer := &http.Server{
		Addr: constants.WebhookServerListenAddress,
	}

	return &APIServer{
		Server:    server,
		SSLServer: sslServer,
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
	webhooks := newRESTContainer()
	webhooks.Filter(handler.createClientSet)
	webhooks.Filter(handler.authenticate)
	service := newWebService()
	registerAdmissionWebhookRoutes(service, handler)
	webhooks.Add(service)

	// The TLS listener bypasses Linkerd. Route only admission requests to it.
	tlsMux := http.NewServeMux()
	tlsMux.HandleFunc("POST "+access.CatalogWebhookPath, access.CatalogAdmissionHandler)
	for _, route := range service.Routes() {
		tlsMux.Handle(route.Method+" "+route.Path, webhooks)
	}
	s.SSLServer.Handler = tlsMux

	return nil
}

// Run starts the webhook TLS listener first, signals webhookReady, then serves the API.
func (s *APIServer) Run(webhookReady chan<- struct{}) error {
	shutdownCtx, cancel := context.WithTimeout(s.serverCtx, 2*time.Minute)
	defer cancel()

	go func() {
		<-s.serverCtx.Done()
		_ = s.Server.Shutdown(shutdownCtx)
		_ = s.SSLServer.Shutdown(shutdownCtx)
		ctrl.Log.Info("Shutdown apiserver for app-service")
	}()

	tlsCert, tlsKey := defaultCertPath, defaultKeyPath
	if os.Getenv(tlsCertEnv) != "" && os.Getenv(tlsKeyEnv) != "" {
		tlsCert, tlsKey = os.Getenv(tlsCertEnv), os.Getenv(tlsKeyEnv)
	}

	ln, err := net.Listen("tcp", constants.WebhookServerListenAddress)
	if err != nil {
		return err
	}
	ctrl.Log.Info("Starting webhook server for app-service", "listen", constants.WebhookServerListenAddress)

	go func() {
		if err := s.SSLServer.ServeTLS(ln, tlsCert, tlsKey); err != nil && !errors.Is(err, http.ErrServerClosed) {
			ctrl.Log.Error(err, "Failed to start webhook server for app-service")
		}
	}()
	time.Sleep(time.Second)
	if webhookReady != nil {
		close(webhookReady)
	}

	ctrl.Log.Info("Starting server for app-service", "listen", constants.APIServerListenAddress)

	return s.Server.ListenAndServe()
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
