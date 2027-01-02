/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package declarative

import "github.com/skaphos/fathom/pkg/adapter"

const (
	promOpAPIv1       = "monitoring.coreos.com/v1"
	promOpAPIv1alpha1 = "monitoring.coreos.com/v1alpha1"
)

// PrometheusOperatorDefinition is the declarative Prometheus Operator adapter
// (skaphos/fathom#210). It scores the operator and the instances it manages.
// It does not query Prometheus, and it is unrelated to the kube-state-metrics
// adapter and to the chart's own ServiceMonitor and PrometheusRule support.
// Condition semantics were read from prometheus-operator v0.96.0.
//
//   - system_health: the operator Deployment and its pods, the standalone
//     webhook Deployment, and the validating and mutating webhook
//     configurations. The webhook is an optional part of an install, so its
//     missing pieces are Skipped; a configuration that exists with an empty
//     caBundle is a Fail.
//   - crd_health: the monitoring.coreos.com CRDs are Established. Absence
//     follows the operator, which starts one controller per workload kind it
//     finds installed. No CRD is needed by itself, so a trimmed install is not
//     red. A controller that starts waits for the configuration kinds it reads
//     and cannot run without them, so those are Required with its CRD.
//   - instance_health: the Reconciled and Available conditions of every
//     Prometheus, Alertmanager, PrometheusAgent and ThanosRuler. False is a
//     Fail. Unknown is a Warn: every object reports it after an operator restart
//     until its first sync. Available=Degraded (some pods not ready) is a Warn:
//     every rolling update of a replicated instance passes through it. True for
//     an older generation is a Warn, and so is a missing condition: the operator
//     has not processed the object, does not watch its namespace, or predates
//     the condition.
//
// A paused resource is scored like any other. The operator keeps refreshing
// Available for it, but reports Reconciled=True without applying spec changes,
// so a Pass does not mean the current spec is live. spec.paused is a boolean,
// which FieldCheck cannot score, so the pause itself is not surfaced.
//
// The Deployment default is the name used by the upstream bundle and by
// kube-prometheus. kube-prometheus-stack derives its names from the Helm
// release, so those installs must set deploymentName and, to cover the webhook,
// webhookConfigurationName and webhookDeploymentName.
//
// VersionSource is deliberately unset: kube-prometheus-stack puts the chart
// version in the Deployment's app.kubernetes.io/version label, which detection
// prefers over the image tag, so it would report the chart version as the
// operator's.
var PrometheusOperatorDefinition = AddonDefinition{
	AddonType:      "prometheus-operator",
	AdapterVersion: "0.1.0",
	RBAC: []adapter.PolicyRule{
		{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get"},
			Justification: "Get the Prometheus Operator Deployment and the optional standalone webhook Deployment by name to score readiness. get only — the names and namespace are policy-overridable but each resolves to a single named Get; read-only."},
		{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"list"},
			Justification: "List the operator and webhook Pods by label selector for restart counts and readiness behind their Deployments. list (not get) because Pod names are dynamic; read-only."},
		{APIGroups: []string{"admissionregistration.k8s.io"}, Resources: []string{"validatingwebhookconfigurations", "mutatingwebhookconfigurations"}, Verbs: []string{"get"},
			Justification: "Get the operator's ValidatingWebhookConfiguration and MutatingWebhookConfiguration by name to verify each caBundle is populated. get only — one named configuration of each kind, never a list. resourceNames would break the webhookConfigurationName override; read-only."},
		{APIGroups: []string{"apiextensions.k8s.io"}, Resources: []string{"customresourcedefinitions"}, Verbs: []string{"get"},
			Justification: "Get each monitoring.coreos.com CRD by name to verify it is Established and serves a supported version. get only — each CRD is fetched by name, never listed; read-only."},
		{APIGroups: []string{"monitoring.coreos.com"}, Resources: []string{"prometheuses", "alertmanagers", "prometheusagents", "thanosrulers"}, Verbs: []string{"list"},
			Justification: "List the four kinds the operator runs as workloads to score their Reconciled and Available conditions. list only — instance names and namespaces are not known in advance. RBAC cannot limit a read to status, so the response carries each spec; the adapter reads only status.conditions. Deliberately excludes the Secrets those specs reference and the configuration kinds (ServiceMonitor, PodMonitor, Probe, ScrapeConfig, PrometheusRule, AlertmanagerConfig); read-only."},
	},
	Families: []FamilyDefinition{
		{
			Name:           adapter.Family("system_health"),
			DefaultEnabled: true,
			Workloads: []WorkloadCheck{
				promOpDeployment("prometheus-operator", "deploymentName", Required),
				promOpDeployment("prometheus-operator-admission-webhook", "webhookDeploymentName", Optional),
			},
			Webhooks: []WebhookCheck{
				promOpWebhook(KindValidatingWebhookConfiguration),
				promOpWebhook(KindMutatingWebhookConfiguration),
			},
		},
		{
			Name:           adapter.Family("crd_health"),
			DefaultEnabled: true,
			CRDs: []CRDCheck{
				// One controller per workload kind, each started only when its
				// CRD is installed.
				promOpCRDs("v1", nil,
					"prometheuses.monitoring.coreos.com",
					"alertmanagers.monitoring.coreos.com",
					"thanosrulers.monitoring.coreos.com",
				),
				promOpCRDs("v1alpha1", nil,
					"prometheusagents.monitoring.coreos.com",
					// The Prometheus controllers do without ScrapeConfig.
					"scrapeconfigs.monitoring.coreos.com",
				),
				// The kinds a started controller waits for.
				promOpCRDs("v1", []string{"prometheuses.monitoring.coreos.com", "prometheusagents.monitoring.coreos.com"},
					"servicemonitors.monitoring.coreos.com",
					"podmonitors.monitoring.coreos.com",
					"probes.monitoring.coreos.com",
				),
				promOpCRDs("v1", []string{"prometheuses.monitoring.coreos.com", "thanosrulers.monitoring.coreos.com"},
					"prometheusrules.monitoring.coreos.com",
				),
				promOpCRDs("v1alpha1", []string{"alertmanagers.monitoring.coreos.com"},
					"alertmanagerconfigs.monitoring.coreos.com",
				),
			},
		},
		{
			Name:           adapter.Family("instance_health"),
			DefaultEnabled: true,
			ManagedResources: []ConditionCheck{
				promOpInstances(promOpAPIv1, "Prometheus", "prometheuses"),
				promOpInstances(promOpAPIv1, "Alertmanager", "alertmanagers"),
				promOpInstances(promOpAPIv1alpha1, "PrometheusAgent", "prometheusagents"),
				promOpInstances(promOpAPIv1, "ThanosRuler", "thanosrulers"),
			},
		},
	},
}

// promOpDeployment builds a Deployment check (with pods, a policy-overridable
// name, and a restart-warn threshold) in the operator's namespace.
func promOpDeployment(name, nameKey string, absence Posture) WorkloadCheck {
	return WorkloadCheck{
		Kind:                    KindDeployment,
		DefaultNamespace:        "monitoring",
		NameThresholdKey:        nameKey,
		DefaultName:             name,
		Component:               name,
		Absence:                 absence,
		CheckPods:               true,
		RestartWarnThresholdKey: "restartWarnCount",
		DefaultRestartWarn:      3,
	}
}

// promOpCRDs builds an Optional check of CRDs that share a served version.
// requiredWith names the CRDs whose controllers cannot run without them.
func promOpCRDs(version string, requiredWith []string, names ...string) CRDCheck {
	return CRDCheck{
		Names:                     names,
		SupportedVersions:         []string{version},
		Absence:                   Optional,
		RequiredWith:              requiredWith,
		UnsupportedVersionOutcome: adapter.OutcomeWarn,
	}
}

// promOpWebhook builds an Optional check of one admission webhook
// configuration. kube-prometheus-stack gives both kinds the same name, so they
// share one override key.
func promOpWebhook(kind string) WebhookCheck {
	return WebhookCheck{
		Kind:             kind,
		Name:             "kube-prometheus-stack-admission",
		NameThresholdKey: "webhookConfigurationName",
		Absence:          Optional,
	}
}

// promOpInstances builds a check of both conditions on every object of kind,
// from one list. The operator skips a kind whose API is not installed, so that
// is Skipped too.
func promOpInstances(apiVersion, kind, plural string) ConditionCheck {
	return ConditionCheck{
		APIVersion:      apiVersion,
		Kind:            kind,
		ListKind:        kind + "List",
		ListName:        plural,
		Absence:         Optional,
		ConditionTypes:  []string{"Reconciled", "Available"},
		ExpectedStatus:  "True",
		AbsentCondition: adapter.OutcomeWarn,
		Mismatch:        adapter.OutcomeFail,
		StatusOutcomes: map[string]adapter.Outcome{
			"Degraded": adapter.OutcomeWarn,
			"Unknown":  adapter.OutcomeWarn,
		},
		WarnOnStaleGeneration: true,
	}
}

// NewPrometheusOperatorEngine returns the declarative Prometheus Operator
// adapter.
func NewPrometheusOperatorEngine() *Engine {
	return MustEngine(PrometheusOperatorDefinition)
}
