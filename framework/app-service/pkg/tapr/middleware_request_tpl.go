package tapr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"text/template"
	"unicode/utf8"
)

const postgresRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlQuote (print .AppName "-postgres") }}
  namespace: {{ yamlQuote .Namespace }}
spec:
  app: {{ yamlQuote .AppName }}
  appNamespace: {{ yamlQuote .AppNamespace }}
  middleware: postgres
  postgreSQL:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - distributed: {{ $v.Distributed }}
      name: {{ yamlQuote $v.Name }}
      {{- if gt (len $v.Extensions) 0 }}
      extensions:
      {{- range $i, $ext := $v.Extensions }}
      - {{ yamlQuote $ext }}
      {{- end }}
      {{- end }}
      {{- if gt (len $v.Scripts) 0 }}
      scripts:
      {{- range $i, $s := $v.Scripts }}
      - {{ yamlQuote $s }}
      {{- end }}
      {{- end }}
      
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlQuote .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlQuote (print .AppName "-" .Namespace "-postgres-password") }}
          key: "password"
	 {{- end }}
    user: {{ yamlQuote .Middleware.Username }}
`

const redisRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlQuote (print .AppName "-redis") }}
  namespace: {{ yamlQuote .Namespace }}
spec:
  app: {{ yamlQuote .AppName }}
  appNamespace: {{ yamlQuote .AppNamespace }}
  middleware: redis
  redis:
    namespace: {{ yamlQuote .Middleware.Namespace }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlQuote .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlQuote (print .AppName "-" .Namespace "-redis-password") }}
          key: "password"
	 {{- end }}
`

const mongodbRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlQuote (print .AppName "-mongodb") }}
  namespace: {{ yamlQuote .Namespace }}
spec:
  app: {{ yamlQuote .AppName }}
  appNamespace: {{ yamlQuote .AppNamespace }}
  middleware: mongodb
  mongodb:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - name: {{ yamlQuote $v.Name }}
	{{- if gt (len $v.Scripts) 0 }}
      scripts:
      {{- range $i, $s := $v.Scripts }}
      - {{ yamlQuote $s }}
      {{- end }}
    {{- end }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlQuote .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlQuote (print .AppName "-" .Namespace "-mongodb-password") }}
          key: "password"
	 {{- end }}
    user: {{ yamlQuote .Middleware.Username }}
`

const mariadbRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlQuote (print .AppName "-mariadb") }}
  namespace: {{ yamlQuote .Namespace }}
spec:
  app: {{ yamlQuote .AppName }}
  appNamespace: {{ yamlQuote .AppNamespace }}
  middleware: mariadb
  mariadb:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - name: {{ yamlQuote $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlQuote .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlQuote (print .AppName "-" .Namespace "-mariadb-password") }}
          key: "password"
     {{- end }}
    user: {{ yamlQuote .Middleware.Username }}
`

const mysqlRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlQuote (print .AppName "-mysql") }}
  namespace: {{ yamlQuote .Namespace }}
spec:
  app: {{ yamlQuote .AppName }}
  appNamespace: {{ yamlQuote .AppNamespace }}
  middleware: mysql
  mysql:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - name: {{ yamlQuote $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlQuote .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlQuote (print .AppName "-" .Namespace "-mysql-password") }}
          key: "password"
     {{- end }}
    user: {{ yamlQuote .Middleware.Username }}
`

const natsRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlQuote (print .AppName "-nats") }}
  namespace: {{ yamlQuote .Namespace }}
spec:
  app: {{ yamlQuote .AppName }}
  appNamespace: {{ yamlQuote .AppNamespace }}
  middleware: nats
  nats:
    user: {{ yamlQuote .Middleware.Username }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlQuote .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlQuote (print .AppName "-" .Namespace "-nats-password") }}
          key: "password"
     {{- end }}
    {{- if gt (len .Middleware.Subjects) 0 }}
    subjects: 
      {{- range $k, $v := .Middleware.Subjects }}
      - name: {{ yamlQuote $v.Name }}
        permission:
          pub: {{ yamlQuote $v.Permission.Pub }}
          sub: {{ yamlQuote $v.Permission.Sub }}
        {{- if gt (len $v.Export) 0 }}
        export:
          {{- range $ek, $ev := $v.Export }}
        - appName: {{ yamlQuote $ev.AppName }}
          pub: {{ yamlQuote $ev.Pub }}
          sub: {{ yamlQuote $ev.Sub }}
          {{- end }}
        {{- end }}
      {{- end }}
    {{- end }}
    {{- if gt (len .Middleware.Refs) 0 }}
    refs: 
      {{- range $k, $v := .Middleware.Refs }}
      - appName: {{ yamlQuote $v.AppName }}
        appNamespace: {{ yamlQuote $v.AppNamespace }}
        subjects:
          {{- range $sk, $sv := $v.Subjects }}
          - name: {{ yamlQuote $sv.Name }}
            pub: {{ yamlQuote $sv.Pub }}
            sub: {{ yamlQuote $sv.Sub }}
          {{- end }}
      {{- end }}
    {{- else }}
    refs: []
    {{- end }}
`

const minioRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlQuote (print .AppName "-minio") }}
  namespace: {{ yamlQuote .Namespace }}
spec:
  app: {{ yamlQuote .AppName }}
  appNamespace: {{ yamlQuote .AppNamespace }}
  middleware: minio
  minio:
    allowNamespaceBuckets: {{ .Middleware.AllowNamespaceBuckets }}
    buckets:
    {{- range $k, $v := .Middleware.Buckets }}
    - name: {{ yamlQuote $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlQuote .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlQuote (print .AppName "-" .Namespace "-minio-password") }}
          key: "password"
	 {{- end }}
    user: {{ yamlQuote .Middleware.Username }}
`

const rabbitmqRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlQuote (print .AppName "-rabbitmq") }}
  namespace: {{ yamlQuote .Namespace }}
spec:
  app: {{ yamlQuote .AppName }}
  appNamespace: {{ yamlQuote .AppNamespace }}
  middleware: rabbitmq
  rabbitmq:
    vhosts:
    {{- range $k, $v := .Middleware.VHosts }}
    - name: {{ yamlQuote $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlQuote .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlQuote (print .AppName "-" .Namespace "-rabbitmq-password") }}
          key: "password"
     {{- end }}
    user: {{ yamlQuote .Middleware.Username }}
`

const elasticsearchRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlQuote (print .AppName "-elasticsearch") }}
  namespace: {{ yamlQuote .Namespace }}
spec:
  app: {{ yamlQuote .AppName }}
  appNamespace: {{ yamlQuote .AppNamespace }}
  middleware: elasticsearch
  elasticsearch:
    allowNamespaceIndexes: {{ .Middleware.AllowNamespaceIndexes }}
    indexes:
    {{- range $k, $v := .Middleware.Indexes }}
    - name: {{ yamlQuote $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlQuote .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlQuote (print .AppName "-" .Namespace "-elasticsearch-password") }}
          key: "password"
     {{- end }}
    user: {{ yamlQuote .Middleware.Username }}
`

const clickHouseRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlQuote (print .AppName "-clickhouse") }}
  namespace: {{ yamlQuote .Namespace }}
spec:
  app: {{ yamlQuote .AppName }}
  appNamespace: {{ yamlQuote .AppNamespace }}
  middleware: clickhouse
  clickhouse:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - name: {{ yamlQuote $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlQuote .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlQuote (print .AppName "-" .Namespace "-clickhouse-password") }}
          key: "password"
     {{- end }}
    user: {{ yamlQuote .Middleware.Username }}
`

type RequestParams struct {
	MiddlewareType MiddlewareType
	AppName        string
	AppNamespace   string
	Namespace      string
	Username       string
	Password       string
	OwnerName      string
	Middleware     *Middleware
}

func GenMiddleRequest(p RequestParams) ([]byte, error) {
	switch p.MiddlewareType {
	case TypePostgreSQL:
		return genPostgresRequest(p)
	case TypeRedis:
		return genRedisRequest(p)
	case TypeMongoDB:
		return genMongodbRequest(p)
	case TypeNats:
		return genNatsRequest(p)
	case TypeMinio:
		return genMinioRequest(p)
	case TypeRabbitMQ:
		return genRabbitMQRequest(p)
	case TypeElasticsearch:
		return genElasticsearchRequest(p)
	case TypeMariaDB:
		return genMariadbRequest(p)
	case TypeMySQL:
		return genMysqlRequest(p)
	case TypeClickHouse:
		return genClickHouseRequest(p)
	default:
		return []byte{}, fmt.Errorf("unsupported middleware type: %s", p.MiddlewareType)
	}
}

// yamlQuote renders s as a JSON string, which is also a valid YAML
// double-quoted scalar. JSON leaves DEL, C1 controls, BOM and U+FFFE/U+FFFF
// unescaped, but YAML parsers reject or fold them, so they are escaped too.
func yamlQuote(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("value is not valid UTF-8")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, r := range strings.TrimSuffix(buf.String(), "\n") {
		if r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0xfeff || r == 0xfffe || r == 0xffff {
			fmt.Fprintf(&b, `\u%04x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String(), nil
}

func renderTemplate(tplStr string, data interface{}) ([]byte, error) {
	tpl, err := template.New("tpl").Funcs(template.FuncMap{
		"yamlQuote": yamlQuote,
	}).Parse(tplStr)
	if err != nil {
		return []byte{}, err
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		return []byte{}, err
	}
	return buf.Bytes(), nil
}

func genPostgresRequest(p RequestParams) ([]byte, error) {
	data := struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *PostgresConfig
	}{
		AppName:      p.AppName,
		AppNamespace: p.AppNamespace,
		Namespace:    p.Namespace,
		Middleware: &PostgresConfig{
			Username:  p.Username,
			Password:  p.Password,
			Databases: p.Middleware.Postgres.Databases,
		},
	}
	return renderTemplate(postgresRequest, data)
}

func genRedisRequest(p RequestParams) ([]byte, error) {
	if len(p.Middleware.Redis.Namespace) == 0 {
		return []byte{}, fmt.Errorf("redis requires at least one namespace/database")
	}
	data := struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *RedisConfig
	}{
		AppName:      p.AppName,
		AppNamespace: p.AppNamespace,
		Namespace:    p.Namespace,
		Middleware: &RedisConfig{
			Password:  p.Password,
			Namespace: p.Middleware.Redis.Namespace,
		},
	}
	return renderTemplate(redisRequest, data)
}

func genMongodbRequest(p RequestParams) ([]byte, error) {
	data := struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *MongodbConfig
	}{
		AppName:      p.AppName,
		AppNamespace: p.AppNamespace,
		Namespace:    p.Namespace,
		Middleware: &MongodbConfig{
			Username:  p.Username,
			Password:  p.Password,
			Databases: p.Middleware.MongoDB.Databases,
		},
	}
	return renderTemplate(mongodbRequest, data)
}

func genMariadbRequest(p RequestParams) ([]byte, error) {
	data := struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *MariaDBConfig
	}{
		AppName:      p.AppName,
		AppNamespace: p.AppNamespace,
		Namespace:    p.Namespace,
		Middleware: &MariaDBConfig{
			Username:  p.Username,
			Password:  p.Password,
			Databases: p.Middleware.MariaDB.Databases,
		},
	}
	return renderTemplate(mariadbRequest, data)
}

func genMysqlRequest(p RequestParams) ([]byte, error) {
	data := struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *MySQLConfig
	}{
		AppName:      p.AppName,
		AppNamespace: p.AppNamespace,
		Namespace:    p.Namespace,
		Middleware: &MySQLConfig{
			Username:  p.Username,
			Password:  p.Password,
			Databases: p.Middleware.MySQL.Databases,
		},
	}
	return renderTemplate(mysqlRequest, data)
}

func genNatsRequest(p RequestParams) ([]byte, error) {
	if p.Middleware.Nats == nil {
		return []byte{}, fmt.Errorf("natsConfig cannot be nil for NATS middleware request")
	}

	p.Middleware.Nats.Username = p.Username
	p.Middleware.Nats.Password = p.Password

	data := struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *NatsConfig
	}{
		AppName:      p.AppName,
		AppNamespace: p.AppNamespace,
		Namespace:    p.Namespace,
		Middleware:   p.Middleware.Nats,
	}
	return renderTemplate(natsRequest, data)
}

func genMinioRequest(p RequestParams) ([]byte, error) {
	data := struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *MinioConfig
	}{
		AppName:      p.AppName,
		AppNamespace: p.AppNamespace,
		Namespace:    p.Namespace,
		Middleware: &MinioConfig{
			Username:              p.Username,
			Password:              p.Password,
			Buckets:               p.Middleware.Minio.Buckets,
			AllowNamespaceBuckets: p.Middleware.Minio.AllowNamespaceBuckets,
		},
	}
	return renderTemplate(minioRequest, data)
}

func genRabbitMQRequest(p RequestParams) ([]byte, error) {
	data := struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *RabbitMQConfig
	}{
		AppName:      p.AppName,
		AppNamespace: p.AppNamespace,
		Namespace:    p.Namespace,
		Middleware: &RabbitMQConfig{
			Username: p.Username,
			Password: p.Password,
			VHosts:   p.Middleware.RabbitMQ.VHosts,
		},
	}
	return renderTemplate(rabbitmqRequest, data)
}

func genElasticsearchRequest(p RequestParams) ([]byte, error) {
	data := struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *ElasticsearchConfig
	}{
		AppName:      p.AppName,
		AppNamespace: p.AppNamespace,
		Namespace:    p.Namespace,
		Middleware: &ElasticsearchConfig{
			Username:              p.Username,
			Password:              p.Password,
			Indexes:               p.Middleware.Elasticsearch.Indexes,
			AllowNamespaceIndexes: p.Middleware.Elasticsearch.AllowNamespaceIndexes,
		},
	}
	return renderTemplate(elasticsearchRequest, data)
}

func genClickHouseRequest(p RequestParams) ([]byte, error) {
	data := struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *ClickHouseConfig
	}{
		AppName:      p.AppName,
		AppNamespace: p.AppNamespace,
		Namespace:    p.Namespace,
		Middleware: &ClickHouseConfig{
			Username:  p.Username,
			Password:  p.Password,
			Databases: p.Middleware.ClickHouse.Databases,
		},
	}
	return renderTemplate(clickHouseRequest, data)
}
