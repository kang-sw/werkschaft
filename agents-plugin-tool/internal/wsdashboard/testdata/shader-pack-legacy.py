"""Capture the historical and current Left hosts in place, restoring in finally."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[4]
BASE = "0ac3a1b9b"
SOURCE = "agents-plugin-tool/frontend/src"
ASSETS = "agents-plugin-tool/internal/wsdashboard/assets"
PAGES = "agents-plugin-tool/internal/wsdashboard/pages.go"


def run(*args, **kw):
    subprocess.run(args, cwd=ROOT, check=True, **kw)


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT)


def main():
    # Leave locally authored acceptance harnesses untracked until the historical
    # pass completes. Refuse tracked WIP so checkout HEAD cannot erase it.
    if git("diff", "--name-only").strip() or git("diff", "--cached", "--name-only").strip():
        raise RuntimeError("commit or set aside tracked edits before historical capture")
    changes = []
    for row in git("diff", "--name-status", BASE+"..HEAD", "--", SOURCE, ASSETS, PAGES).decode().splitlines():
        status, name = row.split("\t")
        if name.startswith(ASSETS) and not name.endswith((".js", ".css")):
            continue
        changes.append((status, name))
    env = dict(os.environ)
    env.setdefault("WS_SHADER_VISUAL_DIR", tempfile.mkdtemp(prefix="shader-legacy-"))
    print("Capture directory:", env["WS_SHADER_VISUAL_DIR"], flush=True)
    command = ["go", "test", "./internal/wsdashboard/", "-run", "^TestShaderPackVisual$", "-count=1", "-v", "-timeout", "20m"]
    with tempfile.TemporaryDirectory(prefix="shader-sources-") as tmp:
        saved = []
        try:
            for status, name in changes:
                p = ROOT / name
                if status == "A":
                    backup = Path(tmp) / name
                    backup.parent.mkdir(parents=True, exist_ok=True)
                    shutil.move(p, backup)
                    saved.append((p, backup))
                else:
                    p.parent.mkdir(parents=True, exist_ok=True)
                    p.write_bytes(git("show", BASE+":"+name))
            run("node", "agents-plugin-tool/frontend/build.mjs")
            env["WS_SHADER_VISUAL_LEGACY"] = "before"
            subprocess.run(command, cwd=ROOT/"agents-plugin-tool", env=env, check=True)
        finally:
            tracked = [name for status, name in changes if status != "D"]
            if tracked:
                run("git", "checkout", "HEAD", "--", *tracked)
            for status, name in changes:
                if status == "D":
                    (ROOT/name).unlink(missing_ok=True)
            for p, backup in saved:
                # checkout HEAD has restored its canonical bytes.
                assert p.read_bytes() == backup.read_bytes(), p
            run("node", "agents-plugin-tool/frontend/build.mjs")
            assert not git("diff", "--name-only").strip(), "tracked restoration drift"
            print("Restored HEAD; tracked git diff is empty.", flush=True)
    env["WS_SHADER_VISUAL_LEGACY"] = "after"
    subprocess.run(command, cwd=ROOT/"agents-plugin-tool", env=env, check=True)


if __name__ == "__main__":
    main()
