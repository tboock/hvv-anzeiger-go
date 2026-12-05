#!/usr/bin/env bash
# Enforce the statement coverage floors of the Go backend on a profile written
# by "go test -coverprofile". Prints one row per package and fails if a core
# package or the total falls below its floor.
#
# Usage: scripts/check-coverage.sh <coverage profile>
set -euo pipefail

# Floor, in percent of statements, for each package in REQUIRED and for the
# total of all counted packages.
readonly PACKAGE_MINIMUM=95
readonly TOTAL_MINIMUM=85

# Core packages, relative to the module. Each must reach PACKAGE_MINIMUM.
readonly REQUIRED=(
  internal/board
  internal/config
  internal/geofox
  internal/linestyle
  internal/smarthome
  internal/webauth
)

# Not counted towards the total, with everything below them: the command
# line, the browser test fixtures, test doubles and test-only packages.
readonly EXCLUDED=(
  cmd
  browser
  internal/geofox/geofoxtest
  internal/repocheck
  internal/firmwaretest
  internal/e2e
)

if [[ "$#" -ne 1 ]]; then
  echo "Usage: $0 <coverage profile>" >&2
  exit 2
fi
readonly profile="$1"
if [[ ! -r "${profile}" ]]; then
  echo "Coverage profile not found: ${profile}" >&2
  exit 2
fi
if [[ "$(head -n 1 "${profile}")" != mode:* ]]; then
  echo "Not a Go coverage profile: ${profile}" >&2
  exit 2
fi

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
module="$(awk '$1 == "module" { print $2; exit }' "${root}/go.mod")"
if [[ -z "${module}" ]]; then
  echo "No module line in ${root}/go.mod" >&2
  exit 2
fi

# One line per package: "<package> <statements> <covered statements>".
# A block that several test binaries report counts once, as covered if any
# of them ran it.
packages="$(
  awk -v module="${module}/" '
    NR == 1 { next }
    {
      block = $1
      statements[block] = $2
      if ($3 > 0) {
        covered[block] = 1
      }
    }
    END {
      for (block in statements) {
        file = block
        sub(/:[^:]*$/, "", file)
        if (index(file, module) == 1) {
          file = substr(file, length(module) + 1)
        }
        package = file
        sub(/\/[^\/]*$/, "", package)
        total[package] += statements[block]
        if (block in covered) {
          hit[package] += statements[block]
        }
      }
      for (package in total) {
        print package, total[package], hit[package] + 0
      }
    }
  ' "${profile}" | LC_ALL=C sort
)"

awk \
  -v package_minimum="${PACKAGE_MINIMUM}" \
  -v total_minimum="${TOTAL_MINIMUM}" \
  -v required="${REQUIRED[*]}" \
  -v excluded="${EXCLUDED[*]}" '
  function is_excluded(package,    i) {
    for (i = 1; i <= excluded_count; i++) {
      if (package == excluded_list[i] || index(package, excluded_list[i] "/") == 1) {
        return 1
      }
    }
    return 0
  }
  function percent(hit, total) {
    return total == 0 ? 100 : 100 * hit / total
  }
  BEGIN {
    required_count = split(required, required_list, " ")
    for (i = 1; i <= required_count; i++) {
      pending[required_list[i]] = 1
    }
    excluded_count = split(excluded, excluded_list, " ")
    failures = 0
    printf "%-34s %10s %8s  %s\n", "package", "statements", "covered", "floor"
  }
  NF < 3 { next }
  {
    package = $1
    total = $2
    hit = $3
    floor = "-"
    verdict = ""
    if (package in pending) {
      delete pending[package]
      floor = package_minimum " %"
      # Compare without rounding: 94.96 % is below a floor of 95 %.
      if (hit * 100 < package_minimum * total) {
        verdict = "  BELOW FLOOR"
        failures++
      }
    }
    if (is_excluded(package)) {
      floor = "not counted"
    } else {
      counted_total += total
      counted_hit += hit
    }
    printf "%-34s %10d %7.1f%%  %s%s\n", package, total, percent(hit, total), floor, verdict
  }
  END {
    verdict = ""
    if (counted_total == 0) {
      verdict = "  NO DATA"
      failures++
    } else if (counted_hit * 100 < total_minimum * counted_total) {
      verdict = "  BELOW FLOOR"
      failures++
    }
    printf "%-34s %10d %7.1f%%  %s%s\n", "total of counted packages", counted_total, percent(counted_hit, counted_total), total_minimum " %", verdict
    for (i = 1; i <= required_count; i++) {
      if (required_list[i] in pending) {
        printf "%-34s %10s %8s  %s  NO DATA\n", required_list[i], "-", "-", package_minimum " %"
        failures++
      }
    }
    if (failures > 0) {
      printf "\nCoverage check failed: %d floor(s) missed. Add tests, or run all packages so that every core package reports data.\n", failures
      exit 1
    }
    print "\nCoverage check passed."
  }
' <<<"${packages}"
