<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Contract: Who May Request a Run

## Permissions

A request for check `<check>` in slot `<slot>` is an object named
`addoncheck.<check>.<slot>`. The schema refuses any other name for it. To let
someone run a check, grant the object's name:

| To… | Grant |
| --- | --- |
| Request a run | `create` and `patch` on `checkruns`, with `resourceNames` |
| Read the result | `get` on the same names |
| Free the slot before the window ends | `delete` on the same names |
| Look up the check's UID | `get` on the check, with `resourceNames` |

Both `create` and `patch` are needed, and the request must be a server-side apply.
An ordinary create, a `POST`, has no name in its URL, so RBAC cannot match
`resourceNames` and refuses it. That is the case the Kubernetes documentation
describes. An apply has the name in its URL, and the API server authorizes the
creation with that name ([research.md](../research.md) R5).

The whole name has at most 253 characters. With a slot of 40, the check's name can
have at most 201.

### What each verb allows

| Verb on `checkruns` | With `resourceNames` (a delegate) | Without (a person) |
| --- | --- | --- |
| `create` with `patch` | Request a run under the granted names, by apply | As the next two rows |
| `create` | Nothing alone | Request any `AddonCheck` in the namespace, in any number, by an ordinary create. Can take a name that a delegate was granted, which blocks that slot |
| `patch`, `update` | Change metadata on its own requests. On some clusters this is enough to have its own records removed (see below) | Do that to **everyone's** records, or pin them with a finalizer |
| `delete`, `deletecollection` | `delete`: remove its own requests and records | Remove **everyone's** |
| `get` | Read its own records | Read everyone's |

No verb on `checkruns` changes a request's `spec` or a record's `status`.

- A delegate needs `create`, `patch` and `get`, and usually `delete`, always with
  `resourceNames`.
- A person who may run any check needs `create` and `get`, and no more.
  `fathomctl run --evidence` without `--slot` uses only these.
- **Never give automation any of these without `resourceNames`**, and give nobody
  `patch`, `update` or `delete` without them, except to administer the records.

## Minimal installation

Needs the `check-runs` capability. One service account, one check, one slot:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: run-coredns-check, namespace: fathom-system}
rules:
- apiGroups: [fathom.skaphos.io]
  resources: [checkruns]
  resourceNames: [addoncheck.coredns.release]
  verbs: [create, patch, get, delete]
- apiGroups: [fathom.skaphos.io]
  resources: [addonchecks]
  resourceNames: [coredns]
  verbs: [get]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {name: run-coredns-check, namespace: fathom-system}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: run-coredns-check}
subjects:
- {kind: ServiceAccount, name: release, namespace: pipelines}
```

Give each pipeline its own slot, and a pipeline that overlaps with itself one per
job. Do not also bind `fathomctl-runner-role`: its `patch` permits spec edits.

**Whether to grant `delete`.** Grant it to a pipeline that uses its slot again within
the window. It can then remove its own record, but not change it or touch another
slot's, and a missing record blocks rather than passes. Without `delete` it needs as
many slots as requests expected in the window. Leaving `delete` out avoids accidents,
but prevents removal only on clusters that run a certain admission plugin
([research.md](../research.md) R5). If records must outlive the delegate's wishes, run
a collector ([checkrun-api.md](checkrun-api.md#archiving)) under another identity.

## Shipped roles

| Role | Change |
| --- | --- |
| `fathomctl-viewer-role` | Gains `get`, `list`, `watch` on `checkruns` |
| `fathomctl-runner-role` | Gains the same reads, so it stays a superset of the viewer. It creates no requests |

Fathom ships no role that creates requests, because a useful one names your
checks, and none that writes their status.

## Revocation

| Action | Effect |
| --- | --- |
| Remove the grant | New requests are refused once the API servers see the change |
| Requests stored before that | Still run. At most one per name |
| Delete an unfinished request | It is not started. An evaluation already running completes, and nothing is recorded for it |

The names tell an administrator which requests to delete.

## Audit

The API server's audit log is the record of who asked. A request is a `patch` on
`checkruns` with the response code 201. The name in the entry carries the check
and the slot, so level `Metadata` is enough. Level `RequestResponse` adds the UID,
which ties an entry to a record when a slot is used again:

```yaml
- level: RequestResponse
  verbs: [create, patch, delete]
  resources: [{group: fathom.skaphos.io, resources: [checkruns]}]
```

Without access to the audit log, the slot says which delegate asked, as long as
each has its own.

## Operator permissions

All belong to the `check-runs` capability and go away with it.

| Resource | Verbs | Why, and why not less |
| --- | --- | --- |
| `checkruns` | `get`, `list`, `watch` | Requests may be in any namespace that has checks |
| `checkruns` | `delete` | Retention |
| `checkruns/status` | `patch` | Writes the record. No `create`, `patch` or `update` on `checkruns`: the operator never makes or changes a request |
