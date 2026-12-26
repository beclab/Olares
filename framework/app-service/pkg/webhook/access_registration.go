package webhook

import (
	"github.com/beclab/Olares/framework/app-service/pkg/access"
	reg "k8s.io/api/admissionregistration/v1"
)

func AccessRegistration(ca []byte, fences map[string]access.Fence) (*reg.ValidatingWebhookConfiguration, error) {
	return access.AccessRegistration(ca, fences)
}
