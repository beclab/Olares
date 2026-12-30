{{- define "traffic.identity" -}}
{{- $image := required "missing controller image" .Values.image }}
{{- $packaged := index .Chart.Annotations "access.olares.io/controller-image" }}
{{- if or (ne .Release.Name "traffic-policy-controller") (ne .Release.Namespace "os-app-access") (ne $image $packaged) }}
{{- fail "invalid executor release or image reference" }}
{{- end }}
{{- $receiver := required "missing receiver image" (index .Chart.Annotations "access.olares.io/receiver-image") }}
{{- $ns := lookup "v1" "Namespace" "" "os-app-access" }}
{{- $nsMeta := default dict $ns.metadata }}
{{- if or (not $ns) $nsMeta.deletionTimestamp (not $nsMeta.uid) }}
{{- fail "missing or terminating traffic namespace" }}
{{- end }}
{{- $labels := default dict $nsMeta.labels }}
{{- $owner := default dict $nsMeta.annotations }}
{{- if or (ne (index $labels "access.olares.io/managed") "true") (ne (index $labels "pod-security.kubernetes.io/enforce") "restricted") (ne (index $owner "access.olares.io/controller-owner") "olares-traffic-policy-controller") }}
{{- fail "unmanaged traffic namespace" }}
{{- end }}
{{- $uid := $nsMeta.uid }}
{{- $sa := lookup "v1" "ServiceAccount" "os-app-access" "olares-traffic-policy-controller" }}
{{- $saMeta := default dict $sa.metadata }}
{{- if or (not $sa) $saMeta.deletionTimestamp (not (regexMatch "^[a-zA-Z0-9-]+$" (default "" $saMeta.uid))) }}
{{- fail "missing or invalid traffic executor" }}
{{- end }}
{{- $account := $saMeta.uid }}
{{- if ne (index $owner "access.olares.io/executor-uid") $account }}
{{- fail "missing or replaced traffic executor" }}
{{- end }}
{{- $ref := default dict $saMeta.annotations }}
{{- if or (ne (index $ref "access.olares.io/network-installation") $uid) (ne (index $ref "access.olares.io/controller-owner") $saMeta.name) }}
{{- fail "traffic executor belongs to another installation" }}
{{- end }}
{{- mustToJson (dict "uid" $uid "account" $account "image" $image "receiver" $receiver) -}}
{{- end -}}
