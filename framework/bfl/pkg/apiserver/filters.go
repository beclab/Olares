package apiserver

import (
	"bytes"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"time"

	"bytetrade.io/web3os/bfl/internal/log"
	"bytetrade.io/web3os/bfl/pkg/api/response"
	apiRuntime "bytetrade.io/web3os/bfl/pkg/apiserver/runtime"
	"bytetrade.io/web3os/bfl/pkg/constants"
	"bytetrade.io/web3os/bfl/pkg/utils"

	"github.com/emicklei/go-restful/v3"
)

func logStackOnRecover(panicReason interface{}, w http.ResponseWriter) {
	var buffer bytes.Buffer
	buffer.WriteString(fmt.Sprintf("recover from panic situation: - %v\r\n", panicReason))
	for i := 2; ; i += 1 {
		_, file, line, ok := runtime.Caller(i)
		if !ok {
			break
		}
		buffer.WriteString(fmt.Sprintf("    %s:%d\r\n", file, line))
	}
	log.Error(buffer.String())
}

func logRequestAndResponse(req *restful.Request, resp *restful.Response, chain *restful.FilterChain) {
	start := time.Now()
	chain.ProcessFilter(req, resp)

	// The query may carry credentials, so log the path only.
	log.Infof("%s - \"%s %s %s\" %d %d %dms",
		utils.RemoteIp(req.Request),
		req.Request.Method,
		req.Request.URL.EscapedPath(),
		req.Request.Proto,
		resp.StatusCode(),
		resp.ContentLength(),
		time.Since(start)/time.Millisecond,
	)
}

func cors(req *restful.Request, resp *restful.Response, chain *restful.FilterChain) {
	resp.AddHeader("Access-Control-Allow-Origin", "*")

	resp.AddHeader("Content-Type", "application/json, application/x-www-form-urlencoded")
	resp.AddHeader("Access-Control-Allow-Methods", "POST, GET, OPTIONS, PUT, DELETE")
	resp.AddHeader("Access-Control-Allow-Headers", "Accept, Content-Type, Accept-Encoding, X-Authorization")

	if req.Request.Method == "OPTIONS" {
		resp.WriteHeader(http.StatusOK)
		resp.Write([]byte("ok"))
		return
	}

	chain.ProcessFilter(req, resp)
}

// desktopUser reports whether the user header names the owner and comes from
// that owner's own desktop. During activation the wizard stands in for it.
func desktopUser(header http.Header, owner string) bool {
	users, peers := header.Values(constants.HeaderBflUserKey), header.Values("L5d-Client-Id")
	if owner == "" || len(users) != 1 || users[0] != owner || len(peers) != 1 {
		return false
	}
	account, ok := strings.CutSuffix(peers[0], ".user-space-"+owner+".serviceaccount.identity.os-mesh.cluster.local")
	return ok && (account == "system-frontend" || account == "bfl-wizard")
}

func (s *APIServer) authenticate(req *restful.Request, resp *restful.Response, chain *restful.FilterChain) {
	// Ignore uris, because do not need authentication
	needAuth, reqPath := true, req.Request.URL.Path
	for _, p := range constants.RequestURLWhiteList {
		if len(reqPath) >= len(p) && reqPath[:len(p)] == p {
			needAuth = false
			break
		}
	}

	if needsVaultCheck(req.Request) {
		user := s.vaultUser(req.Request)
		if user == nil {
			resp.WriteHeaderAndEntity(http.StatusForbidden, response.NewHeader(http.StatusForbidden))
			return
		}
		req.SetAttribute(constants.VaultUserAttribute, user)
		req.SetAttribute(constants.UserContextAttribute, user.Name)
		chain.ProcessFilter(req, resp)
		return
	}
	if needAuth {
		user := ""
		if users := req.Request.Header.Values(constants.HeaderBflUserKey); len(users) != 0 {
			if !desktopUser(req.Request.Header, constants.Username) {
				log.Warnw("request identity denied",
					"event.name", "identity.denied",
					"error.type", "peer_rejected",
					"http.request.method", req.Request.Method)
				resp.WriteHeaderAndEntity(http.StatusForbidden, response.NewHeader(http.StatusForbidden))
				return
			}
			user = users[0]
		} else {
			tokenStr := req.HeaderParameter(constants.UserAuthorizationTokenKey)
			if tokenStr == "" || len(req.Request.Header.Values(constants.UserAuthorizationTokenKey)) != 1 {
				response.HandleUnauthorized(resp, response.NewTokenValidationError("user not found"))
				return
			}

			claims, err := apiRuntime.ParseToken(tokenStr)
			if err != nil || claims == nil || claims.Username == "" || claims.Username != constants.Username {
				response.HandleUnauthorized(resp, response.NewTokenValidationError("parse token", err))
				return
			}

			user = claims.Username
		}

		req.SetAttribute(constants.UserContextAttribute, user)
	}

	chain.ProcessFilter(req, resp)
}
