/* mock-api.js — in-memory adapter mirroring the real daemon contracts.
 *
 *   GET  /api/account/status                  -> getStatus()
 *   POST /api/account/harness-binary/rescan   -> rescan()
 *   POST /api/config/set {key,value}          -> configSet(key, value)
 *
 * Additive per-harness fields on /api/account/status `harness_auth[]`:
 *   resolved_binary    string   effective path ("" when nothing resolves)
 *   binary_source      string   "configured" | "auto" | "" (not found)
 *   configured_binary  string   explicit config value ("" = Auto)
 *   configured_missing bool     explicit path does not exist on disk
 *   discovered_binaries[] {path, source, source_label, version, recommended}
 *
 * Errors use the real envelope: rejected Promise with {code, status}.
 * UI code never touches the fixture state below; it only calls these methods.
 */
(function () {
  "use strict";

  const LATENCY = 140;
  const RESCAN_MS = 300;
  const wait = ms => new Promise(r => setTimeout(r, ms));
  const clone = v => JSON.parse(JSON.stringify(v));

  // Candidate catalogue: which binaries physically exist on the simulated machine.
  const CAND = {
    claudeLocal: {path: "C:\\Users\\kang\\.local\\bin\\claude.exe", source: "local_bin", source_label: ".local\\bin", version: "v2.1.4", recommended: true},
    claudeNpm: {path: "C:\\Users\\kang\\AppData\\Roaming\\npm\\claude.cmd", source: "npm_shim", source_label: "npm shim", version: "v1.9.2", recommended: false},
    codexNpm: {path: "C:\\Users\\kang\\AppData\\Roaming\\npm\\codex.cmd", source: "registry_path", source_label: "Registry PATH · npm shim", version: "v0.46.0", recommended: false},
    codexOfficial: {path: "C:\\Users\\kang\\AppData\\Local\\Programs\\OpenAI\\Codex\\bin\\codex.exe", source: "official", source_label: "공식 설치", version: "v0.47.1", recommended: true},
    agyLocal: {path: "%LOCALAPPDATA%\\Programs\\Antigravity\\bin\\agy.exe", source: "official", source_label: "공식 설치", version: "v1.3.0", recommended: true}
  };
  const AGY_AUTO = "C:\\Users\\kang\\AppData\\Local\\Programs\\Antigravity\\bin\\agy.exe";

  function initial() {
    return {
      // What Auto would find *right now* on disk (grows when Codex is "installed").
      onDisk: {claude: [CAND.claudeLocal, CAND.claudeNpm], codex: [], agy: [CAND.agyLocal]},
      // What the daemon cached at its last scan (stale for Codex until rescan).
      cache: {claude: [CAND.claudeLocal, CAND.claudeNpm], codex: [], agy: [CAND.agyLocal]},
      configured: {claude: "", codex: "", agy: "C:\\Custom\\old-agy\\agy.exe"},
      extraFiles: new Set() // user-typed paths that "exist"
    };
  }
  let S = initial();

  function fileExists(path) {
    if (S.extraFiles.has(path)) return true;
    return Object.values(S.onDisk).some(list => list.some(c => c.path === path));
  }

  function harnessItem(id) {
    const discovered = clone(S.cache[id]);
    const configured = S.configured[id];
    const configuredMissing = !!configured && !fileExists(configured);
    let resolved = "", source = "";
    if (configured) {
      if (!configuredMissing) {
        resolved = configured;
        source = "configured";
      }
      // No silent fallback: a missing explicit path resolves to nothing.
    } else if (discovered.length) {
      const best = discovered.find(c => c.recommended) || discovered[0];
      resolved = id === "agy" ? AGY_AUTO : best.path;
      source = "auto";
    }
    const known = discovered.find(c => c.path === resolved);
    return {
      harness: id,
      available: !!resolved,
      resolved_binary: resolved,
      binary_source: source,
      binary_source_label: known ? known.source_label : source === "configured" ? "지정 경로" : "",
      binary_version: known ? known.version : source === "configured" ? "v?" : "",
      configured_binary: configured,
      configured_missing: configuredMissing,
      discovered_binaries: discovered.map(c => (id === "agy" ? Object.assign({}, c, {path: AGY_AUTO}) : c))
    };
  }

  const api = {
    async getStatus() {
      await wait(LATENCY);
      return {harness_auth: ["claude", "codex", "agy"].map(harnessItem), pi_runtime: {installed: true, version: "0.9.3", binary_path: "C:\\Users\\kang\\AppData\\Roaming\\npm\\pi.cmd"}};
    },

    // Live re-read of Registry PATH + %APPDATA%\npm. No daemon restart needed.
    async rescan() {
      await wait(RESCAN_MS);
      const before = JSON.stringify(S.cache);
      S.cache = clone(S.onDisk);
      return {ok: true, changed: before !== JSON.stringify(S.cache), found: {claude: S.cache.claude.length, codex: S.cache.codex.length, agy: S.cache.agy.length}};
    },

    async configSet(key, value) {
      await wait(LATENCY);
      const m = /^harness\.(claude|codex|agy)\.binary_path$/.exec(key);
      if (!m) throw {code: "unknown_key", status: 400};
      const id = m[1];
      value = String(value || "").trim();
      if (value) {
        if (!/^([A-Za-z]:\\|\\\\|\/)/.test(value)) throw {code: "path_not_absolute", status: 422};
        // Simulation rule: anything containing "missing"/"nope" is absent on disk.
        if (!fileExists(value) && (/missing|nope/i.test(value) || !/\.(exe|cmd|bat)$/i.test(value))) throw {code: "binary_not_found", status: 422};
        S.extraFiles.add(value);
      }
      S.configured[id] = value;
      return {ok: true, key, value};
    },

    // Demo helpers (not part of the real API).
    __simulateInstall(id) { /* codex is installed on disk after the daemon started */
      S.onDisk[id] = id === "codex" ? [CAND.codexOfficial, CAND.codexNpm] : S.onDisk[id];
    },
    __reset() { S = initial(); },
    __errorText(code) {
      return ({
        path_not_absolute: "절대 경로를 입력하세요 (예: C:\\Tools\\claude.exe).",
        binary_not_found: "파일을 찾을 수 없습니다. 경로를 확인하세요.",
        unknown_key: "알 수 없는 설정 키입니다."
      })[code] || "저장하지 못했습니다.";
    }
  };

  // The Codex install happens "while the daemon is running": it exists on disk
  // from the start but the daemon's cache does not know until Rescan.
  api.__simulateInstall("codex");
  const origReset = api.__reset;
  api.__reset = function () { origReset(); api.__simulateInstall("codex"); };

  window.MockApi = api;
}());
