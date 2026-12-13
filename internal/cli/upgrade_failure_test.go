/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// A rollout that is not Available in time leaves the new release in place
// by default and says how to recover (FR-026).
func TestUpgradeTimeoutLeavesTheRelease(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	env := upgradeEnv(t, "0.5.1", "0.5.1", nil, nil)
	env.rc.operatorReady = false
	_, _, err := execVerb(env.f, "upgrade", "--timeout", "30ms")
	if err == nil {
		t.Fatal("upgrade succeeded with an unavailable operator")
	}
	for _, want := range []string{
		"not Available within 30ms", "Available=False",
		"kubectl -n fathom-system describe deploy/fathom-fathom-operator",
		"--timeout 60ms",
		"helm rollback fathom -n fathom-system",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q:\n%v", want, err)
		}
	}
	if env.log.index("release:rollback") >= 0 {
		t.Error("rolled back without --rollback-on-failure")
	}
	if env.rc.releases["fathom-system/fathom"].AppVersion != "0.6.0" {
		t.Error("the new release was not left in place")
	}
}

func TestUpgradeRollbackOnFailure(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	env := upgradeEnv(t, "0.5.1", "0.5.1", nil, nil)
	env.rc.operatorReady = false
	_, _, err := execVerb(env.f, "upgrade", "--timeout", "30ms", "--rollback-on-failure")
	if err == nil || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("err = %v, want a rolled-back failure", err)
	}
	rb, up := env.log.index("release:rollback"), env.log.index("release:upgrade")
	if rb < 0 || rb < up {
		t.Errorf("events = %v, want a rollback after the upgrade", env.log.all())
	}
	// CRDs are never reverted: still stamped with the new release.
	crd := &apiextensionsv1.CustomResourceDefinition{}
	if err := env.c.Get(context.Background(), client.ObjectKey{Name: dnsCRD}, crd); err != nil {
		t.Fatal(err)
	}
	if crd.Annotations[crdVersionAnnotation] != "0.6.0" {
		t.Errorf("CRD reverted to %q", crd.Annotations[crdVersionAnnotation])
	}
}

// A new pod that never becomes ready fails the upgrade even though the old
// pod keeps the Deployment Available, and --rollback-on-failure fires
// (adversarial review F2).
func TestUpgradeDetectsAStuckSurge(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	env := upgradeEnv(t, "0.5.1", "0.5.1", nil, nil)
	env.rc.surgeStuck = true
	_, _, err := execVerb(env.f, "upgrade", "--timeout", "30ms", "--rollback-on-failure")
	if err == nil || !strings.Contains(err.Error(), "old replica") || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("err = %v, want a stuck-surge failure that rolled back", err)
	}
	if env.log.index("release:rollback") < 0 {
		t.Error("no rollback for a stuck surge")
	}
}

// A first install left failed has no revision to roll back to; the refusal
// points at uninstall instead (adversarial review F6).
func TestPendingRefusalForAFailedFirstInstall(t *testing.T) {
	r := pendingRefusal(&install{Release: "fathom", Namespace: "fathom-system", Revision: 1, ReleaseStatus: "failed"}, false)
	if strings.Contains(r.Next, "rollback") || !strings.Contains(r.Next, "fathomctl uninstall -n fathom-system") {
		t.Errorf("next = %q, want uninstall then reinstall", r.Next)
	}
	r = pendingRefusal(&install{Release: "fathom", Namespace: "fathom-system", Revision: 4, ReleaseStatus: "pending-upgrade"}, false)
	if !strings.Contains(r.Next, "helm rollback fathom -n fathom-system") {
		t.Errorf("next = %q, want a rollback for a later revision", r.Next)
	}
}

// --rollback-on-failure is refused before any change when the plan applies an
// incompatible CRD change, sanctioned or not (FR-029).
func TestUpgradeRollbackOnFailureRefusedWithIncompatibleChanges(t *testing.T) {
	withVersion(t, "v0.6.0", true)
	env := upgradeEnv(t, "0.5.1", "0.5.1", unboundClusterHealthChildren, nil)
	before := len(env.log.all())
	_, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds", "--rollback-on-failure")
	if err == nil || !strings.Contains(err.Error(), reasonRollbackRefused) {
		t.Fatalf("err = %v, want %s", err, reasonRollbackRefused)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("refused upgrade wrote %v", w)
	}
}

// After a replace no operator revision can run against the CRDs, so the
// recovery text must not steer the admin to helm rollback.
func TestUpgradeFailureAfterAReplaceDoesNotSuggestHelmRollback(t *testing.T) {
	env := replaceEnv(t)
	env.rc.operatorReady = false
	_, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds", "--timeout", "30ms")
	if err == nil {
		t.Fatal("upgrade succeeded with an unavailable operator")
	}
	if strings.Contains(err.Error(), "helm rollback") {
		t.Errorf("recovery text suggests helm rollback after a replace:\n%v", err)
	}
	if !strings.Contains(err.Error(), "RELEASE.md") {
		t.Errorf("recovery text does not point at the documented rollback:\n%v", err)
	}
}

// A retry after a replace and a timed-out rollout finds the release and the
// CRDs already at v0.7.0 and plans nothing, yet the revision `helm rollback`
// would restore is still the pre-replace v0.6.0 one: the second failure must
// keep suppressing the rollback advice the first one suppressed.
func TestUpgradeRetryAfterAFailedReplaceDoesNotSuggestHelmRollback(t *testing.T) {
	env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
	env.rc.operatorReady = false
	_, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds", "--timeout", "30ms")
	if err == nil || strings.Contains(err.Error(), "helm rollback") {
		t.Fatalf("first failure = %v, want a failure without helm rollback advice", err)
	}
	_, _, err = execVerb(env.f, "upgrade", "--timeout", "30ms")
	if err == nil {
		t.Fatal("retry succeeded with an unavailable operator")
	}
	if strings.Contains(err.Error(), "helm rollback") {
		t.Errorf("the retry's recovery text suggests helm rollback to the pre-replace revision:\n%v", err)
	}
	if !strings.Contains(err.Error(), "RELEASE.md") {
		t.Errorf("the retry's recovery text does not point at the documented rollback:\n%v", err)
	}
}

// Past the stop that replaced the CRDs, the previous revision runs against
// them, so a failed same-version retry still offers helm rollback.
func TestUpgradeRetryPastTheReplaceStillSuggestsHelmRollback(t *testing.T) {
	withVersion(t, "v0.7.1", true)
	env := upgradeEnv(t, "0.7.1", "0.7.1", nil, nil)
	env.rc.operatorReady = false
	if err := env.rc.writeManager(context.Background(), env.rc.releases["fathom-system/fathom"], false); err != nil {
		t.Fatal(err)
	}
	_, _, err := execVerb(env.f, "upgrade", "--timeout", "30ms")
	if err == nil || !strings.Contains(err.Error(), "helm rollback fathom -n fathom-system") {
		t.Errorf("err = %v, want the helm rollback line", err)
	}
}

// A Helm error after the replace leaves a failed 0.7.0 revision. The recovery
// text recommends "retry: fathomctl upgrade"; that retry must not dead-end on
// a pending refusal that recommends `helm rollback` to the pre-replace 0.6.0
// operator, which cannot run against the v1 CRDs. It fixes forward instead.
func TestUpgradeRetryAfterAHelmErrorFollowingAReplace(t *testing.T) {
	env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
	env.rc.upgradeErr = errors.New("helm upgrade: timed out waiting for the condition")
	_, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds")
	if err == nil || strings.Contains(err.Error(), "helm rollback") || !strings.Contains(err.Error(), "retry:   fathomctl upgrade") {
		t.Fatalf("first failure = %v, want the retry advice and no helm rollback", err)
	}
	if rel := env.rc.releases["fathom-system/fathom"]; rel.Status != releaseFailed {
		t.Fatalf("release status = %s, want the failed revision Helm leaves", rel.Status)
	}
	env.rc.upgradeErr = nil
	out, _, err := execVerb(env.f, "upgrade")
	if err != nil {
		if strings.Contains(err.Error(), "helm rollback") {
			t.Fatalf("the recommended retry steers to helm rollback after a replace:\n%v", err)
		}
		t.Fatalf("the recommended retry failed: %v\n%s", err, out)
	}
	if rel := env.rc.releases["fathom-system/fathom"]; rel.Status != releaseDeployed || rel.AppVersion != "0.7.0" {
		t.Errorf("release after the retry = %s %s, want deployed 0.7.0", rel.Status, rel.AppVersion)
	}
}

// Any other pending state after a replace is still refused, but without the
// helm rollback advice.
func TestPendingRefusalAfterAReplaceDoesNotSuggestHelmRollback(t *testing.T) {
	withVersion(t, "v0.7.0", true)
	env := upgradeEnv(t, "0.7.0", "0.7.0", nil, nil)
	env.rc.releases["fathom-system/fathom"].Status = "pending-upgrade"
	env.rc.releases["fathom-system/fathom"].Revision = 3
	_, _, err := execVerb(env.f, "upgrade")
	if err == nil || !strings.Contains(err.Error(), reasonReleasePending) {
		t.Fatalf("err = %v, want %s", err, reasonReleasePending)
	}
	if strings.Contains(err.Error(), "helm rollback") || !strings.Contains(err.Error(), "RELEASE.md") {
		t.Errorf("pending refusal after a replace = %v, want RELEASE.md and no helm rollback", err)
	}
}

// An earlier attempt replaced the CRDs but failed before Helm recorded the
// upgrade: the release is still 0.6.0 over v1 CRDs recorded at 0.7.0, so the
// plan has no replace and no finding. --rollback-on-failure must still be
// refused: a rollback would restore the alpha-only operator over v1 CRDs.
func TestUpgradeRollbackOnFailureRefusedAfterAPartialMigration(t *testing.T) {
	withVersion(t, "v0.7.0", true)
	env := upgradeEnv(t, "0.6.0", "0.7.0", nil, nil)
	before := len(env.log.all())
	_, _, err := execVerb(env.f, "upgrade", "--rollback-on-failure")
	if err == nil || !strings.Contains(err.Error(), reasonRollbackRefused) {
		t.Fatalf("err = %v, want %s", err, reasonRollbackRefused)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("refused upgrade wrote %v", w)
	}
}

// Once CRDs are replaced, a later Helm error or Availability timeout ends
// the upgrade without a structured result. The completed replacements must
// still be reported: on stderr for -o json/yaml, so stdout stays valid (here
// empty), and in the table output otherwise.
func TestUpgradeFailureAfterAReplaceReportsTheCompletedReplacements(t *testing.T) {
	const line = "replaced crd/" + addonCheckCRD + ": removed 1 objects"
	failures := map[string]func(env *lifecycleEnv){
		"helm error": func(env *lifecycleEnv) { env.rc.upgradeErr = errors.New("helm upgrade: injected failure") },
		"timeout":    func(env *lifecycleEnv) { env.rc.operatorReady = false },
	}
	for name, fail := range failures {
		for _, format := range []string{"table", "json", "yaml"} {
			t.Run(name+"/"+format, func(t *testing.T) {
				env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
				fail(env)
				args := []string{"--accept-incompatible-crds", "--timeout", "30ms"}
				if format != "table" {
					args = append(args, "-o", format)
				}
				out, errOut, err := execVerb(env.f, "upgrade", args...)
				if err == nil {
					t.Fatal("upgrade succeeded despite the injected failure")
				}
				if format == "table" {
					if !strings.Contains(out, line) {
						t.Errorf("table output lacks the completed replacement:\n%s", out)
					}
					return
				}
				if !strings.Contains(errOut, line) {
					t.Errorf("stderr lacks the completed replacement:\nstderr: %s\nerr: %v", errOut, err)
				}
				if strings.TrimSpace(out) != "" {
					t.Errorf("stdout must stay valid structured output (nothing is emitted on failure), got:\n%s", out)
				}
			})
		}
	}
}
