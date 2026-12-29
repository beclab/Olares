{{- define "traffic.installer" -}}
{{- $installer := required "missing Helm installer identity" .Values.helmInstaller }}
{{- if not (regexMatch "^[a-zA-Z0-9._:@-]+[|][a-zA-Z0-9._:@-]*$" $installer) }}{{ fail "invalid installer identity" }}{{ end }}
{{- $installer -}}
{{- end -}}
