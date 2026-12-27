#!/usr/bin/env python3
"""Generate the consolidated third-party notices from checked-in metadata.

Outputs (byte-deterministic, UTF-8, LF only):
  THIRD_PARTY_NOTICES.md                                         (repo root)
  agents-plugin-tool/internal/wsdashboard/assets/third-party-notices.md.gz

Modes:
  (no flag)  regenerate both outputs from agents-plugin-tool/third_party/notices/
             and tracked repository files only: offline, no module cache.
  --check    offline drift guard (CI and release builds); exits non-zero and
             names every missing or drifted module, package, crate or file.
  --import   maintainer only, never in CI, still zero network: refresh
             registry.json and texts/ from the local Go module cache, the
             frontend node_modules and the local cargo registry, then
             regenerate. Fails naming any entry whose source is not cached.

Sources: every agents-plugin-tool/go.mod require entry plus the Go standard
library; the frontend/package-lock.json closure of the bare specifiers that
shipped frontend/src modules import; the desktop speech addon Cargo.lock
closure without build-only roots; the vendored license files listed in
policy.json; the code index grammar notices; a summary of the Pi SDK notices;
and the Electron/Chromium notice files Desktop distributions bundle.
"""
import argparse
import glob
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import struct
import subprocess
import sys
import tempfile
import tomllib
import zlib

TOOL = "agents-plugin-tool"
NOTICES_DIR = f"{TOOL}/third_party/notices"
REGISTRY = f"{NOTICES_DIR}/registry.json"
POLICY = f"{NOTICES_DIR}/policy.json"
TEXTS = f"{NOTICES_DIR}/texts"
OUT_MD = "THIRD_PARTY_NOTICES.md"
OUT_GZ = f"{TOOL}/internal/wsdashboard/assets/third-party-notices.md.gz"
GO_MOD = f"{TOOL}/go.mod"
FRONTEND_SRC = f"{TOOL}/frontend/src"
FRONTEND_LOCK = f"{TOOL}/frontend/package-lock.json"
FRONTEND_NODE_MODULES = f"{TOOL}/frontend/node_modules"
CARGO_TOML = f"{TOOL}/desktop/native/speech/Cargo.toml"
CARGO_LOCK = f"{TOOL}/desktop/native/speech/Cargo.lock"
CODEINDEX_NOTICES = f"{TOOL}/internal/wscodeindex/THIRD_PARTY_NOTICES"
PI_NOTICES = f"{TOOL}/internal/wspiruntime/sdk/NOTICES.txt.gz"
PI_PACKAGE = f"{TOOL}/internal/wspiruntime/sdk/package.json.gz"
DESKTOP_PACKAGE = f"{TOOL}/desktop/package.json"
LICENSE_SCAN_ROOT = f"{TOOL}/internal"

REGEN_CMD = "python3 agents-plugin-tool/scripts/generate-third-party-notices.py"
IMPORT_CMD = REGEN_CMD + " --import"
REGISTRY_FORMAT = "ws-third-party-notices-registry-v1"
POLICY_FORMAT = "ws-third-party-notices-policy-v1"
ECOSYSTEMS = ("go", "npm", "cargo")
RUST_STD = "std"
RUST_STD_SPDX = "MIT OR Apache-2.0"
RUST_STD_LICENSES = ("Apache-2.0.txt", "MIT.txt")
GZIP_HEADER = bytes.fromhex("1f8b08000000000002ff")

# Build-only frontend packages: reaching one from a shipped import is an error.
NPM_BUILD_ONLY = ("esbuild", "typescript", "@types/node")
# Type-declaration packages hold no code esbuild could bundle; never walked.
NPM_TYPES_SCOPE = "@types/"
LICENSE_FILE_RE = re.compile(r"(?i)^(licen[cs]e|copying|copyright|notice|unlicense|patents)")
NON_LICENSE_SUFFIXES = (".go", ".js", ".mjs", ".cjs", ".ts", ".rs", ".py", ".json", ".yml",
                        ".yaml", ".toml", ".sh", ".png", ".svg")
TRACKED_LICENSE_RE = re.compile(r"^(LICENSE|LICENCE|COPYING|OFL|NOTICE)")
TEST_ONLY_RE = re.compile(r"(\.test\.ts|\.d\.ts|-fixtures?\.ts|-fakes\.ts|-testing\.ts)$")
SOURCE_SUFFIXES = (".ts", ".tsx", ".mts", ".cts")
STATIC_IMPORT_RE = re.compile(
    r"^[ \t]*(?:import|export)\b(?![ \t]+type\b)[^;]*?\bfrom[ \t]*[\"']([^\"'\n]+)[\"']", re.M)
SIDE_EFFECT_IMPORT_RE = re.compile(r"^[ \t]*import[ \t]*[\"']([^\"'\n]+)[\"']", re.M)
DYNAMIC_IMPORT_RE = re.compile(r"\bimport[ \t]*\([ \t]*[\"']([^\"'\n]+)[\"'][ \t]*\)")
COPYRIGHT_RE = re.compile(
    r"^(?:Copyright\b(?![ \t]+(?i:license|notice|notices|holders?|holder\(s\)|owners?|and|statement|law)\b)"
    r"|COPYRIGHT[ \t]+(?:\(C\)|©|\d)|\([cC]\)[ \t]|©)")
COPYRIGHT_TEMPLATE_RE = re.compile(r"\[yyyy\]|\{yyyy\}|<year>|\[name of copyright owner\]|<copyright holders?>")


class Issues:
    """Collects failures; `needs_import` marks ones only --import can fix."""

    def __init__(self):
        self.items = []
        self.needs_import = False

    def add(self, message, needs_import=False):
        self.items.append(message)
        self.needs_import = self.needs_import or needs_import

    def __bool__(self):
        return bool(self.items)

    def report(self, stream=sys.stderr):
        for item in self.items:
            print("third-party notices: " + item, file=stream)
        if self.needs_import:
            print("third-party notices: refresh metadata from local caches (maintainer only, no network): "
                  + IMPORT_CMD, file=stream)
        print("third-party notices: regenerate with: " + REGEN_CMD, file=stream)


class Fatal(Exception):
    pass


def normalize_text(data, label):
    """Decode UTF-8 and normalize to LF with exactly one trailing newline."""
    try:
        text = data.decode("utf-8")
    except UnicodeDecodeError as exc:
        raise Fatal(f"{label} is not valid UTF-8: {exc}") from exc
    text = text.removeprefix("﻿").replace("\r\n", "\n").replace("\r", "\n")
    return text.rstrip("\n") + "\n"


def sha256(text):
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def read_repo_file(repo, rel):
    path = repo / rel
    if path.is_symlink() or not path.is_file():
        raise Fatal(f"missing regular file: {rel}")
    return path.read_bytes()


def copyright_lines(text):
    seen = []
    for line in text.split("\n"):
        line = line.strip()
        if COPYRIGHT_RE.match(line) and not COPYRIGHT_TEMPLATE_RE.search(line) and line not in seen:
            seen.append(line)
    return seen


def classify_license(text):
    """Return the SPDX ids a license file clearly contains (heuristic)."""
    flat = " ".join(text.split())
    found = []
    if "Apache License" in flat and "Version 2.0" in flat:
        found.append("Apache-2.0")
    if "Mozilla Public License" in flat and re.search(r"[Vv]ersion 2\.0", flat):
        found.append("MPL-2.0")
    if "Permission is hereby granted, free of charge" in flat:
        found.append("MIT")
    if "Redistribution and use in source and binary forms" in flat:
        found.append("BSD-3-Clause" if "endorse or promote" in flat else "BSD-2-Clause")
    if "Permission to use, copy, modify, and/or distribute this software for any purpose" in flat:
        found.append("ISC")
    if re.search(r"SIL OPEN FONT LICENSE Version 1\.1", flat, re.I):
        found.append("OFL-1.1")
    if "This is free and unencumbered software released into the public domain" in flat:
        found.append("Unlicense")
    return found


def fence(text):
    longest = max((len(run) for run in re.findall(r"`+", text)), default=0)
    return "`" * max(3, longest + 1)


def fenced(text, info="text"):
    mark = fence(text)
    return f"{mark}{info}\n{text}{mark}\n"


# ---------------------------------------------------------------- go.mod

def parse_go_mod(text):
    requires, replaces, toolchain, go_version = [], {}, None, None
    block = None
    for raw in text.split("\n"):
        line = raw.split("//", 1)[0].strip()
        if not line:
            continue
        if block:
            if line == ")":
                block = None
                continue
            directive, rest = block, line
        else:
            parts = line.split(None, 1)
            directive, rest = parts[0], parts[1] if len(parts) > 1 else ""
            if rest == "(":
                block = directive
                continue
        if directive == "require":
            fields = rest.split()
            if len(fields) != 2:
                raise Fatal(f"{GO_MOD}: cannot parse require line: {raw.strip()}")
            requires.append((fields[0], fields[1]))
        elif directive == "replace":
            left, sep, right = rest.partition("=>")
            if not sep:
                raise Fatal(f"{GO_MOD}: cannot parse replace line: {raw.strip()}")
            old, new = left.split(), right.split()
            replaces[(old[0], old[1] if len(old) > 1 else None)] = (new[0], new[1] if len(new) > 1 else None)
        elif directive == "toolchain":
            toolchain = rest.strip()
        elif directive == "go":
            go_version = rest.strip()
    stdlib = toolchain or (f"go{go_version}" if go_version else None)
    if not stdlib:
        raise Fatal(f"{GO_MOD}: no toolchain or go directive for the Go standard library version")
    return requires, replaces, stdlib


def go_items(repo):
    """Return (registry keys, local replaced modules) required by go.mod."""
    requires, replaces, stdlib = parse_go_mod(normalize_text(read_repo_file(repo, GO_MOD), GO_MOD))
    keys, local = [("std", stdlib)], []
    for path, version in requires:
        target = replaces.get((path, version)) or replaces.get((path, None))
        if target and target[0].startswith(("./", "../", "/")):
            rel = os.path.normpath(os.path.join(os.path.dirname(GO_MOD), target[0])).replace(os.sep, "/")
            local.append({"name": path, "version": version, "dir": rel})
        elif target:
            keys.append((target[0], target[1]))
        else:
            keys.append((path, version))
    return sorted(set(keys)), sorted(local, key=lambda m: m["name"])


# ---------------------------------------------------------------- frontend

def shipped_sources(repo):
    root = repo / FRONTEND_SRC
    if not root.is_dir():
        raise Fatal(f"missing frontend source directory: {FRONTEND_SRC}")
    for directory, dirs, files in os.walk(root):
        dirs[:] = sorted(d for d in dirs if d not in ("testing", "node_modules") and not d.startswith("."))
        for name in sorted(files):
            if not name.endswith(SOURCE_SUFFIXES) or TEST_ONLY_RE.search(name) or name.startswith("test-"):
                continue
            yield Path(directory) / name


def bare_package(specifier):
    if specifier.startswith((".", "/", "node:", "worker-source:")):
        return None
    parts = specifier.split("/")
    return "/".join(parts[:2]) if specifier.startswith("@") else parts[0]


def frontend_roots(repo):
    roots = {}
    for path in shipped_sources(repo):
        source = path.read_text(encoding="utf-8")
        rel = path.relative_to(repo).as_posix()
        for pattern in (STATIC_IMPORT_RE, SIDE_EFFECT_IMPORT_RE, DYNAMIC_IMPORT_RE):
            for match in pattern.finditer(source):
                name = bare_package(match.group(1))
                if name:
                    roots.setdefault(name, rel)
    return dict(sorted(roots.items()))


def lock_resolve(packages, origin, name):
    base = origin
    while True:
        key = (base + "/" if base else "") + "node_modules/" + name
        if key in packages:
            return key
        if not base:
            return None
        cut = base.rfind("/node_modules/")
        base = base[:cut] if cut >= 0 else ""


def lock_identity(packages, key):
    info = packages[key]
    return info.get("name") or key.rsplit("node_modules/", 1)[1], info.get("version")


def npm_items(repo, issues):
    """Return sorted {(name, version): lock key} for the shipped import closure."""
    roots = frontend_roots(repo)
    try:
        lock = json.loads(read_repo_file(repo, FRONTEND_LOCK))
    except ValueError as exc:
        raise Fatal(f"{FRONTEND_LOCK} is not valid JSON: {exc}") from exc
    if lock.get("lockfileVersion") != 3 or not isinstance(lock.get("packages"), dict):
        raise Fatal(f"{FRONTEND_LOCK}: expected lockfileVersion 3 with a packages map")
    packages = lock["packages"]
    stack, seen = [], set()
    for name, importer in roots.items():
        key = lock_resolve(packages, "", name)
        if key is None:
            issues.add(f"npm: bare import '{name}' in {importer} is not in {FRONTEND_LOCK}")
        else:
            stack.append(key)
    while stack:
        key = stack.pop()
        if key in seen:
            continue
        seen.add(key)
        info = packages[key]
        deps = dict(info.get("dependencies") or {})
        optional_peers = info.get("peerDependenciesMeta") or {}
        for peer in info.get("peerDependencies") or {}:
            if not (optional_peers.get(peer) or {}).get("optional"):
                deps[peer] = True
        optional = info.get("optionalDependencies") or {}
        for dep in sorted(set(deps) | set(optional)):
            if dep.startswith(NPM_TYPES_SCOPE) and dep not in NPM_BUILD_ONLY:
                continue
            target = lock_resolve(packages, key, dep)
            if target is None and dep in optional and dep not in deps:
                continue  # an optional dependency the lock omits was never installable
            if target is None:
                issues.add(f"npm: {key} depends on '{dep}', which {FRONTEND_LOCK} does not resolve")
            else:
                stack.append(target)
    result = {}
    for key in sorted(seen):
        name, version = lock_identity(packages, key)
        if name in NPM_BUILD_ONLY:
            issues.add(f"npm: build-only package {name} is reachable from shipped frontend imports ({key})")
            continue
        result[(name, version)] = key
    return dict(sorted(result.items())), roots, packages


# ---------------------------------------------------------------- cargo

def cargo_items(repo, issues):
    manifest = tomllib.loads(normalize_text(read_repo_file(repo, CARGO_TOML), CARGO_TOML))
    lock = tomllib.loads(normalize_text(read_repo_file(repo, CARGO_LOCK), CARGO_LOCK))
    root_name = manifest["package"]["name"]
    normal, pruned = set(manifest.get("dependencies") or {}), set()
    pruned |= set(manifest.get("build-dependencies") or {}) | set(manifest.get("dev-dependencies") or {})
    for target in (manifest.get("target") or {}).values():
        normal |= set(target.get("dependencies") or {})
        pruned |= set(target.get("build-dependencies") or {}) | set(target.get("dev-dependencies") or {})
    pruned -= normal
    by_name = {}
    for package in lock.get("package") or []:
        by_name.setdefault(package["name"], []).append(package)
    roots = [p for p in by_name.get(root_name, []) if "source" not in p]
    if len(roots) != 1:
        raise Fatal(f"{CARGO_LOCK}: cannot find the local root package {root_name}")

    def resolve(spec, owner):
        fields = spec.split()
        candidates = by_name.get(fields[0], [])
        if len(fields) > 1:
            candidates = [p for p in candidates if p["version"] == fields[1]]
        if len(candidates) != 1:
            issues.add(f"cargo: {owner} dependency '{spec}' does not resolve to one {CARGO_LOCK} package")
            return None
        return candidates[0]

    stack, seen = [roots[0]], {}
    while stack:
        package = stack.pop()
        ident = (package["name"], package["version"])
        if ident in seen:
            continue
        seen[ident] = package
        for spec in package.get("dependencies") or []:
            # Cargo.lock does not mark build edges: a crate the addon names
            # only under build/dev dependencies (napi-build) is pruned
            # wherever it appears, e.g. as napi's own build dependency too.
            if spec.split()[0] in pruned:
                continue
            target = resolve(spec, f"{package['name']} {package['version']}")
            if target is not None:
                stack.append(target)
    del seen[(roots[0]["name"], roots[0]["version"])]
    rust_version = (manifest["package"] or {}).get("rust-version")
    if not isinstance(rust_version, str) or not rust_version:
        raise Fatal(f"{CARGO_TOML}: no package.rust-version for the Rust standard library version")
    return sorted(set(seen) | {(RUST_STD, rust_version)}), sorted(pruned)


# ---------------------------------------------------------------- metadata

def load_json(repo, rel):
    try:
        return json.loads(normalize_text(read_repo_file(repo, rel), rel))
    except ValueError as exc:
        raise Fatal(f"{rel} is not valid JSON: {exc}") from exc


def load_policy(repo):
    policy = load_json(repo, POLICY)
    if policy.get("format") != POLICY_FORMAT:
        raise Fatal(f"{POLICY}: expected format {POLICY_FORMAT}")
    return policy


def load_registry(repo):
    if not (repo / REGISTRY).exists():
        return {"format": REGISTRY_FORMAT, **{eco: [] for eco in ECOSYSTEMS}}
    registry = load_json(repo, REGISTRY)
    if registry.get("format") != REGISTRY_FORMAT:
        raise Fatal(f"{REGISTRY}: expected format {REGISTRY_FORMAT}")
    return registry


def load_texts(repo, issues):
    texts = {}
    root = repo / TEXTS
    if root.is_dir():
        for path in sorted(root.iterdir()):
            rel = path.relative_to(repo).as_posix()
            if not path.name.endswith(".txt") or path.is_symlink() or not path.is_file():
                issues.add(f"unexpected entry in {TEXTS}: {rel}", needs_import=True)
                continue
            text = normalize_text(path.read_bytes(), rel)
            digest = path.name[:-4]
            if sha256(text) != digest:
                issues.add(f"license text {rel} does not match its content hash", needs_import=True)
                continue
            texts[digest] = text
    return texts


def required_items(repo, issues):
    go_keys, go_local = go_items(repo)
    npm, roots, _ = npm_items(repo, issues)
    cargo, pruned = cargo_items(repo, issues)
    return {
        "go": go_keys, "npm": list(npm), "cargo": cargo,
        "go_local": go_local, "npm_roots": roots, "npm_keys": npm, "cargo_pruned": pruned,
    }


def check_coverage(registry, required, texts, issues):
    """Match each required (ecosystem, name, version) against the registry."""
    entries = {}
    for eco in ECOSYSTEMS:
        indexed = {}
        for entry in registry.get(eco) or []:
            indexed[(entry["name"], entry["version"])] = entry
        wanted = set(required[eco])
        known_names = {}
        for name, version in indexed:
            known_names.setdefault(name, []).append(version)
        for name, version in sorted(wanted):
            if (name, version) in indexed:
                continue
            if name in known_names:
                issues.add(f"{eco}: {name} {version} has no notice metadata (registry has "
                           f"{', '.join(sorted(known_names[name]))}; upgraded?)", needs_import=True)
            else:
                issues.add(f"{eco}: {name} {version} has no notice metadata (new dependency?)", needs_import=True)
        for name, version in sorted(set(indexed) - wanted):
            issues.add(f"{eco}: stale registry entry {name} {version} is no longer required", needs_import=True)
        for key in sorted(wanted & set(indexed)):
            entry = indexed[key]
            for item in entry["files"]:
                if item["sha256"] not in texts:
                    issues.add(f"{eco}: {key[0]} {key[1]} license text {item['name']} "
                               f"({TEXTS}/{item['sha256']}.txt) is missing", needs_import=True)
        entries[eco] = [indexed[key] for key in sorted(wanted & set(indexed))]
    return entries


def tracked_license_files(repo, policy, issues):
    known = {item["path"] for item in policy["vendored"]} | {PI_NOTICES}
    root = repo / LICENSE_SCAN_ROOT
    found = []
    for directory, dirs, files in os.walk(root):
        dirs[:] = sorted(d for d in dirs if d not in ("node_modules", ".git"))
        for name in sorted(files):
            if TRACKED_LICENSE_RE.match(name):
                found.append((Path(directory) / name).relative_to(repo).as_posix())
    for rel in found:
        if rel not in known:
            issues.add(f"license file {rel} is not listed in {POLICY} 'vendored' (new vendored asset?)")
    for rel in sorted(known - set(found)):
        issues.add(f"listed license file {rel} is missing")


# ---------------------------------------------------------------- rendering

def local_go_modules(repo, local):
    result = []
    for module in local:
        directory = repo / module["dir"]
        files = []
        if directory.is_dir():
            for path in sorted(directory.iterdir()):
                if license_candidate(path):
                    rel = path.relative_to(repo).as_posix()
                    files.append({"name": path.name, "text": normalize_text(path.read_bytes(), rel)})
        if not files:
            raise Fatal(f"go: {module['name']} is replaced by {module['dir']}, which has no LICENSE file")
        spdx = sorted({ident for item in files for ident in classify_license(item["text"])})
        if not spdx:
            raise Fatal(f"go: cannot classify the license of {module['dir']}")
        provenance = f"{module['dir']}/PROVENANCE"
        result.append({**module, "files": files, "spdx": " AND ".join(spdx),
                       "copyright": [line for item in files for line in copyright_lines(item["text"])],
                       "provenance": provenance if (repo / provenance).is_file() else None})
    return result


def pi_summary(repo):
    raw = read_repo_file(repo, PI_NOTICES)
    try:
        text = normalize_text(gzip.decompress(raw), PI_NOTICES)
        package = json.loads(gzip.decompress(read_repo_file(repo, PI_PACKAGE)))
    except (OSError, ValueError, EOFError) as exc:
        raise Fatal(f"cannot read the Pi SDK notices: {exc}") from exc
    rows, head = [], []
    for line in text.split("\n"):
        match = re.match(r"^node_modules/(\S+)@(\S+) (.+)$", line)
        if match and "@" in match.group(0):
            name = match.group(1).rsplit("node_modules/", 1)[-1]
            rows.append((name, match.group(2), match.group(3).strip()))
        elif not rows:
            head.append(line)
    if not rows:
        raise Fatal(f"{PI_NOTICES}: no 'node_modules/<name>@<version> <license>' headers found")
    return {"package": package, "rows": sorted(set(rows)), "bytes": len(gzip.decompress(raw)),
            "sha256": hashlib.sha256(gzip.decompress(raw)).hexdigest(),
            "copyright": copyright_lines("\n".join(head))}


def table(header, rows):
    def cell(value):
        return str(value).replace("|", "\\|")
    out = ["| " + " | ".join(header) + " |", "|" + "|".join("---" for _ in header) + "|"]
    out += ["| " + " | ".join(cell(v) for v in row) + " |" for row in rows]
    return "\n".join(out) + "\n"


def text_id(digest):
    return "L-" + digest[:12]


def render(repo, policy, entries, texts, required):
    local = local_go_modules(repo, required["go_local"])
    pi = pi_summary(repo)
    desktop = json.loads(read_repo_file(repo, DESKTOP_PACKAGE))
    electron = (desktop.get("devDependencies") or {}).get("electron") or (desktop.get("dependencies") or {}).get("electron")
    if not electron:
        raise Fatal(f"{DESKTOP_PACKAGE}: no electron version")
    codeindex = normalize_text(read_repo_file(repo, CODEINDEX_NOTICES), CODEINDEX_NOTICES)
    vendored = []
    for item in sorted(policy["vendored"], key=lambda v: v["path"]):
        vendored.append({**item, "text": normalize_text(read_repo_file(repo, item["path"]), item["path"])})

    # Shared license texts, deduplicated by content hash.
    users = {}
    for module in local:
        for item in module["files"]:
            digest = sha256(item["text"])
            texts.setdefault(digest, item["text"])
            item["sha256"] = digest
            users.setdefault(digest, []).append(f"go {module['name']} {module['version']}")
    for eco in ECOSYSTEMS:
        for entry in entries[eco]:
            for item in entry["files"]:
                users.setdefault(item["sha256"], []).append(f"{eco} {entry['name']} {entry['version']}")

    go_rows = sorted([(e["name"], e["version"], e["spdx"]) for e in entries["go"]]
                     + [(m["name"], m["version"], m["spdx"]) for m in local])
    out = []
    w = out.append
    w("# Third-Party Software Notices\n\n")
    w("Werkschaft is licensed under the Apache License, Version 2.0 (see `LICENSE`).\n"
      "Its distributions (the `ws-mcp` binary with its embedded dashboard and\n"
      "whiteboard assets, and the Werkschaft Desktop app) include the third-party\n"
      "software and data listed below, each under its own license terms. Section 4\n"
      "includes the Earth climate data notice with links to its license terms. The\n"
      "Pi SDK licenses ship beside the SDK as described in section 6. All other\n"
      "license texts are reproduced here.\n\n")
    w("Generated by `agents-plugin-tool/scripts/generate-third-party-notices.py` from\n"
      "checked-in metadata in `agents-plugin-tool/third_party/notices/`. DO NOT EDIT.\n"
      f"Regenerate with: `{REGEN_CMD}`\n\n")
    w("## Contents\n\n")
    w(f"1. Go modules (ws-mcp): {len(go_rows)}\n")
    w(f"2. Frontend packages (dashboard bundle): {len(entries['npm'])}\n")
    w(f"3. Rust crates (Desktop speech addon): {len(entries['cargo'])}\n")
    w(f"4. Vendored dashboard and whiteboard assets: {len(vendored)}\n")
    w("5. Code index grammars\n")
    w(f"6. Pi SDK: {len(pi['rows'])} bundled packages\n")
    w(f"7. Electron and Chromium (Desktop app): Electron {electron}\n")
    w(f"8. License texts: {len(users)}\n\n")

    def package_entry(eco, entry, note=None):
        w(f"### {entry['name']} {entry['version']}\n\n")
        w(f"- Ecosystem: {eco}\n- License: {entry['spdx']}\n")
        for item in entry["files"]:
            w(f"- License text: {text_id(item['sha256'])} ({item['name']})\n")
        for line in [note, entry.get("note")]:
            if line:
                w(f"- Note: {line}\n")
        w("\n")
        if entry.get("copyright"):
            w(fenced("\n".join(entry["copyright"]) + "\n"))
            w("\n")
        elif entry.get("attribution"):
            w("No copyright line is asserted by the license text; package metadata names:\n\n")
            w(fenced("\n".join(entry["attribution"]) + "\n"))
            w("\n")

    w("## 1. Go modules (ws-mcp)\n\n")
    w("Every module required by `agents-plugin-tool/go.mod` (direct and indirect) and\n"
      "the Go standard library and runtime (`std`, at the `go.mod` toolchain version).\n"
      "Some modules may not be linked into every binary; all are listed.\n\n")
    w(table(("Module", "Version", "License"), go_rows))
    w("\n")
    go_all = [(e["name"], "registry", e) for e in entries["go"]] + [(m["name"], "local", m) for m in local]
    for _, kind, entry in sorted(go_all, key=lambda t: (t[0], t[2]["version"])):
        if kind == "local":
            note = (f"Replaced in go.mod by `{entry['dir']}`, a selected MIT subset of the "
                    "module's grammars/runtime package")
            if entry["provenance"]:
                note += f"; provenance: `{entry['provenance']}`"
            note += ". Grammar-derived scanners in it are covered in section 5."
            package_entry("go", entry, note)
        else:
            package_entry("go", entry)

    w("## 2. Frontend packages (dashboard bundle)\n\n")
    w("The `agents-plugin-tool/frontend/package-lock.json` closure of the packages\n"
      "shipped `frontend/src` modules import (" + ", ".join(f"`{r}`" for r in required["npm_roots"]) + ").\n"
      "Build-only tools (esbuild, TypeScript) and type-declaration-only `@types/*`\n"
      "packages are not bundled and not listed.\n\n")
    w(table(("Package", "Version", "License"), [(e["name"], e["version"], e["spdx"]) for e in entries["npm"]]))
    w("\n")
    for entry in entries["npm"]:
        package_entry("npm", entry)

    w("## 3. Rust crates (Desktop speech addon)\n\n")
    w("The `agents-plugin-tool/desktop/native/speech/Cargo.lock` closure of\n"
      "`werkschaft-speech.node`, across all target platforms, including proc-macro\n"
      "crates, plus the Rust standard library (`std`, at the addon's `rust-version`). The build-only crates the addon's `Cargo.toml` names under build or dev\n"
      "dependencies (" + ", ".join(f"`{c}`" for c in required["cargo_pruned"]) + ") and crates reachable only\n"
      "through them are not linked into the addon and not listed.\n\n")
    w(table(("Crate", "Version", "License"), [(e["name"], e["version"], e["spdx"]) for e in entries["cargo"]]))
    w("\n")
    for entry in entries["cargo"]:
        package_entry("cargo", entry)

    w("## 4. Vendored dashboard and whiteboard assets\n\n")
    w("License files and data notices shipped beside vendored assets, reproduced\n"
      "verbatim. A data notice links license terms and records its data versions\n"
      "itself. For the other assets, the vendored version of each is recorded in the\n"
      "`README.md` beside its license file.\n\n")
    w(table(("Component", "License", "License file"),
            [(v["component"], v["spdx"], v["path"]) for v in vendored]))
    w("\n")
    for item in vendored:
        w(f"### {item['path']}\n\n")
        w(f"- Component: {item['component']}\n- License: {item['spdx']}\n")
        if item.get("covers"):
            w(f"- Covers: `{item['covers']}`\n")
        if item.get("note"):
            w(f"- Note: {item['note']}\n")
        w("\n")
        w(fenced(item["text"]))
        w("\n")

    w("## 5. Code index grammars\n\n")
    w("`ws-mcp` statically links the external scanners in\n"
      "`agents-plugin-tool/third_party/gotreesitter-runtime`, derived from the\n"
      "tree-sitter grammars below; the code index grammar pack covers the same\n"
      "grammars. Their notices are reproduced verbatim from\n"
      f"`{CODEINDEX_NOTICES}`.\n\n")
    w(f"### {CODEINDEX_NOTICES}\n\n")
    w(fenced(codeindex))
    w("\n")

    package = pi["package"]
    w("## 6. Pi SDK\n\n")
    w(f"`ws-mcp` embeds the Pi SDK bundle `{package.get('name')}` {package.get('version')}\n"
      f"({package.get('license')}) and the {len(pi['rows'])} npm packages bundled into it,\n"
      "listed below. The complete license texts of the Pi SDK and of each bundled\n"
      f"package ({pi['bytes']} bytes, SHA-256 `{pi['sha256']}`) ship inside\n"
      f"`ws-mcp` as `{PI_NOTICES}` and are written, unmodified, as\n"
      "`NOTICES.txt` into the Pi runtime cache directory\n"
      "(`<cache root>/runtimes/pi-sdk/<bundle id>/NOTICES.txt`, where the cache root is\n"
      "`$WS_CACHE_HOME` or `~/.cache/ws@kang-sw-devenv`) when the Pi runtime is first\n"
      "prepared.\n\n")
    if pi["copyright"]:
        w(fenced("\n".join(pi["copyright"]) + "\n"))
        w("\n")
    w(table(("Package", "Version", "License"), pi["rows"]))
    w("\n")

    w("## 7. Electron and Chromium (Desktop app)\n\n")
    w(f"The Werkschaft Desktop app is built on Electron {electron} (MIT License), which\n"
      "includes Chromium and other open-source components. Every Desktop distribution\n"
      "bundles Electron's license and the licenses of Chromium and its third-party\n"
      "components (`LICENSES.chromium.html`). On macOS both are in\n"
      "`Werkschaft.app/Contents/Resources/`, with Electron's license renamed to\n"
      "`LICENSE.electron` beside Werkschaft's own `LICENSE`. On Windows and Linux\n"
      "they are in the application root directory as `LICENSE` and\n"
      "`LICENSES.chromium.html`.\n\n")

    w("## 8. License texts\n\n")
    w("License texts shared by the entries above, deduplicated by content and\n"
      "identified by the first 12 hex digits of their SHA-256.\n\n")
    for digest in sorted(users):
        w(f"### {text_id(digest)}\n\n")
        w("Used by: " + ", ".join(sorted(set(users[digest]))) + "\n\n")
        w(fenced(texts[digest]))
        w("\n")
    return "".join(out).rstrip("\n") + "\n"


def split_sections(text):
    """Split markdown into {heading: body}, ignoring headings inside fences."""
    sections, order = {}, []
    heading, buffer, open_fence = "(preamble)", [], None
    for line in text.split("\n"):
        if open_fence:
            if re.fullmatch(r"`{%d,}\s*" % len(open_fence), line):
                open_fence = None
        else:
            match = re.match(r"^(`{3,})", line)
            if match:
                open_fence = match.group(1)
            elif re.match(r"^#{1,3} ", line):
                sections[heading] = "\n".join(buffer)
                order.append(heading)
                heading, buffer = line, []
        buffer.append(line)
    sections[heading] = "\n".join(buffer)
    order.append(heading)
    return sections, order


def gzip_bytes(data):
    out = gzip.compress(data, compresslevel=9, mtime=0)
    if out[:10] != GZIP_HEADER:
        out = GZIP_HEADER + out[10:]
    return out


def gzip_problem(raw, expected):
    """Semantic check: fixed header, exact payload, CRC and ISIZE trailer."""
    if raw[:10] != GZIP_HEADER:
        return f"header {raw[:10].hex()} != {GZIP_HEADER.hex()} (mtime 0, no FNAME, OS 255)"
    inflater = zlib.decompressobj(-zlib.MAX_WBITS)
    try:
        payload = inflater.decompress(raw[10:]) + inflater.flush()
    except zlib.error as exc:
        return f"deflate stream is corrupt: {exc}"
    trailer = inflater.unused_data
    if not inflater.eof or len(trailer) != 8:
        return "truncated stream or trailing data after the gzip member"
    crc, isize = struct.unpack("<II", trailer)
    if crc != zlib.crc32(payload) or isize != len(payload) % (1 << 32):
        return "CRC32/ISIZE trailer does not match the payload"
    if payload != expected:
        return f"decompresses to different content than {OUT_MD}"
    return None


# ---------------------------------------------------------------- generate/check

def build(repo, issues):
    policy = load_policy(repo)
    registry = load_registry(repo)
    texts = load_texts(repo, issues)
    required = required_items(repo, issues)
    entries = check_coverage(registry, required, texts, issues)
    tracked_license_files(repo, policy, issues)
    if issues:
        return None
    return render(repo, policy, entries, texts, required).encode("utf-8")


def compare_markdown(actual, expected, issues):
    want, want_order = split_sections(expected.decode("utf-8"))
    try:
        have, _ = split_sections(actual.decode("utf-8"))
    except UnicodeDecodeError:
        have = {}
    issues.add(f"{OUT_MD} is out of date")
    for heading in want_order:
        if heading not in have:
            issues.add(f"{OUT_MD}: missing section '{heading}'")
        elif have[heading] != want[heading]:
            issues.add(f"{OUT_MD}: stale section '{heading}' (its source changed or the file was edited)")
    for heading in sorted(set(have) - set(want)):
        issues.add(f"{OUT_MD}: unexpected section '{heading}'")


def generate(repo, check=False):
    issues = Issues()
    try:
        expected = build(repo, issues)
    except Fatal as exc:
        issues.add(str(exc))
        expected = None
    if expected is None:
        return issues
    md_path, gz_path = repo / OUT_MD, repo / OUT_GZ
    actual = md_path.read_bytes() if md_path.is_file() and not md_path.is_symlink() else None
    if check:
        if actual is None:
            issues.add(f"{OUT_MD} is missing")
        elif actual != expected:
            compare_markdown(actual, expected, issues)
        if not gz_path.is_file() or gz_path.is_symlink():
            issues.add(f"{OUT_GZ} is missing")
        else:
            problem = gzip_problem(gz_path.read_bytes(), expected)
            if problem:
                issues.add(f"{OUT_GZ}: {problem}")
        return issues
    if actual != expected:
        write_atomic(md_path, expected)
    if not gz_path.is_file() or gzip_problem(gz_path.read_bytes(), expected):
        write_atomic(gz_path, gzip_bytes(expected))
    return issues


def write_atomic(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(dir=path.parent, delete=False, prefix=".notices-", suffix=".tmp") as stream:
            temporary = Path(stream.name)
            stream.write(data)
        os.chmod(temporary, 0o644)
        os.replace(temporary, path)
        temporary = None
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)


# ---------------------------------------------------------------- import

def license_candidate(path):
    name = path.name
    return (path.is_file() and not path.is_symlink() and LICENSE_FILE_RE.match(name)
            and not name.lower().endswith(NON_LICENSE_SUFFIXES))


def go_escape(value):
    return re.sub(r"[A-Z]", lambda m: "!" + m.group().lower(), value)


def go_env(name):
    try:
        return subprocess.run(["go", "env", name], check=True, capture_output=True, text=True).stdout.strip()
    except (OSError, subprocess.CalledProcessError) as exc:
        raise Fatal(f"--import needs `go env {name}` (offline): {exc}") from exc


def stdlib_dir(gomodcache, goroot, version, goversion):
    for directory in sorted(glob.glob(os.path.join(glob.escape(gomodcache), "golang.org",
                                                   f"toolchain@v0.0.1-{glob.escape(version)}.*"))):
        if os.path.isfile(os.path.join(directory, "LICENSE")):
            return Path(directory)
    if goroot and goversion == version and os.path.isfile(os.path.join(goroot, "LICENSE")):
        return Path(goroot)
    return None


def rust_sysroot(override=None):
    if override:
        return Path(override)
    try:
        return Path(subprocess.run(["rustc", "--print", "sysroot"], check=True, capture_output=True,
                                   text=True).stdout.strip())
    except (OSError, subprocess.CalledProcessError) as exc:
        raise Fatal(f"--import needs `rustc --print sysroot` (offline): {exc}") from exc


def collect_files(directory, label, override, repo, issues):
    """Return ([(name, text)], override_used) for a cached package.

    A reviewed override applies only when the cached package ships no
    license file; the importer never guesses a license text.
    """
    local = [p for p in sorted(directory.iterdir()) if license_candidate(p)]
    if local:
        return [(p.name, normalize_text(p.read_bytes(), str(p))) for p in local], False
    if not override:
        issues.add(f"{label}: no license file in {directory}; add a reviewed override to {POLICY} "
                   "'no_license_file' (never guess)")
        return None, False
    files = []
    for rel in override["texts"]:
        source = f"{NOTICES_DIR}/{rel}"
        files.append((os.path.basename(rel), normalize_text(read_repo_file(repo, source), source)))
    return files, True


def make_entry(name, version, spdx, files, attribution, note):
    entry = {"name": name, "version": version, "spdx": spdx,
             "files": [{"name": file_name, "sha256": sha256(text)} for file_name, text in files],
             "copyright": [line for _, text in files for line in copyright_lines(text)]}
    if not entry["copyright"] and attribution:
        entry["attribution"] = attribution
    if note:
        entry["note"] = note
    return entry


def import_metadata(repo, gomodcache=None, goroot=None, cargo_home=None, sysroot=None):
    issues = Issues()
    try:
        policy = load_policy(repo)
        required = required_items(repo, issues)
    except Fatal as exc:
        issues.add(str(exc))
        return issues
    if issues:
        return issues
    overrides = policy.get("no_license_file") or {}
    spdx_overrides = policy.get("spdx") or {}
    used_overrides, used_spdx = set(), set()
    registry = {"format": REGISTRY_FORMAT, **{eco: [] for eco in ECOSYSTEMS}}
    texts = {}

    def add(eco, name, version, spdx, directory, label, attribution):
        key = f"{eco}:{name}"
        files, overridden = collect_files(directory, label, overrides.get(key), repo, issues)
        if files is None:
            return
        if overridden:
            used_overrides.add(key)
        for _, text in files:
            texts[sha256(text)] = text
        note = overrides[key]["note"] if overridden else None
        registry[eco].append(make_entry(name, version, spdx, files, attribution, note))

    def declared_spdx(key, *candidates):
        if key in spdx_overrides:
            used_spdx.add(key)
            return spdx_overrides[key]
        return next((c for c in candidates if isinstance(c, str) and c), None)

    try:
        # Go modules and the standard library.
        gomodcache = gomodcache or os.environ.get("GOMODCACHE") or go_env("GOMODCACHE")
        goroot = goroot if goroot is not None else go_env("GOROOT")
        goversion = go_env("GOVERSION") if goroot else ""
        for name, version in required["go"]:
            key = f"go:{name}"
            if name == "std":
                directory = stdlib_dir(gomodcache, goroot, version, goversion)
                label = f"go std {version}"
                if directory is None:
                    issues.add(f"{label}: LICENSE not found in {gomodcache}/golang.org/"
                               f"toolchain@v0.0.1-{version}.* or a matching GOROOT")
                    continue
            else:
                directory = Path(gomodcache) / f"{go_escape(name)}@{go_escape(version)}"
                label = f"go {name} {version}"
                if not directory.is_dir():
                    issues.add(f"{label}: not in the module cache {gomodcache} "
                               f"(bootstrap with: go mod download {name}@{version})")
                    continue
            spdx = declared_spdx(key)
            if spdx is None:
                ids, ambiguous = set(), []
                for path in sorted(directory.iterdir()):
                    if not license_candidate(path):
                        continue
                    found = classify_license(normalize_text(path.read_bytes(), str(path)))
                    if len(found) == 1:
                        ids.update(found)
                    elif found or path.name.upper() != "PATENTS":
                        ambiguous.append(path.name)
                if ambiguous or not ids:
                    issues.add(f"{label}: cannot classify {', '.join(ambiguous) or 'its license'}; "
                               f"add its SPDX expression to {POLICY} 'spdx' as \"{key}\"")
                    continue
                spdx = " AND ".join(sorted(ids))
            add("go", name, version, spdx, directory, label, [])

        # Frontend packages.
        packages = json.loads(read_repo_file(repo, FRONTEND_LOCK))["packages"]
        for (name, version), lock_key in required["npm_keys"].items():
            label = f"npm {name} {version}"
            directory = repo / FRONTEND_NODE_MODULES / lock_key.removeprefix("node_modules/")
            manifest_path = directory / "package.json"
            if not manifest_path.is_file():
                issues.add(f"{label}: not installed at {directory} "
                           "(run: node agents-plugin-tool/frontend/build.mjs --install)")
                continue
            manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
            if manifest.get("version") != version:
                issues.add(f"{label}: installed version {manifest.get('version')} differs from the lock")
                continue
            spdx = declared_spdx(f"npm:{name}", packages[lock_key].get("license"), manifest.get("license"))
            if not spdx:
                issues.add(f"{label}: no SPDX license; add one to {POLICY} 'spdx' as \"npm:{name}\"")
                continue
            author = manifest.get("author")
            if isinstance(author, dict):
                author = " ".join(v for v in (author.get("name"),
                                              f"<{author['email']}>" if author.get("email") else None) if v)
            add("npm", name, version, spdx, directory, label, [author] if isinstance(author, str) and author else [])

        # Speech addon crates.
        cargo_home = Path(cargo_home or os.environ.get("CARGO_HOME") or Path.home() / ".cargo")
        sources = sorted(p for p in (cargo_home / "registry" / "src").glob("*") if p.is_dir())
        for name, version in required["cargo"]:
            label = f"cargo {name} {version}"
            if name == RUST_STD:
                licenses = rust_sysroot(sysroot) / "share" / "doc" / "rust" / "licenses"
                files = []
                for file_name in RUST_STD_LICENSES:
                    path = licenses / file_name
                    if not path.is_file():
                        issues.add(f"{label}: {path} not found (use --rust-sysroot or install the Rust toolchain)")
                        break
                    files.append((file_name, normalize_text(path.read_bytes(), str(path))))
                else:
                    for _, text in files:
                        texts[sha256(text)] = text
                    entry = make_entry(name, version, RUST_STD_SPDX, files, ["The Rust Project Developers"],
                                       "Rust standard library (std, core, alloc), at the speech addon's rust-version")
                    # The sysroot ships the generic MIT/Apache texts; their template lines are not attributions.
                    entry["copyright"] = []
                    entry["attribution"] = ["The Rust Project Developers"]
                    registry["cargo"].append(entry)
                continue
            directory = next((s / f"{name}-{version}" for s in sources if (s / f"{name}-{version}").is_dir()), None)
            if directory is None:
                issues.add(f"{label}: not in the local cargo registry {cargo_home}/registry/src/*/ "
                           "(run cargo fetch in agents-plugin-tool/desktop/native/speech)")
                continue
            crate = tomllib.loads((directory / "Cargo.toml").read_text(encoding="utf-8")).get("package", {})
            if crate.get("version") != version:
                issues.add(f"{label}: cached Cargo.toml version {crate.get('version')} differs")
                continue
            spdx = declared_spdx(f"cargo:{name}", crate.get("license"))
            if not spdx:
                issues.add(f"{label}: no SPDX license; add one to {POLICY} 'spdx' as \"cargo:{name}\"")
                continue
            authors = [a for a in crate.get("authors") or [] if isinstance(a, str)]
            add("cargo", name, version, spdx, directory, label, authors)
    except (Fatal, OSError, ValueError) as exc:
        issues.add(str(exc))
    for key in sorted(set(overrides) - used_overrides):
        issues.add(f"{POLICY}: 'no_license_file' override {key} is unused; remove it")
    for key in sorted(set(spdx_overrides) - used_spdx):
        issues.add(f"{POLICY}: 'spdx' override {key} is unused; remove it")
    if issues:
        return issues
    for eco in ECOSYSTEMS:
        registry[eco].sort(key=lambda e: (e["name"], e["version"]))
    text_dir = repo / TEXTS
    text_dir.mkdir(parents=True, exist_ok=True)
    for path in sorted(text_dir.iterdir()):
        if not path.name.endswith(".txt") or path.name[:-4] not in texts:
            path.unlink()
    for digest, text in sorted(texts.items()):
        path = text_dir / f"{digest}.txt"
        if not path.is_file() or path.read_bytes() != text.encode("utf-8"):
            write_atomic(path, text.encode("utf-8"))
    data = (json.dumps(registry, indent=2, ensure_ascii=False, sort_keys=True) + "\n").encode("utf-8")
    if not (repo / REGISTRY).is_file() or (repo / REGISTRY).read_bytes() != data:
        write_atomic(repo / REGISTRY, data)
    return generate(repo)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--checkout", type=Path, default=Path(__file__).resolve().parents[2])
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--check", action="store_true", help="verify only (offline); never writes")
    mode.add_argument("--import", dest="import_", action="store_true",
                      help="maintainer only: refresh metadata from local caches, then regenerate")
    parser.add_argument("--gomodcache", help="--import: Go module cache (default: go env GOMODCACHE)")
    parser.add_argument("--goroot", help="--import: GOROOT fallback for the stdlib LICENSE")
    parser.add_argument("--rust-sysroot", help="--import: Rust sysroot for the std licenses (default: rustc --print sysroot)")
    parser.add_argument("--cargo-home", help="--import: cargo home (default: $CARGO_HOME or ~/.cargo)")
    args = parser.parse_args()
    repo = args.checkout.resolve()
    if args.import_:
        issues = import_metadata(repo, args.gomodcache, args.goroot, args.cargo_home, args.rust_sysroot)
    else:
        issues = generate(repo, check=args.check)
    if issues:
        issues.report()
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
