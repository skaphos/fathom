/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package adapter

import (
	"context"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Adapter is the contract an addon adapter implements to be invoked by
// Fathom during AddonCheck reconciliation.
//
// Implementations must be safe for concurrent use: Fathom may invoke Run on
// the same Adapter instance from multiple goroutines for distinct AddonCheck
// resources.
type Adapter interface {
	// Name returns the stable identifier for this adapter, e.g. "cert-manager".
	// It is matched against AddonCheck.spec.addonType to select an adapter.
	Name() string

	// Version returns the adapter's own SemVer-formatted version, independent
	// of the contract version. Surfaced in HealthReport details for
	// auditability.
	Version() string

	// ContractVersion returns the SemVer-formatted contract version this
	// adapter was built against. Compared against Fathom's [ContractVersion]
	// via [EnsureCompatible] before Run is invoked.
	ContractVersion() string

	// Capabilities describes what this adapter can check. Fathom uses this to
	// validate AddonCheck policy and to route reconciliations.
	Capabilities() Capabilities

	// Run executes the configured checks and returns a Result. The returned
	// error is reserved for adapter-level failures (e.g. inability to reach
	// the API server); per-check failures must be reported as CheckResult
	// entries with [OutcomeFail] or [OutcomeError] inside the Result.
	//
	// Implementations must honor req.Timeout and the context's cancellation.
	Run(ctx context.Context, req Request) (Result, error)
}

// Capabilities advertises what addon kinds and check families an adapter
// supports. Fathom validates AddonCheck policy against this set.
type Capabilities struct {
	// AddonTypes are the addon-kind identifiers this adapter handles.
	// Most adapters declare exactly one (e.g. "cert-manager"); generic
	// adapters may declare several.
	AddonTypes []string

	// Families are the check families this adapter can run. Family names
	// are adapter-defined and are used as keys in Request.Policy.
	Families []Family
}

// ThresholdAdvertiser is an optional interface an [Adapter] may implement to
// advertise the policy threshold keys each family understands. When present,
// Fathom validates AddonCheck spec.policy.<family>.thresholds keys against
// the advertised set and surfaces unknown keys on the Accepted condition
// instead of silently ignoring them.
//
// This is an optional interface rather than a [Capabilities] field so that
// adding it — and evolving the surface later — stays additive under the 1.x
// contract: adapters that do not implement it simply opt out of threshold
// validation.
type ThresholdAdvertiser interface {
	// ThresholdKeys returns, per family, the threshold keys the adapter
	// understands. A family absent from the map advertises nothing and its
	// threshold keys are not validated.
	ThresholdKeys() map[Family][]string
}

// Family is the adapter-defined identifier for a group of related checks
// (e.g. "system_health", "issuer_health"). Family names are scoped to the
// adapter that declares them; Fathom does not impose a global namespace.
type Family string

// Request carries everything an Adapter needs to perform a single Run.
// Fathom constructs and owns the Request; adapters should treat all fields
// as read-only.
type Request struct {
	// Client is a controller-runtime client scoped with the adapter's
	// least-privilege RBAC. Adapters must not assume cluster-admin access.
	Client client.Client

	// Logger is the contextual logger. Adapters should derive child loggers
	// with WithValues rather than mutating this one.
	Logger logr.Logger

	// Target identifies the AddonCheck (or other custom resource) driving
	// this Run. Surfaced in CheckResult so reports can be traced back to
	// their source policy.
	Target TargetRef

	// Policy is the per-family configuration parsed from
	// AddonCheck.spec.policy. Families absent from the map are disabled.
	Policy map[Family]FamilyPolicy

	// Timeout is the upper bound for this Run, mirroring the AddonCheck's
	// spec.timeout. Adapters should also honor ctx.Done() — Fathom may
	// cancel mid-Run for reasons unrelated to the timeout.
	Timeout time.Duration

	// ProbeImage is the operator-supplied default container image for
	// adapters that launch probe pods (see internal/probe). Adapters that
	// do not launch probe pods ignore it. Empty means "no operator-level
	// default was configured"; adapters that need a probe image must then
	// fall back to a per-AddonCheck override or an adapter-local default.
	//
	// Available since contract version 0.2.0.
	ProbeImage string
}

// FamilyPolicy is the configuration block for a single check family.
// Thresholds are intentionally untyped (string-keyed strings) so the
// contract does not need to evolve when an adapter introduces a new knob.
// Fathom reserves warnRatio and failRatio for engine-level aggregation in
// contract 1.1.0 and later; adapters targeting that contract must not assign
// those keys private semantics.
type FamilyPolicy struct {
	// Enabled gates execution of the family. A FamilyPolicy with
	// Enabled=false is equivalent to the family being absent from
	// Request.Policy.
	Enabled bool

	// Namespaces narrows the family to a specific set of namespaces.
	// An empty slice means "all namespaces the adapter can see".
	Namespaces []string

	// LabelSelector narrows the family to resources matching the selector.
	// Nil means no label-based narrowing.
	LabelSelector *metav1.LabelSelector

	// Thresholds carries family-specific knobs (e.g. {"warnDays":"14"}).
	// Adapter authors document the keys they consume.
	Thresholds map[string]string
}

// Result is the aggregate output of a single Adapter.Run invocation.
type Result struct {
	// Checks are the individual check outcomes produced by this Run, in the
	// order the adapter chose to emit them. May be empty if no enabled
	// family produced an observation.
	Checks []CheckResult

	// Duration is the wall-clock time the Run consumed. Reported separately
	// from per-check durations so callers can measure adapter overhead.
	Duration time.Duration

	// DetectedVersion is the installed addon release version the adapter
	// detected for this run (e.g. from the app.kubernetes.io/version label or a
	// workload image tag), or "" when undetectable or when the adapter does not
	// detect versions. It is an addon-level datum — distinct from Version()
	// (the adapter's own SemVer) — mirrored to AddonCheck.status.detectedVersion
	// and HealthReport (SKA-527).
	DetectedVersion string
}

// CheckResult is the observation for a single check within a family.
type CheckResult struct {
	// Family is the family this check belongs to.
	Family Family

	// Outcome is the verdict for this check.
	Outcome Outcome

	// TargetRef is the resource the check observed. May differ from the
	// driving AddonCheck (e.g. a Certificate the cert-manager adapter
	// inspected on behalf of an AddonCheck).
	TargetRef TargetRef

	// Summary is a one-line, human-readable description of the outcome.
	// Required for non-Pass outcomes; recommended for Pass outcomes.
	Summary string

	// Details is a structured payload for machine consumption. Values are
	// strings to keep CheckResult serializable across process boundaries;
	// encode richer structure as JSON in a single key when needed.
	Details map[string]string

	// ObservedAt is the wall-clock time at which the check completed.
	ObservedAt time.Time

	// Duration is the wall-clock time this individual check consumed.
	Duration time.Duration
}

// Outcome is the verdict for a single check.
type Outcome string

// Outcome values. The split between [OutcomeFail] and [OutcomeError] is
// significant: Fail means the thing being checked is unhealthy; Error means
// the adapter could not determine its state. Aggregators should treat
// these differently.
const (
	// OutcomePass indicates the check observed a healthy state.
	OutcomePass Outcome = "Pass"
	// OutcomeWarn indicates a non-fatal anomaly (e.g. cert expiring soon).
	OutcomeWarn Outcome = "Warn"
	// OutcomeFail indicates the observed target is unhealthy.
	OutcomeFail Outcome = "Fail"
	// OutcomeError indicates the adapter itself could not complete the check.
	OutcomeError Outcome = "Error"
	// OutcomeSkipped indicates the check was intentionally not executed
	// (e.g. family disabled, target excluded by selector).
	OutcomeSkipped Outcome = "Skipped"
)

// Valid reports whether o is one of the defined Outcome constants.
func (o Outcome) Valid() bool {
	switch o {
	case OutcomePass, OutcomeWarn, OutcomeFail, OutcomeError, OutcomeSkipped:
		return true
	}
	return false
}

// FamilyOutcome returns the worst Outcome among the checks belonging to family,
// ranking Fail/Error above Warn above Pass. OutcomeSkipped (and any outcome not
// listed) is collapsed to Pass — it never raises the family verdict; several
// callers depend on this, and checkPods now emits Skipped routinely for
// all-terminating pod sets, so preserve the collapse. Families are independent:
// only that family's checks are considered, so a failure in one family does not
// taint another family's verdict. Checks for other families are ignored; a
// family with no checks yields OutcomePass. This is the canonical per-family
// roll-up adapters use for the fathom_adapter_run_duration_seconds{outcome}
// label and for per-family tracing span attributes.
func FamilyOutcome(checks []CheckResult, family Family) Outcome {
	worst := OutcomePass
	for _, c := range checks {
		if c.Family != family {
			continue
		}
		switch c.Outcome {
		case OutcomeError, OutcomeFail:
			return c.Outcome
		case OutcomeWarn:
			worst = OutcomeWarn
		}
	}
	return worst
}

// DetailAbsent is the well-known [CheckResult.Details] key set to "true" when a
// check's target is not installed — a NotFound named singleton, Service, webhook
// configuration, or CustomResourceDefinition. It cross-cuts Outcome: a required
// target scores [OutcomeFail] and an optional target [OutcomeSkipped], yet both
// carry this marker, so "not installed" stays queryable independent of the
// verdict and is counted into AddonCheck.status.absent (SKA-526).
//
// It is deliberately its own boolean key rather than a reason=Absent detail:
// Details["reason"] is already the persisted Kubernetes condition reason (e.g.
// "Ready"/"DoesNotExist") and Details["skipReason"] is the Skipped-only skip
// taxonomy. Absence is a fact about the target's existence, not a condition
// reason or a skip category.
const DetailAbsent = "absent"

// MarkAbsent records the [DetailAbsent] marker on details (allocating the map
// when nil) and returns it, so every adapter tags a not-installed target
// identically. Pass the details map the check already built, or nil.
func MarkAbsent(details map[string]string) map[string]string {
	if details == nil {
		details = map[string]string{}
	}
	details[DetailAbsent] = "true"
	return details
}

// IsAbsent reports whether details carries the [DetailAbsent] marker set by
// [MarkAbsent].
func IsAbsent(details map[string]string) bool {
	return details[DetailAbsent] == "true"
}

const (
	// DetailStaleness is the [CheckResult.Details] key that says why the state a
	// check read may be out of date. Like [DetailAbsent] it is its own key, so it
	// cannot be mistaken for the Kubernetes condition reason in
	// Details["reason"].
	DetailStaleness = "staleness"
	// StaleObservedGeneration is a [DetailStaleness] value: the condition's
	// observedGeneration is lower than the object's metadata.generation.
	StaleObservedGeneration = "StaleObservedGeneration"
)

// Version-gate [CheckResult.Details] keys and reasons (SKA-527). They mark the
// synthetic version-gate check an adapter emits when it detects the installed
// addon version and gates it against a supported semver range.
//
// Like [DetailAbsent], these are dedicated keys rather than a Details["reason"]
// detail: Details["reason"] is reserved for the mirrored Kubernetes condition
// reason. DetailVersionGate carries the categorical gate reason; the detected
// and supported values ride alongside so a HealthReport is self-describing.
const (
	// DetailVersionGate holds the gate reason: [ReasonUnsupportedAddonVersion]
	// or [ReasonVersionUnknown].
	DetailVersionGate = "versionGate"
	// DetailDetectedVersion holds the detected installed addon version, if any.
	DetailDetectedVersion = "detectedVersion"
	// DetailSupportedVersions holds the definition's supported semver range.
	DetailSupportedVersions = "supportedVersions"

	// ReasonUnsupportedAddonVersion marks a detected version outside the
	// supported range: Fathom's coverage of that version is uncertain (Warn),
	// not necessarily the addon being unhealthy.
	ReasonUnsupportedAddonVersion = "UnsupportedAddonVersion"
	// ReasonVersionUnknown marks a version that could not be detected while a
	// supported range was declared; the run proceeds best-effort (Warn).
	ReasonVersionUnknown = "VersionUnknown"
)

// MarkVersionGate records the version-gate reason and the detected/supported
// context on details (allocating the map when nil) and returns it, so every
// adapter tags a version gate identically. detected may be "" (unknown);
// supported is the declared range.
func MarkVersionGate(details map[string]string, reason, detected, supported string) map[string]string {
	if details == nil {
		details = map[string]string{}
	}
	details[DetailVersionGate] = reason
	if detected != "" {
		details[DetailDetectedVersion] = detected
	}
	if supported != "" {
		details[DetailSupportedVersions] = supported
	}
	return details
}

// TargetRef identifies a Kubernetes object without depending on a specific
// runtime.Object instance. Sufficient for HealthReport persistence.
type TargetRef struct {
	APIVersion string
	Kind       string
	Namespace  string
	Name       string
}
