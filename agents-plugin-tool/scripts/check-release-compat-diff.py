#!/usr/bin/env python3
"""Check git diffs for cross-version compatibility surface changes vs a release tag.

Compares ``<base>..<head>`` (default base: latest ``v*`` tag on ``main``) and
flags changes touching:
  - SQLite DDL / schema version constants (``sqlite-ddl``)
  - MCP tool/arg schemas and golden baselines (``mcp-schema``)
  - ``/mcp`` hello / protocol version surfaces (``mcp-hello-protocol``)
  - Durable store / tracker / wire schemas (``store-wire-schema``)
  - ``*config-manifest.json`` files (``config-manifest``)

Each detected compatibility-surface touch is classified as:
  - ``reviewed``: every compatibility-touching commit in ``<base>..<head>``
    records an explicit T0-T4 compatibility-tier assessment in its commit
    message or a linked ticket's ``## Decisions`` section.
  - ``unreviewed``: one or more compatibility-touching commits lack an
    explicit T0-T4 tier assessment (listed in ``unreviewed_commits``).

By default this script runs in advisory report mode (always exits 0). Pass
``--fail-on-unreviewed`` or ``--fail-on-hit`` for release-gate/sweep checks.
When ``.git`` metadata is unavailable (e.g. partial remote syncs), prints a
SKIP notice and exits 0 cleanly.
"""

import argparse
from dataclasses import dataclass, field
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from typing import Dict, List, Optional, Sequence, Set, Tuple


DEFAULT_REPO_ROOT = Path(__file__).resolve().parents[2]
TICKET_STATUS_DIRS = ("idea", "todo", "ready", ".done", ".dropped")

MCP_SCHEMA_EXACT = {
    "agents-plugin-tool/internal/mcp/tools_generated.go",
    "agents-plugin-tool/internal/mcp/testdata/tools_golden.json",
    "agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json",
}
MCP_TOOLSOT_RE = re.compile(r"^agents-plugin-tool/internal/mcp/toolsot/[^/]+\.d\.ts$")

MCP_HELLO_PROTOCOL_PATHS = {
    "agents-plugin-tool/internal/wsdashboard/proxy.go",
    "agents-plugin-tool/internal/wsdashboard/minor_floor.go",
    "agents-plugin-wsflow/bin/ws-mcp-launcher.py",
}

STORE_WIRE_PREFIXES = (
    "agents-plugin-tool/internal/wstracker/",
    "agents-plugin-tool/internal/wsmeta/",
    "agents-plugin-tool/internal/wscred/",
    "agents-plugin-tool/internal/wshttpauth/",
    "agents-plugin-tool/internal/wssecret/",
    "agents-plugin-tool/internal/wswhiteboard/",
)
STORE_WIRE_FILE_RE = re.compile(
    r"^agents-plugin-tool/internal/(?:wsagent/record[^/]*|wsconfig/tier_routing[^/]*)\.go$"
)

SQLITE_DDL_RE = re.compile(
    r"\b(?:"
    r"CREATE\s+(?:TEMP(?:ORARY)?\s+)?(?:VIRTUAL\s+)?TABLE|"
    r"ALTER\s+TABLE|"
    r"DROP\s+TABLE|"
    r"CREATE\s+(?:UNIQUE\s+)?INDEX|"
    r"PRAGMA\s+user_version"
    r")\b",
    re.IGNORECASE,
)

VERSION_CONST_RE = re.compile(
    r"\b(?:schema_?version|user_?version|SchemaVersion|EnvelopeVersion|ProtocolVersion|SummaryFormat|summaryFormat)\b"
)

WIRE_STRUCT_LINE_RE = re.compile(
    r"(?:`(?:json|db|yaml):\"|\btype\s+[A-Z]\w*\s+struct\b|\bstruct\s*\{)"
)

COMMENT_LINE_RE = re.compile(r"^\s*(?://|--|/\*|\*)")

# Explicit compatibility-tier parsing (case-sensitive uppercase T0-T4).
TIER_RANGE_RE = re.compile(r"\bT[0-4]\s*[–—-]\s*T[0-4]\b")
TIER_TOKEN_RE = re.compile(r"(?<![A-Za-z0-9_])(T[0-4])(?![A-Za-z0-9_])")
TIER_EXPLICIT_LABEL_RE = re.compile(
    r"^\s*(?:[-*]\s+)?\**(T[0-4])\**\s*(?:[:—–-]\s+\S|\((?:additive|transparent|degraded|recoverable|boundary|unreadable))",
    re.IGNORECASE,
)
TIER_CONTEXT_RE = re.compile(
    r"\b(?:"
    r"compat(?:ibility|ible)?|"
    r"tier|"
    r"transparent|"
    r"display[- ]degraded|degraded|"
    r"recoverable|overwrite|"
    r"boundary|"
    r"unreadable|"
    r"patch[- ]?(?:safe|allowed|shipped)|"
    r"minor\s+bump|"
    r"old(?:er)?\s+(?:binar(?:y|ies)|reader|writer|client|daemon|version|plugin)|"
    r"backward[s]?|"
    r"forward[- ](?:safe|readable|compatible|tolerant)|"
    r"additive|"
    r"downgrade|"
    r"reopen|"
    r"exempt|"
    r"grade|"
    r"release[- ]compatibility"
    r")\b",
    re.IGNORECASE,
)
TICKET_STEM_RE = re.compile(r"(?<![a-z0-9-])(2\d{5}-[a-z0-9]+(?:-[a-z0-9]+)*)(?![a-z0-9-])")
DECISIONS_HEADING_RE = re.compile(r"^##\s+Decisions\s*$", re.IGNORECASE)
ANY_H2_RE = re.compile(r"^##\s+")

MAX_SAMPLE_LINES = 5


@dataclass
class CommitInfo:
    short_hash: str
    full_hash: str
    subject: str
    body: str

    @property
    def full_message(self) -> str:
        return f"{self.subject}\n{self.body}" if self.body else self.subject


@dataclass
class CommitPatchInfo:
    commit: CommitInfo
    categories: Set[str]


@dataclass
class Finding:
    path: str
    category: str
    matched_lines: List[str] = field(default_factory=list)
    status: str = "unreviewed"
    tiers: List[str] = field(default_factory=list)
    evidence: List[dict] = field(default_factory=list)
    unreviewed_commits: List[str] = field(default_factory=list)

    def to_dict(self) -> dict:
        return {
            "path": self.path,
            "category": self.category,
            "status": self.status,
            "tiers": self.tiers,
            "evidence": self.evidence,
            "unreviewed_commits": self.unreviewed_commits,
            "matched_lines": self.matched_lines,
        }


def git_env() -> Dict[str, str]:
    env = dict(os.environ)
    env["GIT_PAGER"] = "cat"
    return env


def run_git(repo: Path, args: Sequence[str]) -> subprocess.CompletedProcess:
    return subprocess.run(
        ["git", *args],
        cwd=str(repo),
        env=git_env(),
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        check=False,
    )


def is_git_repo(repo: Path) -> Tuple[bool, str]:
    try:
        proc = run_git(repo, ["rev-parse", "--git-dir"])
    except FileNotFoundError as exc:
        return False, f"git executable not found ({exc})"
    if proc.returncode != 0:
        detail = (proc.stderr or proc.stdout).strip() or "not a git repository"
        return False, detail
    return True, ""


def resolve_default_base(repo: Path) -> Tuple[Optional[str], str]:
    candidates = (
        ["describe", "--tags", "--abbrev=0", "--match", "v*", "main"],
        ["describe", "--tags", "--abbrev=0", "--match", "v*", "origin/main"],
        ["describe", "--tags", "--abbrev=0", "--match", "v*", "HEAD"],
    )
    last_err = "no v* release tag found"
    for cmd in candidates:
        proc = run_git(repo, cmd)
        if proc.returncode == 0 and proc.stdout.strip():
            return proc.stdout.strip(), ""
        err = (proc.stderr or proc.stdout).strip()
        if err:
            last_err = err
    return None, last_err


def verify_ref(repo: Path, ref: str) -> bool:
    proc = run_git(repo, ["rev-parse", "--verify", f"{ref}^{{commit}}"])
    return proc.returncode == 0


def parse_diff_changed_lines(diff_text: str) -> Dict[str, List[str]]:
    """Return mapping of repo-relative POSIX path -> changed +/- lines (with prefix)."""
    changes: Dict[str, List[str]] = {}
    current_path: Optional[str] = None
    for line in diff_text.splitlines():
        if line.startswith("diff --git "):
            current_path = None
            continue
        if line.startswith("+++ "):
            target = line[4:].strip()
            if target == "/dev/null":
                continue
            if target.startswith("b/"):
                target = target[2:]
            current_path = target.replace("\\", "/")
            changes.setdefault(current_path, [])
            continue
        if line.startswith("--- "):
            target = line[4:].strip()
            if target == "/dev/null":
                continue
            if target.startswith("a/"):
                target = target[2:]
            if current_path is None:
                current_path = target.replace("\\", "/")
                changes.setdefault(current_path, [])
            continue
        if line.startswith("@@"):
            continue
        if current_path is not None and (line.startswith("+") or line.startswith("-")):
            changes.setdefault(current_path, []).append(line)
    return changes


def is_test_go_file(path: str) -> bool:
    return path.endswith("_test.go")


def is_store_wire_file(path: str) -> bool:
    if is_test_go_file(path) or not path.endswith(".go"):
        return False
    if any(path.startswith(prefix) for prefix in STORE_WIRE_PREFIXES):
        return True
    return bool(STORE_WIRE_FILE_RE.match(path))


def is_config_manifest(path: str) -> bool:
    return Path(path).name.endswith("config-manifest.json")


def is_mcp_schema_file(path: str) -> bool:
    return path in MCP_SCHEMA_EXACT or bool(MCP_TOOLSOT_RE.match(path))


def is_mcp_hello_protocol_file(path: str) -> bool:
    return path in MCP_HELLO_PROTOCOL_PATHS


def _append_sample(bucket: List[str], line: str) -> None:
    if len(bucket) < MAX_SAMPLE_LINES:
        bucket.append(line.strip() if len(line) <= 200 else line[:197] + "...")


def classify_file_changes(path: str, changed_lines: Sequence[str]) -> Dict[str, List[str]]:
    """Return mapping of compatibility category -> sample matched lines for one file."""
    hits: Dict[str, List[str]] = {}

    if is_config_manifest(path):
        hits["config-manifest"] = [line[:200] for line in changed_lines[:MAX_SAMPLE_LINES]]

    if is_mcp_schema_file(path):
        hits["mcp-schema"] = [line[:200] for line in changed_lines[:MAX_SAMPLE_LINES]]

    if is_mcp_hello_protocol_file(path):
        hits["mcp-hello-protocol"] = [line[:200] for line in changed_lines[:MAX_SAMPLE_LINES]]

    is_code_for_ddl = (path.endswith(".go") and not is_test_go_file(path)) or path.endswith(".sql")
    is_version_scanned = (
        (path.endswith(".go") and not is_test_go_file(path))
        or path.endswith((".sql", ".py", ".json"))
    )
    store_wire = is_store_wire_file(path)

    for raw_line in changed_lines:
        body = raw_line[1:] if raw_line.startswith(("+", "-")) else raw_line
        if COMMENT_LINE_RE.match(body):
            continue
        if is_code_for_ddl and SQLITE_DDL_RE.search(body):
            _append_sample(hits.setdefault("sqlite-ddl", []), raw_line)
        if is_version_scanned and VERSION_CONST_RE.search(body):
            category = "sqlite-ddl" if is_code_for_ddl and "user_version" in body.lower() else "store-wire-schema"
            _append_sample(hits.setdefault(category, []), raw_line)
        elif store_wire and WIRE_STRUCT_LINE_RE.search(body):
            _append_sample(hits.setdefault("store-wire-schema", []), raw_line)

    return hits


def extract_decisions_section(markdown: str) -> str:
    lines = markdown.splitlines()
    in_section = False
    collected: List[str] = []
    for line in lines:
        if not in_section:
            if DECISIONS_HEADING_RE.match(line):
                in_section = True
            continue
        if ANY_H2_RE.match(line):
            break
        collected.append(line)
    return "\n".join(collected)


def find_tier_assessments(text: str) -> List[Tuple[List[str], str]]:
    """Return list of (tiers, snippet) for explicit T0-T4 compatibility assessments."""
    found: List[Tuple[List[str], str]] = []
    paragraphs: List[List[str]] = []
    current: List[str] = []
    for line in text.splitlines():
        if line.strip():
            current.append(line)
        elif current:
            paragraphs.append(current)
            current = []
    if current:
        paragraphs.append(current)

    for para in paragraphs:
        para_has_context = bool(TIER_CONTEXT_RE.search("\n".join(para)))
        for line in para:
            cleaned = TIER_RANGE_RE.sub(" ", line)
            tokens = TIER_TOKEN_RE.findall(cleaned)
            if not tokens:
                continue
            has_context = para_has_context or bool(TIER_CONTEXT_RE.search(cleaned))
            has_label = bool(TIER_EXPLICIT_LABEL_RE.match(cleaned))
            if has_context or has_label:
                unique_tiers = sorted(set(tokens))
                snippet = line.strip()
                if len(snippet) > 160:
                    snippet = snippet[:157] + "..."
                found.append((unique_tiers, snippet))
    return found


def extract_ticket_stems(text: str) -> List[str]:
    seen: Set[str] = set()
    stems: List[str] = []
    for match in TICKET_STEM_RE.finditer(text):
        stem = match.group(1)
        if stem not in seen:
            seen.add(stem)
            stems.append(stem)
    return stems


def locate_ticket(repo: Path, stem: str) -> Optional[Path]:
    tickets_root = repo / "ai-docs" / "tickets"
    for status in TICKET_STATUS_DIRS:
        candidate = tickets_root / status / f"{stem}.md"
        if candidate.is_file():
            return candidate
    return None


def commits_touching_path(repo: Path, git_range: str, rel_path: str) -> List[CommitInfo]:
    proc = run_git(
        repo,
        ["log", "--format=%x1e%h%x00%H%x00%s%x00%b", git_range, "--", rel_path],
    )
    if proc.returncode != 0:
        return []
    commits: List[CommitInfo] = []
    for record in proc.stdout.split("\x1e"):
        if not record.strip():
            continue
        parts = record.split("\x00", 3)
        if len(parts) < 4:
            continue
        commits.append(
            CommitInfo(
                short_hash=parts[0].strip(),
                full_hash=parts[1].strip(),
                subject=parts[2].strip(),
                body=parts[3].strip(),
            )
        )
    return commits


def commit_patches_touching_path(repo: Path, git_range: str, rel_path: str) -> List[CommitPatchInfo]:
    proc = run_git(
        repo,
        [
            "log",
            "--no-merges",
            "-p",
            "-U0",
            "--no-color",
            "--no-ext-diff",
            "--no-renames",
            "--format=%x1e%h%x00%H%x00%s%x00%b%x00",
            git_range,
            "--",
            rel_path,
        ],
    )
    if proc.returncode != 0:
        return []
    entries: List[CommitPatchInfo] = []
    for record in proc.stdout.split("\x1e"):
        if not record.strip():
            continue
        parts = record.split("\x00", 4)
        if len(parts) < 5:
            continue
        commit = CommitInfo(
            short_hash=parts[0].strip(),
            full_hash=parts[1].strip(),
            subject=parts[2].strip(),
            body=parts[3].strip(),
        )
        changed = parse_diff_changed_lines(parts[4])
        lines = changed.get(rel_path, [])
        cats = set(classify_file_changes(rel_path, lines).keys()) if lines else set()
        entries.append(CommitPatchInfo(commit=commit, categories=cats))
    return entries


def _commit_tier_evidence(
    repo: Path,
    commit: CommitInfo,
    ticket_cache: Dict[str, Optional[List[Tuple[List[str], str]]]],
) -> List[dict]:
    found: List[dict] = []
    msg_hits = find_tier_assessments(commit.full_message)
    if msg_hits:
        hit_tiers = sorted({t for ts, _ in msg_hits for t in ts})
        found.append({
            "source": "commit",
            "ref": commit.short_hash,
            "tiers": hit_tiers,
            "snippet": msg_hits[0][1],
        })

    for stem in extract_ticket_stems(commit.full_message):
        if stem not in ticket_cache:
            tpath = locate_ticket(repo, stem)
            if tpath is None:
                ticket_cache[stem] = None
            else:
                decisions = extract_decisions_section(
                    tpath.read_text(encoding="utf-8", errors="replace")
                )
                hits = find_tier_assessments(decisions)
                ticket_cache[stem] = hits if hits else None
        ticket_hits = ticket_cache[stem]
        if ticket_hits:
            hit_tiers = sorted({t for ts, _ in ticket_hits for t in ts})
            found.append({
                "source": "ticket",
                "ref": f"{stem}##Decisions",
                "tiers": hit_tiers,
                "snippet": ticket_hits[0][1],
            })
    return found


def classify_review_status(
    repo: Path,
    git_range: str,
    rel_path: str,
    category: str,
    patch_cache: Dict[str, List[CommitPatchInfo]],
    commit_cache: Dict[str, List[CommitInfo]],
    ticket_cache: Dict[str, Optional[List[Tuple[List[str], str]]]],
) -> Tuple[str, List[str], List[dict], List[str]]:
    if rel_path not in patch_cache:
        patch_cache[rel_path] = commit_patches_touching_path(repo, git_range, rel_path)
    matching_commits = [
        entry.commit for entry in patch_cache[rel_path] if category in entry.categories
    ]

    if not matching_commits:
        # Fallback for evil merges where no non-merge commit matched the category directly.
        if rel_path not in commit_cache:
            commit_cache[rel_path] = commits_touching_path(repo, git_range, rel_path)
        matching_commits = commit_cache[rel_path]

    if not matching_commits:
        return "unreviewed", [], [], []

    tiers_seen: Set[str] = set()
    evidence: List[dict] = []
    seen_evidence_keys: Set[Tuple[str, str]] = set()
    unreviewed_commits: List[str] = []

    for commit in matching_commits:
        commit_ev = _commit_tier_evidence(repo, commit, ticket_cache)
        if not commit_ev:
            unreviewed_commits.append(commit.short_hash)
            continue
        for item in commit_ev:
            key = (item["source"], item["ref"])
            if key not in seen_evidence_keys:
                seen_evidence_keys.add(key)
                tiers_seen.update(item["tiers"])
                evidence.append(item)

    if unreviewed_commits:
        return "unreviewed", sorted(tiers_seen), evidence, unreviewed_commits
    return "reviewed", sorted(tiers_seen), evidence, []


def inspect_range(repo: Path, base: str, head: str) -> List[Finding]:
    git_range = f"{base}..{head}"
    proc = run_git(repo, ["diff", "-U0", "--no-color", "--no-ext-diff", "--no-renames", git_range])
    if proc.returncode != 0:
        detail = (proc.stderr or proc.stdout).strip() or f"exit {proc.returncode}"
        raise RuntimeError(f"git diff {git_range!r} failed: {detail}")

    changed_lines_by_file = parse_diff_changed_lines(proc.stdout)
    findings: List[Finding] = []
    patch_cache: Dict[str, List[CommitPatchInfo]] = {}
    commit_cache: Dict[str, List[CommitInfo]] = {}
    ticket_cache: Dict[str, Optional[List[Tuple[List[str], str]]]] = {}

    for path in sorted(changed_lines_by_file):
        cat_hits = classify_file_changes(path, changed_lines_by_file[path])
        if not cat_hits:
            continue
        for category in sorted(cat_hits):
            status, tiers, evidence, unreviewed_commits = classify_review_status(
                repo, git_range, path, category, patch_cache, commit_cache, ticket_cache
            )
            findings.append(
                Finding(
                    path=path,
                    category=category,
                    matched_lines=cat_hits[category],
                    status=status,
                    tiers=tiers,
                    evidence=evidence,
                    unreviewed_commits=unreviewed_commits,
                )
            )
    return findings


def format_report(base: str, head: str, findings: Sequence[Finding]) -> str:
    reviewed = [f for f in findings if f.status == "reviewed"]
    unreviewed = [f for f in findings if f.status == "unreviewed"]
    lines = [
        f"release-compat-diff: base={base} head={head} total={len(findings)} "
        f"reviewed={len(reviewed)} unreviewed={len(unreviewed)}"
    ]
    if not findings:
        lines.append("No compatibility-surface changes detected.")
        return "\n".join(lines)

    for label, group in (("UNREVIEWED", unreviewed), ("REVIEWED", reviewed)):
        if not group:
            continue
        lines.append(f"\n[{label}] ({len(group)})")
        for item in group:
            tier_text = ",".join(item.tiers) if item.tiers else "none"
            ev_parts: List[str] = [f"{e['source']}:{e['ref']}" for e in item.evidence]
            if item.unreviewed_commits:
                ev_parts.append(f"unreviewed_commits={','.join(item.unreviewed_commits)}")
            ev_text = "; ".join(ev_parts) or "missing T0-T4 assessment"
            lines.append(f"  - [{item.category}] {item.path} (tiers={tier_text}; {ev_text})")
            for sample in item.matched_lines[:2]:
                lines.append(f"      {sample}")
    return "\n".join(lines)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Advisory/gated release-compatibility diff guard against a v* release tag.",
    )
    parser.add_argument(
        "--repo",
        default=str(DEFAULT_REPO_ROOT),
        help="Repository root directory (default: derived from script path).",
    )
    parser.add_argument(
        "--base",
        default=None,
        help="Base git ref (default: latest 'v*' tag on main).",
    )
    parser.add_argument(
        "--head",
        default="HEAD",
        help="Head git ref (default: HEAD).",
    )
    parser.add_argument(
        "--json",
        action="store_true",
        help="Emit machine-readable JSON output.",
    )
    parser.add_argument(
        "--fail-on-unreviewed",
        action="store_true",
        help="Exit 1 if any detected compatibility-surface touch is unreviewed.",
    )
    parser.add_argument(
        "--fail-on-hit",
        action="store_true",
        help="Exit 1 if any compatibility-surface touch is detected (reviewed or unreviewed).",
    )
    return parser


def emit_skip(reason: str, as_json: bool) -> int:
    print(f"SKIP: {reason}", file=sys.stderr)
    if as_json:
        print(json.dumps({
            "skipped": True,
            "reason": reason,
            "summary": {"total": 0, "reviewed": 0, "unreviewed": 0},
            "findings": [],
        }, indent=2))
    return 0


def main(argv: Optional[Sequence[str]] = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    repo = Path(args.repo).resolve()

    if not repo.is_dir():
        print(f"error: repository directory does not exist: {repo}", file=sys.stderr)
        return 2

    ok, reason = is_git_repo(repo)
    if not ok:
        return emit_skip(f"git metadata unavailable in {repo}: {reason}", args.json)

    if args.base is not None:
        base = args.base
        if not verify_ref(repo, base):
            print(f"error: base ref not found: {base}", file=sys.stderr)
            return 2
    else:
        resolved_base, base_reason = resolve_default_base(repo)
        if resolved_base is None:
            return emit_skip(f"unable to resolve default v* release tag: {base_reason}", args.json)
        base = resolved_base

    if not verify_ref(repo, args.head):
        print(f"error: head ref not found: {args.head}", file=sys.stderr)
        return 2

    try:
        findings = inspect_range(repo, base, args.head)
    except RuntimeError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1

    reviewed_count = sum(1 for f in findings if f.status == "reviewed")
    unreviewed_count = len(findings) - reviewed_count

    if args.json:
        print(json.dumps({
            "skipped": False,
            "base": base,
            "head": args.head,
            "summary": {
                "total": len(findings),
                "reviewed": reviewed_count,
                "unreviewed": unreviewed_count,
            },
            "findings": [f.to_dict() for f in findings],
        }, indent=2))
    else:
        print(format_report(base, args.head, findings))

    if args.fail_on_hit and findings:
        return 1
    if args.fail_on_unreviewed and unreviewed_count > 0:
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
