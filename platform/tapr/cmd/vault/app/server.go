package app

import (
	"context"
	"fmt"
	"time"

	"bytetrade.io/web3os/tapr/pkg/app/middleware"
	"bytetrade.io/web3os/tapr/pkg/kubesphere"
	"bytetrade.io/web3os/tapr/pkg/vault/infisical"
	"bytetrade.io/web3os/tapr/pkg/vault/infisical/controllers"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
)

type Server struct {
	KubeConfig *rest.Config
	owners     *infisical.PostgresClient
}

func (s *Server) Init() error {
	ctx := context.Background()
	pguser, password, err := s.getPostgresUserAndPwd(ctx)
	if err != nil {
		return err
	}

	var client *infisical.PostgresClient

	dsn := fmt.Sprintf("postgres://%s:%s@%s/%s?sslmode=disable", pguser, password, infisical.InfisicalDBAddr, infisical.InfisicalDBName)

	// try and wait for infisical postgres to connect
	func() {
		for {
			if client, err = infisical.NewClient(dsn); err != nil {
				klog.Info("connecting infisical postres error, ", err, ".  Waiting ... ")
				time.Sleep(time.Second)
			} else {
				return
			}
		}
	}()
	s.owners = client

	if err := client.InitOwnership(ctx); err != nil {
		client.Close()
		return err
	}
	// init user
	err = infisical.InitSuperAdmin(ctx, client)
	if err != nil {
		client.Close()
		klog.Error("init user error, ", err)
		return err
	}

	return nil
}

func (s *Server) ServerRun() {
	// create new fiber instance  and use across whole app
	app := fiber.New()
	verify := verifier{
		kube:    kubernetes.NewForConfigOrDie(s.KubeConfig),
		objects: dynamic.NewForConfigOrDie(s.KubeConfig),
		user: func(ctx context.Context, name string) (*kubesphere.User, error) {
			return kubesphere.GetUser(ctx, s.KubeConfig, name)
		},
	}

	// middleware to allow all clients to communicate using http and allow cors
	app.Use(cors.New())

	//
	// routes
	//
	routes := controllers.New()
	clientSet := controllers.NewClientset()
	clientSet.RecordWorkspace = s.owners.RecordWorkspace
	routes.WithClientset(clientSet).
		WithDynamicClient(dynamic.NewForConfigOrDie(s.KubeConfig))

	tokenIssuer := infisical.NewTokenIssuer(s.KubeConfig).WithUserAndPwd(s.getPostgresUserAndPwd)
	// tapr auth token for infisical
	app.Post("/tapr/auth/token",
		middleware.GetUserInfo(s.KubeConfig,
			tokenIssuer.IssueInfisicalToken(routes.AuthToken)))

	app.Post("/tapr/privatekey",
		middleware.GetUserInfo(s.KubeConfig,
			tokenIssuer.IssueInfisicalToken(routes.PrivateKey)))

	// put secret in workspace
	app.Post("/CreateSecret",
		verify.guard("/CreateSecret", "create",
			tokenIssuer.IssueInfisicalToken(
				controllers.FetchUserPrivateKey(clientSet,
					controllers.FetchUserOrganizationId(clientSet, routes.CreateSecret)))))

	// delete secret in workspace
	app.Post("/DeleteSecret",
		verify.guard("/DeleteSecret", "delete",
			tokenIssuer.IssueInfisicalToken(
				controllers.FetchUserPrivateKey(clientSet,
					controllers.FetchUserOrganizationId(clientSet, routes.DeleteSecret)))))

	// update secret in workspace
	app.Post("/UpdateSecret",
		verify.guard("/UpdateSecret", "update",
			tokenIssuer.IssueInfisicalToken(
				controllers.FetchUserPrivateKey(clientSet,
					controllers.FetchUserOrganizationId(clientSet, routes.UpdateSecret)))))

	// get secret in workspace
	app.Post("/RetrieveSecret",
		verify.guard("/RetrieveSecret", "retrieve",
			tokenIssuer.IssueInfisicalToken(
				controllers.FetchUserPrivateKey(clientSet,
					controllers.FetchUserOrganizationId(clientSet, routes.RetrieveSecret)))))

	// list secrets in workspace
	app.Post("/ListSecret",
		verify.guard("/ListSecret", "list",
			tokenIssuer.IssueInfisicalToken(
				controllers.FetchUserPrivateKey(clientSet,
					controllers.FetchUserOrganizationId(clientSet, routes.ListSecret)))))

	// api for settings
	// check app secrets permission
	app.Get("/admin/permission/:appid",
		middleware.GetUserInfo(s.KubeConfig,
			tokenIssuer.IssueInfisicalToken(
				controllers.FetchUserPrivateKey(clientSet,
					controllers.FetchUserOrganizationId(clientSet, routes.CheckAppSecretPerm)))))

	// list app secrets
	app.Get("/admin/secret/:appid",
		middleware.GetUserInfo(s.KubeConfig,
			tokenIssuer.IssueInfisicalToken(
				controllers.FetchUserPrivateKey(clientSet,
					controllers.FetchUserOrganizationId(clientSet, routes.ListAppSecret)))))

	// create app secrets
	app.Post("/admin/secret/:appid",
		middleware.GetUserInfo(s.KubeConfig,
			tokenIssuer.IssueInfisicalToken(
				controllers.FetchUserPrivateKey(clientSet,
					controllers.FetchUserOrganizationId(clientSet, routes.CreateAppSecret)))))

	// delete app secrets
	app.Delete("/admin/secret/:appid",
		middleware.GetUserInfo(s.KubeConfig,
			tokenIssuer.IssueInfisicalToken(
				controllers.FetchUserPrivateKey(clientSet,
					controllers.FetchUserOrganizationId(clientSet, routes.DeleteAppSecret)))))

	// update app secrets
	app.Put("/admin/secret/:appid",
		middleware.GetUserInfo(s.KubeConfig,
			tokenIssuer.IssueInfisicalToken(
				controllers.FetchUserPrivateKey(clientSet,
					controllers.FetchUserOrganizationId(clientSet, routes.UpdateAppSecret)))))

	events := lifecycle{lookup: verify.user, owners: s.owners, drop: clientSet.DeleteOwnedWorkspace}
	app.Post("/user/create", verify.guard("/user/create", "user-create", events.create))
	app.Post("/user/delete", verify.guard("/user/delete", "user-delete", events.remove(tokenIssuer.IssueInfisicalToken(events.finish))))

	klog.Info("secret-vault http server listening on 8080 ")
	klog.Fatal(app.Listen(":8080"))
}

func (s *Server) getSecretPwd(ctx context.Context, secretName string, secretKey string) (pwd string, err error) {
	client, err := kubernetes.NewForConfig(s.KubeConfig)
	if err != nil {
		return "", err
	}

	secret, err := client.CoreV1().Secrets(infisical.InfisicalNamespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		return "", err
	}

	pwd = string(secret.Data[secretKey])

	return pwd, nil
}

func (s *Server) getPostgresUserAndPwd(ctx context.Context) (user string, pwd string, err error) {
	user = infisical.InfisicalDBUser
	pwd, err = s.getSecretPwd(ctx, "infisical-postgres", "postgres-passwords")

	return user, pwd, err
}
