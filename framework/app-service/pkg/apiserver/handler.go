package apiserver

import (
	"context"
	"fmt"
	"time"

	computevalidation "github.com/beclab/Olares/framework/app-service/pkg/compute/validation"
	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/users"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace/v1"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	"github.com/beclab/Olares/framework/app-service/pkg/webhook"
	"github.com/beclab/api/pkg/generated/clientset/versioned"
	"github.com/beclab/api/pkg/generated/informers/externalversions"
	lister_v1alpha1 "github.com/beclab/api/pkg/generated/listers/app.bytetrade.io/v1alpha1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type directoryUserClient interface {
	Create(context.Context, users.DirectoryCreateRequest) (users.DirectoryUser, error)
	Get(context.Context, string) (users.DirectoryUser, error)
	Delete(context.Context, string, string) error
}

// Handler include several fields that used for managing interactions with associated services.
type Handler struct {
	runningPodReader   client.Reader
	admissionSample    func(context.Context) context.Context
	kubeHost           string
	serviceCtx         context.Context
	userspaceManager   *userspace.Manager
	kubeConfig         *rest.Config // helm's kubeConfig. TODO: insecure
	sidecarWebhook     *webhook.Webhook
	ctrlClient         client.Client
	userDirectory      directoryUserClient
	kubeClient         kubernetes.Interface
	informer           externalversions.SharedInformerFactory
	appLister          lister_v1alpha1.ApplicationLister
	appmgrLister       lister_v1alpha1.ApplicationManagerLister
	appSynced          cache.InformerSynced
	appmgrSynced       cache.InformerSynced
	opController       *OpController
	preflightCollector preflightSnapshotCollector
	preflightIsAdmin   func(context.Context, string) (bool, error)
}

type handlerBuilder struct {
	ctx        context.Context
	ksHost     string
	kubeConfig *rest.Config
	ctrlClient client.Client
	informer   externalversions.SharedInformerFactory
	err        error
}

func (b *handlerBuilder) WithKubesphereConfig(ksHost string) *handlerBuilder {
	b.ksHost = ksHost
	return b
}

func (b *handlerBuilder) WithContext(ctx context.Context) *handlerBuilder {
	b.ctx = ctx
	return b
}

func (b *handlerBuilder) WithKubernetesConfig(config *rest.Config) *handlerBuilder {
	b.kubeConfig = config
	return b
}

func (b *handlerBuilder) WithCtrlClient(client client.Client) *handlerBuilder {
	b.ctrlClient = client
	return b
}

func (b *handlerBuilder) WithAppInformer() *handlerBuilder {
	if b.err != nil {
		return b
	}
	appClient, err := versioned.NewForConfig(b.kubeConfig)
	if err != nil {
		b.err = fmt.Errorf("create app clientset for informer: %w", err)
		return b
	}

	b.informer = externalversions.NewSharedInformerFactory(appClient, 10*time.Minute)
	return b
}

func (b *handlerBuilder) Build() (*Handler, error) {
	if b.err != nil {
		return nil, b.err
	}
	wh, err := webhook.New(b.kubeConfig)
	if err != nil {
		return nil, err
	}
	kubeClient, err := kubernetes.NewForConfig(b.kubeConfig)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes client: %w", err)
	}
	// Upgrade admission credits memory only for Pods that the API still reports as running.
	runningPodReader, err := client.New(b.kubeConfig, client.Options{Scheme: b.ctrlClient.Scheme(), Mapper: b.ctrlClient.RESTMapper()})
	if err != nil {
		return nil, err
	}
	return &Handler{
		runningPodReader:   runningPodReader,
		admissionSample:    apputils.NewAdmissionSampler(b.kubeConfig),
		kubeHost:           b.ksHost,
		serviceCtx:         b.ctx,
		kubeConfig:         b.kubeConfig,
		userspaceManager:   userspace.NewManager(b.ctx),
		sidecarWebhook:     wh,
		ctrlClient:         b.ctrlClient,
		userDirectory:      users.NewDirectoryClient(b.kubeConfig),
		kubeClient:         kubeClient,
		informer:           b.informer,
		appLister:          b.informer.App().V1alpha1().Applications().Lister(),
		appmgrLister:       b.informer.App().V1alpha1().ApplicationManagers().Lister(),
		appSynced:          b.informer.App().V1alpha1().Applications().Informer().HasSynced,
		appmgrSynced:       b.informer.App().V1alpha1().ApplicationManagers().Informer().HasSynced,
		opController:       NewQueue(b.ctx),
		preflightCollector: computevalidation.NewPreflightSnapshotCollector(b.ctrlClient),
		preflightIsAdmin: func(ctx context.Context, user string) (bool, error) {
			return kubesphere.IsAdmin(ctx, b.kubeConfig, user)
		},
	}, nil

}

func (h *Handler) Run(stopCh <-chan struct{}) error {
	h.informer.Start(stopCh)
	if !cache.WaitForCacheSync(stopCh, h.appSynced, h.appmgrSynced) {
		return fmt.Errorf("failed to wait for application caches to sync")
	}
	return nil
}

func (h *Handler) GetServerServiceAccountToken() string {
	return h.kubeConfig.BearerToken
}

func (h *Handler) GetUserServiceAccountToken(ctx context.Context, user string) (string, error) {
	kubeClient, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		klog.Errorf("Failed to create kube client: %v", err)
		return "", err
	}
	return utils.GetUserServiceAccountToken(ctx, kubeClient, user)
}
