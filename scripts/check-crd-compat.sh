#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Skaphos
# SPDX-License-Identifier: MIT
#
# CRD schema-compatibility gate (issue #152; docs/reference/api-versioning.md
# "Enforcement and tooling").
#
# Compares every generated CRD under config/crd/bases against the same file at
# the latest published release using crdify (pinned in tools/go.mod), so an
# accidental incompatible schema change under an unchanged served version
# fails CI instead of shipping. Deliberate, sanctioned breakage (v1alpha1
# alpha-churn or a new API version) is acknowledged through the committed
# allowlist .crd-compat-allowlist.yaml — the override lands in the reviewed
# diff, never in out-of-band CI state. Allowlist entries that match no finding
# are reported STALE so the file self-prunes as release baselines advance.
#
# The same holds for the baseline. scripts/latest-published-release.sh picks
# it: the highest final release tag that is published and not listed in
# .failed-release-tags.yaml. A tag whose release failed leaves the baseline
# only through a reviewed entry in that file (skaphos/fathom#465).
#
# Check configuration lives in .crdify.yaml (description-only changes are
# compatible; unhandled changes are errors).
#
# crdify compares only versions both CRDs serve, so replacing a served version
# outright (v1alpha1 removed, v1 added) produces no finding at all. The gate
# adds one CRD-level check of its own, servedVersionRemoval, reported on the
# path "^": a version served at the baseline and not by the target. Only an
# allowlist entry with path "*" sanctions it, because dropping a served version
# is a new-API-version decision, never a property-level one.
#
# Usage:
#   scripts/check-crd-compat.sh
#
# Environment (tests/fixtures):
#   CRD_COMPAT_BASELINE_REF  Baseline git ref; it has to name a commit of
#                            this clone. Defaults to the latest published
#                            release as scripts/latest-published-release.sh
#                            determines it: a tag whose release was never
#                            published is not a baseline (skaphos/fathom#465).
#                            Without network that script cannot tell, and this
#                            gate then stops rather than guess; name the tag
#                            here to run it anyway.
#   RELEASE_BASELINE_REQUIRED  Set where a baseline must exist (the CI job that
#                            fetches the tags): a clone without release tags
#                            then fails this gate instead of passing it, and
#                            the baseline cannot be named by hand: neither
#                            CRD_COMPAT_BASELINE_REF nor CRD_COMPAT_OLD_DIR is
#                            accepted. In CI the baseline is the one the
#                            repository decides, never one the job is handed.
#   CRD_COMPAT_OLD_DIR       Directory holding baseline CRDs; skips git entirely.
#   CRD_COMPAT_NEW_DIR       Directory holding current CRDs (default config/crd/bases).
#   CRD_COMPAT_ALLOWLIST     Allowlist file (default .crd-compat-allowlist.yaml).
#   CRD_COMPAT_CONFIG        crdify check config (default .crdify.yaml).
#   CRDIFY                   crdify invocation (default: go -C <root>/tools tool crdify).
#
# Requires python3 (present on CI runners and contributor machines; jq is not
# guaranteed, per repo convention).

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

new_dir="${CRD_COMPAT_NEW_DIR:-config/crd/bases}"
allowlist="${CRD_COMPAT_ALLOWLIST:-.crd-compat-allowlist.yaml}"
crdify_config="${CRD_COMPAT_CONFIG:-.crdify.yaml}"
default_crdify="go -C $root/tools tool crdify"
crdify_cmd="${CRDIFY:-$default_crdify}"

# `go -C tools tool crdify` runs with tools/ as its working directory, so every
# path handed to crdify must be absolute.
case "$crdify_config" in /*) ;; *) crdify_config="$root/$crdify_config" ;; esac

if [[ ! -d "$new_dir" ]]; then
  echo "check-crd-compat: current CRD directory $new_dir not found" >&2
  exit 1
fi

workdir="$(mktemp -d)"
trap 'rm -rf "$workdir"' EXIT

# Resolve where baseline CRDs come from: an explicit fixture directory, a ref
# named by the caller, or the latest published release. No tag at all (fresh
# fork, pre-first-release) means there is nothing to be incompatible with.
if [[ -n "${RELEASE_BASELINE_REQUIRED:-}" ]]; then
  for named in CRD_COMPAT_BASELINE_REF CRD_COMPAT_OLD_DIR; do
    if [[ -n "${!named:-}" ]]; then
      echo "check-crd-compat: $named is set, and a baseline is required here (RELEASE_BASELINE_REQUIRED):" >&2
      echo "  where the baseline is required it is never named by hand; nothing was compared" >&2
      exit 1
    fi
  done
fi
old_dir="${CRD_COMPAT_OLD_DIR:-}"
if [[ -n "$old_dir" ]]; then
  old_dir="$(cd "$old_dir" && pwd)"
fi
baseline_desc=""
baseline_ref=""
if [[ -n "$old_dir" ]]; then
  baseline_desc="fixture directory $old_dir"
else
  baseline_ref="${CRD_COMPAT_BASELINE_REF:-}"
  baseline_desc="$baseline_ref, named by CRD_COMPAT_BASELINE_REF"
  if [[ -z "$baseline_ref" ]]; then
    lookup=0
    baseline_ref="$(bash "$root/scripts/latest-published-release.sh")" || lookup=$?
    if [[ "$lookup" -eq 3 ]]; then
      echo "check-crd-compat: no baseline: the latest published release could not be determined (see above)." >&2
      echo "  The highest tag is not used in its place: its release may never have been published." >&2
      echo "  To run the gate anyway, name the baseline, for example from" >&2
      echo "  https://github.com/skaphos/fathom/releases:" >&2
      echo "    CRD_COMPAT_BASELINE_REF=vX.Y.Z $0" >&2
      exit 1
    elif [[ "$lookup" -ne 0 ]]; then
      echo "check-crd-compat: no baseline: scripts/latest-published-release.sh failed (exit $lookup, see above)" >&2
      exit 1
    fi
    [[ -z "$baseline_ref" ]] || baseline_desc="release tag $baseline_ref"
  fi
  if [[ -z "$baseline_ref" ]]; then
    echo "check-crd-compat: no release tag reachable — no baseline to compare against; gate passes"
    exit 0
  fi
  # A ref that names nothing would make every CRD look new, and the gate
  # pass without comparing anything.
  if ! baseline_commit="$(git rev-parse --verify --quiet --end-of-options "${baseline_ref}^{commit}")"; then
    echo "check-crd-compat: baseline '$baseline_ref' is not a commit in this clone; nothing was compared" >&2
    exit 1
  fi
fi
echo "check-crd-compat: baseline is $baseline_desc"

# Run crdify per CRD file, collecting one JSON report per compared CRD. A CRD
# with no counterpart at the baseline is new — nothing to be incompatible with.
compared=()
for new_file in "$new_dir"/*.yaml; do
  name="$(basename "$new_file")"
  # Both sides land in the work directory so the classifier below can read
  # their served versions without knowing where the baseline came from.
  old_file=""
  if [[ -n "$old_dir" ]]; then
    if [[ -f "$old_dir/$name" ]]; then
      old_file="$workdir/old-$name"
      cp "$old_dir/$name" "$old_file"
    fi
  elif git cat-file -e "$baseline_commit:config/crd/bases/$name" 2>/dev/null; then
    old_file="$workdir/old-$name"
    git show "$baseline_commit:config/crd/bases/$name" > "$old_file"
  fi
  if [[ -z "$old_file" ]]; then
    echo "  NEW $name: no baseline counterpart; skipped"
    continue
  fi
  cp "$new_file" "$workdir/new-$name"

  # crdify exits non-zero when it finds incompatibilities; the JSON report is
  # the interesting part either way, so tolerate the exit code here and let
  # the classifier below decide what fails the gate.
  if ! $crdify_cmd --config "$crdify_config" "file://$old_file" "file://$(cd "$(dirname "$new_file")" && pwd)/$name" -o json \
      > "$workdir/report-$name.json" 2> "$workdir/stderr-$name.txt"; then
    if [[ ! -s "$workdir/report-$name.json" ]]; then
      echo "check-crd-compat: crdify failed for $name:" >&2
      cat "$workdir/stderr-$name.txt" >&2
      exit 1
    fi
  fi
  compared+=("$name")
done

if [[ "${#compared[@]}" -eq 0 ]]; then
  echo "check-crd-compat: no CRDs shared with the baseline; gate passes"
  exit 0
fi

# Classify findings against the allowlist and render the report. Kept in
# python3 because the crdify report is JSON and jq is not a repo dependency.
# The allowlist parser understands exactly the format the file documents: a
# flat list of flat key/value mappings. Isolated mode (-I): only the standard
# library is imported, whatever the working directory holds.
python3 -I - "$workdir" "$allowlist" "${compared[@]}" <<'PYEOF'
import json
import os
import re
import sys

workdir, allowlist_path, names = sys.argv[1], sys.argv[2], sys.argv[3:]


def crd_name(filename):
    # controller-gen names files <group>_<plural>.yaml; the CRD's
    # metadata.name is <plural>.<group>.
    group, plural = filename.removesuffix(".yaml").split("_", 1)
    return f"{plural}.{group}"


def load_allowlist(path):
    entries = []
    if not os.path.exists(path):
        return entries
    entry = None
    for lineno, raw in enumerate(open(path, encoding="utf-8"), 1):
        line = raw.split("#", 1)[0].rstrip()
        if not line.strip():
            continue
        if line.startswith("- "):
            entry = {}
            entries.append(entry)
            line = "  " + line[2:]
        if entry is None or ":" not in line:
            sys.exit(f"check-crd-compat: {path}:{lineno}: expected `- key: value` list entries")
        key, _, value = line.strip().partition(":")
        entry[key.strip()] = value.strip().strip("'\"")
    for i, e in enumerate(entries):
        missing = {"crd", "path", "reason", "issue"} - set(e)
        if missing:
            sys.exit(f"check-crd-compat: {path}: entry {i + 1} is missing {sorted(missing)}")
    return entries


def served_versions(path):
    """Names of the versions a CRD file serves, or None when its spec.versions
    block cannot be read (the caller then refuses to judge the CRD at all).

    Walks the `versions:` block by indentation, so controller-gen's two-space
    sequence entries and a four-space layout both parse: an entry starts at
    the indent of the first `- ` after `versions:`, and only `name`/`served`
    keys at that entry's own key indent count — schema properties called
    `name` or `served` nest deeper and never match.
    """
    lines = open(path, encoding="utf-8").read().split("\n")
    start, vindent = None, None
    for i, line in enumerate(lines):
        if line.strip() == "versions:" and len(line) - len(line.lstrip(" ")) <= 4:
            start, vindent = i + 1, len(line) - len(line.lstrip(" "))
            break
    if start is None:
        return None
    served, entries = [], 0
    name, is_served, entry_indent = None, False, None
    seen_served, in_entry = False, False

    def flush():
        # Every entry must yield both keys. One that does not is a layout this
        # walk cannot read (a flow-style `- {name: ..., served: ...}` entry,
        # say), and dropping it would compare a partial version set.
        if not in_entry:
            return True
        if name is None or not seen_served:
            return False
        if is_served:
            served.append(name)
        return True

    for line in lines[start:]:
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        indent = len(line) - len(line.lstrip(" "))
        is_item = stripped.startswith("- ")
        if entry_indent is None:
            if not is_item or indent < vindent:
                break
            entry_indent = indent
        if indent == entry_indent and stripped == "-":
            return None  # a standalone-dash entry: unsupported, fail closed
        if indent < entry_indent or (indent == entry_indent and not is_item):
            break  # left the versions block
        if is_item and indent == entry_indent:
            if not flush():
                return None
            name, is_served, entries = None, False, entries + 1
            seen_served, in_entry = False, True
            stripped, indent = stripped[2:].strip(), entry_indent + 2
        if indent == entry_indent + 2 and ":" in stripped:
            key, _, value = stripped.partition(":")
            # A trailing comment or quotes must not turn a served version
            # into an unserved one; any other spelling is unreadable and the
            # caller fails closed instead of comparing a partial version set.
            value = value.split("#", 1)[0].strip().strip("'\"")
            if key == "name":
                if not VERSION_NAME.fullmatch(value):
                    return None
                name = value
            elif key == "served":
                if value not in ("true", "false"):
                    return None
                is_served, seen_served = value == "true", True
    if not flush():
        return None
    return served if entries and served else None


# A Kubernetes API version name (v1, v1alpha1, v2beta3). The walk reads only
# plain scalars, so any other spelling -- a block scalar (`name: >-`), an
# alias (`name: *v`), an anchor or a tag -- is refused rather than compared
# as literal text, which could match across CRDs whose resolved versions
# differ.
VERSION_NAME = re.compile(r"v[0-9]+(?:(?:alpha|beta)[0-9]+)?")

SERVED_VERSION_REMOVAL = "servedVersionRemoval"
# The findings a "*" entry may sanction: a served (or stored) version replaced
# by a new API version. Every other finding needs its exact property path, and
# a scope change is never sanctionable: a flipped scope is a different resource
# (fathomctl refuses it the same way).
VERSION_SWAP_CHECKS = {SERVED_VERSION_REMOVAL, "storedVersionRemoval"}
NEVER_SANCTIONED = {"scope"}

allowlist = load_allowlist(allowlist_path)
matched = [False] * len(allowlist)
incompatible = 0

for filename in names:
    crd = crd_name(filename)
    with open(os.path.join(workdir, f"report-{filename}.json"), encoding="utf-8") as f:
        report = json.load(f)

    findings, warnings = [], []
    old_served = served_versions(os.path.join(workdir, f"old-{filename}"))
    new_served = served_versions(os.path.join(workdir, f"new-{filename}"))
    if old_served is None or new_served is None:
        print(f"check-crd-compat: cannot read the served versions of {crd} (unsupported spec.versions layout?); refusing to judge it rather than fail open")
        sys.exit(1)
    for version in old_served:
        if version not in new_served:
            findings.append(("^", SERVED_VERSION_REMOVAL, [
                f"version {version} is served at the baseline but not by the target; "
                "a served version may only be removed by a sanctioned new API version "
                '(allowlist path "*")',
            ]))
    for cr in report.get("crdValidation") or []:
        # CRD-level checks (scope, stored versions) carry no property path.
        if cr.get("errors"):
            findings.append(("^", cr["name"], cr["errors"]))
        if cr.get("warnings"):
            warnings.append(("^", cr["name"], cr["warnings"]))
    for key, section in report.items():
        if key == "crdValidation":
            continue
        for version_result in section or []:
            for pc in version_result.get("propertyComparisons") or []:
                for cr in pc.get("comparisonResults") or []:
                    if cr.get("errors"):
                        findings.append((pc["property"], cr["name"], cr["errors"]))
                    if cr.get("warnings"):
                        warnings.append((pc["property"], cr["name"], cr["warnings"]))

    if not findings and not warnings:
        print(f"  OK {crd}: compatible")
        continue
    print(f"  {crd}: {len(findings)} finding(s)")
    for prop, check, errors in findings:
        sanction = None
        for i, e in enumerate(allowlist):
            if e["crd"] != crd:
                continue
            # "*" sanctions the version replacement and nothing else: a property
            # finding inside the new version always needs its own entry, so the
            # seven 0.7.0 entries cannot quietly cover later v1 changes.
            if check in NEVER_SANCTIONED:
                break
            swap = check in VERSION_SWAP_CHECKS
            if (e["path"] == "*") == swap and (swap or e["path"] == prop):
                sanction, matched[i] = e, True
                break
        if sanction:
            print(f"    SANCTIONED {prop} ({check}): {sanction['reason']} — {sanction['issue']}")
        else:
            incompatible += 1
            print(f"    INCOMPATIBLE {prop} ({check}):")
            for err in errors:
                print("      " + err.replace("\n", "\n      "))
    for prop, check, warns in warnings:
        for w in warns:
            print(f"    WARN {prop} ({check}): {w}")

for i, e in enumerate(allowlist):
    if not matched[i]:
        print(f"  STALE allowlist entry (matched nothing): {e['crd']} {e['path']} — prune it ({e['issue']})")

if incompatible:
    print(
        f"check-crd-compat: {incompatible} unsanctioned incompatible change(s) to a served CRD version.\n"
        "  An incompatible change outside sanctioned alpha churn must ride a new API version\n"
        "  (docs/reference/api-versioning.md). If this change IS sanctioned, add a reviewed\n"
        "  entry to .crd-compat-allowlist.yaml citing the reason and tracking issue."
    )
    sys.exit(1)
print("check-crd-compat: OK")
PYEOF
