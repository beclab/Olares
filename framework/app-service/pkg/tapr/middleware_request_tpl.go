package tapr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"text/template"
	"unicode/utf8"

	sigsyaml "sigs.k8s.io/yaml"
)

const postgresRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlValue (print .AppName "-postgres") }}
  namespace: {{ yamlValue .Namespace }}
spec:
  app: {{ yamlValue .AppName }}
  appNamespace: {{ yamlValue .AppNamespace }}
  middleware: postgres
  postgreSQL:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - distributed: {{ $v.Distributed }}
      name: {{ yamlValue $v.Name }}
      {{- if gt (len $v.Extensions) 0 }}
      extensions:
      {{- range $i, $ext := $v.Extensions }}
      - {{ yamlValue $ext }}
      {{- end }}
      {{- end }}
      {{- if gt (len $v.Scripts) 0 }}
      scripts:
      {{- range $i, $s := $v.Scripts }}
      - {{ yamlScript $s }}
      {{- end }}
      {{- end }}
      
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlValue .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlValue (print .AppName "-" .Namespace "-postgres-password") }}
          key: "password"
	 {{- end }}
    user: {{ yamlValue .Middleware.Username }}
`

const redisRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlValue (print .AppName "-redis") }}
  namespace: {{ yamlValue .Namespace }}
spec:
  app: {{ yamlValue .AppName }}
  appNamespace: {{ yamlValue .AppNamespace }}
  middleware: redis
  redis:
    namespace: {{ yamlValue .Middleware.Namespace }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlValue .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlValue (print .AppName "-" .Namespace "-redis-password") }}
          key: "password"
	 {{- end }}
`

const mongodbRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlValue (print .AppName "-mongodb") }}
  namespace: {{ yamlValue .Namespace }}
spec:
  app: {{ yamlValue .AppName }}
  appNamespace: {{ yamlValue .AppNamespace }}
  middleware: mongodb
  mongodb:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - name: {{ yamlValue $v.Name }}
	{{- if gt (len $v.Scripts) 0 }}
      scripts:
      {{- range $i, $s := $v.Scripts }}
      - {{ yamlScript $s }}
      {{- end }}
    {{- end }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlValue .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlValue (print .AppName "-" .Namespace "-mongodb-password") }}
          key: "password"
	 {{- end }}
    user: {{ yamlValue .Middleware.Username }}
`

const mariadbRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlValue (print .AppName "-mariadb") }}
  namespace: {{ yamlValue .Namespace }}
spec:
  app: {{ yamlValue .AppName }}
  appNamespace: {{ yamlValue .AppNamespace }}
  middleware: mariadb
  mariadb:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - name: {{ yamlValue $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlValue .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlValue (print .AppName "-" .Namespace "-mariadb-password") }}
          key: "password"
     {{- end }}
    user: {{ yamlValue .Middleware.Username }}
`

const mysqlRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlValue (print .AppName "-mysql") }}
  namespace: {{ yamlValue .Namespace }}
spec:
  app: {{ yamlValue .AppName }}
  appNamespace: {{ yamlValue .AppNamespace }}
  middleware: mysql
  mysql:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - name: {{ yamlValue $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlValue .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlValue (print .AppName "-" .Namespace "-mysql-password") }}
          key: "password"
     {{- end }}
    user: {{ yamlValue .Middleware.Username }}
`

const natsRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlValue (print .AppName "-nats") }}
  namespace: {{ yamlValue .Namespace }}
spec:
  app: {{ yamlValue .AppName }}
  appNamespace: {{ yamlValue .AppNamespace }}
  middleware: nats
  nats:
    user: {{ yamlValue .Middleware.Username }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlValue .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlValue (print .AppName "-" .Namespace "-nats-password") }}
          key: "password"
     {{- end }}
    {{- if gt (len .Middleware.Subjects) 0 }}
    subjects: 
      {{- range $k, $v := .Middleware.Subjects }}
      - name: {{ yamlValue $v.Name }}
        permission:
          pub: {{ yamlValue $v.Permission.Pub }}
          sub: {{ yamlValue $v.Permission.Sub }}
        {{- if gt (len $v.Export) 0 }}
        export:
          {{- range $ek, $ev := $v.Export }}
        - appName: {{ yamlValue $ev.AppName }}
          pub: {{ yamlValue $ev.Pub }}
          sub: {{ yamlValue $ev.Sub }}
          {{- end }}
        {{- end }}
      {{- end }}
    {{- end }}
    {{- if gt (len .Middleware.Refs) 0 }}
    refs: 
      {{- range $k, $v := .Middleware.Refs }}
      - appName: {{ yamlValue $v.AppName }}
        appNamespace: {{ yamlValue $v.AppNamespace }}
        subjects:
          {{- range $sk, $sv := $v.Subjects }}
          - name: {{ yamlValue $sv.Name }}
            pub: {{ yamlValue $sv.Pub }}
            sub: {{ yamlValue $sv.Sub }}
          {{- end }}
      {{- end }}
    {{- else }}
    refs: []
    {{- end }}
`

const minioRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlValue (print .AppName "-minio") }}
  namespace: {{ yamlValue .Namespace }}
spec:
  app: {{ yamlValue .AppName }}
  appNamespace: {{ yamlValue .AppNamespace }}
  middleware: minio
  minio:
    allowNamespaceBuckets: {{ .Middleware.AllowNamespaceBuckets }}
    buckets:
    {{- range $k, $v := .Middleware.Buckets }}
    - name: {{ yamlValue $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlValue .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlValue (print .AppName "-" .Namespace "-minio-password") }}
          key: "password"
	 {{- end }}
    user: {{ yamlValue .Middleware.Username }}
`

const rabbitmqRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlValue (print .AppName "-rabbitmq") }}
  namespace: {{ yamlValue .Namespace }}
spec:
  app: {{ yamlValue .AppName }}
  appNamespace: {{ yamlValue .AppNamespace }}
  middleware: rabbitmq
  rabbitmq:
    vhosts:
    {{- range $k, $v := .Middleware.VHosts }}
    - name: {{ yamlValue $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlValue .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlValue (print .AppName "-" .Namespace "-rabbitmq-password") }}
          key: "password"
     {{- end }}
    user: {{ yamlValue .Middleware.Username }}
`

const elasticsearchRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlValue (print .AppName "-elasticsearch") }}
  namespace: {{ yamlValue .Namespace }}
spec:
  app: {{ yamlValue .AppName }}
  appNamespace: {{ yamlValue .AppNamespace }}
  middleware: elasticsearch
  elasticsearch:
    allowNamespaceIndexes: {{ .Middleware.AllowNamespaceIndexes }}
    indexes:
    {{- range $k, $v := .Middleware.Indexes }}
    - name: {{ yamlValue $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlValue .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlValue (print .AppName "-" .Namespace "-elasticsearch-password") }}
          key: "password"
     {{- end }}
    user: {{ yamlValue .Middleware.Username }}
`

const clickHouseRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ yamlValue (print .AppName "-clickhouse") }}
  namespace: {{ yamlValue .Namespace }}
spec:
  app: {{ yamlValue .AppName }}
  appNamespace: {{ yamlValue .AppNamespace }}
  middleware: clickhouse
  clickhouse:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - name: {{ yamlValue $v.Name }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ yamlValue .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ yamlValue (print .AppName "-" .Namespace "-clickhouse-password") }}
          key: "password"
     {{- end }}
    user: {{ yamlValue .Middleware.Username }}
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

// The templates used to write values as plain YAML scalars and scripts as
// single-quoted scalars, so YAML trimmed, unquoted or unescaped some of them.
// yamlValue and yamlScript decode a value the way that form did at the same
// column and quote the result, so values that worked keep their meaning. A
// value that did not decode to a single string there is kept verbatim.

func yamlValue(col int, item bool, s string) (string, error) {
	return yamlQuote(legacyScalar(col, item, s, s))
}

func yamlScript(col int, item bool, s string) (string, error) {
	return yamlQuote(legacyScalar(col, item, "'"+s+"'", s))
}

func legacyScalar(col int, item bool, written, raw string) string {
	var doc strings.Builder
	for i := 0; i < col; i++ {
		doc.WriteString(strings.Repeat(" ", i) + "k:\n")
	}
	pad := strings.Repeat(" ", col)
	if item {
		doc.WriteString(pad + "v:\n" + pad + "- " + written + "\n")
	} else {
		doc.WriteString(pad + "v: " + written + "\n")
	}
	var v interface{}
	if err := sigsyaml.Unmarshal([]byte(doc.String()), &v); err != nil {
		return raw
	}
	for i := 0; i < col; i++ {
		v = onlyKey(v, "k")
	}
	v = onlyKey(v, "v")
	if item {
		l, ok := v.([]interface{})
		if !ok || len(l) != 1 {
			return raw
		}
		v = l[0]
	}
	switch v := v.(type) {
	case string:
		return v
	case nil:
		return ""
	}
	return raw
}

func onlyKey(v interface{}, key string) interface{} {
	m, ok := v.(map[string]interface{})
	if !ok || len(m) != 1 {
		return notLegacy{}
	}
	if v, ok := m[key]; ok {
		return v
	}
	return notLegacy{}
}

type notLegacy struct{}

// withLegacyPositions passes each yamlValue and yamlScript call the column
// of the YAML node it fills and whether that node is a sequence item, which
// decided how the old template parsed the value.
func withLegacyPositions(tplStr string) string {
	lines := strings.Split(tplStr, "\n")
	for i, line := range lines {
		rest := strings.TrimLeft(line, " ")
		col := len(line) - len(rest)
		item := strings.HasPrefix(rest, "- {{ yaml")
		if !item && strings.HasPrefix(rest, "- ") {
			col += 2
		}
		args := fmt.Sprintf(" %d %t ", col, item)
		line = strings.ReplaceAll(line, "{{ yamlValue ", "{{ yamlValue"+args)
		lines[i] = strings.ReplaceAll(line, "{{ yamlScript ", "{{ yamlScript"+args)
	}
	return strings.Join(lines, "\n")
}

func renderTemplate(tplStr string, data interface{}) ([]byte, error) {
	tpl, err := template.New("tpl").Funcs(template.FuncMap{
		"yamlValue":  yamlValue,
		"yamlScript": yamlScript,
	}).Parse(withLegacyPositions(tplStr))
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
