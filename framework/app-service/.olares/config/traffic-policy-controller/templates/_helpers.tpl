{{- define "traffic.identity" -}}
{{- $image := required "missing controller image" .Values.image }}
{{- $packaged := index .Chart.Annotations "access.olares.io/controller-image" }}
{{- if or (ne .Release.Name "traffic-policy-controller") (ne .Release.Namespace "os-app-access") (ne $image $packaged) }}
{{- fail "invalid executor release or image reference" }}
{{- end }}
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
{{- mustToJson (dict "uid" $uid "account" $account "image" $image) -}}
{{- end -}}

{{- define "traffic.declarations" -}}
{{- $objects := dict -}}
{{- range $path, $_ := .Files.Glob "access/*/*.yaml" -}}
  {{- range $doc := splitList "\n---" ($.Files.Get $path) -}}
    {{- $o := fromYaml $doc -}}
    {{- if or (ne $o.apiVersion "access.olares.io/v1alpha1") (ne $o.metadata.namespace "os-app-access") (not (has $o.kind (list "AppCapabilitySet" "AppAccessPolicy"))) -}}
      {{- fail (printf "invalid access declaration in %s" $path) -}}
    {{- end -}}
    {{- if or (ne (len $o) 4) (ne (len $o.metadata) 2) (empty $o.metadata.name) (empty $o.spec) -}}
      {{- fail (printf "expected only name, namespace and spec for %s in %s" $o.kind $path) -}}
    {{- end -}}
    {{- $key := printf "%s/%s" $o.kind $o.metadata.name -}}
    {{- if hasKey $objects $key }}{{ fail (printf "duplicate %s" $key) }}{{ end -}}
    {{- $_ := set $objects $key $o -}}
  {{- end -}}
{{- end -}}
{{- range $name, $_ := .Values.requiredPolicies -}}
  {{- if not (hasKey $objects (printf "AppAccessPolicy/%s" $name)) }}{{ fail (printf "missing policy %s" $name) }}{{ end -}}
{{- end -}}
{{- mustToJson $objects -}}
{{- end -}}

{{/* Bind the executor to the reviewed specs, never to arbitrary live CRs. */}}
{{- define "traffic.digests" -}}
{{- $objects := include "traffic.declarations" . | mustFromJson -}}
{{- $hashes := dict -}}
{{- range $key, $o := $objects -}}
  {{- $set := $o -}}
  {{- if eq $o.kind "AppAccessPolicy" -}}
    {{- $set = required "missing capability set" (index $objects (printf "AppCapabilitySet/%s" $o.spec.system.targetRef)) -}}
  {{- end -}}
  {{- $ns := $set.spec.target.namespace -}}
  {{- if not (hasKey $hashes $ns) }}{{ $_ := set $hashes $ns (dict) }}{{ end -}}
  {{- $_ := set (index $hashes $ns) $key (sha256sum (mustToJson $o.spec)) -}}
{{- end -}}
{{- mustToJson $hashes -}}
{{- end -}}
