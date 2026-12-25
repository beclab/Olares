package tapr

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/internal/meshhttp"
	"github.com/emicklei/go-restful/v3"
	"github.com/go-resty/resty/v2"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
)

// MiddlewareType represents the type of middleware.
type MiddlewareType string

// describes the type of middleware support.
const (
	// TypePostgreSQL indicates the middleware is postgresql.
	TypePostgreSQL MiddlewareType = "postgres"
	// TypeMongoDB indicates the middleware is mongodb.
	TypeMongoDB MiddlewareType = "mongodb"
	// TypeRedis indicates the middleware is redis.
	TypeRedis MiddlewareType = "redis"
	// TypeNats indicates the middleware is nats
	TypeNats MiddlewareType = "nats"

	// TypeMinio indicates the middleware is minio
	TypeMinio MiddlewareType = "minio"

	// TypeRabbitMQ indicates the middleware is rabbitmq
	TypeRabbitMQ MiddlewareType = "rabbitmq"

	// TypeElasticsearch indicates the middleware is elasticsearch
	TypeElasticsearch MiddlewareType = "elasticsearch"

	// TypeMariaDB indicates the middleware is mariadb
	TypeMariaDB MiddlewareType = "mariadb"

	// TypeMySQL indicates the middleware is mysql
	TypeMySQL MiddlewareType = "mysql"

	// TypeClickHouse indicates the middleware is ClickHouse
	TypeClickHouse MiddlewareType = "clickhouse"
)

func (mr MiddlewareType) String() string {
	return string(mr)
}

// MiddlewareReq represents a request for a middleware.
type MiddlewareReq struct {
	App          string         `json:"app"`
	AppNamespace string         `json:"appNamespace"`
	Namespace    string         `json:"namespace"`
	Middleware   MiddlewareType `json:"middleware"`
}

// MetaInfo represents middleware meta info.
type MetaInfo struct {
	Name      string `json:"name,omitempty"`
	Namespace string `json:"namespace,omitempty"`
}

// MiddlewareRequestInfo contains information for middlewarerequest.
type MiddlewareRequestInfo struct {
	MetaInfo
	App       MetaInfo   `json:"app"`
	UserName  string     `json:"username,omitempty"`
	Password  string     `json:"password"`
	Type      string     `json:"type"`
	Databases []Database `json:"databases,omitempty"`
	Buckets   []Bucket   `json:"buckets,omitempty"`
}

type MiddlewareRequestResp struct {
	MiddlewareRequestInfo
	Host         string            `json:"host"`
	Port         int32             `json:"port"`
	Indexes      map[string]string `json:"indexes"`
	Databases    map[string]string `json:"databases"`
	Buckets      map[string]string `json:"buckets"`
	Vhosts       map[string]string `json:"vhosts"`
	Subjects     map[string]string `json:"subjects"`
	Refs         map[string]string `json:"refs"`
	BucketPrefix string            `json:"bucketPrefix"`
	IndexPrefix  string            `json:"indexPrefix"`
}

type Resp struct {
	Code int                    `json:"code"`
	Data *MiddlewareRequestResp `json:"data"`
}

func middlewareResult(status int, body []byte, request MiddlewareReq) (*MiddlewareRequestResp, error) {
	if status != 200 {
		return nil, fmt.Errorf("middleware request failed (HTTP %d)", status)
	}
	var result Resp
	if json.Unmarshal(body, &result) != nil || result.Code != 200 || result.Data == nil {
		return nil, errors.New("invalid middleware response")
	}
	d := result.Data
	if d.App.Name != "" && d.App.Name != request.App || d.App.Namespace != "" && d.App.Namespace != request.AppNamespace ||
		d.Namespace != "" && d.Namespace != request.Namespace || d.Type != "" && d.Type != string(request.Middleware) {
		return nil, errors.New("middleware response does not match request")
	}
	return d, nil
}

// Apply middlewarerequest, get response and set values.
func Apply(middleware *Middleware, kubeConfig *rest.Config, appName, appNamespace,
	namespace, ownerName string, vals map[string]interface{}) error {
	if middleware == nil {
		return nil
	}
	if len(validation.IsDNS1123Label(ownerName)) != 0 || (namespace != "os-platform" && namespace != "user-system-"+ownerName) || appNamespace == "" || appName == "" {
		return errors.New("invalid middleware request scope")
	}
	client := meshhttp.New("middleware-operator", "os-platform")
	client.SetRetryCount(3)
	client.SetRetryWaitTime(1 * time.Second)
	client.AddRetryCondition(func(r *resty.Response, err error) bool {
		if r == nil {
			return false
		}
		statusCode := r.StatusCode()
		return statusCode == 404 || statusCode == 429 || statusCode >= 500
	})
	getMiddlewareRequest := func(middlewareType MiddlewareType) (*MiddlewareRequestResp, error) {
		url := "http://middleware-service.os-platform/middleware/v1/request/info"
		request := MiddlewareReq{
			App:          appName,
			AppNamespace: appNamespace,
			Namespace:    namespace,
			Middleware:   middlewareType,
		}
		resp, err := client.SetTimeout(1*time.Second).R().
			SetHeader(restful.HEADER_ContentType, restful.MIME_JSON).
			SetHeader(constants.BflUserKey, ownerName).
			SetBody(request).Post(url)
		if err != nil {
			return nil, errors.New("middleware receiver unavailable")
		}
		return middlewareResult(resp.StatusCode(), resp.Body(), request)
	}

	if middleware.Postgres != nil {
		username := fmt.Sprintf("%s_%s_%s", middleware.Postgres.Username, ownerName, appName)
		username = strings.ReplaceAll(username, "-", "_")
		err := process(kubeConfig, appName, appNamespace, namespace, username, TypePostgreSQL, ownerName, middleware)
		if err != nil {
			return err
		}
		resp, err := getMiddlewareRequest(TypePostgreSQL)
		if err != nil {
			return err
		}
		vals["postgres"] = map[string]interface{}{
			"host":      resp.Host,
			"port":      resp.Port,
			"username":  resp.UserName,
			"password":  resp.Password,
			"databases": resp.Databases,
		}
	}

	if middleware.Redis != nil {
		username := ""
		err := process(kubeConfig, appName, appNamespace, namespace, username, TypeRedis, ownerName, middleware)
		if err != nil {
			return err
		}
		resp, err := getMiddlewareRequest(TypeRedis)
		if err != nil {
			return err
		}
		vals["redis"] = map[string]interface{}{
			"host":       resp.Host,
			"port":       resp.Port,
			"password":   resp.Password,
			"namespaces": resp.Databases,
		}
	}

	if middleware.MongoDB != nil {
		username := fmt.Sprintf("%s-%s-%s", middleware.MongoDB.Username, ownerName, appName)
		err := process(kubeConfig, appName, appNamespace, namespace, username, TypeMongoDB, ownerName, middleware)
		if err != nil {
			return err
		}
		resp, err := getMiddlewareRequest(TypeMongoDB)
		if err != nil {
			return err
		}
		vals["mongodb"] = map[string]interface{}{
			"host":      resp.Host,
			"port":      resp.Port,
			"username":  resp.UserName,
			"password":  resp.Password,
			"databases": resp.Databases,
		}
	}
	if middleware.Minio != nil {
		username := fmt.Sprintf("%s-%s-%s", middleware.Minio.Username, ownerName, appName)
		err := process(kubeConfig, appName, appNamespace, namespace, username, TypeMinio, ownerName, middleware)
		if err != nil {
			return err
		}

		resp, err := getMiddlewareRequest(TypeMinio)
		if err != nil {
			return err
		}
		vals["minio"] = map[string]interface{}{
			"host":         resp.Host,
			"port":         resp.Port,
			"username":     resp.UserName,
			"password":     resp.Password,
			"buckets":      resp.Buckets,
			"bucketPrefix": resp.BucketPrefix,
		}
	}
	if middleware.RabbitMQ != nil {
		username := fmt.Sprintf("%s-%s-%s", middleware.RabbitMQ.Username, ownerName, appName)
		err := process(kubeConfig, appName, appNamespace, namespace, username, TypeRabbitMQ, ownerName, middleware)
		if err != nil {
			return err
		}
		resp, err := getMiddlewareRequest(TypeRabbitMQ)
		if err != nil {
			klog.Errorf("failed to get rabbitmq middleware request info %v", err)
			return err
		}
		vals["rabbitmq"] = map[string]interface{}{
			"host":     resp.Host,
			"port":     resp.Port,
			"username": resp.UserName,
			"password": resp.Password,
			"vhosts":   resp.Vhosts,
		}
	}

	if middleware.Elasticsearch != nil {
		username := fmt.Sprintf("%s-%s-%s", middleware.Elasticsearch.Username, ownerName, appName)
		err := process(kubeConfig, appName, appNamespace, namespace, username, TypeElasticsearch, ownerName, middleware)
		if err != nil {
			return err
		}
		resp, err := getMiddlewareRequest(TypeElasticsearch)
		if err != nil {
			klog.Errorf("failed to get elasticsearch middleware request info %v", err)
			return err
		}
		vals["elasticsearch"] = map[string]interface{}{
			"host":        resp.Host,
			"port":        resp.Port,
			"username":    resp.UserName,
			"password":    resp.Password,
			"indexes":     resp.Indexes,
			"indexPrefix": resp.IndexPrefix,
		}
	}

	if middleware.Nats != nil {
		username := fmt.Sprintf("%s-%s", middleware.Nats.Username, appNamespace)
		err := process(kubeConfig, appName, appNamespace, namespace, username, TypeNats, ownerName, middleware)
		if err != nil {
			return err
		}
		resp, err := getMiddlewareRequest(TypeNats)
		if err != nil {
			return err
		}
		vals["nats"] = map[string]interface{}{
			"host":     resp.Host,
			"port":     resp.Port,
			"username": resp.UserName,
			"password": resp.Password,
			"subjects": resp.Subjects,
			"refs":     resp.Refs,
		}
	}

	if middleware.MariaDB != nil {
		username := fmt.Sprintf("%s-%s-%s", middleware.MariaDB.Username, ownerName, appName)
		err := process(kubeConfig, appName, appNamespace, namespace, username, TypeMariaDB, ownerName, middleware)
		if err != nil {
			return err
		}
		resp, err := getMiddlewareRequest(TypeMariaDB)
		if err != nil {
			klog.Errorf("failed to get mariadb middleware request info %v", err)
			return err
		}
		vals["mariadb"] = map[string]interface{}{
			"host":      resp.Host,
			"port":      resp.Port,
			"username":  resp.UserName,
			"password":  resp.Password,
			"databases": resp.Databases,
		}
	}

	if middleware.MySQL != nil {
		username := fmt.Sprintf("%s-%s-%s", middleware.MySQL.Username, ownerName, appName)
		err := process(kubeConfig, appName, appNamespace, namespace, username, TypeMySQL, ownerName, middleware)
		if err != nil {
			return err
		}
		resp, err := getMiddlewareRequest(TypeMySQL)
		if err != nil {
			klog.Errorf("failed to get mysql middleware request info %v", err)
			return err
		}
		vals["mysql"] = map[string]interface{}{
			"host":      resp.Host,
			"port":      resp.Port,
			"username":  resp.UserName,
			"password":  resp.Password,
			"databases": resp.Databases,
		}
	}
	if middleware.ClickHouse != nil {
		username := fmt.Sprintf("%s-%s-%s", middleware.ClickHouse.Username, ownerName, appName)
		err := process(kubeConfig, appName, appNamespace, namespace, username, TypeClickHouse, ownerName, middleware)
		if err != nil {
			return err
		}
		resp, err := getMiddlewareRequest(TypeClickHouse)
		if err != nil {
			klog.Errorf("failed to get clickHouse middleware request info %v", err)
			return err
		}
		vals["clickhouse"] = map[string]interface{}{
			"host":      resp.Host,
			"port":      resp.Port,
			"username":  resp.UserName,
			"password":  resp.Password,
			"databases": resp.Databases,
		}
	}

	return nil
}

func process(kubeConfig *rest.Config, appName, appNamespace, namespace, username string,
	middlewareType MiddlewareType, ownerName string, middleware *Middleware) error {
	params := RequestParams{
		MiddlewareType: middlewareType,
		AppName:        appName,
		AppNamespace:   appNamespace,
		Namespace:      namespace,
		Username:       username,
		OwnerName:      ownerName,
		Middleware:     middleware,
	}
	password, err := getPassword(middleware, middlewareType)
	if err != nil {
		klog.Error(err)
		return err
	}
	params.Password = password
	request, err := GenMiddleRequest(params)
	if err != nil {
		klog.Errorf("Failed to generate middleware request from template middlewareType=%s err=%v", middlewareType, err)
		return err
	}
	if len(params.Password) == 0 {
		err = CreateOrUpdateSecret(kubeConfig, appName, namespace, middlewareType)
		if err != nil {
			klog.Errorf("create secret:appname: %s,namespace:%s, middlewareType:%s,err: %v", appName, namespace, middlewareType, err)
			return err
		}
		klog.Infof("create secret:appname: %s,namespace:%s, middlewareType:%s", appName, namespace, middlewareType)
	}
	_, err = CreateOrUpdateMiddlewareRequest(kubeConfig, namespace, ownerName, request)
	if err != nil {
		klog.Errorf("Failed to create or update middleware request middlewareType=%s err=%v", middlewareType, err)
		return err
	}
	return nil
}

func getPassword(middleware *Middleware, middlewareType MiddlewareType) (string, error) {
	switch middlewareType {
	case TypePostgreSQL:
		return middleware.Postgres.Password, nil
	case TypeRedis:
		return middleware.Redis.Password, nil
	case TypeMongoDB:
		return middleware.MongoDB.Password, nil
	case TypeNats:
		return middleware.Nats.Password, nil
	case TypeMinio:
		return middleware.Minio.Password, nil
	case TypeRabbitMQ:
		return middleware.RabbitMQ.Password, nil
	case TypeElasticsearch:
		return middleware.Elasticsearch.Password, nil
	case TypeMariaDB:
		return middleware.MariaDB.Password, nil
	case TypeMySQL:
		return middleware.MySQL.Password, nil
	case TypeClickHouse:
		return middleware.ClickHouse.Password, nil
	}
	return "", fmt.Errorf("unsupported middleware type %v", middlewareType)
}
