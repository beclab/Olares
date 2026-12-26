package app_service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"bytetrade.io/web3os/bfl/pkg/constants"
	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	ctrl "sigs.k8s.io/controller-runtime"

	"k8s.io/klog/v2"
)

func (c *Client) fetchAppInfoFromAppService(appname, token string) (map[string]interface{}, error) {
	appServiceHost := os.Getenv(AppServiceHostEnv)
	appServicePort := os.Getenv(AppServicePortEnv)
	urlStr := fmt.Sprintf(AppServiceGetURLTempl, appServiceHost, appServicePort, appname)

	return c.doHttpGetOne(urlStr, token)
}

func (c *Client) getAppInfoFromData(data map[string]interface{}) (*AppInfo, error) {
	appSpec, ok := data["spec"].(map[string]interface{})
	if !ok {
		klog.Error("get app info error: ", data)
		return nil, errors.New("app info is invalid")
	}

	return &AppInfo{
		ID:             genAppID(appSpec),
		Name:           appSpec["name"].(string),
		Namespace:      appSpec["namespace"].(string),
		DeploymentName: appSpec["deployment"].(string),
		Owner:          appSpec["owner"].(string)}, nil
}

func (c *Client) getAppListFromData(apps []appv1.Application) ([]*AppInfo, error) {

	var res []*AppInfo
	for _, app := range apps {
		var appEntrances []Entrance
		var appSharedEntrances []Entrance
		appPorts := make([]ServicePort, 0)
		appACLs := make([]ACL, 0)

		appSpec := app.Spec

		isSysApp := appSpec.IsSysApp

		// get app settings to filter system service not to list
		var title, target, state, requiredGPU, defaultThirdLevelDomainConfig string
		isClusterScoped, mobileSupported := false, false
		settingsMap := appSpec.Settings
		if settingsMap != nil {
			if _, ok := settingsMap["system_service"]; ok {
				// It is the system service, not app
				continue
			}

			if t, ok := settingsMap["title"]; ok {
				title = t
			}
			if t, ok := settingsMap["clusterScoped"]; ok && t == "true" {
				isClusterScoped = true
			}
			if t, ok := settingsMap["defaultThirdLevelDomainConfig"]; ok {
				defaultThirdLevelDomainConfig = t
			}

			if t, ok := settingsMap["target"]; ok {
				target = t
			}
			if t, ok := settingsMap["mobileSupported"]; ok && t == "true" {
				mobileSupported = true
			}
			if t, ok := settingsMap["requiredGPU"]; ok {
				requiredGPU = t
			}
		}

		entranceStatusesMap := make(map[string]appv1.EntranceStatus)
		state = app.Status.State
		for _, es := range app.Status.EntranceStatuses {
			entranceStatusesMap[es.Name] = es
		}
		klog.Infof("entranceStatusesMap: %v", entranceStatusesMap)

		for _, entrance := range appSpec.Entrances {
			var appEntrance Entrance
			appEntrance.Name = entrance.Name
			appEntrance.Title = entrance.Title
			appEntrance.Icon = entrance.Icon
			appEntrance.Type = entrance.Type
			appEntrance.Port = entrance.Port
			if entrance.Invisible {
				appEntrance.Invisible = true
			}
			appEntrance.AuthLevel = entrance.AuthLevel
			if entrance.OpenMethod != "" {
				appEntrance.OpenMethod = entrance.OpenMethod
			} else {
				appEntrance.OpenMethod = "default"
			}
			if t, ok := entranceStatusesMap[appEntrance.Name]; ok {
				appEntrance.State = t.State.String()
				appEntrance.Reason = t.Reason
				appEntrance.Message = t.Message
			} else {
				appEntrance.State = state
			}

			appEntrances = append(appEntrances, appEntrance)
		}

		for _, entrance := range appSpec.SharedEntrances {
			var appEntrance Entrance
			appEntrance.Name = entrance.Name
			appEntrance.URL = entrance.URL
			appEntrance.Title = entrance.Title
			appEntrance.Icon = entrance.Icon
			if entrance.Invisible {
				appEntrance.Invisible = true
			}
			appEntrance.AuthLevel = entrance.AuthLevel
			// appEntrance.State = state

			appSharedEntrances = append(appSharedEntrances, appEntrance)
		}

		for _, p := range appSpec.Ports {
			var appPort ServicePort
			appPort.ExposePort = p.ExposePort
			appPort.Host = p.Host
			appPort.Name = p.Name
			appPort.Port = p.Port
			appPort.Protocol = p.Protocol
			appPorts = append(appPorts, appPort)
		}

		for _, a := range appSpec.TailScaleACLs {
			var tailscaleACL ACL
			tailscaleACL.Action = a.Action
			if a.Src != nil {
				src := make([]string, 0)
				src = append(src, a.Src...)
				tailscaleACL.Src = src
			}
			tailscaleACL.Proto = a.Proto
			if a.Dst != nil {
				dst := make([]string, 0)
				dst = append(dst, a.Dst...)
				tailscaleACL.Dst = dst
			}
			appACLs = append(appACLs, tailscaleACL)
		}

		res = append(res, &AppInfo{
			ID:                            appSpec.Appid,
			Name:                          appSpec.Name,
			RawAppName:                    appSpec.RawAppName,
			Namespace:                     appSpec.Namespace,
			DeploymentName:                appSpec.DeploymentName,
			Owner:                         appSpec.Owner,
			Icon:                          appSpec.Icon,
			Title:                         title,
			Target:                        target,
			Entrances:                     appEntrances,
			Ports:                         appPorts,
			TailScaleACLs:                 appACLs,
			State:                         state,
			IsSysApp:                      isSysApp,
			IsClusterScoped:               isClusterScoped,
			MobileSupported:               mobileSupported,
			RequiredGpu:                   requiredGPU,
			DefaultThirdLevelDomainConfig: defaultThirdLevelDomainConfig,
			SharedEntrances:               appSharedEntrances,
			IsShared:                      app.Labels["app.bytetrade.io/app-shared"] == "true",
			ClonedFrom:                    app.Labels["app.bytetrade.io/app-cloned-from"],
		})

	}

	return res, nil

}

// The mesh branch authenticates the launcher, never a browser or Kubernetes
// credential. Pin both the destination and its service account on every call.
func (c *Client) send(req *http.Request, token string) (*http.Response, error) {
	if enabled, mesh := os.LookupEnv("TRAFFIC_BFL_LIST"); mesh {
		u := req.URL
		if enabled != "true" || constants.Username == "" || os.Getenv("OLARES_MESH_NAMESPACE") != "os-mesh" ||
			u.Scheme != "http" || u.Host != "app-service.os-framework.svc.cluster.local:6755" || u.User != nil ||
			!strings.HasPrefix(u.Path, "/app-service/v1/tenant/") || path.Clean(u.Path) != u.Path || u.EscapedPath() != u.Path ||
			u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return nil, errors.New("invalid mesh app-service request")
		}
		req.Header.Set("L5d-Require-Id", "app-service.os-framework.serviceaccount.identity.os-mesh.cluster.local")
		if c.user != "" {
			req.Header.Set(constants.HeaderBflUserKey, c.user)
		}
		direct := http.Client{Timeout: c.httpClient.Timeout, Transport: c.httpClient.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		return direct.Do(req)
	}
	req, err := c.addTokenHeader(req, token)
	if err != nil {
		return nil, err
	}
	return c.httpClient.Do(req)
}

func (c *Client) addTokenHeader(req *http.Request, token string) (*http.Request, error) {
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	if len(token) > 0 {
		req.Header.Add(constants.UserAuthorizationTokenKey, token)
	} else {
		config, err := ctrl.GetConfig()
		if err != nil {
			klog.Error("get kube config error: ", err)
			return nil, err
		}

		req.Header.Add("Authorization", "Bearer "+config.BearerToken)
	}

	return req, nil
}

func (c *Client) doHttpGetResponse(urlStr, token string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, err
	}
	return c.sendChecked(req, token)
}

func (c *Client) sendChecked(req *http.Request, token string) (*http.Response, error) {
	resp, err := c.send(req, token)
	if err != nil || resp.StatusCode == http.StatusOK {
		return resp, err
	}
	defer resp.Body.Close()
	if _, mesh := os.LookupEnv("TRAFFIC_BFL_LIST"); mesh {
		return nil, fmt.Errorf("app-service returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("response error, code %d, msg: %s", resp.StatusCode, string(body))
}

func (c *Client) readHttpResponse(resp *http.Response) (map[string]interface{}, error) {
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	app := make(map[string]interface{}) // simple get. TODO: application struct
	err = json.Unmarshal(data, &app)
	if err != nil {
		return nil, fmt.Errorf("decode app-service response: %w", err)
	}

	return app, nil

}

func (c *Client) readHttpResponseList(resp *http.Response) ([]map[string]interface{}, error) {
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var apps []map[string]interface{} // simple get. TODO: application struct
	err = json.Unmarshal(data, &apps)
	if err != nil {
		return nil, fmt.Errorf("decode app-service response: %w", err)
	}

	return apps, nil
}

func (c *Client) doHttpGetOne(urlStr, token string) (map[string]interface{}, error) {
	resp, err := c.doHttpGetResponse(urlStr, token)
	if err != nil {
		return nil, err
	}

	return c.readHttpResponse(resp)
}

func (c *Client) doHttpGetList(urlStr, token string) ([]map[string]interface{}, error) {
	resp, err := c.doHttpGetResponse(urlStr, token)
	if err != nil {
		return nil, err
	}

	return c.readHttpResponseList(resp)
}

func applicationList(resp *http.Response, err error) ([]appv1.Application, error) {
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("application list returned status %d", resp.StatusCode)
	}
	var apps []appv1.Application
	decoder := json.NewDecoder(resp.Body)
	if decoder.Decode(&apps) != nil || apps == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid application list")
	}
	return apps, nil
}

func (c *Client) doHttpPost(urlStr, token string, bodydata interface{}) (map[string]interface{}, error) {
	var data io.Reader
	if bodydata != nil {
		jsonData, err := json.Marshal(bodydata)
		if err != nil {
			return nil, errors.New("body data parse error")
		}

		data = bytes.NewBuffer(jsonData)
	}

	req, err := http.NewRequest(http.MethodPost, urlStr, data)
	if err != nil {
		return nil, err
	}
	req.Header.Add("content-type", "application/json")
	resp, err := c.sendChecked(req, token)
	if err != nil {
		return nil, err
	}
	return c.readHttpResponse(resp)
}

func stringOrEmpty(value interface{}) string {
	if value == nil {
		return ""
	}

	return value.(string)
}

// TODO: get app listing id
func genAppID(appSpec map[string]interface{}) string {
	return appSpec["appid"].(string)
}
