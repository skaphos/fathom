{{- define "fathom-operator.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "fathom-operator.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "fathom-operator.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "fathom-operator.labels" -}}
helm.sh/chart: {{ include "fathom-operator.chart" . }}
{{ include "fathom-operator.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: fathom
{{- end -}}

{{- define "fathom-operator.selectorLabels" -}}
app.kubernetes.io/name: {{ include "fathom-operator.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "fathom-operator.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "fathom-operator.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- /* Refuse to silently fall back to "default": binding the manager
       ClusterRole to the namespace default SA would over-grant every
       workload using it. Require an explicit, pre-existing SA name. */ -}}
{{- required "serviceAccount.name is required when serviceAccount.create=false (otherwise the manager RBAC would bind to the namespace's \"default\" ServiceAccount and over-grant it)." .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/*
Image reference for one of the three images. A digest wins over the tag and
renders repository@digest (deploy-by-digest, RELEASE.md); otherwise the tag,
defaulting to v<AppVersion> — fathom image tags carry a leading v, but the
chart's appVersion is plain semver per Helm. Called with
(dict "image" <values block> "appVersion" .Chart.AppVersion).
*/}}
{{- define "fathom-operator.imageRef" -}}
{{- if .image.digest -}}
{{- printf "%s@%s" .image.repository .image.digest -}}
{{- else -}}
{{- printf "%s:%s" .image.repository (.image.tag | default (printf "v%s" .appVersion)) -}}
{{- end -}}
{{- end -}}

{{/*
Operator image reference.
*/}}
{{- define "fathom-operator.image" -}}
{{- include "fathom-operator.imageRef" (dict "image" .Values.image "appVersion" .Chart.AppVersion) -}}
{{- end -}}

{{/*
Probe image reference passed to the operator via --probe-image.
*/}}
{{- define "fathom-operator.probeImage" -}}
{{- include "fathom-operator.imageRef" (dict "image" .Values.probeImage "appVersion" .Chart.AppVersion) -}}
{{- end -}}

{{/*
Extract the numeric port from a controller-runtime bind address. options.go
validates these as host:port (net.SplitHostPort), so values look like ":8443",
"0.0.0.0:8443", or "[::1]:8443" (or "0" to disable) — note a bare "8443" is
rejected by the operator. Split on ":" and take the last segment rather than
assuming the ":<port>" shorthand. Caller pipes the result through `int`.
*/}}
{{- define "fathom-operator.port" -}}
{{- splitList ":" (toString .) | last -}}
{{- end -}}

{{/*
Node-agent image reference passed to the operator via --node-agent-image. A
dedicated image distinct from the operator and probe images; same digest and
tag rules.
*/}}
{{- define "fathom-operator.nodeAgentImage" -}}
{{- include "fathom-operator.imageRef" (dict "image" .Values.nodeAgent.image "appVersion" .Chart.AppVersion) -}}
{{- end -}}

{{/*
Roles by capability, generated from the operator's markers and the adapters'
declared rules. Never hand-edit the file: run `task gen:addon-rbac`.
*/}}
{{- define "fathom-operator.capabilityRBAC" -}}
{{- required "files/capability-rbac.yaml is missing from the chart" (.Files.Get "files/capability-rbac.yaml") -}}
{{- end -}}

{{/*
One role and its binding. Called with a dict:
  root        the top-level context
  kind        ClusterRole, or Role for one in the release namespace
  name        what follows the chart's full name
  account     the ServiceAccount to bind
  rules       the role's rules
  capability  the capability it exists for, if any
  addon       the adapter it exists for, if any
*/}}
{{- define "fathom-operator.boundRole" -}}
{{- $name := printf "%s-%s" (include "fathom-operator.fullname" .root) .name -}}
apiVersion: rbac.authorization.k8s.io/v1
kind: {{ .kind }}
metadata:
  {{- include "fathom-operator.boundRoleMeta" (merge (dict "fullName" $name) .) | nindent 2 }}
rules:
  {{- toYaml .rules | nindent 2 }}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: {{ .kind }}Binding
metadata:
  {{- include "fathom-operator.boundRoleMeta" (merge (dict "fullName" $name) .) | nindent 2 }}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: {{ .kind }}
  name: {{ $name }}
subjects:
  - kind: ServiceAccount
    name: {{ .account }}
    namespace: {{ .root.Release.Namespace }}
{{- end -}}

{{- define "fathom-operator.boundRoleMeta" -}}
name: {{ .fullName }}
{{- if eq .kind "Role" }}
namespace: {{ .root.Release.Namespace }}
{{- end }}
labels:
  {{- include "fathom-operator.labels" .root | nindent 2 }}
  {{- if .capability }}
  {{- include "fathom-operator.capabilityLabels" . | nindent 2 }}
  {{- end }}
{{- end -}}

{{/* The labels that say what an object exists for, as kustomize sets them. */}}
{{- define "fathom-operator.capabilityLabels" -}}
fathom.skaphos.io/capability: {{ .capability }}
{{- with .addon }}
fathom.skaphos.io/addon: {{ . }}
{{- end }}
{{- end -}}
