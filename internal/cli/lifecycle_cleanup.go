/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	fathomv1 "github.com/skaphos/fathom/api/v1"
	"github.com/skaphos/fathom/internal/nodecert"
)

// Objects the operator creates at run time that `helm uninstall` leaves
// behind (research R7, data-model "Operator-created objects").
const (
	reportAuthenticityPolicy = "fathom-node-report-authenticity"
	defaultLeaderElectionID  = "2d3dbc4f.skaphos.io"
)

// purgeKinds are the Fathom kinds, in export (dependency) order: definitions
// before the checks that use them, checks before the reports they own.
var purgeKinds = []string{
	"AddonDefinition", "AddonDefinitionBinding", "AddonCheck", "DNSCheck",
	"NodeCertificateCheck", "NodeHealthCheck", "HealthCheck", "ClusterHealth", "HealthReport",
}

// operatorCreatedLists are the kinds carrying the managed-by label.
func operatorCreatedLists() []client.ObjectList {
	return []client.ObjectList{
		&appsv1.DaemonSetList{}, &corev1.PodList{}, &corev1.ServiceAccountList{},
		&rbacv1.RoleList{}, &rbacv1.RoleBindingList{}, &networkingv1.NetworkPolicyList{},
		&corev1.ConfigMapList{},
	}
}

// operatorCreatedObjects lists every object the operator created: labelled
// objects in any namespace (check namespaces and kube-system probe Pods),
// the shared admission policy and binding, and the leader-election Lease.
//
// It also returns the admission policy kinds the cluster serves in no version
// this can read. Kubernetes before 1.30 has no v1 admission policies, and an
// administrator can disable them, but uninstall must work there too. Not served
// does not mean absent: objects created while the API was served stay stored,
// so the caller has to say what may remain.
func operatorCreatedObjects(ctx context.Context, c client.Client, in *install) (objs []client.Object, unserved []string, err error) {
	for _, list := range operatorCreatedLists() {
		if err := c.List(ctx, list, client.MatchingLabels{nodecert.LabelManagedBy: nodecert.ManagedByValue}); err != nil {
			return nil, nil, fmt.Errorf("list %T: %w", list, err)
		}
		items, err := meta.ExtractList(list)
		if err != nil {
			return nil, nil, err
		}
		for _, item := range items {
			objs = append(objs, item.(client.Object))
		}
	}
	named := []client.Object{
		&admissionregistrationv1.ValidatingAdmissionPolicyBinding{ObjectMeta: metav1.ObjectMeta{Name: reportAuthenticityPolicy}},
		&admissionregistrationv1.ValidatingAdmissionPolicy{ObjectMeta: metav1.ObjectMeta{Name: reportAuthenticityPolicy}},
	}
	if in != nil && in.Namespace != "" {
		named = append(named, &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: leaderElectionID(in), Namespace: in.Namespace}})
	}
	for _, obj := range named {
		err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj)
		if kind := kindOf(obj); meta.IsNoMatchError(err) && strings.HasPrefix(kind, "ValidatingAdmissionPolicy") {
			// Fathom writes v1 only, but the same stored object is readable and
			// deletable through any version the cluster still serves.
			beta := &unstructured.Unstructured{}
			beta.SetGroupVersionKind(admissionregistrationv1.SchemeGroupVersion.WithKind(kind))
			beta.SetAPIVersion(admissionregistrationv1.GroupName + "/v1beta1")
			beta.SetName(obj.GetName())
			obj, err = beta, c.Get(ctx, client.ObjectKeyFromObject(beta), beta)
			if meta.IsNoMatchError(err) {
				unserved = append(unserved, kind)
				continue
			}
		}
		switch {
		case err == nil:
			objs = append(objs, obj)
		case apierrors.IsNotFound(err):
		default:
			return nil, nil, fmt.Errorf("get %s: %w", describeObject(obj), err)
		}
	}
	return objs, unserved, nil
}

// leaderElectionID is the release's configured Lease name.
func leaderElectionID(in *install) string {
	if v, ok := lookupValue(in.values, []string{"leaderElectionID"}); ok {
		if s, _ := v.(string); s != "" {
			return s
		}
	}
	return defaultLeaderElectionID
}

// deleteOperatorCreated removes every operator-created object and waits,
// bounded by timeout, until they are gone (FR-030). It runs after the
// release is uninstalled and its manager has stopped (waitManagerGone), so
// nothing recreates them. It returns how many it removed and the admission
// policy kinds it could not look for.
func deleteOperatorCreated(ctx context.Context, f *factory, c client.Client, in *install, timeout time.Duration) (int, []string, error) {
	objs, unserved, err := operatorCreatedObjects(ctx, c, in)
	if err != nil {
		return 0, nil, err
	}
	// By name: what the operator created must all go, and none of it is
	// exported.
	return len(objs), unserved, deleteAndWait(ctx, f, c, objs, timeout, byName)
}

// waitManagerGone waits, bounded by timeout, until the release's manager
// Deployment and every pod of it are gone, so no operator is left to recreate
// what uninstall removes next (adversarial review F3).
func waitManagerGone(ctx context.Context, f *factory, c client.Client, ns, release string, timeout time.Duration) error {
	var last string
	err := waitBounded(ctx, f, timeout, func(ctx context.Context) (bool, error) {
		var deploys appsv1.DeploymentList
		if err := c.List(ctx, &deploys, client.InNamespace(ns), client.MatchingLabels{instanceLabel: release, operatorLabelKey: operatorLabelValue}); err != nil {
			return false, err
		}
		var pods corev1.PodList
		if err := c.List(ctx, &pods, client.InNamespace(ns), client.MatchingLabels{instanceLabel: release}); err != nil {
			return false, err
		}
		switch {
		case len(deploys.Items) > 0:
			last = "Deployment " + ns + "/" + deploys.Items[0].Name
		case len(pods.Items) > 0:
			last = "Pod " + ns + "/" + pods.Items[0].Name
		default:
			return true, nil
		}
		return false, nil
	})
	if errors.Is(err, errWaitTimeout) {
		return fmt.Errorf("the release was removed but the operator is still running after %s (%s); its objects were not cleaned up yet\n"+
			"next: fathomctl uninstall -n %s --timeout %s  # finishes the cleanup; if a pod is stuck on an unreachable node, `kubectl -n %s delete pod <pod> --force --grace-period=0` first",
			timeout, last, ns, timeout*2, ns)
	}
	return err
}

// deleteGuard says how closely an object must still match what was listed
// for it to be deleted.
type deleteGuard int

const (
	// byName deletes whatever has the name now. It is for objects that must
	// all go and that nothing is exported from: what the operator created.
	byName deleteGuard = iota
	// sameObject deletes only the object with the listed UID.
	sameObject
	// unchanged deletes only the object with the listed UID and
	// resourceVersion: exactly what was exported.
	unchanged
)

// deleteAndWait deletes objs with foreground propagation and waits until
// they are gone. The guard says which objects it may delete, and what it
// makes of one that exists again afterwards:
//
//   - byName: whatever has the name. An object that is created again under a
//     deleted name keeps the wait from ending, so the caller fails and a
//     rerun removes it.
//   - sameObject, unchanged: only what was listed. An object that was
//     replaced or, for unchanged, edited since then is left alone and
//     reported, and so is one that is created again after its deletion.
func deleteAndWait(ctx context.Context, f *factory, c client.Client, objs []client.Object, timeout time.Duration, guard deleteGuard) error {
	if err := deleteEach(ctx, c, objs, guard); err != nil {
		return err
	}
	return waitGone(ctx, f, c, objs, timeout, guard)
}

// deleteEach deletes objs with foreground propagation. With a guard other
// than byName, an object that no longer matches what was listed is left alone
// and reported.
//
// An error says nothing about what was deleted: the objects before the
// failing one are gone, and a delete that failed with a timeout or a broken
// connection may have been carried out all the same.
func deleteEach(ctx context.Context, c client.Client, objs []client.Object, guard deleteGuard) error {
	for _, obj := range objs {
		opts := []client.DeleteOption{client.PropagationPolicy(metav1.DeletePropagationForeground)}
		// A listed object always has both. One built by hand has neither,
		// and is then deleted by name.
		var precondition client.Preconditions
		if uid := obj.GetUID(); guard != byName && uid != "" {
			precondition.UID = &uid
		}
		if resourceVersion := obj.GetResourceVersion(); guard == unchanged && resourceVersion != "" {
			precondition.ResourceVersion = &resourceVersion
		}
		if precondition.UID != nil || precondition.ResourceVersion != nil {
			opts = append(opts, precondition)
		}
		err := c.Delete(ctx, obj, opts...)
		switch {
		case err == nil, apierrors.IsNotFound(err):
		case apierrors.IsConflict(err) && guard != byName:
			if err := explainConflict(ctx, c, obj, err); err != nil {
				return err
			}
		default:
			return fmt.Errorf("delete %s: %w", describeObject(obj), err)
		}
	}
	return nil
}

// explainConflict says why a guarded delete was refused: the object was
// replaced or changed after it was listed. It returns nil when the object is
// gone altogether or already being deleted, which is what the delete wanted.
func explainConflict(ctx context.Context, c client.Client, obj client.Object, conflict error) error {
	current := obj.DeepCopyObject().(client.Object)
	err := c.Get(ctx, client.ObjectKeyFromObject(obj), current)
	switch {
	case apierrors.IsNotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("delete %s: %w; reading it again: %w", describeObject(obj), conflict, err)
	case current.GetUID() != obj.GetUID():
		return fmt.Errorf("%s was replaced after it was listed and was not deleted (%v); run the command again", describeObject(obj), conflict)
	case current.GetDeletionTimestamp() != nil:
		// Another delete got there first, and changed the object by
		// marking it. The wait sees it go.
		return nil
	default:
		return fmt.Errorf("%s changed after it was listed and was not deleted (%v); run the command again", describeObject(obj), conflict)
	}
}

// waitGone waits until every one of objs is gone. With a guard other than
// byName, an object that was deleted and whose name another object has taken
// ends the wait with an error: that object will not go, and it is not this
// call's to remove.
func waitGone(ctx context.Context, f *factory, c client.Client, objs []client.Object, timeout time.Duration, guard deleteGuard) error {
	remaining := objs
	err := waitBounded(ctx, f, timeout, func(ctx context.Context) (bool, error) {
		var still []client.Object
		for _, obj := range remaining {
			probe := obj.DeepCopyObject().(client.Object)
			err := c.Get(ctx, client.ObjectKeyFromObject(obj), probe)
			switch {
			case apierrors.IsNotFound(err):
			case err != nil:
				return false, fmt.Errorf("get %s: %w", describeObject(obj), err)
			case guard != byName && obj.GetUID() != "" && probe.GetUID() != obj.GetUID():
				return false, fmt.Errorf("%s was created again after it was deleted; run the command again", describeObject(obj))
			default:
				// Keep what the server holds now: its finalizers say why
				// the object is still there.
				still = append(still, probe)
			}
		}
		remaining = still
		return len(still) == 0, nil
	})
	if errors.Is(err, errWaitTimeout) {
		names := make([]string, len(remaining))
		for i, obj := range remaining {
			names[i] = describeHeld(obj)
		}
		return fmt.Errorf("still present after %s: %s; run the command again, with a longer --timeout if the cluster needs more time", timeout, strings.Join(names, ", "))
	}
	return err
}

// warnUnservedPolicies says which admission objects uninstall could not look
// for. It is a warning, not a failure: uninstall has done all it can, a rerun
// cannot do more, and on Kubernetes before 1.30 they usually never existed.
func warnUnservedPolicies(w io.Writer, kinds []string) {
	if len(kinds) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "Warning: this cluster does not serve admission policies in a version fathomctl can read, so it could not check for these. "+
		"They may remain if the cluster ever served them:\n")
	for _, kind := range kinds {
		_, _ = fmt.Fprintf(w, "  %s %s\n", kind, reportAuthenticityPolicy)
	}
	_, _ = fmt.Fprintln(w, "To remove them, rerun fathomctl uninstall once admissionregistration.k8s.io/v1 or v1beta1 serves them.")
}

// kindOf is obj's kind, from its Go type when a typed client left it empty.
func kindOf(obj client.Object) string {
	if kind := obj.GetObjectKind().GroupVersionKind().Kind; kind != "" {
		return kind
	}
	kind := fmt.Sprintf("%T", obj)
	return kind[strings.LastIndex(kind, ".")+1:]
}

func describeObject(obj client.Object) string {
	kind := kindOf(obj)
	if obj.GetNamespace() == "" {
		return kind + " " + obj.GetName()
	}
	return kind + " " + obj.GetNamespace() + "/" + obj.GetName()
}

// fathomResources lists every Fathom custom resource, in purgeKinds order,
// each kind at the version its live CRD serves. A kind whose CRD is already
// gone has no resources.
func fathomResources(ctx context.Context, c client.Client) (map[string][]unstructured.Unstructured, error) {
	// The purge deletes every CRD in the group, but can only count and
	// export the kinds this binary knows; a newer release's kind would lose
	// its resources unseen.
	live, err := refuseUnknownKinds(ctx, c)
	if err != nil {
		return nil, err
	}
	out := map[string][]unstructured.Unstructured{}
	for _, kind := range purgeKinds {
		gv := fathomv1.GroupVersion
		if version, ok := live[kind]; ok {
			gv.Version = version
		}
		items, err := listAllPages(ctx, c, gv.WithKind(kind+"List"))
		if err != nil {
			// "No such kind" is believed only when its CRD is really gone; a
			// stale mapping for a live CRD would purge its resources unseen.
			if _, isLive := live[kind]; (apierrors.IsNotFound(err) || meta.IsNoMatchError(err)) && !isLive {
				continue
			}
			return nil, fmt.Errorf("list %s: %w", kind, err)
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].GetNamespace() != items[j].GetNamespace() {
				return items[i].GetNamespace() < items[j].GetNamespace()
			}
			return items[i].GetName() < items[j].GetName()
		})
		out[kind] = items
	}
	return out, nil
}

// lifecycleListPageSize bounds one list request. A kind can hold many large
// objects, and the API server serves every page of a list from one snapshot.
const lifecycleListPageSize = 500

// listAllPages lists every object of one list kind, a page at a time.
func listAllPages(ctx context.Context, c client.Client, listKind schema.GroupVersionKind) ([]unstructured.Unstructured, error) {
	var items []unstructured.Unstructured
	err := eachPage(ctx, c, func() client.ObjectList {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(listKind)
		return list
	}, func() { items = nil }, func(list client.ObjectList) {
		items = append(items, list.(*unstructured.UnstructuredList).Items...)
	})
	return items, err
}

// eachPage reads one list a page at a time and hands every page to add. The
// API server serves all pages from one snapshot, which it drops after a few
// minutes. When that happens the list is read once more from the start,
// after reset; a second time is an error.
func eachPage(ctx context.Context, c client.Client, newList func() client.ObjectList, reset func(), add func(client.ObjectList)) error {
	restarted := false
	opts := &client.ListOptions{Limit: lifecycleListPageSize}
	for {
		list := newList()
		err := c.List(ctx, list, opts)
		switch {
		case apierrors.IsResourceExpired(err) && opts.Continue != "" && restarted:
			return fmt.Errorf("the list expired twice before it was read to the end: %w; run the command again", err)
		case apierrors.IsResourceExpired(err) && opts.Continue != "":
			restarted = true
			opts.Continue = ""
			reset()
			continue
		case err != nil:
			return err
		}
		add(list)
		token, err := continueToken(list)
		if err != nil {
			return err
		}
		if token == "" {
			return nil
		}
		opts.Continue = token
	}
}

// continueToken is the token for the page after list, empty on the last page.
func continueToken(list client.ObjectList) (string, error) {
	accessor, err := meta.ListAccessor(list)
	if err != nil {
		return "", err
	}
	return accessor.GetContinue(), nil
}

// kubernetesRemoves reports whether Kubernetes itself takes finalizer off
// obj, so that nobody has to remove it by hand. The answer depends on the
// kind of object: a finalizer that one controller honours on its own kind is
// a foreign finalizer on any other, and stays there for ever.
//
//   - foregroundDeletion and orphan, on every kind. The garbage collector
//     removes them when it has dealt with the dependents. They also do not
//     hold an object that is not being deleted yet and carries one already:
//     the delete request replaces both with the one its own propagation
//     policy asks for, and the garbage collector removes that one.
//   - The cleanup finalizer of a CustomResourceDefinition, on a CRD only.
//     The API server removes it when the CRD's resources are gone. On any
//     other object nothing removes it.
func kubernetesRemoves(obj client.Object, finalizer string) bool {
	switch finalizer {
	case metav1.FinalizerDeleteDependents, metav1.FinalizerOrphanDependents:
		return true
	case apiextensionsv1.CustomResourceCleanupFinalizer:
		return isCRD(obj)
	default:
		return false
	}
}

// isCRD reports whether obj is a CustomResourceDefinition, typed or not.
func isCRD(obj client.Object) bool {
	if _, typed := obj.(*apiextensionsv1.CustomResourceDefinition); typed {
		return true
	}
	gvk := obj.GetObjectKind().GroupVersionKind()
	return gvk.Group == apiextensionsv1.GroupName && gvk.Kind == "CustomResourceDefinition"
}

// foreignFinalizers returns the finalizers on obj that Kubernetes does not
// remove itself.
func foreignFinalizers(obj client.Object) []string {
	var foreign []string
	for _, finalizer := range obj.GetFinalizers() {
		if !kubernetesRemoves(obj, finalizer) {
			foreign = append(foreign, finalizer)
		}
	}
	return foreign
}

// describeHeld names an object that outlived its deletion, with the
// finalizers that hold it. Fathom sets none and removes none.
func describeHeld(obj client.Object) string {
	name := describeObject(obj)
	if finalizers := foreignFinalizers(obj); len(finalizers) > 0 {
		name += " (held by finalizer " + strings.Join(finalizers, ", ") + ", which has to be removed first)"
	}
	return name
}

// heldFinalizer is one finalizer that would keep a resource from being
// deleted: one that Kubernetes does not remove itself.
type heldFinalizer struct {
	resource  *unstructured.Unstructured
	index     int // its place in metadata.finalizers
	finalizer string
}

// heldFinalizers finds every finalizer that would keep a resource from being
// deleted. The purge does not remove a finalizer it did not set, and Fathom
// sets none.
func heldFinalizers(resources map[string][]unstructured.Unstructured) []heldFinalizer {
	var held []heldFinalizer
	for _, kind := range purgeKinds {
		for i := range resources[kind] {
			resource := &resources[kind][i]
			for index, finalizer := range resource.GetFinalizers() {
				if !kubernetesRemoves(resource, finalizer) {
					held = append(held, heldFinalizer{resource: resource, index: index, finalizer: finalizer})
				}
			}
		}
	}
	return held
}

// heldResources names every resource in held once, with its finalizers.
func heldResources(held []heldFinalizer) []string {
	var names []string
	for i, h := range held {
		if i > 0 && held[i-1].resource == h.resource {
			names[len(names)-1] = strings.TrimSuffix(names[len(names)-1], ")") + ", " + h.finalizer + ")"
			continue
		}
		names = append(names, describeObject(h.resource)+" (finalizer "+h.finalizer+")")
	}
	return names
}

// removeCommand is the kubectl command that takes this one finalizer off
// its resource. It removes the entry at its own place in the list, and only
// if that entry still is this finalizer: setting the list to null would
// remove finalizers nobody looked at.
func (h heldFinalizer) removeCommand() string {
	gvk := h.resource.GroupVersionKind()
	command := "kubectl patch " + strings.ToLower(gvk.Kind) + "." + gvk.Group + " " + h.resource.GetName()
	if ns := h.resource.GetNamespace(); ns != "" {
		command += " -n " + ns
	}
	path := fmt.Sprintf("/metadata/finalizers/%d", h.index)
	return command + fmt.Sprintf(` --type=json -p '[{"op":"test","path":%q,"value":%q},{"op":"remove","path":%q}]'`, path, h.finalizer, path)
}

// heldCommandLimit bounds how many commands one message shows.
const heldCommandLimit = 5

// heldNextStep says what to do about finalizers Fathom did not set, with
// the command for each.
func heldNextStep(held []heldFinalizer) string {
	var b strings.Builder
	b.WriteString("find out what set each finalizer and let it finish; Fathom sets none. Only if its owner is gone for good, remove that one entry by hand:")
	for i, h := range held {
		if i == heldCommandLimit {
			_, _ = fmt.Fprintf(&b, "\n  (and %d more; they are shown once these are gone)", len(held)-heldCommandLimit)
			break
		}
		b.WriteString("\n  " + h.removeCommand())
	}
	return b.String()
}

// refuseHeldResources refuses a purge that could not finish: it would delete
// every resource but the held ones, and then fail.
func refuseHeldResources(resources map[string][]unstructured.Unstructured) error {
	held := heldFinalizers(resources)
	if len(held) == 0 {
		return nil
	}
	return refusal{
		Reason: reasonHeldByFinalizer,
		Detail: "--purge-crds cannot delete these resources while a finalizer holds them: " + strings.Join(heldResources(held), ", "),
		Next:   heldNextStep(held) + "\nthen rerun",
	}
}

// exportResources writes every resource to path as one multi-document YAML,
// stripped of server-populated fields, status and every ownerReference, so
// `kubectl apply -f` recreates them after a reinstall (FR-032, research
// R10). A restored reference to a purged owner's UID would have the garbage
// collector delete the restored object — HealthReports are owned by their
// checks.
func exportResources(files *exportFiles, path string, resources map[string][]unstructured.Unstructured) (int, error) {
	var buf bytes.Buffer
	_, _ = fmt.Fprintf(&buf, "# Fathom resources exported by fathomctl uninstall --purge-crds.\n# Re-apply after a reinstall: kubectl apply -f %s\n# Owner references and status were removed; owners are recreated with new identities.\n", filepath.Base(path))
	n := 0
	for _, kind := range purgeKinds {
		for _, item := range resources[kind] {
			obj := item.DeepCopy()
			sanitizeForExport(obj)
			raw, err := yaml.Marshal(obj.Object)
			if err != nil {
				return 0, fmt.Errorf("encode %s %s: %w", kind, obj.GetName(), err)
			}
			buf.WriteString("---\n")
			buf.Write(raw)
			n++
		}
	}
	if err := files.write(path, buf.Bytes()); err != nil {
		return 0, fmt.Errorf("write export %s: %w", path, err)
	}
	return n, nil
}

// exportFiles writes the files of one uninstall. It never replaces a file it
// did not create itself: a file that is already there may be the only copy
// of resources an earlier run deleted.
type exportFiles struct {
	// rename moves a finished temporary file to its name. It is os.Rename
	// except in tests.
	rename  func(oldpath, newpath string) error
	created map[string]bool
}

// write puts data at path through a temporary file in the same directory, so
// a reader never sees half a file, and flushes it to disk first. The first
// write to a path creates it, and fails if something is already there. A
// later write replaces what the first one wrote.
func (e *exportFiles) write(path string, data []byte) error {
	if !e.created[path] {
		reserved, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			return exportExistsError{path: path}
		}
		if err != nil {
			return err
		}
		_ = reserved.Close()
		if e.created == nil {
			e.created = map[string]bool{}
		}
		e.created[path] = true
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".fathom-export-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := e.rename(tmp.Name(), path); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// syncDir flushes a directory, so that a rename in it survives a crash: the
// purge that follows relies on the export having its name. Not every file
// system and platform can do this, and the file itself is flushed already,
// so a failure here is not an error.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// keep makes the files permanent: discard no longer removes them. It is
// called before the purge sends its first delete. From then on the export
// may be the only copy of a resource, whatever the deletes return: one that
// fails with a timeout may have been carried out.
func (e *exportFiles) keep() { e.created = nil }

// discard removes every file this uninstall created and has not kept, and
// returns their names and the removals that failed. Nothing depends on the
// export of a run that stopped before its purge, and the same file name can
// then be used again.
func (e *exportFiles) discard() (removed []string, failed []error) {
	for path := range e.created {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = append(failed, err)
			continue
		}
		removed = append(removed, path)
	}
	sort.Strings(removed)
	e.created = nil
	return removed, failed
}

// exportExistsError says that a file --export would write is already there.
type exportExistsError struct{ path string }

func (e exportExistsError) Error() string {
	return e.path + " already exists, and --export does not overwrite a file"
}

// refusal is the export-exists refusal for the file. Nothing has changed
// when it is returned: the first write comes before anything is removed.
func (e exportExistsError) refusal() refusal {
	// The name is reserved with an empty file before the export is written
	// to it. A run that is interrupted in between leaves that file behind.
	if info, err := os.Lstat(e.path); err == nil && info.Mode().IsRegular() && info.Size() == 0 {
		return refusal{
			Reason: reasonExportExists,
			Detail: e.Error() + ": it is empty, as a run leaves it that was interrupted before it wrote its export; nothing was changed",
			Next:   "remove the empty file, or pass a file name that is not in use to --export",
		}
	}
	return refusal{
		Reason: reasonExportExists,
		Detail: e.Error() + ": it may be the only copy of resources an earlier run deleted; nothing was changed",
		Next:   "keep that file, and pass a file name that is not in use to --export",
	}
}

func sanitizeForExport(obj *unstructured.Unstructured) {
	for _, field := range []string{"uid", "resourceVersion", "managedFields", "creationTimestamp", "generation", "ownerReferences", "selfLink", "deletionTimestamp", "deletionGracePeriodSeconds", "finalizers"} {
		unstructured.RemoveNestedField(obj.Object, "metadata", field)
	}
	unstructured.RemoveNestedField(obj.Object, "status")
}

// purgeResources deletes every Fathom custom resource, then every
// fathom.skaphos.io CRD, awaiting each step within timeout (FR-033). The
// operator adds no finalizers, so neither step needs it running. It deletes
// no CRD while a resource is left. When it fails, the caller cannot know what
// was deleted, and has to treat everything in resources as possibly gone.
func purgeResources(ctx context.Context, f *factory, c client.Client, resources map[string][]unstructured.Unstructured, timeout time.Duration) error {
	var objs []client.Object
	for i := len(purgeKinds) - 1; i >= 0; i-- {
		for _, item := range resources[purgeKinds[i]] {
			objs = append(objs, item.DeepCopy())
		}
	}
	// Only what was exported is deleted: a resource that was replaced or
	// changed since the snapshot is left alone and reported. That cannot
	// fail every run: the caller takes the snapshot after the operator and
	// everything it started are gone, so nothing of Fathom's writes to
	// these resources any more.
	if err := deleteAndWait(ctx, f, c, objs, timeout, unchanged); err != nil {
		return fmt.Errorf("delete Fathom resources: %w", err)
	}
	// Deleting a CRD deletes every resource of its kind, also one created
	// after the snapshot, which was neither counted nor exported.
	left, err := fathomResources(ctx, c)
	if err != nil {
		return err
	}
	if n := countResources(left); n > 0 {
		var names []string
		for _, kind := range purgeKinds {
			for i := range left[kind] {
				names = append(names, describeObject(&left[kind][i]))
			}
		}
		return fmt.Errorf("%d Fathom resource(s) were created while the purge ran and are in no export: %s; no CRD was deleted; run the command again", n, strings.Join(names, ", "))
	}
	crds, err := fathomCRDs(ctx, c)
	if err != nil {
		return err
	}
	// By UID only: the API server updates a CRD's status on its own. A CRD
	// that was replaced may have resources the listing above did not see.
	if err := deleteAndWait(ctx, f, c, crds, timeout, sameObject); err != nil {
		return fmt.Errorf("delete Fathom CRDs: %w", err)
	}
	return nil
}

// refuseUnknownKinds refuses when the group holds a CRD this binary cannot
// enumerate — a kind not in purgeKinds, or one that serves no version at all
// — naming each one. Otherwise it returns, for every live kind, the version
// its CRD serves, so callers list at whatever version the cluster really has
// rather than the one this binary was compiled against.
func refuseUnknownKinds(ctx context.Context, c client.Client) (map[string]string, error) {
	crds, err := fathomCRDs(ctx, c)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, k := range purgeKinds {
		known[k] = true
	}
	live := map[string]string{}
	var unknown []string
	for _, obj := range crds {
		crd := obj.(*apiextensionsv1.CustomResourceDefinition)
		version, served := servedVersion(crd)
		if !known[crd.Spec.Names.Kind] || !served {
			unknown = append(unknown, crd.Name)
			continue
		}
		live[crd.Spec.Names.Kind] = version
	}
	if len(unknown) == 0 {
		return live, nil
	}
	sort.Strings(unknown)
	return nil, refusal{
		Reason: reasonUnknownKinds,
		Detail: "--purge-crds would delete CRDs this fathomctl cannot enumerate (" + strings.Join(unknown, ", ") + ") without counting or exporting their resources; they come from a newer Fathom release",
		Next:   "run the uninstall with the fathomctl from the installed release",
	}
}

// servedVersion is the version a CRD's resources are listed at: its storage
// version when that is served, else the first served version. The second
// result is false when the CRD serves nothing.
func servedVersion(crd *apiextensionsv1.CustomResourceDefinition) (string, bool) {
	first := ""
	for _, v := range crd.Spec.Versions {
		if !v.Served {
			continue
		}
		if v.Storage {
			return v.Name, true
		}
		if first == "" {
			first = v.Name
		}
	}
	return first, first != ""
}

// fathomCRDs lists every CRD in the fathom.skaphos.io group, shipped by this
// release or not.
func fathomCRDs(ctx context.Context, c client.Client) ([]client.Object, error) {
	var out []client.Object
	err := eachPage(ctx, c, func() client.ObjectList {
		return &apiextensionsv1.CustomResourceDefinitionList{}
	}, func() { out = nil }, func(list client.ObjectList) {
		items := list.(*apiextensionsv1.CustomResourceDefinitionList).Items
		for i := range items {
			if items[i].Spec.Group == fathomv1.GroupVersion.Group {
				out = append(out, &items[i])
			}
		}
	})
	if err != nil {
		return nil, fmt.Errorf("list CRDs: %w", err)
	}
	return out, nil
}

// namespaceEntry is one object in the release namespace.
type namespaceEntry struct {
	Kind, Name string
}

func (e namespaceEntry) String() string { return e.Kind + " " + e.Name }

// namespaceInventory is what --delete-namespace would delete, split into
// objects Fathom or Kubernetes put there and objects someone else did
// (research R11).
type namespaceInventory struct {
	Foreign   []namespaceEntry
	Automatic []namespaceEntry
}

// automaticObjects are created in every namespace by Kubernetes or common
// add-ons; they are reported, not treated as someone else's data.
var automaticObjects = map[namespaceEntry]bool{
	{"ServiceAccount", "default"}:             true,
	{"ConfigMap", "kube-root-ca.crt"}:         true,
	{"ConfigMap", "istio-ca-root-cert"}:       true,
	{"ConfigMap", "openshift-service-ca.crt"}: true,
}

// derivedKinds are records of other objects, never data in their own right.
var derivedKinds = map[string]bool{
	"Event": true, "Endpoints": true, "EndpointSlice": true, "ControllerRevision": true,
}

// inventoryNamespace lists every object in ns through discovery and splits
// out the ones Fathom did not create. It runs before anything is removed.
func inventoryNamespace(ctx context.Context, f *factory, c client.Client, ns string, in *install) (*namespaceInventory, error) {
	gvks, err := f.namespacedKinds(f)
	if err != nil {
		return nil, fmt.Errorf("discover namespaced resource types: %w", err)
	}
	inv := &namespaceInventory{}
	seen := map[namespaceEntry]bool{}
	var unlistable []string
	// Every object is gathered before any is classified, so a dependent can
	// be matched against the owners actually in the namespace.
	type listed struct {
		kind string
		obj  *unstructured.Unstructured
	}
	var items []listed
	uids := map[types.UID]bool{}
	for _, gvk := range gvks {
		if derivedKinds[gvk.Kind] {
			continue
		}
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := c.List(ctx, list, client.InNamespace(ns)); err != nil {
			// A kind the user cannot list hides objects the namespace
			// deletion would still remove, so it stops the uninstall.
			if apierrors.IsForbidden(err) {
				unlistable = append(unlistable, gvk.Kind)
				continue
			}
			if apierrors.IsNotFound(err) || apierrors.IsMethodNotSupported(err) || meta.IsNoMatchError(err) {
				continue
			}
			return nil, fmt.Errorf("list %s in %s: %w", gvk.Kind, ns, err)
		}
		for i := range list.Items {
			items = append(items, listed{kind: gvk.Kind, obj: &list.Items[i]})
			uids[list.Items[i].GetUID()] = true
		}
	}
	for _, it := range items {
		entry := namespaceEntry{Kind: it.kind, Name: it.obj.GetName()}
		if seen[entry] || fathomOwned(it.obj, in) || ownerListed(it.obj, uids) {
			continue
		}
		seen[entry] = true
		if automaticObjects[entry] {
			inv.Automatic = append(inv.Automatic, entry)
		} else {
			inv.Foreign = append(inv.Foreign, entry)
		}
	}
	if len(unlistable) > 0 {
		sort.Strings(unlistable)
		return nil, refusal{
			Reason: reasonMissingPermissions,
			Detail: fmt.Sprintf("--delete-namespace cannot list %s in %s, so it cannot show what deleting the namespace would remove", strings.Join(unlistable, ", "), ns),
			Next:   "grant list on those kinds in " + ns + ", or rerun without --delete-namespace",
		}
	}
	sortEntries(inv.Foreign)
	sortEntries(inv.Automatic)
	return inv, nil
}

// ownerListed reports a dependent whose owner is itself in the inventory: it
// is reported through that owner (Fathom's, or listed as foreign) and
// garbage-collected with it. A dependent whose owner is elsewhere or gone is
// listed in its own right, so nothing is deleted unseen.
func ownerListed(obj *unstructured.Unstructured, uids map[types.UID]bool) bool {
	for _, ref := range obj.GetOwnerReferences() {
		if uids[ref.UID] {
			return true
		}
	}
	return false
}

// fathomOwned reports objects Fathom put in its namespace: the release's
// own objects and records, operator-created objects and the leader Lease.
func fathomOwned(obj *unstructured.Unstructured, in *install) bool {
	labels, annotations := obj.GetLabels(), obj.GetAnnotations()
	if labels[nodecert.LabelManagedBy] == nodecert.ManagedByValue {
		return true
	}
	if in == nil || in.Release == "" {
		return false
	}
	if annotations["meta.helm.sh/release-name"] == in.Release {
		return true
	}
	if labels["owner"] == "helm" && labels["name"] == in.Release {
		return true // Helm's release record Secrets
	}
	return obj.GetKind() == "Lease" && obj.GetName() == leaderElectionID(in)
}

func sortEntries(es []namespaceEntry) {
	sort.Slice(es, func(i, j int) bool {
		if es[i].Kind != es[j].Kind {
			return es[i].Kind < es[j].Kind
		}
		return es[i].Name < es[j].Name
	})
}

// discoverNamespacedKinds returns every namespaced, listable, deletable
// resource type the API server serves, at its preferred version.
func discoverNamespacedKinds(f *factory) ([]schema.GroupVersionKind, error) {
	cfg, err := f.restConfig()
	if err != nil {
		return nil, err
	}
	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, err
	}
	// Partial results (an unavailable aggregated API) would hide that
	// group's objects from the inventory while the namespace deletion still
	// removes them, so any discovery error fails closed.
	lists, err := dc.ServerPreferredNamespacedResources()
	if err != nil {
		return nil, err
	}
	var out []schema.GroupVersionKind
	for _, l := range lists {
		gv, err := schema.ParseGroupVersion(l.GroupVersion)
		if err != nil {
			continue
		}
		for _, r := range l.APIResources {
			if strings.Contains(r.Name, "/") || !hasVerbs(r.Verbs, "list", "delete") {
				continue
			}
			out = append(out, gv.WithKind(r.Kind))
		}
	}
	return out, nil
}

func hasVerbs(have metav1.Verbs, want ...string) bool {
	for _, w := range want {
		found := false
		for _, h := range have {
			if h == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
