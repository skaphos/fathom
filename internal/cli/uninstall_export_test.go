/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fathomv1 "github.com/skaphos/fathom/api/v1"
)

// The refusals below must leave the cluster and the export directory exactly
// as they were. The cluster half is the write log: the fake client records
// every create, update and delete, and the fake Helm every release change, so
// an empty tail means nothing was written.

// An export is never overwritten: it may be the only copy of resources an
// earlier run deleted.
func TestPurgeRefusesToOverwriteAnExport(t *testing.T) {
	env := installedEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	if err := os.WriteFile(path, []byte("earlier"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, writes := dirContents(t, dir), len(env.log.all())

	_, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes")
	var r refusal
	if !errors.As(err, &r) || r.Reason != reasonExportExists {
		t.Fatalf("err = %v, want a %s refusal", err, reasonExportExists)
	}
	for _, want := range []string{path, "nothing was changed", "next: keep that file"} {
		if !strings.Contains(r.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
	if w := env.log.all()[writes:]; len(w) != 0 {
		t.Errorf("refused purge changed the cluster: %v", w)
	}
	sameDir(t, dir, files)
}

// A purge that cannot delete one resource would delete all the others and
// then fail, so it refuses before it changes anything.
func TestPurgeRefusesAResourceHeldByAFinalizer(t *testing.T) {
	held := checkWithUID("team-a", "cilium", "uid-cilium")
	// The finalizer that holds it is not the first in the list.
	held.Finalizers = []string{metav1.FinalizerOrphanDependents, "example.com/hold"}
	env := installedEnv(t, held)
	dir := t.TempDir()
	writes := len(env.log.all())

	_, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", filepath.Join(dir, "backup.yaml"), "--yes")
	var r refusal
	if !errors.As(err, &r) || r.Reason != reasonHeldByFinalizer {
		t.Fatalf("err = %v, want a %s refusal", err, reasonHeldByFinalizer)
	}
	for _, want := range []string{
		"AddonCheck team-a/cilium (finalizer example.com/hold)", "next: find out what set each finalizer",
		`kubectl patch addoncheck.fathom.skaphos.io cilium -n team-a --type=json -p '[{"op":"test","path":"/metadata/finalizers/1","value":"example.com/hold"},{"op":"remove","path":"/metadata/finalizers/1"}]'`,
	} {
		if !strings.Contains(r.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
	if w := env.log.all()[writes:]; len(w) != 0 {
		t.Errorf("refused purge changed the cluster: %v", w)
	}
	sameDir(t, dir, map[string]string{})
}

// A CRD's cleanup finalizer on a Fathom resource is one nothing removes, so
// it holds the resource like any other.
func TestPurgeRefusesAResourceHeldByTheCRDCleanupFinalizer(t *testing.T) {
	held := checkWithUID("team-a", "cilium", "uid-cilium")
	held.Finalizers = []string{apiextensionsv1.CustomResourceCleanupFinalizer}
	env := installedEnv(t, held)
	dir := t.TempDir()
	writes := len(env.log.all())

	_, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", filepath.Join(dir, "backup.yaml"), "--yes", "--timeout", "30ms")
	var r refusal
	if !errors.As(err, &r) || r.Reason != reasonHeldByFinalizer {
		t.Fatalf("err = %v, want a %s refusal", err, reasonHeldByFinalizer)
	}
	for _, want := range []string{"AddonCheck team-a/cilium", apiextensionsv1.CustomResourceCleanupFinalizer} {
		if !strings.Contains(r.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
	if w := env.log.all()[writes:]; len(w) != 0 {
		t.Errorf("refused purge changed the cluster: %v", w)
	}
	sameDir(t, dir, map[string]string{})
}

// The same check runs on the snapshot taken after the operator stopped. The
// release is gone by then, which the error says. No Fathom resource or CRD is
// deleted, which the write log shows, and the export this run wrote is
// removed again.
func TestPurgeRefusesAResourceThatBecameHeldWhileTheOperatorStopped(t *testing.T) {
	check := checkWithUID("team-a", "cilium", "uid-cilium")
	env := installedEnv(t, check)
	env.rc.onUninstall = func(ctx context.Context) {
		current := &fathomv1.AddonCheck{}
		if err := env.c.Get(ctx, client.ObjectKeyFromObject(check), current); err != nil {
			t.Fatal(err)
		}
		current.Finalizers = []string{"example.com/hold"}
		if err := env.c.Update(ctx, current); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	writes := len(env.log.all())

	// The timeout bounds the test if the check ever goes missing: the purge
	// would then wait for a resource that cannot go.
	_, errOut, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes", "--timeout", "30ms")
	for _, want := range []string{"AddonCheck team-a/cilium", "example.com/hold", "the release is removed but no Fathom resource or CRD was deleted", "next: find out what set each finalizer"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to say %q", err, want)
		}
	}
	// A refusal promises an unchanged cluster. The release is gone here, so
	// this must not be one.
	var r refusal
	if errors.As(err, &r) {
		t.Errorf("err = %v is a refusal although the release was removed", err)
	}
	for _, e := range env.log.all()[writes:] {
		if strings.HasPrefix(e, "delete Unstructured") || strings.HasPrefix(e, "delete CustomResourceDefinition") {
			t.Errorf("a Fathom resource or CRD was deleted: %s", e)
		}
	}
	if !strings.Contains(errOut, "Removed "+path+" again") {
		t.Errorf("stderr does not say the export was removed:\n%s", errOut)
	}
	sameDir(t, dir, map[string]string{})
}

// If a resource gets a finalizer after both snapshots, it is no longer what
// was exported and is left alone, but the purge has deleted the others by
// then. The export of that run is the only copy of them, and a rerun must not
// replace it with what is left.
func TestPurgeRerunKeepsTheFirstExport(t *testing.T) {
	// The name sorts after the fixture's other check, which is deleted first.
	held := checkWithUID("team-a", "zeta", "uid-zeta")
	env := installedEnv(t, held)
	env.beforeDelete = func(obj client.Object) error {
		if obj.GetName() != held.Name {
			return nil
		}
		env.beforeDelete = nil
		current := &fathomv1.AddonCheck{}
		if err := env.c.Get(context.Background(), client.ObjectKeyFromObject(held), current); err != nil {
			return err
		}
		current.Finalizers = []string{"example.com/hold"}
		return env.c.Update(context.Background(), current)
	}
	dir := t.TempDir()
	first := filepath.Join(dir, "backup.yaml")

	_, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", first, "--yes", "--timeout", "30ms")
	for _, want := range []string{"AddonCheck team-a/zeta", "changed after it was listed and was not deleted", keepHint(first)} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to say %q", err, want)
		}
	}
	if exists(t, env.c, addonCheck("team-a", "coredns")) {
		t.Fatal("the fixture did not reach the state under test: the other check is still there")
	}
	afterFirstRun := dirContents(t, dir)
	if export := afterFirstRun["backup.yaml"]; !strings.Contains(export, "name: coredns") || !strings.Contains(export, "name: zeta") {
		t.Fatalf("the first export is not complete:\n%s", export)
	}

	// The rerun with the same file name is refused, and changes nothing.
	writes := len(env.log.all())
	_, _, err = execVerb(env.f, "uninstall", "--purge-crds", "--export", first, "--yes", "--timeout", "30ms")
	var r refusal
	if !errors.As(err, &r) || r.Reason != reasonExportExists {
		t.Fatalf("rerun err = %v, want a %s refusal", err, reasonExportExists)
	}
	// With another name it is refused for the held resource, and writes nothing.
	second := filepath.Join(dir, "backup-2.yaml")
	_, _, err = execVerb(env.f, "uninstall", "--purge-crds", "--export", second, "--yes", "--timeout", "30ms")
	if !errors.As(err, &r) || r.Reason != reasonHeldByFinalizer {
		t.Fatalf("rerun err = %v, want a %s refusal", err, reasonHeldByFinalizer)
	}
	if w := env.log.all()[writes:]; len(w) != 0 {
		t.Errorf("the refused reruns changed the cluster: %v", w)
	}
	sameDir(t, dir, afterFirstRun)

	// Once the finalizer is removed, the rerun finishes the purge.
	current := &fathomv1.AddonCheck{}
	if err := env.c.Get(context.Background(), client.ObjectKeyFromObject(held), current); err != nil {
		t.Fatal(err)
	}
	current.Finalizers = nil
	if err := env.c.Update(context.Background(), current); err != nil {
		t.Fatal(err)
	}
	if _, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", second, "--yes"); err != nil {
		t.Fatalf("rerun after the finalizer was removed: %v", err)
	}
	var crds apiextensionsv1.CustomResourceDefinitionList
	if err := env.c.List(context.Background(), &crds); err != nil {
		t.Fatal(err)
	}
	if len(crds.Items) != 0 {
		t.Errorf("%d CRDs left after the purge", len(crds.Items))
	}
	// The first export is byte for byte what the first run wrote.
	if got := dirContents(t, dir)["backup.yaml"]; got != afterFirstRun["backup.yaml"] {
		t.Errorf("the first export was changed by a rerun:\n got %q\nwant %q", got, afterFirstRun["backup.yaml"])
	}
}

// keepHint is how every failure of a purge that had started ends: the export
// may be the only copy of a resource by then.
func keepHint(path string) string {
	return path + " holds every resource this run deleted or may have deleted: keep it, and pass another file name to --export"
}

// A resource that was replaced or edited after the export was taken is not
// what was exported. It is reported and left alone, and so are the CRDs,
// whose removal would delete it. The export is kept: the purge had started.
func TestPurgeLeavesAResourceThatIsNotWhatWasExported(t *testing.T) {
	replace := func(t *testing.T, env *lifecycleEnv, current *fathomv1.AddonCheck) { replaceCheck(t, env, current) }
	for name, tc := range map[string]struct {
		name   string // the fixture's other check is team-a/coredns
		change func(*testing.T, *lifecycleEnv, *fathomv1.AddonCheck)
		want   string
	}{
		// Checks are deleted in name order, so cilium is the first delete
		// and zeta comes after the fixture's other check.
		"replaced, first delete": {name: "cilium", change: replace, want: "was replaced after it was listed and was not deleted"},
		"replaced, later delete": {name: "zeta", change: replace, want: "was replaced after it was listed and was not deleted"},
		"edited, first delete":   {name: "cilium", change: editCheck, want: "changed after it was listed and was not deleted"},
		"edited, later delete":   {name: "zeta", change: editCheck, want: "changed after it was listed and was not deleted"},
	} {
		t.Run(name, func(t *testing.T) {
			env := installedEnv(t, checkWithUID("team-a", tc.name, "uid-before"))
			key := client.ObjectKey{Namespace: "team-a", Name: tc.name}
			dir := t.TempDir()
			path := filepath.Join(dir, "backup.yaml")
			var export map[string]string
			env.beforeDelete = func(obj client.Object) error {
				if export == nil {
					// What the export holds when the first delete is sent.
					export = dirContents(t, dir)
				}
				if obj.GetName() != tc.name {
					return nil
				}
				// The hook is cleared first, so the change does not re-enter it.
				env.beforeDelete = nil
				current := &fathomv1.AddonCheck{}
				if err := env.c.Get(context.Background(), key, current); err != nil {
					return err
				}
				tc.change(t, env, current)
				return nil
			}

			out, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes")
			for _, want := range []string{"AddonCheck team-a/" + tc.name, tc.want, "run the command again", keepHint(path)} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("err = %v, want it to say %q", err, want)
				}
			}
			if !strings.Contains(out, "Purging 2 Fathom resource(s)") {
				t.Errorf("stdout does not mark the start of the purge:\n%s", out)
			}
			// What is in the cluster now was not exported, and is still there.
			current := &fathomv1.AddonCheck{}
			if err := env.c.Get(context.Background(), key, current); err != nil {
				t.Fatalf("the resource that was not exported is gone: %v", err)
			}
			if current.UID != "uid-after" && current.Labels["edited"] == "" {
				t.Errorf("the resource in the cluster is not the changed one: uid %q, labels %v", current.UID, current.Labels)
			}
			if !exists(t, env.c, &apiextensionsv1.CustomResourceDefinition{ObjectMeta: metav1.ObjectMeta{Name: "addonchecks.fathom.skaphos.io"}}) {
				t.Error("the CRD of that resource was deleted")
			}
			if len(export) != 1 || !strings.Contains(export["backup.yaml"], "name: coredns") {
				t.Fatalf("the export was not complete when the purge started: %v", export)
			}
			sameDir(t, dir, export)
		})
	}
}

// Once the purge has started, the export is kept whatever the deletes
// return. A delete that fails may have been carried out, so a run that removed
// its export after a failure could lose the resource from both places.
func TestPurgeKeepsItsExportOnceThePurgeHasStarted(t *testing.T) {
	for name, tc := range map[string]struct {
		// fail is called before each delete, with the command's context and
		// the function that cancels it.
		fail    func(t *testing.T, env *lifecycleEnv, obj client.Object, ctx context.Context, cancel context.CancelFunc) error
		wantErr string
	}{
		// The API server carried the delete out, and the answer was a timeout.
		"the first delete is applied and answered with a timeout": {
			fail: func(t *testing.T, env *lifecycleEnv, obj client.Object, _ context.Context, _ context.CancelFunc) error {
				env.beforeDelete = nil
				if err := env.c.Delete(context.Background(), obj.DeepCopyObject().(client.Object)); err != nil {
					t.Fatal(err)
				}
				return apierrors.NewTimeoutError("the delete took too long", 1)
			},
			wantErr: "the delete took too long",
		},
		// No answer at all: whether the delete was carried out cannot be known.
		"the first delete ends in a transport error": {
			fail: func(_ *testing.T, env *lifecycleEnv, _ client.Object, _ context.Context, _ context.CancelFunc) error {
				env.beforeDelete = nil
				return &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}
			},
			wantErr: "connection reset by peer",
		},
		// The first delete goes through, then the context ends: every later
		// request fails the way a real client fails it.
		"the context is cancelled during the deletes": {
			fail: func(_ *testing.T, _ *lifecycleEnv, _ client.Object, ctx context.Context, cancel context.CancelFunc) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				cancel()
				return nil
			},
			wantErr: "context canceled",
		},
		"a CRD cannot be deleted after every resource was": {
			fail: func(_ *testing.T, _ *lifecycleEnv, obj client.Object, _ context.Context, _ context.CancelFunc) error {
				if _, isCRD := obj.(*apiextensionsv1.CustomResourceDefinition); !isCRD {
					return nil
				}
				return apierrors.NewInternalError(errors.New("etcd is unavailable"))
			},
			wantErr: "delete Fathom CRDs",
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := installedEnv(t, checkWithUID("team-a", "zeta", "uid-zeta"))
			dir := t.TempDir()
			path := filepath.Join(dir, "backup.yaml")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var export map[string]string
			env.beforeDelete = func(obj client.Object) error {
				// Only the purge's own deletes: Fathom resources, which it
				// holds as unstructured objects, and then the CRDs. What
				// the operator created is deleted before the purge starts.
				_, resource := obj.(*unstructured.Unstructured)
				_, crd := obj.(*apiextensionsv1.CustomResourceDefinition)
				if !resource && !crd {
					return nil
				}
				if export == nil {
					// What the export holds when the first delete is sent.
					export = dirContents(t, dir)
				}
				return tc.fail(t, env, obj, ctx, cancel)
			}

			out, errOut, err := execVerbContext(ctx, env.f, "uninstall", "--purge-crds", "--export", path, "--yes", "--timeout", "2s")
			for _, want := range []string{tc.wantErr, keepHint(path)} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("err = %v, want it to say %q", err, want)
				}
			}
			if !strings.Contains(out, "Purging 2 Fathom resource(s)") {
				t.Errorf("stdout does not mark the start of the purge:\n%s", out)
			}
			if strings.Contains(errOut, "Removed") {
				t.Errorf("stderr says a file was removed:\n%s", errOut)
			}
			if len(export) != 1 || !strings.Contains(export["backup.yaml"], "name: coredns") || !strings.Contains(export["backup.yaml"], "name: zeta") {
				t.Fatalf("the export was not complete when the purge started: %v", export)
			}
			// Byte for byte what it was when the first delete was sent.
			sameDir(t, dir, export)
		})
	}
}

// execVerbContext is execVerb under a context the test can cancel.
func execVerbContext(ctx context.Context, f *factory, verb string, args ...string) (string, string, error) {
	var out, errOut bytes.Buffer
	cmd := newRootCommand(f)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(append([]string{verb}, args...))
	err := cmd.ExecuteContext(ctx)
	return out.String(), errOut.String(), err
}

// When the export cannot be written, nothing is deleted and no file is left.
func TestPurgeExportWriteFailureLeavesNothingBehind(t *testing.T) {
	env := installedEnv(t)
	env.f.renameFile = func(string, string) error { return errors.New("disk is full") }
	dir := t.TempDir()
	writes := len(env.log.all())

	_, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", filepath.Join(dir, "backup.yaml"), "--yes")
	for _, want := range []string{"write export", "disk is full", "nothing was deleted"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to say %q", err, want)
		}
	}
	if w := env.log.all()[writes:]; len(w) != 0 {
		t.Errorf("a failed export still changed the cluster: %v", w)
	}
	sameDir(t, dir, map[string]string{})
}

// A run that stops before the purge starts removes its export again, so the
// same command works the next time.
func TestUninstallRemovesItsExportWhenItStopsBeforeThePurge(t *testing.T) {
	lingering := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "fathom-fathom-operator-abc", Namespace: "fathom-system",
		Labels: map[string]string{instanceLabel: "fathom"}}}
	env := installedEnv(t, lingering)
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")

	_, errOut, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes", "--timeout", "30ms")
	if err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("err = %v, want the running manager reported", err)
	}
	if !exists(t, env.c, addonCheck("team-a", "coredns")) {
		t.Error("a check was deleted although the purge never started")
	}
	if !strings.Contains(errOut, "Removed "+path+" again") {
		t.Errorf("stderr does not say the export was removed:\n%s", errOut)
	}
	sameDir(t, dir, map[string]string{})
}

// A file that appears after the first check and before the export is written
// is not replaced either, and that is still a refusal: nothing has changed.
func TestPurgeRefusesAnExportThatAppearsBeforeItIsWritten(t *testing.T) {
	env := installedEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	review := env.f.accessReview
	env.f.accessReview = func(ctx context.Context, c client.Client, p permission) (bool, error) {
		// The permission preflight runs after the check for an existing file.
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if err := os.WriteFile(path, []byte("someone else's"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return review(ctx, c, p)
	}
	writes := len(env.log.all())

	_, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes")
	var r refusal
	if !errors.As(err, &r) || r.Reason != reasonExportExists || !strings.Contains(r.Error(), path) {
		t.Fatalf("err = %v, want a %s refusal naming %s", err, reasonExportExists, path)
	}
	if w := env.log.all()[writes:]; len(w) != 0 {
		t.Errorf("refused purge changed the cluster: %v", w)
	}
	sameDir(t, dir, map[string]string{"backup.yaml": "someone else's"})
}

// An empty file of that name is what a run leaves that was interrupted before
// it wrote its export. The refusal says so, because that one is safe to remove.
func TestPurgeSaysWhenTheExistingExportIsEmpty(t *testing.T) {
	env := installedEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writes := len(env.log.all())

	_, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes")
	var r refusal
	if !errors.As(err, &r) || r.Reason != reasonExportExists {
		t.Fatalf("err = %v, want a %s refusal", err, reasonExportExists)
	}
	for _, want := range []string{path, "it is empty", "interrupted", "next: remove the empty file"} {
		if !strings.Contains(r.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
	if strings.Contains(r.Error(), "only copy") {
		t.Errorf("err = %v calls an empty file the only copy of anything", err)
	}
	if w := env.log.all()[writes:]; len(w) != 0 {
		t.Errorf("refused purge changed the cluster: %v", w)
	}
	sameDir(t, dir, map[string]string{"backup.yaml": ""})
}

// With nothing left to uninstall, no export is written, so a file of that
// name is none of the command's business: it reports that there is nothing to
// remove, as it does without --export, and leaves the file alone.
func TestPurgeWithNothingLeftIgnoresAnExistingExport(t *testing.T) {
	env := installedEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	if _, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes"); err != nil {
		t.Fatalf("the purge: %v", err)
	}
	export, writes := dirContents(t, dir), len(env.log.all())

	out, _, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes")
	if err != nil || !strings.Contains(out, "Fathom is not installed; nothing to remove.") {
		t.Fatalf("rerun = %q, %v; want nothing to remove and no error", out, err)
	}
	if w := env.log.all()[writes:]; len(w) != 0 {
		t.Errorf("the rerun changed the cluster: %v", w)
	}
	sameDir(t, dir, export)
}

// When the export cannot be rewritten after the operator stopped, the release
// is gone but no Fathom resource is, and the first export is removed again.
func TestPurgeReExportFailureDeletesNoResource(t *testing.T) {
	check := addonCheck("team-a", "coredns")
	env := installedEnv(t, reportOwnedBy(check))
	env.rc.onUninstall = func(ctx context.Context) {
		late := reportOwnedBy(check)
		late.Name = "coredns-report-2"
		if err := env.c.Create(ctx, late); err != nil {
			t.Fatal(err)
		}
	}
	renames := 0
	env.f.renameFile = func(oldpath, newpath string) error {
		if renames++; renames == 2 {
			return errors.New("disk is full")
		}
		return os.Rename(oldpath, newpath)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	writes := len(env.log.all())

	out, errOut, err := execVerb(env.f, "uninstall", "--purge-crds", "--export", path, "--yes")
	for _, want := range []string{"write export " + path, "disk is full", "the release is removed but no Fathom resource or CRD was deleted", "run the command again"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to say %q", err, want)
		}
	}
	if renames != 2 {
		t.Fatalf("the export was written %d time(s), want the second write to be the one that fails", renames)
	}
	for _, e := range env.log.all()[writes:] {
		if strings.HasPrefix(e, "delete Unstructured") || strings.HasPrefix(e, "delete CustomResourceDefinition") {
			t.Errorf("a Fathom resource or CRD was deleted: %s", e)
		}
	}
	if strings.Contains(out, "Purging") {
		t.Errorf("stdout says the purge started:\n%s", out)
	}
	if !strings.Contains(errOut, "Removed "+path+" again") {
		t.Errorf("stderr does not say the export was removed:\n%s", errOut)
	}
	sameDir(t, dir, map[string]string{})
}

// An object the operator created that exists again after it was deleted must
// not be reported as removed. The command fails and names it, and a rerun
// removes it.
func TestUninstallFailsWhenAnOperatorCreatedObjectIsCreatedAgain(t *testing.T) {
	env := installedEnv(t)
	recreated := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: "fathom-node-agent-certs", Namespace: "team-a", Labels: managedLabels}}
	env.beforeDelete = func(obj client.Object) error {
		// Objects are deleted kind by kind, DaemonSets first, so the
		// DaemonSet is gone when the first ServiceAccount is deleted.
		if _, ok := obj.(*corev1.ServiceAccount); !ok {
			return nil
		}
		env.beforeDelete = nil
		return env.c.Create(context.Background(), recreated.DeepCopy())
	}

	out, _, err := execVerb(env.f, "uninstall", "--timeout", "30ms")
	for _, want := range []string{"remove operator-created objects", "DaemonSet team-a/fathom-node-agent-certs", "run the command again"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to say %q", err, want)
		}
	}
	if strings.Contains(out, "Removed") && strings.Contains(out, "operator-created object(s)") {
		t.Errorf("stdout reports the cleanup as done:\n%s", out)
	}

	if _, _, err := execVerb(env.f, "uninstall"); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if exists(t, env.c, recreated.DeepCopy()) {
		t.Error("the rerun left the object behind")
	}
}
