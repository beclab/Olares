package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/emicklei/go-restful/v3"
	appsv1 "k8s.io/api/apps/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
)

const (
	bluetoothGatewayAudience            = "olares-bluetooth-gateway"
	bluetoothSessionSequenceAnnotation  = "app.bytetrade.io/bluetooth-session-sequence"
	bluetoothSessionOperationAnnotation = "app.bytetrade.io/bluetooth-session-operation"
	bluetoothSessionRequestedAnnotation = "app.bytetrade.io/bluetooth-session-requested-at"
	podNameExtraKey                     = "authentication.kubernetes.io/pod-name"
	podUIDExtraKey                      = "authentication.kubernetes.io/pod-uid"
)

type BluetoothSessionEventRequest struct {
	Sequence    int64     `json:"sequence"`
	Operation   string    `json:"operation"`
	AdapterRef  string    `json:"adapterRef"`
	Adapter     string    `json:"adapter"`
	Address     string    `json:"address"`
	ObjectPath  string    `json:"objectPath,omitempty"`
	RequestedAt time.Time `json:"requestedAt"`
}

type BluetoothSessionEventResponse struct {
	SessionID        string `json:"sessionID"`
	AcceptedSequence int64  `json:"acceptedSequence"`
	Idempotent       bool   `json:"idempotent,omitempty"`
}

type bluetoothGatewayIdentity struct {
	Namespace string
	PodName   string
	PodUID    types.UID
}

type bluetoothSessionGrant struct {
	Application *appv1alpha1.Application
	Attachment  *appv1alpha1.Attachment
	Pod         *corev1.Pod
	Workload    string
}

func (h *Handler) handleBluetoothSessionEvent(req *restful.Request, resp *restful.Response) {
	ctx := req.Request.Context()
	token, err := bearerToken(req.Request.Header.Get("Authorization"))
	if err != nil {
		writeBluetoothEventError(resp, http.StatusUnauthorized, err)
		return
	}
	identity, err := h.reviewBluetoothGatewayToken(ctx, token)
	if err != nil {
		writeBluetoothEventError(resp, http.StatusUnauthorized, err)
		return
	}
	var event BluetoothSessionEventRequest
	if err := req.ReadEntity(&event); err != nil {
		writeBluetoothEventError(resp, http.StatusBadRequest, fmt.Errorf("decode request: %w", err))
		return
	}
	if err := validateBluetoothSessionEvent(&event); err != nil {
		writeBluetoothEventError(resp, http.StatusBadRequest, err)
		return
	}
	grant, err := h.resolveBluetoothSessionGrant(ctx, identity, &event)
	if err != nil {
		status := http.StatusForbidden
		if apierrors.IsNotFound(err) {
			status = http.StatusNotFound
		}
		writeBluetoothEventError(resp, status, err)
		return
	}
	result, err := h.persistBluetoothSessionEvent(ctx, grant, &event)
	if err != nil {
		if errors.Is(err, errStaleBluetoothSequence) || errors.Is(err, errConflictingBluetoothSequence) {
			writeBluetoothEventError(resp, http.StatusConflict, err)
			return
		}
		writeBluetoothEventError(resp, http.StatusInternalServerError, err)
		return
	}
	_ = resp.WriteHeaderAndEntity(http.StatusOK, result)
}

func bearerToken(value string) (string, error) {
	parts := strings.Fields(value)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", errors.New("a bearer token is required")
	}
	return parts[1], nil
}

func (h *Handler) reviewBluetoothGatewayToken(ctx context.Context, token string) (bluetoothGatewayIdentity, error) {
	review, err := h.kubeClient.AuthenticationV1().TokenReviews().Create(ctx, &authenticationv1.TokenReview{
		Spec: authenticationv1.TokenReviewSpec{Token: token, Audiences: []string{bluetoothGatewayAudience}},
	}, metav1.CreateOptions{})
	if err != nil {
		return bluetoothGatewayIdentity{}, fmt.Errorf("review gateway token: %w", err)
	}
	if !review.Status.Authenticated {
		return bluetoothGatewayIdentity{}, errors.New("gateway token was not authenticated")
	}
	if !containsString(review.Status.Audiences, bluetoothGatewayAudience) {
		return bluetoothGatewayIdentity{}, errors.New("gateway token has the wrong audience")
	}
	username := strings.Split(review.Status.User.Username, ":")
	if len(username) != 4 || username[0] != "system" || username[1] != "serviceaccount" {
		return bluetoothGatewayIdentity{}, errors.New("gateway token is not a service account token")
	}
	podName := firstExtraValue(review.Status.User.Extra, podNameExtraKey)
	podUID := firstExtraValue(review.Status.User.Extra, podUIDExtraKey)
	if podName == "" || podUID == "" {
		return bluetoothGatewayIdentity{}, errors.New("gateway token is not bound to a pod")
	}
	return bluetoothGatewayIdentity{Namespace: username[2], PodName: podName, PodUID: types.UID(podUID)}, nil
}

func validateBluetoothSessionEvent(event *BluetoothSessionEventRequest) error {
	if event.Sequence <= 0 {
		return errors.New("sequence must be greater than zero")
	}
	switch event.Operation {
	case "pair", "connect", "disconnect", "remove":
	default:
		return fmt.Errorf("unsupported operation %q", event.Operation)
	}
	if event.AdapterRef == "" || event.Adapter == "" {
		return errors.New("adapterRef and adapter are required")
	}
	hardwareAddress, err := net.ParseMAC(event.Address)
	if err != nil || len(hardwareAddress) != 6 {
		return errors.New("address must be a Bluetooth MAC address")
	}
	event.Address = strings.ToUpper(hardwareAddress.String())
	if event.RequestedAt.IsZero() {
		return errors.New("requestedAt is required")
	}
	return nil
}

func (h *Handler) resolveBluetoothSessionGrant(ctx context.Context, identity bluetoothGatewayIdentity, event *BluetoothSessionEventRequest) (*bluetoothSessionGrant, error) {
	var pod corev1.Pod
	if err := h.ctrlClient.Get(ctx, types.NamespacedName{Namespace: identity.Namespace, Name: identity.PodName}, &pod); err != nil {
		return nil, fmt.Errorf("get token pod: %w", err)
	}
	if pod.UID != identity.PodUID {
		return nil, errors.New("gateway token pod UID no longer matches the live pod")
	}
	workload, err := h.bluetoothPodWorkload(ctx, &pod)
	if err != nil {
		return nil, err
	}
	var applications appv1alpha1.ApplicationList
	if err := h.ctrlClient.List(ctx, &applications); err != nil {
		return nil, fmt.Errorf("list applications: %w", err)
	}
	for i := range applications.Items {
		application := &applications.Items[i]
		if application.Spec.Namespace != pod.Namespace {
			continue
		}
		for j := range application.Spec.Attachments {
			attachment := &application.Spec.Attachments[j]
			if attachment.Type != "device.bluetooth" || attachment.Workload != workload || attachment.Ref != event.AdapterRef || attachment.Node != pod.Spec.NodeName {
				continue
			}
			if err := h.validateBluetoothAdapter(ctx, pod.Spec.NodeName, event); err != nil {
				return nil, err
			}
			return &bluetoothSessionGrant{Application: application, Attachment: attachment, Pod: &pod, Workload: workload}, nil
		}
	}
	return nil, errors.New("pod has no matching Bluetooth adapter grant")
}

func (h *Handler) bluetoothPodWorkload(ctx context.Context, pod *corev1.Pod) (string, error) {
	for _, owner := range pod.OwnerReferences {
		switch owner.Kind {
		case "StatefulSet", "Deployment":
			return owner.Name, nil
		case "ReplicaSet":
			var replicaSet appsv1.ReplicaSet
			if err := h.ctrlClient.Get(ctx, types.NamespacedName{Namespace: pod.Namespace, Name: owner.Name}, &replicaSet); err != nil {
				return "", fmt.Errorf("get ReplicaSet owner: %w", err)
			}
			for _, replicaSetOwner := range replicaSet.OwnerReferences {
				if replicaSetOwner.Kind == "Deployment" {
					return replicaSetOwner.Name, nil
				}
			}
		}
	}
	return "", errors.New("gateway pod has no supported workload owner")
}

func (h *Handler) validateBluetoothAdapter(ctx context.Context, nodeName string, event *BluetoothSessionEventRequest) error {
	var node corev1.Node
	if err := h.ctrlClient.Get(ctx, types.NamespacedName{Name: nodeName}, &node); err != nil {
		return fmt.Errorf("get adapter node: %w", err)
	}
	var inventory deviceinventory.Inventory
	if err := json.Unmarshal([]byte(node.Annotations[deviceinventory.Annotation]), &inventory); err != nil {
		return errors.New("node Bluetooth inventory is unavailable")
	}
	for _, adapter := range inventory.Bluetooth {
		if adapter.ResourceName == event.AdapterRef && adapter.Adapter == event.Adapter && adapter.Online && adapter.Selectable {
			return nil
		}
	}
	return errors.New("requested Bluetooth adapter is not available on the pod node")
}

var (
	errStaleBluetoothSequence       = errors.New("Bluetooth event sequence is stale")
	errConflictingBluetoothSequence = errors.New("Bluetooth event sequence conflicts with an accepted event")
)

func (h *Handler) persistBluetoothSessionEvent(ctx context.Context, grant *bluetoothSessionGrant, event *BluetoothSessionEventRequest) (*BluetoothSessionEventResponse, error) {
	name := bluetoothSessionName(grant.Application.Spec.Owner, grant.Application.Spec.Name, grant.Workload, event.AdapterRef, event.Address)
	key := types.NamespacedName{Namespace: grant.Application.Spec.Namespace, Name: name}
	result := &BluetoothSessionEventResponse{SessionID: name, AcceptedSequence: event.Sequence}
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var session appv1alpha1.BluetoothSession
		err := h.ctrlClient.Get(ctx, key, &session)
		if apierrors.IsNotFound(err) {
			session = appv1alpha1.BluetoothSession{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: key.Namespace, Annotations: map[string]string{}},
				Spec:       appv1alpha1.BluetoothSessionSpec{Owner: grant.Application.Spec.Owner, AppName: grant.Application.Spec.Name, Workload: grant.Workload, PodUID: grant.Pod.UID, AdapterRef: event.AdapterRef, Adapter: event.Adapter, Address: event.Address},
			}
			setBluetoothEventAnnotations(&session, event)
			return h.ctrlClient.Create(ctx, &session)
		}
		if err != nil {
			return err
		}
		if session.Spec.PodUID != grant.Pod.UID {
			session.Spec.PodUID = grant.Pod.UID
			session.Spec.Adapter = event.Adapter
			setBluetoothEventAnnotations(&session, event)
			return h.ctrlClient.Update(ctx, &session)
		}
		accepted, _ := strconv.ParseInt(session.Annotations[bluetoothSessionSequenceAnnotation], 10, 64)
		if event.Sequence < accepted {
			return errStaleBluetoothSequence
		}
		if event.Sequence == accepted {
			if session.Annotations[bluetoothSessionOperationAnnotation] != event.Operation {
				return errConflictingBluetoothSequence
			}
			result.Idempotent = true
			return nil
		}
		session.Spec.PodUID = grant.Pod.UID
		session.Spec.Adapter = event.Adapter
		setBluetoothEventAnnotations(&session, event)
		return h.ctrlClient.Update(ctx, &session)
	})
	return result, err
}

func setBluetoothEventAnnotations(session *appv1alpha1.BluetoothSession, event *BluetoothSessionEventRequest) {
	if session.Annotations == nil {
		session.Annotations = map[string]string{}
	}
	session.Annotations[bluetoothSessionSequenceAnnotation] = strconv.FormatInt(event.Sequence, 10)
	session.Annotations[bluetoothSessionOperationAnnotation] = event.Operation
	session.Annotations[bluetoothSessionRequestedAnnotation] = event.RequestedAt.UTC().Format(time.RFC3339Nano)
}

func bluetoothSessionName(owner, app, workload, adapterRef, address string) string {
	digest := sha256.Sum256([]byte(strings.Join([]string{owner, app, workload, adapterRef, strings.ToUpper(address)}, "\x00")))
	return "bt-" + hex.EncodeToString(digest[:16])
}

func firstExtraValue(extra map[string]authenticationv1.ExtraValue, key string) string {
	if values := extra[key]; len(values) > 0 {
		return values[0]
	}
	return ""
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func writeBluetoothEventError(resp *restful.Response, status int, err error) {
	_ = resp.WriteHeaderAndEntity(status, map[string]string{"message": err.Error()})
}
