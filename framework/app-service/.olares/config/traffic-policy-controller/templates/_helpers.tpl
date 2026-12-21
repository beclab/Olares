{{- define "traffic.identity" -}}
{{- $image := printf "beclab/app-service@%s" .Chart.AppVersion }}
{{- $wizard := default "" .Values.wizardNamespace }}
{{- if and $wizard (not (regexMatch "^user-space-[a-z0-9]([-a-z0-9]*[a-z0-9])?$" $wizard)) }}
{{- fail "invalid initial Wizard namespace" }}
{{- end }}
{{- $installer := required "missing Helm installer identity" .Values.helmInstaller }}
{{- if not (regexMatch "^[a-zA-Z0-9._:@-]+[|][a-zA-Z0-9._:@-]*$" $installer) }}
{{- fail "invalid Helm installer identity" }}
{{- end }}
{{- if or (ne .Release.Name "traffic-policy-controller") (ne .Release.Namespace "os-app-access") (not (regexMatch "^beclab/app-service@sha256:[a-f0-9]{64}$" $image)) }}
{{- fail "invalid executor release or image digest" }}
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
{{- /* Revision numbers restart at one after uninstall. Never inherit a prior receipt. */}}
{{- if and .Release.IsInstall (lookup "v1" "ConfigMap" "os-app-access" "traffic-policy-status") }}
{{- fail "cannot adopt an existing traffic receipt on install" }}
{{- end }}
{{- mustToJson (dict "uid" $uid "account" $account "installer" $installer "wizard" $wizard "image" $image) -}}
{{- end -}}
