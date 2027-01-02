# Release Process

Fathom releases via stock Release Please on `main`
(`.github/workflows/release-please.yml`) and a tag-triggered publish workflow
(`.github/workflows/release.yml`) that builds and pushes the operator, probe,
node-agent, bundle, and catalog images plus the Helm chart to GHCR.

## Prerequisites

- Push access to `main`.
- The `skaphos-release-bot` GitHub App must be installed with `RELEASE_BOT_CLIENT_ID`
  (repo/org variable) and `RELEASE_BOT_PRIVATE_KEY` (secret) configured. The
  Release Please workflow mints a short-lived app token from these to open the
  release PR and push the release tag. This is not optional: a tag pushed by the
  default `GITHUB_TOKEN` does **not** trigger other workflows, so the app-token
  tag push is what cascades into `release.yml`.
- CI is green on `main`.
- Images publish to `ghcr.io/skaphos/fathom-operator`,
  `ghcr.io/skaphos/fathom-probe`, `ghcr.io/skaphos/fathom-node-agent`,
  `ghcr.io/skaphos/fathom-operator-bundle`, and
  `ghcr.io/skaphos/fathom-operator-catalog`. The release workflow authenticates
  with the built-in `GITHUB_TOKEN` and requires `packages: write`. The
  publishing actor must have permission to push to the `skaphos` GHCR namespace.

## 1. Land Releasable Commits on `main`

Release Please maintains the release PR from commits merged to `main`.

- Use Conventional Commits so Release Please can compute the next version.
- `feat:` -> minor
- `fix:` / `perf:` -> patch
- `docs:`, `test:`, `ci:`, `chore:`, `refactor:` -> no bump by default
- Squash-merged PRs must also have a Conventional Commit title.

## 2. Run Local Release Checks

- `go -C tools tool task ci`

## 3. Review and Merge the Release PR

When Release Please detects releasable commits, it opens or updates a release
PR. Review the changelog and version bump, then merge when correct. Merging
creates the `vX.Y.Z` tag. Do not edit the release PR title when merging: the
release workflow accepts only the exact `chore(main): release X.Y.Z` subject, so
an edited title means the release is not published.

The merge publishes the tag and nothing else. The release workflow first waits
for CI and e2e to pass on the release commit, so expect the release about an
hour later (see [CI and e2e must pass first](#ci-and-e2e-must-pass-first)).

### Upgrade-path upkeep

`deploy/helm/fathom-operator/upgrade-path.yaml` ships in the chart and is
embedded in every `fathomctl`; `fathomctl upgrade` reads it to find sanctioned
incompatible CRD changes and stops. Before merging the release PR:

- If the release sanctions any incompatible CRD change (an entry in
  `.crd-compat-allowlist.yaml` reported as `SANCTIONED` by
  `go -C tools tool task crd-compat`), the file must have exactly one entry
  for the release's version (no leading `v`), listing each change as
  `sanctioned[]` with `crd`, `path`, `reason` and `issue`. `reason` and
  `issue` are shown verbatim in `fathomctl` plans and refusals.
- Decide `stop`. Set `stop: true` when existing resources need this
  release's operator to migrate them before a later schema accepts them;
  `fathomctl` then refuses to upgrade across the release and points users at
  this release's `fathomctl` first. Otherwise leave it `false`.
- Never edit or remove an entry for a released version, and never change
  `floor`: later `fathomctl` releases rely on every earlier entry.

`scripts/upgrade_path_gate_test.go` (run by `go -C tools tool task test`, so
also by `ci`) enforces this: the file is well formed with strictly increasing
versions; released entries and `floor` are unchanged against the latest
published release; every `SANCTIONED` crd-compat finding has a matching entry
among the unreleased entries, of which there is at most one; and in a release
PR the unreleased entry carries the version being cut.

The checks against the latest published release need the release tags. In CI
only the `crd-compat` job fetches them, so they run there
(`go -C tools tool task verify-upgrade-path`) and are skipped in the `Test`
job. The compatibility gates block a merge: the required `Build` check fails
unless the `crd-compat` job succeeded. "Latest published release" means the highest final release tag that is
published and not listed as failed, not the highest tag; see
[A tag whose release was never published](#a-tag-whose-release-was-never-published).

## 4. Tag-Triggered Publish

Tag creation triggers `.github/workflows/release.yml`, which:

1. In a read-only `checks` job, runs `scripts/check-release-commit.sh` and
   stops unless the tagged commit is a release commit on `main` (see
   [Who can trigger a release](#who-can-trigger-a-release)). Then runs
   `scripts/check-release-ci.sh`, which waits for the CI and e2e runs of that
   commit and stops unless both passed (see
   [CI and e2e must pass first](#ci-and-e2e-must-pass-first)). The `release`
   job, which does everything below, starts only when this job has passed.
2. Runs both scripts again on the `release` job's own checkout, before
   anything is built, pushed or signed. They run again because re-running a
   failed `release` job does not re-run a `checks` job that passed. Here
   `scripts/check-release-ci.sh` gives up after five minutes: the `checks` job
   has done the waiting.
3. Builds and pushes the operator image (`fathom-operator:vX.Y.Z`) to GHCR as a
   multi-arch manifest (`linux/amd64`, `linux/arm64`) via `docker buildx`.
4. Builds and pushes the probe image (`fathom-probe:vX.Y.Z`) to GHCR as a
   multi-arch manifest (`linux/amd64`, `linux/arm64`) via `docker buildx`.
5. Builds and pushes the node-agent image (`fathom-node-agent:vX.Y.Z`) to GHCR
   as a multi-arch manifest (`linux/amd64`, `linux/arm64`) via `docker buildx`.
6. Generates `dist/install.yaml` from `config/default`, and `dist/crds.yaml`,
   the CRDs alone, from `config/crd`.
7. Builds and pushes the OLM bundle image.
8. Builds and pushes the OLM catalog image (via `opm`).
9. Packages and pushes the Helm chart to `oci://ghcr.io/skaphos/charts`.
10. Cross-compiles the `fathomctl` CLI for `linux`, `darwin`, and `windows` on
   `amd64` and `arm64` (`scripts/fathomctl-dist.sh` via the `fathomctl-dist`
   task) into one archive per platform plus
   `fathomctl_X.Y.Z_checksums.txt`. The CLI is a client tool and ships as
   archives only; it is never published as a container image. The "Build
   fathomctl release archives" step passes the digests of the operator, probe
   and node-agent images pushed in steps 3–5 as `FATHOM_OPERATOR_DIGEST`,
   `FATHOM_PROBE_DIGEST` and `FATHOM_NODE_AGENT_DIGEST`; the script rejects a
   value that is not a `sha256:` digest, and rejects one or two digests (all
   three or none, so a release never ships tag-pinned by accident), and links all three into the binary,
   so `fathomctl install` and `upgrade` deploy this release's images by
   digest. A binary built without them is a development build that installs
   by tag.
11. Generates one SPDX SBOM per platform for the operator, probe, and
   node-agent images (six in all) with `scripts/generate-sboms.sh`, each from
   the platform's immutable manifest digest. Attests each SBOM to the platform
   digest it describes (`actions/attest`) and pushes that attestation to GHCR
   next to the image. Both happen before the images are signed, so an SBOM
   failure leaves no signed image.
12. Signs every published image and the chart with keyless cosign signatures and
   records SLSA build provenance (`actions/attest-build-provenance`) for the
   operator image, probe image, node-agent image, OLM bundle, OLM catalog, and
   Helm chart. Signs the `fathomctl` checksums file with `cosign sign-blob`
   (bundle `fathomctl_X.Y.Z_checksums.txt.sigstore.json`) and records build
   provenance for every `fathomctl` archive, `install.yaml`, `crds.yaml`, and
   the SBOM files.
13. Creates a GitHub Release with `dist/install.yaml`, `dist/crds.yaml`, the
   SBOMs, and the `fathomctl` archives, checksums, and signature bundle
   attached, plus auto-generated release notes.
14. In a follow-up `verify-public` job, runs `scripts/check-ghcr-public.sh`
   against `fathom-operator`, `fathom-probe`, `fathom-node-agent`,
   `charts/fathom-operator`, `fathom-operator-bundle`, and
   `fathom-operator-catalog` and fails the release if any of them cannot be
   pulled anonymously (see
   [First publish of a new GHCR package](#first-publish-of-a-new-ghcr-package)).

### Who can trigger a release

The repository's tag ruleset controls who can create release tags. A
repository admin must keep it active, targeting **all tags**, with **Restrict
creations**, **Restrict updates** and **Restrict deletions** enabled
(**Settings → Rules → Rulesets**). Keep its bypass list to the
`skaphos-release-bot` GitHub App and the administrators who need it.

`scripts/check-release-commit.sh` then checks the tag itself. The commit must
be on `main`, carry the release PR's `chore(main): release X.Y.Z` subject, and
change `.release-please-manifest.json` to the tag's version.

A valid tag still publishes nothing by itself: `scripts/check-release-ci.sh`
then requires CI and e2e to have passed on that commit (next section). The
workflow has no input or setting that skips this for one release.

Both checks catch mistaken tags; the ruleset matters as well because a
tag-triggered workflow runs from the tagged commit.

Releases are cut from `main` only. Backport releases from other branches are
not supported: the checks reject them.

### CI and e2e must pass first

The release tag is pushed about a minute after the release PR merges, while the
CI and e2e runs that the same merge started on `main` are still going. The
`checks` job waits for those two runs. It starts no run of its own, so the e2e
suite runs once per release commit, and the job needs only read access
(`contents: read`, `actions: read`).

The tag is public from the moment it is pushed, and with it the source at that
commit. What waits is everything built from it: the images, the chart, the
release files and the GitHub Release. A `vX.Y.Z` tag without a GitHub Release
is a release that is still waiting, or one that did not pass.

For each of `ci.yml` and `e2e.yml`, the job requires all of the following:

- A run for the tagged commit, started by the push to `main`. Runs for pull
  requests, other branches or other commits do not count.
- That run completed with the conclusion `success`.
- Every job of the run's latest attempt passed. The only job that may be
  skipped is CI's `DCO`, which runs on pull requests only.
- Every job that a push to `main` runs is in the run's job list, by name. A
  run whose job list is empty or short does not pass.
- For e2e, a job ran for every shard of the full matrix, as
  `scripts/e2e-shards.sh` lists it. A push to `main` always plans the full
  matrix, whatever the commit changes, so a release commit gets it too. The
  job checks this shard by shard and does not take it on trust.

| What the job finds | What it does |
| --- | --- |
| Both runs passed | Passes; the `release` job starts |
| A run is queued or running, including one being re-run | Waits, polling every minute, for up to 90 minutes |
| A run failed, was cancelled or timed out | Fails at once |
| A job was skipped, or a job or shard did not run | Fails at once |
| No run for the commit | Waits 5 minutes for it to appear, then fails |
| The GitHub API answers 401 or 404 (bad token, wrong repository) | Fails at once |
| The GitHub API answers 403 and it is not a rate limit (the token lacks a permission) | Fails at once, with GitHub's message in the log |
| The GitHub API cannot be read otherwise (rate limit, server error) | Retries, and fails after 90 minutes |

A 429 is always taken as a rate limit. A 403 is one only when it carries
`x-ratelimit-remaining: 0` or a `retry-after` header, or its message names the
limit.

A failed `checks` job publishes nothing: no image, chart, signature or GitHub
Release. See [If CI or e2e did not pass](#if-ci-or-e2e-did-not-pass).

e2e takes about 35 minutes and the build about 25, so a release appears about
an hour after the release PR merges. The e2e jobs set no `timeout-minutes`, so
a shard that hangs shows up here as the 90-minute timeout, not as a failed run.

`e2e.yml` cancels a run on `main` when the next push arrives. The run of a
release commit is the exception: it has a concurrency group of its own, so a
merge that follows the release PR does not cancel it.

Neither check has run in a real release yet: both were added after 0.7.0. They
are tested against a fake API, and `scripts/check-release-ci.sh` was run
read-only against the runs of past commits, including the 0.6.0 and 0.7.0
release commits. The first release after 0.7.0 still has to show that:

- the `checks` job can read the runs and jobs with its job token;
- a run that was re-run is judged by its latest attempt (seen so far only on
  re-run pull-request runs);
- the e2e run of a release commit gets its own concurrency group;
- the `release` job's own check of CI and e2e, its third step, passes with the
  job token;
- `crds.yaml` is attached to the GitHub Release, and `gh attestation verify`
  passes for it as shown in
  [Verify and apply crds.yaml](#verify-and-apply-crdsyaml). The file is new in
  that release;
- once the release is published, `./scripts/latest-published-release.sh`
  prints its tag, and not before;
- if `checks` fails, **Re-run failed jobs** on the Release run also runs the
  `release` job that was skipped. The recovery steps under
  "If CI or e2e did not pass" depend on it, and it can only be seen when a
  release really has to be recovered. Until then it rests on GitHub's
  documented behaviour.

Remove this paragraph after that release.

## 5. Verify the Release

- Confirm the `verify-public` job passed. If it failed, a package is private:
  follow [First publish of a new GHCR package](#first-publish-of-a-new-ghcr-package),
  then re-run the failed job. The images and chart are already pushed and
  signed, so only the check needs re-running.

- Confirm all five images exist under `ghcr.io/skaphos` (operator, probe,
  node-agent, bundle, catalog).
- Confirm `ghcr.io/skaphos/fathom-operator:vX.Y.Z` advertises both `linux/amd64`
  and `linux/arm64` (`docker buildx imagetools inspect …`). All three runtime
  images must carry both platforms — the operator Deployment, the probe Pods,
  and the node-agent DaemonSet all have to schedule on arm64 nodes.
- Confirm `ghcr.io/skaphos/fathom-probe:vX.Y.Z` advertises both `linux/amd64`
  and `linux/arm64` (`docker buildx imagetools inspect …`).
- Confirm `ghcr.io/skaphos/fathom-node-agent:vX.Y.Z` advertises both
  `linux/amd64` and `linux/arm64` (`docker buildx imagetools inspect …`).
- Confirm the GitHub Release exists with `install.yaml`, `crds.yaml` and six
  `*_linux_<arch>.spdx.json` SBOMs attached, and that the SBOM attestations
  verify for both platforms of each runtime image (see
  [Verify the SBOM](#verify-the-sbom)).
- Confirm the six `fathomctl_X.Y.Z_<os>_<arch>` archives,
  `fathomctl_X.Y.Z_checksums.txt`, and its `.sigstore.json` bundle are
  attached, and that a downloaded binary reports `vX.Y.Z` from
  `fathomctl version --client` (see
  [Verify a fathomctl download](#verify-a-fathomctl-download)).
- Keep every release's `fathomctl` archives published; never delete them from
  a GitHub Release. Each `fathomctl` installs and upgrades only to its own
  version, so a multi-step upgrade through a stop, or an install of an older
  release, needs that release's `fathomctl`.
- Optionally install the bundle into a cluster via OLM:

  ```bash
  operator-sdk run bundle ghcr.io/skaphos/fathom-operator-bundle:vX.Y.Z
  ```

## First publish of a new GHCR package

GHCR creates every **new** package name private. This holds even though the
release workflow pushes from the public `skaphos/fathom` repository with
`GITHUB_TOKEN` and the artifacts link back to it (the chart already carries
`org.opencontainers.image.source`): a linked package inherits the repository's
access permissions but not its visibility. GitHub offers no org-wide "new
packages are public" default and no REST API to change visibility, so the step
is manual and recurs for every new package name — a new image, a renamed
chart, or a new OLM artifact. v0.5.1 shipped with all four install-path
packages private until they were flipped by hand.

After the first release that pushes a new package name:

1. Open <https://github.com/orgs/skaphos/packages>, select the package, then
   **Package settings → Danger Zone → Change visibility → Public**. This is
   one-way: a public package cannot be made private again.
2. Verify anonymously with the same gate the release runs, from the repo root:

   ```bash
   ./scripts/check-ghcr-public.sh fathom-operator fathom-probe fathom-node-agent \
     charts/fathom-operator fathom-operator-bundle fathom-operator-catalog
   ```

   It exits non-zero and names every package that is not anonymously pullable.
   Under the hood it requests a pull token from
   `https://ghcr.io/token?scope=repository:skaphos/<pkg>:pull` with no
   credentials and passes only a complete `200` response that actually carries
   a token (`401`/`403` means private or missing). Use the script rather than
   a bare `curl -w '%{http_code}'` probe, which would also report `200` for a
   truncated or token-less response.

3. Re-run the release's `verify-public` job.

When a release starts publishing a new package that users pull anonymously,
add it to the `verify-public` job in `.github/workflows/release.yml`. The job
gates every package the workflow publishes today, including the OLM bundle
(`fathom-operator-bundle`) and catalog (`fathom-operator-catalog`).

## Supply-Chain Verification

Every published artifact — the operator image, probe image, node-agent image,
OLM bundle, OLM catalog, and the Helm chart — is signed with [cosign] keyless
signatures and carries SLSA build provenance generated by
`actions/attest-build-provenance`. The operator, probe, and node-agent images
also carry a signed SPDX SBOM attestation per platform; the same SBOM files are
attached to the GitHub Release. There are no long-lived signing keys: the
signing identity is the release workflow's GitHub OIDC token, bound to this
repository and the `Release` workflow (`.github/workflows/release.yml`).

The commands below check that exact identity, including the release tag.
`install.yaml`, `crds.yaml` and the SBOM files on the GitHub Release carry
build provenance after 0.7.0.

Pick the artifact to check. Prefer the immutable digest in production; the tag
is shown here for brevity:

```bash
VERSION=X.Y.Z
IMAGE="ghcr.io/skaphos/fathom-operator:v${VERSION}"
```

### Verify the cosign signature

```bash
cosign verify \
  --certificate-identity "https://github.com/skaphos/fathom/.github/workflows/release.yml@refs/tags/v${VERSION}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  "${IMAGE}"
```

The same command verifies `fathom-probe`, `fathom-node-agent`,
`fathom-operator-bundle`, `fathom-operator-catalog`, and the chart
(`ghcr.io/skaphos/charts/fathom-operator:X.Y.Z`, note: no leading `v`).

### Verify build provenance

Provenance is recorded with GitHub and pushed to the registry alongside each
artifact. The GitHub CLI looks it up through GitHub; add `--bundle-from-oci` to
read the registry's copy instead:

```bash
gh attestation verify "oci://${IMAGE}" \
  --repo skaphos/fathom \
  --signer-workflow skaphos/fathom/.github/workflows/release.yml \
  --source-ref "refs/tags/v${VERSION}"
```

Or with cosign, matching the SLSA v1 predicate type:

```bash
cosign verify-attestation \
  --type 'https://slsa.dev/provenance/v1' \
  --certificate-identity "https://github.com/skaphos/fathom/.github/workflows/release.yml@refs/tags/v${VERSION}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  "${IMAGE}"
```

### Verify a fathomctl download

The CLI archives are covered by one keyless signature over the checksums file
and by build provenance on each archive. Verify the signature, then the
checksum of the archive you downloaded, then (optionally) the provenance:

```bash
VERSION=X.Y.Z
gh release download "v${VERSION}" --repo skaphos/fathom --pattern 'fathomctl_*'

cosign verify-blob \
  --bundle "fathomctl_${VERSION}_checksums.txt.sigstore.json" \
  --certificate-identity "https://github.com/skaphos/fathom/.github/workflows/release.yml@refs/tags/v${VERSION}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  "fathomctl_${VERSION}_checksums.txt"

sha256sum --check --ignore-missing "fathomctl_${VERSION}_checksums.txt"

gh attestation verify "fathomctl_${VERSION}_linux_amd64.tar.gz" \
  --repo skaphos/fathom \
  --signer-workflow skaphos/fathom/.github/workflows/release.yml \
  --source-ref "refs/tags/v${VERSION}"
```

Then extract and confirm the binary reports the release version:

```bash
tar -xzf "fathomctl_${VERSION}_linux_amd64.tar.gz"
"fathomctl_${VERSION}_linux_amd64/fathomctl" version --client   # prints vX.Y.Z
```

### Verify install.yaml

Releases after 0.7.0 record build provenance for `install.yaml`. Verify the
file before applying it:

```bash
gh release download "v${VERSION}" --repo skaphos/fathom --pattern install.yaml

gh attestation verify install.yaml \
  --repo skaphos/fathom \
  --signer-workflow skaphos/fathom/.github/workflows/release.yml \
  --source-ref "refs/tags/v${VERSION}" &&
  kubectl apply -f install.yaml
```

This covers the manifest, not the images it names. It references the operator
image by tag, so verify that image separately as shown above.

### Verify and apply crds.yaml

Releases after 0.7.0 also attach `crds.yaml`: every Fathom CRD and nothing
else, the same ones `install.yaml` contains. Use it where CRDs are applied
separately from the operator:

- before a `helm upgrade`, because Helm installs a chart's CRDs once and never
  upgrades them;
- in a GitOps repository that manages CRDs on their own.

`fathomctl install` and `fathomctl upgrade` apply the CRDs themselves and do
not need this file.

Like `install.yaml`, the file carries build provenance and no cosign signature
of its own. Verify it before applying it, with `VERSION` set as at the top of
this section:

```bash
gh release download "v${VERSION}" --repo skaphos/fathom --pattern crds.yaml

gh attestation verify crds.yaml \
  --repo skaphos/fathom \
  --signer-workflow skaphos/fathom/.github/workflows/release.yml \
  --source-ref "refs/tags/v${VERSION}" &&
  kubectl apply -f crds.yaml
```

Apply it before the operator of the same release starts. Read the release's
migration notes first: `kubectl apply` fails on a CRD change the API server
does not accept in place, such as the one in
[v1 API migration](#v1-api-migration).

### Verify the SBOM

Releases after 0.7.0 attach a signed SBOM to the operator, probe, and
node-agent images. `fathom-operator:vX.Y.Z` and the digest it resolves to are a
multi-arch **index**; an SBOM describes the contents of one platform's image.
So each SBOM is attested to its **platform manifest digest**, and looking one
up on the index digest finds nothing. Verify the index signature as above, then
take the platform digest from that index:

```bash
REPO=ghcr.io/skaphos/fathom-operator
ARCH=amd64   # or arm64
PLATFORM_DIGEST=$(docker buildx imagetools inspect --raw "${IMAGE}" |
  jq -r --arg arch "${ARCH}" \
    '.manifests[] | select(.platform.os == "linux" and .platform.architecture == $arch) | .digest')

gh attestation verify "oci://${REPO}@${PLATFORM_DIGEST}" \
  --repo skaphos/fathom \
  --signer-workflow skaphos/fathom/.github/workflows/release.yml \
  --source-ref "refs/tags/v${VERSION}" \
  --predicate-type https://spdx.dev/Document/v2.3
```

Add `--format json --jq '.[0].verificationResult.statement.predicate'` to print
the verified SBOM itself. Or with cosign, which reads the attestation from the
registry rather than the GitHub API:

```bash
cosign tree "${REPO}@${PLATFORM_DIGEST}"   # lists what is attached
cosign verify-attestation \
  --type https://spdx.dev/Document/v2.3 \
  --certificate-identity "https://github.com/skaphos/fathom/.github/workflows/release.yml@refs/tags/v${VERSION}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  "${REPO}@${PLATFORM_DIGEST}"
```

The attestation proves that the release workflow produced this SBOM for this
image. The SBOM lists what Syft detected in it, which is not a proof of
completeness. The OLM bundle, the OLM catalog, and the Helm chart have no SBOM.

The same files are on the GitHub Release, named
`<image>-X.Y.Z_linux_<arch>.spdx.json`. Each has build provenance, so a
downloaded file verifies with the same `gh attestation verify` command as
`install.yaml`:

```bash
gh release download "v${VERSION}" --repo skaphos/fathom --pattern '*.spdx.json'
```

The file names changed after 0.7.0. Up to and including 0.7.0 there is one file
per image, `fathom-operator-X.Y.Z.spdx.json`, `fathom-probe-X.Y.Z.spdx.json` and
`fathom-node-agent-X.Y.Z.spdx.json`. Those cover `linux/amd64` only and have no
attestation.

You can also regenerate an SBOM with [syft] and compare:

```bash
syft "registry:${REPO}@${PLATFORM_DIGEST}" -o spdx-json
```

[cosign]: https://github.com/sigstore/cosign
[syft]: https://github.com/anchore/syft

## Adapter ratio-key migration

The Go adapter contract is now 1.1.0. Contract 1.1 reserves `warnRatio` and
`failRatio` for Fathom's engine-level family aggregation. Version 1.0 adapters
remain loadable and continue to run policies that do not contain those keys.
When either key appears in a policy selected for a 1.0 adapter, reconciliation
sets `Accepted=False / InvalidPolicy` and skips `Run`; this also applies to a
disabled family and to an adapter that advertises the key.

Before rebuilding a 1.0 adapter against 1.1, audit its threshold reads. If it
used either reserved name as a private knob, rename that knob and migrate the
affected `AddonCheck` objects first. Confirm the rebuilt adapter neither reads
nor advertises the reserved names, then report contract 1.1.0 and add engine
ratio thresholds as desired. To roll back during migration, remove the reserved
keys: the 1.0 adapter and all its other private thresholds remain compatible.

## Node-agent RBAC migration

Upgrading from a release that used the shared `fathom-node-agent-role`
ClusterRole moves each `NodeCertificateCheck` and `NodeHealthCheck` to its
namespaced `<service-account>-report-access` Role and RoleBinding. The operator
clears Subjects on owner-controlled legacy bindings while leaving their
immutable RoleRef and the old ClusterRole untouched. After all checks have
migrated, verify that no external RoleBinding still relies on that ClusterRole,
or ClusterRoleBinding still relies on it, then remove it manually if desired.
Do not remove it before that verification. A migration error triggers access
revocation and agent teardown. If cleanup also fails, the affected check
reports `Ready=False / AgentRevocationFailed`; resolve migration and cleanup
errors before removing any legacy RBAC.

## Node-agent name collisions

The operator no longer takes over an object that already has a name a
node-agent needs. For a `NodeCertificateCheck` named `<check>` those are
`<check>-node-agent` and `<check>-node-agent-report-access`; for a
`NodeHealthCheck`, `<check>-node-health-agent` and
`<check>-node-health-agent-report-access`. Earlier releases updated a
ServiceAccount, Role, RoleBinding, NetworkPolicy or DaemonSet found under one
of those names and made the check its owner. Now the operator writes such an
object only when the check controls it, that is, when it carries a controller
owner reference to the check. Otherwise the object is left as it is, no agent
runs, and the check reports `Ready=False / NameCollision` with the object's
kind and name. Once the object is removed the check recovers within about a
minute.

Objects from Fathom 0.7.0 are not affected: every one carries a controller
owner reference to its check, so an upgrade keeps converging them in place.

A RoleBinding under the earlier binding name, which is `<check>-node-agent` or
`<check>-node-health-agent`, that the check does not control and that names the
agent's ServiceAccount stops provisioning and is reported as `NameCollision`.
Delete the RoleBinding, or remove the agent's ServiceAccount from its
subjects, and the check recovers within about a minute. One that does not name
the agent's ServiceAccount is left alone.

Before upgrading, look for node-agent objects that no check controls. A check
deleted with `kubectl delete --cascade=orphan` leaves its objects behind with
Fathom's labels and no owner:

```bash
kubectl get serviceaccounts,roles,rolebindings,networkpolicies,daemonsets \
  --all-namespaces -l fathom.skaphos.io/component \
  -o custom-columns='KIND:.kind,NAMESPACE:.metadata.namespace,NAME:.metadata.name,OWNER:.metadata.ownerReferences[*].name'
```

A row whose `OWNER` is `<none>` is controlled by no check. Delete it if a check
of that name should run, or leave it and name the check differently. Other
objects under one of these names carry no Fathom label and are not listed;
after the upgrade either kind surfaces as `NameCollision` on the check, which
names it.

## Node metrics security migration

This release changes the supported scrape boundary for node detail metrics.
Node-agent `/metrics` now returns 404; `/healthz`, listener flags, container
ports, and host-network port allocation remain compatible. Certificate and
node-health series are projected from accepted reports through the operator's
existing HTTPS endpoint and `get /metrics` authorization.

Upgrade the operator and node-agent images together. If
`--node-agent-image`, `FATHOM_NODE_AGENT_IMAGE`, the config-file
`node_agent_image`, or Helm `nodeAgent.image.*` values override the release
default, update that override explicitly. Then wait for the operator and every
managed agent DaemonSet to finish rolling out; the vulnerability remains while
any old agent pod is running:

```bash
kubectl -n fathom-system rollout status deployment/fathom-controller-manager
set -o pipefail
kubectl get daemonsets -A \
  -l 'fathom.skaphos.io/source-kind in (NodeCertificateCheck,NodeHealthCheck)' \
  -o jsonpath='{range .items[*]}{.metadata.namespace}{" "}{.metadata.name}{"\n"}{end}' |
while read -r namespace name; do
  [ -n "$namespace" ] && [ -n "$name" ] || continue
  kubectl -n "$namespace" rollout status "daemonset/$name" --timeout=10m || exit 1
done
```

Remove node-agent PodMonitors and scrape annotations, and use the shipped
operator ServiceMonitor with a ServiceAccount bound to the metrics-reader role.
The metric names remain stable, but labels change:

- certificate expiry changes from `node,path` to `namespace,check,node` and is
  the minimum known expiry for that check and node;
- node-health families add `namespace,check` while retaining their existing
  item labels.

Prometheus may rename the endpoint's `namespace` label to
`exported_namespace` when its target labels collide and `honor_labels` is
false. Preserve the actual check namespace in aggregations; never group only
by the operator Service's namespace. See
[Monitoring and alerting](docs/guides/monitoring.md#node-certificate-metrics)
for migrated query examples and replica-aware aggregation.

Rollback restores the old unauthenticated agent endpoint and label contract.
Treat rollback as reopening the disclosure until every rolled-back agent is
again removed or replaced.

## DNSCheck latency semantics

Before 0.6.0, `DNSCheck` `status.targetResults[].latencyMillis` and the
matching HealthReport `details.latencyMillis` recorded the wall time of the
whole probe Pod lifecycle, contrary to their documented meaning (#332). On
clusters that inject init containers into every Pod, that meant seconds of
Pod start-up around a millisecond lookup. From 0.6.0, `latencyMillis` is the
probe-measured lookup time only, and the Pod lifecycle moves to a new
`runMillis` field.

After upgrading, expect `latencyMillis` to drop sharply. Revisit any alert or
dashboard built on it: a threshold tuned to the old values was measuring Pod
start-up, not DNS. HealthReport history is not rewritten. A record that
carries `runMillis` uses the 0.6.0 meaning. Absence proves nothing, because
0.6.0 also omits `runMillis` for a pair a truncated run never started and for a
sub-millisecond duration. For records without it, compare the HealthReport's
`metadata.creationTimestamp` with the time of the upgrade. If `spec.timeout`
was raised only to fit wall-time figures, keep it.
The run bound still has to absorb Pod start-up, which `runMillis` now shows
directly.

## HealthReport size limit

Starting in 1.0.0, a `HealthReport` takes at most 512 KiB, which is about 1,000 to
1,500 results. Before, the API server refused a report that was too large. Now the
worst results are stored, and the new optional field `spec.truncation` says how many
were left out. Reports that fit do not change.

Update the CRDs before the operator. `helm upgrade` does not do that, so Helm users
must [apply `crds.yaml`](#verify-and-apply-crdsyaml) first. With the old
`healthreports` CRD the API server drops the new field without an error, and the
report does not record that results were left out. The operator then logs an error
and records a `HealthReportCRDOutdated` warning event on the check for each such
report.

Tools that count or compare `spec.checks` must read `spec.truncation` too.

Condition and event messages are now at most 1,024 bytes long. A longer one is cut and
ends in `... (shortened)`.

## DNSCheck interval

Before 1.0.0 a `DNSCheck` ignored `spec.interval` and ran back-to-back (#394).
From 1.0.0 it runs once per interval. Expect far fewer probe Pods and a
`status.lastRunTime` that advances at the configured cadence. A DNS change is
now noticed up to one interval later; write a fresh value to the
`fathom.skaphos.io/run-now` annotation to force a run.

## Minimum Kubernetes version

Release 1.0.0 supports Kubernetes 1.35 to 1.37 and refuses clusters older than
1.35. From 1.0.0, Fathom supports the Kubernetes version it is built and tested
against and the two before it
([ADR 0011](docs/adr/0011-supported-kubernetes-versions.md)). Earlier charts
accepted 1.27.

**Clusters on 1.31 to 1.34 that run Fathom today cannot upgrade Fathom until
Kubernetes is upgraded.** `fathomctl upgrade` refuses with
`kubernetes-unsupported`, and `helm upgrade` fails with `chart requires
kubeVersion`. Neither changes the installed release, which keeps running.

1. Upgrade Kubernetes to 1.35 or later first, and wait until every API server
   runs it. `fathomctl` asks one of them, once. Leave the installed Fathom
   release in place.
2. Then upgrade Fathom as usual.

Until then, pin the Fathom version you run today. How the refusal looks depends
on how Fathom is installed. The Flux, Argo CD and OLM lines come from their
source and documentation; we have not run them.

- **Plain Helm:** check `kubectl version` before you apply the new CRDs by
  hand. The chart checks the version; `kubectl apply` does not.
- **`install.yaml` and other kustomize installs:** nothing checks the version.
  Check it yourself.
- **Flux:** helm-controller applies CRDs before it runs the Helm upgrade. With
  `upgrade.crds: Create` or `CreateReplace`, the new CRDs can land before the
  upgrade is refused.
- **Argo CD:** it renders the chart for the cluster's version, so rendering
  should fail and the sync stop. What is already running is not touched.
- **OLM:** the new version's requirements are not met, so it should stay
  pending while the old operator keeps running.
- **Offline `helm template`:** it assumes the Kubernetes version built into
  your Helm, which can be older than 1.35. Pass `--kube-version` with your
  cluster's version.

## v1 API migration

> **Warning: check `kubectl version` before you delete a CRD or pass
> `--accept-incompatible-crds`. This step needs a server at Kubernetes 1.31 or
> later.** On 1.30 and older the 0.7.0 `DNSCheck` CRD cannot be installed
> (1.27 and 1.28 also reject `NodeHealthCheck`). The upgrade replaces the CRDs
> one at a time, so it deletes checks before it reaches the one that fails.
> 0.7.0 itself does not check this: its chart accepts 1.27. Upgrade Kubernetes
> first.

Release 0.7.0 promotes the seven check kinds — `AddonCheck`, `HealthCheck`,
`ClusterHealth`, `HealthReport`, `NodeCertificateCheck`, `DNSCheck`,
`NodeHealthCheck` — to the stable `fathom.skaphos.io/v1` and stops serving
`v1alpha1` for them (skaphos/fathom#149, ADR 0009). The two runtime definition
kinds stay at `v1alpha1`. `spec.paused` is gone from every kind: deleting a
check is the only way to stop it (#262). Alpha resources **do not survive the
upgrade**: the API server refuses to drop a version a CRD still stores, so
each promoted CRD is deleted together with its alpha objects (including their
`HealthReport` history) and created again at `v1`. 0.7.0 is therefore an
upgrade-path **stop**: every later upgrade from 0.6.x passes through the
0.7.0 `fathomctl`, which is the one that knows the alpha shapes.

**Before upgrading**, with the 0.7.0 `fathomctl` against the 0.6.x cluster:

```sh
fathomctl export --output fathom-v1.yaml   # renders every alpha check as a v1 manifest; applies nothing
```

The export rewrites `apiVersion`, drops `spec.paused`, rewrites
`checkRef.apiVersion`, strips status and server metadata, and reports any
object it could not render (exit 1). Commit the output to the repository the
checks came from; it is the desired state from here on. `HealthReport`s are
history, not intent, and are not exported.

**Upgrade** (Helm-managed installs):

```sh
fathomctl upgrade -n fathom-system                              # stops: lists every alpha object the replace will remove
fathomctl upgrade -n fathom-system --accept-incompatible-crds   # replaces the seven CRDs, then rolls the operator out
kubectl apply -f fathom-v1.yaml                                 # recreates the checks on v1
fathomctl status -n fathom-system
```

With no alpha objects left (you deleted them first), the sanction alone
suffices and the flag is not required. `--rollback-on-failure` is refused on
this upgrade: the previous operator cannot run against the new schema.

**Plain manifests or GitOps** (kustomize, OLM, a GitOps controller applying
`config/`): `kubectl apply` of the new CRDs fails with the API server's
`status.storedVersions[0]: Invalid value: "v1alpha1": missing from
spec.versions; v1alpha1 was previously a storage version, and must remain in
spec.versions until a storage migration ...` until the alpha objects and CRDs
are gone, so the sequence is the same by hand:

```sh
fathomctl export --output fathom-v1.yaml
kubectl delete crd addonchecks.fathom.skaphos.io healthchecks.fathom.skaphos.io \
  clusterhealths.fathom.skaphos.io healthreports.fathom.skaphos.io \
  nodecertificatechecks.fathom.skaphos.io dnschecks.fathom.skaphos.io \
  nodehealthchecks.fathom.skaphos.io
# apply the 0.7.0 manifests (CRDs first), then
kubectl apply -f fathom-v1.yaml
```

A GitOps controller still applying `v1alpha1` manifests afterwards sees the
API server's own `no matches for kind ... in version "fathom.skaphos.io/v1alpha1"`
error; update the repository from the export.

**`spec.paused` in old manifests**: `kubectl` rejects it under its default
strict field validation (`unknown field "spec.paused"`); a client that does
not validate strictly has the field silently pruned by the server. Route every
manifest through `fathomctl export` rather than editing by hand.

**Verification**: `kubectl get crd addonchecks.fathom.skaphos.io -o jsonpath='{.spec.versions[*].name}'`
prints `v1`; `fathomctl status` shows every CRD current; the recreated checks
reach a verdict within their intervals.

**Rollback**: reinstall 0.6.x (`helm rollback` restores only the operator;
the CRDs are at `v1`), delete the seven `v1` CRDs, apply the 0.6.x CRDs, and
re-apply the alpha manifests from Git. Report history is not recoverable on
either path.

## Webhook options removal

Release 1.0.0 removes the webhook certificate options, because Fathom serves no
webhook. Through 0.7.0 their only effect was that the operator refused to start
if the certificate was missing. No Fathom chart, manifest or OLM bundle ever set
them. If you added one yourself, this is what 1.0.0 does:

| You set | 1.0.0 |
| --- | --- |
| `--webhook-cert-path`, `--webhook-cert-name`, `--webhook-cert-key` | The operator exits at startup with `unknown flag` |
| `webhook.cert_path`, `webhook.cert_name`, `webhook.cert_key` in the config file | Ignored, no warning |
| `FATHOM_WEBHOOK_CERT_PATH`, `FATHOM_WEBHOOK_CERT_NAME`, `FATHOM_WEBHOOK_CERT_KEY` | Ignored, no warning |

**Remove the flags before upgrading.** With Helm they can only come from
`extraArgs`. To check what a running operator was started with (adjust the
Deployment name for a Helm release):

```bash
kubectl -n fathom-system get deployment fathom-controller-manager \
  -o jsonpath='{.spec.template.spec.containers[*].args}' | grep -o -- '--webhook-cert[^"]*'
```

No output means there is nothing to remove. Also remove any volume mounted only
for that certificate. The `--metrics-cert-*` options are unrelated and
unchanged.

## Roles by capability

Release 1.0.0 splits the operator's ClusterRole. Each check kind that needs
writes, the active probes and each adapter now have their own roles; see
[Permissions by capability](docs/reference/capabilities.md). What a default
install may do does not grow, and it loses 18 permissions that nothing uses; see
[Removed permissions](#removed-permissions).

**If you limited the node-check writes to one namespace, change your overlay
before you upgrade.** In 0.7.x those writes were in `fathom-manager-role`, and an
overlay could patch them out there. In 1.0.0 they are in
`fathom-manager-node-certificate-check` and `fathom-manager-node-health-check`.
An overlay that only patches `fathom-manager-role` either fails to build or
**grants the writes in every namespace again**. Use the overlay in
[Restricted installs](docs/reference/operator-rbac.md#restricted-installs). To
check the result before you apply it:

```bash
kubectl kustomize <your-overlay> > rendered.yaml
yq -N 'select(.kind == "ClusterRole") | .metadata.name as $role | .rules[] |
  select(.verbs | join(" ") | test("create|update|patch|delete|\*")) |
  select((.resources // []) | join(" ") |
    test("(^| )(configmaps|serviceaccounts|daemonsets|roles|rolebindings|networkpolicies|\*)( |$)")) |
  $role + ": " + (.verbs | join(",")) + " on " + (.resources | join(","))' rendered.yaml
```

This lists every ClusterRole that grants one of those writes, with
[yq](https://github.com/mikefarah/yq) version 4. It must print nothing. Without the
overlay it prints the two node-check roles.

Also expect this:

- `config/rbac/addons/` is now `config/rbac/capabilities/`. An overlay that builds
  `config/rbac` or `config/default` still gets everything; one that names files
  below `addons/` has to change.
- While the roles are replaced, the running 0.7.x manager can log `Forbidden`
  errors for a few seconds, and a check that runs in that moment can report an
  error. Later runs recover without any action.
- With Helm, `leaderElect=false` no longer takes away the operator's `delete` on
  ConfigMaps in its own namespace. The node checks need it on clusters that
  enforce owner-reference permissions, so it is now in their Roles.
- `fathomctl upgrade` and `helm upgrade` delete the objects that 1.0.0 no longer
  has. `fathomctl upgrade` first checks that you may delete them; see
  [Permissions](docs/reference/fathomctl.md#permissions).
- `kubectl apply` deletes nothing, so the Role and RoleBinding
  `fathom-addon-impersonator` stay behind. One Role per adapter,
  `fathom-addon-impersonator-<adapter>`, replaces them. Once the new manager runs,
  delete the old ones:

  ```bash
  kubectl -n fathom-system rollout status deployment/fathom-controller-manager
  kubectl -n fathom-system delete rolebinding,role fathom-addon-impersonator
  ```

### Removed permissions

Until 0.7.x the operator held these in every namespace. 1.0.0 removes them, because
no request by the operator needs them:

| Resource | Verbs removed | What the operator uses |
| --- | --- | --- |
| `events` in the core group | `create`, `patch` | `events` in `events.k8s.io`, which it keeps. Leader election records core events next to its Lease, and its own Role still allows that in the operator namespace |
| `addonchecks/status` | `get`, `patch` | `update` |
| `addondefinitionbindings/status` | `get`, `patch` | `update` |
| `addondefinitions/status` | `get`, `patch` | `update` |
| `clusterhealths/status` | `get`, `patch` | `update` |
| `dnschecks/status` | `get`, `patch` | `update` |
| `healthchecks/status` | `get`, `patch` | `update` |
| `nodecertificatechecks/status` | `get`, `patch` | `update` |
| `nodehealthchecks/status` | `get`, `patch` | `update` |

Only the operator's own ServiceAccount is affected. If you gave that account other
work, or if we missed a use, the API server refuses the request and the operator
log names it. For a status:

```text
addonchecks.fathom.skaphos.io "my-check" is forbidden: User "system:serviceaccount:fathom-system:fathom-controller-manager" cannot patch resource "addonchecks/status" in API group "fathom.skaphos.io" in the namespace "my-namespace"
```

For an event, the log line starts with `Server rejected event` and the error says
`cannot create resource "events" in API group ""`. A lost event changes no check
result.

To look for either:

```bash
kubectl -n fathom-system logs deployment/fathom-controller-manager | grep -i "is forbidden"
```

Please report what you find as an issue. Until it is fixed, this role restores all
18. Keep only the lines you need:

<!-- removed-permissions:restore:begin -->

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: fathom-restored-permissions
rules:
  - apiGroups: [""]
    resources: [events]
    verbs: [create, patch]
  - apiGroups: [fathom.skaphos.io]
    resources:
      - addonchecks/status
      - addondefinitionbindings/status
      - addondefinitions/status
      - clusterhealths/status
      - dnschecks/status
      - healthchecks/status
      - nodecertificatechecks/status
      - nodehealthchecks/status
    verbs: [get, patch]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: fathom-restored-permissions
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: fathom-restored-permissions
subjects:
  - kind: ServiceAccount
    name: fathom-controller-manager
    namespace: fathom-system
```

<!-- removed-permissions:restore:end -->

With kustomize, add the file to the `resources` of your overlay. The Helm chart has
no value for extra roles: set `name` and `namespace` in `subjects` to the
ServiceAccount of your release, for example `fathom-fathom-operator`, and apply the
file with `kubectl apply -f`.

## Add-on result changes in 1.0.0

Release 1.0.0 corrects several built-in results compared with 0.7.0 (#439).
Review alerts that match one exact result before upgrading.

**cert-manager, `Error` to `Fail`:**

- With `webhookProbe: "true"`, when the API server cannot call cert-manager's
  webhook, when that webhook rejects the probe, or when the cert-manager CRDs or
  the install namespace are missing.
- `issuer_health` and `certificate_health`, when the cert-manager CRDs are
  missing.

A probe that could not run, for example because RBAC or another webhook refused
it, stays `Error`. No setting restores the old result; without `webhookProbe`, the
dry run does not happen at all.

- The shipped alert matches `Fail|Error`, so it still fires. The `result` label
  changes and is part of the alert's identity, so a pending or firing alert
  resolves and starts a new 10-minute wait. An alert on `Error` alone stops
  firing for these cases, and one on `Fail` alone starts.
- `Error` always decides its family's result, but `Fail` counts toward
  `failRatio`. With `failRatio` set on `system_health`, a broken webhook is now
  one failed check among many and can stay under the ratio, so the family may
  report `Warn` or `Pass`. Remove `failRatio` from that family, or lower it, if a
  broken webhook must fail it.

**Other add-ons, `Error` to `Fail` or `Skipped`:** when an add-on's CRD is
deleted while the operator runs, the check now reports the API as not installed:
`Fail` for a required add-on, `Skipped` for an optional one. For an optional
add-on (KEDA, VPA, or a runtime definition marked optional), the check can then be
green; watch `status.absent` if the add-on must be present. No setting restores
the `Error`.

**KEDA, `Warn` to `Pass`:** a `ScaledObject` whose `Paused` condition is
`Unknown` now passes. KEDA up to 2.17 reports that on every object that was never
paused. `Paused=True` is still a `Warn`. No setting restores the old `Warn`.

**Istio, `Fail` to `Pass`:** a revisioned control plane passes once
`deploymentName`, `injectorWebhookName`, and `validatorWebhookName` are all
overridden. The new `webhookServiceName` threshold covers installs that name the
Service differently from the Deployment. Setting it to `istiod` restores the old
result.

**Istio, `Pass` to `Fail` in one case:** a default `istiod` with a revision tag,
checked with `deploymentName: istiod-<rev>` and the tag's webhook name, used to
pass. It now fails, because the check mixes two control planes. The same goes for
any install that renames the Deployment and a webhook but keeps the Service
`istiod`. Setting `webhookServiceName: istiod` restores `Pass`.

## fathomctl uninstall --export no longer overwrites

From release 1.0.0, `fathomctl uninstall --purge-crds --export <file>` never
overwrites a file. Through 0.7.0 a second run wrote its export over the
first, which could be the only copy of resources the first run had deleted.

- **A script that reuses one file name must change.** When `<file>` exists
  and there is something to uninstall, the command refuses with
  `export-exists`, exits `1` and changes nothing. Pass a new file name on each
  run, or move the earlier export away first. With nothing left to uninstall
  the command does not look at the file: it prints
  `Fathom is not installed; nothing to remove.` and exits `0`, as before.
- **A purge can now refuse where it used to start.** When a Fathom resource
  carries a finalizer other than `foregroundDeletion` and `orphan`, the two
  that Kubernetes adds to a resource during deletion and removes itself, the
  command refuses with `held-by-finalizer`, exits `1` and changes nothing.
  Before, it deleted every other resource and then failed.
- **A purge deletes only what it listed.** A resource that was replaced or
  edited after it was exported is reported and left alone, and the CRDs stay.
  Before, it was deleted with the rest.
- **From the `Purging` line on, the export is always kept.** The command
  prints `Purging …` before its first delete. A run that fails after that
  line keeps `<file>`, says so, and the next run needs another file name. A
  run that fails before it removes the file it wrote, so the same command
  works again.

[When a purge stops](docs/reference/fathomctl.md#when-a-purge-stops) says what
each message means and how to finish the uninstall.

## Rollback / Fix Forward

- If the release workflow fails after the tag lands for a transient reason, use
  **Re-run failed jobs**. If the `release` job itself failed partway, this
  rebuilds it and replaces any images it had already pushed. Do not use
  **Re-run all jobs** once the `release` job has published: it builds again and
  points the published tags at new digests.
- A re-run of the `release` job checks CI and e2e again before it builds
  anything. If either run was re-run in the meantime and is red, or has been
  running for more than five minutes, the retry stops at the step "Check CI and
  e2e are still green on this commit". Get that run green, then use **Re-run
  failed jobs** again.
- If the `checks` job failed, nothing was published. See
  [If CI or e2e did not pass](#if-ci-or-e2e-did-not-pass).
- A re-run uses the workflow from the tagged commit, so a fix merged to `main`
  afterwards does not reach it. Cut a patch release instead. Moving the tag to
  the fix fails the release-commit check.
- If the release PR merged but no tag appeared, re-run the Release Please
  workflow run for that release commit. It tags the commit the run belongs to,
  and skips tagging if the tag already exists.
- If Release Please generated the wrong version or notes, fix the underlying
  commits and let it regenerate the next release PR.
- Manual tag creation should be reserved for emergency recovery only. Tag the
  release commit itself; the check rejects any other. Make it an annotated tag
  (`git tag -a vX.Y.Z -m vX.Y.Z <commit>`), as the release bot does: an
  annotated tag carries the date it was made, and the baseline checks count
  the time a release may still be under way from that date. A manual tag waits
  for CI and e2e like any other.

### If CI or e2e did not pass

The `checks` job log names each run it judged, with a link. Nothing was
published, so there is nothing to clean up. Leave the tag where it is. On a
retry of the `release` job, the same lines are in its third step, and whatever
the failed first attempt pushed stays as it is until the retry gets through.

- **A run failed on a flake, or was cancelled.** Open that run and re-run its
  failed or cancelled jobs. Then use **Re-run failed jobs** on the Release run.
  You do not have to wait in between: the `checks` job waits for a run that is
  being re-run.
- **The job gave up after 90 minutes while a run was still going.** Let the run
  finish, then use **Re-run failed jobs** on the Release run.
- **The release commit is really broken.** Fix it on `main` and cut a patch
  release. Version X.Y.Z then exists only as a tag and a changelog entry, with
  no GitHub Release and no artifacts. Do not move the tag to the fix: the
  release-commit check rejects it. See
  [A tag whose release was never published](#a-tag-whose-release-was-never-published)
  for what the patch has to carry.
- **There is no run for the commit.** GitHub starts both runs when the release
  PR merges, and they cannot be started by hand. If they show up late, use
  **Re-run failed jobs** on the Release run. If they never do, or a run was
  deleted, cut a patch release.

To see what the job would decide, run the same script from a checkout of the
tag. Check the tag out first: the script holds the runs to the job names and
the shard list in the working tree, and those have to be the tag's own. It only
reads, and `RELEASE_CI_TIMEOUT=0` makes it answer once and exit:

```bash
git switch --detach vX.Y.Z
GITHUB_REPOSITORY=skaphos/fathom GH_TOKEN="$(gh auth token)" RELEASE_CI_TIMEOUT=0 \
  ./scripts/check-release-ci.sh HEAD
```

### A tag whose release was never published

A release tag exists from the moment the release PR merges. It is not a
release until the workflow has published it, and it stays if the workflow
never does. Never move or delete such a tag.

The checks that compare against "the last release" take their baseline from
`scripts/latest-published-release.sh`: the CRD compatibility gate
(`scripts/check-crd-compat.sh`) and the upgrade-path tests. The baseline is the
highest final release tag that has a published GitHub Release and is not
listed in `.failed-release-tags.yaml`. A prerelease is never the baseline, so
the fixes between a release candidate and its release are not held against the
candidate, and a candidate that was never published needs no entry.

Which tags are out is decided in a reviewed change, in that file. GitHub is
asked only to confirm it, and the checks fail when the two disagree:

| Tag above the baseline | What the checks do |
| --- | --- |
| Final release, not published yet, tagged less than seven days ago | Skip it: its release can still be on its way. The baseline is the release before |
| Final release, not published, older than seven days, not listed | Fail, until a maintainer has the release published or the tag listed |
| Listed in `.failed-release-tags.yaml` | Skip it |
| Listed, but it has a published GitHub Release | Fail, until the entry is removed |
| A prerelease, published or not | Skip it |

Seven days is long enough for a failed run to be looked at and re-run, after a
weekend if need be. One run of the release workflow takes about an hour and
cannot take more than eight. The seven days count from the tag's own date,
which for an annotated tag is the day it was made.

From the eighth day the checks fail for everyone, on every pull request and on
contributors' machines. That is deliberate, and only a maintainer can clear
it. A pull request that adds the entry passes.

**When a release has failed for good,** add its tag to
`.failed-release-tags.yaml` in the pull request that prepares the patch
release:

```yaml
- tag: vX.Y.Z
  reason: e2e failed on the release commit; replaced by vX.Y.(Z+1)
  issue: https://github.com/skaphos/fathom/issues/NNN
```

The patch release then has to carry this:

- **CRDs.** They are checked against the last published release. The patch
  may take back a field that only X.Y.Z added.
- **`upgrade-path.yaml`.** An entry for X.Y.Z is not released history. In the
  patch's release PR, change its `version` to the patch version, and correct
  `stop` and `sanctioned` if the fix changed them. The gate insists on the
  rename: above the last published release there may be one entry only, for
  the version being cut.
- **Changelog.** release-please keeps the X.Y.Z section and starts the patch's
  notes after it. Add a line to the X.Y.Z section saying the version was not
  published.
- **Version numbers.** X.Y.Z is used up. release-please counts on from it, so
  the next release is a higher version, never X.Y.Z again.

**While a release is still waiting for its checks,** about an hour, avoid
merging changes to CRD schemas or to `upgrade-path.yaml`. They are checked
against the release before, and would be checked against the new one as soon
as it is published. A pull request whose CI ran before the release was
published stays green afterwards, so once the release is out, re-run CI on
every open pull request that touches CRDs or `upgrade-path.yaml`.

To see which release the checks use, from a clone that has the tags:

```bash
./scripts/latest-published-release.sh
```

It needs to reach GitHub; a token is optional (`GH_TOKEN`). Without network it
prints nothing and exits 3. The checks then stop and do not fall back to the
highest tag, because nothing local says whether that tag was published. To run
them offline, name the baseline yourself. It has to be a release tag of your
clone:

```bash
CRD_COMPAT_BASELINE_REF=vX.Y.Z go -C tools tool task crd-compat
CRD_COMPAT_BASELINE_REF=vX.Y.Z go -C tools tool task verify-upgrade-path
```

## Default Deployment Topology

`config/default` is the source of `dist/install.yaml` and the OLM bundle. By
default it renders:

- The operator Namespace, RBAC, CRDs, and Deployment.
- A `controller-manager-metrics-service` exposing `:8443` (HTTPS).
- The Deployment with `--metrics-bind-address=:8443` injected by
  `manager_metrics_patch.yaml`.
- One set of roles per capability (`config/rbac/capabilities/`): a ClusterRole
  for each check kind the operator runs itself and, per built-in adapter, a
  ServiceAccount + read-only ClusterRole + binding and a namespaced
  `impersonate` Role for the operator. What active probes need is in roles of
  their own. These are **generated** from the adapters
  (`task gen:addon-rbac`, gated by `verify-generated`); the operator impersonates
  each addon ServiceAccount at run time so it reads under least privilege rather
  than an aggregate role. This changes adapter reads from cached to live
  (per-check) API calls — impersonation cannot use the manager cache. The full
  matrix is `docs/reference/rbac.md`, and `docs/reference/capabilities.md` lists
  every role by capability.

The operator-side default probe image is `ghcr.io/skaphos/fathom-probe:vX.Y.Z`
(same `vX.Y.Z` as the operator) and is launched on-demand by probe-using
adapters such as the CoreDNS `dns_resolution` family. Override per-AddonCheck
via the `probeImage` threshold or operator-wide via `--probe-image` /
`FATHOM_PROBE_IMAGE` / `probe_image` config.

It does **not** render a Prometheus `ServiceMonitor` by default. To opt in,
uncomment the `components` block in `config/default/kustomization.yaml`:

```yaml
components:
  - ../components/prometheus
```

The component lives at `config/components/prometheus/`. Its
`monitor_tls_patch.yaml` switches the ServiceMonitor from `insecureSkipVerify:
true` to a cert-manager-backed TLS configuration; enable it from the
component's `kustomization.yaml` once cert-manager and the
`cert_metrics_manager_patch` are wired up in the overlay.

## Image Pinning and Deploy-by-Digest Contract

Container builds are hardened for reproducibility and supply-chain integrity:

- **Base images are pinned by digest** (SKA-295). `Dockerfile` pins the
  `golang` builder and the `gcr.io/distroless/static:nonroot` runtime;
  `Dockerfile.probe` and `Dockerfile.node-agent` pin the `golang` builder (their
  runtime is `scratch`). The readable tag is retained alongside the digest
  (`golang:1.27.5@sha256:...`).
  Refresh the digests with `go -C tools tool task images:refresh`, which
  re-resolves each multi-arch index digest (via `crane` or
  `docker buildx imagetools`) and rewrites the pins in place. Run it ad hoc or
  on a schedule and review the diff in a PR.
- **BuildKit cache mounts** (SKA-305) keep the Go module and build caches out of
  image layers. All three Dockerfiles pin the Dockerfile frontend at
  `docker/dockerfile:1.29.0`, so builds require BuildKit (the default for modern
  `docker build` / `buildx`).

**Releases MUST deploy the manager by digest, never by a mutable tag.** The
`config/manager/kustomization.yaml` `images:` transformer maps the placeholder
name `controller` to `ghcr.io/skaphos/fathom-operator`. At release/deploy time,
inject the published digest via the `IMG` variable so kustomize pins it:

```bash
IMG=ghcr.io/skaphos/fathom-operator@sha256:<digest> \
  go -C tools tool task build-installer   # or deploy / bundle
```

This makes `dist/install.yaml` and the OLM bundle reference an immutable,
content-addressed manager image. The `newTag: latest` default in the
transformer is for local development only.

## Probe / Node-Agent Version Lockstep (Automated)

The probe and node-agent image tags the operator falls back to are compiled
into the binary, and the Helm chart renders every image tag from its
`appVersion`. All of these must equal the operator's own release version, or a
plain `kustomize`/`helm install` from a checkout launches stale or unpublished
workloads (this human-gated contract failed for 0.3.0 and 0.3.1, SKA-579).

This is now automated — you no longer hand-edit version tags at release time:

- **release-please bumps every site in the release PR.** Each site carries an
  `x-release-please-version` annotation and is listed under `extra-files` in
  `release-please-config.json`:
  - `DefaultProbeImage` / `DefaultNodeAgentImage` in `internal/app/options.go`
  - `fallbackProbeImage` in `internal/adapter/coredns/adapter.go`
  - `version` and `appVersion` in `deploy/helm/fathom-operator/Chart.yaml`
  - `E2E_PROBE_IMG` / `E2E_NODE_AGENT_IMG` in `Taskfile.yml`
  - pinned `probeImage` sample override in
    `config/samples/fathom_v1_addoncheck_coredns.yaml` (the sample sets
    `policy.dns_resolution.thresholds.probeImage`, which overrides the operator
    default; the pin must match the kind-loaded e2e probe tag)
- **CI enforces lockstep.** The `version-lockstep` job (and
  `go -C tools tool task verify-version-lockstep`) runs
  `scripts/check-version-lockstep.sh`, which fails the build if any of those
  sites drifts from the version in `.release-please-manifest.json`. A guard test
  (`scripts/version_lockstep_gate_test.go`) also asserts the gate stays in sync
  and actually detects drift.
- **Do not hand-bump the Helm chart version on ordinary PRs.** Chart content
  (templates, values, synced CRDs) can change mid-cycle; `version` /
  `appVersion` stay at the last released value until the release PR. Chart
  testing disables `check-version-increment` (`.github/ct.yaml`) so `ct lint`
  does not fight the lockstep gate.

So the flow is: land Conventional Commits, review the release PR (which already
carries the bumped tags), merge. If you ever hand-bump a tag, the
`version-lockstep` gate catches a missed sibling before merge.

**Follow-ups (not in scope here):** the compiled defaults are pinned by tag, not
digest — digest pinning is impractical for the compiled default because the
probe/node-agent digest does not exist until the release build runs (after the
release PR is cut); if desired, pin at deploy time via `--probe-image` /
`--node-agent-image` with a `@sha256:` reference. The node-agent image is not
yet published at all (SKA-531). User-facing docs and samples that mention the
default image tag are corrected per release but are not yet part of the gate.

## Notes

- The release flow is aligned to `Taskfile.yml` targets (`docker-buildx-push`,
  `probe-docker-buildx-push`, `node-agent-docker-buildx-push`,
  `build-installer`, `bundle`, `bundle-build`, `bundle-push`, `catalog-build`,
  `catalog-push`).
- No Homebrew cask publishing — Fathom is delivered as container/bundle images.

The fathomctl archives also stamp the source Git revision for runtime-definition
collision preflight. `definition collisions` reports both version and build and
refuses verification when either is unknown; use the target release binary.

## Runtime definition operations (qualification preview)

Runtime loading remains off by default. Helm's `runtimeLoading.enabled: true`
emits the operator's `--runtime-loading-enabled` flag; false emits no runtime
flag so environment/config-file opt-in remains available. Enabling it
requires leader election even for one replica and an explicit operator namespace
containing the configured leader Lease. Keep this feature out of a release until
the [full real-cluster installation and rollback qualification](specs/012-addon-definition-runtime/tasks.md)
passes. The separate [#256 ratio-contract decision](https://github.com/skaphos/fathom/issues/256)
is still a release dependency; this feature does not resolve it.

Before upgrading, run `fathomctl definition collisions` from the **target**
release. Its printed version/build and bundled compiled inventory are the
comparison authority. A collision exits 1; missing build metadata, inventory
or cluster verification exits 2. Review and remove conflicting runtime names
before upgrading. Follow the [runtime definition guide](docs/guides/addon-definitions.md)
to render offline grants, install the definition and dedicated reader account,
then create a disabled binding with their live UIDs. Recreating either resource
requires a new reviewed binding; status alone never delegates authority.

For rollback, disable each binding and, while the runtime loader and leader
election still run, independently verify a current leader's matching-generation
drain with `fathomctl definition drain`. Revoke its reader and impersonation
grants, then export complete runtime state before turning runtime loading off or
downgrading. Store the exported files outside the cluster before replacing the
binary. Fathom v0.5.1 lacks the newer `status.lastSuccessfulEvaluation`,
freshness and `latestAttempt` fields; an older binary may replace or remove those
status fields. Transition-only reports may also omit the newest same-verdict
revision/evidence. Back up full AddonCheck objects and status as both YAML and
JSON, not just HealthReports, definitions and bindings. After an older-binary
rollback, stop all old pods and run the new binary with runtime loading off,
bindings disabled and reader/impersonation grants revoked. Restore each affected
AddonCheck's exported raw status through the status subresource only after
checking its unchanged UID and generation; use a JSON Patch resourceVersion test
to reject concurrent writes. Verify the original evidence and `observedAt`, and
leave immutable HealthReports untouched. The exact backup and restore commands
are in the [runtime definition guide](docs/guides/addon-definitions.md#changes-drain-and-rollback).
The bounded source-built v0.5.1 downgrade, guarded restore and fresh same-verdict
re-enable trial passed; see the [operations qualification record](specs/012-addon-definition-runtime/operations-qualification.md).
This does not qualify a released chart upgrade or historical new-builtin behavior.
Give the CLI
principal `get` on the exact operator-namespace Lease and binding. Drain is an
observation with a leadership race after the final read, not atomic RBAC
revocation. Retain definitions, bindings, CRDs and HealthReport history; stale or
unavailable evidence keeps its original source and time. A completed all-Skipped
run records fresh Skipped evidence with `NoChecksEvaluated` coverage. Before
re-enabling, repeat target-release collision preflight, UID and grant review,
Lease configuration checks, and a fresh run. The
[clarification supplement](specs/012-addon-definition-runtime/contracts/decision-supplement.md)
defines the election, Skipped and target-inventory decisions.
Same-UID definition edits retain delegation and require Git review; a recreated
definition or reader account needs a fresh binding. The new resources' alpha
schema track is separate from the
[`v1alpha1` to `v1` freeze issue #149](https://github.com/skaphos/fathom/issues/149).
