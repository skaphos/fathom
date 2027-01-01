<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Contract: fathomctl Evidence Output

Without `--evidence`, `fathomctl run` is unchanged.

## `--evidence`

```text
fathomctl run (<kind>/<name> | --all | -l <selector>) --evidence [--wait] [--timeout <d>] [-o json|yaml]
```

- Resolves targets as today, including the sources of a `HealthCheck` or
  `ClusterHealth`, and asks for confirmation above ten checks.
- Creates one `CheckRun` per target, with the UID and generation it just read.
  `timeout` is `--timeout`, or today's estimate plus the gap.
- A target of a kind that is not supported yet is reported as `NotRequested`.
- Prints each request's name to stderr before waiting, so an interrupted
  pipeline can still find the record.
- `--wait` polls with `get` until there is an outcome, or until the request's
  deadline plus 30 seconds.
- Never writes the annotation, and never reads `lastRunTrigger`, `lastResult` or
  a `HealthReport`.
- If the kind is not served, it fails before creating anything. If a request
  has no status after 60 seconds, it warns that no operator may be serving
  requests, and keeps waiting. Waiting reasons such as `VerifyingPolicy` are
  printed to stderr.
- `AuthorizationNotEnforced` is reported with the operator's message, which says
  whether to ask again. The command does not retry by itself.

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
| `NotRequested` | Skipped, unsupported or refused at creation | Absent; `error` says why |
| `Unreadable` | Created, but deleted or not readable | Absent; `name` and `uid` given |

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
| Required check missing | No result for it | Blocked |
| Empty selection | `results` is empty | Blocked |
| Required family skipped | Family `state=Skipped` | Blocked |
| Required family did not run | Family `state=NotReported`, or absent | Blocked |
| Required target skipped | Target `result=Skipped`, whatever the family's state | Blocked |
| Required target missing beside healthy siblings | No entry, `omittedTargets=0` | Blocked: missing |
| Required target may have been left out | No entry, `omittedTargets>0` | Blocked: unproven |
| Failure, error or unknown on a required item | `result` of the target or family | Blocked |
| Warning | `result=Warn`, nothing blocked | Review, or pass, as the caller chooses |
| Advisory check | Declared as such in the policy | Reported, never blocks |

Blocked outranks review, which outranks pass.

The #424 specification must settle:

- Whether a target's `Fail` blocks when its family is `Pass` through a ratio
  threshold. The record shows both.
- How a policy names targets. `apiVersion` can change when an add-on is
  upgraded, so matching should ignore it unless asked.
- That `--policy` implies `--evidence --wait`.
- Checks with more than 1000 targets. The best results are left out first, so a
  required healthy target is the likeliest to be unproven.
