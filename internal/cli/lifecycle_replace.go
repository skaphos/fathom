/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The replace action (specs/014-api-v1-promotion/contracts/cli-upgrade-export.md).
//
// The API server refuses a CRD update that drops a version the CRD still
// stores, so a release that stops serving a version (0.7.0: v1alpha1 -> v1)
// cannot be applied in place. The CLI deletes the CRD, which deletes every
// object of that kind, and creates the release's CRD in its place. Because
// that is destructive, the plan lists the objects first and the upgrade
// refuses until the administrator acknowledges with --accept-incompatible-crds
// (unless nothing would be removed).

// objectRef names one custom resource a replace would remove.
type objectRef struct {
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

func (r objectRef) String() string {
	if r.Namespace == "" {
		return r.Name
	}
	return r.Namespace + "/" + r.Name
}

// storedVersionsDropped lists the versions the live CRD stores that the
// target no longer declares at all; one of them makes an in-place update
// impossible.
func storedVersionsDropped(live, target *apiextensionsv1.CustomResourceDefinition) []string {
	declared := map[string]bool{}
	for _, v := range target.Spec.Versions {
		declared[v.Name] = true
	}
	var dropped []string
	for _, v := range live.Status.StoredVersions {
		if !declared[v] {
			dropped = append(dropped, v)
		}
	}
	return dropped
}

// inventoryOf lists the objects of a live CRD at the version it serves, so
// the plan can name what a replace removes.
func inventoryOf(ctx context.Context, c client.Client, live *apiextensionsv1.CustomResourceDefinition) ([]objectRef, error) {
	version, ok := servedVersion(live)
	if !ok {
		return nil, fmt.Errorf("%s serves no version, so its objects cannot be listed", live.Name)
	}
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(schema.GroupVersion{Group: live.Spec.Group, Version: version}.WithKind(live.Spec.Names.Kind + "List"))
	if err := c.List(ctx, list); err != nil {
		return nil, err
	}
	refs := make([]objectRef, 0, len(list.Items))
	for _, item := range list.Items {
		refs = append(refs, objectRef{Namespace: item.GetNamespace(), Name: item.GetName()})
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Namespace != refs[j].Namespace {
			return refs[i].Namespace < refs[j].Namespace
		}
		return refs[i].Name < refs[j].Name
	})
	return refs, nil
}

// needsAcknowledgement reports whether a replace must be acknowledged with
// --accept-incompatible-crds: when it would remove objects, or when the
// inventory could not be taken and so might.
func (p *crdPlan) needsAcknowledgement() bool {
	return p.Action == crdReplace && (len(p.Inventory) > 0 || p.InventoryErr != "")
}

// renderInventory prints the block the contract specifies, once per CRD to
// be replaced, after the CRD table of a plan.
func renderInventory(w io.Writer, plans []crdPlan) {
	for _, p := range plans {
		if p.Action != crdReplace {
			continue
		}
		switch {
		case p.InventoryErr != "":
			_, _ = fmt.Fprintf(w, "replace crd/%s (%s -> %s): objects could not be listed (%s); the replace removes every object of this kind\n",
				p.Name, p.FromVersion, p.ToVersion, p.InventoryErr)
		default:
			_, _ = fmt.Fprintf(w, "replace crd/%s (%s -> %s): %d objects will be removed\n", p.Name, p.FromVersion, p.ToVersion, len(p.Inventory))
			for _, ref := range p.Inventory {
				_, _ = fmt.Fprintf(w, "  %s\n", ref)
			}
			if len(p.Inventory) > 0 {
				_, _ = fmt.Fprintln(w, "  and their HealthReport history")
			}
		}
	}
}

// inventoryAckLine is the acknowledgement-required detail for one replace.
func inventoryAckLine(p *crdPlan, s *sanctionedChange, release string) string {
	what := fmt.Sprintf("%d objects will be removed", len(p.Inventory))
	if p.InventoryErr != "" {
		what = "its objects could not be listed and every one will be removed"
	}
	return fmt.Sprintf("%s: replace %s -> %s, %s — %s (sanctioned by v%s)", p.Name, p.FromVersion, p.ToVersion, what, s.Issue, release)
}

// replaceCRD deletes the live CRD, waits until it is gone (its objects go
// with it), creates the target and leaves the Established wait to the
// caller. A CRD already gone at delete time counts as replaced.
//
// The delete is bound to the CRD the plan inventoried by a UID
// precondition: consent covered that CRD and those objects. If another
// upgrade replaced the CRD in between (and users recreated checks under
// the new one), a delete by name alone would remove the new CRD and every
// object in it; with the precondition the API server refuses, and the
// upgrade aborts so a rerun plans against what is there now.
func replaceCRD(ctx context.Context, f *factory, c client.Client, p *crdPlan, version string, timeout time.Duration) error {
	if p.live == nil || p.live.UID == "" {
		// Fail closed: without the inventoried identity nothing binds the
		// delete to what was acknowledged.
		return fmt.Errorf("CRD %s has no recorded identity from the plan; refusing to delete it", p.Name)
	}
	uid := p.live.UID
	// List the kind again right before the delete: the plan's inventory is a
	// snapshot, and objects written since are deleted too. The count this
	// list gives is what the result reports as removed. A window of
	// milliseconds between this list and the delete remains: Kubernetes has
	// no delete conditional on a kind's contents, and blocking writes would
	// need an admission policy this CLI does not install. Objects created in
	// that window go uncounted; the wording says when the count was taken.
	now, listErr := inventoryOf(ctx, c, p.live)
	if p.requireEmpty {
		// The replace was allowed without --accept-incompatible-crds because
		// the plan found no objects; consent never covered any. A writer may
		// have created one since, and the UID precondition only binds the
		// CRD, not its contents, so abort if the kind is no longer empty.
		// Narrowing the window to the one above is the fail-safe trade-off.
		if listErr != nil {
			return fmt.Errorf("CRD %s: could not confirm it is still empty before replacing it, so it was not deleted: %w; rerun fathomctl upgrade", p.Name, listErr)
		}
		if len(now) > 0 {
			return fmt.Errorf("CRD %s gained %d object(s) since the plan found none, so it was not deleted; rerun fathomctl upgrade to see them (removing them needs --accept-incompatible-crds)", p.Name, len(now))
		}
	}
	live := &apiextensionsv1.CustomResourceDefinition{}
	live.Name = p.Name
	err := c.Delete(ctx, live, client.Preconditions{UID: &uid})
	switch {
	case apierrors.IsConflict(err):
		return fmt.Errorf("CRD %s changed since the plan listed its objects (it is no longer uid %s); refusing to delete it: rerun fathomctl upgrade to plan against the current CRD: %w", p.Name, uid, err)
	case err != nil && !apierrors.IsNotFound(err):
		return fmt.Errorf("delete CRD %s for replacement: %w", p.Name, err)
	}
	err = waitBounded(ctx, f, timeout, func(ctx context.Context) (bool, error) {
		err := c.Get(ctx, client.ObjectKey{Name: p.Name}, &apiextensionsv1.CustomResourceDefinition{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
	if errors.Is(err, errWaitTimeout) {
		return fmt.Errorf("CRD %s was not removed within %s; its objects may still be finalizing", p.Name, timeout)
	}
	if err != nil {
		return err
	}
	// The CRD and its objects are gone from here on, whatever happens next,
	// so record the removal before attempting the create. A kind that could
	// not be listed is not a count of zero: the delete removed every object
	// of it, however many there were.
	p.Deleted = true
	if listErr != nil {
		p.RemovedUnknown, p.removedListErr = true, listErr.Error()
	} else {
		p.RemovedObjects = len(now)
	}
	desired := p.target.DeepCopy()
	desired.ResourceVersion = ""
	desired.Annotations = withAnnotation(desired.Annotations, crdVersionAnnotation, version)
	if err := c.Create(ctx, desired, client.FieldOwner(fieldManager)); err != nil {
		// A rerun plans the missing CRD as an add and creates it fresh.
		return fmt.Errorf("CRD %s was deleted (%s, with its %s version) but could not be created again: %w; rerun fathomctl upgrade to create it",
			p.Name, p.removedSummary(), strings.Join(storedVersionsDropped(p.live, p.target), ","), err)
	}
	p.Replaced = true
	return nil
}

// removedSummary is how many objects the delete removed, for summaries.
func (p *crdPlan) removedSummary() string {
	if p.RemovedUnknown {
		return "removed an unknown number of objects (they could not be listed: " + p.removedListErr + ")"
	}
	return fmt.Sprintf("removed %d objects (listed just before the delete)", p.RemovedObjects)
}

// renderReplaced reports what each completed replace removed: after the CRDs
// are applied, or after a later one failed. A CRD deleted but not created
// again is reported as such; a replace never attempted is not reported (the
// plan already listed what it would have removed).
func renderReplaced(w io.Writer, plans []crdPlan) {
	for _, p := range plans {
		switch {
		case p.Action != crdReplace || !p.Deleted:
		case p.Replaced:
			_, _ = fmt.Fprintf(w, "replaced crd/%s: %s\n", p.Name, p.removedSummary())
		default:
			_, _ = fmt.Fprintf(w, "deleted crd/%s, not recreated: %s\n", p.Name, p.removedSummary())
		}
	}
}
