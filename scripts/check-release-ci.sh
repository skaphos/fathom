#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Rillan AI LLC
# SPDX-License-Identifier: MIT
#
# Fail unless CI and the full kind e2e suite passed on a commit on main
# (skaphos/fathom#442).
#
# release.yml runs this after check-release-commit.sh and before anything is
# built, pushed or signed. The release tag is pushed about a minute after the
# release PR merges, so the CI and e2e runs that the same push to main started
# are usually still running. This script waits for them; it starts nothing.
#
# For each of ci.yml and e2e.yml, all of these must hold:
#   1. a run exists for the commit from the push to main (the newest one, if
#      there are several);
#   2. the run completed with the conclusion "success";
#   3. every job of its latest attempt concluded "success". "skipped" is
#      accepted only for the CI jobs that are pull-request only
#      (ci_skipped_on_push);
#   4. every job a push to main must run is in that job list
#      (ci_required_jobs, e2e_required_jobs), so a short or empty list never
#      passes;
#   5. for e2e, a job ran for every shard of the full matrix, as
#      scripts/e2e-shards.sh plans it without a base ref. A successful e2e run
#      alone does not prove that: the planner may plan fewer shards, or none.
#
# What happens otherwise:
#   - failed, cancelled, timed out, a skipped job, a missing job or shard:
#       fail at once. A re-run can change this; waiting cannot.
#   - queued or running (this includes a run being re-run):
#       wait, and fail after RELEASE_CI_TIMEOUT.
#   - no run for the commit:
#       wait RELEASE_CI_MISSING_GRACE for it to appear, then fail.
#   - the API answers 401 or 404 (bad token, wrong repository), or a 403
#     that is not a rate limit (the token lacks a permission):
#       fail at once. Waiting cannot change this either.
#   - the API cannot be read otherwise (rate limit, server error, failed
#     transfer, unreadable answer):
#       retry, and fail after RELEASE_CI_TIMEOUT. Never a pass.
#     A 429 is always a rate limit. A 403 is one when the answer carries
#     x-ratelimit-remaining: 0 or a retry-after header, or its message says
#     "rate limit", which is how GitHub documents its two kinds of limit.
# A failure publishes nothing. See RELEASE.md, "If CI or e2e did not pass".
#
# Usage, from inside a clone with the commit checked out:
#   scripts/check-release-ci.sh [<commit>]
# <commit> defaults to HEAD, the tree the workflow is about to build. Check
# that commit out first: the job names and the shard list the run is held to
# come from this script and scripts/e2e-shards.sh in the working tree, not
# from <commit>.
#
# Environment:
#   GITHUB_REPOSITORY         owner/name (set by GitHub Actions). Required.
#   GH_TOKEN                  Token for the API; needs only actions: read.
#                             Optional for a public repository.
#   GITHUB_API_URL            API root (default: https://api.github.com).
#   RELEASE_CI_TIMEOUT        Seconds to wait in total (default: 5400).
#   RELEASE_CI_INTERVAL       Seconds between polls (default: 60).
#   RELEASE_CI_MISSING_GRACE  Seconds to wait for a missing run (default: 300).
# Nothing here skips a check: the three numbers only change how long it waits.
#
# Requires git, curl and python3 (the API answers are JSON, and jq is not a
# repository dependency).

set -euo pipefail

ci_workflow=".github/workflows/ci.yml"
e2e_workflow=".github/workflows/e2e.yml"
# Job names, comma-separated. scripts/release_ci_gate_test.go keeps the three
# lists in step with ci.yml and e2e.yml.
# The CI jobs a push to main runs: each must be in the run's job list.
ci_required_jobs="REUSE,Verify Generated,Version Lockstep,CRD Schema Compatibility,Lint,Test,Static Analysis,Build,CI Summary"
# The CI jobs that only run on pull requests: these may be skipped.
ci_skipped_on_push="DCO"
# The e2e jobs besides the shards, which come from scripts/e2e-shards.sh.
e2e_required_jobs="plan shards,kind e2e"

api="${GITHUB_API_URL:-https://api.github.com}"
repo="${GITHUB_REPOSITORY:-}"
token="${GH_TOKEN:-}"
timeout="${RELEASE_CI_TIMEOUT:-5400}"
interval="${RELEASE_CI_INTERVAL:-60}"
missing_grace="${RELEASE_CI_MISSING_GRACE:-300}"
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

usage() {
  echo "error: $1" >&2
  echo "usage: GITHUB_REPOSITORY=<owner>/<name> $0 [<commit>]" >&2
  exit 2
}

fail() {
  echo "error: $1" >&2
  echo "  Refusing to release. See RELEASE.md, 'If CI or e2e did not pass'." >&2
  exit 1
}

[[ $# -le 1 ]] || usage "too many arguments"
[[ "${repo}" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] ||
  usage "GITHUB_REPOSITORY must be <owner>/<name>, got '${repo}'"
for knob in "${timeout}" "${interval}" "${missing_grace}"; do
  [[ "${knob}" =~ ^[0-9]+$ ]] || usage "timeouts must be whole seconds, got '${knob}'"
done
for tool in git curl python3; do
  command -v "${tool}" >/dev/null || usage "${tool} is required and not on PATH"
done
# Base 10, so that a leading zero is not read as octal.
timeout=$((10#${timeout}))
missing_grace=$((10#${missing_grace}))

commit=$(git rev-parse --quiet --verify --end-of-options "${1:-HEAD}^{commit}") ||
  fail "'${1:-HEAD}' is not a commit in this repository"

# The full matrix, from the planner at this checkout: the tagged commit's own
# e2e.yml used the same script to plan the run being checked.
shards=$(bash "${script_dir}/e2e-shards.sh") ||
  fail "scripts/e2e-shards.sh could not plan the full e2e matrix"

workdir=$(mktemp -d)
trap 'rm -rf "${workdir}"' EXIT

# judge reads one saved API answer and prints a verdict line. Exit 3 means the
# answer could not be read, with the reason on stderr; the caller treats that
# as "unknown", not a pass. It runs in Python's isolated mode (-I), so it
# imports only the standard library, whatever the working directory holds.
judge=$(
  cat <<'PYEOF'
import json
import sys


def load(path):
    with open(path, encoding="utf-8") as handle:
        return json.load(handle)


def run_verdict(path, sha, workflow):
    """One line for the workflow's run on sha: state, run id, URL, detail.

    state is missing, wait, fail, or done (completed with success).
    """
    doc = load(path)
    runs = doc["workflow_runs"]
    if doc["total_count"] > len(runs):
        return ("fail", "-", "-", "more runs for this commit than one page holds")
    # The request already filters; filter again so that an answer for another
    # commit, event or branch can never count.
    mine = [
        run
        for run in runs
        if run["head_sha"] == sha
        and run["event"] == "push"
        and run["head_branch"] == "main"
        and run["path"] == workflow
    ]
    if not mine:
        return ("missing", "-", "-", "no run for this commit from a push to main")
    run = max(mine, key=lambda candidate: candidate["run_number"])
    run_id, url = str(run["id"]), run["html_url"]
    if run["status"] != "completed":
        return ("wait", run_id, url, str(run["status"]))
    if run["conclusion"] != "success":
        return ("fail", run_id, url, f"concluded {run['conclusion']}")
    return ("done", run_id, url, "concluded success")


def jobs_verdict(path, skippable, required):
    """One line for a successful run's jobs: state and detail.

    state is pass, wait or fail.
    """
    doc = load(path)
    jobs = doc["jobs"]
    if doc["total_count"] > len(jobs):
        return ("fail", "more jobs than one page holds")
    if not jobs:
        return ("fail", "the run lists no jobs")
    waiting, problems = [], []
    for job in jobs:
        name, conclusion = job["name"], job["conclusion"]
        if job["status"] != "completed":
            waiting.append(name)
        elif conclusion == "success" or (conclusion == "skipped" and name in skippable):
            continue
        else:
            problems.append(f"job '{name}' concluded {conclusion}")
    names = {job["name"] for job in jobs}
    problems += [f"job '{name}' did not run" for name in required if name not in names]
    if problems:
        return ("fail", "; ".join(problems))
    if waiting:
        return ("wait", "jobs not completed: " + ", ".join(waiting))
    return ("pass", f"{len(jobs)} jobs passed")


def main(argv):
    try:
        if argv[0] == "message":
            # The first line of an error answer's message, shortened.
            print(str(load(argv[1])["message"]).splitlines()[0][:200])
            return 0
        if argv[0] == "run":
            verdict = run_verdict(argv[1], argv[2], argv[3])
        else:
            skippable = [name for name in argv[2].split(",") if name]
            required = [name for name in argv[3].split(",") if name]
            if not required:
                raise ValueError("no required jobs")
            if argv[4]:
                shards = json.loads(argv[4])
                if not shards or not all(isinstance(shard, str) for shard in shards):
                    raise ValueError("no shards")
                required += [f"e2e ({shard})" for shard in shards]
            verdict = jobs_verdict(argv[1], skippable, required)
    except (OSError, ValueError, KeyError, TypeError, IndexError) as err:
        print(f"{type(err).__name__}: {err}", file=sys.stderr)
        return 3
    print("\t".join(verdict))
    return 0


sys.exit(main(sys.argv[1:]))
PYEOF
)

# api_get saves one API answer. It returns non-zero, with the reason in
# api_error, unless the transfer completed with HTTP 200. api_state is then
# "unknown", or "fail" for an answer that waiting will not change. The token
# is passed on stdin so it never appears in a process listing.
api_error=""
api_state=""
api_get() {
  local path="$1" out="$2" status rc=0
  api_state="unknown"
  status=$(
    if [[ -n "${token}" ]]; then
      printf 'header = "Authorization: Bearer %s"\n' "${token}"
    fi | curl --silent --config - --max-time 30 \
      --header "Accept: application/vnd.github+json" \
      --header "X-GitHub-Api-Version: 2022-11-28" \
      --output "${out}" --dump-header "${workdir}/headers" --write-out '%{http_code}' \
      "${api}/repos/${repo}/${path}" 2>/dev/null
  ) || rc=$?
  if ((rc != 0)); then
    api_error="GET ${path}: transfer failed (curl exit ${rc})"
    return 1
  fi
  case "${status}" in
    200) return 0 ;;
    # A bad token, or a repository or run this token cannot see.
    401 | 404)
      api_state="fail"
      api_error="GET ${path}: HTTP ${status}, which waiting will not change (check GH_TOKEN and GITHUB_REPOSITORY)"
      ;;
    # Either a rate limit, which passes, or a permission the token lacks,
    # which does not.
    403)
      if rate_limited "${out}"; then
        api_error="GET ${path}: HTTP 403, rate limited"
      else
        api_state="fail"
        api_error="GET ${path}: HTTP 403 '$(api_message "${out}")', which waiting will not change (check what GH_TOKEN may read)"
      fi
      ;;
    *) api_error="GET ${path}: HTTP ${status}" ;;
  esac
  return 1
}

# rate_limited tells whether the answer just saved is a rate limit, by the
# signals GitHub documents: x-ratelimit-remaining: 0 for the primary limit,
# and a retry-after header or a message naming the limit for the secondary.
rate_limited() {
  grep -qiE '^x-ratelimit-remaining:[[:space:]]*0[[:space:]]*$' "${workdir}/headers" 2>/dev/null ||
    grep -qiE '^retry-after:' "${workdir}/headers" 2>/dev/null ||
    grep -qi 'rate limit' "$1" 2>/dev/null
}

# api_message prints the message of an error answer, or a note that it has
# none.
api_message() {
  python3 -I -c "${judge}" message "$1" 2>/dev/null || echo "no message in the answer"
}

# unreadable prints why judge could not read an answer: the first line it
# wrote to stderr, shortened.
unreadable() {
  local reason=""
  IFS= read -r reason <"${workdir}/judge.err" || true
  echo "${reason:0:200}"
}

# check_workflow sets state (pass, fail, wait, missing or unknown) and detail
# for one workflow, from the run list already saved in runs.json.
state=""
detail=""
check_workflow() {
  local workflow="$1" skippable="$2" required="$3" matrix="$4" line run_id url
  if ! line=$(python3 -I -c "${judge}" run "${workdir}/runs.json" "${commit}" "${workflow}" 2>"${workdir}/judge.err"); then
    state="unknown" detail="the run list could not be read: $(unreadable)"
    return
  fi
  IFS=$'\t' read -r state run_id url detail <<<"${line}"
  [[ "${url}" == "-" ]] || detail="${detail} (${url})"
  [[ "${state}" == "done" ]] || return 0

  if ! api_get "actions/runs/${run_id}/jobs?filter=latest&per_page=100" "${workdir}/jobs.json"; then
    state="${api_state}" detail="${api_error}"
    return
  fi
  if ! line=$(python3 -I -c "${judge}" jobs "${workdir}/jobs.json" "${skippable}" "${required}" "${matrix}" 2>"${workdir}/judge.err"); then
    state="unknown" detail="the job list of run ${run_id} could not be read: $(unreadable)"
    return
  fi
  IFS=$'\t' read -r state detail <<<"${line}"
  detail="${detail} (${url})"
}

echo "Checking CI and e2e for ${commit} in ${repo}"
SECONDS=0
previous=""
while :; do
  # states collects the state of each workflow, as " pass wait ".
  states=" "
  report=""
  if api_get "actions/runs?head_sha=${commit}&event=push&branch=main&per_page=100" "${workdir}/runs.json"; then
    check_workflow "${ci_workflow}" "${ci_skipped_on_push}" "${ci_required_jobs}" ""
    states+="${state} "
    report+="  CI: ${state}: ${detail}"$'\n'
    check_workflow "${e2e_workflow}" "" "${e2e_required_jobs}" "${shards}"
    states+="${state} "
    report+="  e2e: ${state}: ${detail}"$'\n'
  else
    states+="${api_state} "
    report="  ${api_error}"$'\n'
  fi

  if [[ "${report}" != "${previous}" ]]; then
    printf '[%ss]\n%s' "${SECONDS}" "${report}"
    previous="${report}"
  fi

  # A failure outranks everything else. Only "pass" for both workflows passes.
  if [[ "${states}" == *" fail "* ]]; then
    fail "CI and e2e were not confirmed green on ${commit}"
  fi
  if [[ "${states}" == " pass pass " ]]; then
    echo "ok: CI and the full e2e suite passed on ${commit}"
    exit 0
  fi
  if [[ "${states}" == *" missing "* ]] && ((SECONDS >= missing_grace)); then
    fail "no CI or e2e run for ${commit} after ${SECONDS}s"
  fi
  if ((SECONDS >= timeout)); then
    fail "CI and e2e on ${commit} were not both green after ${SECONDS}s"
  fi
  sleep "${interval}"
done
