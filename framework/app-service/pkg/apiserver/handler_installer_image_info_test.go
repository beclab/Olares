package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/emicklei/go-restful/v3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func readyNode() *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node1"},
		Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{
			Type: corev1.NodeReady, Status: corev1.ConditionTrue,
		}}},
	}
}

func imageInfoCall(t *testing.T, h *Handler, app string) (*httptest.ResponseRecorder, time.Duration) {
	t.Helper()
	body, _ := json.Marshal(api.ImageInfoRequest{AppName: app, Images: []api.ImageInfo{{ImageName: "docker.io/library/nginx:1"}}})
	rec := httptest.NewRecorder()
	httpReq := httptest.NewRequest(http.MethodPost, "/apps/image-info", bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", restful.MIME_JSON)
	req := restful.NewRequest(httpReq)
	resp := restful.NewResponse(rec)
	resp.SetRequestAccepts(restful.MIME_JSON)
	start := time.Now()
	h.imageInfo(req, resp)
	return rec, time.Since(start)
}

// completeWhenCreated plays the image controller: it marks the AppImage
// completed shortly after a new one (different UID from skipUID)
// appears.
func completeWhenCreated(t *testing.T, c client.Client, name string, skipUID types.UID, after time.Duration) {
	t.Helper()
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var am v1alpha1.AppImage
			if err := c.Get(context.Background(), types.NamespacedName{Name: name}, &am); err == nil && am.UID != skipUID {
				time.Sleep(after)
				am.Status.State = "completed"
				am.Status.Images = []v1alpha1.ImageInfo{{Name: "fresh"}}
				if err := c.Status().Update(context.Background(), &am); err != nil {
					_ = c.Update(context.Background(), &am)
				}
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
}

// A lookup the controller finishes in 50ms answers well under the old
// 1s poll floor.
func TestImageInfo_AnswersSoonAfterCompletion(t *testing.T) {
	c := testutil.NewFakeClient(readyNode())
	h := &Handler{ctrlClient: c}
	completeWhenCreated(t, c, "app1", "no-earlier-object", 50*time.Millisecond)

	rec, took := imageInfoCall(t, h, "app1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if took >= 900*time.Millisecond {
		t.Fatalf("imageInfo took %v, want well under 1s", took)
	}
}

// A finished AppImage from an earlier call is replaced; the answer
// must come from the new one, never the old result.
func TestImageInfo_IgnoresReplacedResult(t *testing.T) {
	old := &v1alpha1.AppImage{
		ObjectMeta: metav1.ObjectMeta{Name: "app1", UID: "old-uid"},
		Status:     v1alpha1.ImageStatus{State: "completed", Images: []v1alpha1.ImageInfo{{Name: "stale"}}},
	}
	c := testutil.NewFakeClient(readyNode(), old)
	h := &Handler{ctrlClient: c}
	completeWhenCreated(t, c, "app1", "old-uid", 50*time.Millisecond)

	rec, _ := imageInfoCall(t, h, "app1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("stale")) || !bytes.Contains(rec.Body.Bytes(), []byte("fresh")) {
		t.Fatalf("body = %s, want the new result", rec.Body.String())
	}
}

// createAppImage returns the UID of the lookup in progress instead of
// starting another.
func TestCreateAppImage_InProgressKeepsUID(t *testing.T) {
	running := &v1alpha1.AppImage{ObjectMeta: metav1.ObjectMeta{Name: "app1", UID: "running-uid"}}
	c := testutil.NewFakeClient(readyNode(), running)
	uid, err := createAppImage(context.Background(), c, &api.ImageInfoRequest{AppName: "app1", Images: []api.ImageInfo{{ImageName: "x"}}})
	if err != nil {
		t.Fatalf("createAppImage: %v", err)
	}
	if uid != "running-uid" {
		t.Fatalf("uid = %q, want running-uid", uid)
	}
}
