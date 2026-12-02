package admission

import (
	"github.com/beclab/Olares/framework/app-service/pkg/webhook"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Handler owns only the clients required by admission, without API queues or controllers.
type Handler struct {
	sidecarWebhook *webhook.Webhook
	ctrlClient     client.Client
	kubeConfig     *rest.Config
}

func NewHandler(config *rest.Config, c client.Client) (*Handler, error) {
	wh, err := webhook.New(config)
	if err != nil {
		return nil, err
	}
	return &Handler{sidecarWebhook: wh, ctrlClient: c, kubeConfig: config}, nil
}
