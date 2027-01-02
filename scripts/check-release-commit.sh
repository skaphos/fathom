#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Rillan AI LLC
# SPDX-License-Identifier: MIT
#
# Fail unless a v* tag names a release commit on main (SCM-2,
# skaphos/fathom#257).
#
# release.yml runs this first, before anything is built, pushed or signed. All
# of these must hold:
#   1. the tag is vX.Y.Z or vX.Y.Z-prerelease;
#   2. the commit is reachable from origin/main;
#   3. its subject is the release PR's, for the tag's version;
#   4. .release-please-manifest.json at the commit carries the tag's version,
#      and a different one at the commit's parent.
# It does not check that the version is higher than the previous one: choosing
# the next version is release-please's job, reviewed in the release PR.
#
# Releases come from squash-merged release PRs, the only merge method this
# repository allows. A merge commit has a different subject and is rejected.
#
# A tag-triggered workflow runs from the tagged commit, so this check
# complements the repository's tag ruleset and does not replace it. See
# RELEASE.md, "Who can trigger a release".
#
# Usage, from inside a full clone (not a shallow one):
#   scripts/check-release-commit.sh <tag> [<commit>]
# <commit> defaults to HEAD, the tree the workflow is about to build.

set -euo pipefail

manifest=".release-please-manifest.json"
main_ref="refs/remotes/origin/main"
number='(0|[1-9][0-9]*)'
# A semver prerelease identifier: a number without a leading zero, or anything
# containing a letter or hyphen.
identifier="(${number}|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
version_re="^${number}\.${number}\.${number}(-${identifier}(\.${identifier})*)?$"

fail() {
  echo "error: $1" >&2
  echo "  Refusing to release. See RELEASE.md, 'Who can trigger a release'." >&2
  exit 1
}

# manifest_version prints the root package version recorded at a commit, or
# fails when the manifest is missing or its version is absent or malformed.
# sed rather than jq, as in check-version-lockstep.sh: contributors run the
# tests for this script and may not have jq.
manifest_version() {
  local found
  found=$(git show "$1:${manifest}" 2>/dev/null |
    sed -n 's/.*"\."[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p') || return 1
  [[ "${found}" =~ ${version_re} ]] || return 1
  echo "${found}"
}

if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "usage: $0 <tag> [<commit>]" >&2
  exit 2
fi
tag="$1"
version="${tag#v}"
if [[ "${tag}" != v* || ! "${version}" =~ ${version_re} ]]; then
  fail "malformed release tag '${tag}': want vX.Y.Z or vX.Y.Z-prerelease"
fi

commit=$(git rev-parse --quiet --verify --end-of-options "${2:-HEAD}^{commit}") ||
  fail "'${2:-HEAD}' is not a commit in this repository"

if [[ "$(git rev-parse --is-shallow-repository)" != "false" ]]; then
  fail "shallow clone: cannot check ancestry, fetch the full history"
fi
git rev-parse --quiet --verify "${main_ref}^{commit}" >/dev/null ||
  fail "${main_ref} is missing, fetch main first"

git merge-base --is-ancestor "${commit}" "${main_ref}" ||
  fail "commit ${commit} is not reachable from origin/main"

# The release PR's title, with the optional " (#NNN)" GitHub appends on squash.
# This is stricter than release-please.yml, which tags on the prefix
# "chore(main): release " alone: a release PR whose title was edited after that
# prefix is tagged and then rejected here, with nothing published. The second
# form is the one used up to 0.3.0, kept so the check holds for every release
# since 0.1.0.
subject=$(git log -1 --format=%s "${commit}")
case "$(sed -E 's/ \(#[0-9]+\)$//' <<<"${subject}")" in
  "chore(main): release ${version}" | "chore(release): bump . to ${version}") ;;
  *) fail "commit ${commit} is not the release commit for ${version}: its subject is '${subject}'" ;;
esac

committed=$(manifest_version "${commit}") ||
  fail "no valid version in ${manifest} at ${commit}"
if [[ "${committed}" != "${version}" ]]; then
  fail "tag ${tag} does not match ${manifest} at ${commit}, which says ${committed}"
fi

previous=$(manifest_version "${commit}^") ||
  fail "no valid version in ${manifest} at the parent of ${commit}"
if [[ "${previous}" == "${version}" ]]; then
  fail "commit ${commit} does not change the version: its parent already carries ${version}"
fi

echo "ok: ${tag} is the release commit ${commit} on main (${previous} -> ${version})"
