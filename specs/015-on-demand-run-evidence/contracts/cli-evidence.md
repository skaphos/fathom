<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Contract: fathomctl Evidence Output

Without `--evidence`, `fathomctl run` is unchanged.

## `--evidence`

```text
fathomctl run (<kind>/<name> | --all | -l <selector>) --evidence [--slot <name>] [--wait] [--timeout <d>] [-o json|yaml]
```

- Resolves targets as today and asks for confirmation above ten checks, except
  that it refuses a `ClusterHealth` before creating anything. Its status lists what
  the operator last selected, at most 100, so a complete and current selection
  cannot be proven from it. Name the checks, or use `-l`.
- The caller needs the reads that the selection needs: `get` on a named
  `AddonCheck`; also `get` on the `HealthCheck` when that is named; `list` for
  `--all` and `-l`. The minimal role supports named `AddonCheck`s only.
- Creates one `CheckRun` per target, with the UID and generation it just read and a
  fresh `requestID`. Without `--slot` it uses a random slot and an ordinary create.
  With `--slot` it uses server-side apply, as a grant by name needs. The verbs are in
  [authorization.md](authorization.md#what-each-verb-allows).
- `--dry-run` works as today: it prints the targets, and creates and deletes
  nothing.
- With `--slot`, if the name is taken by a request that is finished, or more than
  30 seconds past its deadline, deletes it first, with its UID as a precondition.
  The second case frees a slot that no operator has answered. Otherwise, or if it
  may not delete, the target is `NotRequested` and says that the slot is in use.
- If check and slot do not fit into a name of 253 characters, the target is
  `NotRequested` and says how long the slot may be.
- A target of a kind that is not supported yet is `NotRequested`.
- `--timeout` must be between 10 seconds and 24 hours, and is checked before
  anything is created. The default is three times what `run --wait` estimates for
  the same selection, plus 30 seconds, at most 24 hours: one evaluation that may
  already be running, the gap after it, and its own. If that is not enough, the
  request ends `TimedOut`; use `--timeout`.
- Prints each request's name and UID to stderr before waiting, so an interrupted
  pipeline can still find the record.
- `--wait` polls with `get` until there is an outcome, or until the request's
  deadline plus 30 seconds. It compares the UID on each read.
- Never writes the annotation, and never reads `lastRunTrigger`, `lastResult` or
  a `HealthReport`.
- If the kind is not served, it fails before creating anything. If a request
  has no status after 90 seconds, it warns that no operator may be serving
  requests, and keeps waiting. A runtime-backed check can take a minute to start
  after the operator does (#461). Waiting reasons are printed to stderr.

## Output

```json
{
  "schemaVersion": "fathomctl.run.evidence/v1alpha1",
  "results": [
    {
      "target": "addoncheck/fathom-system/coredns",
      "via": "healthcheck/fathom-system/coredns",
      "state": "Finished",
      "run": { "apiVersion": "fathom.skaphos.io/v1alpha1", "kind": "CheckRun", "…": "…" }
    },
    {
      "target": "dnscheck/fathom-system/cluster-dns",
      "state": "NotRequested",
      "error": "DNSCheck does not support --evidence yet"
    }
  ]
}
```

| `state` | Meaning | `run` |
| --- | --- | --- |
| `Finished` | The record has an outcome | Present |
| `Unfinished` | No outcome when the command stopped | As last read |
| `NotRequested` | Skipped, unsupported, slot in use, or refused at creation | Absent; `error` says why |
| `Unreadable` | Created, but deleted, replaced or not readable | Absent; `name` and `uid` given |

`run` is the unmodified resource, and its `metadata.uid` takes the place of the
token. An empty selection prints the envelope with `results: []` and exits `1`.
New fields may be added under this version; a changed meaning changes the version.

## Exit code

`0` when every result is `Finished`, `Completed`, and `Pass`, `Warn` or
`Skipped`. Otherwise `1`. Without `--wait`, `0` when every request was created.
Coverage does not affect it: judging coverage is #424's job.

## What #424 builds on this

#424 adds a policy and a `qualification` object to this envelope, and needs
nothing else from the operator. Each of its criteria can be decided from
`results`:

| #424 must detect | Read from | Strict result |
| --- | --- | --- |
| Evidence unavailable, incomplete, failed or timed out | `state` is not `Finished`, or `outcome` is not `Completed` | Blocked |
| Required check missing | No result with that `target` | Blocked |
| Empty selection | `results` is empty | Blocked |
| Required family skipped | Family `state=Skipped` | Blocked |
| Required family did not run | Family `state=NotReported`, or absent | Blocked |
| Required target skipped, or partly skipped | Target `skipped` above 0, whatever its `result` | Blocked |
| Required target missing beside healthy siblings | No entry, `omittedTargets=0` | Blocked: missing |
| Required target may have been left out | No entry, `omittedTargets>0` | Blocked: unproven |
| Only an aggregate covers the required target | No entry of its own, one with `aggregate=true` for its family and kind | Blocked: unproven |
| Failure, error or unknown on a required item | `result` of the target or family | Blocked |
| Warning | `result=Warn`, nothing blocked | Review, or pass, as the caller chooses |
| Advisory check | Declared as such in the policy | Reported, never blocks |

Blocked outranks review, which outranks pass.

#424 must judge the records in this document. It must never look one up by name:
a name can hold a different request a moment later. The pipeline also trusts whoever
administers the checks' namespace (see the trust boundary in
[spec.md](../spec.md#trust-boundary)).

The #424 specification must settle:

- Whether a target's `Fail` blocks when its family is `Pass` through a ratio
  threshold. The record shows both.
- How a policy names targets. `apiVersion` can change when an add-on is
  upgraded, so matching should ignore it unless asked.
- That `--policy` implies `--evidence --wait`.
- Checks with more than 1000 targets. The best results are left out first, so a
  required healthy target is the likeliest to be unproven.
