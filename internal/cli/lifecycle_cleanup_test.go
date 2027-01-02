/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	fathomv1 "github.com/skaphos/fathom/api/v1"
)

// checkWithUID is an AddonCheck as a cluster holds it: with a UID.
func checkWithUID(ns, name string, uid types.UID) *fathomv1.AddonCheck {
	check := addonCheck(ns, name)
	check.UID = uid
	return check
}

// listed is obj as a purge snapshot holds it.
func listed(t *testing.T, obj client.Object, kind string) unstructured.Unstructured {
	t.Helper()
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		t.Fatal(err)
	}
	u := unstructured.Unstructured{Object: raw}
	u.SetAPIVersion(fathomv1.GroupVersion.String())
	u.SetKind(kind)
	return u
}

// dirContents maps every file in dir to its content, so a test can assert
// that a command left the directory exactly as it was.
func dirContents(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[entry.Name()] = string(raw)
	}
	return out
}

// sameDir fails the test unless dir holds exactly want.
func sameDir(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	got := dirContents(t, dir)
	if len(got) != len(want) {
		t.Errorf("directory holds %d file(s), want %d: %v", len(got), len(want), got)
	}
	for name, content := range want {
		if got[name] != content {
			t.Errorf("%s changed or is gone:\n got %q\nwant %q", name, got[name], content)
		}
	}
}

// An export that is already there may be the only copy of resources an
// earlier run deleted, so it is never replaced.
func TestExportFilesNeverReplaceAFileTheyDidNotCreate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	if err := os.WriteFile(path, []byte("earlier"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := dirContents(t, dir)

	files := &exportFiles{rename: os.Rename}
	err := files.write(path, []byte("later"))
	var exists exportExistsError
	if !errors.As(err, &exists) || exists.path != path || exists.refusal().Reason != reasonExportExists {
		t.Fatalf("write = %v, want the %s error for %s", err, reasonExportExists, path)
	}
	if removed, failed := files.discard(); len(removed) != 0 || len(failed) != 0 {
		t.Errorf("discard = %v, %v; this run created no file", removed, failed)
	}
	sameDir(t, dir, before)
}

// Once the purge has started, the export may be the only copy of a resource,
// and nothing removes it any more.
func TestExportFilesKeepWhatThePurgeDependsOn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	files := &exportFiles{rename: os.Rename}
	if err := files.write(path, []byte("content")); err != nil {
		t.Fatal(err)
	}
	files.keep()
	if removed, failed := files.discard(); len(removed) != 0 || len(failed) != 0 {
		t.Errorf("discard = %v, %v after keep", removed, failed)
	}
	sameDir(t, dir, map[string]string{"backup.yaml": "content"})
}

// A file that cannot be removed would make the next run refuse, so discard
// reports it.
func TestExportFilesReportAFileTheyCannotRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	files := &exportFiles{rename: os.Rename}
	if err := files.write(path, []byte("content")); err != nil {
		t.Fatal(err)
	}
	// Something else now has the name: a directory that is not empty.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	removed, failed := files.discard()
	if len(removed) != 0 || len(failed) != 1 || !strings.Contains(failed[0].Error(), path) {
		t.Errorf("discard = %v, %v; want the failed removal of %s reported", removed, failed, path)
	}
}

// Within one uninstall the export is written twice when the resources changed
// while the operator stopped. The second write replaces the first, and only
// for the run that wrote it.
func TestExportFilesReplaceOnlyWhatTheyWrote(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	files := &exportFiles{rename: os.Rename}
	for _, content := range []string{"first", "second"} {
		if err := files.write(path, []byte(content)); err != nil {
			t.Fatalf("write %q: %v", content, err)
		}
	}
	sameDir(t, dir, map[string]string{"backup.yaml": "second"})

	if err := (&exportFiles{rename: os.Rename}).write(path, []byte("another run")); err == nil {
		t.Error("another uninstall replaced the file")
	}
	sameDir(t, dir, map[string]string{"backup.yaml": "second"})
}

// A write that fails leaves neither the export nor a temporary file.
func TestExportFilesLeaveNothingAfterAFailedWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.yaml")
	files := &exportFiles{rename: func(string, string) error { return errors.New("disk is full") }}
	if err := files.write(path, []byte("content")); err == nil || !strings.Contains(err.Error(), "disk is full") {
		t.Fatalf("write = %v, want the rename failure", err)
	}
	if removed, failed := files.discard(); len(removed) != 1 || removed[0] != path || len(failed) != 0 {
		t.Errorf("discard = %v, %v; want the file this run created removed", removed, failed)
	}
	sameDir(t, dir, map[string]string{})
}

func TestHeldResourcesNamesForeignFinalizersOnly(t *testing.T) {
	held := addonCheck("team-a", "cilium")
	held.Finalizers = []string{"example.com/hold", metav1.FinalizerDeleteDependents}
	deleting := addonCheck("team-a", "istio")
	deleting.Finalizers = []string{metav1.FinalizerDeleteDependents, metav1.FinalizerOrphanDependents}
	resources := map[string][]unstructured.Unstructured{
		"AddonCheck": {
			listed(t, addonCheck("team-a", "coredns"), "AddonCheck"),
			listed(t, held, "AddonCheck"),
			listed(t, deleting, "AddonCheck"),
		},
	}
	got := heldResources(heldFinalizers(resources))
	if len(got) != 1 || got[0] != "AddonCheck team-a/cilium (finalizer example.com/hold)" {
		t.Errorf("heldResources = %q, want only the resource with a finalizer Kubernetes did not set", got)
	}
	var r refusal
	if err := refuseHeldResources(resources); !errors.As(err, &r) || r.Reason != reasonHeldByFinalizer || r.Next == "" {
		t.Errorf("refuseHeldResources = %v, want a %s refusal with a next step", err, reasonHeldByFinalizer)
	}
	resources["AddonCheck"] = resources["AddonCheck"][:1]
	if err := refuseHeldResources(resources); err != nil {
		t.Errorf("refuseHeldResources without a held resource = %v", err)
	}
}

// Whether Kubernetes removes a finalizer itself depends on the kind of
// object. Telling a user to remove one that goes away on its own would be
// wrong, and so would waiting for one that nothing ever removes.
func TestWhichFinalizersHoldAnObjectDependsOnItsKind(t *testing.T) {
	const cleanup = apiextensionsv1.CustomResourceCleanupFinalizer
	crd := &apiextensionsv1.CustomResourceDefinition{ObjectMeta: metav1.ObjectMeta{Name: "addonchecks.fathom.skaphos.io", UID: "uid-crd"}}
	untypedCRD := &unstructured.Unstructured{}
	untypedCRD.SetAPIVersion("apiextensions.k8s.io/v1")
	untypedCRD.SetKind("CustomResourceDefinition")
	check := listed(t, checkWithUID("team-a", "cilium", "uid-cilium"), "AddonCheck")
	typedCheck := checkWithUID("team-a", "cilium", "uid-cilium")

	for name, tc := range map[string]struct {
		obj        client.Object
		finalizers []string
		want       []string
	}{
		"a CRD with its cleanup finalizer":          {crd, []string{cleanup}, nil},
		"an untyped CRD with its cleanup finalizer": {untypedCRD, []string{cleanup}, nil},
		"a CRD with all of Kubernetes' own":         {crd, []string{cleanup, metav1.FinalizerDeleteDependents, metav1.FinalizerOrphanDependents}, nil},
		"a CRD with one of someone else's":          {crd, []string{cleanup, "example.com/hold"}, []string{"example.com/hold"}},
		// Nothing removes a CRD's cleanup finalizer from another kind.
		"a resource with the CRD cleanup finalizer":       {&check, []string{cleanup}, []string{cleanup}},
		"a typed resource with the CRD cleanup finalizer": {typedCheck, []string{cleanup}, []string{cleanup}},
		// The garbage collector removes these two from every kind.
		"a resource being deleted in the foreground": {&check, []string{metav1.FinalizerDeleteDependents}, nil},
		"a resource whose dependents are orphaned":   {&check, []string{metav1.FinalizerOrphanDependents}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			obj := tc.obj.DeepCopyObject().(client.Object)
			obj.SetFinalizers(tc.finalizers)
			if got := foreignFinalizers(obj); !slices.Equal(got, tc.want) {
				t.Errorf("foreignFinalizers = %v, want %v", got, tc.want)
			}
		})
	}
}

// A resource that is not being deleted can carry foregroundDeletion or orphan
// already. That does not hold it: the delete request replaces both with the
// one its own propagation policy asks for, and the garbage collector removes
// that one. So the purge does not refuse over it.
func TestALiveResourceWithADeletionFinalizerIsNotHeld(t *testing.T) {
	for _, finalizer := range []string{metav1.FinalizerDeleteDependents, metav1.FinalizerOrphanDependents} {
		live := checkWithUID("team-a", "cilium", "uid-cilium")
		live.Finalizers = []string{finalizer}
		obj := listed(t, live, "AddonCheck")
		if obj.GetDeletionTimestamp() != nil {
			t.Fatal("the fixture is being deleted; the case is a live resource")
		}
		resources := map[string][]unstructured.Unstructured{"AddonCheck": {obj}}
		if held := heldFinalizers(resources); len(held) != 0 {
			t.Errorf("heldResources = %v for a live resource with %s, want none", held, finalizer)
		}
		if err := refuseHeldResources(resources); err != nil {
			t.Errorf("refuseHeldResources = %v for a live resource with %s", err, finalizer)
		}
	}
}

// A CRD that is still cleaning up when the wait ends is named, with no
// finalizer to remove: the API server takes its cleanup finalizer off itself.
func TestACRDThatIsStillCleaningUpIsNotReportedAsHeld(t *testing.T) {
	crd := &apiextensionsv1.CustomResourceDefinition{ObjectMeta: metav1.ObjectMeta{
		Name: "addonchecks.fathom.skaphos.io", UID: "uid-crd",
		Finalizers: []string{apiextensionsv1.CustomResourceCleanupFinalizer},
	}}
	env := newLifecycleEnv(t, crd)
	err := deleteAndWait(context.Background(), env.f, env.c, []client.Object{crd.DeepCopy()}, 30*time.Millisecond, byName)
	if err == nil || !strings.Contains(err.Error(), "CustomResourceDefinition addonchecks.fathom.skaphos.io") || !strings.Contains(err.Error(), "run the command again") {
		t.Fatalf("err = %v, want the CRD named with a next step", err)
	}
	if strings.Contains(err.Error(), "finalizer") {
		t.Errorf("err = %v, tells the user about a finalizer Kubernetes removes itself", err)
	}
}

// On a resource, the same finalizer is one nothing removes. The wait names it.
func TestAResourceWithTheCRDCleanupFinalizerIsReportedAsHeld(t *testing.T) {
	held := checkWithUID("team-a", "cilium", "uid-cilium")
	held.Finalizers = []string{apiextensionsv1.CustomResourceCleanupFinalizer}
	env := newLifecycleEnv(t, held)
	obj := listed(t, held, "AddonCheck")
	err := deleteAndWait(context.Background(), env.f, env.c, []client.Object{&obj}, 30*time.Millisecond, byName)
	for _, want := range []string{"AddonCheck team-a/cilium", "held by finalizer " + apiextensionsv1.CustomResourceCleanupFinalizer} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to say %q", err, want)
		}
	}
}

// What the operator created is deleted by name: an object that was replaced
// after it was listed, and so has another UID, must go too. Nothing is
// exported from these objects, and a rerun would only find it again.
func TestDeleteAndWaitRemovesWhateverHasTheName(t *testing.T) {
	replacement := checkWithUID("team-a", "cilium", "uid-after")
	env := newLifecycleEnv(t, replacement)
	obj := listed(t, checkWithUID("team-a", "cilium", "uid-before"), "AddonCheck")

	if err := deleteAndWait(context.Background(), env.f, env.c, []client.Object{&obj}, time.Second, byName); err != nil {
		t.Fatalf("deleteAndWait = %v, want the object of that name deleted", err)
	}
	if exists(t, env.c, replacement) {
		t.Error("the object that has the name now was left behind")
	}
}

func TestDeleteAndWaitNamesTheFinalizersThatHoldAnObject(t *testing.T) {
	held := checkWithUID("team-a", "cilium", "uid-cilium")
	held.Finalizers = []string{"example.com/hold"}
	free := checkWithUID("team-a", "istio", "uid-istio")
	env := newLifecycleEnv(t, held, free)

	heldObj, freeObj := listed(t, held, "AddonCheck"), listed(t, free, "AddonCheck")
	err := deleteAndWait(context.Background(), env.f, env.c, []client.Object{&heldObj, &freeObj}, 30*time.Millisecond, byName)
	if err == nil {
		t.Fatal("deleteAndWait returned although a finalizer holds an object")
	}
	for _, want := range []string{"AddonCheck team-a/cilium", "example.com/hold", "run the command again"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "istio") {
		t.Errorf("err = %v, names an object that was deleted", err)
	}
	if exists(t, env.c, free) {
		t.Error("the object no finalizer holds was not deleted")
	}
}

// The purge deletes only what was exported. An object that was deleted and
// created again after it was listed has another UID; one that was edited has
// another resourceVersion. Either is reported and left alone.
func TestGuardedDeleteLeavesWhatIsNotTheListedObject(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, env *lifecycleEnv, current *fathomv1.AddonCheck)
		guard  deleteGuard
		want   string // "" when the object is deleted
	}{
		"replaced, guarded by UID": {
			change: replaceCheck, guard: sameObject, want: "was replaced after it was listed and was not deleted",
		},
		"replaced, guarded by UID and resourceVersion": {
			change: replaceCheck, guard: unchanged, want: "was replaced after it was listed and was not deleted",
		},
		"edited, guarded by UID and resourceVersion": {
			change: editCheck, guard: unchanged, want: "changed after it was listed and was not deleted",
		},
		// A CRD's status is updated by the API server itself, so the UID
		// guard must not trip over a changed resourceVersion.
		"edited, guarded by UID": {change: editCheck, guard: sameObject},
		// What the operator created must all go, whatever has the name now.
		"replaced, by name": {change: replaceCheck, guard: byName},
		"edited, by name":   {change: editCheck, guard: byName},
	} {
		t.Run(name, func(t *testing.T) {
			env := newLifecycleEnv(t, checkWithUID("team-a", "cilium", "uid-before"))
			inSnapshot := &fathomv1.AddonCheck{}
			key := client.ObjectKey{Namespace: "team-a", Name: "cilium"}
			if err := env.c.Get(context.Background(), key, inSnapshot); err != nil {
				t.Fatal(err)
			}
			obj := listed(t, inSnapshot, "AddonCheck")
			tc.change(t, env, inSnapshot.DeepCopy())
			changed := &fathomv1.AddonCheck{}
			if err := env.c.Get(context.Background(), key, changed); err != nil {
				t.Fatal(err)
			}

			err := deleteEach(context.Background(), env.c, []client.Object{&obj}, tc.guard)
			current := &fathomv1.AddonCheck{}
			getErr := env.c.Get(context.Background(), key, current)
			if tc.want == "" {
				if err != nil || getErr == nil {
					t.Fatalf("deleteEach = %v; object still there = %v; want it deleted", err, getErr == nil)
				}
				return
			}
			// The last one is from the API server's own reason, in brackets.
			for _, want := range []string{"AddonCheck team-a/cilium", tc.want, "precondition", "run the command again"} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("err = %v, want it to say %q", err, want)
				}
			}
			if getErr != nil {
				t.Fatalf("the object was deleted: %v", getErr)
			}
			// The write log cannot show this: it records a delete when it is
			// asked for, before the API server refuses it.
			if current.UID != changed.UID || current.ResourceVersion != changed.ResourceVersion || current.DeletionTimestamp != nil {
				t.Errorf("the object was touched: uid %q, resourceVersion %q, deletionTimestamp %v", current.UID, current.ResourceVersion, current.DeletionTimestamp)
			}
		})
	}
}

// replaceCheck deletes the check and creates another under its name.
func replaceCheck(t *testing.T, env *lifecycleEnv, current *fathomv1.AddonCheck) {
	t.Helper()
	if err := env.c.Delete(context.Background(), current); err != nil {
		t.Fatal(err)
	}
	if err := env.c.Create(context.Background(), checkWithUID(current.Namespace, current.Name, "uid-after")); err != nil {
		t.Fatal(err)
	}
}

// editCheck changes the check in place, which gives it a new resourceVersion.
func editCheck(t *testing.T, env *lifecycleEnv, current *fathomv1.AddonCheck) {
	t.Helper()
	current.Labels = map[string]string{"edited": "after-the-listing"}
	if err := env.c.Update(context.Background(), current); err != nil {
		t.Fatal(err)
	}
}

// A guarded delete that loses to someone else's delete has what it wanted.
func TestGuardedDeleteOfAnObjectThatIsGoneIsNoError(t *testing.T) {
	env := newLifecycleEnv(t)
	obj := listed(t, checkWithUID("team-a", "cilium", "uid-before"), "AddonCheck")
	obj.SetResourceVersion("1")
	if err := deleteEach(context.Background(), env.c, []client.Object{&obj}, unchanged); err != nil {
		t.Errorf("deleteEach = %v; want no error", err)
	}
}

// An object that is already being deleted has changed since it was listed,
// by being marked for deletion. That is no reason to stop.
func TestGuardedDeleteOfAnObjectThatIsBeingDeletedIsNoError(t *testing.T) {
	check := checkWithUID("team-a", "cilium", "uid-cilium")
	check.Finalizers = []string{metav1.FinalizerDeleteDependents}
	env := newLifecycleEnv(t, check)
	inSnapshot := &fathomv1.AddonCheck{}
	if err := env.c.Get(context.Background(), client.ObjectKeyFromObject(check), inSnapshot); err != nil {
		t.Fatal(err)
	}
	obj := listed(t, inSnapshot, "AddonCheck")
	if err := env.c.Delete(context.Background(), inSnapshot.DeepCopy()); err != nil {
		t.Fatal(err)
	}
	marked := &fathomv1.AddonCheck{}
	if err := env.c.Get(context.Background(), client.ObjectKeyFromObject(check), marked); err != nil || marked.DeletionTimestamp == nil || marked.ResourceVersion == inSnapshot.ResourceVersion {
		t.Fatalf("the fixture is not an object being deleted with a new resourceVersion: %v, %v", marked.DeletionTimestamp, err)
	}

	if err := deleteEach(context.Background(), env.c, []client.Object{&obj}, unchanged); err != nil {
		t.Errorf("deleteEach = %v; want no error for an object that is already going", err)
	}
}

// An object can be created again after its deletion was accepted and before
// the wait first looks. What happens then depends on the caller.
func TestWaitingForAnObjectThatWasCreatedAgain(t *testing.T) {
	recreate := func(t *testing.T) (*lifecycleEnv, []client.Object) {
		t.Helper()
		first := checkWithUID("team-a", "cilium", "uid-before")
		second := checkWithUID("team-a", "istio", "uid-istio")
		env := newLifecycleEnv(t, first, second)
		env.beforeDelete = func(obj client.Object) error {
			if obj.GetName() != second.Name {
				return nil
			}
			// The first object is deleted by now. Its name is taken again
			// before the wait starts.
			env.beforeDelete = nil
			return env.c.Create(context.Background(), checkWithUID("team-a", "cilium", "uid-after"))
		}
		firstObj, secondObj := listed(t, first, "AddonCheck"), listed(t, second, "AddonCheck")
		return env, []client.Object{&firstObj, &secondObj}
	}
	stillThere := func(t *testing.T, env *lifecycleEnv) {
		t.Helper()
		current := &fathomv1.AddonCheck{}
		if err := env.c.Get(context.Background(), client.ObjectKey{Namespace: "team-a", Name: "cilium"}, current); err != nil || current.UID != "uid-after" {
			t.Errorf("the new object is gone or changed: uid %q, %v", current.UID, err)
		}
	}

	// The purge stops at once: the new object will not go, and is in no export.
	t.Run("guarded", func(t *testing.T) {
		env, objs := recreate(t)
		if err := deleteEach(context.Background(), env.c, objs, unchanged); err != nil {
			t.Fatal(err)
		}
		// It does not wait for the timeout: the message is not the timeout's.
		err := waitGone(context.Background(), env.f, env.c, objs, 2*time.Second, unchanged)
		for _, want := range []string{"AddonCheck team-a/cilium", "was created again after it was deleted", "run the command again"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want it to say %q", err, want)
			}
		}
		stillThere(t, env)
	})

	// Cleaning up what the operator created must not report success while an
	// object of that name exists: the wait times out and names it.
	t.Run("by name", func(t *testing.T) {
		env, objs := recreate(t)
		err := deleteAndWait(context.Background(), env.f, env.c, objs, 30*time.Millisecond, byName)
		for _, want := range []string{"still present after 30ms", "AddonCheck team-a/cilium", "run the command again"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want it to say %q", err, want)
			}
		}
		stillThere(t, env)
	})
}

// A guarded delete can be refused as a conflict and then find the object gone:
// someone else's delete got in between. That is what the delete wanted.
func TestGuardedDeleteThatConflictsWithAnotherDeleteIsNoError(t *testing.T) {
	check := checkWithUID("team-a", "cilium", "uid-cilium")
	env := newLifecycleEnv(t, check)
	obj := listed(t, check, "AddonCheck")
	env.beforeDelete = func(client.Object) error {
		// The other delete wins, and this one is answered with a conflict.
		env.beforeDelete = nil
		if err := env.c.Delete(context.Background(), check.DeepCopy()); err != nil {
			t.Fatal(err)
		}
		return apierrors.NewConflict(fathomv1.GroupVersion.WithResource("addonchecks").GroupResource(), check.Name, errors.New("the object has been modified"))
	}
	if err := deleteEach(context.Background(), env.c, []client.Object{&obj}, unchanged); err != nil {
		t.Errorf("deleteEach = %v; want no error for an object that is gone", err)
	}
	if exists(t, env.c, check) {
		t.Fatal("the fixture did not delete the object")
	}
}

// An object built by hand has no UID to compare. Under a guard it is deleted
// by name, and the wait must then go by name too: the object it finds is the
// one that was deleted, not one that was created again.
func TestGuardedWaitForAnObjectWithoutAUIDGoesByName(t *testing.T) {
	held := checkWithUID("team-a", "cilium", "uid-cilium")
	held.Finalizers = []string{"example.com/hold"}
	env := newLifecycleEnv(t, held)
	byHand := listed(t, addonCheck("team-a", "cilium"), "AddonCheck")
	if byHand.GetUID() != "" {
		t.Fatal("the fixture has a UID; the case is an object without one")
	}

	err := deleteAndWait(context.Background(), env.f, env.c, []client.Object{&byHand}, 30*time.Millisecond, unchanged)
	if err == nil || !strings.Contains(err.Error(), "still present after 30ms") || !strings.Contains(err.Error(), "example.com/hold") {
		t.Fatalf("err = %v, want the wait to time out on the object that is held", err)
	}
	if strings.Contains(err.Error(), "created again") {
		t.Errorf("err = %v, takes the object that was deleted for a new one", err)
	}
}

// The command in the message removes the finalizer at its own place in the
// list, and only if that place still holds it.
func TestTheCommandForAHeldFinalizerNamesItsPlaceInTheList(t *testing.T) {
	namespaced := checkWithUID("team-a", "cilium", "uid-cilium")
	namespaced.Finalizers = []string{metav1.FinalizerOrphanDependents, "example.com/first", metav1.FinalizerDeleteDependents, "example.com/second"}
	clusterScoped := &unstructured.Unstructured{}
	clusterScoped.SetAPIVersion(fathomv1.GroupVersion.String())
	clusterScoped.SetKind("ClusterHealth")
	clusterScoped.SetName("platform")
	clusterScoped.SetFinalizers([]string{"example.com/hold"})
	resources := map[string][]unstructured.Unstructured{
		"AddonCheck":    {listed(t, namespaced, "AddonCheck")},
		"ClusterHealth": {*clusterScoped},
	}

	held := heldFinalizers(resources)
	var commands []string
	for _, h := range held {
		commands = append(commands, h.removeCommand())
	}
	want := []string{
		`kubectl patch addoncheck.fathom.skaphos.io cilium -n team-a --type=json -p '[{"op":"test","path":"/metadata/finalizers/1","value":"example.com/first"},{"op":"remove","path":"/metadata/finalizers/1"}]'`,
		`kubectl patch addoncheck.fathom.skaphos.io cilium -n team-a --type=json -p '[{"op":"test","path":"/metadata/finalizers/3","value":"example.com/second"},{"op":"remove","path":"/metadata/finalizers/3"}]'`,
		`kubectl patch clusterhealth.fathom.skaphos.io platform --type=json -p '[{"op":"test","path":"/metadata/finalizers/0","value":"example.com/hold"},{"op":"remove","path":"/metadata/finalizers/0"}]'`,
	}
	if !slices.Equal(commands, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(commands, "\n"), strings.Join(want, "\n"))
	}
	if got := heldResources(held); !slices.Equal(got, []string{
		"AddonCheck team-a/cilium (finalizer example.com/first, example.com/second)",
		"ClusterHealth platform (finalizer example.com/hold)",
	}) {
		t.Errorf("heldResources = %q, want each resource once with its finalizers", got)
	}
	next := heldNextStep(held)
	for _, command := range want {
		if !strings.Contains(next, command) {
			t.Errorf("the next step lacks %q:\n%s", command, next)
		}
	}
	if strings.Contains(next, `"finalizers":null`) {
		t.Errorf("the next step removes every finalizer:\n%s", next)
	}

	// A long list is cut, and says so.
	var many []unstructured.Unstructured
	for i := range heldCommandLimit + 2 {
		check := addonCheck("team-a", fmt.Sprintf("check-%d", i))
		check.Finalizers = []string{"example.com/hold"}
		many = append(many, listed(t, check, "AddonCheck"))
	}
	next = heldNextStep(heldFinalizers(map[string][]unstructured.Unstructured{"AddonCheck": many}))
	if got := strings.Count(next, "kubectl patch"); got != heldCommandLimit || !strings.Contains(next, "and 2 more") {
		t.Errorf("the next step shows %d commands, want %d and a note about 2 more:\n%s", got, heldCommandLimit, next)
	}
}

// The CRDs are guarded by UID: one that was replaced after it was listed may
// have resources the listing before it did not see, so it is left and
// reported. One whose resourceVersion changed is the same CRD, whose status
// the API server updates on its own, and is deleted.
func TestPurgeResourcesGuardsTheCRDsByUIDOnly(t *testing.T) {
	const name = "addonchecks.fathom.skaphos.io"
	key := client.ObjectKey{Name: name}
	change := func(env *lifecycleEnv, do func(current *apiextensionsv1.CustomResourceDefinition) error) {
		env.beforeDelete = func(obj client.Object) error {
			if obj.GetName() != name {
				return nil
			}
			env.beforeDelete = nil
			current := &apiextensionsv1.CustomResourceDefinition{}
			if err := env.c.Get(context.Background(), key, current); err != nil {
				return err
			}
			return do(current)
		}
	}

	t.Run("replaced", func(t *testing.T) {
		env := newLifecycleEnv(t, liveCRDs(t, "0.7.0", nil)...)
		change(env, func(current *apiextensionsv1.CustomResourceDefinition) error {
			replacement := current.DeepCopy()
			replacement.ResourceVersion, replacement.UID = "", "uid-after"
			if err := env.c.Delete(context.Background(), current); err != nil {
				return err
			}
			return env.c.Create(context.Background(), replacement)
		})
		err := purgeResources(context.Background(), env.f, env.c, nil, time.Second)
		for _, want := range []string{"delete Fathom CRDs", "CustomResourceDefinition " + name, "was replaced after it was listed and was not deleted"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want it to say %q", err, want)
			}
		}
		current := &apiextensionsv1.CustomResourceDefinition{}
		if err := env.c.Get(context.Background(), key, current); err != nil || current.UID != "uid-after" {
			t.Errorf("the replacement is gone or changed: uid %q, %v", current.UID, err)
		}
	})

	t.Run("resourceVersion changed", func(t *testing.T) {
		env := newLifecycleEnv(t, liveCRDs(t, "0.7.0", nil)...)
		edited := false
		change(env, func(current *apiextensionsv1.CustomResourceDefinition) error {
			edited = true
			current.Labels = map[string]string{"edited": "after-the-listing"}
			return env.c.Update(context.Background(), current)
		})
		if err := purgeResources(context.Background(), env.f, env.c, nil, time.Second); err != nil {
			t.Fatalf("purgeResources = %v, want the CRD deleted although its resourceVersion changed", err)
		}
		if !edited {
			t.Fatal("the fixture never changed the CRD")
		}
		var crds apiextensionsv1.CustomResourceDefinitionList
		if err := env.c.List(context.Background(), &crds); err != nil {
			t.Fatal(err)
		}
		if len(crds.Items) != 0 {
			t.Errorf("%d CRDs left, want none", len(crds.Items))
		}
	})
}

// pagedLists serves the lists of one kind in pages and records the limit of
// each request.
func pagedLists(t *testing.T, pages map[string][]string, next map[string]string, fill func(client.ObjectList, []string, string), limits *[]int64) client.Client {
	t.Helper()
	scheme, err := newScheme()
	if err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		List: func(_ context.Context, _ client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			lo := &client.ListOptions{}
			lo.ApplyOptions(opts)
			*limits = append(*limits, lo.Limit)
			fill(list, pages[lo.Continue], next[lo.Continue])
			return nil
		},
	}).Build()
}

func TestListsAreReadInPages(t *testing.T) {
	pages := map[string][]string{"": {"a", "b"}, "page-2": {"c", "d"}, "page-3": {"e"}}
	next := map[string]string{"": "page-2", "page-2": "page-3", "page-3": ""}

	t.Run("resources", func(t *testing.T) {
		var limits []int64
		c := pagedLists(t, pages, next, func(list client.ObjectList, names []string, token string) {
			ul := list.(*unstructured.UnstructuredList)
			for _, name := range names {
				item := unstructured.Unstructured{}
				item.SetName(name)
				ul.Items = append(ul.Items, item)
			}
			ul.SetContinue(token)
		}, &limits)
		items, err := listAllPages(context.Background(), c, fathomv1.GroupVersion.WithKind("AddonCheckList"))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, item := range items {
			names = append(names, item.GetName())
		}
		if got := strings.Join(names, ""); got != "abcde" {
			t.Errorf("listAllPages returned %q, want every page in order", got)
		}
		if fmt.Sprint(limits) != fmt.Sprint([]int64{lifecycleListPageSize, lifecycleListPageSize, lifecycleListPageSize}) {
			t.Errorf("list calls used limits %v, want three pages of %d", limits, lifecycleListPageSize)
		}
	})

	t.Run("CRDs", func(t *testing.T) {
		var limits []int64
		c := pagedLists(t, pages, next, func(list client.ObjectList, names []string, token string) {
			cl := list.(*apiextensionsv1.CustomResourceDefinitionList)
			for _, name := range names {
				crd := apiextensionsv1.CustomResourceDefinition{ObjectMeta: metav1.ObjectMeta{Name: name}}
				crd.Spec.Group = fathomv1.GroupVersion.Group
				cl.Items = append(cl.Items, crd)
			}
			cl.Continue = token
		}, &limits)
		crds, err := fathomCRDs(context.Background(), c)
		if err != nil {
			t.Fatal(err)
		}
		if len(crds) != 5 || len(limits) != 3 || limits[0] != lifecycleListPageSize {
			t.Errorf("fathomCRDs returned %d CRDs in %d calls with limits %v, want 5 in 3 pages of %d", len(crds), len(limits), limits, lifecycleListPageSize)
		}
	})
}

// The API server drops the snapshot a paged list is served from after a few
// minutes. The list is then read once more from the start. A second time is
// an error that says what to do.
func TestAnExpiredListIsReadAgainOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		expirations int
		wantErr     string
	}{
		"once":  {expirations: 1},
		"twice": {expirations: 2, wantErr: "the list expired twice before it was read to the end"},
	} {
		t.Run(name, func(t *testing.T) {
			scheme, err := newScheme()
			if err != nil {
				t.Fatal(err)
			}
			expired, calls := 0, 0
			c := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
				List: func(_ context.Context, _ client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					calls++
					lo := &client.ListOptions{}
					lo.ApplyOptions(opts)
					ul := list.(*unstructured.UnstructuredList)
					if lo.Continue == "" {
						item := unstructured.Unstructured{}
						item.SetName("first-page")
						ul.Items = append(ul.Items, item)
						ul.SetContinue("page-2")
						return nil
					}
					if expired < tc.expirations {
						expired++
						return apierrors.NewResourceExpired("the provided continue parameter is too old")
					}
					item := unstructured.Unstructured{}
					item.SetName("second-page")
					ul.Items = append(ul.Items, item)
					return nil
				},
			}).Build()

			items, err := listAllPages(context.Background(), c, fathomv1.GroupVersion.WithKind("AddonCheckList"))
			if tc.wantErr != "" {
				for _, want := range []string{tc.wantErr, "too old", "run the command again"} {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Fatalf("err = %v, want it to say %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			// Nothing from the abandoned first read is counted twice.
			if len(items) != 2 || items[0].GetName() != "first-page" || items[1].GetName() != "second-page" {
				t.Errorf("listAllPages returned %d items, want each page once", len(items))
			}
			if calls != 4 {
				t.Errorf("the list was requested %d times, want 4: two pages, read twice", calls)
			}
		})
	}
}

// Deleting a CRD deletes every resource of its kind. One created after the
// snapshot is in no export, so the purge stops before the CRDs.
func TestPurgeResourcesKeepsTheCRDsWhenAResourceAppeared(t *testing.T) {
	inSnapshot := checkWithUID("team-a", "cilium", "uid-cilium")
	env := newLifecycleEnv(t, append(liveCRDs(t, "0.7.0", nil), inSnapshot)...)
	env.beforeDelete = func(client.Object) error {
		env.beforeDelete = nil
		return env.c.Create(context.Background(), checkWithUID("team-a", "late", "uid-late"))
	}
	snapshot := map[string][]unstructured.Unstructured{"AddonCheck": {listed(t, inSnapshot, "AddonCheck")}}

	err := purgeResources(context.Background(), env.f, env.c, snapshot, time.Second)
	for _, want := range []string{"AddonCheck team-a/late", "no CRD was deleted", "run the command again"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to say %q", err, want)
		}
	}
	var crds apiextensionsv1.CustomResourceDefinitionList
	if err := env.c.List(context.Background(), &crds); err != nil {
		t.Fatal(err)
	}
	if len(crds.Items) != len(liveCRDs(t, "0.7.0", nil)) {
		t.Errorf("%d CRDs left, want every one kept", len(crds.Items))
	}
	if !exists(t, env.c, addonCheck("team-a", "late")) {
		t.Error("the resource that appeared was deleted")
	}
}
