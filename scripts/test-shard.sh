#!/usr/bin/env bash
#
# Runs one shard of the integration test suite. Go 1.27 has no -shard flag, so
# CI splits tests/integration by name using scripts/test-shards.txt, which is
# committed so the split is reviewable and reproducible.
#
# Unit packages are no longer repeated on every shard: CI runs them once with
# -race in the verify-unit job, while `make test` remains the full local gate.
# Before running any shard, this script verifies that scripts/test-shards.txt
# matches tests/integration exactly so added or removed tests cannot be skipped
# silently.
#
# Usage:
#   scripts/test-shard.sh --check-manifest
#   scripts/test-shard.sh <shard-index> <shard-count>
# See docs/04-ui-and-cli-specification.md section 6.

set -euo pipefail

cd "$(dirname "$0")/.."

MANIFEST="scripts/test-shards.txt"

if [ ! -f "$MANIFEST" ]; then
  printf 'error: %s is missing; run scripts/balance-test-shards.sh to generate it\n' "$MANIFEST" >&2
  exit 1
fi

check_manifest() {
  go test ./internal/app -count=1 -run '^TestIntegrationShardManifestMatchesTests$'
}

if [ "${1:-}" = "--check-manifest" ]; then
  check_manifest
  exit 0
fi

SHARD="${1:?usage: test-shard.sh <shard-index> <shard-count>}"
TOTAL="${2:?usage: test-shard.sh <shard-index> <shard-count>}"

case "$SHARD" in
  ''|*[!0-9]*) printf 'error: invalid shard index %q\n' "$SHARD" >&2; exit 1 ;;
esac
case "$TOTAL" in
  ''|*[!0-9]*) printf 'error: invalid shard count %q\n' "$TOTAL" >&2; exit 1 ;;
esac
if [ "$TOTAL" -lt 1 ] || [ "$SHARD" -lt 1 ] || [ "$SHARD" -gt "$TOTAL" ]; then
  printf 'error: shard index %s out of range 1..%s\n' "$SHARD" "$TOTAL" >&2
  exit 1
fi

check_manifest

# Shard assignment is 1-based. Every test in the manifest belongs to exactly one
# shard, so the union of all shards is the full suite.
pattern="$(awk -v s="$SHARD" -v n="$TOTAL" '
  /^#/ { next }
  NF == 0 { next }
  {
    if (NF != 2 || $2 !~ /^[0-9]+$/) {
      printf "invalid manifest line %d: %s\n", NR, $0 > "/dev/stderr"
      exit 2
    }
    if ($2 < 1 || $2 > n) {
      printf "stale manifest: %s is assigned to shard %s outside 1..%s\n", $1, $2, n > "/dev/stderr"
      exit 2
    }
    if ($1 in seen) {
      printf "duplicate manifest entry: %s\n", $1 > "/dev/stderr"
      exit 2
    }
    seen[$1] = 1
    if ($2 == s) { printf "%s|", $1 }
  }
' "$MANIFEST")" || exit 1
pattern="${pattern%|}"

if [ -z "$pattern" ]; then
  printf 'error: shard %s/%s matched no tests; the manifest is incomplete\n' "$SHARD" "$TOTAL" >&2
  exit 1
fi

printf 'shard %s/%s: %s integration tests\n' "$SHARD" "$TOTAL" "$(printf '%s' "$pattern" | tr '|' '\n' | wc -l | tr -d ' ')"

go test ./tests/integration -count=1 -run "^(${pattern})$" -v
