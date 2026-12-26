package apiserver

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/client/clientset"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"

	"github.com/emicklei/go-restful/v3"
	ctrl "sigs.k8s.io/controller-runtime"
)

func logStackOnRecover(panicReason interface{}, w http.ResponseWriter) {
	var buffer bytes.Buffer
	buffer.WriteString(fmt.Sprintf("recover from panic situation: - %v\r\n", panicReason))
	for i := 2; ; i++ {
		_, file, line, ok := runtime.Caller(i)
		if !ok {
			break
		}
		buffer.WriteString(fmt.Sprintf("    %s:%d\r\n", file, line))
	}
	ctrl.Log.Error(errors.New(buffer.String()), "panic error")

	headers := http.Header{}
	if ct := w.Header().Get("Content-Type"); len(ct) > 0 {
		headers.Set("Accept", ct)
	}

	w.WriteHeader(http.StatusInternalServerError)
	w.Write([]byte("Internal server error"))
}

func logRequestAndResponse(req *restful.Request, resp *restful.Response, chain *restful.FilterChain) {
	start := time.Now()
	chain.ProcessFilter(req, resp)

	// Always log error response
	if resp.StatusCode() != http.StatusOK {
		ctrl.Log.Info("request",
			"IP",
			utils.RemoteIP(req.Request),
			"method",
			req.Request.Method,
			"URL",
			req.Request.URL,
			"proto",
			req.Request.Proto,
			"code",
			resp.StatusCode(),
			"length",
			resp.ContentLength(),
			"timestamp",
			time.Since(start)/time.Millisecond,
		)
	}

}

func (h *Handler) createClientSet(req *restful.Request, resp *restful.Response, chain *restful.FilterChain) {
	client, err := clientset.New(h.kubeConfig)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}

	req.SetAttribute(constants.KubeSphereClientAttribute, client)
	chain.ProcessFilter(req, resp)
}

func (h *Handler) authenticate(req *restful.Request, resp *restful.Response, chain *restful.FilterChain) {
	// Ignore uris, because do not need authentication
	trustPaths := []string{
		"/app-service/v1/apidocs.json",
		"/app-service/v1/backup/new",
		"/app-service/v1/backup/finish",
		"/app-service/v1/metrics/highload",
		"/app-service/v1/metrics/user/highload",
		"/app-service/v1/user-apps/",
		"/app-service/v1/apidocs.json",
		"/app-service/v1/recommenddev/",
		"/app-service/v1/pods/kubelet/eviction",
		"/app-service/v1/terminus/version",
		"/app-service/v1/apps/image-info",
		"/app-service/v1/all/apps",
		"/app-service/v1/apps/oamvalues",
		"/app-service/v1/users/admin/username",
		"/app-service/v1/users/admins",
		"/app-service/v1/middlewares/status",
		"/app-service/v1/all/appmanagers",
		"/app-service/v1/cluster/node_info",
	}

	needAuth := true
	func() {
		for _, p := range trustPaths {
			switch {
			case req.Request.URL.Path == p:
				needAuth = false
				return
			case p[len(p)-1] == '/':
				if len(req.Request.URL.Path) > len(p) && req.Request.URL.Path[:len(p)] == p {
					needAuth = false
					return
				}
			}
		}
	}()

	if needAuth {
		identities := req.Request.Header.Values(constants.BflUserKey)
		if len(identities) == 0 {
			if owner, _ := req.Request.Context().Value(desktopIdentity{}).(string); owner != "" {
				req.SetAttribute(constants.UserContextAttribute, owner)
				chain.ProcessFilter(req, resp)
				return
			}
		}
		if len(identities) != 1 || identities[0] == "" ||
			strings.TrimSpace(identities[0]) != identities[0] || strings.Contains(identities[0], ",") {
			if len(identities) == 0 && userLifecycleWrite(req.Request) {
				api.HandleForbidden(resp, req, errors.New("user identity is required"))
				return
			}
			api.HandleUnauthorized(resp, req, errors.New("missing or ambiguous user identity"))
			return
		}

		req.SetAttribute(constants.UserContextAttribute, identities[0])
	}

	chain.ProcessFilter(req, resp)
}

func userLifecycleWrite(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	path := r.URL.Path
	return strings.HasSuffix(path, "/install") || strings.HasSuffix(path, "/upgrade") ||
		strings.HasSuffix(path, "/uninstall") || strings.HasSuffix(path, "/cancel")
}
