#!/usr/bin/env bash
# Headless single-project Dreaming scheduler wrapper.
#
# Acquires a per-project atomic lock under ${AGENT_MEMORY_STATE:-$HOME/.agent-memory}/locks/,
# runs `memctl dream --prepare`, checks gating thresholds from the JSON bundle and
# applied proposal history, invokes --agent-cmd with AGENT_MEMORY_CORPUS=0, and
# pipes its proposal JSON to `memctl dream --propose --stdin`.
#
# Hard invariant: this script NEVER runs `memctl dream --apply`.
set -euo pipefail

usage() {
	cat <<'EOF'
Usage: scripts/dream-headless.sh [options]

Options:
  --project <name>        Project cwdBase or cwdKey passed to `memctl dream --prepare`
  --agent-cmd <cmd>       Non-interactive agent command that reads prepare bundle JSON
                          from stdin (or $MEMCTL_DREAM_BUNDLE) and writes propose JSON to stdout
  --memctl <bin>          Path or name of memctl binary (default: memctl)
  --min-sessions <n>      Minimum unconsumed sessions required unless --force or STALE_CODE_ANCHOR (default: 5)
  --min-hours <h>         Minimum hours since last applied proposal unless --force or STALE_CODE_ANCHOR (default: 24)
  --force                 Bypass session count and cooldown gates
  --dry-run               Evaluate lock and gating without invoking --agent-cmd or --propose
  -h, --help              Show this help message
EOF
}

die() {
	printf 'dream-headless: error: %s\n' "$1" >&2
	exit 2
}

project=""
agent_cmd=""
memctl_bin="memctl"
min_sessions="5"
min_hours="24"
force=0
dry_run=0

while [ $# -gt 0 ]; do
	case "$1" in
	--project)
		[ $# -ge 2 ] || die "--project requires a value"
		project="$2"
		shift 2
		;;
	--project=*)
		project="${1#*=}"
		shift
		;;
	--agent-cmd)
		[ $# -ge 2 ] || die "--agent-cmd requires a value"
		agent_cmd="$2"
		shift 2
		;;
	--agent-cmd=*)
		agent_cmd="${1#*=}"
		shift
		;;
	--memctl)
		[ $# -ge 2 ] || die "--memctl requires a value"
		memctl_bin="$2"
		shift 2
		;;
	--memctl=*)
		memctl_bin="${1#*=}"
		shift
		;;
	--min-sessions)
		[ $# -ge 2 ] || die "--min-sessions requires a value"
		min_sessions="$2"
		shift 2
		;;
	--min-sessions=*)
		min_sessions="${1#*=}"
		shift
		;;
	--min-hours)
		[ $# -ge 2 ] || die "--min-hours requires a value"
		min_hours="$2"
		shift 2
		;;
	--min-hours=*)
		min_hours="${1#*=}"
		shift
		;;
	--force)
		force=1
		shift
		;;
	--dry-run)
		dry_run=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		die "unknown argument: $1"
		;;
	esac
done

[[ "$min_sessions" =~ ^[0-9]+$ ]] || die "--min-sessions must be a non-negative integer"
[[ "$min_hours" =~ ^[0-9]+([.][0-9]+)?$ ]] || die "--min-hours must be a non-negative number"
[ -n "$memctl_bin" ] || die "--memctl must not be empty"
if [ "$dry_run" -eq 0 ] && [ -z "$agent_cmd" ]; then
	die "--agent-cmd is required unless --dry-run is set"
fi

if [[ "$memctl_bin" == */* ]]; then
	[ -x "$memctl_bin" ] || die "memctl binary not executable: $memctl_bin"
else
	command -v "$memctl_bin" >/dev/null 2>&1 || die "memctl binary not found in PATH: $memctl_bin"
fi

hash_scope() {
	if command -v shasum >/dev/null 2>&1; then
		printf '%s' "$1" | shasum -a 256 | awk '{print substr($1, 1, 16)}'
	elif command -v sha256sum >/dev/null 2>&1; then
		printf '%s' "$1" | sha256sum | awk '{print substr($1, 1, 16)}'
	elif command -v python3 >/dev/null 2>&1; then
		printf '%s' "$1" | python3 -c 'import hashlib,sys; print(hashlib.sha256(sys.stdin.buffer.read()).hexdigest()[:16])'
	elif command -v node >/dev/null 2>&1; then
		printf '%s' "$1" | node -e 'const fs=require("fs"),c=require("crypto");process.stdout.write(c.createHash("sha256").update(fs.readFileSync(0)).digest("hex").slice(0,16));'
	else
		printf '%s' "$1" | tr -c 'A-Za-z0-9_.-' '_' | cut -c1-48
	fi
}

state_dir="${AGENT_MEMORY_STATE:-$HOME/.agent-memory}"
locks_dir="${state_dir%/}/locks"
mkdir -p "$locks_dir"

cwd_phys="$(pwd -P)"
if [ -n "$project" ]; then
	lock_scope="project:${project}"
	lock_label="$project"
else
	lock_scope="cwd:${cwd_phys}"
	lock_label="$(basename "$cwd_phys")"
fi
lock_slug="$(printf '%s' "$lock_label" | tr -c 'A-Za-z0-9_.-' '_' | cut -c1-32)"
[ -n "$lock_slug" ] || lock_slug="default"
lock_dir="${locks_dir}/dream-headless-${lock_slug}-$(hash_scope "$lock_scope").lock"
pid_file="${lock_dir}/pid"

lock_acquired=0
tmp_dir=""

cleanup() {
	if [ "$lock_acquired" -eq 1 ]; then
		lock_acquired=0
		rm -f "$pid_file" 2>/dev/null || true
		rmdir "$lock_dir" 2>/dev/null || true
	fi
	if [ -n "$tmp_dir" ] && [ -d "$tmp_dir" ]; then
		rm -rf "$tmp_dir" 2>/dev/null || true
	fi
}

on_signal() {
	local code="$1"
	cleanup
	exit "$code"
}

trap cleanup EXIT
trap 'on_signal 129' HUP
trap 'on_signal 130' INT
trap 'on_signal 143' TERM

acquire_lock() {
	local attempts=0
	while [ "$attempts" -lt 3 ]; do
		attempts=$((attempts + 1))
		if mkdir "$lock_dir" 2>/dev/null; then
			printf '%s\n' "$$" > "$pid_file"
			lock_acquired=1
			return 0
		fi
		if [ ! -d "$lock_dir" ]; then
			printf 'dream-headless: failed to create lock directory %s\n' "$lock_dir" >&2
			exit 1
		fi

		# Brief grace window in case the creator just completed mkdir and is writing pid_file.
		local wait_i=0
		while [ ! -s "$pid_file" ] && [ "$wait_i" -lt 5 ]; do
			sleep 0.05
			wait_i=$((wait_i + 1))
		done

		local holder_pid=""
		if [ -r "$pid_file" ]; then
			holder_pid="$(tr -d '[:space:]' < "$pid_file" 2>/dev/null || true)"
		fi

		if [ -n "$holder_pid" ] && [[ "$holder_pid" =~ ^[0-9]+$ ]]; then
			if kill -0 "$holder_pid" 2>/dev/null; then
				printf 'dream-headless: lock busy (%s held by pid %s); skipping\n' "$lock_dir" "$holder_pid" >&2
				return 1
			fi
		fi

		# Stale or incomplete lock directory: recover atomically with mv and retry once.
		local stale_dir="${lock_dir}.stale.$$"
		if mv "$lock_dir" "$stale_dir" 2>/dev/null; then
			rm -rf "$stale_dir" 2>/dev/null || true
			continue
		fi
	done

	printf 'dream-headless: lock busy (%s); skipping\n' "$lock_dir" >&2
	return 1
}

if ! acquire_lock; then
	exit 0
fi

tmp_dir="$(mktemp -d "${TMPDIR:-/tmp}/memctl-dream-headless.XXXXXX")"
bundle_file="${tmp_dir}/bundle.json"
proposals_file="${tmp_dir}/proposals.json"
propose_file="${tmp_dir}/propose.json"

prepare_args=("dream" "--prepare" "--json")
if [ -n "$project" ]; then
	prepare_args+=("--project" "$project")
fi

"$memctl_bin" "${prepare_args[@]}" > "$bundle_file"
"$memctl_bin" dream --list --limit 200 --json > "$proposals_file"

evaluate_gate() {
	if command -v python3 >/dev/null 2>&1; then
		python3 - "$bundle_file" "$proposals_file" "$min_sessions" "$min_hours" "$force" <<'PY'
import json
import math
import re
import sys
from datetime import datetime, timezone

bundle_path, proposals_path, min_sessions_s, min_hours_s, force_s = sys.argv[1:6]
min_sessions = int(min_sessions_s)
min_hours = float(min_hours_s)
force = force_s == "1"

with open(bundle_path, "r", encoding="utf-8") as f:
    bundle = json.load(f)
with open(proposals_path, "r", encoding="utf-8") as f:
    proposals_doc = json.load(f)

sessions = bundle.get("sessions") or []
remaining = int(bundle.get("remainingUnconsumed") or 0)
unconsumed = len(sessions) + remaining

findings = bundle.get("findings") or []
has_stale = any((item or {}).get("code") == "STALE_CODE_ANCHOR" for item in findings)

def parse_ts(raw):
    if not raw or not isinstance(raw, str):
        return None
    m = re.match(r"^(\d{4}-\d{2}-\d{2})T(\d{2}:\d{2}:\d{2})(?:\.\d+)?(Z|[+-]\d{2}:\d{2})$", raw.strip())
    if not m:
        return None
    tz_part = "+00:00" if m.group(3) == "Z" else m.group(3)
    dt = datetime.fromisoformat(f"{m.group(1)}T{m.group(2)}{tz_part}")
    return dt.astimezone(timezone.utc)

now = datetime.now(timezone.utc)
last_applied = None
for prop in (proposals_doc.get("proposals") or []):
    if not isinstance(prop, dict) or prop.get("status") != "applied":
        continue
    dt = parse_ts(prop.get("appliedAt") or prop.get("createdAt"))
    if dt is not None and (last_applied is None or dt > last_applied):
        last_applied = dt

if last_applied is None:
    hours_since = math.inf
    hours_desc = "inf"
else:
    hours_since = (now - last_applied).total_seconds() / 3600.0
    hours_desc = f"{hours_since:.2f}"

threshold_ok = (unconsumed >= min_sessions) and (hours_since >= min_hours)
should_run = force or has_stale or threshold_ok

reasons = []
if force:
    reasons.append("force")
if has_stale:
    reasons.append("STALE_CODE_ANCHOR")
if threshold_ok:
    reasons.append("sessions_and_cooldown")
if not reasons:
    if unconsumed < min_sessions:
        reasons.append(f"unconsumed={unconsumed}<{min_sessions}")
    if hours_since < min_hours:
        reasons.append(f"hours={hours_desc}<{min_hours}")

print(f"{1 if should_run else 0}|{unconsumed}|{1 if has_stale else 0}|{hours_desc}|{','.join(reasons)}")
PY
	elif command -v node >/dev/null 2>&1; then
		node - "$bundle_file" "$proposals_file" "$min_sessions" "$min_hours" "$force" <<'JS'
const fs = require("fs");

const [bundlePath, proposalsPath, minSessionsStr, minHoursStr, forceStr] = process.argv.slice(2);
const minSessions = Number(minSessionsStr);
const minHours = Number(minHoursStr);
const force = forceStr === "1";

const bundle = JSON.parse(fs.readFileSync(bundlePath, "utf8"));
const proposalsDoc = JSON.parse(fs.readFileSync(proposalsPath, "utf8"));

const sessions = Array.isArray(bundle.sessions) ? bundle.sessions : [];
const remaining = Number(bundle.remainingUnconsumed || 0);
const unconsumed = sessions.length + remaining;

const findings = Array.isArray(bundle.findings) ? bundle.findings : [];
const hasStale = findings.some((item) => item && item.code === "STALE_CODE_ANCHOR");

let lastAppliedMs = null;
const proposals = Array.isArray(proposalsDoc.proposals) ? proposalsDoc.proposals : [];
for (const prop of proposals) {
  if (!prop || prop.status !== "applied") continue;
  const raw = prop.appliedAt || prop.createdAt;
  if (!raw) continue;
  const ms = Date.parse(raw);
  if (!Number.isNaN(ms) && (lastAppliedMs === null || ms > lastAppliedMs)) {
    lastAppliedMs = ms;
  }
}

let hoursSince = Infinity;
let hoursDesc = "inf";
if (lastAppliedMs !== null) {
  hoursSince = (Date.now() - lastAppliedMs) / 3600000;
  hoursDesc = hoursSince.toFixed(2);
}

const thresholdOk = unconsumed >= minSessions && hoursSince >= minHours;
const shouldRun = force || hasStale || thresholdOk;

const reasons = [];
if (force) reasons.push("force");
if (hasStale) reasons.push("STALE_CODE_ANCHOR");
if (thresholdOk) reasons.push("sessions_and_cooldown");
if (reasons.length === 0) {
  if (unconsumed < minSessions) reasons.push(`unconsumed=${unconsumed}<${minSessions}`);
  if (hoursSince < minHours) reasons.push(`hours=${hoursDesc}<${minHours}`);
}

process.stdout.write(`${shouldRun ? 1 : 0}|${unconsumed}|${hasStale ? 1 : 0}|${hoursDesc}|${reasons.join(",")}\n`);
JS
	else
		printf 'dream-headless: error: python3 or node is required to parse JSON bundle\n' >&2
		exit 1
	fi
}

gate_result="$(evaluate_gate)"
IFS='|' read -r should_run unconsumed_count has_stale hours_desc gate_reason <<< "$gate_result"

if [ "$should_run" -ne 1 ]; then
	printf 'dream-headless: skipped (unconsumed=%s, stale_anchor=%s, hours_since_apply=%s, reason=%s)\n' \
		"$unconsumed_count" "$has_stale" "$hours_desc" "$gate_reason" >&2
	exit 0
fi

if [ "$dry_run" -eq 1 ]; then
	printf 'dream-headless: dry-run ready (unconsumed=%s, stale_anchor=%s, hours_since_apply=%s, reason=%s)\n' \
		"$unconsumed_count" "$has_stale" "$hours_desc" "$gate_reason"
	exit 0
fi

# Prevent the dreaming agent session itself from being distilled back into the corpus.
if [ -x "$agent_cmd" ]; then
	AGENT_MEMORY_CORPUS=0 MEMCTL_DREAM_BUNDLE="$bundle_file" "$agent_cmd" < "$bundle_file" > "$propose_file"
else
	AGENT_MEMORY_CORPUS=0 MEMCTL_DREAM_BUNDLE="$bundle_file" bash -c "$agent_cmd" < "$bundle_file" > "$propose_file"
fi

if [ ! -s "$propose_file" ]; then
	printf 'dream-headless: error: --agent-cmd produced empty proposal output\n' >&2
	exit 1
fi

"$memctl_bin" dream --propose --stdin < "$propose_file"
