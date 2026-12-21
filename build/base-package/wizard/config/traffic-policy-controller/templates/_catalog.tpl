{{/* Carry the last catalog across the gap between the traffic and framework
     releases. Helm can prune earlier versions on a subsequent upgrade once
     all consumers have switched and the previous handoff is complete. */}}
{{- define "traffic.retainCatalogs" -}}
{{- $receipt := lookup "v1" "ConfigMap" "os-app-access" "traffic-policy-status" -}}
{{- $ref := dig "metadata" "annotations" (dict) $receipt -}}
{{- if and $receipt (or $receipt.metadata.deletionTimestamp
    (ne (index $ref "access.olares.io/network-installation") .uid)
    (ne (index $ref "meta.helm.sh/release-name") "traffic-policy-controller")
    (ne (index $ref "meta.helm.sh/release-namespace") "os-app-access")) -}}
  {{- fail "invalid access catalog receipt" -}}
{{- end -}}
{{- $last := default "" (index $ref "access.olares.io/rules-sha256") -}}
{{- $ready := and (ne $last "") (not (empty $ref.revision)) (eq $ref.revision (index $ref "access.olares.io/helm-complete")) -}}
{{- $needed := dict -}}
{{- if $last }}{{ $_ := set $needed $last true }}{{ end -}}
{{- $consumers := list
    (list "Deployment" "os-app-access" "olares-traffic-policy-controller")
    (list "Deployment" "os-framework" "app-admission")
    (list "StatefulSet" "os-framework" "app-service") -}}
{{- range $w := $consumers -}}
  {{- $obj := lookup "apps/v1" (index $w 0) (index $w 1) (index $w 2) -}}
  {{- $status := default dict $obj.status -}}
  {{- $spec := dig "spec" "template" "spec" (dict) $obj -}}
  {{- $digest := include "traffic.volumeDigest" $spec -}}
  {{- if $digest }}{{ $_ := set $needed $digest true }}{{ end -}}
  {{- if or (not $obj) $obj.metadata.deletionTimestamp (ne $digest $last)
      (not $status.observedGeneration) (ne (int64 $status.observedGeneration) (int64 $obj.metadata.generation))
      (ne (int $obj.spec.replicas) 1) (ne (int $status.replicas) 1)
      (ne (int $status.updatedReplicas) 1) (ne (int $status.readyReplicas) 1)
      (ne (int $status.availableReplicas) 1) -}}
    {{- $ready = false -}}
  {{- end -}}
{{- end -}}
{{- $history := default "" (index $ref "access.olares.io/rules-history") -}}
{{- if $history -}}
  {{- $live := dict -}}
  {{- if $ready -}}
    {{- range $ns := list "os-app-access" "os-framework" -}}
      {{- range $pod := (lookup "v1" "Pod" $ns "").items -}}
        {{- $digest := include "traffic.volumeDigest" $pod.spec -}}
        {{- if $digest }}{{ $_ := set $live $digest true }}{{ end -}}
      {{- end -}}
    {{- end -}}
  {{- end -}}
  {{- /* A Pod can delay pruning a known digest, never nominate a new one. */ -}}
  {{- range $digest := splitList "," $history -}}
    {{- if or (not $ready) (hasKey $live $digest) }}{{ $_ := set $needed $digest true }}{{ end -}}
  {{- end -}}
{{- end -}}
{{- range $digest, $_ := $needed -}}
  {{- if not (regexMatch "^[a-f0-9]{64}$" $digest) }}{{ fail "invalid retained access catalog digest" }}{{ end -}}
  {{- if not (hasKey $.catalogs $digest) -}}
    {{- $name := printf "access-rules-%s" $digest -}}
    {{- range $ns := list "os-app-access" "os-framework" -}}
      {{- $cm := lookup "v1" "ConfigMap" $ns $name -}}
      {{- if $cm -}}
        {{- $owner := default dict $cm.metadata.annotations -}}
        {{- if or $cm.metadata.deletionTimestamp (not $cm.immutable)
            (ne (index $owner "meta.helm.sh/release-name") "traffic-policy-controller")
            (ne (index $owner "meta.helm.sh/release-namespace") "os-app-access")
            (ne (mustToJson $cm.data | sha256sum) $digest) -}}
          {{- fail "missing or unverified retained access catalog" -}}
        {{- end -}}
        {{- $_ := set $.catalogs $digest $cm.data -}}
      {{- end -}}
    {{- end -}}
    {{- if not (hasKey $.catalogs $digest) }}{{ fail "missing or unverified retained access catalog" }}{{ end -}}
  {{- end -}}
{{- end -}}
{{- end -}}

{{/* Support both the original direct ConfigMap and the projected mount. */}}
{{- define "traffic.volumeDigest" -}}
{{- range $volume := .volumes -}}
  {{- if eq $volume.name "access-rules" -}}
    {{- range $source := prepend (dig "projected" "sources" (list) $volume) $volume -}}
      {{- $name := dig "configMap" "name" "" $source -}}
      {{- if regexMatch "^access-rules-[a-f0-9]{64}$" $name }}{{ trimPrefix "access-rules-" $name }}{{ end -}}
    {{- end -}}
  {{- end -}}
{{- end -}}
{{- end -}}
