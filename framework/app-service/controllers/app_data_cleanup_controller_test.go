package controllers

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

type unnamedConfigMapReconciler struct {
	client.Client
}

func (r *unnamedConfigMapReconciler) Reconcile(context.Context, ctrl.Request) (ctrl.Result, error) {
	return ctrl.Result{}, nil
}

func (r *unnamedConfigMapReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).For(&corev1.ConfigMap{}).Complete(r)
}

var _ = Describe("AppDataCleanup controller registration", func() {
	It("registers beside an earlier unnamed ConfigMap controller", func() {
		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme:                 scheme.Scheme,
			Metrics:                metricsserver.Options{BindAddress: "0"},
			HealthProbeBindAddress: "0",
		})
		Expect(err).NotTo(HaveOccurred())

		Expect((&unnamedConfigMapReconciler{Client: mgr.GetClient()}).SetupWithManager(mgr)).To(Succeed())
		Expect((&AppDataCleanupReconciler{Client: mgr.GetClient()}).SetupWithManager(mgr)).To(Succeed())
	})
})
