#!/usr/bin/env python3
"""Resolve develop-direct canary build versions and advisory review-watermark status."""

from __future__ import annotations

import argparse
import json
import re
import subprocess
import sys
from dataclasses import dataclass, replace
from pathlib import Path
from typing import Iterable, Optional

CORE_RE = re.compile(r"^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$")
LEDGER_LINE_RE = re.compile(
    r"^([0-9a-f]{7,40})\.\.([0-9a-f]{7,40}): (pass|concern|block|routed|bootstrap|claimed)(?: -> (\S+))?\s*$"
)
CLEARING_VERDICTS = frozenset({"pass", "concern", "bootstrap"})
FIX_WITNESS_PREFIX = "fix:"
FULL_LOWER_SHA_RE = re.compile(r"[0-9a-f]{40}")


@dataclass(frozen=True)
class LedgerEntry:
    base: str
    head: str
    verdict: str
    ref: str = ""


@dataclass(frozen=True)
class LedgerState:
    effective_frontier: Optional[LedgerEntry] = None
    found: bool = False
    claimed_head: str = ""
    open_claims: tuple[LedgerEntry, ...] = ()
    pending_fix_heads: tuple[str, ...] = ()
    error: Optional[str] = None


def parse_core_version(version: str) -> tuple[int, int, int]:
    match = CORE_RE.fullmatch(version.strip())
    if not match:
        raise ValueError(f"invalid plugin_version {version!r}; expected X.Y.Z")
    return tuple(int(part) for part in match.groups())  # type: ignore[return-value]


def read_runtime_core(repo: Path) -> str:
    runtime_path = repo / "agents-plugin-wsflow" / "runtime.json"
    data = json.loads(runtime_path.read_text(encoding="utf-8"))
    plugin_version = str(data.get("plugin_version", "")).strip()
    release_tag = str(data.get("release_tag", "")).strip()
    parse_core_version(plugin_version)
    if release_tag != f"v{plugin_version}":
        raise ValueError(
            f"agents-plugin-wsflow/runtime.json release_tag {release_tag!r} != v{plugin_version}"
        )
    return plugin_version


def next_patch_core(core: str) -> str:
    major, minor, patch = parse_core_version(core)
    return f"{major}.{minor}.{patch + 1}"


def parse_claimed_canary_counters(tag_names: Iterable[str], core: str) -> set[int]:
    pattern = re.compile(rf"^v{re.escape(core)}-canary\.(0|[1-9][0-9]*)$")
    claimed: set[int] = set()
    for raw in tag_names:
        name = raw.strip()
        if not name:
            continue
        if name.startswith("refs/tags/"):
            name = name[len("refs/tags/") :]
        if name.endswith("^{}"):
            name = name[:-3]
        match = pattern.fullmatch(name)
        if match:
            claimed.add(int(match.group(1)))
    return claimed


def has_stable_tag(tag_names: Iterable[str], core: str) -> bool:
    expected = f"v{core}"
    for raw in tag_names:
        name = raw.strip()
        if not name:
            continue
        if name.startswith("refs/tags/"):
            name = name[len("refs/tags/") :]
        if name.endswith("^{}"):
            name = name[:-3]
        if name == expected:
            return True
    return False


def next_canary_counter(claimed: set[int]) -> int:
    return max(claimed, default=0) + 1


def fetch_remote_canary_tags(repo: Path, core: Optional[str]) -> list[str]:
    proc = subprocess.run(
        [
            "git",
            "-C",
            str(repo),
            "ls-remote",
            "--tags",
            "origin",
            *([f"refs/tags/v{core}", f"refs/tags/v{core}-canary.*"] if core else ["refs/tags/v*"]),
        ],
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"git ls-remote failed ({proc.returncode}): {proc.stderr.strip()}")
    tags: list[str] = []
    for line in proc.stdout.splitlines():
        parts = line.split("\t", 1)
        if len(parts) == 2:
            tags.append(parts[1].strip())
    return tags


def parse_release_tag_list(raw: str) -> list[str]:
    """Parse a whitespace/comma-separated release tag list (``--release-tags``).

    Git ref names cannot contain whitespace, so splitting on whitespace and
    commas is lossless for tag names.
    """
    return [token for token in re.split(r"[\s,]+", raw) if token]


def fetch_github_release_tags(repo: Path, github_repository: str) -> list[str]:
    """List GitHub Release tag names via ``gh api`` using the ambient token.

    NOTE: GitHub's REST API hides *draft* releases from tokens that lack push
    access (``contents: write``). A ``contents: read`` token therefore cannot
    see an orphaned draft left by a failed publish, and a counter chosen from
    this list can collide with it. Callers running under a read-only token
    (the ws-canary ``plan`` job) must instead pass a pre-scanned list through
    ``--release-tags`` produced by a write-scoped scan job.
    """
    if not github_repository:
        raise ValueError("--github-repository is required to inspect GitHub Releases")
    proc = subprocess.run(
        [
            "gh",
            "api",
            "--paginate",
            f"repos/{github_repository}/releases?per_page=100",
            "--jq",
            ".[].tag_name",
        ],
        cwd=str(repo),
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"gh api releases failed ({proc.returncode}): {proc.stderr.strip()}")
    return [line.strip() for line in proc.stdout.splitlines() if line.strip()]


def resolve_canary_plan(
    *,
    repo: Path,
    mode: str,
    ref: str,
    signing: str = "eval",
    bump: str = "patch",
    github_repository: str = "",
    remote_tags: Optional[Iterable[str]] = None,
    release_tags: Optional[Iterable[str]] = None,
    skip_remote: bool = False,
) -> dict[str, str]:
    if mode not in ("artifact", "prerelease"):
        raise ValueError(f"unsupported mode {mode!r}; expected 'artifact' or 'prerelease'")
    if signing not in ("eval", "production"):
        raise ValueError(f"unsupported signing {signing!r}; expected 'eval' or 'production'")

    if bump not in ("current", "patch", "minor"):
        raise ValueError(f"unsupported bump {bump!r}; expected current, patch or minor")

    current_core = read_runtime_core(repo)

    if mode == "artifact":
        if signing == "production" and ref != "refs/heads/develop":
            raise PermissionError(
                f"Production signing in artifact mode is restricted to refs/heads/develop (got {ref!r})."
            )
        eval_signing = signing != "production"
        return {
            "mode": "artifact",
            "current_core": current_core,
            "version": f"{current_core}-canary.0",
            "tag": "",
            "bump_core": "",
            "eval_signing": "true" if eval_signing else "false",
        }

    # prerelease mode
    if ref != "refs/heads/develop":
        raise PermissionError(
            f"Canary prerelease mode requires refs/heads/develop (got {ref!r})."
        )

    if bump == "current":
        # Same-core canary (e.g. 0.56.0 -> 0.56.0-canary.N) so the upcoming
        # same-core stable compares greater and is offered automatically.
        # The stable-tag guard below refuses once v<current_core> ships.
        target_core = current_core
    else:
        target_core = next_patch_core(current_core)
    all_tags: list[str] = []
    if remote_tags is not None:
        all_tags.extend(remote_tags)
    elif not skip_remote:
        all_tags.extend(fetch_remote_canary_tags(repo, None if bump == "minor" else target_core))

    if release_tags is not None:
        all_tags.extend(release_tags)
    elif not skip_remote:
        all_tags.extend(fetch_github_release_tags(repo, github_repository))

    if bump == "minor":
        # Only shipped stable versions advance the baseline; future canary
        # lines claim counters but must not advance the minor on every run.
        baselines = [parse_core_version(current_core)[:2]]
        for raw in all_tags:
            name = raw.strip().removeprefix("refs/tags/").removesuffix("^{}")
            if name.startswith("v") and CORE_RE.fullmatch(name[1:]):
                baselines.append(parse_core_version(name[1:])[:2])
        major, minor = max(baselines)
        target_core = f"{major}.{minor + 1}.0"

    if has_stable_tag(all_tags, target_core):
        raise ValueError(
            f"Stable tag v{target_core} already exists on origin; merge main back into develop before cutting a canary."
        )

    claimed = parse_claimed_canary_counters(all_tags, target_core)
    counter = next_canary_counter(claimed)
    version = f"{target_core}-canary.{counter}"
    return {
        "mode": "prerelease",
        "current_core": current_core,
        "version": version,
        "tag": f"v{version}",
        "bump_core": target_core,
        "eval_signing": "false",
    }


def parse_fix_witness(ref: str) -> Optional[str]:
    if not ref.startswith(FIX_WITNESS_PREFIX):
        return None
    sha = ref[len(FIX_WITNESS_PREFIX) :]
    if FULL_LOWER_SHA_RE.fullmatch(sha) is None:
        return None
    return sha


def parse_ledger_entries(content: str) -> list[LedgerEntry]:
    entries: list[LedgerEntry] = []
    for line in content.splitlines():
        match = LEDGER_LINE_RE.match(line)
        if not match:
            continue
        entries.append(
            LedgerEntry(
                base=match.group(1),
                head=match.group(2),
                verdict=match.group(3),
                ref=match.group(4) or "",
            )
        )
    return entries


def _ledger_epoch(entries: list[LedgerEntry]) -> list[LedgerEntry]:
    start = 0
    for idx, entry in enumerate(entries):
        if entry.verdict == "bootstrap":
            start = idx
    return entries[start:]


def _legacy_ledger_state(epoch: list[LedgerEntry]) -> LedgerState:
    for entry in reversed(epoch):
        if entry.verdict in CLEARING_VERDICTS:
            return LedgerState(
                effective_frontier=entry,
                found=True,
                claimed_head=entry.head,
            )
    return LedgerState()


def _ledger_suffix_start(epoch: list[LedgerEntry]) -> int:
    for idx, entry in enumerate(epoch):
        if entry.verdict == "claimed":
            return idx
        if entry.verdict in ("pass", "concern") and parse_fix_witness(entry.ref) is not None:
            return idx
    return len(epoch)


def parse_review_ledger(content: str) -> tuple[Optional[LedgerEntry], Optional[LedgerEntry]]:
    entries = _ledger_epoch(parse_ledger_entries(content))
    if not entries:
        return None, None
    legacy = _legacy_ledger_state(entries)
    return legacy.effective_frontier, entries[-1]


def _run_git(repo: Path, *args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        ["git", "-C", str(repo), *args],
        capture_output=True,
        text=True,
        check=False,
    )


def _git_output(repo: Path, *args: str) -> Optional[str]:
    proc = _run_git(repo, *args)
    if proc.returncode != 0:
        return None
    return proc.stdout.strip()


def _git_is_ancestor(repo: Path, ancestor: str, descendant: str) -> tuple[bool, Optional[str]]:
    proc = _run_git(repo, "merge-base", "--is-ancestor", ancestor, descendant)
    if proc.returncode == 0:
        return True, None
    if proc.returncode == 1:
        return False, None
    detail = proc.stderr.strip() or f"exit {proc.returncode}"
    return False, f"git merge-base --is-ancestor {ancestor} {descendant} failed: {detail}"


class _GitAncestryOracle:
    def __init__(self, repo: Path, tip_raw: str) -> None:
        self.repo = repo
        self.resolved: dict[str, str] = {}
        self.pairs: dict[tuple[str, str], bool] = {}
        self.error: Optional[str] = None

        tip_oid, err = self._resolve_commit(tip_raw, require_exists=True)
        if err is not None or not tip_oid:
            self.tip = ""
            self.error = err or f"could not resolve target {tip_raw}"
        else:
            self.tip = tip_oid
            self.resolved[tip_raw] = tip_oid
            self.resolved[tip_oid] = tip_oid

    def _resolve_commit(self, ref: str, *, require_exists: bool = False) -> tuple[str, Optional[str]]:
        proc = _run_git(self.repo, "rev-parse", "--verify", "--quiet", f"{ref}^{{commit}}")
        if proc.returncode == 0:
            return proc.stdout.strip(), None
        if proc.returncode == 1 and not require_exists:
            return "", None
        detail = proc.stderr.strip() or f"exit {proc.returncode}"
        return "", f"git rev-parse {ref} failed: {detail}"

    def resolve(self, raw: str) -> str:
        if not raw:
            return ""
        if raw in self.resolved:
            return self.resolved[raw]
        full, err = self._resolve_commit(raw, require_exists=False)
        if err is not None and self.error is None:
            self.error = err
        self.resolved[raw] = full
        if full:
            self.resolved[full] = full
        return full

    def is_ancestor(self, ancestor: str, descendant: str) -> bool:
        if not ancestor or not descendant:
            return False
        if ancestor == descendant:
            return True
        key = (ancestor, descendant)
        if key in self.pairs:
            return self.pairs[key]
        ok, err = _git_is_ancestor(self.repo, ancestor, descendant)
        if err is not None:
            if self.error is None:
                self.error = err
            return False
        self.pairs[key] = ok
        return ok


@dataclass
class _FoldItem:
    entry: LedgerEntry
    base: str = ""
    head: str = ""
    fix: str = ""
    fix_raw: str = ""
    eligible: bool = False

    @property
    def clearing(self) -> bool:
        return self.entry.verdict in ("pass", "concern")


def _resolve_ledger_fold(
    repo: Path, epoch: list[LedgerEntry], tip: str
) -> tuple[LedgerState, Optional[_GitAncestryOracle]]:
    split = _ledger_suffix_start(epoch)
    if split == len(epoch):
        return _legacy_ledger_state(epoch), None

    prefix, suffix = epoch[:split], epoch[split:]
    seed = _legacy_ledger_state(prefix)
    oracle = _GitAncestryOracle(repo, tip)
    if oracle.error is not None:
        return replace(seed, error=oracle.error), oracle

    items: list[_FoldItem] = []
    for entry in suffix:
        item = _FoldItem(entry=entry)
        if entry.verdict in ("claimed", "pass", "concern"):
            item.base = oracle.resolve(entry.base)
            item.head = oracle.resolve(entry.head)
            item.eligible = bool(item.base and item.head and oracle.is_ancestor(item.head, oracle.tip))
            if item.clearing:
                fix_raw = parse_fix_witness(entry.ref)
                if fix_raw is not None:
                    item.fix_raw = fix_raw
                    if item.eligible:
                        item.fix = oracle.resolve(fix_raw)
                        item.eligible = bool(item.fix and oracle.is_ancestor(item.fix, oracle.tip))
        items.append(item)
    if oracle.error is not None:
        return replace(seed, error=oracle.error), oracle

    f = ""
    f_raw = ""
    found = False
    front: Optional[LedgerEntry] = None
    have_cur = False
    if seed.found and seed.effective_frontier is not None:
        front = seed.effective_frontier
        found = True
        have_cur = True
        f_raw = front.head
        f = oracle.resolve(front.head)
    else:
        for item in items:
            if item.eligible:
                f_raw = item.entry.base
                f = item.base
                have_cur = True
                break
        if not have_cur:
            if oracle.error is not None:
                return replace(seed, error=oracle.error), oracle
            return _legacy_ledger_state(epoch), oracle

    consumed = [False] * len(items)
    changed = True
    while changed:
        changed = False
        for idx, item in enumerate(items):
            if consumed[idx] or not item.eligible or not item.clearing:
                continue
            if (
                oracle.is_ancestor(item.base, f)
                and oracle.is_ancestor(f, item.head)
                and (item.head != f or not found)
            ):
                f = item.head
                f_raw = item.entry.head
                front = item.entry
                found = True
                consumed[idx] = True
                changed = True

    clearing_items = [item for item in items if item.eligible and item.clearing]
    pending_set: set[str] = set()
    if found:
        for item in clearing_items:
            if item.fix and oracle.is_ancestor(item.head, f) and not oracle.is_ancestor(item.fix, f):
                pending_set.add(item.fix_raw)
    pending = tuple(sorted(pending_set))

    c = f
    c_raw = f_raw
    used = [False] * len(items)
    changed = True
    while changed:
        changed = False
        for idx, item in enumerate(items):
            if used[idx] or not item.eligible:
                continue
            if not c or (
                oracle.is_ancestor(item.base, c)
                and oracle.is_ancestor(c, item.head)
                and item.head != c
            ):
                c = item.head
                c_raw = item.entry.head
                used[idx] = True
                changed = True

    def claim_closed(idx: int) -> bool:
        claim = items[idx]
        if found and oracle.is_ancestor(claim.head, f):
            return True
        for clearing in clearing_items:
            if oracle.is_ancestor(clearing.base, claim.base) and oracle.is_ancestor(claim.head, clearing.head):
                return True
        for blocker in items[idx + 1 :]:
            if blocker.entry.verdict != "block":
                continue
            if blocker.entry.base == claim.entry.base and blocker.entry.head == claim.entry.head:
                return True
            bb = oracle.resolve(blocker.entry.base)
            bh = oracle.resolve(blocker.entry.head)
            if bb and bb == claim.base and bh == claim.head:
                return True
        return False

    open_claims: list[LedgerEntry] = []
    seen_claims: set[LedgerEntry] = set()
    for idx, item in enumerate(items):
        if item.entry.verdict != "claimed" or not item.eligible or item.entry in seen_claims:
            continue
        seen_claims.add(item.entry)
        if not claim_closed(idx):
            open_claims.append(item.entry)

    if oracle.error is not None:
        return replace(seed, error=oracle.error), oracle

    if not found:
        front = None
    return (
        LedgerState(
            effective_frontier=front,
            found=found,
            claimed_head=c_raw,
            open_claims=tuple(open_claims),
            pending_fix_heads=pending,
        ),
        oracle,
    )


def resolve_ledger_state(repo: Path, content: str, tip: str = "HEAD") -> LedgerState:
    epoch = _ledger_epoch(parse_ledger_entries(content))
    state, _ = _resolve_ledger_fold(repo, epoch, tip)
    return state


def evaluate_watermark(repo: Path, target: str = "HEAD") -> tuple[list[str], LedgerState]:
    ledger_path = repo / "ai-docs" / ".review-ledger.md"
    if not ledger_path.is_file():
        return (
            [
                "::warning::Review-watermark ledger (ai-docs/.review-ledger.md) is missing; proceeding without review coverage confirmation."
            ],
            LedgerState(),
        )

    entries = _ledger_epoch(parse_ledger_entries(ledger_path.read_text(encoding="utf-8")))
    latest = next((entry for entry in reversed(entries) if entry.verdict != "claimed"), None)
    state, oracle = _resolve_ledger_fold(repo, entries, target)

    if state.error is not None:
        target_sha = (
            oracle.tip[:9]
            if oracle is not None and oracle.tip
            else (_git_output(repo, "rev-parse", "--short=9", target) or target)
        )
        frontier = state.effective_frontier
        warnings: list[str] = []
        if frontier is None:
            warnings.append(
                f"::warning::Could not verify {target_sha} against review-watermark ledger ({state.error}); ensure full history is fetched or run a review sweep."
            )
        elif frontier.verdict == "bootstrap":
            warnings.append(
                f"::warning::Review-watermark frontier is bootstrap ({frontier.head[:9]}); {target_sha} has no cleared review sweep yet."
            )
        else:
            warnings.append(
                f"::warning::Could not verify {target_sha} against review-watermark frontier ({frontier.head[:9]}, {frontier.verdict}); ensure full history is fetched or run a review sweep."
            )
        if latest is not None and latest != frontier and latest.verdict == "block":
            ref_note = f" -> {latest.ref}" if latest.ref else ""
            warnings.append(
                f"::warning::Review-watermark ledger has a trailing block entry ({latest.head[:9]}{ref_note}) after the frontier."
            )
        return warnings, state

    if not state.found or state.effective_frontier is None:
        return (
            [
                "::warning::Review-watermark ledger has no clearing frontier entry; proceeding without review coverage confirmation."
            ],
            state,
        )

    frontier = state.effective_frontier
    target_sha = (
        oracle.tip[:9]
        if oracle is not None and oracle.tip
        else (_git_output(repo, "rev-parse", "--short=9", target) or target)
    )
    frontier_short = frontier.head[:9]
    warnings = []

    if frontier.verdict == "bootstrap":
        warnings.append(
            f"::warning::Review-watermark frontier is bootstrap ({frontier_short}); {target_sha} has no cleared review sweep yet."
        )
    else:
        if oracle is not None:
            frontier_oid = oracle.resolve(frontier.head)
            is_anc = bool(frontier_oid and oracle.is_ancestor(frontier_oid, oracle.tip))
            anc_err = oracle.error
        else:
            is_anc, anc_err = _git_is_ancestor(repo, frontier.head, target)

        if anc_err is not None or not is_anc:
            warnings.append(
                f"::warning::Could not verify {target_sha} against review-watermark frontier ({frontier_short}, {frontier.verdict}); ensure full history is fetched or run a review sweep."
            )
        else:
            ahead_raw = _git_output(repo, "rev-list", "--count", f"{frontier.head}..{target}")
            if ahead_raw is None or not ahead_raw.isdigit():
                warnings.append(
                    f"::warning::Could not count commits ahead of review-watermark frontier ({frontier_short}, {frontier.verdict})."
                )
            else:
                ahead = int(ahead_raw)
                if ahead > 0:
                    noun = "commit" if ahead == 1 else "commits"
                    warnings.append(
                        f"::warning::develop ({target_sha}) is {ahead} {noun} ahead of the review-watermark frontier ({frontier_short}, {frontier.verdict}). Consider running a review sweep."
                    )

    if state.pending_fix_heads:
        pending_short = ", ".join(sha[:9] for sha in state.pending_fix_heads)
        warnings.append(
            f"::warning::Review-watermark frontier ({frontier_short}) has pending fix witnesses ({pending_short}); frontier head is not a standalone release cut until they are reached."
        )

    if latest is not None and latest != frontier and latest.verdict == "block":
        ref_note = f" -> {latest.ref}" if latest.ref else ""
        warnings.append(
            f"::warning::Review-watermark ledger has a trailing block entry ({latest.head[:9]}{ref_note}) after the frontier."
        )

    return warnings, state


def evaluate_watermark_advisory(repo: Path, target: str = "HEAD") -> list[str]:
    """Return non-blocking GitHub Actions warning lines (empty when clear)."""
    warnings, _ = evaluate_watermark(repo, target)
    return warnings


def write_github_outputs(path: Path, values: dict[str, str]) -> None:
    with path.open("a", encoding="utf-8", newline="\n") as handle:
        for key, value in values.items():
            if "\n" in value or "\r" in value:
                raise ValueError(f"GitHub output value for {key!r} contains newline")
            handle.write(f"{key}={value}\n")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)

    res = subparsers.add_parser("resolve", help="Resolve canary build plan")
    res.add_argument("--repo", type=Path, default=Path(__file__).resolve().parents[2])
    res.add_argument("--mode", required=True, choices=("artifact", "prerelease"))
    res.add_argument("--bump", default="patch", choices=("current", "patch", "minor"))
    res.add_argument("--ref", required=True)
    res.add_argument("--signing", default="eval", choices=("eval", "production"))
    res.add_argument("--github-repository", default="")
    res.add_argument("--github-output", type=Path)
    res.add_argument(
        "--release-tags",
        default=None,
        help=(
            "Whitespace/comma-separated GitHub Release tag names (including drafts) "
            "pre-scanned with a push-capable token; when given (even empty), gh api is not called"
        ),
    )
    res.add_argument("--skip-remote", action="store_true", help="Skip git ls-remote / gh api (local dry-run only)")
    res.add_argument("--format", choices=("text", "json"), default="text")

    wm = subparsers.add_parser("watermark", help="Emit non-blocking review-watermark advisory")
    wm.add_argument("--repo", type=Path, default=Path(__file__).resolve().parents[2])
    wm.add_argument("--target", default="HEAD")

    args = parser.parse_args()
    repo = args.repo.resolve()

    if args.command == "watermark":
        try:
            warnings, state = evaluate_watermark(repo, args.target)
        except Exception as exc:  # advisory must never block
            print(f"::warning::Review-watermark advisory check failed: {exc}")
            return 0
        if warnings:
            for line in warnings:
                print(line)
        else:
            frontier = state.effective_frontier
            short_head = frontier.head[:9] if frontier else "unknown"
            verdict = frontier.verdict if frontier else "unknown"
            print(f"Review-watermark frontier ({short_head}, {verdict}) covers {args.target}.")
        return 0

    try:
        plan = resolve_canary_plan(
            repo=repo,
            mode=args.mode,
            ref=args.ref,
            signing=args.signing,
            bump=args.bump,
            github_repository=args.github_repository,
            release_tags=(
                parse_release_tag_list(args.release_tags)
                if args.release_tags is not None
                else None
            ),
            skip_remote=args.skip_remote,
        )
    except (ValueError, PermissionError, RuntimeError) as exc:
        print(f"::error::{exc}", file=sys.stderr)
        return 1

    if args.github_output is not None:
        write_github_outputs(args.github_output, plan)

    if args.format == "json":
        print(json.dumps(plan, indent=2))
    else:
        for key, value in plan.items():
            print(f"{key}={value}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
