package elasticsearch

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"bytetrade.io/web3os/tapr/pkg/constants"
	kbappsv1 "github.com/apecloud/kubeblocks/apis/apps/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

func ListRabbitMQClusters(ctx context.Context, ctrlClient client.Client, namespace string) (clusters []kbappsv1.Cluster, err error) {
	var clusterList kbappsv1.ClusterList
	err = ctrlClient.List(ctx, &clusterList)
	if err != nil {
		return nil, err
	}
	for _, cluster := range clusterList.Items {
		if cluster.Labels != nil && cluster.Labels[constants.ClusterInstanceNameKey] == "elasticsearch" {
			clusters = append(clusters, cluster)
		}
	}
	return clusters, nil
}

func FindElasticsearchAdminUser(ctx context.Context, k8sClient *kubernetes.Clientset, namespace string) (user, password string, err error) {
	secret, err := k8sClient.CoreV1().Secrets(namespace).Get(ctx, "elasticsearch-mdit-account-elastic", metav1.GetOptions{})
	if err != nil {
		return "", "", err
	}
	return string(secret.Data["username"]), string(secret.Data["password"]), nil
}

func GetIndexName(appNamespace, name string) string {
	return fmt.Sprintf("%s-%s", appNamespace, name)
}

// CheckIndexName rejects characters that Elasticsearch does not allow in
// index names and that would change which indexes a request addresses. The
// client parses the name as part of the request URL, so percent escapes are
// decoded and "a,b", "a*" or "a%2Cb" would hit other indexes. Anything else
// is left for Elasticsearch to judge, as before.
func CheckIndexName(name string) error {
	decoded, err := url.PathUnescape(name)
	if err != nil {
		return fmt.Errorf("index name: %w", err)
	}
	for i := 0; i < len(decoded); i++ {
		if c := decoded[i]; c < 0x20 || c == 0x7f || strings.IndexByte(`\/*?"<>| ,#:`, c) >= 0 {
			return fmt.Errorf("index name contains %q", c)
		}
	}
	return nil
}
