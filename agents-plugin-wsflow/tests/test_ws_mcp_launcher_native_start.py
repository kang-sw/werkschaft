"""Opt-in native census of the Python and Electron canonical startup paths."""
import ctypes
from ctypes import wintypes
import json
import os
from pathlib import Path
import subprocess
import shutil
import re
import tempfile
import time
import unittest

from launcher_test_support import load_launcher


@unittest.skipUnless(os.name == "nt" and os.environ.get("WS_LAUNCHER_E2E_BINARY"),
                     "requires a freshly built native daemon in WS_LAUNCHER_E2E_BINARY")
class NativeStartTest(unittest.TestCase):
    def test_both_callers_cold_start_one_canonical_image_and_repeat_attach(self):
        m = load_launcher()
        source = Path(os.environ["WS_LAUNCHER_E2E_BINARY"]).resolve()
        repo = Path(__file__).resolve().parents[2]
        version = re.search(r'var version = "([^"]+)"',
                            (repo / "agents-plugin-tool/cmd/ws-mcp/main.go").read_text(encoding="utf-8")).group(1)
        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        kernel.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
        kernel.OpenProcess.restype = wintypes.HANDLE
        kernel.QueryFullProcessImageNameW.argtypes = [wintypes.HANDLE, wintypes.DWORD, wintypes.LPWSTR,
                                                     ctypes.POINTER(wintypes.DWORD)]
        kernel.TerminateProcess.argtypes = [wintypes.HANDLE, wintypes.UINT]
        kernel.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
        kernel.CloseHandle.argtypes = [wintypes.HANDLE]

        for caller in ("python", "electron"):
            with self.subTest(caller=caller), tempfile.TemporaryDirectory(prefix="ws-native-start.") as tmp:
                root = Path(tmp)
                binary = root / "runtime.exe"
                shutil.copyfile(source, binary)
                env = dict(os.environ, WS_CACHE_HOME=str(root), HOME=str(root), USERPROFILE=str(root),
                           XDG_CONFIG_HOME=str(root / "config"), XDG_DATA_HOME=str(root / "data"),
                           XDG_CACHE_HOME=str(root / "cache"), WS_MCP_DAEMON_JOB_LIFETIME="1", WS_MCP_HOSTED_PACKAGE="0")
                directory = m.proxy_daemon_dir(env)
                pid = None
                handle = None
                try:
                    m.write_runtime_metadata(binary, {"version": version})
                    link = m.DaemonLink(binary, version, "windows", env, start_budget=90)
                    def start():
                        if caller == "python":
                            return link.ensure_healthy()
                        script = """
const {launchCandidate} = require(process.argv[1]);
const cp = require('node:child_process');
launchCandidate({candidate:{binary:process.argv[2],root:process.cwd(),configManifests:[],buildTime:0},
 cache:process.argv[3],spawn:cp.spawn,timers:{setTimeout,clearTimeout},log:console.error})
.then(r=>{console.log(JSON.stringify(r));process.exitCode=r.started?0:1})
.catch(e=>{console.error(e);process.exitCode=1});
"""
                        result = subprocess.run(["node", "-e", script,
                                                 str(repo / "agents-plugin-tool/desktop/electron/daemon-launch.cjs"),
                                                 str(binary), str(root)], env=env, capture_output=True, text=True, timeout=180)
                        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
                        return link.wait_healthy(30)
                    endpoint, health = start()
                    self.assertIsNotNone(health)
                    pid = endpoint["pid"]
                    handle = kernel.OpenProcess(0x1000 | 1 | 0x100000, False, pid)
                    self.assertTrue(handle)
                    image = ctypes.create_unicode_buffer(32768)
                    size = wintypes.DWORD(len(image))
                    self.assertTrue(kernel.QueryFullProcessImageNameW(handle, 0, image, ctypes.byref(size)))
                    canonical = directory / "bin/ws-mcp-dashboard.exe"
                    self.assertEqual(Path(image.value).resolve(), canonical.resolve())
                    record = json.loads((directory / m.DAEMON_RUNNING_EXECUTABLE_FILE).read_text(encoding="utf-8"))
                    self.assertEqual(record["schema_version"], 1)
                    self.assertNotEqual(record["executable"], str(canonical))
                    self.assertTrue(Path(record["executable"]).exists())
                    # OS census by image path, including any accidental twin/starter.
                    census = subprocess.run(["powershell.exe", "-NoProfile", "-Command",
                        "Get-CimInstance Win32_Process | Select-Object ProcessId,ExecutablePath | ConvertTo-Json -Compress"],
                        capture_output=True, text=True, timeout=30)
                    self.assertEqual(census.returncode, 0, census.stderr)
                    processes = [p for p in json.loads(census.stdout)
                                 if p.get("ExecutablePath") and str(directory).lower() in p["ExecutablePath"].lower()
                                 and p["ExecutablePath"].lower().endswith(".exe")]
                    self.assertEqual([(p["ProcessId"], Path(p["ExecutablePath"]).resolve()) for p in processes],
                                     [(pid, canonical.resolve())])
                    again, _ = start()
                    self.assertEqual(again["pid"], pid)
                    print(f"{caller}: canonical PID={pid}, census=1, repeat attached, schema=1, twin retained")
                finally:
                    if handle:
                        # Only the PID observed from our isolated cache endpoint.
                        self.assertTrue(kernel.TerminateProcess(handle, 0))
                        self.assertEqual(kernel.WaitForSingleObject(handle, 30000), 0)
                        kernel.CloseHandle(handle)
                    elif pid:
                        raise AssertionError(f"cannot clean up owned daemon PID {pid}")
                    for child in m._DAEMON_STARTERS:
                        if child.poll() is None:
                            child.wait(timeout=30)
                    # Wait for mapped executable handles to close before temp cleanup.
                    deadline = time.monotonic() + 30
                    while (directory / "dashboard.lock").exists() and time.monotonic() < deadline:
                        try:
                            lock = m.PublisherLock(directory / "bin", time.monotonic() + 1)
                            lock.close()
                            break
                        except OSError:
                            time.sleep(.01)


if __name__ == "__main__":
    unittest.main()
