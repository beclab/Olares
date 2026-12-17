package webhook

import (
	"context"
	"os"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func (wh *Webhook) AccessValidator() *admission.Webhook {
	return wh.accessValidator(func(ctx context.Context, r access.Registry, req admission.Request) (access.Authority, error) {
		return r.Admission(ctx, types.UID(os.Getenv("TRAFFIC_GUARD_UID")), req.AdmissionRequest)
	})
}

func (wh *Webhook) accessValidator(load func(context.Context, access.Registry, admission.Request) (access.Authority, error)) *admission.Webhook {
	return &admission.Webhook{Handler: admission.HandlerFunc(func(ctx context.Context, req admission.Request) admission.Response {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		denied := admission.Denied("access registration or authorization is invalid")
		if req.UID == "" || wh == nil || wh.kubeClient == nil || wh.allocationClient == nil {
			return denied
		}
		r := access.Registry{Client: wh.kubeClient, Dynamic: wh.allocationClient}
		authority, err := load(ctx, r, req)
		if err != nil {
			return denied
		}
		if !authority.Admit(ctx, r, req.AdmissionRequest, time.Now()) {
			return denied
		}
		return admission.Allowed("")
	})}
}
