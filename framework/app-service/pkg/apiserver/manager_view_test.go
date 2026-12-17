package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	listers "github.com/beclab/api/pkg/generated/listers/app.bytetrade.io/v1alpha1"
	"github.com/emicklei/go-restful/v3"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/cache"
)

func TestManagerSummaryPreservesLifecycleState(t *testing.T) {
	index := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	am := &app.ApplicationManager{ObjectMeta: metav1.ObjectMeta{Name: "example", Annotations: map[string]string{
		api.AppTokenKey: "fixture-private-token", constants.ApplicationImageLabel: "fixture-private-image", "kubectl.kubernetes.io/last-applied-configuration": "fixture-private-copy",
	}}, Spec: app.ApplicationManagerSpec{AppName: "example", Type: app.App, Config: "fixture-private-config"}}
	before := am.DeepCopy()
	require.NoError(t, index.Add(am))
	empty := am.DeepCopy()
	empty.Name = "empty"
	empty.Annotations = nil
	require.NoError(t, index.Add(empty))
	h := &Handler{appmgrLister: listers.NewApplicationManagerLister(index)}
	ws := new(restful.WebService).Path("/app-service/v1").Produces(restful.MIME_JSON)
	ws.Route(ws.GET("/all/appmanagers").To(h.allAppManagers))
	server := restful.NewContainer().Add(ws)
	for range 2 {
		w := httptest.NewRecorder()
		server.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/app-service/v1/all/appmanagers", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.NotContains(t, w.Body.String(), "fixture-private")
		require.NotContains(t, w.Body.String(), api.AppTokenKey)
		var result []app.ApplicationManager
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Len(t, result, 2)
		require.Equal(t, before, am)
	}
}
