{{/* Helm owns the immutable declarations. The receipt records only names and
     canonical spec hashes. Publication and revocation stay with the guard. */}}
{{- define "traffic.grants" -}}
{{- $objects := dict -}}
{{- $core := dict -}}
{{- $files := .root.Files -}}
{{- if not ($files.Glob "builtin/*.yaml") }}{{ fail "missing built-in access rules" }}{{ end -}}
{{- range $pattern := list "builtin/*.yaml" "components/**/*.yaml" -}}
  {{- range $path, $_ := $files.Glob $pattern -}}
    {{- range $raw := regexSplit "(?m)^---[ \\t]*\\r?$" ($files.Get $path) -1 -}}
      {{- if trim $raw -}}
        {{- $o := fromYaml $raw -}}
        {{- if or $o.Error (ne $o.apiVersion "access.olares.io/v1alpha2") (not (has $o.kind (list "AppCapabilitySet" "AppAccessPolicy")))
            (not $o.metadata.name) (ne $o.metadata.namespace "os-app-access") (not $o.spec)
            (ne (len $o) 4) (ne (len $o.metadata) 2) -}}
          {{- fail (printf "invalid access declaration in %s" $path) -}}
        {{- end -}}
        {{- $key := printf "%s/%s" $o.kind $o.metadata.name -}}
        {{- if hasKey $objects $key }}{{ fail (printf "duplicate access declaration %s" $key) }}{{ end -}}
        {{- if eq $o.kind "AppCapabilitySet" -}}
          {{- range $c := $o.spec.capabilities -}}
            {{- if not (hasKey $c "pathType") }}{{ $_ := set $c "pathType" "Exact" }}{{ end -}}
          {{- end -}}
        {{- else if or (not $o.spec.system) (hasKey $o.spec "requestRef") (ne $o.spec.desiredState "Active") -}}
          {{- fail (printf "invalid system policy %s" $key) -}}
        {{- end -}}
        {{- $_ := set $objects $key $o -}}
        {{- $_ := set $core $key (hasPrefix "builtin/" $path) -}}
      {{- end -}}
    {{- end -}}
  {{- end -}}
{{- end -}}
{{- $used := dict -}}
{{- range $key, $o := $objects -}}
  {{- if eq $o.kind "AppAccessPolicy" -}}
    {{- $ref := printf "AppCapabilitySet/%s" $o.spec.system.targetRef -}}
    {{- $target := index $objects $ref -}}
    {{- if or (not $target) (and (index $core $key) (not (index $core $ref))) }}{{ fail (printf "invalid target for %s" $key) }}{{ end -}}
    {{- $_ := set $used $ref true -}}
    {{- $available := list -}}
    {{- range $cap := $target.spec.capabilities }}{{ $available = append $available $cap.name }}{{ end -}}
    {{- range $cap := $o.spec.system.capabilities -}}
      {{- if not (has $cap $available) }}{{ fail (printf "unknown capability in %s" $key) }}{{ end -}}
    {{- end -}}
  {{- end -}}
{{- end -}}
{{- $pins := dict -}}
{{- if .root.Release.IsUpgrade -}}
  {{- $guard := lookup "admissionregistration.k8s.io/v1" "ValidatingWebhookConfiguration" "" "access-guard" -}}
  {{- $raw := dig "metadata" "annotations" "access.olares.io/builtin-grants" "" $guard -}}
  {{- if $raw }}{{ $pins = mustFromJson $raw }}{{ end -}}
{{- end -}}
{{- range $key, $o := $objects -}}
  {{- if and (eq $o.kind "AppCapabilitySet") (index $core $key) (not (hasKey $used $key)) }}{{ fail (printf "unused core set %s" $key) }}{{ end -}}
  {{- $entry := dict "hash" (mustToJson $o.spec | sha256sum) "core" (index $core $key) -}}
  {{- $ids := default dict (index $pins (ternary "sets" "policies" (eq $o.kind "AppCapabilitySet"))) -}}
  {{- $id := index $ids $o.metadata.name -}}
  {{- if $id -}}
    {{- $live := lookup $o.apiVersion $o.kind "os-app-access" $o.metadata.name -}}
    {{- if or (not $live) $live.metadata.deletionTimestamp (ne $live.metadata.uid $id) (ne (mustToJson $live.spec | sha256sum) $entry.hash) -}}
      {{- fail (printf "changed, missing or revoked access grant %s: use a new versioned name" $key) -}}
    {{- end -}}
    {{- if not (dig "metadata" "annotations" "meta.helm.sh/release-name" "" $live) -}}
      {{- /* Never take ownership of a pre-Helm publication or replace its UID. */ -}}
      {{- $_ := set $entry "legacy" $id -}}
    {{- end -}}
  {{- end -}}
  {{- $_ := set $.index $key $entry -}}
  {{- if not $entry.legacy -}}
    {{- $_ := set $o.metadata "annotations" (dict "helm.sh/resource-policy" "keep" "access.olares.io/network-installation" $.uid) -}}
    {{- $_ := set $.objects $key $o -}}
  {{- end -}}
{{- end -}}
{{- end -}}
