package elasticsearch

import (
	"context"
	"fmt"
	"regexp"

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

// indexNamePattern keeps the chart index name to characters that are neither
// index separators nor wildcards nor URL-encodable. The client puts the name
// into the request path unescaped, so "a,b" or "a%2Cb" would hit two indexes.
var indexNamePattern = regexp.MustCompile(`^[a-z0-9_.-]{1,200}$`)

func CheckIndexName(name string) error {
	if !indexNamePattern.MatchString(name) {
		return fmt.Errorf("index name must match %s", indexNamePattern.String())
	}
	return nil
}
