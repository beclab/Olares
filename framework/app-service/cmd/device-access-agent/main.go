package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess"
	deviceaccessticket "github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/ticket"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	versioned "github.com/beclab/api/pkg/generated/clientset/versioned"
	informers "github.com/beclab/api/pkg/generated/informers/externalversions"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
)

func main() {
	klog.InitFlags(nil)
	flag.Parse()
	if err := run(); err != nil {
		klog.Fatalf("device access agent failed: %v", err)
	}
}

func run() error {
	nodeName := os.Getenv("NODE_NAME")
	if nodeName == "" {
		return fmt.Errorf("NODE_NAME is required")
	}
	config, err := rest.InClusterConfig()
	if err != nil {
		return fmt.Errorf("load Kubernetes config: %w", err)
	}
	kubeClient, err := kubernetes.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("create Kubernetes client: %w", err)
	}
	apiClient, err := versioned.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("create Olares API client: %w", err)
	}
	store := deviceaccess.NewGrantStore()
	selector := labels.SelectorFromSet(labels.Set{
		deviceaccess.NodeLabel: deviceaccess.SafeLabelValue(nodeName),
	}).String()
	factory := informers.NewSharedInformerFactoryWithOptions(apiClient, 0, informers.WithTweakListOptions(func(options *metav1.ListOptions) {
		options.LabelSelector = selector
		options.FieldSelector = fields.Everything().String()
	}))
	informer := factory.App().V1alpha1().DeviceAccessGrants().Informer()
	_, err = informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(object any) { upsertGrant(store, nodeName, object) },
		UpdateFunc: func(_, current any) { upsertGrant(store, nodeName, current) },
		DeleteFunc: func(object any) { deleteGrant(store, object) },
	})
	if err != nil {
		return fmt.Errorf("register grant informer handler: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	factory.Start(ctx.Done())
	if !cache.WaitForCacheSync(ctx.Done(), informer.HasSynced) {
		return fmt.Errorf("device access grant informer failed to sync")
	}

	server, err := deviceaccess.NewAgentServerWithSessions(deviceaccess.AgentServerConfig{
		NodeName:       nodeName,
		SocketPath:     envOrDefault("DEVICE_ACCESS_AGENT_SOCKET", "/run/olares-device-access/agent.sock"),
		PrivateKeyPath: envOrDefault("DEVICE_ACCESS_PRIVATE_KEY", "/var/lib/olares-device-access/ticket-signing.key"),
		PublicKeyPath:  envOrDefault("DEVICE_ACCESS_PUBLIC_KEY", "/run/olares-device-access/ticket-signing.pub"),
		TicketTTL:      durationOrDefault("DEVICE_ACCESS_TICKET_TTL", deviceaccessticket.DefaultTicketTTL),
		RenewBefore:    durationOrDefault("DEVICE_ACCESS_TICKET_RENEW_BEFORE", deviceaccessticket.DefaultTicketRenewBefore),
		SocketGroup:    ptr.To(deviceaccess.AgentClientGID),
	}, &deviceaccess.KubernetesIdentityReviewer{Client: kubeClient, NodeName: nodeName}, store, &deviceaccess.KubernetesSessionEventWriter{Client: apiClient.AppV1alpha1()})
	if err != nil {
		return fmt.Errorf("create device access agent: %w", err)
	}
	klog.Infof("starting device access agent on node %s", nodeName)
	return server.Run(ctx)
}

func upsertGrant(store *deviceaccess.GrantStore, nodeName string, object any) {
	grant, ok := object.(*appv1alpha1.DeviceAccessGrant)
	if !ok {
		return
	}
	// A grant still labelled for this node but moved elsewhere must not keep
	// the copy stored while it pointed here.
	if grant.Spec.Node != nodeName {
		store.Delete(grant.Namespace, grant.Name)
		return
	}
	store.Upsert(grant)
}

func deleteGrant(store *deviceaccess.GrantStore, object any) {
	grant, ok := object.(*appv1alpha1.DeviceAccessGrant)
	if !ok {
		if tombstone, tombstoneOK := object.(cache.DeletedFinalStateUnknown); tombstoneOK {
			grant, ok = tombstone.Obj.(*appv1alpha1.DeviceAccessGrant)
		}
	}
	if ok {
		store.Delete(grant.Namespace, grant.Name)
	}
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func durationOrDefault(name string, fallback time.Duration) time.Duration {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		klog.Warningf("invalid %s=%q; using %s", name, value, fallback)
		return fallback
	}
	return duration
}
