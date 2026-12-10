#!/usr/bin/env bash
# Check the allocation budgets documented in docs/scale.md.
set -euo pipefail
export LC_ALL=C GOMAXPROCS=4

cd "$(dirname "${BASH_SOURCE[0]}")/.."

check_allocations() {
  local benchmark=$1 package=$2 iterations=$3 ceiling=$4
  local output command_status=0

  output=$(nice -n 10 scripts/with-isolated-env.sh go test -p 3 -parallel 4 \
    -run '^$' -bench "^${benchmark}$" -benchmem -count 1 \
    -benchtime="${iterations}x" "$package" 2>&1) || command_status=$?
  printf '%s\n' "$output"
  if (( command_status != 0 )); then
    printf 'FAIL: %s: benchmark command failed (exit %s)\n' "$benchmark" "$command_status" >&2
    return "$command_status"
  fi

  awk -v benchmark="$benchmark" -v iterations="$iterations" -v ceiling="$ceiling" '
    $1 ~ ("^" benchmark "(-[0-9]+)?$") {
      rows++
      if ($2 != iterations || NF % 2 != 0) next
      for (i = 4; i <= NF; i += 2) {
        if ($i == "allocs/op") {
          measurements++
          allocations = $(i - 1)
        }
      }
    }
    END {
      if (rows != 1 || measurements != 1 || allocations !~ /^[0-9]+$/) {
        if (rows == 0) reason = "missing benchmark result"
        else if (rows > 1) reason = "duplicate benchmark results"
        else reason = "malformed benchmark result"
        printf "FAIL: %s: %s\n", benchmark, reason > "/dev/stderr"
        exit 1
      }
      over_budget = allocations + 0 > ceiling
      printf "%s: %s measured %s allocs/op (ceiling %s)\n",
        (over_budget ? "FAIL" : "PASS"), benchmark, allocations, ceiling
      exit over_budget
    }
  ' <<< "$output"
}

status=0
check_allocations BenchmarkScale20kFilter ./internal/taskview 67 143511 || status=$?
check_allocations BenchmarkScaleTUI20kFilterKeystroke ./internal/tui 7 602215 || status=$?
exit "$status"
