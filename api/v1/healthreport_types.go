/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// HealthReportResult is the aggregate result for a report or individual check.
// +kubebuilder:validation:Enum=Pass;Warn;Fail;Error;Skipped;Unknown
type HealthReportResult string

const (
	HealthReportResultPass    HealthReportResult = "Pass"
	HealthReportResultWarn    HealthReportResult = "Warn"
	HealthReportResultFail    HealthReportResult = "Fail"
	HealthReportResultError   HealthReportResult = "Error"
	HealthReportResultSkipped HealthReportResult = "Skipped"
	HealthReportResultUnknown HealthReportResult = "Unknown"
)

// Severity returns the relative severity of this Result for worst-case
// aggregation across multiple Results. Higher value = worse. The ordering
// is: Pass(1) < Skipped(2) < Warn(3) < Unknown(4) < Fail(5) < Error(6).
// Empty or unrecognized values return 0; callers should treat that as
// "exclude from worst-case aggregation" (e.g. the input was never observed,
// like a HealthCheck that has not yet been reconciled).
//
// Unknown sits above Warn and below Fail rather than short-circuiting the
// aggregate: a known Fail is more actionable than an Unknown, so when both
// appear in the same set the aggregate reports Fail.
//
// The ladder is consulted only through WorstResult, which treats Skipped as
// informational (never a fold winner) despite its rank here — so Skipped's
// position above Pass never drags a healthy rollup down. Keep this ordering
// stable; the rollups depend on WorstResult, not on reordering the ladder.
func (r HealthReportResult) Severity() int {
	switch r {
	case HealthReportResultPass:
		return 1
	case HealthReportResultSkipped:
		return 2
	case HealthReportResultWarn:
		return 3
	case HealthReportResultUnknown:
		return 4
	case HealthReportResultFail:
		return 5
	case HealthReportResultError:
		return 6
	default:
		return 0
	}
}

// HealthReportTargetRef identifies a Kubernetes object observed by a check.
type HealthReportTargetRef struct {
	// APIVersion is the target object's API version.
	// +optional
	// +kubebuilder:validation:MaxLength=253
	APIVersion string `json:"apiVersion,omitempty"`

	// Kind is the target object's kind.
	// +optional
	// +kubebuilder:validation:MaxLength=63
	Kind string `json:"kind,omitempty"`

	// Namespace is the target object's namespace, if namespaced.
	// +optional
	// +kubebuilder:validation:MaxLength=253
	Namespace string `json:"namespace,omitempty"`

	// Name is the target object's name.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
}

// HealthReportCheck records one adapter-emitted check result.
type HealthReportCheck struct {
	// Family is the adapter-defined check family that produced this result.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Family string `json:"family"`

	// Result is this check's outcome.
	Result HealthReportResult `json:"result"`

	// TargetRef is the observed resource for this check.
	TargetRef HealthReportTargetRef `json:"targetRef"`

	// Summary is a human-readable one-line outcome description.
	// +optional
	Summary string `json:"summary,omitempty"`

	// Details is adapter-defined structured context for the check.
	// +optional
	Details map[string]string `json:"details,omitempty"`

	// ObservedAt is when this check completed.
	ObservedAt metav1.Time `json:"observedAt"`

	// Duration is how long this check took.
	// +optional
	Duration *metav1.Duration `json:"duration,omitempty"`
}

// HealthReportTruncation describes a report that does not hold every result of its
// run in full.
//
// Results about the check itself, such as a ratio rollup, are kept first. The others
// are chosen worst first, so none is left out while a better one is kept. They are
// chosen by outcome alone, whichever family they belong to.
type HealthReportTruncation struct {
	// ObservedChecks is how many results the run produced.
	// +kubebuilder:validation:Minimum=0
	ObservedChecks int32 `json:"observedChecks"`

	// OmittedChecks is how many of them are not in Checks.
	// +kubebuilder:validation:Minimum=0
	OmittedChecks int32 `json:"omittedChecks"`

	// OmittedByResult counts the omitted results by outcome, worst first.
	// +optional
	// +listType=map
	// +listMapKey=result
	// +kubebuilder:validation:MaxItems=6
	OmittedByResult []HealthReportResultCount `json:"omittedByResult,omitempty"`

	// ShortenedChecks is how many of the results in Checks had their summary or
	// details cut because they were very long.
	// +optional
	// +kubebuilder:validation:Minimum=0
	ShortenedChecks int32 `json:"shortenedChecks,omitempty"`
}

// HealthReportResultCount is a number of results with one outcome.
type HealthReportResultCount struct {
	// Result is the outcome counted.
	Result HealthReportResult `json:"result"`

	// Count is how many results had it.
	// +kubebuilder:validation:Minimum=1
	Count int32 `json:"count"`
}

// HealthReportAttribution records which runtime revision, under which
// delegated authority, produced a report, and how much that run actually
// covered (T045 of specs/012-addon-definition-runtime).
//
// A HealthReport is history, and history is only useful while it stays
// attributable: contracts/runtime.md requires that when a binding or grant
// recovers, "history remains attributable", and the lifecycle matrix keeps
// superseded evidence "with its original time/revision/context". Without this
// block a stored report is just a verdict and a timestamp, so a Pass produced
// under authority that has since been revoked, or under a definition revision
// that has since been replaced, reads exactly like one produced under the
// current one.
//
// It reuses the AddonCheck evidence vocabulary deliberately rather than
// restating it: the report is created FROM published evidence, and two
// independent spellings of the same context would be free to drift apart —
// which is precisely the divergence this field exists to make visible.
//
// It is optional and absent on reports from built-in adapters, which carry no
// runtime revision, no delegated binding and no dedicated identity to name.
type HealthReportAttribution struct {
	// Revision is the runtime definition revision that produced the report:
	// the definition incarnation plus the operator build and adapter version
	// that compiled it.
	// +optional
	Revision AddonCheckEvidenceRevision `json:"revision,omitempty"`

	// Authority is the delegated binding, dedicated identity, check context and
	// leadership epoch the producing run was attributed to.
	// +optional
	Authority AddonCheckEvidenceAuthority `json:"authority,omitempty"`

	// Coverage distinguishes an assessed verdict from a completed run that
	// evaluated nothing, so a Skipped entry in history cannot be mistaken for
	// an assessed-and-healthy one.
	// +optional
	Coverage AddonCheckEvidenceCoverage `json:"coverage,omitempty"`

	// Message explains the coverage in one line. A report produced by a
	// completed all-Skipped run carries exactly
	// [AddonCheckNoChecksEvaluatedMessage].
	// +optional
	// +kubebuilder:validation:MaxLength=1024
	Message string `json:"message,omitempty"`
}

// HealthReportSpec defines the desired state of HealthReport.
type HealthReportSpec struct {
	// SourceRef identifies the check resource that produced this report.
	SourceRef HealthReportTargetRef `json:"sourceRef"`

	// AddonType is the AddonCheck addon type used to select the adapter.
	// +optional
	AddonType string `json:"addonType,omitempty"`

	// AdapterName is the adapter identity that produced this report.
	// +optional
	AdapterName string `json:"adapterName,omitempty"`

	// AdapterVersion is the adapter implementation version.
	// +optional
	AdapterVersion string `json:"adapterVersion,omitempty"`

	// DetectedVersion is the installed addon release version detected for this
	// run, or empty when undetectable or not detected. Distinct from
	// AdapterVersion (the adapter's own version) — SKA-527. At most 256 bytes; a
	// longer one ends in "... (shortened)".
	// +optional
	DetectedVersion string `json:"detectedVersion,omitempty"`

	// ContractVersion is the adapter contract version used for this run.
	// +optional
	ContractVersion string `json:"contractVersion,omitempty"`

	// Result is the aggregate outcome across all checks.
	Result HealthReportResult `json:"result"`

	// Checks are the individual observations produced by the adapter. A report
	// that would be too large to store holds only some of them, chosen worst first
	// and stored in their original order; see Truncation.
	// +optional
	Checks []HealthReportCheck `json:"checks,omitempty"`

	// Truncation says what is missing from Checks because the report would have
	// been too large to store. Absent when Checks holds every result in full.
	// Result always covers every observation, including those left out.
	// +optional
	Truncation *HealthReportTruncation `json:"truncation,omitempty"`

	// ObservedAt is when the adapter run completed.
	ObservedAt metav1.Time `json:"observedAt"`

	// Duration is the total adapter run duration.
	// +optional
	Duration *metav1.Duration `json:"duration,omitempty"`

	// Attribution names the runtime revision and delegated authority this
	// report was produced under. Absent for built-in adapters, which have
	// neither.
	// +optional
	Attribution *HealthReportAttribution `json:"attribution,omitempty"`
}

// HealthReportStatus defines the observed state of HealthReport.
type HealthReportStatus struct {
}

// HealthReport is deliberately NOT in the "fathom" category, and that is a
// decision rather than an omission. The category exists so one command shows
// what a cluster's health intent is and how it is doing; reports are the
// evidence behind that, retained HistoryLimit-deep per check. With the default
// of 10, a cluster with twenty checks holds two hundred reports, so including
// them would leave `kubectl get fathom` dominated by history and the checks
// themselves buried — defeating the grouping it was added for. Reports remain
// listable directly with `kubectl get healthreports`.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Result",type=string,JSONPath=`.spec.result`
// +kubebuilder:printcolumn:name="Source",type=string,JSONPath=`.spec.sourceRef.kind`
// +kubebuilder:printcolumn:name="Name",type=string,JSONPath=`.spec.sourceRef.name`
// +kubebuilder:printcolumn:name="Observed",type=date,JSONPath=`.spec.observedAt`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// HealthReport is the Schema for the healthreports API.
type HealthReport struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec is immutable: a HealthReport is a point-in-time history record.
	// The operator only ever creates reports (createOrReuseHealthReport);
	// mutating one after the fact would rewrite history (SKA-576).
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
	// +kubebuilder:validation:Required
	Spec   HealthReportSpec   `json:"spec"`
	Status HealthReportStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// HealthReportList contains a list of HealthReport.
type HealthReportList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HealthReport `json:"items"`
}

func init() {
	SchemeBuilder.Register(&HealthReport{}, &HealthReportList{})
}
