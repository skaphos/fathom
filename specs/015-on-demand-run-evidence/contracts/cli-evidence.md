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

- Resolves targets as today and asks for confirmation above ten checks. The caller
  needs the reads that the chosen selection needs: a named `AddonCheck` needs only
  `get` on it; `--all`, `-l`, `HealthCheck` and `ClusterHealth` need what they need
  today. The minimal role supports named `AddonCheck`s only.
- Refuses a `ClusterHealth` whose `status.children` holds fewer than its
  `matchedCount`, before creating anything.
- Creates one `CheckRun` per target by server-side apply, with the UID and
  generation it just read and a fresh `requestID`. Without `--slot` it uses a
  random slot, which needs unrestricted `create`. Delegates pass the slot they were
  granted.
- With `--slot`, if the name is taken by a request that is finished, or more than
  30 seconds past its deadline, deletes it first, with its UID as a precondition.
  The second case frees a slot that no operator has answered. Otherwise, or if it
  may not delete, the target is `NotRequested` and says that the slot is in use.
- If check and slot do not fit into a name of 253 characters, the target is
  `NotRequested` and says how long the slot may be.
- A target of a kind that is not supported yet is `NotRequested`.
- `--timeout` must be between 10 seconds and 24 hours, and is checked before
  anything is created. The default is three times today's estimate for the check
  plus 30 seconds, at most 24 hours: one evaluation that may already be running,
  the gap after it, and its own. Waiting for a free worker can take longer; then
  the request ends `TimedOut`, and `--timeout` is the answer.
- Prints each request's name and UID to stderr before waiting, so an interrupted
  pipeline can still find the record.
- `--wait` polls with `get` until there is an outcome, or until the request's
  deadline plus 30 seconds. It compares the UID on each read.
- Never writes the annotation, and never reads `lastRunTrigger`, `lastResult` or
  a `HealthReport`.
- If the kind is not served, it fails before creating anything. If a request
  has no status after 60 seconds, it warns that no operator may be serving
  requests, and keeps waiting. Waiting reasons are printed to stderr.

## Output

```json
{
  "schemaVersion": "fathomctl.run.evidence/v1alpha1",
  "results": [
    {
      "target": "addoncheck/fathom-system/coredns",
      "via": ["healthcheck/fathom-system/coredns", "healthcheck/team-a/dns"],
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

`via` lists every selected object that led to the target. Today's output, which
keeps only the first, does not change.

| `state` | Meaning | `run` |
| --- | --- | --- |
| `Finished` | The record has an outcome | Present |
| `Unfinished` | No outcome when the command stopped | As last read |
| `NotRequested` | Skipped, unsupported, slot in use, or refused at creation | Absent; `error` says why |
| `Unreadable` | Created, but deleted, replaced or not readable | Absent; `name` and `uid` given |

`run` is the unmodified resource, and its `metadata.uid` takes the place of the
token. An empty selection is an error and prints no results. New fields may be
added under this version; a changed meaning changes the version.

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
| Required check missing | In neither `target` nor `via` of any result | Blocked |
| Empty selection | `results` is empty | Blocked |
| Required family skipped | Family `state=Skipped` | Blocked |
| Required family did not run | Family `state=NotReported`, or absent | Blocked |
| Required target skipped | Target `result=Skipped`, whatever the family's state | Blocked |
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
