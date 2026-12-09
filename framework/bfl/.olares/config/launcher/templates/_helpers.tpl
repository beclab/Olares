{{/*
Expand the name of the chart.
*/}}
{{- define "system.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "system.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "system.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "system.labels" -}}
helm.sh/chart: {{ include "system.chart" . }}
{{ include "system.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "system.selectorLabels" -}}
app.kubernetes.io/name: {{ include "system.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "system.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "system.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{- define "launcher.requireAcceptedBFLRoute" -}}
{{- $route := lookup "gateway.networking.k8s.io/v1" "HTTPRoute" .namespace .name -}}
{{- $accepted := false -}}
{{- if and $route (not $route.metadata.deletionTimestamp) -}}
{{- range $parent := dig "status" "parents" (list) $route -}}
{{- if and (eq $parent.controllerName "linkerd.io/policy-controller") (eq $parent.parentRef.group "policy.linkerd.io") (eq $parent.parentRef.kind "Server") (eq $parent.parentRef.name "bfl-api") (eq (default $.namespace $parent.parentRef.namespace) $.namespace) -}}
{{- range $condition := $parent.conditions -}}
{{- if and (eq $condition.type "Accepted") (eq $condition.status "True") (eq (toString $condition.observedGeneration) (toString $route.metadata.generation)) -}}
{{- $accepted = true -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- if not $accepted -}}
{{- fail (printf "Linkerd has not accepted BFL route %s/%s" .namespace .name) -}}
{{- end -}}
{{- if not (deepEqual $route.spec.rules .rules) -}}
{{- fail (printf "BFL route %s/%s scope is not ready" .namespace .name) -}}
{{- end -}}
{{- $grant := lookup "policy.linkerd.io/v1alpha1" "AuthorizationPolicy" .namespace .name -}}
{{- $auth := lookup "policy.linkerd.io/v1alpha1" "MeshTLSAuthentication" .namespace .name -}}
{{- $target := dict "group" "gateway.networking.k8s.io" "kind" "HTTPRoute" "name" .name -}}
{{- $ref := dict "group" "policy.linkerd.io" "kind" "MeshTLSAuthentication" "name" .name -}}
{{- if not (and $grant $auth (not $grant.metadata.deletionTimestamp) (not $auth.metadata.deletionTimestamp) (deepEqual $grant.spec.targetRef $target) (deepEqual $grant.spec.requiredAuthenticationRefs (list $ref)) (deepEqual $auth.spec.identityRefs .identities) (not $auth.spec.identities)) -}}
{{- fail (printf "BFL grant %s/%s is not ready" .namespace .name) -}}
{{- end -}}
{{- end -}}

{{- define "launcher.requireMeshCaller" -}}
{{- $ready := false -}}
{{- range $pod := (lookup "v1" "Pod" .namespace "").items -}}
{{- if and (not $pod.metadata.deletionTimestamp) (eq (dig "metadata" "labels" $.label "" $pod) $.value) (eq (dig "metadata" "labels" "linkerd.io/control-plane-ns" "" $pod) "os-mesh") (eq $pod.spec.serviceAccountName $.identity) -}}
{{- $proxyReady := false -}}
{{- range $status := concat (dig "status" "containerStatuses" (list) $pod) (dig "status" "initContainerStatuses" (list) $pod) -}}
{{- if and (eq $status.name "linkerd-proxy") $status.ready -}}
{{- $proxyReady = true -}}
{{- end -}}
{{- end -}}
{{- range $condition := dig "status" "conditions" (list) $pod -}}
{{- if and $proxyReady (eq $condition.type "Ready") (eq $condition.status "True") -}}
{{- $ready = true -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- if not $ready -}}
{{- fail (printf "BFL dependency %s/%s has no ready meshed pod" .namespace .value) -}}
{{- end -}}
{{- end -}}
