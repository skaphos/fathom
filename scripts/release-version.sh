# shellcheck shell=bash
# SPDX-FileCopyrightText: 2026 Rillan AI LLC
# SPDX-License-Identifier: MIT
#
# The one definition of a release version, for the scripts that read release
# tags: check-release-commit.sh and latest-published-release.sh. Source it; it
# only sets release_version_re.
#
# A release version is X.Y.Z or X.Y.Z-prerelease, as semver writes them:
# numbers without a leading zero, and prerelease identifiers that are such a
# number or contain a letter or hyphen. Build metadata (+...) is not part of a
# release version here. A release tag is "v" followed by a release version.
#
# The pattern is a POSIX extended regular expression that Python's re module
# reads the same way, so latest-published-release.sh hands it to its embedded
# Python unchanged.

_release_number='(0|[1-9][0-9]*)'
_release_identifier="(${_release_number}|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
# shellcheck disable=SC2034 # read by the scripts that source this file
release_version_re="^${_release_number}\.${_release_number}\.${_release_number}(-${_release_identifier}(\.${_release_identifier})*)?$"
unset _release_number _release_identifier
