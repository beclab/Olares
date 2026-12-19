package user

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	authv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/spf13/cobra"
)

const (
	resetNamespace       = "os-framework"
	resetServiceAccount  = "olares-cli-sa"
	resetServiceName     = "auth-provider-svc"
	resetServicePortName = "server"
	passwordSaltSuffix   = "@Olares2025"
	authHeaderBearer     = "Bearer "
	cliAuthHeader        = "Olares-CLI-Authorization"
)

type resetPasswordOptions struct {
	username   string
	password   string
	kubeConfig string
}

func NewCmdResetPassword() *cobra.Command {
	o := &resetPasswordOptions{}
	cmd := &cobra.Command{
		Use:   "reset-password {username}",
		Short: "forcefully reset a user's password via auth-provider",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			o.username = args[0]
			if err := o.Validate(); err != nil {
				log.Fatal(err)
			}
			if err := o.Run(cmd.Context()); err != nil {
				log.Fatal(err)
			}
		},
	}
	o.AddFlags(cmd)
	return cmd
}

func (o *resetPasswordOptions) AddFlags(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&o.password, "password", "p", "", "new password to set")
	cmd.Flags().StringVar(&o.kubeConfig, "kubeconfig", "", "path to kubeconfig file (optional)")
}

func (o *resetPasswordOptions) Validate() error {
	if len(o.username) > 51 || len(validation.IsDNS1123Label(o.username)) != 0 {
		return fmt.Errorf("username must be a valid tenant name")
	}
	if o.password == "" {
		return fmt.Errorf("password is required")
	}
	return nil
}

func (o *resetPasswordOptions) Run(ctx context.Context) error {
	if err := o.Validate(); err != nil {
		return err
	}
	cfgPath := o.kubeConfig
	if cfgPath == "" {
		cfgPath = os.Getenv("KUBECONFIG")
		if cfgPath == "" {
			cfgPath = clientcmd.RecommendedHomeFile
		}
	}
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfgPath)
	if err != nil {
		return fmt.Errorf("failed to load kubeconfig: %w", err)
	}
	k8s, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return fmt.Errorf("failed to create k8s client: %w", err)
	}

	httpClient, err := providerClient(ctx, k8s, restCfg)
	if err != nil {
		return fmt.Errorf("select reset provider: %w", err)
	}
	defer httpClient.CloseIdleConnections()
	return o.sendReset(ctx, k8s, httpClient)
}

func (o *resetPasswordOptions) sendReset(ctx context.Context, k8s kubernetes.Interface, httpClient *http.Client) error {
	svc, err := k8s.CoreV1().Services(resetNamespace).Get(ctx, resetServiceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("failed to get service %s/%s: %w", resetNamespace, resetServiceName, err)
	}
	authority, err := resetServiceAuthority(svc)
	if err != nil {
		return err
	}
	expires := int64(600)
	tr := &authv1.TokenRequest{
		Spec: authv1.TokenRequestSpec{
			ExpirationSeconds: &expires,
		},
	}
	tokenResp, err := k8s.CoreV1().ServiceAccounts(resetNamespace).CreateToken(ctx, resetServiceAccount, tr, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("failed to create service account token: %w", err)
	}
	saToken := tokenResp.Status.Token
	if saToken == "" {
		return fmt.Errorf("received empty token for service account %s/%s", resetNamespace, resetServiceAccount)
	}

	url := "http://" + authority + "/cli/api/reset/" + o.username + "/password"
	bodyMap := map[string]string{
		"password": saltedMD5(o.password),
	}
	payload, err := json.Marshal(bodyMap)
	if err != nil {
		return fmt.Errorf("failed to marshal request body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("failed to create http request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", authHeaderBearer+saToken)
	req.Header.Set(cliAuthHeader, authHeaderBearer+saToken)
	req.Header.Set("X-Forwarded-Host", resetServiceName+"."+resetNamespace+":"+req.URL.Port())

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("reset password request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("reset password failed (HTTP %d)", resp.StatusCode)
	}

	fmt.Printf("Password for user '%s' reset successfully\n", o.username)
	return nil
}

func resetHTTPClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Resolve the chart's named endpoint. The first port may belong to an
// unrelated listener during upgrades, and a headless Service has no VIP.
func resetServiceAuthority(svc *corev1.Service) (string, error) {
	if svc == nil || svc.DeletionTimestamp != nil || svc.Spec.Type != corev1.ServiceTypeClusterIP {
		return "", fmt.Errorf("reset service is unavailable")
	}
	if ip := net.ParseIP(svc.Spec.ClusterIP); ip == nil || !ip.IsGlobalUnicast() {
		return "", fmt.Errorf("reset service %s/%s has no usable ClusterIP", svc.Namespace, svc.Name)
	}
	for _, p := range svc.Spec.Ports {
		if p.Name == resetServicePortName && p.Protocol == corev1.ProtocolTCP && p.Port > 0 && p.Port <= 65535 {
			return net.JoinHostPort(svc.Spec.ClusterIP, strconv.Itoa(int(p.Port))), nil
		}
	}
	return "", fmt.Errorf("reset service %s/%s has no TCP port named %q", svc.Namespace, svc.Name, resetServicePortName)
}

func saltedMD5(s string) string {
	sum := md5.Sum([]byte(s + passwordSaltSuffix))
	return hex.EncodeToString(sum[:])
}
