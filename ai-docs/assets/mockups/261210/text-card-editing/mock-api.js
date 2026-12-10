/* ==========================================================================
   Mock Preview & File-Save API Adapter
   Decoupled from DOM/view code; mirrors Werkschaft /s/:rid/fs/preview and
   optimistic-concurrency /s/:rid/fs/write (expected_sha256 -> 409 Conflict).
   ========================================================================== */
(function (global) {
  "use strict";

  // Compact pure-JS SHA-256 so digests are deterministic synchronously and work
  // inside opaque-origin sandboxed iframes without async WebCrypto quirks.
  var K = new Uint32Array([
    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
    0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
    0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
    0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
    0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
    0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
    0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2
  ]);

  function rotr(x, n) {
    return (x >>> n) | (x << (32 - n));
  }

  function encodeUtf8(str) {
    if (typeof TextEncoder !== "undefined") {
      return new TextEncoder().encode(String(str || ""));
    }
    var utf8 = unescape(encodeURIComponent(String(str || "")));
    var out = new Uint8Array(utf8.length);
    for (var i = 0; i < utf8.length; i++) out[i] = utf8.charCodeAt(i);
    return out;
  }

  function sha256Hex(str) {
    var bytes = encodeUtf8(str);
    var bitLen = bytes.length * 8;
    var paddedLen = ((bytes.length + 9 + 63) >> 6) << 6;
    var padded = new Uint8Array(paddedLen);
    padded.set(bytes);
    padded[bytes.length] = 0x80;
    var view = new DataView(padded.buffer);
    view.setUint32(paddedLen - 8, Math.floor(bitLen / 0x100000000), false);
    view.setUint32(paddedLen - 4, bitLen >>> 0, false);

    var h0 = 0x6a09e667, h1 = 0xbb67ae85, h2 = 0x3c6ef372, h3 = 0xa54ff53a;
    var h4 = 0x510e527f, h5 = 0x9b05688c, h6 = 0x1f83d9ab, h7 = 0x5be0cd19;
    var w = new Uint32Array(64);

    for (var off = 0; off < paddedLen; off += 64) {
      for (var i = 0; i < 16; i++) w[i] = view.getUint32(off + i * 4, false);
      for (var j = 16; j < 64; j++) {
        var s0 = rotr(w[j - 15], 7) ^ rotr(w[j - 15], 18) ^ (w[j - 15] >>> 3);
        var s1 = rotr(w[j - 2], 17) ^ rotr(w[j - 2], 19) ^ (w[j - 2] >>> 10);
        w[j] = (w[j - 16] + s0 + w[j - 7] + s1) >>> 0;
      }
      var a = h0, b = h1, c = h2, d = h3, e = h4, f = h5, g = h6, h = h7;
      for (var t = 0; t < 64; t++) {
        var S1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25);
        var ch = (e & f) ^ ((~e) & g);
        var temp1 = (h + S1 + ch + K[t] + w[t]) >>> 0;
        var S0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22);
        var maj = (a & b) ^ (a & c) ^ (b & c);
        var temp2 = (S0 + maj) >>> 0;
        h = g; g = f; f = e; e = (d + temp1) >>> 0;
        d = c; c = b; b = a; a = (temp1 + temp2) >>> 0;
      }
      h0 = (h0 + a) >>> 0; h1 = (h1 + b) >>> 0; h2 = (h2 + c) >>> 0; h3 = (h3 + d) >>> 0;
      h4 = (h4 + e) >>> 0; h5 = (h5 + f) >>> 0; h6 = (h6 + g) >>> 0; h7 = (h7 + h) >>> 0;
    }

    var arr = [h0, h1, h2, h3, h4, h5, h6, h7];
    var hex = "";
    for (var k = 0; k < arr.length; k++) {
      hex += ("00000000" + arr[k].toString(16)).slice(-8);
    }
    return hex;
  }

  function utf8ByteLength(str) {
    return encodeUtf8(str).length;
  }

  function delay(ms) {
    return new Promise(function (resolve) { setTimeout(resolve, ms); });
  }

  function nowClock() {
    var d = new Date();
    var hh = ("0" + d.getHours()).slice(-2);
    var mm = ("0" + d.getMinutes()).slice(-2);
    var ss = ("0" + d.getSeconds()).slice(-2);
    return hh + ":" + mm + ":" + ss;
  }

  var INITIAL_FIXTURES = [
    {
      id: "config",
      presetLabel: "텍스트/코드 카드",
      name: "config.yaml",
      path: "agents-plugin-wsflow/config.yaml",
      root: "D:/Workspace/Repos/devenv",
      scope: "workspace",
      kind: "text",
      syntax: "yaml",
      global: false,
      out: false,
      writable: true,
      readonlyReason: "",
      eol: "LF",
      text: [
        "# Werkschaft 워크플로우 카드 설정",
        "workflow:",
        "  lang: \"ko\"",
        "  default_branch: \"develop\"",
        "  review_track: \"develop\"",
        "",
        "preview:",
        "  default_view_only: true",
        "  save_shortcut: \"Ctrl+S\"",
        "  optimistic_lock: \"sha256\"",
        "  max_edit_bytes: 524288",
        "",
        "gallery:",
        "  min_width_px: 350",
        "  global_host_root: \"host0\""
      ].join("\n")
    },
    {
      id: "markdown",
      presetLabel: "마크다운 카드",
      name: "live-ui-workflow.md",
      path: "ai-docs/manuals/live-ui-workflow.md",
      root: "D:/Workspace/Repos/devenv",
      scope: "workspace",
      kind: "markdown",
      syntax: "markdown",
      global: false,
      out: false,
      writable: true,
      readonlyReason: "",
      eol: "LF",
      text: [
        "# Live UI 작업 안내",
        "",
        "대시보드 카드 편집은 **보기 전용 잠금**으로 시작합니다. 우측 상단 눈(Eye) 버튼을 눌러야 편집 모드로 전환됩니다.",
        "",
        "## 핵심 동작 규칙",
        "",
        "- [x] 세션 기본값: `editing = false` (파란색 눈 아이콘 활성)",
        "- [x] 잠금 상태에서 키 입력 시 빨간색 펄스 + 해제 안내 툴팁",
        "- [ ] `Ctrl+S` 명시적 저장 (`expected_sha256` 동시성 검사)",
        "",
        "> 참고: 마크다운 카드는 편집 중에도 `편집 | 미리보기` 전환으로 초안을 바로 확인할 수 있습니다.",
        "",
        "| 동작 | 단축키 / 버튼 | 충돌 처리 |",
        "|---|---|---|",
        "| 잠금 해제 | 우측 상단 눈 버튼 | 미저장 시 인라인 가드 |",
        "| 저장 | `Ctrl+S` / `저장` | `409 Conflict` 배너 |",
        "",
        "```bash",
        "node build.mjs --install",
        "```"
      ].join("\n")
    },
    {
      id: "global",
      presetLabel: "글로벌 갤러리 카드",
      name: "NOTES.md",
      path: "NOTES.md",
      root: "host0 · C:/Users/user/.ws",
      scope: "global",
      hostLabel: "host0",
      kind: "markdown",
      syntax: "markdown",
      global: true,
      out: false,
      writable: true,
      readonlyReason: "",
      eol: "CRLF",
      text: [
        "# host0 전역 메모",
        "",
        "이 카드는 **전역 고정 패널**(`host0` 로컬 루트)에 연결되어 세션이 바뀌어도 유지됩니다.",
        "",
        "## 오늘 확인할 항목",
        "",
        "1. 좁은 카드(`360px`)에서 헤더 액션 줄바꿈 여부 점검",
        "2. `CRLF` 줄바꿈 보존 표시 확인",
        "3. `409 Conflict` 발생 시 덮어쓰기/다시 불러오기 동작 확인",
        "",
        "- 상태: `host0` 로컬 뷰어 쓰기 허용"
      ].join("\n")
    },
    {
      id: "readonly",
      presetLabel: "읽기 전용 카드",
      name: "notes-export.txt",
      path: "~/Documents/notes-export.txt",
      root: "/fs/outside",
      scope: "outside",
      kind: "text",
      syntax: "plain",
      global: false,
      out: true,
      writable: false,
      readonlyReason: "외부 링크 파일은 읽기 전용입니다",
      eol: "LF",
      text: [
        "[외부 링크 미리보기 · /fs/outside]",
        "",
        "이 파일은 워크스페이스 바깥 경로에서 열렸습니다.",
        "보안 및 의도치 않은 덮어쓰기를 방지하기 위해",
        "외부 링크 파일은 대시보드 카드에서 직접 편집할 수 없습니다.",
        "",
        "경로: ~/Documents/notes-export.txt",
        "권한: read-only (/fs/outside)"
      ].join("\n")
    }
  ];

  var store = {};

  function seedStore() {
    store = {};
    INITIAL_FIXTURES.forEach(function (item) {
      var copy = Object.assign({}, item);
      copy.rev = 1;
      copy.updatedAt = "10:42:00";
      copy.sha256 = sha256Hex(copy.text);
      store[copy.id] = copy;
    });
  }

  seedStore();

  function cloneRecord(rec) {
    return {
      id: rec.id,
      presetLabel: rec.presetLabel,
      name: rec.name,
      path: rec.path,
      root: rec.root,
      scope: rec.scope,
      hostLabel: rec.hostLabel || "",
      kind: rec.kind,
      syntax: rec.syntax,
      global: !!rec.global,
      out: !!rec.out,
      writable: !!rec.writable,
      readonlyReason: rec.readonlyReason || "",
      eol: rec.eol || "LF",
      text: rec.text,
      sha256: rec.sha256,
      rev: rec.rev,
      updatedAt: rec.updatedAt,
      bytes: utf8ByteLength(rec.text)
    };
  }

  function listPresets() {
    return INITIAL_FIXTURES.map(function (f) {
      return {
        id: f.id,
        presetLabel: f.presetLabel,
        name: f.name,
        writable: f.writable,
        global: f.global,
        out: f.out,
        kind: f.kind
      };
    });
  }

  function loadPreview(id) {
    return delay(35).then(function () {
      var rec = store[id];
      if (!rec) {
        return { ok: false, status: 404, error: "not_found", message: "파일을 찾을 수 없습니다" };
      }
      return { ok: true, status: 200, data: cloneRecord(rec) };
    });
  }

  function saveFile(req) {
    var payload = req || {};
    return delay(55).then(function () {
      var rec = store[payload.id];
      if (!rec) {
        return { ok: false, status: 404, error: "not_found", message: "파일을 찾을 수 없습니다" };
      }
      if (!rec.writable) {
        return {
          ok: false,
          status: 403,
          error: "readonly",
          message: rec.readonlyReason || "읽기 전용 파일입니다"
        };
      }
      if (payload.expected_sha256 && payload.expected_sha256 !== rec.sha256) {
        return {
          ok: false,
          status: 409,
          error: "conflict",
          message: "다른 곳에서 파일이 수정되었습니다",
          current_sha256: rec.sha256,
          current_text: rec.text,
          current_eol: rec.eol,
          current_rev: rec.rev,
          updated_at: rec.updatedAt
        };
      }
      var nextText = String(payload.text != null ? payload.text : "");
      if (nextText === rec.text) {
        return {
          ok: true,
          status: 200,
          unchanged: true,
          sha256: rec.sha256,
          rev: rec.rev,
          updated_at: rec.updatedAt,
          bytes: utf8ByteLength(rec.text)
        };
      }
      rec.text = nextText;
      rec.rev += 1;
      rec.updatedAt = nowClock();
      rec.sha256 = sha256Hex(rec.text);
      return {
        ok: true,
        status: 200,
        unchanged: false,
        sha256: rec.sha256,
        rev: rec.rev,
        updated_at: rec.updatedAt,
        bytes: utf8ByteLength(rec.text)
      };
    });
  }

  function simulateExternalChange(id) {
    var rec = store[id];
    if (!rec) return { ok: false, message: "파일이 없습니다" };
    if (!rec.writable) {
      return { ok: false, status: 403, message: rec.readonlyReason || "읽기 전용 파일입니다" };
    }
    var stamp = nowClock();
    var addition = rec.kind === "markdown"
      ? "\n> [외부 변경 · " + stamp + "] 다른 세션 또는 편집기에서 항목이 추가되었습니다."
      : "\n# [외부 변경 · " + stamp + "] external_sync: true";
    rec.text = rec.text + addition;
    rec.rev += 1;
    rec.updatedAt = stamp;
    rec.sha256 = sha256Hex(rec.text);
    return {
      ok: true,
      rev: rec.rev,
      sha256: rec.sha256,
      updatedAt: rec.updatedAt,
      addedLine: addition.trim()
    };
  }

  function resetAll() {
    seedStore();
  }

  global.MockPreviewApi = {
    listPresets: listPresets,
    loadPreview: loadPreview,
    saveFile: saveFile,
    simulateExternalChange: simulateExternalChange,
    resetAll: resetAll,
    sha256Hex: sha256Hex,
    utf8ByteLength: utf8ByteLength
  };
})(typeof window !== "undefined" ? window : globalThis);
