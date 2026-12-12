#!/usr/bin/env python3
"""Run isolated, real-version Companion config/launch/transfer probes.

Run from agents-plugin-tool: python3 scripts/check-companion-choice-compat.py
No revisions or extraction paths are accepted from the command line. Fixed local
tags and the current committed HEAD are archived into a retained temporary root.
No daemon, harness executable, network, real HOME, or checkout mutation is used.
The printed transcript/evidence paths survive both success and failure.

Continuity uses measured predecessor fields/history in a fresh fake Runner
session across processes. It exercises actual Ensure/checkpoint/visible-history
carry and stable runtime reopen, not cross-version session-store reattachment.
Storage is compared independently; no T2 reconstruction is inferred from it.
"""

import hashlib
import io
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time


OLD = {
    "v0.55.6": "583be53642",
    "v0.55.0": "e24298ef01",
    "v0.54.2": "f91686d7bc",
}
CALLER_TAGS = {
    "v0.54.0", "v0.54.1", "v0.54.1-canary.1", "v0.54.2",
    "v0.55.0", "v0.55.1", "v0.55.2", "v0.55.3", "v0.55.4",
    "v0.55.5", "v0.55.6",
}
TIER = "dashboard.companion_work_tier"
BINDING = "dashboard.companion_work_binding"
MODULE = Path(__file__).resolve().parents[1]
REPO = MODULE.parent
FIXTURES = MODULE / "scripts/testdata/companion-choice"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def digest(value):
    return hashlib.sha256(value).hexdigest()


def read_json(path):
    return json.loads(path.read_text())


def raw_members(document):
    """Return each JSON object value's exact source bytes (including spacing)."""
    decoder = json.JSONDecoder()
    position = len(document) - len(document.lstrip())
    require(document[position] == "{", "expected config JSON object")
    position += 1
    members = {}
    while True:
        while document[position].isspace():
            position += 1
        if document[position] == "}":
            return members
        key, position = decoder.raw_decode(document, position)
        while document[position].isspace():
            position += 1
        require(document[position] == ":", "missing config member delimiter")
        position += 1
        while document[position].isspace():
            position += 1
        start = position
        _, position = decoder.raw_decode(document, position)
        require(key not in members, "duplicate config member")
        members[key] = document[start:position]
        while document[position].isspace():
            position += 1
        if document[position] == ",":
            position += 1
        else:
            require(document[position] == "}", "invalid config object")


class Probe:
    def __init__(self):
        self.root = Path(tempfile.mkdtemp(prefix="companion-choice-compat-")).resolve()
        self.log = (self.root / "transcript.txt").open("w", encoding="utf-8", buffering=1)
        self.commands = []
        self.results = []
        self.refs = {}
        self.binaries = {}
        self.warnings = []
        self.skips = []
        print("Retained evidence: {}".format(self.root), flush=True)
        self.write("Required cases skipped: 0; unexpected warnings allowed: 0")

    def write(self, text):
        self.log.write(text + "\n")

    def run(self, args, cwd=REPO, env=None, binary=False, diagnostics=True):
        args = [str(x) for x in args]
        command = shlex.join(args)
        self.write("\n$ (cd {} && {})".format(shlex.quote(str(cwd)), command))
        # Record the complete sanitized environment for reproducibility. It
        # contains only purpose-built test values and the Go toolchain paths.
        if env is not None:
            self.write("env=" + json.dumps(env, sort_keys=True))
        start = time.monotonic()
        completed = subprocess.run(args, cwd=str(cwd), env=env, stdout=subprocess.PIPE,
                                   stderr=subprocess.PIPE, timeout=1200)
        elapsed = round(time.monotonic() - start, 3)
        stderr = completed.stderr.decode("utf-8", errors="replace")
        output = "" if binary else completed.stdout.decode("utf-8", errors="replace")
        logs = self.root / "commands"
        logs.mkdir(exist_ok=True)
        prefix = logs / "{:04d}".format(len(self.commands) + 1)
        Path(str(prefix) + ".command").write_text(command + "\n")
        Path(str(prefix) + ".log").write_bytes((b"" if binary else completed.stdout) + completed.stderr)
        Path(str(prefix) + ".exit").write_text(str(completed.returncode) + "\n")
        self.write(output.rstrip())
        self.write(stderr.rstrip())
        self.write("exit={} elapsed={}s".format(completed.returncode, elapsed))
        self.commands.append({"argv": args, "cwd": str(cwd), "exit": completed.returncode,
                              "elapsed_seconds": elapsed, "log": str(prefix) + ".log",
                              "exit_file": str(prefix) + ".exit",
                              "archive_sha256": digest(completed.stdout) if binary else None})
        require(completed.returncode == 0, "command failed (exit {}): {}; see transcript".format(completed.returncode, command))
        if diagnostics:
            self.warnings.extend(re.findall(r"(?im)^.*\bwarning\b.*$", output + stderr))
            self.skips.extend(re.findall(r"(?m)^--- SKIP:.*$", output + stderr))
            require(not self.warnings and not self.skips and "panic:" not in output + stderr,
                    "unexpected warning, skip or panic: {}; see transcript".format(command))
        return completed.stdout if binary else output

    def environment(self, label):
        base = self.root / "environments" / label
        env = {"PATH": os.environ.get("PATH", os.defpath), "LANG": "C", "LC_ALL": "C",
               "GOMAXPROCS": "2", "GOPROXY": "off", "GOSUMDB": "off", "GOWORK": "off",
               "GOTOOLCHAIN": "local", "CGO_ENABLED": "1"}
        env.update(self.go_inputs)
        for key, folder in {
            "HOME": "home", "XDG_CONFIG_HOME": "xdg-config", "XDG_CACHE_HOME": "xdg-cache",
            "XDG_DATA_HOME": "xdg-data", "TMPDIR": "tmp", "TMP": "tmp", "TEMP": "tmp",
            "WS_CONFIG_HOME": "ws-config", "WS_CACHE_HOME": "ws-cache",
            "WS_SHARD_LOG_DIR": "shard-logs",
        }.items():
            path = base / folder
            path.mkdir(parents=True, exist_ok=True)
            env[key] = str(path)
        for key in ("SystemRoot", "WINDIR"):
            if key in os.environ:
                env[key] = os.environ[key]
        return env

    def archive(self, label, commit):
        destination = self.root / "inputs" / label
        destination.mkdir(parents=True)
        paths = ["agents-plugin-tool", "agents-plugin-wsflow"]
        if label == "v0.54.2":
            # This tag's unmodified generator embeds both historical packages.
            paths.append("agents-plugin")
        raw = self.run(["git", "archive", "--format=tar", commit] + paths, binary=True)
        # git refs are fixed constants/HEAD resolved to commit IDs; extraction
        # nevertheless refuses traversal, links and special filesystem members.
        with tarfile.open(fileobj=io.BytesIO(raw), mode="r:") as archive:
            members = archive.getmembers()
            for member in members:
                path = Path(member.name)
                require(not path.is_absolute() and ".." not in path.parts,
                        "unsafe archive member")
                require(member.isdir() or member.isfile(), "non-regular archive member")
            archive.extractall(str(destination), members=members)
        return destination / "agents-plugin-tool"

    def overlay(self, module, label, current, transfer):
        mappings = {}
        pairs = [("backend.go", "internal/wsagent/companion_compat_fixture.go"),
                 ("runtime_test.go", "cmd/ws-mcp/companion_compat_probe_test.go"),
                 ("runtime-{}_test.go".format("current" if current else "old"),
                  "cmd/ws-mcp/companion_compat_version_test.go")]
        if current:
            pairs.append(("backend-current.go", "internal/wsagent/companion_compat_capability.go"))
        if transfer:
            pairs.extend([("transfer_test.go", "internal/wsconfigservice/companion_compat_probe_test.go"),
                          ("transfer-{}_test.go".format("current" if current else "old"),
                           "internal/wsconfigservice/companion_compat_version_test.go")])
        fixture_copy = self.root / "overlays" / label
        fixture_copy.mkdir(parents=True)
        for source, target in pairs:
            path = fixture_copy / source
            shutil.copyfile(str(FIXTURES / source), str(path))
            require(not (module / target).exists(), "overlay would replace historical source")
            mappings[str(module / target)] = str(path)
        overlay = fixture_copy / "overlay.json"
        overlay.write_text(json.dumps({"Replace": mappings}, indent=2) + "\n")
        return overlay

    def build(self, label, commit):
        current = label == "current"
        module = self.archive(label, commit)
        transfer = (module / "internal/wsconfigservice/transfer.go").is_file()
        require(transfer == (label != "v0.54.2"), "historical settings transfer inventory changed")
        overlay = self.overlay(module, label, current, transfer)
        env = self.environment(label + "-build")
        self.run([sys.executable, "scripts/generate-package-assets.py"], module, env)
        self.run([sys.executable, "scripts/generate-package-assets.py", "--check"], module, env)
        packages = [("runtime", "./cmd/ws-mcp")]
        if transfer:
            packages.append(("transfer", "./internal/wsconfigservice"))
        for kind, package in packages:
            binary = self.root / "binaries" / (label + "-" + kind)
            binary.parent.mkdir(exist_ok=True)
            self.run([self.go, "test", "-c", "-overlay", overlay, "-o", binary, package], module, env)
            self.binaries[(label, kind)] = (binary, module)
        print("Built isolated {} ({})".format(label, commit[:12]), flush=True)

    def invoke(self, label, action, case, model, kind="runtime", source=None):
        case.mkdir(parents=True, exist_ok=True)
        env = self.environment(label + "-run")
        env.update({"COMPAT_CASE": str(case), "COMPAT_ACTION": action, "COMPAT_MODEL": model})
        if source is not None:
            env["COMPAT_SOURCE"] = str(source)
        binary, module = self.binaries[(label, kind)]
        name = "TestCompanionChoiceCompatibility" + ("Transfer" if kind == "transfer" else "Probe")
        output = self.run([binary, "-test.v", "-test.count=1", "-test.timeout=60s", "-test.run=^" + name + "$"], module, env)
        require("--- PASS: " + name in output and "\nPASS\n" in output,
                "required fixture did not execute: " + name)

    def config(self, case):
        return read_json(case / "config/config.json")

    def pair(self, cfg):
        return {"marker": cfg["overrides"][TIER],
                "binding": cfg["structured_overrides"][BINDING]}

    def raw_pair(self, case):
        members = raw_members((case / "config/config.json").read_text())
        return {"marker": raw_members(members["overrides"])[TIER],
                "binding": raw_members(members["structured_overrides"])[BINDING]}

    def snapshot(self, case, name):
        cfg = self.config(case)
        (case / (name + ".json")).write_text(json.dumps(cfg, indent=2, sort_keys=True) + "\n")
        shutil.copyfile(str(case / "config/config.json"), str(case / (name + ".raw.json")))
        return cfg

    def matrix(self, tag, model):
        name = "harness-default" if model == "" else "concrete"
        case = self.root / "cases" / tag / name
        self.invoke(tag, "seed", case, model)
        populated = self.snapshot(case, "populated-old")
        self.invoke("current", "legacy", case, model)
        require(self.config(case) == populated, "new legacy read changed old bytes")
        physical = {"new_legacy_read_file_equal":
                    (case / "populated-old.raw.json").read_bytes() == (case / "config/config.json").read_bytes()}
        self.invoke("current", "save", case, model)
        saved = self.snapshot(case, "new-saved")
        pair = self.pair(saved)
        raw_pair = self.raw_pair(case)
        (case / "pair.json").write_text(json.dumps(pair, indent=2) + "\n")
        expected = {"harness": "werk", "provider": "local/compat", "model": model, "effort": "high"} if model else {
            "harness": "codex", "model": "", "effort": "high"}
        require({k: v for k, v in pair["binding"].items() if k != "pair_id"} == expected,
                "saved raw binding differs from selection")
        self.invoke(tag, "fallback", case, model)
        require(self.config(case) == saved, "old reader/Ensure modified config")
        physical["old_read_pair_equal"] = self.raw_pair(case) == raw_pair
        self.invoke(tag, "unrelated", case, model)
        rewritten = self.snapshot(case, "old-unrelated-write")
        require(self.pair(rewritten) == pair, "old rewrite lost exact marker/private sibling")
        physical["old_write_pair_equal"] = self.raw_pair(case) == raw_pair
        expected_cfg = json.loads(json.dumps(saved))
        expected_cfg["overrides"]["workflow.lang"] = "ko"
        require(rewritten == expected_cfg, "old writer modified unrelated siblings")
        self.invoke("current", "reopen", case, model)
        require(self.config(case) == rewritten, "new reopen rewrote retained config")
        physical["new_reopen_pair_equal"] = self.raw_pair(case) == raw_pair
        histories = [read_json(case / (name + ".json"))["history"] for name in
                     ("new-observed", "old-observed", "new-reopened")]
        visible = [[{key: row.get(key) for key in ("kind", "text", "origin", "truncated")}
                    for row in history] for history in histories]
        require(visible[0] == visible[1] == visible[2], "handoff changed visible conversation history")
        # Whitespace and physical ring names/timestamps are observations, not
        # additional compatibility requirements. The hard checks above compare
        # the full stored selection/siblings and visible ordered conversation.
        physical["history_metadata_equal"] = histories[0] == histories[1] == histories[2]
        (case / "physical-preservation.json").write_text(json.dumps(physical, indent=2) + "\n")
        self.snapshot(case, "new-reopen")
        if tag != "v0.54.2":
            self.invoke("current", "export", case, model, "transfer")
            for destination in (tag, "current", "current-second"):
                dest = case / ("import-" + destination)
                self.invoke(tag, "seed", dest, model)
                before_import = self.snapshot(dest, "before-import")
                target = "current" if destination.startswith("current") else tag
                self.invoke(target, "import", dest, model, "transfer", case)
                after_import = self.snapshot(dest, "after-import")
                if target == tag:
                    expect = json.loads(json.dumps(before_import))
                    expect["overrides"]["workflow.lang"] = "ko"
                    require(after_import == expect, "old import changed destination Brain/siblings")
            first = self.pair(self.config(case / "import-current"))
            second = self.pair(self.config(case / "import-current-second"))
            require(first["marker"] != second["marker"] and first["marker"] != pair["marker"],
                    "destination pair identifiers were not freshly minted")
        for action in ("change", "reset"):
            self.invoke(tag, action, case, model)
            scalar_changed = self.snapshot(case, "old-scalar-" + action)
            require(scalar_changed["structured_overrides"][BINDING] == pair["binding"],
                    "old scalar action damaged retained sibling")
            self.invoke("current", "disabled-" + action, case, model)
            self.invoke(tag, "restore", case, model)
            require(self.config(case) == rewritten, "exact marker restore did not recover identical persisted config")
            self.invoke("current", "active", case, model)
        result = {"tag": tag, "model": model, "status": "pass", "storage": "retained exact pair; no reconstruction",
                  "raw_pair_sha256": {key: digest(value.encode()) for key, value in raw_pair.items()},
                  "physical_preservation": physical,
                  "fallback": "real resolver/pickLaunchSpec/Ensure -> auto with reason",
                  "continuity": "measured predecessor -> real Ensure/checkpoint/ring carry/reopen/reuse in each direction",
                  "transfer": "unknown_key + applicable unrelated row; two fresh accepted destinations" if tag != "v0.54.2" else "not shipped in this tag"}
        self.results.append(result)
        self.write("CASE " + json.dumps(result, sort_keys=True))
        print("PASS {} {}".format(tag, name), flush=True)

    def source(self, label, path):
        return self.run(["git", "show", self.refs[label] + ":agents-plugin-tool/" + path], diagnostics=False)

    def evidence(self):
        source_path = self.root / "directional-source-evidence.txt"
        with source_path.open("w", encoding="utf-8") as report:
            # Function-level source excerpts retain line numbers even when
            # earlier declarations differ between tags.
            functions = {
                "internal/wsconfig/config.go": ["updateConfigFile", "normalizedTier"],
                "internal/wsconfig/preserve.go": ["preserveConfigMembers"],
                "internal/wsconfig/resolver.go": ["(r *Resolver) Set", "(r *Resolver) Unset"],
                "internal/wsagent/companion_tier.go": ["(r *Runner) ResolveCompanionTier", "(r *Runner) companionExplicitTier"],
                "cmd/ws-mcp/companion_tiers.go": ["(r *companionRuntime) resolveRole", "(r *companionRuntime) pickLaunchSpec"],
                "cmd/ws-mcp/companion_runtime.go": ["(r *companionRuntime) ensureBrainLocked", "(r *companionRuntime) launchWorkLocked"],
            }
            for label in self.refs:
                report.write("\n{} {}\n".format(label, self.refs[label]))
                for path, names in functions.items():
                    text = self.source(label, path)
                    for name in names:
                        match = re.search(r"(?m)^func " + re.escape(name) + r"\([^\n]*\n[\s\S]*?^}", text)
                        require(match is not None, "missing directional source function {}:{}".format(label, name))
                        line = text[:match.start()].count("\n") + 1
                        report.write("\n{}:{}\n".format(path, line))
                        report.write("\n".join("{}: {}".format(line + i, value) for i, value in enumerate(match.group().splitlines())) + "\n")
                paths = ["internal/wsconfig/config.go"]
                if label == "current":
                    paths.extend(["internal/wsconfig/companion_work.go", "internal/wsconfigservice/transfer_companion.go"])
                if label != "v0.54.2":
                    paths.extend(["internal/wsconfigservice/transfer.go", "internal/wsconfigservice/transfer_portability.go"])
                for path in paths:
                    text = self.source(label, path)
                    report.write("\nFull numbered reader/writer context {}\n".format(path))
                    report.write("\n".join("{}: {}".format(i, value) for i, value in enumerate(text.splitlines(), 1)) + "\n")
        print("Directional source evidence: {}".format(source_path), flush=True)

    def caller_comparison(self):
        tags = self.run(["git", "tag", "--contains", "049b88ccec", "-l", "v0.*"]).splitlines()
        require(CALLER_TAGS.issubset(tags), "a required historical caller tag is missing")
        self.write("Additional tags outside this bounded audit: " + json.dumps(sorted(set(tags) - CALLER_TAGS)))
        compared = []
        baseline = None
        for tag in tags:
            if tag not in CALLER_TAGS:
                continue
            companion = self.run(["git", "show", tag + ":agents-plugin-tool/internal/wsagent/companion_tier.go"], diagnostics=False)
            config = self.run(["git", "show", tag + ":agents-plugin-tool/internal/wsconfig/config.go"], diagnostics=False)
            dotted = re.search(r"(?m)^\tcase dotted:\n[\s\S]*?(?=^\tcase wsconfig.NormalizedTier)", companion)
            normalized = re.search(r"(?m)^func normalizedTier\([^\n]*\n[\s\S]*?^}", config)
            require(dotted is not None and normalized is not None, "missing old caller source")
            values = (dotted.group(), normalized.group())
            if baseline is None:
                baseline = values
            require(values == baseline, "old dotted or normalizedTier branch changed at " + tag)
            compared.append({"tag": tag, "commit": self.run(["git", "rev-parse", tag + "^{commit}"]).strip(),
                             "dotted_sha256": digest(values[0].encode()), "normalizedTier_sha256": digest(values[1].encode())})
        (self.root / "caller-tags.json").write_text(json.dumps(compared, indent=2) + "\n")
        print("PASS identical dotted/normalizedTier callers across {} tags".format(len(compared)), flush=True)

    def execute(self):
        self.go = shutil.which("go")
        require(self.go is not None, "Go executable unavailable")
        # Resolve existing Go tool inputs before changing HOME/XDG/WS roots.
        self.go_inputs = json.loads(self.run([self.go, "env", "-json", "GOMODCACHE", "GOCACHE", "GOPATH", "GOROOT"], MODULE))
        self.refs["current"] = self.run(["git", "rev-parse", "HEAD^{commit}"]).strip()
        for tag, prefix in OLD.items():
            commit = self.run(["git", "rev-parse", "--verify", "refs/tags/" + tag + "^{commit}"]).strip()
            require(commit.startswith(prefix), "historical tag moved: " + tag)
            self.refs[tag] = commit
        self.caller_comparison()
        self.evidence()
        for label, commit in self.refs.items():
            self.build(label, commit)
        for tag in OLD:
            for model in ("synthetic-direct", ""):
                self.matrix(tag, model)
        require(len(self.results) == 6, "incomplete required matrix")

    def finish(self, status, error=None):
        report = {"status": status, "refs": self.refs, "commands": self.commands, "cases": self.results,
                  "script_sha256": digest(Path(__file__).read_bytes()),
                  "fixtures_sha256": {path.name: digest(path.read_bytes()) for path in sorted(FIXTURES.glob("*.go"))},
                  "required_skips": self.skips, "unexpected_warnings": self.warnings, "error": error,
                  "required_cases": 6, "completed_cases": len(self.results),
                  "omitted": ["integrated package/build and stress checks batched to parent",
                              "historical HTTP probes already proven by parent",
                              "cross-version session-store reattachment; measured fresh fake predecessor used"]}
        (self.root / "summary.json").write_text(json.dumps(report, indent=2) + "\n")
        self.write("\n" + json.dumps({k: v for k, v in report.items() if k != "commands"}, sort_keys=True))
        self.log.close()
        print("{}: {}/6 completed required cases; {} skips; {} unexpected warnings; transcript: {}".format(
            status.upper(), len(self.results), len(self.skips), len(self.warnings), self.root / "transcript.txt"), flush=True)


def main():
    if len(sys.argv) != 1:
        print("usage: python3 scripts/check-companion-choice-compat.py (no arguments)", file=sys.stderr)
        return 2
    probe = Probe()
    try:
        probe.execute()
    except (RuntimeError, OSError, subprocess.TimeoutExpired, ValueError, tarfile.TarError) as error:
        probe.finish("fail", str(error))
        print("FAIL: {}".format(error), file=sys.stderr)
        return 1
    probe.finish("pass")
    return 0


if __name__ == "__main__":
    sys.exit(main())
