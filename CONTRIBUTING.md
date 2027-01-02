# Contributing Guidelines

Thanks for contributing to Fathom.

## Development Setup

- Go version: see `go.mod`.
- Tool versions: see `.tool-versions` (Go, operator-sdk). Most other tools (golangci-lint, controller-gen, etc.) are pinned in `Taskfile.yml` and invoked via `go run`.
- Kubernetes test + documentation versions must be kept in lockstep with the `k8s.io/*` modules in `go.mod` (see the comments in `test/e2e/fixtures/kind-cluster.yaml`):
  - `ENVTEST_K8S_VERSION` in `Taskfile.yml`
  - `kindest/node` image in `test/e2e/fixtures/kind-cluster.yaml`
  - `kubernetesVersion` in `docs/.crd-ref-docs.yaml`
- The oldest supported Kubernetes version is `ENVTEST_MIN_K8S_VERSION` in `Taskfile.yml`, tested by `go -C tools tool task test:min-k8s`. It is the `k8s.io/*` minor minus two, written `1.N.0` ([ADR 0011](docs/adr/0011-supported-kubernetes-versions.md)), so move it in the same change as the versions above; `scripts/kubernetes_floor_gate_test.go` fails until you do. Change these with it:
  - `kubeVersion` in `deploy/helm/fathom-operator/Chart.yaml`
  - `minKubeVersion` in `config/manifests/bases/fathom.clusterserviceversion.yaml`
  - the versions in `README.md`, `docs/guides/getting-started.md` and `docs/guides/agent-operations.md`
  - the upgrade note in `RELEASE.md` (Minimum Kubernetes version); a release that raises the minimum is never a patch release
  - the versions in the Kubernetes version tests in `internal/cli`
- Run task targets without installing Task globally:
  - `go -C tools tool task --list`

Fathom is scaffolded with operator-sdk (go/v4 plugin) for OLM bundle support.
Kubernetes tooling (controller-gen, kustomize, setup-envtest) is pinned and
invoked via `go run`. `operator-sdk`, `opm`, `kind`, `kubectl`, and `docker`
must be on `PATH` when you run the corresponding tasks.

## Branching and Commits

- Create focused branches from `main`.
- Keep commits small and scoped.
- Use DCO sign-offs on every commit:
  - `git commit --signoff ...`
  - Required trailer format: `Signed-off-by: Your Name <you@example.com>`
- Use Conventional Commits on commits that land on `main`:
  - `feat:` -> minor
  - `fix:` / `perf:` -> patch
  - `docs:`, `test:`, `ci:`, `chore:`, `refactor:` -> no bump by default
- If you use squash merges, the final squash commit message must also follow
  Conventional Commit format.

## Coding Standards

- Follow Go conventions and keep code readable.
- Keep REUSE metadata valid:
  <!-- REUSE-IgnoreStart -->
  - Source files should include SPDX headers (`SPDX-License-Identifier: MIT`).
  <!-- REUSE-IgnoreEnd -->
  - Use `reuse lint` to validate licensing metadata.
- Format code:
  - `go -C tools tool task fmt`
- Lint code:
  - `go -C tools tool task lint`

## Testing

Run before opening a PR:

- `go -C tools tool task test`
- `go -C tools tool task staticcheck`
- `go -C tools tool task vuln`

Or run full local CI:

- `go -C tools tool task ci`

End-to-end tests (`task test-e2e`) require a local `kind` cluster and Docker.

## Pull Requests

PRs should include:

- Summary of what changed
- Why the change is needed
- Testing performed (commands and results)
- Docs updates when behavior changes (`README.md`, `docs/architecture.md`, and the `docs/reference/` pages)

## Safety Expectations

- Check handlers must honor `spec.timeout` and run bounded work.
- Do not introduce cluster-wide RBAC beyond what the operator needs.
- Keep the `ClusterHealth` external contract stable; derive it only from
  `HealthCheck.status` (never from `HealthReport` history).
