<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Contract: Who May Request a Run

## Permissions

| To… | Grant |
| --- | --- |
| Create requests | `create` on `checkruns` |
| Run a check | `run` on `addonchecks`, with `resourceNames` to name checks |
| Look up the check's UID | `get` on the same check |
| Read results | `get` on `checkruns` |

`run` is a verb that only Fathom's policy tests. It gives no access to the check
itself. Roles that grant `*` on `addonchecks` include it; their holders can edit
the check anyway.

## Minimal installation

Needs the `check-runs` capability. One service account, one check:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: run-coredns-check, namespace: fathom-system}
rules:
- apiGroups: [fathom.skaphos.io]
  resources: [checkruns]
  verbs: [create, get]
- apiGroups: [fathom.skaphos.io]
  resources: [addonchecks]
  resourceNames: [coredns]
  verbs: [get, run]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {name: run-coredns-check, namespace: fathom-system}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: run-coredns-check}
subjects:
- {kind: ServiceAccount, name: release, namespace: pipelines}
---
apiVersion: v1
kind: ResourceQuota
metadata: {name: check-runs, namespace: fathom-system}
spec:
  hard: {count/checkruns.fathom.skaphos.io: "600"}
```

The quota protects the cluster from a flood of objects. Allow at least 530 per
check that can be run: 500 records, 10 unfinished and 20 refused. A lower quota
blocks requests before Fathom's limits do. It does not stop one requester from
using up a check's limit for the others.

Do not also bind `fathomctl-runner-role`: its `patch` permits spec edits.

## Shipped roles

| Role | Change |
| --- | --- |
| `fathomctl-requester-role` | New. `create` and `get` on `checkruns`; `get`, `list` and `run` on `addonchecks`. Bind it with a RoleBinding |
| `fathomctl-viewer-role` | Gains `get`, `list`, `watch` on `checkruns` |
| `fathomctl-runner-role` | Unchanged |

There is no `CheckRun` editor or admin role. Requests are immutable, and records
belong to the operator.

## Admission policy

`fathom-checkrun-authorization`, a cluster-scoped `ValidatingAdmissionPolicy` and
binding that the operator creates and keeps correct. `failurePolicy: Fail`,
action `Deny`.

| Applies to | Rule |
| --- | --- |
| `CREATE checkruns` | The requester holds `run` on `addonchecks/<checkRef.name>` in the request's namespace, tested through `authorizer` |
| `CREATE`, `UPDATE checkruns` | No finalizers. No owner references |
| `CREATE`, `UPDATE checkruns` | At most 16 labels. At most 8 annotations of at most 1024 characters each |
| `UPDATE checkruns/status` | The user is the operator's own account |

A refusal names the check, the verb `run` and the namespace.

How the operator knows that the policy was in force is in
[research.md](../research.md) R6. What a requester sees:

- While it verifies, for about 30 seconds, requests wait with the reason
  `VerifyingPolicy`. They then end `Rejected` with `AuthorizationNotEnforced`,
  and the message says to ask again now.
- This happens when the capability is first enabled, when the policy or its
  binding was changed, and after an operator upgrade that changes the policy. It
  does not happen on a restart or a change of leader.
- On first enable, records left from before must be deleted
  ([operations.md](operations.md)). Until then requests are refused, and the
  message says so.

## Revocation

| Action | Effect |
| --- | --- |
| Remove `run`, or the binding | New requests are refused once the API servers see the change |
| Requests accepted before that | Still run. The right is tested at creation |
| Delete an unfinished request | It is not started. An evaluation already running completes, and nothing is recorded for it |

To revoke at once, remove the binding, then delete the identity's unfinished
requests. The audit log says which they are.

## Audit

The API server's audit log is the record of who asked. Each request is one
`create` on `checkruns` with the user, groups, source address and time. Level
`Metadata` is enough for who and when. Level `RequestResponse` adds the generated
name, the UID and the check, which is needed to match an entry to a record made
with `generateName`. Requests are small, so that level is cheap here:

```yaml
- level: RequestResponse
  verbs: [create]
  resources: [{group: fathom.skaphos.io, resources: [checkruns]}]
```

Changes to who may run are changes to Roles and RoleBindings.

## Operator permissions

All belong to the `check-runs` capability and go away with it.

| Resource | Verbs | Why, and why not less |
| --- | --- | --- |
| `checkruns` | `get`, `list`, `watch` | Requests may be in any namespace that has checks |
| `checkruns` | `delete` | Retention |
| `checkruns/status` | `update`, `patch` | Writes the record. No `create` or `update` on `checkruns`: the operator never makes or changes a request |
| `validatingadmissionpolicies` and bindings | `create`, `get`, `update` | Shared with the node checks under spec 016's rule, so it works without them. `update` also covers the dry run. Read live, so no `list` or `watch`. `get` and `update` are limited to this policy's name, as #432 asks; RBAC cannot limit `create` |
