#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Rillan AI LLC
# SPDX-License-Identifier: MIT
#
# Print the tag of the latest published release: the baseline for everything
# that compares against "the last release" (skaphos/fathom#465). Today that is
# scripts/check-crd-compat.sh and scripts/upgrade_path_gate_test.go.
#
# A release tag is pushed when the release PR merges, before anything is
# published, and it stays if the release then fails (RELEASE.md, "A tag whose
# release was never published"). So the highest tag is not always a release
# anyone could install.
#
# Which tag is the baseline is decided in the repository, in a reviewed
# change, and GitHub is asked only to confirm it:
#
#   - .failed-release-tags.yaml lists the release tags whose release failed for
#     good. They are never a baseline.
#   - The baseline is the highest final release tag (vX.Y.Z, no prerelease)
#     that is not listed there and has a published GitHub Release, meaning one
#     that is not a draft. A prerelease is never the baseline, published or
#     not: the fixes between a release candidate and its release must not
#     count as incompatible changes.
#   - Every final release tag above the baseline has to be accounted for:
#       listed                       skipped.
#       not published, not listed    skipped while its release can still be
#                                    in flight (in_flight_window, by the
#                                    tag's own date); after that this script
#                                    fails until a maintainer has the release
#                                    published or the tag listed.
#     A prerelease above the baseline is skipped either way. It cannot be the
#     baseline, so nothing has to be decided about it, and a round of release
#     candidates takes longer than the window.
#   - A listed tag that does have a published release fails, until the entry
#     is removed. That holds for a prerelease too.
# So the baseline changes when a release is published, and otherwise only
# through the list.
#
# A tag's own date is the tagger's date of an annotated tag and the commit's
# date of a lightweight one. Release tags are annotated (release-please.yml,
# and `git tag -a` by hand), so that is the day the release was cut.
#
# Only release tags count: "v" followed by a release version as
# scripts/release-version.sh defines it. Other tags (v2, vNext, nightly) are
# ignored wherever they are.
#
# Usage, from inside a clone that has the release tags:
#   scripts/latest-published-release.sh
#
# Output and exit status:
#   0, a tag on stdout   the baseline.
#   0, nothing on stdout the clone has no release tag: nothing to compare
#                        against. With RELEASE_BASELINE_REQUIRED set this is
#                        exit 1 instead.
#   1                    the tags, the list and GitHub do not agree, or there
#                        is no baseline where one is required. stderr says
#                        what to change. Never a reason to go without a
#                        baseline.
#   3                    cannot tell: GitHub could not be read, or the clone
#                        lacks a release tag that GitHub has. Nothing is
#                        printed. This script never guesses; callers stop and
#                        say how to name the baseline by hand.
#   2                    wrong usage.
#
# Environment:
#   RELEASE_BASELINE_REQUIRED  Set (to anything) where a baseline must exist:
#                              the CI job that fetches the tags. A clone
#                              without release tags is then a failure.
#   RELEASE_REPOSITORY         owner/name whose releases count (default:
#                              skaphos/fathom). Not GITHUB_REPOSITORY: in a
#                              fork's own CI that is the fork, which has the
#                              tags but not the releases.
#   GH_TOKEN                   Token for the API. Optional: the releases of a
#                              public repository can be read without one, at
#                              GitHub's anonymous rate limit. Reading releases
#                              needs contents: read, which every job has.
#   GITHUB_API_URL             API root (default: https://api.github.com).
#   RELEASE_LOOKUP_ATTEMPTS    Tries per request (default: 3). A try gives
#                              up connecting after 10 seconds and altogether
#                              after 30.
#   RELEASE_LOOKUP_DELAY       Seconds between tries (default: 2).
#
# Requires git, curl and python3 (the answer is JSON, and jq is not a
# repository dependency).

set -euo pipefail

# How long after its tag a release can still be on its way. One run of the
# release workflow is over within eight hours at the very worst: its checks
# job stops after 100 minutes and GitHub stops any job after six hours. What
# takes longer is a person: a failed run is looked into and re-run, perhaps
# after a weekend. Seven days covers that. A longer window costs nothing in
# the meantime, because the baseline is the release before either way; the
# limit only makes sure the question "failed for good?" gets answered.
in_flight_window=$((7 * 24 * 3600))

failed_tags_file=".failed-release-tags.yaml"
api="${GITHUB_API_URL:-https://api.github.com}"
repo="${RELEASE_REPOSITORY:-skaphos/fathom}"
token="${GH_TOKEN:-}"
attempts="${RELEASE_LOOKUP_ATTEMPTS:-3}"
delay="${RELEASE_LOOKUP_DELAY:-2}"
required="${RELEASE_BASELINE_REQUIRED:-}"
# More pages than this of 100 releases each is not a release list.
max_pages=20

# release_version_re: what a release version looks like.
# shellcheck source=scripts/release-version.sh
source "$(dirname "${BASH_SOURCE[0]}")/release-version.sh"

usage() {
  echo "latest-published-release: $1" >&2
  echo "usage: $0" >&2
  exit 2
}

cannot_tell() {
  echo "latest-published-release: cannot tell which release is the latest published one: $1" >&2
  exit 3
}

[[ $# -eq 0 ]] || usage "takes no arguments"
[[ "${repo}" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] ||
  usage "RELEASE_REPOSITORY must be <owner>/<name>, got '${repo}'"
[[ "${attempts}" =~ ^[1-9][0-9]*$ ]] || usage "RELEASE_LOOKUP_ATTEMPTS must be a positive number, got '${attempts}'"
[[ "${delay}" =~ ^[0-9]+$ ]] || usage "RELEASE_LOOKUP_DELAY must be whole seconds, got '${delay}'"
for tool in git curl python3; do
  command -v "${tool}" >/dev/null || usage "${tool} is required and not on PATH"
done

top=$(git rev-parse --show-toplevel 2>/dev/null) || usage "not inside a git clone"

workdir=$(mktemp -d)
trap 'rm -rf "${workdir}"' EXIT

# Every v* tag with its own date: the tagger's for an annotated tag, the
# commit's otherwise. Which of them are release tags is decided below.
git for-each-ref --format='%(refname:short)%09%(creatordate:unix)' 'refs/tags/v*' >"${workdir}/tags"

# decide is the whole decision, given the clone's tags, the list of failed
# releases and, once fetched, GitHub's release list. Isolated mode (-I): only
# the standard library is imported, whatever the working directory holds.
decide() {
  python3 -I - "$@" <<'PYEOF'
import json
import os
import re
import sys
import time

mode, workdir, list_path, version_re, repo, window, required = sys.argv[1:8]
LIST = os.path.basename(list_path)
VERSION = re.compile(version_re)


def say(message):
    print(f"latest-published-release: {message}", file=sys.stderr)


def is_release_tag(tag):
    return tag.startswith("v") and VERSION.match(tag[1:]) is not None


def is_final(tag):
    return "-" not in tag


def precedence(tag):
    """Sort key in semver order: a prerelease below its release, numeric
    identifiers below alphanumeric ones, numbers by value."""
    core, _, prerelease = tag[1:].partition("-")
    numbers = tuple(int(part) for part in core.split("."))
    if not prerelease:
        return (numbers, 1, ())
    identifiers = tuple(
        (0, int(part), "") if part.isdigit() else (1, 0, part) for part in prerelease.split(".")
    )
    return (numbers, 0, identifiers)


def local_tags():
    """Release tags of the clone, with the date of each."""
    tags = {}
    with open(os.path.join(workdir, "tags"), encoding="utf-8") as handle:
        for line in handle:
            tag, _, date = line.rstrip("\n").partition("\t")
            if is_release_tag(tag):
                tags[tag] = int(date or 0)
    return tags


def failed_tags():
    """Tags the list names. The format is the one the file documents: a flat
    list of flat key/value mappings, each with tag, reason and issue."""
    entries, entry = [], None
    if not os.path.exists(list_path):
        return {}
    for number, raw in enumerate(open(list_path, encoding="utf-8"), 1):
        # As YAML reads it: "#" starts a comment at the start of a line or
        # after a space, so an issue written as a bare #123 is one.
        line = re.sub(r"(^|\s)#.*$", "", raw.rstrip("\n")).rstrip()
        if not line.strip() or line.strip() == "[]":
            continue
        if line.startswith("- "):
            entry = {}
            entries.append(entry)
            line = "  " + line[2:]
        if entry is None or not line.startswith("  ") or ":" not in line:
            raise ValueError(f"{LIST}:{number}: expected `- tag: vX.Y.Z` list entries")
        key, _, value = line.strip().partition(":")
        if key in entry:
            raise ValueError(f"{LIST}:{number}: {key} is set twice in one entry")
        entry[key.strip()] = value.strip().strip("'\"")
    failed = {}
    for position, item in enumerate(entries, 1):
        if set(item) != {"tag", "reason", "issue"} or not all(item.values()):
            raise ValueError(
                f"{LIST}: entry {position} needs exactly tag, reason and issue, each with a value "
                "(write the issue as a URL or in quotes: a bare #123 is a YAML comment)")
        if not is_release_tag(item["tag"]):
            raise ValueError(f"{LIST}: entry {position}: {item['tag']} is not a release tag")
        if item["tag"] in failed:
            raise ValueError(f"{LIST}: {item['tag']} is listed twice")
        failed[item["tag"]] = item["reason"]
    return failed


def published_tags():
    """Release tags with a GitHub Release that is not a draft."""
    published = set()
    for name in sorted(os.listdir(workdir)):
        if not name.startswith("page-"):
            continue
        with open(os.path.join(workdir, name), encoding="utf-8") as handle:
            releases = json.load(handle)
        if not isinstance(releases, list):
            raise ValueError("not a list of releases")
        for release in releases:
            tag, draft = release["tag_name"], release["draft"]
            if not isinstance(tag, str) or not isinstance(draft, bool):
                raise ValueError("a release without a tag name or draft flag")
            if not draft and is_release_tag(tag):
                published.add(tag)
    return published


def count_page(path):
    with open(path, encoding="utf-8") as handle:
        releases = json.load(handle)
    if not isinstance(releases, list):
        raise ValueError("not a list of releases")
    return len(releases)


def main():
    if mode == "count":
        print(count_page(list_path))
        return 0

    tags = local_tags()
    failed = failed_tags()
    if mode == "tags":
        # Before anything is fetched: is there a release tag at all?
        if tags:
            return 0
        if required:
            say("this clone has no release tag, and a baseline is required here (RELEASE_BASELINE_REQUIRED): "
                "fetch the tags, for example with fetch-depth: 0")
            return 1
        say("this clone has no release tag: nothing to compare against")
        return 4

    published = published_tags()
    problems = []

    for tag in sorted(failed, key=precedence):
        if tag not in tags:
            problems.append(
                f"{LIST} lists {tag}, which is not a tag of this clone: fetch the tags, or correct the entry")
        elif tag in published:
            problems.append(
                f"{LIST} lists {tag} as a failed release, but it has a published GitHub Release in {repo}: "
                "remove the entry")

    finals = sorted((tag for tag in tags if is_final(tag)), key=precedence, reverse=True)
    baseline = next((tag for tag in finals if tag in published and tag not in failed), None)
    above = (lambda tag: baseline is None or precedence(tag) > precedence(baseline))

    # A release GitHub has and this clone does not would be skipped without a
    # word, and an older baseline used in its place.
    missing = sorted((tag for tag in published if is_final(tag) and tag not in tags and above(tag)), key=precedence)
    if missing:
        say(f"{repo} has published {', '.join(missing)}, which this clone has no tag for: "
            "fetch the tags (git fetch --tags) and run this again")
        return 3

    now = int(time.time())
    decide = (
        f"A maintainer decides which: the release is published, or the tag is listed in {LIST} as a failed "
        "release (RELEASE.md, 'A tag whose release was never published'). A pull request that adds the entry "
        "passes this check.")
    for tag in sorted((tag for tag in tags if above(tag)), key=precedence, reverse=True):
        if tag in failed or tag in published:
            continue
        age = now - tags[tag]
        if -3600 <= age < int(window):
            say(f"{tag} is tagged and has no published GitHub Release yet; its release can still be in flight, "
                "so it is not the baseline")
        elif not is_final(tag):
            say(f"{tag} is a prerelease with no published GitHub Release; a prerelease is never the baseline, "
                "so nothing has to be decided about it")
        elif age < 0:
            problems.append(
                f"{tag} has no published GitHub Release in {repo}, is not listed in {LIST}, and its tag is dated "
                f"{-age // 3600} hours in the future, so it cannot be told how long its release has been under "
                f"way. {decide}")
        else:
            problems.append(
                f"{tag} was tagged {age // 86400} days ago, has no published GitHub Release in {repo} and is not "
                f"listed in {LIST}. {decide}")

    if baseline is None and not problems:
        problems.append(f"none of this clone's release tags is a published final release in {repo}")
    if problems:
        for problem in problems:
            say(problem)
        say("the baseline is decided in a reviewed change, so nothing is assumed here")
        return 1
    for tag in sorted(failed, key=precedence, reverse=True):
        if above(tag):
            say(f"{tag} is listed in {LIST} as a failed release; it is not the baseline")
    print(baseline)
    return 0


try:
    sys.exit(main())
except (OSError, ValueError, KeyError, TypeError) as err:
    # A list that cannot be read is a problem to fix (1). An answer from
    # GitHub that cannot be read leaves the question open (3).
    unreadable_list = isinstance(err, ValueError) and str(err).startswith(LIST)
    say(str(err) if unreadable_list else f"unreadable answer: {type(err).__name__}: {err}")
    sys.exit(1 if unreadable_list else 3)
PYEOF
}

decide_args=("${workdir}" "${top}/${failed_tags_file}" "${release_version_re}" "${repo}" "${in_flight_window}" "${required}")

# No release tag: nothing to ask GitHub about.
status=0
decide tags "${decide_args[@]}" || status=$?
case "${status}" in
  0) ;;
  4) exit 0 ;;
  *) exit "${status}" ;;
esac

# fetch saves one page of the release list. It returns non-zero, with the
# reason in fetch_error, unless the transfer completed with HTTP 200. The
# token is passed on stdin so it never appears in a process listing.
fetch_error=""
fetch() {
  local page="$1" out="$2" with_token="$3" status rc=0
  status=$(
    if [[ -n "${with_token}" ]]; then
      printf 'header = "Authorization: Bearer %s"\n' "${with_token}"
    fi | curl --silent --config - --connect-timeout 10 --max-time 30 \
      --header "Accept: application/vnd.github+json" \
      --header "X-GitHub-Api-Version: 2022-11-28" \
      --output "${out}" --write-out '%{http_code}' \
      "${api}/repos/${repo}/releases?per_page=100&page=${page}" 2>/dev/null
  ) || rc=$?
  if ((rc != 0)); then
    fetch_error="transfer failed (curl exit ${rc})"
    return 1
  fi
  if [[ "${status}" != "200" ]]; then
    fetch_error="HTTP ${status}"
    return 1
  fi
}

# fetch_page tries a page a few times. A token GitHub rejects is dropped for
# the rest of the run: a public repository's releases need none, and a stale
# token in the environment should not hide them.
fetch_page() {
  local page="$1" out="$2" try
  for ((try = 1; try <= attempts; try++)); do
    if fetch "${page}" "${out}" "${token}"; then
      return 0
    fi
    if [[ "${fetch_error}" == "HTTP 401" && -n "${token}" ]]; then
      echo "latest-published-release: GitHub rejected GH_TOKEN; reading ${repo} without it" >&2
      token=""
      try=0
      continue
    fi
    # A repository that does not exist will not start to.
    [[ "${fetch_error}" != "HTTP 404" ]] || break
    ((try == attempts)) || sleep "${delay}"
  done
  return 1
}

for ((page = 1; ; page++)); do
  ((page <= max_pages)) || cannot_tell "${repo} lists more than ${max_pages} pages of releases"
  out="${workdir}/page-$(printf '%03d' "${page}").json"
  fetch_page "${page}" "${out}" ||
    cannot_tell "GET ${api}/repos/${repo}/releases: ${fetch_error}"
  count=$(decide count "${workdir}" "${out}" "${release_version_re}" "${repo}" 0 "") ||
    cannot_tell "the release list of ${repo} could not be read"
  ((count == 100)) || break
done

decide baseline "${decide_args[@]}"
