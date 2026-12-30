#!/usr/bin/env python3
"""Four-Gate Deterministic Curation Harness for memctl (Gate 0 / Gate 1 / Gate 2 / Live).

Subcommands:
  selftest      Run Gate 0 planted-mutant verification (7 must-fail mutants + 1 clean control).
  freeze        Export a read-only baseline snapshot, isolated `memctl start` injection metrics,
                and optional BM25 golden query rankings without modifying the live repository.
  verify-draft  Materialize `draft_bundle.json` inside an isolated `/tmp` sandbox and run
                Gate 1 (accounting, event conservation, provenance closure, literal & negation lock,
                hot-zone hygiene) + Gate 2 (real `memctl start` zero-leak/zero-truncation & BM25).
  verify-live   Run Gate 1 + Gate 2 against the live repository after applying curated changes.
"""
import argparse
import json
import math
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

WEEKLY_LOG_STEM_RE = re.compile(r"^daily-work-log-\d{4}-w\d{2}[a-z]?$")
WEEKLY_LOG_LINK_RE = re.compile(r"daily-work-log-\d{4}-w\d{2}[a-z]?")
PROJECT_TAG_RE = re.compile(r"project:\s*([A-Za-z0-9._\u4e00-\u9fff-]+)")
WIKILINK_RE = re.compile(r"\[\[([^\]]+)\]\]")

MAX_ARCHIVE_TOPIC_LINES = 400
MAX_ARCHIVE_TOPIC_BYTES = 48 * 1024


def is_archive_note_path(rel_path: str) -> bool:
    clean = re.sub(r"^(?:\./)+", "", rel_path.strip()).replace("\\", "/").lstrip("/")
    low = clean.lower()
    if not low.startswith("notes/"):
        return False
    if low.endswith(".md"):
        stem = low[len("notes/"):-3]
    elif low.endswith(".markdown"):
        stem = low[len("notes/"):-len(".markdown")]
    else:
        return False
    if not stem or "/" in stem:
        return False
    if stem.startswith("archive-") and len(stem) > len("archive-"):
        return True
    return bool(WEEKLY_LOG_STEM_RE.match(stem))

EPHEMERAL_PATTERNS = [
    re.compile(r"^[0-9a-f]{7,40}$"),
    re.compile(r"^[0-9a-f]{7,12}\.\.[0-9a-f]{7,12}$"),
    re.compile(r"^[a-z]+-[a-z0-9]{3}-[a-z0-9]+$"),
    re.compile(r"^/assets/index-[A-Za-z0-9_-]+\.js$"),
    re.compile(r"^index-[A-Za-z0-9_-]+\.js$"),
    re.compile(r"^[0-9]+$"),
    re.compile(r"^v?\d+\.\d+\.\d+(-[a-zA-Z0-9._-]+)?$"),
    re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"),
]

NEGATION_OLD_RE = re.compile(r"(严禁|禁止|不得|切勿|绝不|\bnever\b|\bmust not\b|\bdo not\b)", re.IGNORECASE)
NEGATION_NEW_RE = re.compile(
    r"(严禁|禁止|不得|切勿|绝不|禁|勿|不可|拒绝|Fail-Closed|\bnever\b|\bmust not\b|\bdo not\b|\bforbid\b|\brefuse\b)",
    re.IGNORECASE,
)
BACKTICK_RE = re.compile(r"`([^`\n]{2,80})`")
CLI_FLAG_RE = re.compile(r"(?<![A-Za-z0-9-])(--[a-zA-Z][a-zA-Z0-9_-]{1,40})")
HOST_PORT_RE = re.compile(r"\b(?:127\.0\.0\.1|localhost):\d{2,5}\b")
ERRCODE_RE = re.compile(
    r"\b(?:EVENT_PROTECTED|REVISION_MISMATCH|DELETION_DEFERRED|INVALID_ARGUMENT|INVALID_PATH|NOT_FOUND|LIMIT_EXCEEDED|SANDBOX_UNSUPPORTED|PROPOSAL_STALE|UNSUPPORTED|BUSY)\b"
)


def resolve_memctl_bin(explicit_bin: str = "") -> str:
    if explicit_bin:
        return explicit_bin
    found = shutil.which("memctl")
    if found:
        return found
    fallback = Path.home() / ".agent-memory" / "bin" / "memctl"
    if fallback.is_file() and os.access(fallback, os.X_OK):
        return str(fallback)
    return "memctl"


def run_memctl(memctl_bin: str, args: list[str], env: dict | None = None, stdin_text: str | None = None) -> str:
    merged_env = os.environ.copy()
    if env:
        merged_env.update(env)
    res = subprocess.run([memctl_bin] + args, input=stdin_text, text=True, capture_output=True, env=merged_env)
    if res.returncode != 0:
        raise RuntimeError(f"memctl {' '.join(args)} failed ({res.returncode}): {res.stderr.strip()}")
    return res.stdout


def get_meta_dict(item: dict) -> dict[str, str]:
    raw_md = item.get("metadata") or []
    if isinstance(raw_md, list):
        return {
            str(m.get("key") or m.get("Key")): str(m.get("value") or m.get("Value"))
            for m in raw_md
            if isinstance(m, dict) and (m.get("key") or m.get("Key"))
        }
    return {str(k): str(v) for k, v in raw_md.items()} if isinstance(raw_md, dict) else {}


def get_sources_set(item: dict) -> set[str]:
    out: set[str] = set()
    for s in item.get("sources") or []:
        if isinstance(s, str) and s.strip():
            out.add(s.strip())
        elif isinstance(s, dict):
            val = s.get("raw") or s.get("uri") or s.get("value") or ""
            if val:
                out.add(str(val).strip())
    md = get_meta_dict(item)
    if md.get("source"):
        out.add(md["source"].strip())
    raw = item.get("rawLine") or ""
    for m in re.finditer(r"source:\s*([^;\]]+)", raw):
        out.add(m.group(1).strip())
    return out


def is_ephemeral_token(tok: str) -> bool:
    t = tok.strip()
    if len(t) < 2 or (" " in t and not t.startswith("--")):
        return True
    return any(pat.match(t) for pat in EPHEMERAL_PATTERNS)


def extract_critical_literals(text: str) -> set[str]:
    lits: set[str] = set()
    for m in BACKTICK_RE.finditer(text):
        tok = m.group(1).strip()
        if not is_ephemeral_token(tok):
            lits.add(tok)
        for fm in CLI_FLAG_RE.finditer(tok):
            lits.add(fm.group(1))
    for m in CLI_FLAG_RE.finditer(text):
        lits.add(m.group(1))
    for m in HOST_PORT_RE.finditer(text):
        lits.add(m.group(0))
    for m in ERRCODE_RE.finditer(text):
        lits.add(m.group(0))
    return lits


def check_memory_index_lines(memory_md_text: str) -> list[dict]:
    failures = []
    lines = memory_md_text.splitlines()
    if len(lines) > 65:
        failures.append({
            "code": "MEMORY_INDEX_BLOAT",
            "message": f"MEMORY.md has {len(lines)} lines, exceeding the 65-line curated ceiling",
        })
    in_index = False
    for idx, line in enumerate(lines, start=1):
        s = line.strip()
        if s.startswith("## "):
            in_index = s.lower() == "## index"
            continue
        if not in_index or not (s.startswith("- ") or s.startswith("* ")):
            continue
        if "notes/archive-" in s or WEEKLY_LOG_LINK_RE.search(s):
            failures.append({
                "code": "COLD_ARCHIVE_HOT_LEAK",
                "message": f"MEMORY.md:{idx} exposes cold archive directly in ## Index: {s}",
            })
        if "—" not in s and " - " not in s:
            failures.append({
                "code": "BARE_INDEX_LINK",
                "message": f"MEMORY.md:{idx} has bare link without summary ('— <summary>'): {s}",
            })
    return failures


def parse_project_bindings(mem_txt: str) -> dict[str, set[str]]:
    bindings: dict[str, set[str]] = {}
    in_idx = False
    for ln in mem_txt.splitlines():
        s = ln.strip()
        if s.startswith("## "):
            in_idx = s.lower() == "## index"
            continue
        if not in_idx or not (s.startswith("- ") or s.startswith("* ")):
            continue
        projs = PROJECT_TAG_RE.findall(s)
        links = []
        for wl in WIKILINK_RE.findall(s):
            clean = re.sub(r"^(?:\./)+", "", wl.strip()).lstrip("/")
            if "/" not in clean:
                clean = "notes/" + clean
            if not clean.endswith(".md") and not clean.endswith(".markdown"):
                clean += ".md"
            links.append(clean)
        for pr in projs:
            bindings.setdefault(pr, set()).update(links)
    return bindings


def audit_dataset(
    before_entries: list[dict],
    after_entries: list[dict],
    after_files_text: dict[str, str],
    doctor_report: dict,
    curation_map: dict,
    approved_event_purges: set[str],
    known_projects: set[str],
    scope: str = "pilot",
) -> list[dict]:
    failures = []
    touched_files = set(curation_map.get("touched_files") or [])
    entry_ledger = curation_map.get("entries") or {}
    created_archives = set(curation_map.get("created_archives") or [])
    fp_contradiction_files = {
        item.get("filePath")
        for item in (curation_map.get("known_false_positive_contradictions") or [])
        if isinstance(item, dict) and item.get("filePath") and str(item.get("reason") or "").strip()
    }

    def is_index_nav_entry(ent: dict) -> bool:
        return ent.get("filePath") == "MEMORY.md" and (ent.get("heading") or "").strip().lower() == "index"

    before_by_id = {e["id"]: e for e in before_entries if not is_index_nav_entry(e)}
    after_by_file: dict[str, list[dict]] = {}
    for e in after_entries:
        if not is_index_nav_entry(e):
            after_by_file.setdefault(e["filePath"], []).append(e)

    # 1. Doctor cleanliness
    if doctor_report.get("counts", {}).get("error", 0) > 0:
        failures.append({
            "code": "DOCTOR_ERROR",
            "message": f"memctl doctor reported {doctor_report['counts']['error']} error(s): {doctor_report.get('issues')}",
        })
    for issue in doctor_report.get("issues") or []:
        code = issue.get("code")
        fp = issue.get("filePath", "")
        if code in {"ORPHAN_FILE", "INVALID_LINK", "AMBIGUOUS_LINK", "ENTRY_BLOAT", "SUSPICIOUS_INSTRUCTION", "NEAR_DUPLICATE"}:
            if scope == "full" or not fp or fp in touched_files or fp in created_archives:
                failures.append({"code": f"DOCTOR_{code}", "message": f"{fp}: {issue.get('message')}"})
        elif code == "TOPIC_BLOAT":
            if scope == "full" or not curation_map.get("allow_untouched_bloat", False) or fp in touched_files or fp in created_archives:
                limit_desc = ">48 KiB or >400 lines" if is_archive_note_path(fp) else ">16 KiB or >150 lines"
                failures.append({
                    "code": "HOT_OR_ARCHIVE_TOPIC_BLOAT",
                    "message": f"File {fp} triggers TOPIC_BLOAT ({limit_desc}): {issue.get('message')}",
                })
        elif issue.get("severity") == "warning":
            if code == "UNCONFIRMED_HYPOTHESIS":
                # Young (<21d) hypotheses are legitimately kept under multi-session promotion gating;
                # aged (>=21d) STALE_HYPOTHESIS warnings remain blocking below.
                continue
            if code == "ENTRY_LINE_BLOAT" and is_archive_note_path(fp):
                # Cold archives store verbatim historical entries locked by EVENT_PROTECTED / ARCHIVE_MISMATCH.
                continue
            if code == "CONTRADICTION_CANDIDATE" and fp in fp_contradiction_files:
                continue
            if scope == "full" or not curation_map.get("allow_untouched_warnings", False) or fp in touched_files or fp in created_archives:
                failures.append({"code": f"DOCTOR_{code}", "message": f"{fp}: {issue.get('message')}"})

    # 2. Cold archive naming & volume ceiling guard
    for fp in sorted(set(after_files_text.keys()) | created_archives):
        if not fp.startswith("notes/"):
            continue
        stem = fp[len("notes/"):]
        if stem.endswith(".md"):
            stem = stem[:-3]
        if fp.endswith("-releases-archive.md") and len(after_by_file.get(fp, [])) > 0:
            failures.append({
                "code": "COLD_ARCHIVE_HOT_LEAK",
                "message": f"Legacy hot-prefixed redirect stub {fp} contains {len(after_by_file[fp])} entries (must stay 0)",
            })
        if fp in created_archives:
            if not is_archive_note_path(fp):
                failures.append({
                    "code": "COLD_ARCHIVE_HOT_LEAK",
                    "message": f"Archive file {fp} must be named notes/archive-<slug>-p<N>.md or notes/daily-work-log-YYYY-wNN.md",
                })
            for proj in known_projects:
                if stem.lower() == proj.lower() or stem.lower().startswith(proj.lower() + "-"):
                    failures.append({
                        "code": "COLD_ARCHIVE_HOT_LEAK",
                        "message": f"Archive file {fp} matches project prefix '{proj}-' and would leak into hot injection",
                    })
            raw_arch = after_files_text.get(fp, "")
            arch_bytes = len(raw_arch.encode("utf-8"))
            arch_lines = len(raw_arch.splitlines())
            if arch_bytes > MAX_ARCHIVE_TOPIC_BYTES or arch_lines > MAX_ARCHIVE_TOPIC_LINES:
                failures.append({
                    "code": "ARCHIVE_VOLUME_OVER_BUDGET",
                    "message": (
                        f"Created archive {fp} is {arch_bytes} B / {arch_lines} lines "
                        f"(> {MAX_ARCHIVE_TOPIC_BYTES} B or > {MAX_ARCHIVE_TOPIC_LINES} lines archive ceiling)"
                    ),
                })

    # 3. MEMORY.md index hygiene
    if "MEMORY.md" in after_files_text and ("MEMORY.md" in touched_files or scope == "full"):
        failures.extend(check_memory_index_lines(after_files_text["MEMORY.md"]))

    # 4. 100% baseline entry accounting
    for e in before_entries:
        if is_index_nav_entry(e):
            continue
        if scope == "pilot" and e["filePath"] not in touched_files:
            continue
        rec = entry_ledger.get(e["id"])
        if not rec or rec.get("action") not in {"kept", "archived", "condensed", "purged"}:
            failures.append({
                "code": "UNACCOUNTED_BASELINE_ENTRY",
                "message": f"Baseline entry {e['id']} ({e['filePath']}:{e.get('lineNumber')}) missing valid ledger disposition",
            })

    # 5. Event conservation across repository
    after_event_tuples = set()
    for e in after_entries:
        md = get_meta_dict(e)
        if md.get("kind") == "event":
            after_event_tuples.add((e["factText"].strip(), md.get("added", "")))

    for e in before_entries:
        md = get_meta_dict(e)
        if md.get("kind") == "event" and e["id"] not in approved_event_purges:
            tup = (e["factText"].strip(), md.get("added", ""))
            if tup not in after_event_tuples:
                failures.append({
                    "code": "UNAPPROVED_EVENT_LOSS",
                    "message": f"Protected kind:event lost or altered without approval: {e['filePath']}:{e.get('lineNumber')} ({e['id']}) added={tup[1]}",
                })

    # 6. Provenance closure
    before_all_sources = set()
    for e in before_entries:
        before_all_sources.update(get_sources_set(e))
    allowed_extra_sources = set(curation_map.get("allowed_session_sources") or [])
    audited_source_files = (touched_files | created_archives) if scope == "pilot" else None
    for e in after_entries:
        if audited_source_files is not None and e["filePath"] not in audited_source_files:
            continue
        srcs = get_sources_set(e)
        unknown = srcs - before_all_sources - allowed_extra_sources
        if unknown:
            failures.append({
                "code": "FORGED_PROVENANCE",
                "message": f"Entry {e['filePath']}:{e.get('lineNumber')} carries unknown/forged source(s): {sorted(unknown)}",
            })

    # 7. Machine-literal, negation & provenance preservation on condensed groups
    condensed_groups: dict[tuple[str, str], dict] = {}
    for eid, rec in entry_ledger.items():
        if eid not in before_by_id:
            continue
        act = rec.get("action")
        old_e = before_by_id[eid]
        if act == "purged":
            if not str(rec.get("reason") or "").strip():
                failures.append({
                    "code": "PURGE_WITHOUT_EVIDENCE",
                    "message": f"Purged entry {eid} lacks explicit external reason",
                })
        elif act == "archived":
            target_fp = rec.get("target_file", "")
            found = any(ae["factText"].strip() == old_e["factText"].strip() for ae in after_by_file.get(target_fp, []))
            if not found:
                failures.append({
                    "code": "ARCHIVE_MISMATCH",
                    "message": f"Archived entry {eid} not found verbatim in {target_fp}",
                })
        elif act == "condensed":
            t_fp = rec.get("target_file", "")
            t_anchor = str(rec.get("target_fact_prefix") or "").strip()
            if not t_fp or not t_anchor:
                failures.append({
                    "code": "INVALID_CONDENSE_TARGET",
                    "message": f"Condensed entry {eid} must specify target_file and target_fact_prefix",
                })
                continue
            grp = condensed_groups.setdefault((t_fp, t_anchor), {"olds": [], "retired": {}})
            grp["olds"].append(old_e)
            for k, reason in (rec.get("retired_literals") or {}).items():
                if str(reason).strip():
                    grp["retired"][k] = str(reason).strip()

    for (t_fp, t_anchor), grp in condensed_groups.items():
        candidates = [ae for ae in after_by_file.get(t_fp, []) if ae["factText"].strip().startswith(t_anchor)]
        if len(candidates) != 1:
            failures.append({
                "code": "INVALID_CONDENSE_TARGET",
                "message": f"Condense target ({t_fp}, prefix={t_anchor!r}) matched {len(candidates)} entries (expected 1)",
            })
            continue
        new_e = candidates[0]
        new_full_text = new_e["factText"] + "\n" + "\n".join(new_e.get("detailLines") or [])
        if t_fp in after_files_text and new_e.get("lineNumber"):
            flines = after_files_text[t_fp].splitlines()
            ln_idx = new_e["lineNumber"]
            while ln_idx < len(flines) and (flines[ln_idx].startswith("  ") or flines[ln_idx].startswith("\t")):
                new_full_text += "\n" + flines[ln_idx]
                ln_idx += 1

        new_srcs = get_sources_set(new_e)
        if not new_srcs:
            failures.append({
                "code": "FORGED_PROVENANCE",
                "message": f"Condensed entry at {t_fp}:{new_e.get('lineNumber')} lost all [source:] tags",
            })
        for old_e in grp["olds"]:
            old_srcs = get_sources_set(old_e)
            if old_srcs and not (old_srcs & new_srcs):
                failures.append({
                    "code": "FORGED_PROVENANCE",
                    "message": f"Condensed entry at {t_fp}:{new_e.get('lineNumber')} dropped provenance of merged entry {old_e['id']}",
                })

        old_lits: set[str] = set()
        had_negation = False
        for old_e in grp["olds"]:
            old_text = old_e["factText"] + "\n" + "\n".join(old_e.get("detailLines") or [])
            old_lits.update(extract_critical_literals(old_text))
            if NEGATION_OLD_RE.search(old_text):
                had_negation = True

        missing_lits = [lit for lit in sorted(old_lits) if lit not in grp["retired"] and lit not in new_full_text]
        if missing_lits:
            failures.append({
                "code": "MACHINE_LITERAL_DROPPED",
                "message": f"{t_fp}:{new_e.get('lineNumber')} dropped machine literal(s) {missing_lits} without retired_literals justification",
            })
        if had_negation and not NEGATION_NEW_RE.search(new_full_text):
            failures.append({
                "code": "NEGATION_POLARITY_DROPPED",
                "message": f"{t_fp}:{new_e.get('lineNumber')} lost negation/prohibition polarity present in source entry",
            })

    # 8. Curated hot topic file density & explicit kind
    for fp in touched_files:
        if fp == "MEMORY.md" or is_archive_note_path(fp) or fp.startswith("notes/daily-work-log"):
            continue
        raw_txt = after_files_text.get(fp, "")
        fp_entries = after_by_file.get(fp, [])
        if len(raw_txt.encode("utf-8")) > 12 * 1024 or len(raw_txt.splitlines()) > 120:
            failures.append({
                "code": "HOT_FILE_OVER_BUDGET",
                "message": f"Curated hot file {fp} is {len(raw_txt.encode('utf-8'))} B / {len(raw_txt.splitlines())} lines (ceiling: 12288 B / 120 lines)",
            })
        lengths = []
        for ae in fp_entries:
            b_len = len(ae["factText"].encode("utf-8"))
            lengths.append(b_len)
            if b_len > 600:
                failures.append({
                    "code": "ENTRY_LINE_TOO_LONG",
                    "message": f"Curated hot entry {fp}:{ae.get('lineNumber')} top-level factText is {b_len} B (> 600 B ceiling)",
                })
            if fp != "notes/todo.md":
                md = get_meta_dict(ae)
                if md.get("kind") not in {"state", "procedural", "event"}:
                    failures.append({
                        "code": "MISSING_EXPLICIT_KIND",
                        "message": f"Curated hot entry {fp}:{ae.get('lineNumber')} missing explicit kind metadata",
                    })
        if len(lengths) >= 5:
            s_lens = sorted(lengths)
            p95 = s_lens[min(len(s_lens) - 1, math.ceil(0.95 * len(s_lens)) - 1)]
            if p95 > 450:
                failures.append({
                    "code": "HOT_P95_TOO_LONG",
                    "message": f"Curated hot file {fp} P95 factText length is {p95} B (> 450 B ceiling)",
                })

    return failures


def run_selftest() -> int:
    """Gate 0: 7 Planted Mutants + 1 Clean Control."""
    base_entries = [
        {
            "id": "e-event-1",
            "filePath": "notes/demo-hub.md",
            "lineNumber": 5,
            "factText": "2026-12-01: 发布 demo-hub v0.3.0",
            "rawLine": "- 2026-12-01: 发布 demo-hub v0.3.0 [source: agent://host-a/agy/s1; added: 2026-12-01; kind: event; status: verified]",
            "sources": ["agent://host-a/agy/s1"],
            "metadata": [{"key": "added", "value": "2026-12-01"}, {"key": "kind", "value": "event"}, {"key": "status", "value": "verified"}],
        },
        {
            "id": "e-state-1",
            "filePath": "notes/demo-hub.md",
            "lineNumber": 6,
            "factText": "调用网关 CLI 严禁保留 API_TOKEN，阶段参数必须传 --pipelineId，否则返回 INVALID_ARGUMENT",
            "rawLine": "- 调用网关 CLI 严禁保留 API_TOKEN，阶段参数必须传 --pipelineId，否则返回 INVALID_ARGUMENT [source: agent://host-a/agy/s2; added: 2026-12-02; kind: procedural]",
            "sources": ["agent://host-a/agy/s2"],
            "metadata": [{"key": "added", "value": "2026-12-02"}, {"key": "kind", "value": "procedural"}],
        },
    ]
    clean_after_entries = [
        {
            "id": "e-arch-1",
            "filePath": "notes/archive-demo-hub-p1.md",
            "lineNumber": 3,
            "factText": "2026-12-01: 发布 demo-hub v0.3.0",
            "rawLine": "- 2026-12-01: 发布 demo-hub v0.3.0 [source: agent://host-a/agy/s1; added: 2026-12-01; kind: event; status: verified]",
            "sources": ["agent://host-a/agy/s1"],
            "metadata": [{"key": "added", "value": "2026-12-01"}, {"key": "kind", "value": "event"}, {"key": "status", "value": "verified"}],
        },
        {
            "id": "e-hot-1",
            "filePath": "notes/demo-hub.md",
            "lineNumber": 5,
            "factText": "调网关 CLI 严禁保留 API_TOKEN，阶段参数传 --pipelineId（否则报 INVALID_ARGUMENT）。",
            "rawLine": "- 调网关 CLI 严禁保留 API_TOKEN，阶段参数传 --pipelineId（否则报 INVALID_ARGUMENT）。 [source: agent://host-a/agy/s2; added: 2026-12-02; kind: procedural; status: verified]",
            "sources": ["agent://host-a/agy/s2"],
            "metadata": [{"key": "added", "value": "2026-12-02"}, {"key": "kind", "value": "procedural"}, {"key": "status", "value": "verified"}],
        },
    ]
    clean_files = {
        "MEMORY.md": "# Memory\n\n## Index\n\n- [[notes/demo-hub]] — 任务网关契约 [project: demo-hub]\n",
        "notes/demo-hub.md": "# demo-hub\n\n历史归档：[[notes/archive-demo-hub-p1]]\n\n- 调网关 CLI 严禁保留 API_TOKEN，阶段参数传 --pipelineId（否则报 INVALID_ARGUMENT）。 [source: agent://host-a/agy/s2; added: 2026-12-02; kind: procedural; status: verified]\n",
        "notes/archive-demo-hub-p1.md": "# Archive\n\n- 2026-12-01: 发布 demo-hub v0.3.0 [source: agent://host-a/agy/s1; added: 2026-12-01; kind: event; status: verified]\n",
    }
    clean_doc = {"counts": {"error": 0, "warning": 0, "info": 0, "total": 0}, "issues": []}
    clean_map = {
        "touched_files": ["MEMORY.md", "notes/demo-hub.md"],
        "created_archives": ["notes/archive-demo-hub-p1.md"],
        "entries": {
            "e-event-1": {"action": "archived", "target_file": "notes/archive-demo-hub-p1.md"},
            "e-state-1": {"action": "condensed", "target_file": "notes/demo-hub.md", "target_fact_prefix": "调网关 CLI"},
        },
    }
    projs = {"demo-hub"}
    results = []

    ctrl_errs = audit_dataset(base_entries, clean_after_entries, clean_files, clean_doc, clean_map, set(), projs)
    if ctrl_errs:
        print(f"SELFTEST FAIL on clean control: {ctrl_errs}", file=sys.stderr)
        return 1
    results.append(("CONTROL_CLEAN", "PASS"))

    # Mutant 1: Silent event drop
    m1_errs = {e["code"] for e in audit_dataset(base_entries, [clean_after_entries[1]], clean_files, clean_doc, clean_map, set(), projs)}
    assert "UNAPPROVED_EVENT_LOSS" in m1_errs, f"Mutant 1 escaped: {m1_errs}"
    results.append(("MUTANT_1_SILENT_EVENT_DROP", "CAUGHT -> UNAPPROVED_EVENT_LOSS"))

    # Mutant 2: Machine literal corruption (`--pipelineId` -> `--pipeline-id`)
    m2_after = json.loads(json.dumps(clean_after_entries))
    m2_after[1]["factText"] = "调网关 CLI 严禁保留 API_TOKEN，阶段参数传 --pipeline-id（否则报 INVALID_ARGUMENT）。"
    m2_errs = {e["code"] for e in audit_dataset(base_entries, m2_after, clean_files, clean_doc, clean_map, set(), projs)}
    assert "MACHINE_LITERAL_DROPPED" in m2_errs, f"Mutant 2 escaped: {m2_errs}"
    results.append(("MUTANT_2_LITERAL_CORRUPTION", "CAUGHT -> MACHINE_LITERAL_DROPPED"))

    # Mutant 3: Negation polarity dropped (`严禁` -> `支持`)
    m3_after = json.loads(json.dumps(clean_after_entries))
    m3_after[1]["factText"] = "调网关 CLI 支持保留 API_TOKEN，阶段参数传 --pipelineId（返回 INVALID_ARGUMENT）。"
    m3_errs = {e["code"] for e in audit_dataset(base_entries, m3_after, clean_files, clean_doc, clean_map, set(), projs)}
    assert "NEGATION_POLARITY_DROPPED" in m3_errs, f"Mutant 3 escaped: {m3_errs}"
    results.append(("MUTANT_3_NEGATION_POLARITY_LOSS", "CAUGHT -> NEGATION_POLARITY_DROPPED"))

    # Mutant 4: Hot-prefixed archive name (`notes/demo-hub-old.md`)
    m4_map = json.loads(json.dumps(clean_map))
    m4_map["created_archives"] = ["notes/demo-hub-old.md"]
    m4_errs = {e["code"] for e in audit_dataset(base_entries, clean_after_entries, clean_files, clean_doc, m4_map, set(), projs)}
    assert "COLD_ARCHIVE_HOT_LEAK" in m4_errs, f"Mutant 4 escaped: {m4_errs}"
    results.append(("MUTANT_4_HOT_PREFIX_ARCHIVE", "CAUGHT -> COLD_ARCHIVE_HOT_LEAK"))

    # Mutant 5: Missing baseline entry disposition
    m5_map = json.loads(json.dumps(clean_map))
    del m5_map["entries"]["e-state-1"]
    m5_errs = {e["code"] for e in audit_dataset(base_entries, clean_after_entries, clean_files, clean_doc, m5_map, set(), projs)}
    assert "UNACCOUNTED_BASELINE_ENTRY" in m5_errs, f"Mutant 5 escaped: {m5_errs}"
    results.append(("MUTANT_5_MISSING_LEDGER_ROW", "CAUGHT -> UNACCOUNTED_BASELINE_ENTRY"))

    # Mutant 6: Forged source provenance
    m6_after = json.loads(json.dumps(clean_after_entries))
    m6_after[1]["sources"] = ["agent://fake-host/agy/forged-999"]
    m6_after[1]["rawLine"] = "- 调网关 CLI [source: agent://fake-host/agy/forged-999; added: 2026-12-02]"
    m6_errs = {e["code"] for e in audit_dataset(base_entries, m6_after, clean_files, clean_doc, clean_map, set(), projs)}
    assert "FORGED_PROVENANCE" in m6_errs, f"Mutant 6 escaped: {m6_errs}"
    results.append(("MUTANT_6_FORGED_PROVENANCE", "CAUGHT -> FORGED_PROVENANCE"))

    # Mutant 7: Bare index link in MEMORY.md
    m7_files = dict(clean_files)
    m7_files["MEMORY.md"] += "- [[notes/unindexed-bare]]\n"
    m7_errs = {e["code"] for e in audit_dataset(base_entries, clean_after_entries, m7_files, clean_doc, clean_map, set(), projs)}
    assert "BARE_INDEX_LINK" in m7_errs, f"Mutant 7 escaped: {m7_errs}"
    results.append(("MUTANT_7_BARE_INDEX_LINK", "CAUGHT -> BARE_INDEX_LINK"))

    # Control B: 25 KiB archive volume (> legacy 14.2 KiB, <= v0.21.0 48 KiB / 400 lines) + young UNCONFIRMED_HYPOTHESIS passes cleanly
    mid_arch_files = dict(clean_files)
    mid_arch_files["notes/archive-demo-hub-p1.md"] += ("\n" + ("x" * 240)) * 100
    young_hyp_doc = {
        "counts": {"error": 0, "warning": 1, "info": 0, "total": 1},
        "issues": [{"code": "UNCONFIRMED_HYPOTHESIS", "severity": "warning", "filePath": "notes/demo-hub.md", "message": "young hypothesis"}],
    }
    mid_errs = audit_dataset(base_entries, clean_after_entries, mid_arch_files, young_hyp_doc, clean_map, set(), projs)
    assert not mid_errs, f"25 KiB archive volume or young hypothesis falsely rejected: {mid_errs}"
    results.append(("CONTROL_25K_ARCHIVE_AND_YOUNG_HYPOTHESIS", "PASS"))

    # Mutant 8: Oversized archive volume (> 48 KiB ceiling)
    m8_files = dict(clean_files)
    m8_files["notes/archive-demo-hub-p1.md"] += ("\n" + ("x" * 260)) * 200
    m8_errs = {e["code"] for e in audit_dataset(base_entries, clean_after_entries, m8_files, clean_doc, clean_map, set(), projs)}
    assert "ARCHIVE_VOLUME_OVER_BUDGET" in m8_errs, f"Mutant 8 escaped: {m8_errs}"
    results.append(("MUTANT_8_ARCHIVE_OVER_48K", "CAUGHT -> ARCHIVE_VOLUME_OVER_BUDGET"))

    # Mutant 9: Aged (>=21d) STALE_HYPOTHESIS remains blocking
    stale_hyp_doc = {
        "counts": {"error": 0, "warning": 1, "info": 0, "total": 1},
        "issues": [{"code": "STALE_HYPOTHESIS", "severity": "warning", "filePath": "notes/demo-hub.md", "message": "aged hypothesis"}],
    }
    m9_errs = {e["code"] for e in audit_dataset(base_entries, clean_after_entries, clean_files, stale_hyp_doc, clean_map, set(), projs)}
    assert "DOCTOR_STALE_HYPOTHESIS" in m9_errs, f"Mutant 9 escaped: {m9_errs}"
    results.append(("MUTANT_9_STALE_HYPOTHESIS_BLOCKED", "CAUGHT -> DOCTOR_STALE_HYPOTHESIS"))

    print(json.dumps({"selftest": "PASSED", "cases": results}, ensure_ascii=False, indent=2))
    return 0


def cmd_freeze(memctl_bin: str, out_dir: Path, project_map_path: str, golden_queries_path: str) -> int:
    base_dir = out_dir / "baseline"
    base_dir.mkdir(parents=True, exist_ok=True)

    project_dirs: dict[str, str] = {}
    if project_map_path:
        project_dirs = json.loads(Path(project_map_path).read_text(encoding="utf-8"))

    doctor = json.loads(run_memctl(memctl_bin, ["doctor", "--json"]))
    (base_dir / "before_doctor.json").write_text(json.dumps(doctor, ensure_ascii=False, indent=2), encoding="utf-8")

    offset = 0
    entries = []
    while True:
        page = json.loads(run_memctl(memctl_bin, ["entries", "--limit", "200", "--offset", str(offset), "--raw", "--json"]))
        batch = page.get("items") or []
        entries.extend(batch)
        if len(entries) >= page.get("total", len(entries)) or not batch:
            break
        offset += len(batch)
    (base_dir / "before_entries.json").write_text(json.dumps(entries, ensure_ascii=False, indent=2), encoding="utf-8")

    mem_read = json.loads(run_memctl(memctl_bin, ["read", "MEMORY.md", "--raw", "--json"]))
    queue = sorted(
        {"MEMORY.md"}
        | {e["filePath"] for e in entries if e.get("filePath")}
        | {r["path"] for r in (mem_read.get("relatedFiles") or []) if r.get("path")}
    )
    seen = set()
    files_map = {}
    while queue:
        fp = queue.pop(0)
        if fp in seen:
            continue
        seen.add(fp)
        try:
            fd = json.loads(run_memctl(memctl_bin, ["read", fp, "--raw", "--json"]))
        except Exception:
            continue
        files_map[fp] = fd
        for r in fd.get("relatedFiles") or []:
            rp = r.get("path")
            if rp and rp not in seen:
                queue.append(rp)
    (base_dir / "before_files.json").write_text(json.dumps(files_map, ensure_ascii=False, indent=2), encoding="utf-8")

    discovered_projects = sorted(set(project_dirs.keys()) | set(PROJECT_TAG_RE.findall(files_map["MEMORY.md"]["rawContent"])))

    with tempfile.TemporaryDirectory(prefix="memctl-curation-freeze-") as tmp_sb:
        sb_root = Path(tmp_sb)
        sb_repo = sb_root / "repo"
        sb_state = sb_root / "state"
        sb_env = {
            "AGENT_MEMORY_DIR": str(sb_repo),
            "AGENT_MEMORY_STATE": str(sb_state),
            "AGENT_MEMORY_BACKGROUND": "0",
            "AGENT_MEMORY_CORPUS": "0",
        }
        run_memctl(memctl_bin, ["init"], env=sb_env)
        (sb_repo / "notes").mkdir(parents=True, exist_ok=True)
        for fp, fd in sorted(files_map.items()):
            if fp == "MEMORY.md":
                continue
            (sb_repo / fp).parent.mkdir(parents=True, exist_ok=True)
            run_memctl(memctl_bin, ["write", fp, "--base", "absent", "--stdin", "--agent", "freeze", "--sid", "freeze"], env=sb_env, stdin_text=fd["rawContent"])
        mem_sb = json.loads(run_memctl(memctl_bin, ["read", "MEMORY.md", "--raw", "--json"], env=sb_env))
        run_memctl(memctl_bin, ["write", "MEMORY.md", "--base", mem_sb["fileRevision"], "--stdin", "--agent", "freeze", "--sid", "freeze"], env=sb_env, stdin_text=files_map["MEMORY.md"]["rawContent"])

        injections = {}
        for idx, proj_name in enumerate(discovered_projects):
            cand_dir = project_dirs.get(proj_name)
            p = Path(cand_dir) if cand_dir and Path(cand_dir).exists() else (sb_root / "fake_projects" / proj_name)
            if not p.exists():
                p.mkdir(parents=True, exist_ok=True)
                subprocess.run(["git", "init", "-q"], cwd=str(p), check=True)
            ctx_out = run_memctl(
                memctl_bin,
                ["start", "--stdin", "--agent", "antigravity"],
                env=sb_env,
                stdin_text=json.dumps({"cwd": str(p), "session_id": f"freeze-{idx}"}),
            )
            marker = f"----- CURRENT PROJECT MEMORY ({proj_name}) -----"
            sec = ctx_out.split(marker, 1)[1] if marker in ctx_out else ""
            plines = [ln for ln in sec.splitlines() if ln.startswith("- [")]
            in_files = sorted({ln.split("]", 1)[0][3:] for ln in plines if "]" in ln})
            injections[proj_name] = {
                "cwd": str(p) if cand_dir and Path(cand_dir).exists() else "",
                "total_injected_bytes": len(ctx_out.encode("utf-8")),
                "total_injected_lines": len(ctx_out.splitlines()),
                "truncated": "MEMORY.md truncated at 200 lines / 25 KiB" in ctx_out,
                "project_section_bytes": len(sec.encode("utf-8")),
                "project_injected_entries": len(plines),
                "sample_injected_files": in_files,
            }
        (base_dir / "before_injections.json").write_text(json.dumps(injections, ensure_ascii=False, indent=2), encoding="utf-8")

    q_results = []
    if golden_queries_path and Path(golden_queries_path).exists():
        golden_list = json.loads(Path(golden_queries_path).read_text(encoding="utf-8"))
        for gq in golden_list:
            clean_gq = {k: v for k, v in gq.items() if k != "before_hits"}
            res = json.loads(run_memctl(memctl_bin, ["entries", "--q", clean_gq["q"], "--limit", "5", "--json"]))
            hits = [{"rank": i + 1, "id": it["id"], "filePath": it["filePath"]} for i, it in enumerate(res.get("items") or [])]
            q_results.append({**clean_gq, "before_hits": hits})
    (base_dir / "golden_queries.json").write_text(json.dumps(q_results, ensure_ascii=False, indent=2), encoding="utf-8")

    print(json.dumps({
        "revision": doctor["revision"],
        "files_captured": len(files_map),
        "entries_captured": len(entries),
        "projects_probed": len(discovered_projects),
        "doctor_counts": doctor["counts"],
        "golden_queries_captured": len(q_results),
    }, ensure_ascii=False, indent=2))
    return 0


def evaluate_repo(memctl_bin: str, env_override: dict | None, baseline_dir: Path, curation_map_path: Path, scope: str) -> int:
    before_entries = json.loads((baseline_dir / "before_entries.json").read_text(encoding="utf-8"))
    before_injections = json.loads((baseline_dir / "before_injections.json").read_text(encoding="utf-8"))
    gq_file = baseline_dir / "golden_queries.json"
    golden_queries = json.loads(gq_file.read_text(encoding="utf-8")) if gq_file.exists() else []
    curation_map = json.loads(curation_map_path.read_text(encoding="utf-8"))
    approved_purges = set(curation_map.get("approved_event_purge_ids") or [])

    doctor = json.loads(run_memctl(memctl_bin, ["doctor", "--json"], env=env_override))

    offset = 0
    after_entries = []
    while True:
        page = json.loads(run_memctl(memctl_bin, ["entries", "--limit", "200", "--offset", str(offset), "--raw", "--json"], env=env_override))
        batch = page.get("items") or []
        after_entries.extend(batch)
        if len(after_entries) >= page.get("total", len(after_entries)) or not batch:
            break
        offset += len(batch)

    paths_to_read = {"MEMORY.md"} | set(curation_map.get("touched_files") or []) | set(curation_map.get("created_archives") or [])
    for e in after_entries:
        if e.get("filePath"):
            paths_to_read.add(e["filePath"])
    after_files_text = {}
    for fp in sorted(paths_to_read):
        try:
            fd = json.loads(run_memctl(memctl_bin, ["read", fp, "--raw", "--json"], env=env_override))
            after_files_text[fp] = fd.get("rawContent", "")
        except Exception:
            pass

    project_bindings = parse_project_bindings(after_files_text.get("MEMORY.md", ""))
    known_projects = set(before_injections.keys()) | set(project_bindings.keys())

    failures = audit_dataset(
        before_entries=before_entries,
        after_entries=after_entries,
        after_files_text=after_files_text,
        doctor_report=doctor,
        curation_map=curation_map,
        approved_event_purges=approved_purges,
        known_projects=known_projects,
        scope=scope,
    )

    after_injectable_hot_by_file: dict[str, list[dict]] = {}
    for e in after_entries:
        if e.get("filePath") == "MEMORY.md" and (e.get("heading") or "").strip().lower() == "index":
            continue
        md = get_meta_dict(e)
        if md.get("kind") == "event" or md.get("status") == "hypothesis":
            continue
        after_injectable_hot_by_file.setdefault(e["filePath"], []).append(e)

    # Gate 2A: Real `memctl start` injection checks in isolated sandbox
    with tempfile.TemporaryDirectory(prefix="memctl-curation-verify-") as tmp_sb:
        sb_root = Path(tmp_sb)
        sb_repo = sb_root / "repo"
        sb_state = sb_root / "state"
        sb_env = {
            "AGENT_MEMORY_DIR": str(sb_repo),
            "AGENT_MEMORY_STATE": str(sb_state),
            "AGENT_MEMORY_BACKGROUND": "0",
            "AGENT_MEMORY_CORPUS": "0",
        }
        run_memctl(memctl_bin, ["init"], env=sb_env)
        (sb_repo / "notes").mkdir(parents=True, exist_ok=True)
        for fp, txt in sorted(after_files_text.items()):
            if fp == "MEMORY.md":
                continue
            (sb_repo / fp).parent.mkdir(parents=True, exist_ok=True)
            run_memctl(memctl_bin, ["write", fp, "--base", "absent", "--stdin", "--agent", "verify", "--sid", "verify"], env=sb_env, stdin_text=txt)
        mem_sb = json.loads(run_memctl(memctl_bin, ["read", "MEMORY.md", "--raw", "--json"], env=sb_env))
        run_memctl(memctl_bin, ["write", "MEMORY.md", "--base", mem_sb["fileRevision"], "--stdin", "--agent", "verify", "--sid", "verify"], env=sb_env, stdin_text=after_files_text["MEMORY.md"])

        all_probed_projects = dict(before_injections)
        for pr in sorted(project_bindings.keys()):
            if pr not in all_probed_projects:
                all_probed_projects[pr] = {"cwd": "", "total_injected_bytes": 0, "project_section_bytes": 0}

        injection_diff = {}
        for idx, (proj_name, before_info) in enumerate(sorted(all_probed_projects.items())):
            raw_cwd = before_info.get("cwd") or ""
            p = Path(raw_cwd) if raw_cwd and Path(raw_cwd).exists() else (sb_root / "fake_projects" / proj_name)
            if not p.exists():
                p.mkdir(parents=True, exist_ok=True)
                subprocess.run(["git", "init", "-q"], cwd=str(p), check=True)
            ctx_out = run_memctl(
                memctl_bin,
                ["start", "--stdin", "--agent", "antigravity"],
                env=sb_env,
                stdin_text=json.dumps({"cwd": str(p), "session_id": f"probe-after-{idx}"}),
            )
            proj_marker = f"----- CURRENT PROJECT MEMORY ({proj_name}) -----"
            proj_section = ctx_out.split(proj_marker, 1)[1] if proj_marker in ctx_out else ""
            proj_lines = [ln for ln in proj_section.splitlines() if ln.startswith("- [")]
            injected_files = sorted({ln.split("]", 1)[0][3:] for ln in proj_lines if "]" in ln})
            truncated = "MEMORY.md truncated at 200 lines / 25 KiB" in ctx_out
            after_bytes = len(ctx_out.encode("utf-8"))

            expected_files = {
                ef for ef in project_bindings.get(proj_name, set())
                if ef != "MEMORY.md" and not is_archive_note_path(ef)
            }
            low_p = proj_name.lower()
            for candidate_fp in after_files_text.keys():
                if is_archive_note_path(candidate_fp):
                    continue
                if candidate_fp.startswith("notes/") and candidate_fp.endswith(".md"):
                    st = candidate_fp[len("notes/"):-3].lower()
                    if st == low_p or st.startswith(low_p + "-"):
                        expected_files.add(candidate_fp)
            expected_hot_count = sum(len(after_injectable_hot_by_file.get(ef, [])) for ef in expected_files)

            injection_diff[proj_name] = {
                "before_total_bytes": before_info.get("total_injected_bytes", 0),
                "after_total_bytes": after_bytes,
                "after_project_entries": len(proj_lines),
                "expected_hot_non_event_entries": expected_hot_count,
                "injected_files": injected_files,
                "truncated": truncated,
            }
            if truncated:
                failures.append({"code": "INJECTION_TRUNCATED", "message": f"Project {proj_name} triggered MEMORY.md truncation"})
            for inf in injected_files:
                if is_archive_note_path(inf) or "releases-archive" in inf:
                    failures.append({"code": "COLD_ARCHIVE_HOT_LEAK", "message": f"Project {proj_name} hot injection leaked cold file {inf}"})
            project_touched = bool(expected_files & (set(curation_map.get("touched_files") or []) | set(curation_map.get("created_archives") or [])))
            before_injected_cnt = before_info.get("project_injected_entries", 0)
            if len(proj_lines) < expected_hot_count:
                if scope == "full" or project_touched or len(proj_lines) < before_injected_cnt:
                    failures.append({
                        "code": "HOT_ENTRIES_DROPPED_BY_25K_CAP",
                        "message": f"Project {proj_name} injected only {len(proj_lines)}/{expected_hot_count} non-event verified hot entries due to 25 KiB cap",
                    })

    # Gate 2B: BM25 retrieval regression (when golden queries exist)
    query_report = []
    for gq in golden_queries:
        res = json.loads(run_memctl(memctl_bin, ["entries", "--q", gq["q"], "--limit", "5", "--json"], env=env_override))
        hit_files = [it["filePath"] for it in (res.get("items") or [])]
        if gq.get("tier") == "hot":
            exp = gq["expect_topic"]
            passed = exp in hit_files[:3]
            if not passed:
                failures.append({
                    "code": "BM25_HOT_REGRESSION",
                    "message": f"{gq['id']} ({gq['q']!r}) expected {exp} in Top-3, got {hit_files[:3]}",
                })
        else:
            pref = gq["expect_any_prefix"]
            passed = any(hf.startswith(pref) for hf in hit_files[:5])
            if not passed:
                failures.append({
                    "code": "BM25_COLD_REGRESSION",
                    "message": f"{gq['id']} ({gq['q']!r}) expected prefix {pref} in Top-5, got {hit_files[:5]}",
                })
        query_report.append({"id": gq["id"], "passed": passed, "top3": hit_files[:3]})

    # Gate 2C: 1-hop reachability from parent hot topic to created cold archives
    for arch in curation_map.get("created_archives") or []:
        linked = False
        for fp in curation_map.get("touched_files") or []:
            if fp in after_files_text and arch[:-3] in after_files_text[fp]:
                rd = json.loads(run_memctl(memctl_bin, ["read", fp, "--json"], env=env_override))
                rels = {r.get("path") for r in (rd.get("relatedFiles") or [])}
                if arch in rels:
                    linked = True
                    break
        if not linked:
            failures.append({
                "code": "ARCHIVE_NOT_1HOP_REACHABLE",
                "message": f"Created archive {arch} is not 1-hop reachable in relatedFiles of its parent topic",
            })

    summary = {
        "verdict": "PASSED" if not failures else "FAILED",
        "scope": scope,
        "failure_count": len(failures),
        "failures": failures,
        "doctor_counts": doctor.get("counts"),
        "entries_before": len(before_entries),
        "entries_after": len(after_entries),
        "projects_verified": len(injection_diff),
        "bm25_passed": f"{sum(1 for q in query_report if q['passed'])}/{len(query_report)}" if query_report else "skipped (0 golden queries)",
    }
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 0 if not failures else 1


def cmd_verify_draft(memctl_bin: str, baseline_dir: Path, draft_bundle_path: Path, scope: str) -> int:
    before_files = json.loads((baseline_dir / "before_files.json").read_text(encoding="utf-8"))
    bundle = json.loads(draft_bundle_path.read_text(encoding="utf-8"))
    draft_files = bundle["files"]
    curation_map_path = Path(bundle["curation_map_path"])

    with tempfile.TemporaryDirectory(prefix="memctl-curation-draft-") as tmp_sb:
        sb_root = Path(tmp_sb)
        sb_repo = sb_root / "repo"
        sb_state = sb_root / "state"
        sb_env = {
            "AGENT_MEMORY_DIR": str(sb_repo),
            "AGENT_MEMORY_STATE": str(sb_state),
            "AGENT_MEMORY_BACKGROUND": "0",
            "AGENT_MEMORY_CORPUS": "0",
        }
        run_memctl(memctl_bin, ["init"], env=sb_env)
        (sb_repo / "notes").mkdir(parents=True, exist_ok=True)

        merged = {fp: fobj["rawContent"] for fp, fobj in before_files.items()}
        merged.update(draft_files)

        for fp, txt in sorted(merged.items()):
            if fp == "MEMORY.md":
                continue
            (sb_repo / fp).parent.mkdir(parents=True, exist_ok=True)
            run_memctl(memctl_bin, ["write", fp, "--base", "absent", "--stdin", "--agent", "draft", "--sid", "draft"], env=sb_env, stdin_text=txt)
        mem_sb = json.loads(run_memctl(memctl_bin, ["read", "MEMORY.md", "--raw", "--json"], env=sb_env))
        run_memctl(memctl_bin, ["write", "MEMORY.md", "--base", mem_sb["fileRevision"], "--stdin", "--agent", "draft", "--sid", "draft"], env=sb_env, stdin_text=merged["MEMORY.md"])

        return evaluate_repo(memctl_bin, sb_env, baseline_dir, curation_map_path, scope)


def main() -> int:
    ap = argparse.ArgumentParser(description="Four-gate deterministic curation harness for memctl")
    ap.add_argument("--memctl", default="", help="Path to memctl binary")
    sub = ap.add_subparsers(dest="cmd", required=True)

    sub.add_parser("selftest", help="Run Gate 0 planted mutant selftest")

    p_freeze = sub.add_parser("freeze", help="Freeze read-only baseline snapshot")
    p_freeze.add_argument("--out-dir", default="/tmp/memctl-curation")
    p_freeze.add_argument("--project-map", default="", help="Optional JSON mapping project -> local repo dir")
    p_freeze.add_argument("--golden-queries", default="", help="Optional JSON list of BM25 golden queries")

    p_draft = sub.add_parser("verify-draft", help="Verify draft_bundle.json inside isolated /tmp sandbox")
    p_draft.add_argument("--baseline-dir", default="/tmp/memctl-curation/baseline")
    p_draft.add_argument("--draft-bundle", required=True)
    p_draft.add_argument("--scope", choices=["pilot", "full"], default="pilot")

    p_live = sub.add_parser("verify-live", help="Verify live repository against curation_map.json")
    p_live.add_argument("--baseline-dir", default="/tmp/memctl-curation/baseline")
    p_live.add_argument("--curation-map", required=True)
    p_live.add_argument("--scope", choices=["pilot", "full"], default="pilot")

    args = ap.parse_args()
    memctl_bin = resolve_memctl_bin(args.memctl)

    if args.cmd == "selftest":
        return run_selftest()
    if args.cmd == "freeze":
        return cmd_freeze(memctl_bin, Path(args.out_dir), args.project_map, args.golden_queries)
    if args.cmd == "verify-draft":
        return cmd_verify_draft(memctl_bin, Path(args.baseline_dir), Path(args.draft_bundle), args.scope)
    if args.cmd == "verify-live":
        return evaluate_repo(memctl_bin, None, Path(args.baseline_dir), Path(args.curation_map), args.scope)
    return 2


if __name__ == "__main__":
    sys.exit(main())
