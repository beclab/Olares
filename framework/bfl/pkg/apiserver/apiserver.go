package apiserver

import (
	"context"
	"net/http"

	"bytetrade.io/web3os/bfl/internal/log"
	"bytetrade.io/web3os/bfl/pkg/api/response"
	backendv1 "bytetrade.io/web3os/bfl/pkg/apis/backend/v1"

	iamV1alpha1 "bytetrade.io/web3os/bfl/pkg/apis/iam/v1alpha1"
	monitov1alpha1 "bytetrade.io/web3os/bfl/pkg/apis/monitor/v1alpha1"
	settingsV1alpha1 "bytetrade.io/web3os/bfl/pkg/apis/settings/v1alpha1"
	"bytetrade.io/web3os/bfl/pkg/apiserver/runtime"
	v1alpha1client "bytetrade.io/web3os/bfl/pkg/client/clientset/v1alpha1"
	"bytetrade.io/web3os/bfl/pkg/constants"

	"github.com/emicklei/go-restful/v3"
	"github.com/pkg/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	urlruntime "k8s.io/apimachinery/pkg/util/runtime"
)

type APIServer struct {
	Server *http.Server

	container *restful.Container

	kubeClient v1alpha1client.ClientInterface
}

func New() (*APIServer, error) {
	s := &APIServer{}

	// new kubeclient
	client, err := runtime.NewKubeClientInCluster()
	if err != nil {
		return nil, errors.Errorf("new kubeclient in cluster err: %v", err)
	}
	s.kubeClient = client

	// jwt key
	if err := s.initFetchKsJwtKey(); err != nil {
		return nil, err
	}

	server := &http.Server{
		Addr: constants.APIServerListenAddress,
	}

	s.Server = server
	return s, nil
}

func (s *APIServer) initFetchKsJwtKey() error {
	secret, err := s.kubeClient.Kubernetes().CoreV1().Secrets("os-platform").Get(context.TODO(), "lldap-credentials", metav1.GetOptions{})
	if err != nil {
		return err
	}
	jwtSecretKey := secret.Data["lldap-jwt-secret"]
	if len(jwtSecretKey) == 0 {
		return errors.New("missing activation token signing key")
	}
	constants.KubeSphereJwtKey = jwtSecretKey
	return nil
}

func (s *APIServer) PrepareRun() error {
	s.container = restful.NewContainer()
	s.container.Filter(logRequestAndResponse)
	s.container.Filter(cors)
	s.container.RecoverHandler(logStackOnRecover)
	s.container.Filter(func(req *restful.Request, resp *restful.Response, chain *restful.FilterChain) {
		defer func() {
			if e := recover(); e != nil {
				response.HandleInternalError(resp, errors.Errorf("server internal error: %v", e))
			}
		}()

		chain.ProcessFilter(req, resp)
	})
	s.container.Filter(crossSite)
	s.container.Filter(s.authenticate)

	s.container.Router(restful.CurlyRouter{})

	s.installModuleAPI()

	var modulePaths []string
	for _, ws := range s.container.RegisteredWebServices() {
		modulePaths = append(modulePaths, ws.RootPath())
	}
	log.Infow("registered module", "paths", modulePaths)

	s.Server.Handler = s.container

	return nil
}

func (s *APIServer) Run() error {
	err := s.Server.ListenAndServe()
	if err != nil {
		return errors.Errorf("listen and serve err: %v", err)
	}
	return nil
}

func (s *APIServer) installModuleAPI() {
	urlruntime.Must(iamV1alpha1.AddToContainer(s.container))
	urlruntime.Must(backendv1.AddContainer(s.container))
	urlruntime.Must(settingsV1alpha1.AddContainer(s.container))
	urlruntime.Must(monitov1alpha1.AddContainer(s.container))
}
