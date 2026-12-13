/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The 0.6.x -> 0.7.0 shape: the check CRDs serve and store v1alpha1 while
// this release's CRDs serve v1 (contracts/cli-upgrade-export.md).

const addonCheckCRD = "addonchecks.fathom.skaphos.io"

func alphaCheckCRDs(c *apiextensionsv1.CustomResourceDefinition) {
	if c.Spec.Names.Kind == "AddonDefinition" || c.Spec.Names.Kind == "AddonDefinitionBinding" {
		return
	}
	c.Spec.Versions[0].Name = alphaVersion
	c.Status.StoredVersions = []string{alphaVersion}
}

func alphaAddonCheck(ns, name string) unstructured.Unstructured {
	u := unstructured.Unstructured{}
	u.SetAPIVersion("fathom.skaphos.io/" + alphaVersion)
	u.SetKind("AddonCheck")
	u.SetNamespace(ns)
	u.SetName(name)
	return u
}

// replaceEnv is a 0.6.0 install whose seven check CRDs still serve alpha,
// holding the given alpha AddonChecks, seen by a v0.7.0 CLI.
func replaceEnv(t *testing.T, checks ...unstructured.Unstructured) *lifecycleEnv {
	t.Helper()
	withVersion(t, "v0.7.0", true)
	env := upgradeEnv(t, "0.6.0", "0.6.0", alphaCheckCRDs, nil)
	env.alpha["AddonCheckList"] = checks
	return env
}

func TestPlanDetectsAStoredVersionReplacement(t *testing.T) {
	env := replaceEnv(t, alphaAddonCheck("team-b", "zeta"), alphaAddonCheck("team-a", "coredns"))
	targets, err := targetCRDs()
	if err != nil {
		t.Fatal(err)
	}
	plans, err := planCRDs(context.Background(), env.c, targets, withInventory)
	if err != nil {
		t.Fatal(err)
	}
	var addon, definition *crdPlan
	for i := range plans {
		switch plans[i].Name {
		case addonCheckCRD:
			addon = &plans[i]
		case "addondefinitions.fathom.skaphos.io":
			definition = &plans[i]
		}
	}
	if addon == nil || addon.Action != crdReplace || addon.FromVersion != alphaVersion || addon.ToVersion != "v1" {
		t.Fatalf("addonchecks plan = %+v, want replace v1alpha1 -> v1", addon)
	}
	if got := len(addon.Inventory); got != 2 || addon.Inventory[0].String() != "team-a/coredns" || addon.Inventory[1].String() != "team-b/zeta" {
		t.Fatalf("inventory = %v, want the two checks sorted by namespace then name", addon.Inventory)
	}
	if definition == nil || definition.Action != crdUnchanged {
		t.Fatalf("addondefinitions plan = %+v, want unchanged (it stays alpha)", definition)
	}
	found := false
	for _, f := range addon.Findings {
		if f.Check == "storedVersionRemoval" && f.Path == "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("findings = %+v, want a CRD-level storedVersionRemoval", addon.Findings)
	}
}

func TestUpgradeReplaceRefusesWithTheInventoryUntilAcknowledged(t *testing.T) {
	env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
	before := len(env.log.all())
	out, _, err := execVerb(env.f, "upgrade")
	if err == nil || !strings.Contains(err.Error(), reasonAckRequired) {
		t.Fatalf("err = %v, want %s", err, reasonAckRequired)
	}
	for _, want := range []string{
		"replace crd/" + addonCheckCRD + " (v1alpha1 -> v1): 1 objects will be removed",
		"  team-a/coredns",
		"  and their HealthReport history",
		"replace crd/healthreports.fathom.skaphos.io (v1alpha1 -> v1): 0 objects will be removed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("plan output lacks %q:\n%s", want, out)
		}
	}
	if !strings.Contains(err.Error(), "1 objects will be removed") || !strings.Contains(err.Error(), "issues/149") {
		t.Errorf("acknowledgement detail should name the removal and the sanction: %v", err)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("refused upgrade changed the cluster: %v", w)
	}
}

func TestUpgradeReplaceWithNoObjectsNeedsNoAcknowledgement(t *testing.T) {
	env := replaceEnv(t)
	out, _, err := execVerb(env.f, "upgrade")
	if err != nil {
		t.Fatalf("upgrade with an empty inventory: %v\n%s", err, out)
	}
	if !strings.Contains(out, "replaced crd/"+addonCheckCRD+": removed 0 objects") {
		t.Errorf("output lacks the replaced line:\n%s", out)
	}
}

func TestUpgradeReplacesTheCRDsWithTheFlag(t *testing.T) {
	env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
	before := len(env.log.all())
	out, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds")
	if err != nil {
		t.Fatalf("upgrade --accept-incompatible-crds: %v\n%s", err, out)
	}
	events := env.log.all()[before:]
	del, create, rel := -1, -1, -1
	for i, e := range events {
		switch {
		case e == "delete CustomResourceDefinition /"+addonCheckCRD && del < 0:
			del = i
		case e == "create CustomResourceDefinition /"+addonCheckCRD && create < 0:
			create = i
		case strings.HasPrefix(e, "release:upgrade"):
			rel = i
		}
	}
	if del < 0 || create < 0 || rel < 0 || del >= create || create >= rel {
		t.Fatalf("events = %v, want delete, then create, then the release upgrade", events)
	}
	for _, e := range events {
		if strings.HasPrefix(e, "update CustomResourceDefinition /"+addonCheckCRD) {
			t.Fatalf("a replaced CRD must not be updated in place: %v", events)
		}
	}
	if !strings.Contains(out, "replaced crd/"+addonCheckCRD+": removed 1 objects") {
		t.Errorf("output lacks the replaced line:\n%s", out)
	}
	got := &apiextensionsv1.CustomResourceDefinition{}
	if err := env.c.Get(context.Background(), client.ObjectKey{Name: addonCheckCRD}, got); err != nil {
		t.Fatal(err)
	}
	if len(got.Spec.Versions) != 1 || got.Spec.Versions[0].Name != "v1" || got.Annotations[crdVersionAnnotation] != "0.7.0" {
		t.Errorf("live CRD after replace: versions=%v annotation=%q", got.Spec.Versions, got.Annotations[crdVersionAnnotation])
	}
}

func TestUpgradeReplaceDryRunPrintsTheInventoryAndChangesNothing(t *testing.T) {
	env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
	before := len(env.log.all())
	out, _, err := execVerb(env.f, "upgrade", "--dry-run", "--accept-incompatible-crds")
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !strings.Contains(out, "replace crd/"+addonCheckCRD+" (v1alpha1 -> v1): 1 objects will be removed") {
		t.Errorf("dry-run plan lacks the inventory:\n%s", out)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("dry run changed the cluster: %v", w)
	}
}

func TestUpgradeReplaceRefusesRollbackOnFailure(t *testing.T) {
	env := replaceEnv(t)
	_, _, err := execVerb(env.f, "upgrade", "--rollback-on-failure", "--accept-incompatible-crds")
	if err == nil || !strings.Contains(err.Error(), reasonRollbackRefused) {
		t.Fatalf("err = %v, want %s", err, reasonRollbackRefused)
	}
}

func TestUpgradeReplaceRefusesWhenTheInventoryCannotBeListed(t *testing.T) {
	env := replaceEnv(t)
	env.listForbidden["AddonCheckList"] = true
	out, _, err := execVerb(env.f, "upgrade")
	if err == nil || !strings.Contains(err.Error(), reasonAckRequired) {
		t.Fatalf("err = %v, want %s (an unlistable inventory still needs consent)", err, reasonAckRequired)
	}
	if !strings.Contains(out, "objects could not be listed") {
		t.Errorf("plan should say the inventory failed:\n%s", out)
	}
}

func TestUpgradeReplaceTreatsAVanishedCRDAsReplaced(t *testing.T) {
	env := replaceEnv(t)
	deleted := false
	env.beforeDelete = func(obj client.Object) error {
		if crd, ok := obj.(*apiextensionsv1.CustomResourceDefinition); ok && crd.Name == addonCheckCRD && !deleted {
			deleted = true
			// Someone else removed it between the plan and the delete.
			return env.c.Delete(context.Background(), crd)
		}
		return nil
	}
	if _, _, err := execVerb(env.f, "upgrade"); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
}

func TestInstallOverLeftoverAlphaCRDsRefuses(t *testing.T) {
	withVersion(t, "v0.7.0", true)
	env := newLifecycleEnv(t, append(liveCRDs(t, "0.6.0", alphaCheckCRDs), namespaceObj("fathom-system"))...)
	env.alpha["AddonCheckList"] = []unstructured.Unstructured{alphaAddonCheck("team-a", "coredns")}
	before := len(env.log.all())
	_, _, err := execVerb(env.f, "install", "--accept-incompatible-crds")
	if err == nil || !strings.Contains(err.Error(), reasonLeftoverStoredVersion) {
		t.Fatalf("err = %v, want %s", err, reasonLeftoverStoredVersion)
	}
	if !strings.Contains(err.Error(), "fathomctl export") || !strings.Contains(err.Error(), "kubectl delete crd "+addonCheckCRD) {
		t.Errorf("refusal should name the export-delete-install sequence: %v", err)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("refused install changed the cluster: %v", w)
	}
}

func TestStatusNamesTheUpgradeRequiredForAlphaCRDs(t *testing.T) {
	env := replaceEnv(t)
	out, _, err := execVerb(env.f, "status")
	if err == nil {
		t.Fatal("status must exit 1 while a CRD is outdated")
	}
	if !strings.Contains(out, "serves v1alpha1; run fathomctl export, then fathomctl upgrade") {
		t.Errorf("status output lacks the upgrade-required reason:\n%s", out)
	}
}

// Helm never touches crds/ on upgrade, so a Helm-managed install can sit at
// 0.7.0 with CRDs that still store v1alpha1. The same-version fathomctl
// upgrade that `status` recommends must judge the replace by 0.7.0's own
// sanction instead of dead-ending on unsanctioned-incompatible.
func TestUpgradeAtTheSameVersionStillSanctionsTheReplace(t *testing.T) {
	withVersion(t, "v0.7.0", true)
	env := upgradeEnv(t, "0.7.0", "0.6.0", alphaCheckCRDs, nil)
	env.alpha["AddonCheckList"] = []unstructured.Unstructured{alphaAddonCheck("team-a", "coredns")}
	_, _, err := execVerb(env.f, "upgrade")
	if err == nil || !strings.Contains(err.Error(), reasonAckRequired) {
		t.Fatalf("err = %v, want %s", err, reasonAckRequired)
	}
	out, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds")
	if err != nil {
		t.Fatalf("same-version upgrade --accept-incompatible-crds: %v\n%s", err, out)
	}
	if !strings.Contains(out, "replaced crd/"+addonCheckCRD+": removed 1 objects") {
		t.Errorf("output lacks the replaced line:\n%s", out)
	}
}

// A replace deletes CRDs; the generic preflight never asked for that verb, so
// an identity with create/update/get would have failed part-way through.
func TestUpgradeReplaceRefusesWithoutDeleteOnCRDs(t *testing.T) {
	env := replaceEnv(t)
	env.denied["delete customresourcedefinitions"] = true
	before := len(env.log.all())
	_, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds")
	if err == nil || !strings.Contains(err.Error(), reasonMissingPermissions) || !strings.Contains(err.Error(), "delete customresourcedefinitions") {
		t.Fatalf("err = %v, want missing-permissions naming delete customresourcedefinitions", err)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("refused upgrade changed the cluster: %v", w)
	}
}

// Without a sanction on the path, the refusal must name the documented manual
// sequence rather than the generic "apply the new CRD manually" advice, which
// the API server rejects for a stored version.
func TestUpgradeReplaceWithoutASanctionPointsAtTheManualSequence(t *testing.T) {
	withVersion(t, "v0.6.1", true)
	env := upgradeEnv(t, "0.6.0", "0.6.0", alphaCheckCRDs, nil)
	_, _, err := execVerb(env.f, "upgrade")
	if err == nil || !strings.Contains(err.Error(), reasonUnsanctioned) {
		t.Fatalf("err = %v, want %s", err, reasonUnsanctioned)
	}
	if !strings.Contains(err.Error(), "RELEASE.md") {
		t.Errorf("refusal does not point at the documented sequence:\n%v", err)
	}
}

// The same-version window must not let 0.7.0's "*" swap sanction rewrite
// CRDs a later 0.7.x applied: upgrade refuses CRDs recorded by a newer
// release before any sanction is judged, as install already did.
func TestUpgradeRefusesCRDsRecordedByANewerRelease(t *testing.T) {
	withVersion(t, "v0.7.0", true)
	env := upgradeEnv(t, "0.7.0", "0.7.1", unboundClusterHealthChildren, nil)
	before := len(env.log.all())
	_, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds")
	if err == nil || !strings.Contains(err.Error(), reasonCRDDowngrade) {
		t.Fatalf("err = %v, want %s", err, reasonCRDDowngrade)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("refused upgrade changed the cluster: %v", w)
	}
}

// The same-version window counts 0.7.0's own "*" sanctions, but those cover
// the alpha-to-v1 swap only. Re-applying 0.7.0 over a v1 DNSCheck CRD whose
// targets limit was relaxed would tighten that limit; it must be refused as
// unsanctioned, not licensed by the swap entry.
func TestUpgradeAtTheSameVersionDoesNotSanctionAPropertyWithTheSwapEntry(t *testing.T) {
	withVersion(t, "v0.7.0", true)
	env := upgradeEnv(t, "0.7.0", "0.7.0", func(c *apiextensionsv1.CustomResourceDefinition) {
		if c.Name != dnsCRD {
			return
		}
		spec := crdSchema(c).Properties["spec"]
		targets := spec.Properties["targets"]
		relaxed := int64(64)
		targets.MaxItems = &relaxed
		spec.Properties["targets"] = targets
		crdSchema(c).Properties["spec"] = spec
	}, nil)
	before := len(env.log.all())
	_, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds")
	if err == nil || !strings.Contains(err.Error(), reasonUnsanctioned) {
		t.Fatalf("err = %v, want %s", err, reasonUnsanctioned)
	}
	if !strings.Contains(err.Error(), "^.spec.targets") {
		t.Errorf("refusal should name the property:\n%v", err)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("refused upgrade changed the cluster: %v", w)
	}
}

// The delete is bound to the CRD the plan inventoried. If another upgrade
// replaced it in between and users recreated checks under the new CRD, the
// UID precondition makes the API server refuse, and the upgrade aborts with
// the new CRD (and its objects) intact rather than deleting them by name.
func TestUpgradeReplaceAbortsWhenTheCRDWasReplacedConcurrently(t *testing.T) {
	env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
	swapped := false
	env.beforeDelete = func(obj client.Object) error {
		crd, ok := obj.(*apiextensionsv1.CustomResourceDefinition)
		if !ok || crd.Name != addonCheckCRD || swapped {
			return nil
		}
		swapped = true
		// A concurrent upgrade replaced the CRD after this plan was made.
		ctx := context.Background()
		old := &apiextensionsv1.CustomResourceDefinition{}
		if err := env.c.Get(ctx, client.ObjectKey{Name: addonCheckCRD}, old); err != nil {
			return err
		}
		if err := env.c.Delete(ctx, old); err != nil {
			return err
		}
		fresh := old.DeepCopy()
		fresh.ResourceVersion = ""
		fresh.UID = "uid-concurrent-replacement"
		fresh.Spec.Versions[0].Name = "v1"
		fresh.Status.StoredVersions = []string{"v1"}
		return env.c.Create(ctx, fresh)
	}
	_, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds")
	if err == nil || !strings.Contains(err.Error(), "changed since the plan listed its objects") {
		t.Fatalf("err = %v, want the replace to abort on a changed CRD identity", err)
	}
	got := &apiextensionsv1.CustomResourceDefinition{}
	if err := env.c.Get(context.Background(), client.ObjectKey{Name: addonCheckCRD}, got); err != nil {
		t.Fatalf("the concurrently created CRD was removed: %v", err)
	}
	if got.UID != "uid-concurrent-replacement" {
		t.Errorf("live CRD uid = %q, want the concurrent replacement left in place", got.UID)
	}
	for _, e := range env.log.all() {
		if strings.HasPrefix(e, "release:upgrade") {
			t.Errorf("the release was upgraded after an aborted replace: %v", env.log.all())
		}
	}
}

// With --accept-incompatible-crds a replace goes ahead over an inventory that
// could not be listed; what it removed is then unknown, and neither the text
// nor the structured result may claim it removed nothing.
func TestUpgradeReplaceOverAnUnlistedInventoryReportsAnUnknownCount(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
		env.listForbidden["AddonCheckList"] = true
		out, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds")
		if err != nil {
			t.Fatalf("upgrade --accept-incompatible-crds: %v\n%s", err, out)
		}
		if strings.Contains(out, "replaced crd/"+addonCheckCRD+": removed 0 objects") {
			t.Errorf("an unlisted inventory was reported as zero removed objects:\n%s", out)
		}
		if !strings.Contains(out, "replaced crd/"+addonCheckCRD+": removed an unknown number of objects") {
			t.Errorf("output lacks the unknown-count line:\n%s", out)
		}
	})
	t.Run("json", func(t *testing.T) {
		env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
		env.listForbidden["AddonCheckList"] = true
		out, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds", "-o", "json")
		if err != nil {
			t.Fatalf("upgrade -o json: %v\n%s", err, out)
		}
		var plan struct {
			CRDs []struct {
				Name                  string
				RemovedObjects        *int
				RemovedObjectsUnknown bool
			}
		}
		if err := json.Unmarshal([]byte(out), &plan); err != nil {
			t.Fatalf("decode: %v\n%s", err, out)
		}
		for _, c := range plan.CRDs {
			if c.Name != addonCheckCRD {
				continue
			}
			if !c.RemovedObjectsUnknown || c.RemovedObjects != nil {
				t.Errorf("%s: removedObjectsUnknown=%v removedObjects=%v, want unknown and no count", c.Name, c.RemovedObjectsUnknown, c.RemovedObjects)
			}
			return
		}
		t.Fatalf("no %s in the result:\n%s", addonCheckCRD, out)
	})
}

// dualServedAddonCheck is a promoted AddonCheck CRD that still serves
// v1alpha1 next to v1 but stores only v1: no stored version is dropped, so
// it is not a replace, yet alpha is still available.
func dualServedAddonCheck(c *apiextensionsv1.CustomResourceDefinition) {
	if c.Name != addonCheckCRD {
		return
	}
	alpha := *c.Spec.Versions[0].DeepCopy()
	alpha.Name, alpha.Storage = alphaVersion, false
	c.Spec.Versions = append(c.Spec.Versions, alpha)
	c.Status.StoredVersions = []string{"v1"}
}

// Status must look at what the live CRD serves, not only at the replace
// action (a dropped stored version) and the release annotation: a dual-served
// CRD recorded at the operator's release is not current while alpha is served.
func TestStatusReportsACRDThatStillServesAlpha(t *testing.T) {
	withVersion(t, "v0.7.0", true)
	env := statusEnv(t, "0.7.0", liveCRDs(t, "0.7.0", dualServedAddonCheck), true, "")
	out, _, err := execVerb(env.f, "status")
	if err == nil {
		t.Fatalf("status must exit 1 while a CRD still serves alpha:\n%s", out)
	}
	if !strings.Contains(out, "still serves v1alpha1, which v0.7.0 no longer serves; run fathomctl upgrade") || !strings.Contains(out, "8/9 current") {
		t.Errorf("status output lacks the served-version reason:\n%s", out)
	}
	// The upgrade status recommends removes the served version in place.
	if out, _, err := execVerb(env.f, "upgrade"); err != nil {
		t.Fatalf("same-version upgrade: %v\n%s", err, out)
	}
	if out, _, err := execVerb(env.f, "status"); err != nil || !strings.Contains(out, "9/9 current") {
		t.Errorf("status after the upgrade = %v:\n%s", err, out)
	}
}

// When a later replace fails, the replaces that already completed have
// deleted objects irreversibly: the failure must name them (in every output
// format), and must not claim the unattempted ones.
func TestUpgradeReplaceFailureReportsTheCompletedReplacements(t *testing.T) {
	for _, format := range []string{"table", "json"} {
		t.Run(format, func(t *testing.T) {
			env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
			env.beforeDelete = func(obj client.Object) error {
				if crd, ok := obj.(*apiextensionsv1.CustomResourceDefinition); ok && crd.Name == "clusterhealths.fathom.skaphos.io" {
					return errors.New("injected delete failure")
				}
				return nil
			}
			args := []string{"--accept-incompatible-crds"}
			if format == "json" {
				args = append(args, "-o", "json")
			}
			out, _, err := execVerb(env.f, "upgrade", args...)
			if err == nil || !strings.Contains(err.Error(), "injected delete failure") {
				t.Fatalf("err = %v, want the injected failure", err)
			}
			if !strings.Contains(err.Error(), "replaced crd/"+addonCheckCRD+": removed 1 objects") {
				t.Errorf("the failure does not report the completed replace:\n%v", err)
			}
			for _, notYet := range []string{"replaced crd/clusterhealths", "replaced crd/dnschecks", "replaced crd/healthchecks"} {
				if strings.Contains(err.Error(), notYet) || strings.Contains(out, notYet) {
					t.Errorf("an unattempted or failed replace is reported as done (%s):\n%v\n%s", notYet, err, out)
				}
			}
		})
	}
}

// A replace runs without --accept-incompatible-crds only because the plan
// found no objects. If a writer creates one after the plan, the replace must
// abort before deleting: the CRD and the object stay, and the operator is
// not upgraded.
func TestUpgradeReplaceAbortsWhenAnEmptyKindGainsAnObject(t *testing.T) {
	env := replaceEnv(t)
	env.afterAlphaList = func(kind string) {
		if kind == "AddonCheckList" {
			// A writer creates an alpha AddonCheck after the plan.
			env.alpha["AddonCheckList"] = []unstructured.Unstructured{alphaAddonCheck("team-a", "late")}
		}
	}
	_, _, err := execVerb(env.f, "upgrade")
	if err == nil || !strings.Contains(err.Error(), "gained 1 object(s) since the plan found none") {
		t.Fatalf("err = %v, want the replace to abort on a non-empty kind", err)
	}
	got := &apiextensionsv1.CustomResourceDefinition{}
	if err := env.c.Get(context.Background(), client.ObjectKey{Name: addonCheckCRD}, got); err != nil {
		t.Fatalf("the CRD was deleted: %v", err)
	}
	if got.Spec.Versions[0].Name != alphaVersion || len(env.alpha["AddonCheckList"]) != 1 {
		t.Errorf("the CRD or its object changed: versions=%v objects=%d", got.Spec.Versions, len(env.alpha["AddonCheckList"]))
	}
	for _, e := range env.log.all() {
		if strings.HasPrefix(e, "release:upgrade") || e == "delete CustomResourceDefinition /"+addonCheckCRD {
			t.Errorf("aborted replace still wrote %q: %v", e, env.log.all())
		}
	}
}

// With --accept-incompatible-crds, consent covers whatever is there, so a
// late object does not stop the replace; the result must count it among the
// removed objects rather than repeat the plan's empty snapshot.
func TestUpgradeReplaceWithTheFlagIgnoresALateObject(t *testing.T) {
	for _, format := range []string{"table", "json"} {
		t.Run(format, func(t *testing.T) {
			env := replaceEnv(t)
			env.afterAlphaList = func(kind string) {
				if kind == "AddonCheckList" {
					env.alpha["AddonCheckList"] = []unstructured.Unstructured{alphaAddonCheck("team-a", "late")}
				}
			}
			args := []string{"--accept-incompatible-crds"}
			if format == "json" {
				args = append(args, "-o", "json")
			}
			out, _, err := execVerb(env.f, "upgrade", args...)
			if err != nil {
				t.Fatalf("upgrade --accept-incompatible-crds: %v\n%s", err, out)
			}
			if format == "table" {
				if !strings.Contains(out, "replaced crd/"+addonCheckCRD+": removed 1 objects (listed just before the delete)") {
					t.Errorf("output does not count the late object:\n%s", out)
				}
				return
			}
			var plan struct {
				CRDs []struct {
					Name                  string
					RemovedObjects        int
					RemovedObjectsUnknown bool
				}
			}
			if err := json.Unmarshal([]byte(out), &plan); err != nil {
				t.Fatalf("decode: %v\n%s", err, out)
			}
			for _, c := range plan.CRDs {
				if c.Name == addonCheckCRD {
					if c.RemovedObjects != 1 || c.RemovedObjectsUnknown {
						t.Errorf("removedObjects=%d unknown=%v, want 1 counted just before the delete", c.RemovedObjects, c.RemovedObjectsUnknown)
					}
					return
				}
			}
			t.Fatalf("no %s in the result:\n%s", addonCheckCRD, out)
		})
	}
}

// If creating the v1 CRD fails after the delete went through, the CRD and its
// objects are already gone: the error and every summary must say so (with
// the count), in table and structured output, and a rerun of the upgrade
// creates the missing CRD fresh.
func TestUpgradeReplaceReportsADeletedCRDThatWasNotRecreated(t *testing.T) {
	for _, format := range []string{"table", "json"} {
		t.Run(format, func(t *testing.T) {
			env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
			failed := false
			env.beforeCreate = func(obj client.Object) error {
				if crd, ok := obj.(*apiextensionsv1.CustomResourceDefinition); ok && crd.Name == addonCheckCRD && !failed {
					failed = true
					return errors.New("injected create failure")
				}
				return nil
			}
			args := []string{"--accept-incompatible-crds"}
			if format == "json" {
				args = append(args, "-o", "json")
			}
			out, errOut, err := execVerb(env.f, "upgrade", args...)
			if err == nil {
				t.Fatal("upgrade succeeded despite the injected create failure")
			}
			for _, want := range []string{
				"CRD " + addonCheckCRD + " was deleted (removed 1 objects",
				"rerun fathomctl upgrade to create it",
				"deleted crd/" + addonCheckCRD + ", not recreated: removed 1 objects",
			} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error lacks %q:\n%v", want, err)
				}
			}
			if format == "json" && strings.TrimSpace(out) != "" {
				t.Errorf("stdout must stay free of partial structured output:\n%s\nstderr: %s", out, errOut)
			}
			if strings.Contains(err.Error(), "replaced crd/"+addonCheckCRD) {
				t.Errorf("a CRD that was not recreated is reported as replaced:\n%v", err)
			}

			// The rerun the error recommends plans the missing CRD as an add.
			env.alpha["AddonCheckList"] = nil
			if out, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds"); err != nil {
				t.Fatalf("rerun: %v\n%s", err, out)
			}
			got := &apiextensionsv1.CustomResourceDefinition{}
			if err := env.c.Get(context.Background(), client.ObjectKey{Name: addonCheckCRD}, got); err != nil {
				t.Fatalf("the rerun did not create the CRD: %v", err)
			}
			if got.Spec.Versions[0].Name != "v1" {
				t.Errorf("recreated CRD serves %v, want v1", got.Spec.Versions)
			}
		})
	}
}

// status only judges CRD versions: on an alpha install it must not list the
// checks and HealthReports a replace would remove (a large report history
// would make it slow and memory-hungry), while upgrade still takes the
// inventory it needs for consent.
func TestStatusDoesNotListTheReplaceInventory(t *testing.T) {
	env := replaceEnv(t, alphaAddonCheck("team-a", "coredns"))
	if _, _, err := execVerb(env.f, "status"); err == nil {
		t.Fatal("status must exit 1 while a CRD is outdated")
	}
	if len(env.fathomLists) != 0 {
		t.Errorf("status listed Fathom objects: %v", env.fathomLists)
	}
	env.fathomLists = nil
	_, _, _ = execVerb(env.f, "upgrade", "--dry-run")
	if len(env.fathomLists) == 0 {
		t.Error("the upgrade plan took no inventory; the status assertion above proves nothing")
	}
}

// Helm moves the release without its CRDs, so an install can reach 0.7.0 or
// 0.7.1 with the check CRDs still storing v1alpha1. The 0.7.0 swap sanction
// is outstanding for as long as the live CRD has not been through it, so a
// 0.7.1 fathomctl must still judge the replace by it: refused without the
// flag (inventory consent), replaced with it, and --rollback-on-failure
// refused. A CRD with no recorded version (applied by Helm) counts as not
// through it.
func TestUpgradePatchReleaseStillSanctionsAnOutstandingReplace(t *testing.T) {
	cases := []struct{ name, installed, crdVersion string }{
		{"0.7.0 release upgraded by a 0.7.1 CLI", "0.7.0", "0.6.0"},
		{"0.7.1 release re-applied by a 0.7.1 CLI", "0.7.1", "0.6.0"},
		{"0.7.0 release over Helm-applied alpha CRDs", "0.7.0", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withVersion(t, "v0.7.1", true)
			env := upgradeEnv(t, tc.installed, tc.crdVersion, alphaCheckCRDs, nil)
			env.alpha["AddonCheckList"] = []unstructured.Unstructured{alphaAddonCheck("team-a", "coredns")}
			before := len(env.log.all())
			_, _, err := execVerb(env.f, "upgrade")
			if err == nil || !strings.Contains(err.Error(), reasonAckRequired) || !strings.Contains(err.Error(), "sanctioned by v0.7.0") {
				t.Fatalf("err = %v, want %s citing the 0.7.0 sanction", err, reasonAckRequired)
			}
			_, _, err = execVerb(env.f, "upgrade", "--accept-incompatible-crds", "--rollback-on-failure")
			if err == nil || !strings.Contains(err.Error(), reasonRollbackRefused) {
				t.Fatalf("err = %v, want %s", err, reasonRollbackRefused)
			}
			if w := env.log.all()[before:]; len(w) != 0 {
				t.Errorf("refused upgrades changed the cluster: %v", w)
			}
			out, _, err := execVerb(env.f, "upgrade", "--accept-incompatible-crds")
			if err != nil {
				t.Fatalf("upgrade --accept-incompatible-crds: %v\n%s", err, out)
			}
			if !strings.Contains(out, "replaced crd/"+addonCheckCRD+": removed 1 objects") {
				t.Errorf("output lacks the replaced line:\n%s", out)
			}
		})
	}
}

// Once a CRD has been through the swap (recorded at or after its release),
// a dropped stored version is something newer and the old sanction does not
// cover it.
func TestOutstandingSwapNeedsTheCRDToPredateTheSwap(t *testing.T) {
	d := mustParsePath(t, testUpgradePath)
	const crd = "dnschecks.fathom.skaphos.io"
	cases := []struct {
		name, check, recorded, to, want string
	}{
		{"recorded before the swap", "storedVersionRemoval", "0.7.0", "0.8.1", "0.8.0"},
		{"no recorded version", "storedVersionRemoval", "", "0.8.1", "0.8.0"},
		{"recorded at the swap", "storedVersionRemoval", "0.8.0", "0.8.1", ""},
		{"swap after the target", "storedVersionRemoval", "0.7.0", "0.7.5", ""},
		{"property findings are never widened", "maxItems", "0.7.0", "0.8.1", ""},
		{"unparsable record fails closed", "storedVersionRemoval", "seven", "0.8.1", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, release := d.outstandingSwap(crd, tc.check, tc.recorded, v(tc.to))
			if release != tc.want || (s != nil) != (tc.want != "") {
				t.Errorf("outstandingSwap = %+v, %q; want %q", s, release, tc.want)
			}
		})
	}
}
