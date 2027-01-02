#!/usr/bin/env python3
"""Select directly affected Go packages and 1-hop reverse dependencies.

Maps changed files under a Go module (default: agents-plugin-tool) to their
enclosing Go packages, expands by direct importers across Imports, TestImports,
and XTestImports via ``go list -json ./...``, and prints the minimal sorted
relative ``./...`` package list (or executes ``go test`` with ``--run``).

Examples:
    python3 agents-plugin-tool/scripts/select-affected-tests.py --base main
    python3 agents-plugin-tool/scripts/select-affected-tests.py --range A..B --json
    python3 agents-plugin-tool/scripts/select-affected-tests.py --files internal/foo/foo.go
    python3 agents-plugin-tool/scripts/select-affected-tests.py --base main --run --test-args="-short -v"
"""

import argparse
import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
from typing import Dict, Iterable, List, Optional, Sequence, Set, Tuple


DEFAULT_MODULE_DIR = Path(__file__).resolve().parents[1]


def clean_go_env() -> Dict[str, str]:
    env = dict(os.environ)
    env.pop("WS_MCP_NAMESPACE", None)
    return env


def git_env() -> Dict[str, str]:
    env = dict(os.environ)
    env["GIT_PAGER"] = "cat"
    return env


def is_git_repo(cwd: Path) -> Tuple[bool, str]:
    try:
        proc = subprocess.run(
            ["git", "rev-parse", "--git-dir"],
            cwd=str(cwd),
            env=git_env(),
            capture_output=True,
            text=True,
            check=False,
        )
    except FileNotFoundError as exc:
        return False, f"git executable not found ({exc})"
    if proc.returncode != 0:
        detail = (proc.stderr or proc.stdout).strip() or "not a git repository"
        return False, detail
    return True, ""


def git_toplevel(cwd: Path) -> Optional[Path]:
    proc = subprocess.run(
        ["git", "rev-parse", "--show-toplevel"],
        cwd=str(cwd),
        env=git_env(),
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        return None
    top = proc.stdout.strip()
    return Path(top).resolve() if top else None


def changed_files_from_git(cwd: Path, git_range: str) -> List[str]:
    proc = subprocess.run(
        ["git", "diff", "--name-only", "--no-ext-diff", git_range],
        cwd=str(cwd),
        env=git_env(),
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        detail = (proc.stderr or proc.stdout).strip() or f"exit {proc.returncode}"
        raise RuntimeError(f"git diff --name-only {git_range!r} failed: {detail}")
    return [line.strip() for line in proc.stdout.splitlines() if line.strip()]


def parse_go_list_stream(raw: str) -> List[dict]:
    decoder = json.JSONDecoder()
    items: List[dict] = []
    idx = 0
    length = len(raw)
    while idx < length:
        while idx < length and raw[idx].isspace():
            idx += 1
        if idx >= length:
            break
        obj, end = decoder.raw_decode(raw, idx)
        if isinstance(obj, dict):
            items.append(obj)
        idx = end
    return items


def load_go_packages(module_dir: Path) -> List[dict]:
    proc = subprocess.run(
        ["go", "list", "-json", "./..."],
        cwd=str(module_dir),
        env=clean_go_env(),
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        detail = (proc.stderr or proc.stdout).strip() or f"exit {proc.returncode}"
        raise RuntimeError(f"go list -json ./... failed in {module_dir}: {detail}")
    return parse_go_list_stream(proc.stdout)


def rel_pkg_path(pkg_dir: Path, module_dir: Path) -> str:
    rel = pkg_dir.resolve().relative_to(module_dir.resolve())
    posix = rel.as_posix()
    return "." if posix == "." else f"./{posix}"


def _is_within(path: Path, root: Path) -> bool:
    try:
        path.relative_to(root)
        return True
    except ValueError:
        return False


def resolve_candidate_path(raw: str, module_dir: Path, repo_root: Optional[Path]) -> Optional[Path]:
    text = raw.strip().replace("\\", "/")
    if not text:
        return None
    mod_resolved = module_dir.resolve()
    cand = Path(text)
    if cand.is_absolute():
        resolved = cand.resolve()
        return resolved if _is_within(resolved, mod_resolved) else None

    if repo_root is not None:
        repo_cand = (repo_root.resolve() / cand).resolve()
        if _is_within(repo_cand, mod_resolved):
            return repo_cand

    mod_cand = (mod_resolved / cand).resolve()
    if _is_within(mod_cand, mod_resolved):
        return mod_cand
    return None


def find_enclosing_package(
    file_path: Path,
    dir_to_import: Dict[Path, str],
    module_dir: Path,
) -> Optional[str]:
    mod_resolved = module_dir.resolve()
    cur = file_path.parent
    while _is_within(cur, mod_resolved):
        imp = dir_to_import.get(cur)
        if imp is not None:
            return imp
        if cur == mod_resolved:
            break
        parent = cur.parent
        if parent == cur:
            break
        cur = parent
    return None


def select_packages(
    changed_files: Iterable[str],
    packages: Sequence[dict],
    module_dir: Path,
    repo_root: Optional[Path] = None,
) -> Dict[str, List[str]]:
    """Return sorted relative package lists for changed packages and direct importers."""
    mod_resolved = module_dir.resolve()
    dir_to_import: Dict[Path, str] = {}
    import_to_rel: Dict[str, str] = {}
    for pkg in packages:
        imp = pkg.get("ImportPath")
        raw_dir = pkg.get("Dir")
        if not imp or not raw_dir:
            continue
        pkg_dir = Path(raw_dir).resolve()
        if not _is_within(pkg_dir, mod_resolved):
            continue
        dir_to_import[pkg_dir] = imp
        import_to_rel[imp] = rel_pkg_path(pkg_dir, mod_resolved)

    changed_imports: Set[str] = set()
    for raw_file in changed_files:
        resolved = resolve_candidate_path(raw_file, mod_resolved, repo_root)
        if resolved is None:
            continue
        imp = find_enclosing_package(resolved, dir_to_import, mod_resolved)
        if imp is not None:
            changed_imports.add(imp)

    importers_of: Dict[str, Set[str]] = {}
    for pkg in packages:
        imp = pkg.get("ImportPath")
        if not imp or imp not in import_to_rel:
            continue
        refs: Set[str] = set()
        for field in ("Imports", "TestImports", "XTestImports"):
            values = pkg.get(field) or []
            refs.update(values)
        for target in refs:
            if target in import_to_rel:
                importers_of.setdefault(target, set()).add(imp)

    direct_importer_imports: Set[str] = set()
    for changed in changed_imports:
        for importer in importers_of.get(changed, ()):
            if importer not in changed_imports:
                direct_importer_imports.add(importer)

    changed_rel = sorted(import_to_rel[i] for i in changed_imports)
    importer_rel = sorted(import_to_rel[i] for i in direct_importer_imports)
    selected_rel = sorted(set(changed_rel) | set(importer_rel))
    return {
        "changed_packages": changed_rel,
        "direct_importers": importer_rel,
        "selected_packages": selected_rel,
    }


def read_files_from_source(source: str) -> List[str]:
    if source == "-":
        text = sys.stdin.read()
    else:
        text = Path(source).read_text(encoding="utf-8")
    out: List[str] = []
    for line in text.splitlines():
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        out.append(stripped)
    return out


def build_go_test_command(selected_packages: Sequence[str], test_args: Sequence[str]) -> List[str]:
    return ["go", "test", *test_args, *selected_packages]


def split_cli_argv(argv: Sequence[str]) -> Tuple[List[str], List[str]]:
    """Extract ``--test-args`` (including values starting with ``-``) and ``--`` tail."""
    parsed_argv: List[str] = []
    extra_test_args: List[str] = []
    i = 0
    n = len(argv)
    while i < n:
        tok = argv[i]
        if tok == "--":
            extra_test_args.extend(argv[i + 1 :])
            break
        if tok == "--test-args":
            if i + 1 >= n:
                raise ValueError("--test-args requires a value")
            extra_test_args.extend(shlex.split(argv[i + 1]))
            i += 2
            continue
        if tok.startswith("--test-args="):
            extra_test_args.extend(shlex.split(tok.split("=", 1)[1]))
            i += 1
            continue
        parsed_argv.append(tok)
        i += 1
    return parsed_argv, extra_test_args


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Select changed Go packages and 1-hop direct importers via go list.",
    )
    git_group = parser.add_mutually_exclusive_group()
    git_group.add_argument(
        "--base",
        help="Git base ref; resolves changed files via 'git diff --name-only <base>..HEAD'.",
    )
    git_group.add_argument(
        "--range",
        dest="git_range",
        help="Git diff range (e.g. '<base>..<head>'); passed to 'git diff --name-only'.",
    )
    parser.add_argument(
        "--files",
        nargs="+",
        default=None,
        help="Explicit changed file paths (works without .git metadata).",
    )
    parser.add_argument(
        "--files-from",
        default=None,
        help="Read changed file paths one per line from file path, or '-' for stdin.",
    )
    parser.add_argument(
        "--module-dir",
        default=str(DEFAULT_MODULE_DIR),
        help="Path to the Go module root (default: agents-plugin-tool).",
    )
    parser.add_argument(
        "--repo",
        default=None,
        help="Repository root used to resolve repo-relative changed paths (default: auto).",
    )
    parser.add_argument(
        "--json",
        action="store_true",
        help="Emit structured JSON output.",
    )
    parser.add_argument(
        "--run",
        action="store_true",
        help="Run 'go test' on the resolved package list in module-dir.",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="With --run, print the exact 'go test' command without executing it.",
    )
    parser.add_argument(
        "positional_files",
        nargs="*",
        metavar="FILE",
        help="Optional positional changed file paths ('-' reads stdin).",
    )
    return parser


def main(argv: Optional[Sequence[str]] = None) -> int:
    raw_argv = list(sys.argv[1:] if argv is None else argv)
    try:
        parsed_argv, test_args = split_cli_argv(raw_argv)
    except ValueError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2

    parser = build_parser()
    args = parser.parse_args(parsed_argv)

    module_dir = Path(args.module_dir).resolve()
    if not module_dir.is_dir():
        print(f"error: module directory does not exist: {module_dir}", file=sys.stderr)
        return 2

    has_file_mode = (
        args.files is not None
        or args.files_from is not None
        or len(args.positional_files) > 0
    )
    has_git_mode = args.base is not None or args.git_range is not None

    if has_file_mode and has_git_mode:
        print("error: use either git mode (--base/--range) or file mode (--files/--files-from/FILE), not both", file=sys.stderr)
        return 2
    if not has_file_mode and not has_git_mode:
        print("error: specify --base, --range, --files, --files-from, or positional FILE arguments", file=sys.stderr)
        return 2

    repo_root: Optional[Path] = Path(args.repo).resolve() if args.repo else None
    changed_files: List[str] = []

    if has_file_mode:
        if args.files:
            changed_files.extend(args.files)
        if args.files_from is not None:
            try:
                changed_files.extend(read_files_from_source(args.files_from))
            except OSError as exc:
                print(f"error: failed reading --files-from {args.files_from!r}: {exc}", file=sys.stderr)
                return 2
        for entry in args.positional_files:
            if entry == "-":
                changed_files.extend(read_files_from_source("-"))
            else:
                changed_files.append(entry)
        if repo_root is None and module_dir.parent.is_dir():
            repo_root = module_dir.parent.resolve()
    else:
        git_cwd = repo_root if repo_root is not None else module_dir
        ok, reason = is_git_repo(git_cwd)
        if not ok:
            print(f"SKIP: git metadata unavailable in {git_cwd}: {reason}", file=sys.stderr)
            if args.json:
                print(json.dumps({
                    "skipped": True,
                    "reason": reason,
                    "changed_packages": [],
                    "direct_importers": [],
                    "selected_packages": [],
                }, indent=2))
            return 0
        if repo_root is None:
            repo_root = git_toplevel(git_cwd) or module_dir.parent.resolve()
        git_range = args.git_range if args.git_range is not None else f"{args.base}..HEAD"
        try:
            changed_files = changed_files_from_git(repo_root, git_range)
        except RuntimeError as exc:
            print(f"error: {exc}", file=sys.stderr)
            return 1

    try:
        packages = load_go_packages(module_dir)
    except RuntimeError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1

    result = select_packages(changed_files, packages, module_dir, repo_root=repo_root)
    selected = result["selected_packages"]

    if args.run:
        if not selected:
            if args.json:
                print(json.dumps({**result, "command": []}, indent=2))
            return 0
        cmd = build_go_test_command(selected, test_args)
        if args.dry_run:
            if args.json:
                print(json.dumps({**result, "command": cmd}, indent=2))
            else:
                print(shlex.join(cmd))
            return 0
        proc = subprocess.run(cmd, cwd=str(module_dir), env=clean_go_env(), check=False)
        return proc.returncode

    if args.json:
        print(json.dumps(result, indent=2))
    else:
        for pkg in selected:
            print(pkg)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
