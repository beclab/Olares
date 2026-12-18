package deviceaccess

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	typedappv1alpha1 "github.com/beclab/api/pkg/generated/clientset/versioned/typed/app.bytetrade.io/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
)

const (
	SessionEventPodUIDAnnotation   = "app.bytetrade.io/bluetooth-session-event-pod-uid"
	SessionSequenceAnnotation      = "app.bytetrade.io/bluetooth-session-sequence"
	SessionOperationAnnotation     = "app.bytetrade.io/bluetooth-session-operation"
	SessionRequestedTimeAnnotation = "app.bytetrade.io/bluetooth-session-requested-at"
)

var (
	ErrStaleSessionSequence       = errors.New("Bluetooth event sequence is stale")
	ErrConflictingSessionSequence = errors.New("Bluetooth event sequence conflicts with an accepted event")
	ErrSupersededSessionEvent     = errors.New("Bluetooth event is older than the session's last accepted event")
)

type SessionEventWriter interface {
	Persist(context.Context, *appv1alpha1.DeviceAccessGrant, Request) (int64, error)
}

type KubernetesSessionEventWriter struct {
	Client typedappv1alpha1.BluetoothSessionsGetter
}

func ValidateSessionEvent(grant *appv1alpha1.DeviceAccessGrant, event *Request) error {
	if event.Sequence <= 0 {
		return errors.New("sequence must be greater than zero")
	}
	switch event.Action {
	case "pair", "connect", "disconnect", "remove":
	default:
		return fmt.Errorf("unsupported Bluetooth action %q", event.Action)
	}
	address, err := net.ParseMAC(event.Address)
	if err != nil || len(address) != 6 {
		return errors.New("address must be a Bluetooth MAC address")
	}
	event.Address = strings.ToUpper(address.String())
	if event.AdapterRef == "" || event.Adapter == "" || event.RequestedAt.IsZero() {
		return errors.New("adapterRef, adapter and requestedAt are required")
	}
	expectedPath := "/org/bluez/" + event.Adapter + "/dev_" + strings.ReplaceAll(event.Address, ":", "_")
	if event.ObjectPath != expectedPath {
		return errors.New("objectPath does not match adapter and address")
	}
	for _, adapter := range grant.Spec.Adapters {
		if adapter.Ref == event.AdapterRef && adapter.Adapter == event.Adapter {
			return nil
		}
	}
	return errors.New("Pod has no matching Bluetooth adapter grant")
}

func (w *KubernetesSessionEventWriter) Persist(ctx context.Context, grant *appv1alpha1.DeviceAccessGrant, event Request) (int64, error) {
	if w == nil || w.Client == nil {
		return 0, errors.New("Bluetooth session client is unavailable")
	}
	name := BluetoothSessionName(grant.Spec.Owner, grant.Spec.AppName, grant.Spec.Workload, event.AdapterRef, event.Address)
	sessions := w.Client.BluetoothSessions(grant.Namespace)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		session, err := sessions.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			session = &appv1alpha1.BluetoothSession{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: grant.Namespace, Annotations: map[string]string{}},
				Spec: appv1alpha1.BluetoothSessionSpec{
					Owner: grant.Spec.Owner, AppName: grant.Spec.AppName, Workload: grant.Spec.Workload,
					AdapterRef: event.AdapterRef, Adapter: event.Adapter, Address: event.Address,
				},
			}
			setSessionEventAnnotations(session, grant.Spec.PodUID, event)
			_, err = sessions.Create(ctx, session, metav1.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		// Event sequences are scoped to the emitting Pod. A replacement Pod
		// starts at sequence 1 and must not inherit the predecessor's cursor,
		// so events from different Pods are ordered by RequestedAt instead.
		// Every eligible holder runs on the attachment node, which means the
		// gateways stamp RequestedAt with the same host clock. Without this
		// check a delayed event from a replaced Pod, or alternating replicas,
		// would move the holder on every report.
		if session.Annotations[SessionEventPodUIDAnnotation] != string(grant.Spec.PodUID) {
			if !requestedAfterLastEvent(session, event.RequestedAt) {
				return ErrSupersededSessionEvent
			}
			session.Spec.Adapter = event.Adapter
			setSessionEventAnnotations(session, grant.Spec.PodUID, event)
			_, err = sessions.Update(ctx, session, metav1.UpdateOptions{})
			return err
		}
		accepted, _ := strconv.ParseInt(session.Annotations[SessionSequenceAnnotation], 10, 64)
		if event.Sequence < accepted {
			return ErrStaleSessionSequence
		}
		if event.Sequence == accepted {
			if session.Annotations[SessionOperationAnnotation] != event.Action {
				return ErrConflictingSessionSequence
			}
			return nil
		}
		session.Spec.Adapter = event.Adapter
		setSessionEventAnnotations(session, grant.Spec.PodUID, event)
		_, err = sessions.Update(ctx, session, metav1.UpdateOptions{})
		return err
	})
	return event.Sequence, err
}

func requestedAfterLastEvent(session *appv1alpha1.BluetoothSession, requestedAt time.Time) bool {
	last, err := time.Parse(time.RFC3339Nano, session.Annotations[SessionRequestedTimeAnnotation])
	if err != nil {
		return true
	}
	return requestedAt.After(last)
}

func setSessionEventAnnotations(session *appv1alpha1.BluetoothSession, podUID types.UID, event Request) {
	if session.Annotations == nil {
		session.Annotations = map[string]string{}
	}
	session.Annotations[SessionEventPodUIDAnnotation] = string(podUID)
	session.Annotations[SessionSequenceAnnotation] = strconv.FormatInt(event.Sequence, 10)
	session.Annotations[SessionOperationAnnotation] = event.Action
	session.Annotations[SessionRequestedTimeAnnotation] = event.RequestedAt.UTC().Format(time.RFC3339Nano)
}

func BluetoothSessionName(owner, app, workload, adapterRef, address string) string {
	digest := sha256.Sum256([]byte(strings.Join([]string{owner, app, workload, adapterRef, strings.ToUpper(address)}, "\x00")))
	return "bt-" + hex.EncodeToString(digest[:16])
}
