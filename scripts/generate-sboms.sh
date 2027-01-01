#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Rillan AI LLC
# SPDX-License-Identifier: MIT
#
# Generate one SPDX SBOM per platform for each multi-arch image (SCM-1,
# skaphos/fathom#257).
#
# Syft resolves a multi-arch index to a single platform's image, so an SBOM
# taken from the index would describe one platform while appearing to cover
# all of them. This resolves the platform manifests inside each index and scans
# those by digest, so an SBOM can be attested to exactly what it describes.
#
# Usage:
#   SYFT=<path> scripts/generate-sboms.sh <version> <out-dir> <name@digest> [...]
#
# Writes <out-dir>/<image>-<version>_linux_<arch>.spdx.json and prints one
# "<image>_<arch>=<platform digest>" line per SBOM on stdout, the form
# $GITHUB_OUTPUT takes. Everything else goes to stderr.

set -euo pipefail

syft="${SYFT:-syft}"
# release.yml has one attest step per image and platform, so a change here
# needs a matching change there.
want_platforms="linux/amd64 linux/arm64"

if [[ $# -lt 3 ]]; then
  echo "usage: $0 <version> <out-dir> <name@digest> [<name@digest> ...]" >&2
  exit 2
fi
version="$1"
out="$2"
shift 2

fail() {
  echo "error: $1" >&2
  exit 1
}

mkdir -p "${out}"
for ref in "$@"; do
  [[ "${ref}" =~ ^[^@]+@sha256:[0-9a-f]{64}$ ]] || fail "'${ref}' is not pinned by digest"
  name="${ref%@*}"
  image="${name##*/}"

  # BuildKit also lists its own attestation manifests, as unknown/unknown.
  manifests=$(docker buildx imagetools inspect "${ref}" --format \
    '{{range .Manifest.Manifests}}{{.Platform.OS}}/{{.Platform.Architecture}} {{.Digest}}{{"\n"}}{{end}}' |
    sed -e '/^unknown\//d' -e '/^$/d' | sort)
  platforms=$(cut -d' ' -f1 <<<"${manifests}" | paste -sd' ' -)
  [[ "${platforms}" == "${want_platforms}" ]] ||
    fail "${ref} has platforms '${platforms}', want '${want_platforms}'"

  while read -r platform digest; do
    arch="${platform#linux/}"
    file="${out}/${image}-${version}_linux_${arch}.spdx.json"
    # registry: reads the manifest straight from the registry. Going through a
    # local Docker daemon records a locally computed digest instead.
    SYFT_CHECK_FOR_APP_UPDATE=false "${syft}" scan "registry:${name}@${digest}" \
      --quiet --output "spdx-json=${file}" </dev/null >&2
    # Syft records what it scanned as a package URL. Check it names this
    # digest and architecture before anyone signs a claim that it does.
    grep -qF "@sha256%3A${digest#sha256:}?arch=${arch}" "${file}" ||
      fail "${file} does not describe ${name}@${digest} (${arch})"
    echo "ok: ${file} describes ${name}@${digest}" >&2
    echo "${image}_${arch}=${digest}"
  done <<<"${manifests}"
done
