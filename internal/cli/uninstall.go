/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type uninstallOptions struct {
	purgeCRDs       bool
	export          string
	deleteNamespace bool
	yes             bool
	timeout         time.Duration
}

func newUninstallCommand(f *factory) *cobra.Command {
	opts := &uninstallOptions{}
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove Fathom and everything its operator started",
		Long: `uninstall removes the Fathom Helm release and every object the operator
created at run time — node-agent DaemonSets, probe Pods (including unowned
ones in kube-system), per-check ServiceAccounts, Roles, RoleBindings,
NetworkPolicies and node-report ConfigMaps, the shared admission policy and
binding, and the leader-election Lease. Every CRD and every Fathom resource
is kept, so a later install picks them up again; the namespace is kept too.

--purge-crds also deletes every Fathom resource and CRD, after showing how many
of each kind will go and asking for confirmation (--yes skips the prompt;
without a terminal, --yes is required). --export <file> first writes every
resource to a file you can kubectl apply after a reinstall; nothing is
deleted if writing it fails, and a file that exists is never overwritten.
--delete-namespace deletes the release namespace afterwards, listing and
confirming anything in it Fathom did not create. Declining the confirmation
changes nothing at all.

uninstall works with any fathomctl version: it needs no chart.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runUninstall(commandContext(cmd), cmd, f, opts)
		},
	}
	fs := cmd.Flags()
	fs.BoolVar(&opts.purgeCRDs, "purge-crds", false, "Also delete every Fathom resource and CRD.")
	fs.StringVar(&opts.export, "export", "", "With --purge-crds, write every Fathom resource to this file first.")
	fs.BoolVar(&opts.deleteNamespace, "delete-namespace", false, "Delete the release namespace after the operator is removed.")
	fs.BoolVarP(&opts.yes, "yes", "y", false, "Skip the confirmation prompt.")
	fs.DurationVar(&opts.timeout, "timeout", defaultLifecycleTimeout, "Bound on every wait (object and CRD removal).")
	return cmd
}

func runUninstall(ctx context.Context, cmd *cobra.Command, f *factory, opts *uninstallOptions) error {
	if opts.export != "" && !opts.purgeCRDs {
		return usageError{errors.New("--export only applies with --purge-crds: a plain uninstall keeps every resource")}
	}
	if opts.timeout <= 0 {
		return usageError{fmt.Errorf("--timeout must be positive (got %s)", opts.timeout)}
	}
	c, err := f.client()
	if err != nil {
		return err
	}
	rc, err := f.newReleaseClient(f)
	if err != nil {
		return err
	}
	in, err := detectInstall(ctx, c, rc, f.opts.namespace)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	switch in.ManagedBy {
	case managedByHelm:
	case managedByNone:
		crds, err := fathomCRDs(ctx, c)
		if err != nil {
			return err
		}
		// An earlier uninstall that stopped after removing the release can
		// leave operator-created objects behind; a rerun must finish the job
		// (FR-030), not report that there is nothing to remove.
		leftovers, unserved, err := operatorCreatedObjects(ctx, c, nil)
		if err != nil {
			return err
		}
		if len(leftovers) == 0 && (!opts.purgeCRDs || len(crds) == 0) {
			_, _ = fmt.Fprintln(out, "Fathom is not installed; nothing to remove.")
			warnUnservedPolicies(cmd.ErrOrStderr(), unserved)
			return nil
		}
		if len(leftovers) > 0 && !opts.purgeCRDs {
			_, _ = fmt.Fprintf(out, "Fathom is not installed, but %d operator-created object(s) remain from an earlier uninstall; removing them.\n", len(leftovers))
		}
	default:
		return notHelmRefusal(in)
	}
	// From here on the export will be written. A file that is already there
	// is never replaced: it may be the only copy of resources an earlier run
	// deleted. With nothing to remove, above, no file is written, so none is
	// looked for.
	if opts.export != "" {
		if _, err := os.Lstat(opts.export); err == nil {
			return exportExistsError{path: opts.export}.refusal()
		}
	}
	// The preflight runs even when no release namespace is known (a rerun
	// after the release was removed): the cluster-wide cleanup and a purge
	// must not start and then stop part-way on a missing permission.
	ns := in.Namespace
	scope := permissionScope{purgeCRDs: opts.purgeCRDs, deleteNamespace: opts.deleteNamespace && ns != ""}
	if err := preflightPermissions(ctx, f, c, lifecyclePermissions("uninstall", ns, scope)); err != nil {
		return err
	}

	// Everything that needs confirming is gathered before anything changes.
	var resources map[string][]unstructured.Unstructured
	if opts.purgeCRDs {
		if resources, err = fathomResources(ctx, c); err != nil {
			return err
		}
		if err := refuseHeldResources(resources); err != nil {
			return err
		}
	}
	var inv *namespaceInventory
	if opts.deleteNamespace && ns != "" {
		if inv, err = inventoryNamespace(ctx, f, c, ns, in); err != nil {
			return err
		}
	}
	if prompt := confirmationText(opts, resources, inv, ns); prompt != "" && !opts.yes {
		if !f.isTerminal() {
			return refusal{
				Reason: "confirmation-required",
				Detail: "this uninstall deletes data and no terminal is available to confirm it:\n" + prompt,
				Next:   "rerun with --yes",
			}
		}
		if !confirmPrompt(f.stdin, cmd.ErrOrStderr(), prompt) {
			return errors.New("aborted: not confirmed; nothing was changed")
		}
	}
	// Nothing depends on the export until the purge starts. When the command
	// returns before that, it removes the file it wrote, so that the same
	// command can be run again. From the first delete request on, the file
	// is kept whatever happens (files.keep below).
	files := &exportFiles{rename: f.renameFile}
	defer func() {
		removed, failed := files.discard()
		for _, path := range removed {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Removed %s again: the purge had not started, so nothing depends on it.\n", path)
		}
		for _, err := range failed {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Could not remove the export of this run, whose purge had not started: %v. Remove it yourself, or pass another file name to --export next time.\n", err)
		}
	}()
	if opts.export != "" {
		n, err := exportResources(files, opts.export, resources)
		// A file that appeared since the check above: nothing has changed yet.
		if exists := (exportExistsError{}); errors.As(err, &exists) {
			return exists.refusal()
		}
		if err != nil {
			return fmt.Errorf("%w; nothing was deleted", err)
		}
		_, _ = fmt.Fprintf(out, "Exported %d Fathom resource(s) to %s.\n", n, opts.export)
	}

	if in.ManagedBy == managedByHelm {
		if in.pending() {
			_, _ = fmt.Fprintf(out, "Release %s in %s is %s; uninstalling it anyway.\n", in.Release, ns, in.ReleaseStatus)
		}
		if err := rc.Uninstall(ctx, in.Release, ns, opts.timeout); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(out, "Removed release %s from %s.\n", in.Release, ns)
		// Helm deletes in the background; a terminating manager can still
		// reconcile and recreate what we are about to remove.
		if err := waitManagerGone(ctx, f, c, ns, in.Release, opts.timeout); err != nil {
			return err
		}
	}
	n, unserved, err := deleteOperatorCreated(ctx, f, c, in, opts.timeout)
	if err != nil {
		return fmt.Errorf("remove operator-created objects: %w", err)
	}
	_, _ = fmt.Fprintf(out, "Removed %d operator-created object(s).\n", n)
	warnUnservedPolicies(cmd.ErrOrStderr(), unserved)

	if opts.purgeCRDs {
		// The operator could write (a HealthReport, say) until it stopped
		// above, so the purge works from a fresh snapshot, and the export is
		// rewritten if that snapshot holds anything the first one did not.
		final, err := fathomResources(ctx, c)
		if err != nil {
			return err
		}
		// Checked again before the export is rewritten and before any
		// resource is deleted. The release is gone by now, so this is an
		// error and not a refusal, which promises an unchanged cluster.
		if held := heldFinalizers(final); len(held) > 0 {
			return fmt.Errorf("the release is removed but no Fathom resource or CRD was deleted: a finalizer now holds %s\n"+
				"next: %s\nthen run the command again", strings.Join(heldResources(held), ", "), heldNextStep(held))
		}
		if opts.export != "" && !sameResources(resources, final) {
			n, err := exportResources(files, opts.export, final)
			if err != nil {
				return fmt.Errorf("%w; the release is removed but no Fathom resource or CRD was deleted; run the command again", err)
			}
			_, _ = fmt.Fprintf(out, "Re-exported %d Fathom resource(s) to %s: they changed while the operator stopped.\n", n, opts.export)
		}
		resources = final
		// The export is kept from before the first delete request, not
		// from the first delete that reports success: a delete that fails
		// with a timeout, a broken connection or a cancelled context may
		// have been carried out. The line marks the same moment in the log
		// of a run that is interrupted.
		files.keep()
		_, _ = fmt.Fprintf(out, "Purging %d Fathom resource(s) and every fathom.skaphos.io CRD.\n", countResources(resources))
		if err := purgeResources(ctx, f, c, resources, opts.timeout); err != nil {
			if opts.export != "" {
				return fmt.Errorf("%w\n%s holds every resource this run deleted or may have deleted: keep it, and pass another file name to --export when you run the command again", err, opts.export)
			}
			return err
		}
		_, _ = fmt.Fprintf(out, "Deleted %d Fathom resource(s) and every fathom.skaphos.io CRD.\n", countResources(resources))
	} else {
		_, _ = fmt.Fprintln(out, "Kept every Fathom CRD and resource; a later install picks them up.")
	}

	switch {
	case ns == "":
	case opts.deleteNamespace:
		if err := deleteAndWait(ctx, f, c, []client.Object{&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}}, opts.timeout, byName); err != nil {
			return fmt.Errorf("delete namespace %s: %w", ns, err)
		}
		_, _ = fmt.Fprintf(out, "Deleted namespace %s.\n", ns)
	default:
		_, _ = fmt.Fprintf(out, "Kept namespace %s (pass --delete-namespace to remove it).\n", ns)
	}
	return nil
}

// sameResources reports whether two snapshots hold the same objects at the
// same resourceVersions.
func sameResources(a, b map[string][]unstructured.Unstructured) bool {
	versions := func(m map[string][]unstructured.Unstructured) map[string]string {
		out := map[string]string{}
		for kind, items := range m {
			for i := range items {
				key := kind + "/" + items[i].GetNamespace() + "/" + items[i].GetName() + "/" + string(items[i].GetUID())
				out[key] = items[i].GetResourceVersion()
			}
		}
		return out
	}
	va, vb := versions(a), versions(b)
	if len(va) != len(vb) {
		return false
	}
	for key, rv := range va {
		if got, ok := vb[key]; !ok || got != rv {
			return false
		}
	}
	return true
}

// confirmationText describes everything this uninstall would delete that
// needs consent, as one prompt (FR-031, FR-035). Empty means no consent is
// needed.
func confirmationText(opts *uninstallOptions, resources map[string][]unstructured.Unstructured, inv *namespaceInventory, ns string) string {
	var b strings.Builder
	if opts.purgeCRDs {
		_, _ = fmt.Fprintln(&b, "--purge-crds deletes every Fathom CRD and these resources:")
		for _, kind := range purgeKinds {
			_, _ = fmt.Fprintf(&b, "  %-24s %d\n", kind, len(resources[kind]))
		}
		if opts.export == "" {
			_, _ = fmt.Fprintln(&b, "Nothing will be saved; pass --export <file> to keep a copy you can re-apply.")
		}
	}
	if inv != nil {
		if len(inv.Foreign) > 0 {
			_, _ = fmt.Fprintf(&b, "--delete-namespace deletes namespace %s, which also holds objects Fathom did not create:\n", ns)
			for _, e := range inv.Foreign {
				_, _ = fmt.Fprintf(&b, "  %s\n", e)
			}
		}
		if len(inv.Automatic) > 0 && (len(inv.Foreign) > 0 || b.Len() > 0) {
			_, _ = fmt.Fprintf(&b, "  (and objects Kubernetes creates in every namespace: %s)\n", joinEntries(inv.Automatic))
		}
	}
	return b.String()
}

func joinEntries(es []namespaceEntry) string {
	parts := make([]string, len(es))
	for i, e := range es {
		parts[i] = e.String()
	}
	return strings.Join(parts, ", ")
}

func countResources(resources map[string][]unstructured.Unstructured) int {
	n := 0
	for _, items := range resources {
		n += len(items)
	}
	return n
}

// confirmPrompt prints text and asks for a yes.
func confirmPrompt(in io.Reader, w io.Writer, text string) bool {
	_, _ = fmt.Fprint(w, text)
	_, _ = fmt.Fprint(w, "Continue? [y/N] ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}
