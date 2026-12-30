#!/usr/bin/env python3
"""Read-only diagnostic radar and software-iteration git change harvester for memctl.

Capabilities:
  1. Audits MEMORY.md hot injection budget, bare index links, cold-archive hot leaks,
     and project tag bindings without modifying the memory repository.
  2. Classifies all reachable memory files across the 5 content domains (D1-D5 + Cold Archive),
     quantifying event inflation, oversized single-line bullets (>600 B), metadata coverage,
     and recommended memctl v0.21.0+ execution channel (Mode A operations[] incl. archive_entries vs Mode B files[]).
  3. When --workspace <git-repo> is supplied, harvests high-signal software iteration changes:
     - Native `memctl doctor --workspace` STALE_CODE_ANCHOR and RESOLVED_CONDITION_ANCHOR findings;
     - Git commits touching files referenced in project memory `anchors` (incl. `!anchor`) or backticks;
     - High-SNR commits (specs/ADRs/AGENTS.md, build/deps/CLI flags, new linter/guard tests
       that may supersede prose memories, and recent version tags).
"""
import argparse
import json
import math
import os
import re
import shutil
import subprocess
import sys
from collections import Counter, defaultdict
from pathlib import Path

WEEKLY_LOG_STEM_RE = re.compile(r"^daily-work-log-\d{4}-w\d{2}[a-z]?$")
WEEKLY_LOG_LINK_RE = re.compile(r"daily-work-log-\d{4}-w\d{2}[a-z]?")
PROJECT_TAG_RE = re.compile(r"project:\s*([A-Za-z0-9._\u4e00-\u9fff-]+)")
WIKILINK_RE = re.compile(r"\[\[([^\]]+)\]\]")


def normalize_notes_stem(rel_path: str) -> str:
    clean = re.sub(r"^(?:\./)+", "", rel_path.strip()).replace("\\", "/").lstrip("/")
    low = clean.lower()
    if not low.startswith("notes/"):
        return ""
    if low.endswith(".md"):
        stem = low[len("notes/"):-3]
    elif low.endswith(".markdown"):
        stem = low[len("notes/"):-len(".markdown")]
    else:
        return ""
    if not stem or "/" in stem:
        return ""
    return stem


def is_archive_note_path(rel_path: str) -> bool:
    stem = normalize_notes_stem(rel_path)
    if not stem:
        return False
    if stem.startswith("archive-") and len(stem) > len("archive-"):
        return True
    return bool(WEEKLY_LOG_STEM_RE.match(stem))


def archive_matches_project(
    arch_path: str,
    project: str,
    project_files: set[str],
    backlinks: dict[str, set[str]],
) -> bool:
    if not is_archive_note_path(arch_path):
        return False
    low_proj = project.strip().lower()
    if not low_proj:
        return False
    for src in backlinks.get(arch_path, set()):
        if src == "MEMORY.md" or is_archive_note_path(src):
            continue
        src_stem = normalize_notes_stem(src)
        if src in project_files or src_stem == low_proj or src_stem.startswith(low_proj + "-"):
            return True
    stem = normalize_notes_stem(arch_path)
    if stem == f"archive-{low_proj}":
        return True
    prefix = f"archive-{low_proj}-p"
    return stem.startswith(prefix) and stem[len(prefix):].isdigit()
BACKTICK_PATH_RE = re.compile(r"`([A-Za-z0-9_./-]+(?:\.[A-Za-z0-9_]+|/[A-Za-z0-9_.-]+))(?:#[A-Za-z0-9_]+)?`")
OPS_SIGNAL_RE = re.compile(
    r"(\bssh\b|\bsystemd\b|\blaunchd\b|\bdocker\b|\bcaddy\b|\bdns\b|\btailscale\b|\b127\.0\.0\.1\b|\blocalhost:\d+\b|--[a-zA-Z0-9-]+)",
    re.IGNORECASE,
)

HIGH_SIGNAL_SPEC_RE = re.compile(r"(^|/)(AGENTS\.md|CLAUDE\.md|GEMINI\.md|README\.md|ARCHITECTURE\.md)$|(^|/)(docs|research|adr)/", re.IGNORECASE)
HIGH_SIGNAL_BOUNDARY_RE = re.compile(
    r"(^|/)(go\.mod|package\.json|Cargo\.toml|pyproject\.toml|Makefile|Dockerfile|wrangler\.(toml|json|jsonc))$|^\.github/workflows/|(^|/)(cmd|cli|schema|migrations)/",
    re.IGNORECASE,
)
HIGH_SIGNAL_GUARD_RE = re.compile(
    r"(_test\.go|\.test\.[jt]sx?|\.spec\.[jt]sx?|test_.*\.py|eslint|golangci|lint|guard|budget|evals/)",
    re.IGNORECASE,
)


def resolve_memctl_bin(explicit_bin: str) -> str:
    if explicit_bin:
        return explicit_bin
    found = shutil.which("memctl")
    if found:
        return found
    fallback = Path.home() / ".agent-memory" / "bin" / "memctl"
    if fallback.is_file() and os.access(fallback, os.X_OK):
        return str(fallback)
    return "memctl"


def run_cmd(cmd: list[str], cwd: str | None = None) -> str:
    res = subprocess.run(cmd, cwd=cwd, text=True, capture_output=True)
    if res.returncode != 0:
        raise RuntimeError(f"{' '.join(cmd)} failed ({res.returncode}): {res.stderr.strip()}")
    return res.stdout


def get_meta_dict(entry: dict) -> dict[str, str]:
    raw_md = entry.get("metadata") or []
    if isinstance(raw_md, list):
        return {
            str(m.get("key") or m.get("Key")): str(m.get("value") or m.get("Value"))
            for m in raw_md
            if isinstance(m, dict) and (m.get("key") or m.get("Key"))
        }
    return {str(k): str(v) for k, v in raw_md.items()} if isinstance(raw_md, dict) else {}


def parse_memory_index(memory_text: str) -> dict:
    lines = memory_text.splitlines()
    index_anomalies = []
    project_to_files: dict[str, set[str]] = defaultdict(set)
    file_to_projects: dict[str, set[str]] = defaultdict(set)
    indexed_files: set[str] = set()

    in_index = False
    index_line_count = 0
    pref_line_count = 0
    current_h2 = ""

    for idx, line in enumerate(lines, start=1):
        s = line.strip()
        if s.startswith("## "):
            current_h2 = s[3:].strip().lower()
            in_index = current_h2 == "index"
            continue
        if not (s.startswith("- ") or s.startswith("* ")):
            continue
        if in_index:
            index_line_count += 1
            links = []
            for wl in WIKILINK_RE.findall(s):
                clean = re.sub(r"^(?:\./)+", "", wl.strip()).lstrip("/")
                if "/" not in clean:
                    clean = "notes/" + clean
                if not clean.endswith(".md") and not clean.endswith(".markdown"):
                    clean += ".md"
                links.append(clean)
                indexed_files.add(clean)
            if "notes/archive-" in s or any(is_archive_note_path(lf) for lf in links) or WEEKLY_LOG_LINK_RE.search(s):
                index_anomalies.append({
                    "line": idx,
                    "code": "COLD_ARCHIVE_HOT_LEAK",
                    "detail": s,
                })
            if "—" not in s and " - " not in s:
                index_anomalies.append({
                    "line": idx,
                    "code": "BARE_INDEX_LINK",
                    "detail": s,
                })
            projs = PROJECT_TAG_RE.findall(s)
            for pr in projs:
                for lf in links:
                    project_to_files[pr].add(lf)
                    file_to_projects[lf].add(pr)
        else:
            pref_line_count += 1

    return {
        "total_lines": len(lines),
        "total_bytes": len(memory_text.encode("utf-8")),
        "index_entries": index_line_count,
        "preference_entries": pref_line_count,
        "anomalies": index_anomalies,
        "project_to_files": {k: sorted(v) for k, v in project_to_files.items()},
        "file_to_projects": {k: sorted(v) for k, v in file_to_projects.items()},
        "indexed_files": sorted(indexed_files),
    }


def classify_file_domain(
    file_path: str,
    entries: list[dict],
    file_to_projects: dict[str, list[str]],
    known_projects: set[str],
) -> tuple[str, list[str]]:
    warnings = []
    if file_path == "MEMORY.md":
        return "D3_global_preferences_and_index", warnings

    stem = file_path[len("notes/"):] if file_path.startswith("notes/") else file_path
    if stem.endswith(".md"):
        stem = stem[:-3]

    if stem.startswith("archive-") or WEEKLY_LOG_STEM_RE.match(stem):
        return "COLD_archive_volume", warnings

    if stem.endswith("-archive") or stem.endswith("-releases-archive") or stem.endswith("-history"):
        for proj in known_projects:
            if stem.lower().startswith(proj.lower() + "-"):
                warnings.append(f"HOT_PREFIX_ARCHIVE_RISK: matches project '{proj}-*' auto-injection rule")
        if len(entries) == 0:
            return "COLD_redirect_stub", warnings
        return "COLD_misnamed_archive", warnings

    if stem in {"todo", "daily-work-log"} or stem.startswith("daily-work-log"):
        return "D5_rolling_log_or_prospective_todo", warnings

    has_anchors = any("anchors" in get_meta_dict(e) for e in entries)
    bound_projects = file_to_projects.get(file_path) or []
    matches_known = any(stem.lower() == p.lower() or stem.lower().startswith(p.lower() + "-") for p in known_projects)
    if bound_projects or has_anchors or matches_known:
        return "D1_software_engineering_project", warnings

    if "glossary" in stem.lower() or "background" in stem.lower() or "terminology" in stem.lower():
        return "D4_domain_glossary_or_reference", warnings

    combined_text = " ".join(e.get("factText", "") for e in entries)
    if OPS_SIGNAL_RE.search(combined_text):
        return "D2_infrastructure_and_tooling_ops", warnings

    return "D3_personal_habits_or_general_notes", warnings


def extract_entry_code_paths(entries: list[dict]) -> tuple[set[str], set[str], set[str]]:
    """Return (positive_anchors, condition_anchors, backtick_candidates)."""
    positive: set[str] = set()
    condition: set[str] = set()
    backticked: set[str] = set()
    for e in entries:
        md = get_meta_dict(e)
        raw_anchors = md.get("anchors", "")
        if raw_anchors:
            for item in raw_anchors.split(","):
                raw_item = item.strip()
                is_negated = raw_item.startswith("!")
                if is_negated:
                    raw_item = raw_item[1:].strip()
                tok = re.sub(r"^(?:\./)+", "", raw_item.split("#", 1)[0].split("@", 1)[0].strip()).lstrip("/")
                if tok:
                    if is_negated:
                        condition.add(tok)
                    else:
                        positive.add(tok)
        for m in BACKTICK_PATH_RE.finditer(e.get("factText", "")):
            cand = re.sub(r"^(?:\./)+", "", m.group(1).strip()).lstrip("/")
            if "/" in cand and not cand.startswith(("~", "http:", "https:", "notes/", "agent:")):
                backticked.add(cand)
    explicit_all = positive | condition
    return positive, condition, (backticked - explicit_all)


def harvest_workspace_changes(
    workspace_dir: str,
    project_entries: list[dict],
    doctor_ws: dict,
    since_override: str | None,
    max_commits: int = 150,
) -> dict:
    ws = Path(workspace_dir).resolve()
    if not (ws / ".git").exists():
        top = subprocess.run(
            ["git", "-C", str(ws), "rev-parse", "--show-toplevel"],
            text=True,
            capture_output=True,
        )
        if top.returncode != 0:
            return {"error": f"{workspace_dir} is not a Git repository"}
        ws = Path(top.stdout.strip())

    # Determine effective baseline date from active state/procedural entries
    recency_dates = []
    for e in project_entries:
        md = get_meta_dict(e)
        if md.get("kind") == "event":
            continue
        eff = max(md.get("added", ""), md.get("verified", ""))
        if re.match(r"^\d{4}-\d{2}-\d{2}$", eff):
            recency_dates.append(eff)
    recency_dates.sort()
    inferred_since = since_override or (recency_dates[0] if recency_dates else "")

    positive_anchors, condition_anchors, backtick_cands = extract_entry_code_paths(project_entries)
    verified_repo_paths: set[str] = set(positive_anchors | condition_anchors)
    missing_on_disk: list[str] = []
    resolved_conditions_on_disk: list[str] = []

    for p in sorted(positive_anchors):
        if not (ws / p).exists():
            missing_on_disk.append(p)

    for p in sorted(condition_anchors):
        if not (ws / p).exists():
            resolved_conditions_on_disk.append(p)

    for p in sorted(backtick_cands):
        if (ws / p).exists():
            verified_repo_paths.add(p)
        else:
            prev = subprocess.run(
                ["git", "-C", str(ws), "log", "-n", "1", "--format=%H", "--", p],
                text=True,
                capture_output=True,
            )
            if prev.returncode == 0 and prev.stdout.strip():
                verified_repo_paths.add(p)
                missing_on_disk.append(p)

    anchored_paths = sorted(verified_repo_paths)

    log_cmd = ["git", "-C", str(ws), "log", f"-n{max_commits}", "--date=short", "--pretty=format:__COMMIT__|%h|%ad|%s", "--name-status"]
    if inferred_since:
        since_arg = f"{inferred_since} 00:00:00" if re.match(r"^\d{4}-\d{2}-\d{2}$", inferred_since) else inferred_since
        log_cmd.insert(5, f"--since={since_arg}")
    raw_log = run_cmd(log_cmd)

    anchored_set = set(anchored_paths)
    anchor_touched_commits = []
    spec_commits = []
    boundary_commits = []
    guard_encoding_commits = []

    cur = None
    for line in raw_log.splitlines():
        if line.startswith("__COMMIT__|"):
            if cur:
                if cur["anchor_hits"]:
                    anchor_touched_commits.append({
                        "sha": cur["sha"],
                        "date": cur["date"],
                        "subject": cur["subject"],
                        "anchor_files": sorted(cur["anchor_hits"]),
                    })
                if cur["spec_hits"]:
                    spec_commits.append({
                        "sha": cur["sha"],
                        "date": cur["date"],
                        "subject": cur["subject"],
                        "files": sorted(cur["spec_hits"])[:6],
                    })
                if cur["boundary_hits"]:
                    boundary_commits.append({
                        "sha": cur["sha"],
                        "date": cur["date"],
                        "subject": cur["subject"],
                        "files": sorted(cur["boundary_hits"])[:6],
                    })
                if cur["guard_hits"]:
                    guard_encoding_commits.append({
                        "sha": cur["sha"],
                        "date": cur["date"],
                        "subject": cur["subject"],
                        "guard_files": sorted(cur["guard_hits"])[:6],
                    })
            parts = line.split("|", 3)
            cur = {
                "sha": parts[1],
                "date": parts[2],
                "subject": parts[3] if len(parts) > 3 else "",
                "anchor_hits": set(),
                "spec_hits": set(),
                "boundary_hits": set(),
                "guard_hits": set(),
            }
            continue
        if not cur or not line.strip():
            continue
        cols = line.split("\t")
        status = cols[0]
        paths_in_line = [c.strip() for c in cols[1:] if c.strip()]
        for fp in paths_in_line:
            if fp in anchored_set:
                cur["anchor_hits"].add(f"{status}:{fp}")
            if HIGH_SIGNAL_SPEC_RE.search(fp):
                cur["spec_hits"].add(fp)
            if HIGH_SIGNAL_BOUNDARY_RE.search(fp):
                cur["boundary_hits"].add(fp)
            if status.startswith("A") and HIGH_SIGNAL_GUARD_RE.search(fp):
                cur["guard_hits"].add(fp)

    if cur:
        if cur["anchor_hits"]:
            anchor_touched_commits.append({
                "sha": cur["sha"],
                "date": cur["date"],
                "subject": cur["subject"],
                "anchor_files": sorted(cur["anchor_hits"]),
            })
        if cur["spec_hits"]:
            spec_commits.append({
                "sha": cur["sha"],
                "date": cur["date"],
                "subject": cur["subject"],
                "files": sorted(cur["spec_hits"])[:6],
            })
        if cur["boundary_hits"]:
            boundary_commits.append({
                "sha": cur["sha"],
                "date": cur["date"],
                "subject": cur["subject"],
                "files": sorted(cur["boundary_hits"])[:6],
            })
        if cur["guard_hits"]:
            guard_encoding_commits.append({
                "sha": cur["sha"],
                "date": cur["date"],
                "subject": cur["subject"],
                "guard_files": sorted(cur["guard_hits"])[:6],
            })

    tags_raw = run_cmd(["git", "-C", str(ws), "tag", "--sort=-creatordate"])
    recent_tags = [t.strip() for t in tags_raw.splitlines() if t.strip()][:5]

    stale_anchors = [
        iss for iss in (doctor_ws.get("issues") or [])
        if iss.get("code") == "STALE_CODE_ANCHOR"
    ]
    resolved_condition_anchors = [
        iss for iss in (doctor_ws.get("issues") or [])
        if iss.get("code") == "RESOLVED_CONDITION_ANCHOR"
    ]

    return {
        "workspace_root": str(ws),
        "project_name": ws.name,
        "since_window": inferred_since or f"last_{max_commits}_commits",
        "recent_tags": recent_tags,
        "referenced_code_paths_count": len(anchored_paths),
        "missing_code_paths_on_HEAD": missing_on_disk,
        "resolved_condition_paths_on_HEAD": resolved_conditions_on_disk,
        "doctor_stale_code_anchors": stale_anchors,
        "doctor_resolved_condition_anchors": resolved_condition_anchors,
        "harvest_channels": {
            "1_anchor_touched_commits": anchor_touched_commits[:15],
            "2_spec_and_contract_shifts": spec_commits[:12],
            "3_boundary_and_config_shifts": boundary_commits[:12],
            "4_new_guard_or_test_files_purge_check": guard_encoding_commits[:12],
        },
    }


def analyze_snapshot(
    memory_md_raw: str,
    files_raw: dict[str, str],
    entries: list[dict],
    doctor: dict,
    proposals: list[dict],
    project_filter: str | None = None,
) -> dict:
    idx_report = parse_memory_index(memory_md_raw)
    known_projects = set(idx_report["project_to_files"].keys())
    if project_filter:
        known_projects.add(project_filter)

    entries_by_file: dict[str, list[dict]] = defaultdict(list)
    for e in entries:
        if e.get("filePath") == "MEMORY.md" and (e.get("heading") or "").strip().lower() == "index":
            continue
        entries_by_file[e.get("filePath", "")].append(e)

    file_summaries = []
    domain_counter = Counter()
    mode_a_candidates = []
    mode_a_archive_split_candidates = []
    mode_b_candidates = []

    backlinks: dict[str, set[str]] = defaultdict(set)
    for src_fp, src_raw in files_raw.items():
        for wl in WIKILINK_RE.findall(src_raw):
            clean = re.sub(r"^(?:\./)+", "", wl.strip()).lstrip("/")
            if "/" not in clean and clean.lower() != "memory" and clean.lower() != "memory.md":
                clean = "notes/" + clean
            if not clean.endswith(".md") and not clean.endswith(".markdown"):
                clean += ".md"
            backlinks[clean].add(src_fp)

    if idx_report["anomalies"] or idx_report["total_lines"] > 65:
        mode_b_candidates.append("MEMORY.md")

    project_bound_files = set(idx_report["project_to_files"].get(project_filter, [])) if project_filter else set()

    for fp in sorted(files_raw.keys()):
        raw = files_raw[fp]
        f_entries = entries_by_file.get(fp, [])
        if project_filter and fp != "MEMORY.md":
            bound = idx_report["file_to_projects"].get(fp, [])
            stem = normalize_notes_stem(fp) or fp
            low_pf = project_filter.lower()
            is_proj_hot = (
                project_filter in bound
                or (not is_archive_note_path(fp) and (stem == low_pf or stem.startswith(low_pf + "-")))
            )
            is_proj_arch = archive_matches_project(fp, project_filter, project_bound_files, backlinks)
            if not (is_proj_hot or is_proj_arch):
                continue

        domain, dom_warnings = classify_file_domain(fp, f_entries, idx_report["file_to_projects"], known_projects)
        domain_counter[domain] += 1

        b_size = len(raw.encode("utf-8"))
        l_count = len(raw.splitlines())
        lengths = sorted(len((e.get("factText") or "").encode("utf-8")) for e in f_entries)
        p95 = lengths[min(len(lengths) - 1, math.ceil(0.95 * len(lengths)) - 1)] if lengths else 0
        over_600 = sum(1 for x in lengths if x > 600)

        kinds = Counter()
        hypotheses = 0
        anchored = 0
        until_cnt = 0
        verified_cnt = 0
        for e in f_entries:
            md = get_meta_dict(e)
            kinds[md.get("kind", "implicit_state")] += 1
            if md.get("status") == "hypothesis":
                hypotheses += 1
            if "anchors" in md:
                anchored += 1
            if "until" in md:
                until_cnt += 1
            if "verified" in md:
                verified_cnt += 1

        ev_cnt = kinds["event"]
        file_issue_codes = {
            iss.get("code")
            for iss in (doctor.get("issues") or [])
            if iss.get("filePath") == fp
        }
        antirot_hit = bool(
            file_issue_codes
            & {
                "STALE_CODE_ANCHOR",
                "RESOLVED_CONDITION_ANCHOR",
                "CONTRADICTION_CANDIDATE",
                "NEAR_DUPLICATE",
                "STALE_HYPOTHESIS",
                "ENTRY_LINE_BLOAT",
                "TOPIC_BLOAT",
            }
        )
        needs_archive_split = (
            not domain.startswith("COLD_")
            and fp != "MEMORY.md"
            and ((b_size > 12 * 1024 and ev_cnt >= 5) or ev_cnt >= 8)
        )
        needs_condense = (
            not domain.startswith("COLD_")
            and (
                over_600 > 0
                or kinds["implicit_state"] > 0
                or hypotheses > 0
                or (b_size > 12 * 1024 and ev_cnt < 5)
                or (fp != "MEMORY.md" and antirot_hit)
            )
        )

        if domain == "COLD_misnamed_archive":
            mode_b_candidates.append(fp)
        else:
            if needs_archive_split:
                mode_a_candidates.append(fp)
                mode_a_archive_split_candidates.append(fp)
            if needs_condense:
                mode_a_candidates.append(fp)

        file_summaries.append({
            "path": fp,
            "domain": domain,
            "bytes": b_size,
            "lines": l_count,
            "entries": len(f_entries),
            "events": ev_cnt,
            "oversized_gt_600B": over_600,
            "p95_fact_bytes": p95,
            "implicit_kind_entries": kinds["implicit_state"],
            "anchored_entries": anchored,
            "until_entries": until_cnt,
            "verified_stamped_entries": verified_cnt,
            "hypotheses": hypotheses,
            "needs_cold_archive_split": needs_archive_split,
            "needs_state_condensation": needs_condense,
            "warnings": dom_warnings,
        })

    issue_counts = Counter(i.get("code") for i in (doctor.get("issues") or []))
    ready_proposals = [
        p for p in proposals
        if p.get("status") == "ready" and not p.get("targetDrifted")
    ]
    head_drifted_reconcilable = [
        p for p in ready_proposals
        if p.get("headDrifted")
    ]
    drifted_proposals = [
        p for p in proposals
        if p.get("status") == "ready" and p.get("targetDrifted")
    ]

    return {
        "revision": doctor.get("revision", ""),
        "doctor_counts": doctor.get("counts", {}),
        "doctor_issue_breakdown": dict(issue_counts),
        "proposals": {
            "active_ready": len(ready_proposals),
            "head_drifted_reconcilable_ready": len(head_drifted_reconcilable),
            "drifted_stale_ready": len(drifted_proposals),
        },
        "memory_index_health": idx_report,
        "domain_file_counts": dict(domain_counter),
        "recommended_routing": {
            "mode_a_operations_files": sorted(set(mode_a_candidates)),
            "mode_a_archive_split_files": sorted(set(mode_a_archive_split_candidates)),
            "mode_b_index_or_restructure_files": sorted(set(mode_b_candidates)),
        },
        "files": file_summaries,
    }


def run_selftest() -> int:
    sample_mem = (
        "# Memory\n\n## Index\n\n"
        "- [[notes/demo-service]] — Demo architecture and boundaries [project: demo-svc]\n"
        "- [[notes/archive-demo-p1]]\n"
        "- [[notes/bare-topic]]\n\n"
        "## Working preferences\n\n"
        "- Prefer concise technical summaries. [source: agent://host/agy/s1; added: 2026-11-01; kind: state; status: verified]\n"
    )
    long_fact = "A" * 650
    sample_files = {
        "MEMORY.md": sample_mem,
        "notes/demo-service.md": f"# demo\n\n- {long_fact} [source: agent://host/agy/s2; added: 2026-11-02]\n",
        "notes/demo-svc-archive.md": "# bad archive\n\n- old state [source: agent://host/agy/s0; added: 2026-10-01]\n",
        "notes/archive-demo-p1.md": "# archive\n\n- 2026-10-01: v1.0 [source: agent://host/agy/s0; added: 2026-10-01; kind: event]\n",
        "notes/todo.md": "# Todo\n\n- Finish migration [source: agent://host/agy/s3; added: 2026-11-05; kind: state]\n",
    }
    sample_entries = [
        {
            "id": "e1",
            "filePath": "MEMORY.md",
            "heading": "Working preferences",
            "factText": "Prefer concise technical summaries.",
            "metadata": [{"key": "kind", "value": "state"}, {"key": "status", "value": "verified"}],
        },
        {
            "id": "e2",
            "filePath": "notes/demo-service.md",
            "heading": "",
            "factText": long_fact,
            "metadata": [{"key": "added", "value": "2026-11-02"}],
        },
        {
            "id": "e3",
            "filePath": "notes/demo-svc-archive.md",
            "heading": "",
            "factText": "old state",
            "metadata": [{"key": "added", "value": "2026-10-01"}],
        },
        {
            "id": "e4",
            "filePath": "notes/archive-demo-p1.md",
            "heading": "",
            "factText": "2026-10-01: v1.0",
            "metadata": [{"key": "added", "value": "2026-10-01"}, {"key": "kind", "value": "event"}],
        },
        {
            "id": "e5",
            "filePath": "notes/todo.md",
            "heading": "",
            "factText": "Finish migration",
            "metadata": [{"key": "added", "value": "2026-11-05"}, {"key": "kind", "value": "state"}],
        },
    ]
    event_lines = [
        {
            "id": f"ev-{i}",
            "filePath": "notes/demo-service.md",
            "heading": "",
            "factText": f"2026-11-0{i}: milestone {i}",
            "metadata": [{"key": "added", "value": f"2026-11-0{i}"}, {"key": "kind", "value": "event"}],
        }
        for i in range(1, 9)
    ]
    rep = analyze_snapshot(
        sample_mem,
        sample_files,
        sample_entries + event_lines,
        {"revision": "rev-test", "counts": {"error": 0, "warning": 1, "info": 0, "total": 1}, "issues": [{"code": "TOPIC_BLOAT"}]},
        [
            {"status": "ready", "headDrifted": True, "targetDrifted": False},
            {"status": "ready", "headDrifted": True, "targetDrifted": True},
        ],
    )
    anom_codes = {a["code"] for a in rep["memory_index_health"]["anomalies"]}
    assert "COLD_ARCHIVE_HOT_LEAK" in anom_codes, f"Expected COLD_ARCHIVE_HOT_LEAK, got {anom_codes}"
    assert "BARE_INDEX_LINK" in anom_codes, f"Expected BARE_INDEX_LINK, got {anom_codes}"
    by_path = {f["path"]: f for f in rep["files"]}
    assert by_path["notes/demo-service.md"]["domain"] == "D1_software_engineering_project"
    assert by_path["notes/demo-service.md"]["oversized_gt_600B"] == 1
    assert by_path["notes/demo-service.md"]["needs_cold_archive_split"] is True
    assert "notes/demo-service.md" in rep["recommended_routing"]["mode_a_operations_files"]
    assert "notes/demo-service.md" in rep["recommended_routing"]["mode_a_archive_split_files"]
    assert "notes/demo-service.md" not in rep["recommended_routing"]["mode_b_index_or_restructure_files"]
    assert "notes/demo-svc-archive.md" in rep["recommended_routing"]["mode_b_index_or_restructure_files"]
    assert by_path["notes/archive-demo-p1.md"]["domain"] == "COLD_archive_volume"
    assert by_path["notes/todo.md"]["domain"] == "D5_rolling_log_or_prospective_todo"
    assert any("HOT_PREFIX_ARCHIVE_RISK" in w for w in by_path["notes/demo-svc-archive.md"]["warnings"])
    assert rep["proposals"]["active_ready"] == 1
    assert rep["proposals"]["head_drifted_reconcilable_ready"] == 1
    assert rep["proposals"]["drifted_stale_ready"] == 1
    pos_a, cond_a, bt_a = extract_entry_code_paths([
        {
            "factText": "Check `.github/workflows/build.yml` and `./internal/app/session.go` on `darwin/arm64`",
            "metadata": [{"key": "anchors", "value": ".github/workflows/build.yml, ./cmd/memctl/main.go#main, !internal/compat/legacy.go#Shim"}],
        }
    ])
    assert ".github/workflows/build.yml" in pos_a and "cmd/memctl/main.go" in pos_a, pos_a
    assert "internal/compat/legacy.go" in cond_a and "internal/compat/legacy.go" not in pos_a, (pos_a, cond_a)
    assert "internal/app/session.go" in bt_a, bt_a
    print(json.dumps({"selftest": "PASSED", "assertions": 17}, ensure_ascii=False))
    return 0


def main() -> int:
    ap = argparse.ArgumentParser(description="Read-only memctl curation radar and software iteration harvester")
    ap.add_argument("--memctl", default="", help="Path to memctl binary")
    ap.add_argument("--project", default="", help="Filter analysis to a specific project name")
    ap.add_argument("--workspace", default="", help="Optional software project Git workspace path for iteration diff harvesting")
    ap.add_argument("--since", default="", help="Optional YYYY-MM-DD floor for git log harvesting")
    ap.add_argument("--max-commits", type=int, default=150, help="Maximum git commits to scan in workspace")
    ap.add_argument("--json", action="store_true", help="Emit full JSON report")
    ap.add_argument("--selftest", action="store_true", help="Run deterministic unit selftest")
    args = ap.parse_args()

    if args.selftest:
        return run_selftest()

    memctl_bin = resolve_memctl_bin(args.memctl)

    doctor = json.loads(run_cmd([memctl_bin, "doctor", "--json"]))
    proposals_doc = json.loads(run_cmd([memctl_bin, "dream", "--list", "--limit", "100", "--json"]))

    entries = []
    offset = 0
    while True:
        page = json.loads(run_cmd([memctl_bin, "entries", "--limit", "200", "--offset", str(offset), "--raw", "--json"]))
        batch = page.get("items") or []
        entries.extend(batch)
        if len(entries) >= page.get("total", len(entries)) or not batch:
            break
        offset += len(batch)

    mem_doc = json.loads(run_cmd([memctl_bin, "read", "MEMORY.md", "--raw", "--json"]))
    queue = sorted(
        {"MEMORY.md"}
        | {e["filePath"] for e in entries if e.get("filePath")}
        | {r["path"] for r in (mem_doc.get("relatedFiles") or []) if r.get("path")}
    )
    seen = set()
    files_raw: dict[str, str] = {}
    while queue:
        fp = queue.pop(0)
        if fp in seen:
            continue
        seen.add(fp)
        try:
            fd = json.loads(run_cmd([memctl_bin, "read", fp, "--raw", "--json"]))
        except Exception:
            continue
        files_raw[fp] = fd.get("rawContent", "")
        for r in fd.get("relatedFiles") or []:
            rp = r.get("path")
            if rp and rp not in seen:
                queue.append(rp)

    proj_filter = args.project.strip() or None
    if not proj_filter and args.workspace:
        proj_filter = Path(args.workspace).resolve().name

    doctor_ws = None
    if args.workspace:
        doctor_ws = json.loads(run_cmd([memctl_bin, "doctor", "--workspace", args.workspace, "--json"]))
        existing_keys = {
            (i.get("code"), i.get("filePath"), i.get("lineNumber"), i.get("message"))
            for i in (doctor.get("issues") or [])
        }
        merged_issues = list(doctor.get("issues") or [])
        for iss in doctor_ws.get("issues") or []:
            k = (iss.get("code"), iss.get("filePath"), iss.get("lineNumber"), iss.get("message"))
            if k not in existing_keys:
                existing_keys.add(k)
                merged_issues.append(iss)
        doctor["issues"] = merged_issues

    report = analyze_snapshot(
        memory_md_raw=files_raw.get("MEMORY.md", ""),
        files_raw=files_raw,
        entries=entries,
        doctor=doctor,
        proposals=proposals_doc.get("proposals") or [],
        project_filter=proj_filter,
    )

    if args.workspace and doctor_ws is not None:
        shown_paths = {f["path"] for f in report["files"] if f["path"] != "MEMORY.md"}
        proj_entries = [e for e in entries if e.get("filePath") in shown_paths]
        report["workspace_iteration_harvest"] = harvest_workspace_changes(
            workspace_dir=args.workspace,
            project_entries=proj_entries,
            doctor_ws=doctor_ws,
            since_override=args.since.strip() or None,
            max_commits=args.max_commits,
        )

    if args.json:
        print(json.dumps(report, ensure_ascii=False, indent=2))
        return 0

    idx = report["memory_index_health"]
    print(f"=== memctl Curation Radar (revision={report['revision']}) ===")
    print(
        f"MEMORY.md: {idx['total_lines']} lines (target <=65, cap 200) | {idx['total_bytes']} B (cap 25600 B) | "
        f"index={idx['index_entries']} | preferences={idx['preference_entries']} | anomalies={len(idx['anomalies'])}"
    )
    for a in idx["anomalies"]:
        print(f"  [INDEX_ANOMALY] L{a['line']} {a['code']}: {a['detail']}")

    print(f"Doctor counts: {report['doctor_counts']} | breakdown={report['doctor_issue_breakdown']}")
    print(f"Domain distribution: {report['domain_file_counts']}")
    print(f"Mode A (operations[] condense/archive/fix) candidates ({len(report['recommended_routing']['mode_a_operations_files'])}): "
          f"{report['recommended_routing']['mode_a_operations_files'][:12]}")
    print(f"  └─ incl. archive_entries split candidates ({len(report['recommended_routing']['mode_a_archive_split_files'])}): "
          f"{report['recommended_routing']['mode_a_archive_split_files'][:12]}")
    print(f"Mode B (files[] index/full-file restructure) candidates ({len(report['recommended_routing']['mode_b_index_or_restructure_files'])}): "
          f"{report['recommended_routing']['mode_b_index_or_restructure_files'][:12]}")

    bloated = [
        f for f in report["files"]
        if (
            (f["bytes"] > 40960 or f["lines"] > 350 or bool(f["warnings"]))
            if is_archive_note_path(f["path"])
            else (f["bytes"] > 12288 or f["oversized_gt_600B"] > 0 or f["needs_state_condensation"] or bool(f["warnings"]))
        )
    ]
    bloated.sort(key=lambda x: x["bytes"], reverse=True)
    if bloated:
        print("\nTop files needing attention:")
        for f in bloated[:15]:
            print(
                f"  - {f['path']} [{f['domain']}]: {f['bytes']} B, {f['lines']} L, "
                f"entries={f['entries']} (events={f['events']}, >600B={f['oversized_gt_600B']}, p95={f['p95_fact_bytes']}B)"
                + (f" WARN={f['warnings']}" if f["warnings"] else "")
            )

    if "workspace_iteration_harvest" in report:
        wh = report["workspace_iteration_harvest"]
        print(f"\n=== Workspace Iteration Harvest ({wh.get('project_name')} since {wh.get('since_window')}) ===")
        print(f"Recent tags: {wh.get('recent_tags')}")
        print(f"Referenced code paths: {wh.get('referenced_code_paths_count')} | Missing on HEAD: {wh.get('missing_code_paths_on_HEAD')} | Resolved !anchors on HEAD: {wh.get('resolved_condition_paths_on_HEAD')}")
        print(f"Doctor STALE_CODE_ANCHOR count: {len(wh.get('doctor_stale_code_anchors') or [])} | RESOLVED_CONDITION_ANCHOR count: {len(wh.get('doctor_resolved_condition_anchors') or [])}")
        hc = wh.get("harvest_channels") or {}
        for k, items in hc.items():
            print(f"  {k}: {len(items)} commit(s)")
            for it in items[:5]:
                print(f"    * {it['sha']} ({it['date']}) {it['subject']}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
