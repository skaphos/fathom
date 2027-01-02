<!--
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
-->

# Repository Guidelines

This file is the authoritative briefing for AI coding agents and human
contributors working on Fathom. It is also exposed as `CLAUDE.md`, which is a
symlink to `AGENTS.md`.

## What Fathom Is

Fathom is a Kubernetes operator (`skaphos.io` domain) that reconciles
`HealthCheck` and `ClusterHealth` custom resources, and persists
`HealthReport` history. It is scaffolded with `kubebuilder` (`go.kubebuilder.io/v4`)
and packaged via `operator-sdk` for OLM bundle distribution. See `PROJECT` for
the canonical resource list.

## Project Structure & Module Organization

- `api/v1/`: the stable CRD type definitions for the seven check kinds (`AddonCheck`, `HealthCheck`, `ClusterHealth`, `HealthReport`, `NodeCertificateCheck`, `DNSCheck`, `NodeHealthCheck`), served at `fathom.skaphos.io/v1` only; incompatible changes are forbidden (ADR 0009, `docs/reference/api-versioning.md`). `api/v1alpha1/`: the alpha `AddonDefinition` and `AddonDefinitionBinding` kinds. In both, `zz_generated.deepcopy.go` is produced by `controller-gen`; never hand-edit it.
- `pkg/addondefinition/`: pure validation, grant planning and offline rendering for typed runtime `AddonDefinition`/`AddonDefinitionBinding` resources. Its built-in inventory file is generated; do not hand-edit it.
- `cmd/main.go`: thin entrypoint. Constructs the cobra root command via `internal/app` and runs it.
- `cmd/probe/`: the tiny in-cluster network probe binary (`Dockerfile.probe`).
- `cmd/node-agent/`: the node-agent DaemonSet binary (`Dockerfile.node-agent`); its own dedicated image, never the operator or probe image. `--mode certificates` scans on-disk certificates for `NodeCertificateCheck`; `--mode health` measures filesystem headroom and probes the kubelet and CRI socket for `NodeHealthCheck`.
- `cmd/fathomctl/`: thin entrypoint for the `fathomctl` CLI. Ships as per-platform release archives (`scripts/fathomctl-dist.sh`), never as an image.
- `internal/app/`: cobra/viper plumbing, options parsing, manager construction, controller registration. The unit-testable seam.
- `internal/adapter/runtime/`: bounded runtime scheduling, budgets, transport and compiled snapshot cache. Runtime check conversion lives in `internal/adapter/declarative/`; dedicated reader and authority clients live in `internal/adapter/impersonation/`. Default-off opt-in loading reserves built-in names before controllers start, uses bounded uncached exact-name GETs for provisional stored UID/generation claims, releases nonconflicting names, and clears matching claims after terminal reconciliation plus direct observation; API errors hold only the affected identity and retries recover.
- `internal/cli/`: the `fathomctl` command tree (`ls`, `describe`, `reports`, `run`, `definition`, `version`, `install`, `upgrade`, `uninstall`, `status`), client factory with injectable seams, the kind-descriptor table, and the shared verdict normalisation. Tests are in-package stdlib `testing` over the controller-runtime fake client. Must not import `internal/app`, `internal/adapter`, or `internal/controller`; `scripts/cli_import_boundary_test.go` enforces this.
- `internal/cli/definition*.go`: offline runtime grant rendering, target-release collision inventory, live UID binding and independent drain verification. These commands never install grants or bindings.
- `internal/cli/lifecycle*.go` and `install.go`/`upgrade.go`/`uninstall.go`/`status.go`: the lifecycle verbs. They drive the embedded chart as a Helm release; `lifecycle_helm.go` is the only file that imports Helm, behind the `releaseClient` seam tests replace. CRDs are compared with crdify and applied by the CLI before any rollout; the upgrade path comes from the chart's `upgrade-path.yaml`.
- `deploy/helm/chart.go`: package `helmchart`, embedding `deploy/helm/fathom-operator` so `fathomctl` carries its own release's chart. It sits beside the chart because `go:embed` cannot reach a parent directory.
- `internal/controller/`: reconciler implementations (`AddonCheckReconciler`, `HealthCheckReconciler`, `ClusterHealthReconciler`, `NodeCertificateCheckReconciler`, `NodeHealthCheckReconciler`, `DNSCheckReconciler`, and the namespace-keyed `HealthReportRetentionReconciler` that bounds report history after a check is deleted).
- `internal/controller/addondefinition*_controller.go`: definition and binding lifecycle, eligibility and drain acknowledgement. Runtime work is leader-gated and delegated to a dedicated reader ServiceAccount; status never grants authority.
- `internal/healthreport/`: what the operator and `fathomctl` must agree on about stored reports: the keys that identify a result, and the marks on shortened text. It imports nothing from the operator, so `fathomctl` can use it.
- `internal/nodecert/`: the on-disk X.509 scan engine and the node-agent↔operator wire contract (no Kubernetes-client deps, so the agent binary stays small). Also hosts the report-authenticity bindings and the kind-qualified report naming both node-scoped kinds share.
- `internal/nodehealth/`: the node-local health engine (`statfs` headroom, kubelet `/healthz`, CRI socket dial) and `NodeHealthCheck`'s wire contract, under the same no-Kubernetes-client discipline. Node conditions are graded by the operator, never here.
- `internal/capability/`: the list of capabilities (each writing check kind, active probes, each adapter). Roles, chart data and `docs/reference/capabilities.md` are generated from it. An adapter in `BuiltInAdapters()` needs an entry here.
- `internal/adapter/rbacgen/`: the RBAC generator. `operatorrbac/` splits controller-gen's output by capability and must not import `internal/app`, because `task manifests` runs it before the other generated code exists.
- `config/rbac/`: the core. `config/rbac/capabilities/<id>/` holds the generated roles of one capability. Building `config/rbac` includes those that are on by default.
- `config/`: kustomize overlays, RBAC, CRDs, OLM scaffolding (`config/crd`, `config/manager`, `config/rbac`, `config/manifests`, …).
- `test/e2e/`: Ginkgo suites that run against a Kind cluster.
- `test/utils/`: shared helpers used by the e2e suite.
- `tools/`: pinned tooling launched via `go -C tools tool task ...` (Task, controller-gen, kustomize, setup-envtest, golangci-lint, staticcheck, govulncheck, goimports).
- `hack/boilerplate.go.txt`: SPDX/license header inserted by `controller-gen` into generated Go files.
- `.failed-release-tags.yaml`: release tags whose release failed for good, one reviewed entry each (`tag`, `reason`, `issue`). `scripts/latest-published-release.sh` reads it to pick the baseline for the CRD compatibility gate and the upgrade-path tests; see `RELEASE.md`, "A tag whose release was never published".
- `.specify/`: spec-kit engine — templates, scripts, the project constitution (`.specify/memory/constitution.md`), and integration manifests. Feature specs land in `specs/<NNN>-<short-name>/`.
- `.claude/commands/` and `.claude/skills/`: Claude commands and skills, tracked as shared project tooling. Everything else under `.claude/` — `settings.local.json`, `worktrees/` — stays agent-local and ignored. Anything you add under these two directories is committed by default; keep personal experiments in your user-level `~/.claude` instead.
- `.claude/skills/speckit-*/` and `.agents/skills/speckit-*/`: the spec-kit command skills (`/speckit-specify`, `/speckit-plan`, `/speckit-tasks`, …), vendored from [github/spec-kit](https://github.com/github/spec-kit) once per installed integration (`claude` → `.claude/skills`, `codex` → `.agents/skills`; see `.specify/integration.json`). Regenerate with `specify integration upgrade <agent>` rather than hand-editing — the installer verifies them against the checksums in `.specify/integrations/<agent>.manifest.json`, so a hand-patched skill reports as modified and gets overwritten on the next upgrade. Their upstream copyright is recorded by a scoped override in `REUSE.toml`.
- `speckit-adversarial-review/` (in both skill roots) and `.specify/extensions.yml`: Skaphos-authored additions, not upstream. They are synced from `skaphos-resources/llm_resources/speckit` (skill and `templates/extensions.yml`); update them there and re-copy into every skill root rather than editing them here. `.specify/extensions.yml` is shared by every agent, so a skill it names must exist in every root, or that agent's mandatory hook has nothing to run. `extensions.yml` registers the review as a mandatory `after_implement` hook, so `/speckit-implement` runs an independent adversarial review and writes `specs/<NNN>-<short-name>/adversarial-review.md` before it reports completion. This is workflow assistance, not a CI gate.

## Build, Test, and Development Commands

All workflows are wrapped in tasks; never invoke `controller-gen` / `kustomize`
/ `setup-envtest` directly except via tasks so versions stay pinned.

- `go -C tools tool task --list`: list available tasks.
- `go -C tools tool task fmt`: `goimports -w .` + `go fmt ./...`.
- `go -C tools tool task lint`: regenerates manifests + runs `golangci-lint run ./...`.
- `go -C tools tool task vet`: `go vet ./...`.
- `go -C tools tool task test`: unit tests with envtest, writes `coverage.out`. Excludes `./test/e2e`.
- `go -C tools tool task test:min-k8s`: submits the CRDs, the chart's default objects and the objects the operator creates to an API server at the oldest supported Kubernetes (`ENVTEST_MIN_K8S_VERSION`).
- `go -C tools tool task test-e2e`: spins up a Kind cluster (or reuses one), runs `./test/e2e`, tears it down. Requires `kind` and `docker` on `PATH`. The addon stack is tiered: `E2E_ADDONS=<addon>` installs just the core tier plus that addon and runs only its specs (see `test/e2e/fixtures/README.md`).
- `go -C tools tool task staticcheck`: honnef.co/go/tools `staticcheck ./...`.
- `go -C tools tool task vuln`: `govulncheck ./...`.
- `go -C tools tool task ci`: full local CI (lint, test, staticcheck, vuln, build).
- `go -C tools tool task crd-compat`: diff `config/crd/bases` against the latest published release (crdify) and fail on unsanctioned incompatible schema changes; overrides live in `.crd-compat-allowlist.yaml`. The baseline is confirmed with GitHub (`scripts/latest-published-release.sh`), so an offline run needs it named: `CRD_COMPAT_BASELINE_REF=vX.Y.Z go -C tools tool task crd-compat`.
- `go -C tools tool task verify-upgrade-path`: the `upgrade-path.yaml` history tests against the same baseline; needs the release tags, and offline the same `CRD_COMPAT_BASELINE_REF`. CI runs both in the `crd-compat` job, the only one that fetches tags.
- `go -C tools tool task build`: `go build -o bin/manager cmd/main.go` plus `fathomctl-build` (`bin/fathomctl`, versioned from `git describe`).
- `go -C tools tool task fathomctl-dist VERSION=<x.y.z>`: cross-compile the six `fathomctl` release archives and their checksums into `dist/fathomctl/` (CI runs it on every PR; the release workflow signs and attests the result).
- `go -C tools tool task run`: run the manager from your host against the current kubeconfig context.
- `go -C tools tool task install` / `uninstall`: apply or remove CRDs in the current cluster.
- `go -C tools tool task deploy` / `undeploy`: render and apply the full operator manifests.
- `go -C tools tool task bundle` / `bundle-build` / `bundle-push`: OLM bundle generation and image publishing (requires `operator-sdk`).
- `go -C tools tool task catalog-build` / `catalog-push`: OLM catalog (requires `opm`).

## Configuration Model

Fathom uses **cobra + viper** for runtime configuration. Precedence
(highest → lowest): **command-line flag → environment variable → config file → built-in default**.

- Config file: `--config /path/to/file` (default `/etc/fathom/config.yaml`, typically a mounted ConfigMap). Missing default-path files are ignored; an explicit `--config` whose target is missing is a hard error.
- Environment variables: `FATHOM_*` with dots in the viper key replaced by `_`. Example: `metrics.bind_address` → `FATHOM_METRICS_BIND_ADDRESS`.
- Flags retain their kubebuilder names (`--metrics-bind-address`, `--leader-elect`, …) for backwards compatibility with existing deployment manifests.
- Add new options by extending `Options` in `internal/app/options.go` and the corresponding row in the `bindings()` table; the flag, viper key, env var, and config-file key stay in sync automatically.

## Coding Style & Naming Conventions

- Go version: `go.mod` is the source of truth.
- Formatting: `gofmt` and `goimports` are enforced via `golangci-lint`.
- Naming: standard Go (`PascalCase` exported, `camelCase` unexported). CRD types follow kubebuilder conventions; reconcilers are named `<Kind>Reconciler`.
- File headers: every Go source file (and most non-generated text files) carries the SPDX header at `hack/boilerplate.go.txt` (or its REUSE equivalent). `reuse lint` is enforced in CI.
- Generated files (`zz_generated*.go`, OLM bundle metadata, manifests under `config/`) are produced by tooling — re-run the appropriate task instead of editing them.

## Engineering Guardrails

- Keep cognitive load low: prefer small functions, clear names, early returns, simple control flow over clever abstractions.
- Comment intent (invariants, edge cases, non-obvious tradeoffs), not mechanics.
- Reconciler logic should be idempotent and bounded; honor `spec.timeout` on health checks and never run unbounded work in a `Reconcile` loop.
- Do not introduce cluster-wide RBAC beyond what the operator strictly needs; new permissions must show up under `config/rbac/` via `+kubebuilder:rbac` markers. Each controller declares everything it uses in its own source files, even when another controller already declares it; `internal/app/permissions_envtest_test.go` runs each one on only its own markers. A permission that only one capability needs carries `roleName=manager-<capability>`, one that several need is repeated for each (ADR 0012), and one that is only needed in the operator namespace carries `namespace=system`.
- Keep the `ClusterHealth` external contract stable. It is derived only from `HealthCheck.status` — never from `HealthReport` history.

## Testing Guidelines

- Frameworks: Ginkgo v2 + Gomega for envtest and e2e suites; `testing` (stdlib) for plain unit tests in `internal/app`.
- Unit tests live next to source as `*_test.go`. Suite bootstraps follow `*_suite_test.go`.
- Test-package convention: default to an **external** `_test` package (`package foo_test`) so tests exercise the public API — this is the rule for `pkg/*` and library-style packages (e.g. `pkg/adapter`, `internal/adapter/registry`, `internal/adapter/crdutil`). Use an **in-package** white-box test (`package foo`) only when the test genuinely needs unexported access. The two may coexist in one directory: in `pkg/adapter`, the public contract is tested from `adapter_test` (`adapter_test.go`) while the unexported semver parser is tested in-package (`version_test.go`). Don't add a white-box test just to skip the package qualifier.
- New behavior must ship with direct test coverage. Bug fixes should add a regression test that fails before the fix.
- Prefer table-driven tests for branching logic. Mock injection seams (`managerFactory` in `internal/app/run.go`, the `Setupper` interface for controllers) exist precisely so unit tests don't need envtest.
- `scripts/capability_rbac_test.go` compares what every account of a default install may do with `scripts/testdata/rbac-baseline/`. After a reviewed change, record it with `go test ./scripts -run TestDefaultInstallPermissions -update-rbac-baseline`. The OLM render tests need `operator-sdk` (version in `.tool-versions`); without it they skip locally and fail in CI.
- envtest binaries are managed by `setup-envtest`; CI installs them automatically. Locally the `test` task bootstraps them in `bin/k8s/`.
- The Kubernetes version used for testing (envtest + e2e) must be kept in lockstep with the `k8s.io/*` module versions declared in `go.mod` (and the `sigs.k8s.io/controller-runtime` version). When bumping the client libraries, update these together:
  - `ENVTEST_K8S_VERSION` in `Taskfile.yml`
  - `kindest/node` image in `test/e2e/fixtures/kind-cluster.yaml`
  - `kubernetesVersion` in `docs/.crd-ref-docs.yaml`
  See the comments in `kind-cluster.yaml` and `test/e2e/fixtures/README.md` for the explicit "bump in lockstep" policy. Mismatches can hide API compatibility issues.
- The oldest supported Kubernetes version is `ENVTEST_MIN_K8S_VERSION` in `Taskfile.yml`, tested by `task test:min-k8s`. It is the `k8s.io/*` minor minus two, written `1.N.0` ([ADR 0011](docs/adr/0011-supported-kubernetes-versions.md)), so move it in the same change as the versions above; `scripts/kubernetes_floor_gate_test.go` fails until you do. Change these with it:
  - `kubeVersion` in `deploy/helm/fathom-operator/Chart.yaml`
  - `minKubeVersion` in `config/manifests/bases/fathom.clusterserviceversion.yaml`
  - the versions in `README.md`, `docs/guides/getting-started.md` and `docs/guides/agent-operations.md`
  - the upgrade note in `RELEASE.md` (Minimum Kubernetes version); a release that raises the minimum is never a patch release
  - the versions in the Kubernetes version tests in `internal/cli`
- Coverage gate: `scripts/check-coverage.sh` aggregates `coverage.out` per package against a configurable per-package minimum (`COVERAGE_MIN_DEFAULT`). The gate runs on Linux in CI. Ratchet thresholds upward as coverage improves; do not lower them to make a PR pass.

### Run e2e after major changes

Run `go -C tools tool task test-e2e` against a kind cluster after any change that touches operator runtime behavior. envtest auto-registers schemes and CRDs that real clusters do not — bugs that only surface at reconcile time (SKA-422 apiextensions scheme registration; SKA-423 ESO v1beta1 hardcoding) are caught only by e2e.

For a change scoped to a single addon's adapter, the scoped run
`task test-e2e E2E_ADDONS=<addon>` (core tier + that addon) is sufficient;
shared-surface changes (`internal/app`, `pkg/adapter`, the declarative engine,
controllers, CRD types) still warrant the full stack. CI mirrors this: the
`kind e2e` workflow path-filters the diff and shards addons across parallel
kind clusters (`scripts/e2e-shards.sh`; see `test/e2e/fixtures/README.md`).

Changes that **require** an e2e run before the PR is considered ready:

- `internal/app/run.go` — scheme registration, manager construction.
- `internal/adapter/*/adapter.go` — adapter `Run` and per-family check logic.
- `internal/controller/*` — reconciler bodies and watch wiring.
- `pkg/adapter/*` — adapter contract surface.
- `api/v1/*_types.go` and `api/v1alpha1/*_types.go` — CRD schema changes (for `api/v1`, only compatible additions are permitted at all).
- `internal/probe/*` — probe pod lifecycle / pod-builder changes.
- `internal/nodecert/*`, `internal/nodehealth/*`, and `cmd/node-agent/*` — the on-disk cert scan and node-health engines and the node-agent DaemonSet binary; they read real host paths, the kubelet, and the CRI socket over hostPath/hostNetwork, which only e2e exercises.
- `test/e2e/fixtures/*` — addon stack itself; the fixture change is the test.
- Bumping `ENVTEST_K8S_VERSION`, the `kindest/node` image, or the `kubernetesVersion` used for CRD docs — these must stay aligned with `go.mod` k8s.io modules (see Testing Guidelines).

Changes that **do not** require e2e: test-only edits, comments, docs, CI/tooling, `Taskfile.yml` edits that don't affect runtime, generated files.

If the local toolchain is missing required components (`kind`, `helm`, `helmfile`, a running Docker daemon), say so in the PR's test plan rather than silently skipping. CI integration for this flow is tracked in SKA-417; until that lands, e2e is a contributor-local responsibility.

## Commit & Pull Request Guidelines

- All changes land via pull request. Never push directly to `main`.
- Branch naming uses a change-type prefix:
  - `feature/<short-description>` — new functionality
  - `fix/<short-description>` — bug fixes
  - `chore/<short-description>` — maintenance, deps, tooling
  - `docs/<short-description>` — documentation only
  - `ci/<short-description>` — CI/CD pipeline changes
  - `refactor/<short-description>` — internal restructuring without behaviour change
  - `test/<short-description>` — test-only changes
- Keep PRs focused: one logical change per PR.
- **DCO is mandatory.** Every commit must carry a `Signed-off-by:` trailer (`git commit --signoff`). The CI `dco` job rejects PRs missing trailers on any non-merge commit.
- **Cryptographic signing is encouraged** (`git commit -S -s …`). Configure SSH/GPG signing locally so you can pass `-S` by default.
- Use Conventional Commits on commits that land on `main` so `release-please` can infer the next version:
  - `feat:` → minor bump
  - `fix:` / `perf:` → patch bump
  - `docs:`, `test:`, `ci:`, `chore:`, `refactor:` → no bump by default
  - `!` in the type or a `BREAKING CHANGE:` footer → major bump
- If you squash-merge, the squash commit message must also follow Conventional Commit format.
- PRs should include: summary, motivation, the exact tests/checks that were run with their outcomes, and doc updates (`README.md`, `docs/architecture.md`, the `docs/reference/` pages, `RELEASE.md`) when behavior changes. The CRD API reference (`docs/reference/api.md`) is generated — run `go -C tools tool task docs:api-ref` (enforced by `verify-generated`); never hand-edit it.

## Documentation Expectations

- Update `README.md` for user-visible behavior changes (flags, CRD schema, expected outputs).
- Update `RELEASE.md` when release or packaging behavior changes.
- Update `CONTRIBUTING.md` when contributor workflow changes.
- Update this file (`AGENTS.md`) when project structure, tooling, or expectations for AI agents change.

## When Unsure

- Choose the safer behavior.
- Avoid expanding scope beyond the requested change.
- Match existing patterns (kubebuilder layout, ginkgo specs, task wiring) instead of inventing new ones.

## Graphify

This project has a generated knowledge graph at `graphify-out/` with god nodes, community structure, and cross-file relationships. Treat the artifacts under `graphify-out/` as generated output (do not hand-edit or code-review them).
When the user types `/graphify`, use the installed graphify skill or instructions before doing anything else.

Rules:
- For codebase questions, first run `graphify query "<question>"` when graphify-out/graph.json exists. Use `graphify path "<A>" "<B>"` for relationships and `graphify explain "<concept>"` for focused concepts. These return a scoped subgraph, usually much smaller than GRAPH_REPORT.md or raw grep output.
- Dirty graphify-out/ files are expected after hooks or incremental updates; dirty graph files are not a reason to skip graphify. Only skip graphify if the task is about stale or incorrect graph output, or the user explicitly says not to use it.
- If graphify-out/wiki/index.md exists, use it for broad navigation instead of raw source browsing.
- Read graphify-out/GRAPH_REPORT.md only for broad architecture review or when query/path/explain do not surface enough context.
- After modifying code, run `graphify update .` to keep the graph current (AST-only, no API cost).
