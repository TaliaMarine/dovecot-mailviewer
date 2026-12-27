{{- define "franking.name" -}}franking{{- end }}

{{- define "franking.fullname" -}}{{ .Release.Name }}{{- end }}

{{- define "franking.labels" -}}
app.kubernetes.io/name: {{ include "franking.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | quote }}
{{- end }}

{{- define "franking.selector" -}}
app.kubernetes.io/name: {{ include "franking.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end }}

{{- define "franking.tag" -}}{{ default .Chart.AppVersion .Values.image.tag }}{{- end }}

{{/* The cluster's name, and the Secret CloudNativePG makes for the application role (key `uri`). */}}
{{- define "franking.pgName" -}}{{ include "franking.fullname" . }}-postgres{{- end }}
{{- define "franking.dbSecret" -}}
{{- if .Values.postgres.enabled -}}{{ include "franking.pgName" . }}-app{{- else -}}{{ required "postgres.existingSecret is required when postgres.enabled is false" .Values.postgres.existingSecret }}{{- end -}}
{{- end }}
{{- define "franking.masterKeySecret" -}}{{ default (printf "%s-master-key" (include "franking.fullname" .)) .Values.masterKey.existingSecret }}{{- end }}
{{/* The password of the backup role (pg-backup reads with it): homelab-argocd-state's pg-backup app copies it out by this name. */}}
{{- define "franking.backupSecret" -}}{{ include "franking.pgName" . }}-backup-credentials{{- end }}

{{/* The settings both roles share. */}}
{{- define "franking.env" -}}
- {name: FRK_HTTP_ADDR, value: ":8080"}
- {name: FRK_LOG_FORMAT, value: json}
- {name: FRK_LOG_LEVEL, value: {{ .Values.sync.logLevel | quote }}}
- {name: FRK_BASE_URL, value: {{ required "publicURL is required" .Values.publicURL | quote }}}
- {name: FRK_DATABASE_URL_FILE, value: /run/secrets/db/uri}
{{- with .Values.postgres.userTemplate }}
- {name: FRK_USERDB_TEMPLATE, value: {{ . | quote }}}
{{- end }}
{{- if and .Values.postgres.enabled .Values.postgres.backup.enabled }}
- {name: FRK_USERDB_BACKUP_ROLE, value: backup}
{{- end }}
- {name: FRK_MASTER_KEY_FILE, value: /run/secrets/master/master.key}
- {name: FRK_IMAP_ADDR, value: {{ required "imap.addr is required" .Values.imap.addr | quote }}}
{{- if .Values.imap.caSecret }}
- {name: FRK_IMAP_CA_FILE, value: /run/secrets/imap-ca/ca.crt}
{{- end }}
- {name: FRK_OIDC_ISSUER_URL, value: {{ required "oidc.issuerURL is required" .Values.oidc.issuerURL | quote }}}
- {name: FRK_OIDC_CLIENT_ID, value: {{ required "oidc.clientID is required" .Values.oidc.clientID | quote }}}
{{- if .Values.oidc.adminGroups }}
- {name: FRK_ADMIN_GROUPS, value: {{ join "," .Values.oidc.adminGroups | quote }}}
{{- end }}
{{- if .Values.oidc.userGroups }}
- {name: FRK_USER_GROUPS, value: {{ join "," .Values.oidc.userGroups | quote }}}
{{- end }}
{{- if .Values.trustedProxies }}
- {name: FRK_TRUSTED_PROXIES, value: {{ join "," .Values.trustedProxies | quote }}}
{{- end }}
{{- end }}

{{- define "franking.volumes" -}}
- name: db
  secret: {secretName: {{ include "franking.dbSecret" . }}, defaultMode: 0440}
- name: master
  secret: {secretName: {{ include "franking.masterKeySecret" . }}, defaultMode: 0440}
{{- if .Values.imap.caSecret }}
- name: imap-ca
  secret: {secretName: {{ .Values.imap.caSecret }}, defaultMode: 0440}
{{- end }}
{{- end }}

{{- define "franking.mounts" -}}
- {name: db, mountPath: /run/secrets/db, readOnly: true}
- {name: master, mountPath: /run/secrets/master, readOnly: true}
{{- if .Values.imap.caSecret }}
- {name: imap-ca, mountPath: /run/secrets/imap-ca, readOnly: true}
{{- end }}
{{- end }}

{{- define "franking.peer" -}}
- matchLabels:
    k8s:io.kubernetes.pod.namespace: {{ required "networkPolicy peers need a namespace" .namespace }}
    {{- range $k, $v := .podLabels }}
    {{ $k }}: {{ $v | quote }}
    {{- end }}
{{- end }}
{{- define "franking.ports" -}}
{{- $out := list -}}
{{- range . }}{{ $out = append $out (printf "{port: %q, protocol: TCP}" (toString .)) }}{{ end -}}
{{ join ", " $out }}
{{- end }}
