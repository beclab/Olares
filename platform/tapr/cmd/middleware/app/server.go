package app

import (
	"context"
	"os"

	"bytetrade.io/web3os/tapr/pkg/app/middleware"
	aprclientset "bytetrade.io/web3os/tapr/pkg/generated/clientset/versioned"
	"bytetrade.io/web3os/tapr/pkg/generated/listers/apr/v1alpha1"

	kbappsv1 "github.com/apecloud/kubeblocks/apis/apps/v1"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var rscheme = runtime.NewScheme()

func init() {
	utilruntime.Must(scheme.AddToScheme(rscheme))
	utilruntime.Must(kbappsv1.AddToScheme(rscheme))
}

type Server struct {
	Ctx           context.Context
	KubeConfig    *rest.Config
	app           *fiber.App
	k8sClientSet  *kubernetes.Clientset
	aprClientSet  *aprclientset.Clientset
	dynamicClient *dynamic.DynamicClient
	MrLister      v1alpha1.MiddlewareRequestLister
	PgLister      v1alpha1.PGClusterLister
	RedixLister   v1alpha1.RedixClusterLister
	ctrlClient    client.Client
}

func (s *Server) ServerRun() {
	s.k8sClientSet = kubernetes.NewForConfigOrDie(s.KubeConfig)
	s.aprClientSet = aprclientset.NewForConfigOrDie(s.KubeConfig)
	s.dynamicClient = dynamic.NewForConfigOrDie(s.KubeConfig)

	ctrlClient, err := client.New(s.KubeConfig, client.Options{Scheme: rscheme})
	if err != nil {
		klog.Fatal(err)
	}
	s.ctrlClient = ctrlClient

	// create new fiber instance  and use across whole app
	app := fiber.New()

	// middleware to allow all clients to communicate using http and allow cors
	app.Use(cors.New())

	s.registerRoutes(app, os.Getenv("TRAFFIC_MIDDLEWARE") == "true")
	s.app = app
	err = app.Listen(":9080")
	if err != nil {
		klog.Fatal(err)
	}
}

func (s *Server) registerRoutes(app *fiber.App, meshEnabled bool) {
	adminGuard := func(ctx *fiber.Ctx) error {
		if meshEnabled {
			return middleware.DesktopPeer(ctx)
		}
		return ctx.Next()
	}
	info := middleware.GetUserInfo(s.KubeConfig, s.handleGetMiddlewareRequestInfo)
	if meshEnabled {
		app.Post("/middleware/v1/request/info", middleware.Installer, s.installerInfo)
	} else {
		app.Post("/middleware/v1/request/info", info)
	}
	requests := middleware.GetUserInfo(s.KubeConfig, middleware.RequireAdmin(s.KubeConfig, s.handleListMiddlewareRequests))

	app.Get("/middleware/v1/:middleware/list", adminGuard, middleware.GetUserInfo(s.KubeConfig,
		middleware.RequireAdmin(s.KubeConfig, s.handleListMiddlewares)))
	list := middleware.GetUserInfo(s.KubeConfig, middleware.RequireAdmin(s.KubeConfig, s.handleListMiddlewaresAll))
	if meshEnabled {
		app.Get("/middleware/v1/list", middleware.DesktopInventory, list)
		app.Get("/middleware/v1/requests", middleware.DesktopInventory, requests)
		app.Get("/middleware/v1/requests/summary", middleware.DesktopInventory, requests)
	} else {
		app.Get("/middleware/v1/list", list)
		app.Get("/middleware/v1/requests", requests)
	}
	app.Post("/middleware/v1/:middleware/scale", adminGuard, middleware.GetUserInfo(s.KubeConfig,
		middleware.RequireAdmin(s.KubeConfig, s.handleScaleMiddleware)))
	app.Post("/middleware/v1/:middleware/password", adminGuard, middleware.GetUserInfo(s.KubeConfig,
		middleware.RequireAdmin(s.KubeConfig, s.handleUpdateMiddlewareAdminPassword)))
}

func (s *Server) Shutdown() {
	s.app.Shutdown()
}
