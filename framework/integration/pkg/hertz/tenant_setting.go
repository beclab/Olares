package hertz

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/go-resty/resty/v2"
	"integration/pkg/constant"
	"integration/pkg/hertz/biz/model/api/infisical"
)

var settingsReader = resty.New().SetTransport(&http.Transport{}).SetTimeout(10 * time.Second).SetRedirectPolicy(resty.NoRedirectPolicy())

// The middleware binds the URL tenant to the reviewed token and mTLS peer.
// The caller supplies only an object name, never a workspace or a secret key.
func tenantSetting(ctx context.Context, c *app.RequestContext) {
	var req struct {
		Name string `json:"name"`
	}
	tenant := c.Param("tenant")
	if len(c.URI().QueryString()) != 0 || json.Unmarshal(c.Request.Body(), &req) != nil || req.Name == "" || len(req.Name) > 512 || strings.ContainsAny(req.Name, "\x00\r\n") {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	space := strings.HasSuffix(string(c.Path()), "/space-account")
	key := "settings-backup-" + req.Name
	if space {
		key = "integration-account:space:" + req.Name
	}
	var secret infisical.InfisicalResp
	resp, err := settingsReader.R().SetContext(ctx).
		SetHeader("X-Bfl-User", tenant).
		SetHeader("l5d-require-id", "infisical-sa.os-protected.serviceaccount.identity.os-mesh.cluster.local").
		SetBody(map[string]string{"name": key, "env": constant.DefaultEnvironment}).
		SetResult(&secret).Post(constant.InfisicalAddr + ":" + constant.InfisicalPort + "/RetrieveSecret?workspace=settings")
	if err != nil || resp.StatusCode() != http.StatusOK || secret.Code != 0 || secret.Data.Name != key || secret.Data.Value == "" {
		c.AbortWithStatus(http.StatusBadGateway)
		return
	}
	c.Header("Cache-Control", "no-store")
	if space {
		var account struct {
			AccessToken string `json:"access_token"`
			UserID      string `json:"userid"`
		}
		if json.Unmarshal([]byte(secret.Data.Value), &account) != nil || account.AccessToken == "" || account.UserID == "" {
			c.AbortWithStatus(http.StatusBadGateway)
			return
		}
		c.JSON(http.StatusOK, map[string]any{"code": 0, "data": map[string]any{"raw_data": account}})
		return
	}
	c.JSON(http.StatusOK, map[string]any{"code": 0, "data": map[string]string{"value": secret.Data.Value}})
}
