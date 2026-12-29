package admission

import (
	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/webhook"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"os"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Handler owns only the clients required by admission, without API queues or controllers.
type Handler struct {
	access         access.Registry
	mode           string
	sidecarWebhook *webhook.Webhook
	ctrlClient     client.Client
	kubeConfig     *rest.Config
}

func NewHandler(config *rest.Config, c client.Client) (*Handler, error) {
	wh, err := webhook.New(config)
	if err != nil {
		return nil, err
	}
	h := &Handler{sidecarWebhook: wh, ctrlClient: c, kubeConfig: config, mode: os.Getenv("TRAFFIC_ACCESS_MODE")}
	if h.mode != "" {
		if h.access.Client, err = kubernetes.NewForConfig(config); err != nil {
			return nil, err
		}
		if h.access.Dynamic, err = dynamic.NewForConfig(config); err != nil {
			return nil, err
		}
	}
	return h, nil
}
