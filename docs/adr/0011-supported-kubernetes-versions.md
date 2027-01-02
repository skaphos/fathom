<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->
# ADR 0011: Adopt the Skaphos Kubernetes version support window

- **Status:** Accepted
- **Date:** 2027-01-01
- **Deciders:** Shawn Stratton
- **Tracking:** skaphos/fathom#445
- **Applies from:** release 1.0.0
- **Adopts:** the Skaphos decision
  [Kubernetes version support window](https://github.com/skaphos/skaphos-resources/blob/main/DECISIONS/0002-kubernetes-version-support.md)
  and its
  [standard](https://github.com/skaphos/skaphos-resources/blob/main/standards/kubernetes-version-support.md)
  (organization-internal)

## Context

Skaphos components support the Kubernetes minor version they are built and
tested against and the two before it. Three minor versions is what upstream
Kubernetes itself maintains, so clusters much older than that no longer receive
fixes, and CI can only vouch for a bounded range. The range counts from the
version a component is tested on, not from the newest upstream release, so that
nobody claims a version before it has been tested.

Fathom's Helm chart accepted Kubernetes 1.27 and later, which nobody had
tested. Installing everything Fathom ships and creates with envtest, one
version at a time, gave this result:

| Kubernetes | CRDs | `ValidatingAdmissionPolicy` v1 | Node claim in ServiceAccount tokens |
| --- | --- | --- | --- |
| 1.27, 1.28 | `DNSCheck` and `NodeHealthCheck` rejected | not served | missing |
| 1.29 | `DNSCheck` rejected | not served | missing |
| 1.30 | `DNSCheck` rejected | works | present |
| 1.31 to 1.38 | all nine install | works | present |

`DNSCheck` validation calls the CEL function `isIP`, which a CRD can use from
1.31. The node checks need the admission policy and the node claim to
authenticate reports.

## Decision

Fathom adopts the Skaphos rule without deviation.

- **Range.** Fathom is built against the 1.37 client libraries, so 1.0.0
  supports 1.35, 1.36 and 1.37.
- **Where the minimum is set.** `ENVTEST_MIN_K8S_VERSION` in `Taskfile.yml`.
  The chart, the OLM bundle and the docs are checked against it, and it is
  checked against the `k8s.io/*` minor in `go.mod`. `fathomctl` reads the
  minimum from the chart it embeds.
- **What CI tests.** On 1.35, that an API server accepts the CRDs, the chart's
  default objects and the objects the operator creates; it has no nodes, so
  nothing runs there. On 1.37, the end-to-end suite. Nothing tests 1.36.

## Consequences

- Clusters on 1.31 to 1.34 that run Fathom 0.7.0 cannot move to 1.0.0 until
  Kubernetes is upgraded, although everything Fathom installs is accepted
  there. The installed release keeps running.
- A dependency update that moves the client libraries to a new Kubernetes minor
  also drops the oldest supported version, so it cannot ship in a patch
  release.
- `install.yaml` and other kustomize installs have no version check. There the
  range is documented but not enforced.
- The `DNSCheck` rules keep `isIP`. Replacing it would gain only 1.30, and
  would risk changing what the stable `v1` API accepts (ADR 0009).
