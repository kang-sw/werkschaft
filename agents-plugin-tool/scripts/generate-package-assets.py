#!/usr/bin/env python3
"""Generate the daemon's embedded packages from canonical checkout inputs.

Run before Go compilation. --check is a byte-for-byte drift guard; --inventory
prints the exact embedded inventory without writing (also used by desktop
assembly to check a PREBUILT binary, never to retrofit it).
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import stat
import sys
import tempfile

PACKAGES = {"wsflow": "agents-plugin-wsflow"}
TREES = ("rsrc", "skills")
FILES = ("runtime.json", "config-manifest.json", "agy-config-manifest.json", "dashboard-config-manifest.json",
         ".claude-plugin/plugin.json", "bin/ws-mcp-launcher.py")
# Retain this small generated index in Git: a placeholder-only Go build can
# still resolve an explicit dev checkout without embedding a second asset tree.
PLACEHOLDER = "PLACEHOLDER"
RESOURCE_MANIFEST_REGEN = (
    "python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest "
    "(or, from agents-plugin-tool/: "
    "WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 "
    "-run TestRegenerateShippedManifest)"
)


def clean_name(name):
    return (not name.startswith(".") and name not in {"__pycache__", "node_modules"}
            and not name.endswith((".pyc", ".pyo", "~", ".local", ".local.md",
                                   ".local.json", ".log", ".tmp", ".bak", ".swp", "Zone.Identifier")))


def tree_files(root):
    if root.is_symlink() or not root.is_dir():
        raise ValueError(f"missing regular input directory: {root}")
    for directory, dirs, files in os.walk(root, followlinks=False, onerror=raise_walk_error):
        dirs[:] = sorted(d for d in dirs if clean_name(d) and not (Path(directory) / d).is_symlink())
        for name in sorted(files):
            path = Path(directory) / name
            if clean_name(name) and not path.is_symlink() and path.is_file():
                yield path


def package_input_paths(repo):
    """List canonical inputs by embedded name using only directory/stat metadata."""
    # Checkout ancestors may be platform aliases (/var on macOS). Reject
    # symlinks within selected package paths, not outside the checkout.
    repo = repo.resolve()
    result = {}
    for product, folder in PACKAGES.items():
        root = repo / folder
        for name in FILES:
            path = root / name
            # Do not follow links even in explicitly selected paths.
            if any((repo / Path(*path.relative_to(repo).parts[:i])).is_symlink()
                   for i in range(1, len(path.relative_to(repo).parts) + 1)) or not path.is_file():
                raise ValueError(f"missing regular input file: {path}")
            result[f"{product}/{name}"] = path
        for tree in TREES:
            for path in tree_files(root / tree):
                result[f"{product}/{path.relative_to(root).as_posix()}"] = path
    return result


def raise_walk_error(error):
    raise ValueError(f"resource directory enumeration failed: {error}")


def resource_manifest_files(root):
    """Return Go wsrsrc.GenerateManifest's canonical file hashes."""
    if root.is_symlink() or not root.is_dir():
        raise ValueError(f"missing regular resource directory: {root}")
    result = {}
    for directory, dirs, files in os.walk(root, followlinks=False, onerror=raise_walk_error):
        # filepath.Walk reports symlinked directories as files and does not
        # descend them. Preserve that behavior even though os.walk exposes
        # them in its directory list.
        symlink_dirs = [name for name in dirs if (Path(directory) / name).is_symlink()]
        dirs[:] = sorted(name for name in dirs if name not in symlink_dirs)
        for name in sorted(files + symlink_dirs):
            path = Path(directory) / name
            if path.name == "manifest.json" and path.parent == root:
                continue
            if not path.is_file() and not path.is_symlink():
                continue
            rel = path.relative_to(root).as_posix()
            normalized = path.read_bytes().replace(b"\r\n", b"\n")
            result[rel] = hashlib.sha256(normalized).hexdigest()
    return result


def regenerate_resource_manifest(repo):
    """Explicitly write Go WriteManifest's canonical JSON (never on normal builds)."""
    root = repo / PACKAGES["wsflow"] / "rsrc"
    path = root / "manifest.json"
    if path.is_symlink():
        raise ValueError(f"resource manifest must not be a symlink: {path}")
    payload = {"schema_version": 1, "files": dict(sorted(resource_manifest_files(root).items()))}
    # Go sorts map keys, preserves struct field order and escapes HTML and
    # JavaScript line separators even when emitting UTF-8 JSON.
    data = json.dumps(payload, indent=2, ensure_ascii=False)
    for char in ("&", "<", ">", chr(0x2028), chr(0x2029)):
        data = data.replace(char, chr(92) + "u%04x" % ord(char))
    expected = (data + chr(10)).encode("utf-8")
    if not path.exists() or path.read_bytes() != expected:
        mode = stat.S_IMODE(path.stat().st_mode) if path.exists() else 0o644
        temporary = None
        try:
            with tempfile.NamedTemporaryFile(dir=path.parent, delete=False,
                                             prefix=".manifest-", suffix=".tmp") as stream:
                temporary = Path(stream.name)
                stream.write(expected)
                stream.flush()
            os.chmod(temporary, mode)
            os.replace(temporary, path)
        finally:
            if temporary is not None:
                temporary.unlink(missing_ok=True)


def validate_resource_manifest(repo):
    """Ensure the shipped rsrc manifest matches every canonical resource."""
    root = repo / PACKAGES["wsflow"] / "rsrc"
    manifest_path = root / "manifest.json"
    if not manifest_path.is_file() or manifest_path.is_symlink():
        raise ValueError(
            f"missing regular resource manifest: {manifest_path}; "
            f"regenerate with: {RESOURCE_MANIFEST_REGEN}"
        )
    try:
        payload = json.loads(manifest_path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as exc:
        raise ValueError(
            f"invalid resource manifest {manifest_path}: {exc}; "
            f"regenerate with: {RESOURCE_MANIFEST_REGEN}"
        ) from exc
    declared = payload.get("files") if isinstance(payload, dict) else None
    if not isinstance(declared, dict):
        raise ValueError(
            f"resource manifest {manifest_path} has no files map; "
            f"regenerate with: {RESOURCE_MANIFEST_REGEN}"
        )

    actual = resource_manifest_files(root)
    drift = []
    for name in sorted(set(actual) | set(declared)):
        if name not in declared:
            drift.append(f"missing manifest entry: {name}")
        elif name not in actual:
            drift.append(f"extra manifest entry: {name}")
        elif declared[name] != actual[name]:
            drift.append(
                f"hash mismatch: {name} (manifest {declared[name]!r}, "
                f"actual {actual[name]!r})"
            )
    if drift:
        raise ValueError(
            "shipped resource manifest is missing/stale/extra; "
            "regenerate with: "
            f"{RESOURCE_MANIFEST_REGEN}\n" + "\n".join(drift)
        )


def package_files(repo):
    result = {PLACEHOLDER: (json.dumps(PACKAGES, sort_keys=True, separators=(",", ":")) + "\n").encode()}
    result.update((name, path.read_bytes()) for name, path in package_input_paths(repo).items())
    return result


def inventory_bytes(files):
    payload = {"format": "ws-embedded-packages-v1", "files": {
        name: hashlib.sha256(data).hexdigest() for name, data in sorted(files.items())}}
    return (json.dumps(payload, sort_keys=True, separators=(",", ":")) + "\n").encode()


def generate(repo, output, check=False):
    validate_resource_manifest(repo)
    expected = package_files(repo)
    expected["inventory.json"] = inventory_bytes(expected)
    actual = {}
    if output.is_symlink():
        raise ValueError(f"generated output must not be a symlink: {output}")
    if output.exists():
        for path in output.rglob("*"):
            if path.is_symlink():
                actual[path.relative_to(output).as_posix()] = None
            elif path.is_file():
                actual[path.relative_to(output).as_posix()] = path.read_bytes()
    drift = sorted(name for name in expected.keys() | actual.keys()
                   if name not in expected or name not in actual or expected[name] != actual[name])
    if check:
        if drift:
            try:
                output_label = output.resolve().relative_to(repo.resolve()).as_posix()
            except ValueError:
                output_label = str(output)
            raise ValueError(
                f"embedded package assets missing/stale/extra in {output_label} "
                "(gitignored; may be stale after merging or switching branches, not necessarily your edits); "
                "regenerate with: python3 agents-plugin-tool/scripts/generate-package-assets.py\n"
                + "\n".join(drift)
            )
        return
    # Unchanged generation writes nothing, preserving source stamps and avoiding
    # antivirus scans of hundreds of unchanged assets on Windows.
    for name in drift:
        path = output / name
        if path.is_symlink():
            path.unlink()
        if name not in expected:
            path.unlink(missing_ok=True)
        else:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(expected[name])
    # Empty directories can make go:embed fail after a source deletion.
    if output.exists():
        for path in sorted(output.rglob("*"), reverse=True):
            if path.is_dir() and not path.is_symlink() and not any(path.iterdir()):
                path.rmdir()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--checkout", type=Path, default=Path(__file__).resolve().parents[2])
    parser.add_argument("--output", type=Path)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument("--check", action="store_true")
    modes.add_argument("--regen-manifest", action="store_true",
                       help="explicitly regenerate the resource manifest before embedding")
    parser.add_argument("--inventory", action="store_true")
    args = parser.parse_args()
    try:
        repo = args.checkout.resolve()
        if args.regen_manifest:
            regenerate_resource_manifest(repo)
        if args.inventory:
            sys.stdout.buffer.write(inventory_bytes(package_files(repo)))
        else:
            generate(repo, args.output or repo / "agents-plugin-tool/internal/wspackage/generated", args.check)
    except (OSError, ValueError) as exc:
        print(f"generate-package-assets: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
