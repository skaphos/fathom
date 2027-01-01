/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	fathomv1 "github.com/skaphos/fathom/api/v1"
)

// reportOwnedBy is a HealthReport with a controller reference to its check,
// as the operator writes it.
func reportOwnedBy(check *fathomv1.AddonCheck) *fathomv1.HealthReport {
	return &fathomv1.HealthReport{ObjectMeta: metav1.ObjectMeta{
		Name: "coredns-report-1", Namespace: check.Namespace,
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: fathomv1.GroupVersion.String(), Kind: "AddonCheck",
			Name: check.Name, UID: "11111111-2222-3333-4444-555555555555", Controller: ptr.To(true),
		}},
	}}
}

func TestPurgePromptListsEveryKindAndMentionsExport(t *testing.T) {
	env := installedEnv(t)
	env.f.isTerminal = func() bool { return true }
	env.f.stdin = strings.NewReader("n\n")
	before := len(env.log.all())
	_, errOut, err := execVerb(env.f, "uninstall", "--purge-crds")
	if err == nil || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("err = %v, want a declined confirmation", err)
	}
	for _, kind := range purgeKinds {
		if !strings.Contains(errOut, kind) {
			t.Errorf("prompt does not count %s:\n%s", kind, errOut)
		}
	}
	if !regexp.MustCompile(`(?m)^\s+AddonCheck\s+1$`).MatchString(errOut) {
		t.Errorf("prompt count for AddonCheck is wrong:\n%s", errOut)
	}
	if !strings.Contains(errOut, "--export <file>") {
		t.Errorf("prompt does not mention --export:\n%s", errOut)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("declined purge changed the cluster: %v", w)
	}
}

func TestPurgeWithoutTerminalOrYesRefuses(t *testing.T) {
	env := installedEnv(t)
	before := len(env.log.all())
	_, _, err := execVerb(env.f, "uninstall", "--purge-crds")
	if err == nil || !strings.Contains(err.Error(), "confirmation-required") || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err = %v, want confirmation-required naming --yes", err)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("refused purge changed the cluster: %v", w)
	}
}

func TestPurgeWithYesDeletesResourcesThenCRDs(t *testing.T) {
	check := addonCheck("team-a", "coredns")
	env := installedEnv(t, reportOwnedBy(check))
	before := len(env.log.all())
	if _, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--yes"); err != nil {
		t.Fatalf("uninstall --purge-crds --yes: %v", err)
	}
	events := env.log.all()[before:]
	lastResource, firstCRD := -1, -1
	for i, e := range events {
		if strings.HasPrefix(e, "delete Unstructured") {
			lastResource = i
		}
		if strings.HasPrefix(e, "delete CustomResourceDefinition") && firstCRD < 0 {
			firstCRD = i
		}
	}
	if lastResource < 0 || firstCRD < 0 || lastResource > firstCRD {
		t.Errorf("events = %v, want every resource deleted before any CRD", events)
	}
	var crds apiextensionsv1.CustomResourceDefinitionList
	_ = env.c.List(context.Background(), &crds)
	if len(crds.Items) != 0 {
		t.Errorf("%d CRDs remain after purge", len(crds.Items))
	}
	if exists(t, env.c, check) {
		t.Error("a check survived the purge")
	}
}

func TestPurgeExportIsWrittenFirstAndStripped(t *testing.T) {
	check := addonCheck("team-a", "coredns")
	report := reportOwnedBy(check)
	env := installedEnv(t, report)
	path := filepath.Join(t.TempDir(), "backup.yaml")
	before := len(env.log.all())
	out, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes")
	if err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if !strings.Contains(out, "Exported 2 Fathom resource(s)") || strings.Contains(out, "Re-exported") {
		t.Errorf("output = %q", out)
	}
	// The export precedes every deletion.
	if strings.Index(out, "Exported") > strings.Index(out, "Removed release") {
		t.Errorf("export reported after deletions began:\n%s", out)
	}
	_ = before
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	docs := strings.Split(string(raw), "---\n")[1:]
	if len(docs) != 2 {
		t.Fatalf("export has %d documents, want 2:\n%s", len(docs), raw)
	}
	// Dependency order: the check before the report it owns.
	if !strings.Contains(docs[0], "kind: AddonCheck") || !strings.Contains(docs[1], "kind: HealthReport") {
		t.Errorf("export order wrong:\n%s", raw)
	}
	for _, doc := range docs {
		var obj map[string]any
		if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
			t.Fatal(err)
		}
		md, _ := obj["metadata"].(map[string]any)
		for _, field := range []string{"uid", "resourceVersion", "managedFields", "creationTimestamp", "generation", "ownerReferences"} {
			if _, ok := md[field]; ok {
				t.Errorf("exported %s keeps metadata.%s", md["name"], field)
			}
		}
		if _, ok := obj["status"]; ok {
			t.Errorf("exported %s keeps status", md["name"])
		}
	}
	if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".fathom-export-*")); len(matches) != 0 {
		t.Errorf("temporary export files left behind: %v", matches)
	}
}

// The operator can write until it stops; the export must still hold every
// resource the purge deletes.
func TestPurgeExportCoversResourcesWrittenDuringUninstall(t *testing.T) {
	check := addonCheck("team-a", "coredns")
	env := installedEnv(t, reportOwnedBy(check))
	env.rc.onUninstall = func(ctx context.Context) {
		late := reportOwnedBy(check)
		late.Name = "coredns-report-2"
		if err := env.c.Create(ctx, late); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "backup.yaml")
	out, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes")
	if err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if !strings.Contains(out, "Re-exported 3 Fathom resource(s)") || !strings.Contains(out, "Deleted 3 Fathom resource(s)") {
		t.Errorf("output = %q", out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "coredns-report-2") {
		t.Errorf("export misses the report written during the uninstall:\n%s", raw)
	}
}

func TestPurgeExportFailureDeletesNothing(t *testing.T) {
	env := installedEnv(t)
	before := len(env.log.all())
	path := filepath.Join(t.TempDir(), "missing-dir", "backup.yaml")
	_, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes")
	if err == nil || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("err = %v, want an export failure that deleted nothing", err)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("failed export still changed the cluster: %v", w)
	}
}

// After a plain uninstall only CRDs remain; --purge-crds still removes them.
func TestPurgeWithOnlyCRDsLeft(t *testing.T) {
	env := newLifecycleEnv(t, append(liveCRDs(t, "0.6.0", nil), addonCheck("team-a", "coredns"))...)
	out, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--yes")
	if err != nil {
		t.Fatalf("uninstall --purge-crds: %v", err)
	}
	if !strings.Contains(out, "every fathom.skaphos.io CRD") {
		t.Errorf("output = %q", out)
	}
	if exists(t, env.c, &apiextensionsv1.CustomResourceDefinition{ObjectMeta: metav1.ObjectMeta{Name: dnsCRD}}) {
		t.Error("CRDs survived")
	}
}

// With no release namespace to find, the purge still runs the permission
// preflight, so a missing permission refuses before anything is deleted.
func TestPurgeWithOnlyCRDsLeftChecksPermissionsFirst(t *testing.T) {
	env := newLifecycleEnv(t, append(liveCRDs(t, "0.6.0", nil), addonCheck("team-a", "coredns"))...)
	env.denied["delete customresourcedefinitions"] = true
	before := len(env.log.all())
	_, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--yes")
	var r refusal
	if !errors.As(err, &r) || r.Reason != reasonMissingPermissions || !strings.Contains(r.Error(), "customresourcedefinitions") {
		t.Fatalf("err = %v, want a %s refusal naming the CRD permission", err, reasonMissingPermissions)
	}
	if w := env.log.all()[before:]; len(w) != 0 {
		t.Errorf("refused purge changed the cluster: %v", w)
	}
}

var _ client.Object = (*fathomv1.HealthReport)(nil)

// Purge enumerates each kind at the version its live CRD serves, not the
// compiled-in one: a 0.7.0 fathomctl purging a 0.6.0 install must still see,
// export and delete the alpha resources (#376 review). The list seam answers
// at v1alpha1 only, so a compiled-in v1 list would find nothing.
func TestPurgeEnumeratesAtTheLiveServedVersion(t *testing.T) {
	alpha := alphaAddonCheck("team-a", "coredns")
	env := replaceEnv(t, alpha)
	if err := env.c.Create(context.Background(), &alpha); err != nil {
		t.Fatalf("seed the alpha AddonCheck: %v", err)
	}
	path := filepath.Join(t.TempDir(), "backup.yaml")
	before := len(env.log.all())
	out, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes")
	if err != nil {
		t.Fatalf("uninstall --purge-crds --export: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Exported 1 Fathom resource(s)") {
		t.Errorf("output = %q, want the alpha AddonCheck counted", out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "name: coredns") || !strings.Contains(string(raw), "fathom.skaphos.io/"+alphaVersion) {
		t.Errorf("export lacks the alpha AddonCheck at its served version:\n%s", raw)
	}
	deleted := false
	for _, e := range env.log.all()[before:] {
		if strings.HasPrefix(e, "delete Unstructured") && strings.Contains(e, "coredns") {
			deleted = true
		}
	}
	if !deleted {
		t.Errorf("the alpha AddonCheck was not deleted: %v", env.log.all()[before:])
	}
}

// A `helm install` refused for the Kubernetes version leaves CRDs and no
// release, and on the oldest servers only some of the CRDs. The documented
// cleanup must show what it deletes, ask first, and then remove them, also
// where the admission policies the operator creates are not served (before
// Kubernetes 1.30).
func TestUninstallPurgesCRDsLeftWithoutARelease(t *testing.T) {
	policies := []string{"ValidatingAdmissionPolicyBinding", "ValidatingAdmissionPolicy"}
	for name, unserved := range map[string][]string{"policies served": nil, "policies not served": policies} {
		t.Run(name, func(t *testing.T) {
			env := newLifecycleEnv(t, liveCRDs(t, "", nil)[:4]...)
			for _, kind := range unserved {
				env.getNoMatch[kind] = true
			}
			before := len(env.log.all())

			_, _, err := execVerb(env.f, "uninstall", "--purge-crds")
			if err == nil || !strings.Contains(err.Error(), "confirmation-required") || !strings.Contains(err.Error(), "AddonCheck ") {
				t.Fatalf("err = %v, want confirmation-required with a count per kind", err)
			}
			if w := env.log.all()[before:]; len(w) != 0 {
				t.Fatalf("unconfirmed purge changed the cluster: %v", w)
			}

			out, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--yes")
			if err != nil {
				t.Fatalf("uninstall --purge-crds --yes: %v", err)
			}
			if skipped := strings.Contains(out, "Skipped "+strings.Join(policies, " and ")); skipped != (unserved != nil) {
				t.Errorf("output names the unserved kinds = %v, want %v:\n%s", skipped, unserved != nil, out)
			}
			left := &apiextensionsv1.CustomResourceDefinitionList{}
			if err := env.c.List(context.Background(), left); err != nil {
				t.Fatal(err)
			}
			if len(left.Items) != 0 {
				t.Errorf("%d CRDs left after the purge", len(left.Items))
			}
		})
	}
}
