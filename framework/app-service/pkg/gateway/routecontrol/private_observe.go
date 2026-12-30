package routecontrol

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/sharedreceiver"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	strict "sigs.k8s.io/json"
)

func ObserveReceiver(c client.Client, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var s sharedreceiver.Sample
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	issues, parse := strict.UnmarshalStrict(raw, &s)
	if c == nil || len(r.Header.Values("Authorization")) != 1 || !ok || len(token) == 0 || len(token) > 8192 || err != nil || parse != nil || len(issues) > 0 || !applicationNamespace(s.Namespace) || len(validation.IsDNS1123Subdomain(s.Pod)) != 0 || os.Getenv("TRAFFIC_SHARED_OBSERVER_IMAGE") == "" {
		w.WriteHeader(403)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	review := auth.TokenReview{Spec: auth.TokenReviewSpec{Token: token, Audiences: []string{sharedreceiver.ObserverAudience}}}
	if c.Create(ctx, &review) != nil || !review.Status.Authenticated || review.Status.Error != "" || len(review.Status.Audiences) != 1 || review.Status.Audiences[0] != sharedreceiver.ObserverAudience {
		w.WriteHeader(403)
		return
	}
	result, err := observe(ctx, c, s, review.Status.User)
	if err != nil {
		w.WriteHeader(403)
		return
	}
	if result == nil {
		w.WriteHeader(204)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func runningID(statuses []core.ContainerStatus, name string) string {
	for _, s := range statuses {
		if s.Name == name && s.Ready && s.State.Running != nil {
			return s.ContainerID
		}
	}
	return ""
}

func observe(ctx context.Context, c client.Client, s sharedreceiver.Sample, user auth.UserInfo) (map[string]string, error) {
	uid, name := user.Extra["authentication.kubernetes.io/pod-uid"], user.Extra["authentication.kubernetes.io/pod-name"]
	if len(uid) != 1 || uid[0] == "" || len(name) != 1 || name[0] != s.Pod || user.UID == "" {
		return nil, errPrivateRelease
	}
	var pod core.Pod
	if c.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: s.Pod}, &pod) != nil || pod.DeletionTimestamp != nil || string(pod.UID) != uid[0] || user.Username != "system:serviceaccount:"+s.Namespace+":"+pod.Spec.ServiceAccountName {
		return nil, errPrivateRelease
	}
	process := runningID(pod.Status.InitContainerStatuses, "olares-mesh-receiver")
	proxy := runningID(pod.Status.InitContainerStatuses, "linkerd-proxy")

	if process == "" || proxy == "" {
		return nil, errPrivateRelease
	}

	var ns core.Namespace
	pin := types.UID(os.Getenv("TRAFFIC_GUARD_UID"))
	if pin == "" || c.Get(ctx, client.ObjectKey{Name: s.Namespace}, &ns) != nil || ns.Annotations[sharedInstall] != string(pin) {
		return nil, errPrivateRelease
	}
	m, cfg, err := privateManager(ctx, c, &ns)
	if err != nil || ns.Annotations[managerPin] != string(m.UID) {
		return nil, errPrivateRelease
	}
	d, _, err := podReceiver(ctx, c, &ns, m, cfg, &pod)
	tpl := &core.PodTemplateSpec{ObjectMeta: pod.ObjectMeta, Spec: pod.Spec}
	if err != nil || d == nil || d.Inject(tpl) != nil || len(tpl.Spec.InitContainers) != len(pod.Spec.InitContainers) {
		return nil, errPrivateRelease
	}
	var cm core.ConfigMap
	if c.Get(ctx, client.ObjectKeyFromObject(&d.Config), &cm) != nil || cm.UID == "" || cm.DeletionTimestamp != nil || cm.Annotations[sharedInstall] != string(pin) || sha256.Sum256([]byte(cm.Data["listener.json"])) != s.Digest {
		return nil, errPrivateRelease
	}
	var sa core.ServiceAccount
	if c.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: pod.Spec.ServiceAccountName}, &sa) != nil || sa.DeletionTimestamp != nil || string(sa.UID) != user.UID {
		return nil, errPrivateRelease
	}
	keys, err := readProjection(ctx, c, types.UID(os.Getenv(privateKeyEnv)), pin)
	if err != nil {
		return nil, err
	}
	probe := keys.Annotations[access.Group+"/receiver-probe"]
	if probe == "" {
		return nil, errPrivateRelease
	}
	state, _ := json.Marshal([]any{ns.UID, pod.UID, sa.UID, process, proxy, cm.UID, s.Digest, probe})
	challenge := fmt.Sprintf("%x", sha256.Sum256(state))
	var proof core.ConfigMap
	id := client.ObjectKey{Namespace: entryControl, Name: "report-" + string(pod.UID)}
	err = c.Get(ctx, id, &proof)
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, err
	}
	if err == nil && (proof.DeletionTimestamp != nil || proof.Annotations[sharedInstall] != string(pin)) {
		return nil, errPrivateRelease
	}
	if s.Challenge == "" {
		return map[string]string{"Challenge": challenge, "Probe": probe}, nil
	}
	if s.Challenge != challenge {
		return nil, errPrivateRelease
	}
	data := map[string]string{"pod": string(pod.UID), "proxy": proxy, "process": process, "config": string(cm.UID), "digest": fmt.Sprintf("%x", s.Digest), "account": user.UID, "namespace": s.Namespace, "until": cm.Annotations[leaseAnnotation]}
	if apierrors.IsNotFound(err) {
		proof.Name = id.Name
		proof.Namespace = id.Namespace
		proof.Annotations = map[string]string{sharedInstall: string(pin)}
		proof.Labels = map[string]string{receiverLabel: "true"}
		proof.Data = data
		return nil, c.Create(ctx, &proof)
	}
	if maps.Equal(data, proof.Data) {
		return nil, nil
	}
	proof.Data = data
	return nil, c.Update(ctx, &proof)
}
