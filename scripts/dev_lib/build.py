from __future__ import annotations


def configure_line_buffering(stream) -> None:
    """Flush each completed output line when the stream supports reconfigure."""
    reconfigure = getattr(stream, "reconfigure", None)
    if reconfigure is None:
        return
    try:
        reconfigure(line_buffering=True)
    except (AttributeError, OSError, TypeError, ValueError):
        # Test doubles and redirected streams supplied by callers may not
        # support changing buffering after construction.
        return


def load_launcher(dev):
    """Import the launcher module for its staging and cache-root helpers.

    Its main() is guarded by __name__, so importing runs no launch. Bytecode
    is not written: that would drop a __pycache__ into the shipped bin/.
    """
    dev.sys.dont_write_bytecode = True
    spec = dev.importlib.util.spec_from_file_location("ws_mcp_launcher", dev.LAUNCHER)
    if spec is None or spec.loader is None:
        raise RuntimeError(f"cannot load {dev.LAUNCHER}")
    module = dev.importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def binary_name(launcher) -> str:
    return "ws-mcp.exe" if launcher.host_os() == "windows" else "ws-mcp"


def build_local(dev, launcher, scratch):
    go = dev.shutil.which("go")
    if not go:
        raise RuntimeError("go is not on PATH")
    out = scratch / dev.binary_name(launcher)
    print(f"building locally: {dev.TOOL_DIR / 'cmd' / 'ws-mcp'}")
    launcher.generate_package_assets(dev.TOOL_DIR)
    identity = launcher.source_runtime_metadata(dev.TOOL_DIR)
    os_name = launcher.host_os()
    build_env = launcher.local_devenv_build_env(os_name)
    proc = dev.subprocess.run(
        [go, "build", "-trimpath", "-tags", "wsdev", "-o", str(out), "./cmd/ws-mcp"],
        cwd=str(dev.TOOL_DIR),
        env=build_env,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"go build exited {proc.returncode}")
    launcher.codesign_darwin_binary(out, os_name, build_env)
    launcher.write_runtime_metadata(out, identity)
    return out


def remote_available(dev) -> str | None:
    """None when the sys_lock remote can build; otherwise why it cannot."""
    if dev.os.name != "nt":
        return "sys_lock remotes are driven from the Windows host only"
    bash = dev.shutil.which("bash")
    if not bash or not dev.Path(dev.SYS_LOCK).is_file():
        return f"{dev.SYS_LOCK} or bash is not present"
    try:
        proc = dev.subprocess.run(
            [bash, dev.SYS_LOCK, "remote", "list"],
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=60,
            check=False,
        )
    except (OSError, dev.subprocess.SubprocessError) as exc:
        return f"sys_lock remote list failed: {exc}"
    if proc.returncode != 0 or dev.REMOTE not in proc.stdout.split():
        return f"remote {dev.REMOTE} is not listed by sys_lock"
    return None


def build_remote(dev, launcher, scratch):
    """Cross-build for this host on the sys_lock remote and fetch the binary back.

    The remote is Linux, so GOOS/GOARCH are this host's. The flags match the
    launcher's own source build (no ldflags) so the daemon reports the same
    source version as a launcher-built daemon, with one intentional
    divergence: dev builds (this and build_local) add `-tags wsdev`, which
    enables dev-only local Go cache and temp hygiene. The shipped launcher's
    own source build stays untagged, so a launcher-repaired daemon does not
    carry that mitigation until the next `scripts/dev.py rerun daemon`.
    This command builds only the daemon; Electron app packages use
    desktop's build:package script.
    """
    name = dev.binary_name(launcher)
    goos, goarch = launcher.host_os(), launcher.host_arch()
    remote_cmd = (
        "export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; "
        "cd agents-plugin-tool && node frontend/build.mjs --install && "
        "for module in companion-stage-window companion-clip-v2 "
        "companion-scene-engine companion-scene-colosseum companion-scene-moraine "
        "companion-state-machine companion-state-machine-bridge ws-view ws-view-classic; do "
        'bundle="internal/wsdashboard/assets/generated/$module.mjs"; '
        '[ -s "$bundle" ] || { echo "error: missing or empty frontend bundle: $bundle" >&2; exit 1; }; '
        "done && python3 scripts/generate-package-assets.py && mkdir -p dist-x && "
        f"CGO_ENABLED=0 GOOS={goos} GOARCH={goarch} go build -tags wsdev -o dist-x/{name} ./cmd/ws-mcp && "
        f"python3 scripts/write-runtime-metadata.py dist-x/{name}"
    )
    argv = [
        dev.shutil.which("bash") or "bash", dev.SYS_LOCK, "remote", dev.REMOTE, "run", "dev-rerun-daemon", str(dev.REMOTE_BUILD_MINUTES),
        # --sync wants the repo root as a Windows-style path; a subdirectory
        # fails with "sync source missing".
        "--sync", dev.REPO.as_posix(),
        "--fetch", f"{dev.REMOTE_DIST}/{name}={scratch.as_posix()}",
        "--fetch", f"{dev.REMOTE_DIST}/{name}.metadata.json={scratch.as_posix()}",
        "--", remote_cmd,
    ]
    print(f"building on {dev.REMOTE} for {goos}/{goarch}")
    proc = dev.subprocess.run(argv, check=False)
    if proc.returncode != 0:
        raise RuntimeError(f"remote build on {dev.REMOTE} exited {proc.returncode}")
    out = scratch / name
    if not out.is_file() or launcher.read_runtime_metadata(out) is None:
        raise RuntimeError(f"remote build succeeded but {out} and its valid metadata were not fetched")
    return out


def build_frontend(dev) -> None:
    """Compile the TypeScript frontend into the git-ignored assets/generated/.

    Runs before a local go build so the binary embeds current modules. Remote
    builds compile the frontend on the remote because sys_lock --sync excludes
    git-ignored generated output. Type checking stays out of this loop:
    `npm run verify` in agents-plugin-tool/frontend runs it, and CI always does.
    """
    node = dev.shutil.which("node")
    if not node:
        present = sorted(p.name for p in dev.GENERATED_DIR.glob("*.mjs"))
        if present:
            print(f"warning: node is not on PATH; skipping the frontend build, so the "
                  f"daemon embeds the last output ({', '.join(present)}) and may be stale")
        else:
            print("warning: node is not on PATH; skipping the frontend build, and no "
                  "generated module is present: the daemon embeds none")
        return
    proc = dev.subprocess.run([node, str(dev.FRONTEND_DIR / "build.mjs"), "--install"],
                              cwd=str(dev.FRONTEND_DIR), check=False)
    if proc.returncode != 0:
        raise RuntimeError(f"frontend build exited {proc.returncode}")


def default_go_cache(dev, env: dict):
    """GOCACHE without spawning `go env`: env override, else the platform default."""
    if env.get("GOCACHE"):
        return dev.Path(env["GOCACHE"])
    if dev.os.name == "nt":
        base = env.get("LOCALAPPDATA")
        return dev.Path(base) / "go-build" if base else None
    if dev.sys.platform == "darwin":
        home = env.get("HOME")
        return dev.Path(home) / "Library" / "Caches" / "go-build" if home else None
    base = env.get("XDG_CACHE_HOME") or (str(dev.Path(env["HOME"]) / ".cache") if env.get("HOME") else None)
    return dev.Path(base) / "go-build" if base else None


def prune_go_cache(dev, launcher=None) -> None:
    """Best-effort, non-fatal Go build cache prune (6h cooldown, 15 GB cap).

    Uses the build's own environment so both target the same GOCACHE. Inside
    the cooldown this is a single stat and spawns nothing.
    """
    script = dev.Path(dev.__file__).with_name("go-build-cache-prune.py")
    try:
        env = launcher.local_devenv_build_env(launcher.host_os()) if launcher else dict(dev.os.environ)
        cache = dev.default_go_cache(env)
        if cache is not None:
            try:
                if dev.time.time() - (cache / "ws-prune-stamp.txt").stat().st_mtime < dev.PRUNE_COOLDOWN_HOURS * 3600:
                    return
            except OSError:
                pass
        dev.subprocess.run(
            [dev.sys.executable, str(script), "--cooldown-hours", str(dev.PRUNE_COOLDOWN_HOURS), "--max-gb", "15",
             "--protect-hours", "3", "--quiet"],
            env=env, check=False, timeout=300,
        )
    except (OSError, dev.subprocess.SubprocessError) as exc:
        print(f"notice: go cache prune skipped: {exc}")


def build(dev, launcher, scratch, local: bool):
    dev.prune_go_cache(launcher)
    if not local:
        reason = dev.remote_available()
        if reason is None:
            return dev.build_remote(launcher, scratch)
        raise RuntimeError(
            f"remote build unavailable: {reason}; "
            "refusing silent local fallback (pass --local to build locally explicitly)"
        )
    dev.build_frontend()
    return dev.build_local(launcher, scratch)


def check_built(dev, launcher, built) -> None:
    """Print the build's version and whether the launcher's gate would accept it.

    A failed gate is a warning, not an error: the daemon does not apply it,
    but a launcher would refuse the same binary as a runtime.
    """
    identity = launcher.read_runtime_metadata(built)
    if identity is None:
        raise RuntimeError(f"built binary has no valid hash-bound metadata: {built}")
    print(f"built version: {identity['version']}")
    try:
        contract = launcher.read_runtime_contract(dev.RUNTIME_CONTRACT)
        accepted = launcher.runtime_capabilities_compatible(built, contract, allow_same_minor=True)
    except (Exception, SystemExit) as exc:
        print(f"warning: launcher compatibility gate could not be evaluated: {exc}", file=dev.sys.stderr)
        return
    print("launcher compatibility gate: " + ("accepted" if accepted else "REFUSED (launchers would reject this build as a runtime)"))


def describe(health: dict | None) -> str:
    if health is None:
        return "none running"
    return (
        f"version={health.get('version')} pid={health.get('pid')} "
        f"build_time={health.get('build_time')} content_hash={str(health.get('content_hash', ''))[:12]}"
    )


def current_health(launcher, daemon_dir, timeout: float = 3.0) -> tuple[dict | None, dict | None]:
    endpoint = launcher.read_daemon_endpoint(daemon_dir)
    if endpoint is None:
        return None, None
    try:
        return endpoint, launcher.daemon_health(int(endpoint["port"]), timeout)
    except launcher.DaemonHung as exc:
        raise RuntimeError(f"the running daemon is wedged: {exc}") from exc
