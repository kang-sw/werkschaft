/* ==========================================================================
   Mock Preview & File-Tracking Watch API Adapter
   Decoupled from DOM/view code; mirrors Werkschaft /s/:rid/fs/preview,
   optimistic-concurrency /s/:rid/fs/save (expected_sha256 -> 409 Conflict),
   and daemon wsdirwatch WebSocket push + debounce coalescing.
   ========================================================================== */
(function (global) {
  "use strict";

  // Compact pure-JS SHA-256 so digests are deterministic synchronously inside
  // opaque-origin sandboxed iframes without async WebCrypto dependencies.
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

  function escHtml(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  // --------------------------------------------------------------------------
  // Synthetic Content Builders for HTML Preview & Image Card
  // --------------------------------------------------------------------------
  function buildLiveReportParts(rec) {
    var rev = rec.rev;
    var stamp = rec.updatedAt;
    var latencyMs = Math.max(8, 24 - ((rev * 3) % 13));
    var throughput = 118 + ((rev * 17) % 64);
    var events = rec.htmlEvents || [];

    var rowsHtml = events.map(function (ev, idx) {
      var isNewest = idx === 0 && rec.rev > 1;
      return (
        '<tr class="' + (isNewest ? "is-new" : "") + '">' +
        "<td>rev " + ev.rev + "</td>" +
        "<td>" + escHtml(ev.time) + "</td>" +
        "<td><code>" + escHtml(ev.event) + "</code></td>" +
        "<td>" + escHtml(ev.detail) + "</td>" +
        "</tr>"
      );
    }).join("");

    var bodyInner = [
      '<div class="rp-top">',
      '  <div>',
      '    <span class="rp-badge">wsdirwatch · rev ' + rev + "</span>",
      '    <h1>실시간 빌드 &amp; 파일 감시 리포트</h1>',
      '    <p class="rp-sub">마지막 동기화: <strong id="sync-time">' + escHtml(stamp) + "</strong> · 원자 저장 감지 시 스크롤 위치를 유지한 채 즉시 갱신됩니다.</p>",
      "  </div>",
      "</div>",
      '<section class="rp-sec" id="sec-metrics">',
      "  <h2>1. 핵심 처리 지표</h2>",
      '  <div class="rp-grid">',
      '    <div class="rp-stat" data-flash="stat"><div class="rp-k">현재 리비전</div><div class="rp-v">rev ' + rev + "</div></div>",
      '    <div class="rp-stat" data-flash="stat"><div class="rp-k">감시 지연</div><div class="rp-v">' + latencyMs + " ms</div></div>",
      '    <div class="rp-stat" data-flash="stat"><div class="rp-k">초당 이벤트</div><div class="rp-v">' + throughput + " /s</div></div>",
      "  </div>",
      "</section>",
      '<section class="rp-sec" id="sec-pipeline">',
      "  <h2>2. 파일 감시 파이프라인</h2>",
      "  <p><code>wsdirwatch</code>가 디스크의 원자적 교체(임시 파일 쓰기 후 <code>rename</code>)를 감지하면 디바운스 윈도우를 거쳐 WebSocket으로 변경 알림을 푸시합니다.</p>",
      "  <ul>",
      "    <li>디바운스 병합 창: <code>240ms</code> (연속 저장 시 1회만 렌더)</li>",
      "    <li>스크롤 보존: 갱신 전후 <code>scrollTop</code> 유지</li>",
      "    <li>오류 폴백: 삭제/이동 시 즉시 수동 새로고침 모드로 복귀</li>",
      "  </ul>",
      "</section>",
      '<section class="rp-sec" id="sec-events">',
      "  <h2>3. 최근 감시 이벤트 로그</h2>",
      "  <table>",
      "    <thead><tr><th>Rev</th><th>시각</th><th>이벤트</th><th>세부 내용</th></tr></thead>",
      "    <tbody>" + rowsHtml + "</tbody>",
      "  </table>",
      "</section>",
      '<section class="rp-sec" id="sec-footer">',
      "  <h2>4. 검증 가이드</h2>",
      "  <p>이 영역까지 아래로 스크롤한 상태에서 하단 시뮬레이터의 <strong>외부 수정 발생</strong> 또는 <strong>연속 저장(디바운스)</strong>을 눌러 보세요. 상단 수치와 이벤트 테이블이 즉시 갱신되면서 현재 스크롤 위치가 그대로 유지됩니다.</p>",
      "</section>"
    ].join("\n");

    return bodyInner;
  }

  function buildHtmlSrcdoc(rec) {
    var inner = buildLiveReportParts(rec);
    return [
      "<!DOCTYPE html>",
      '<html lang="ko">',
      "<head>",
      '  <meta charset="utf-8">',
      "  <style>",
      "    :root { color-scheme: dark; }",
      "    * { box-sizing: border-box; }",
      '    body { margin: 0; padding: 16px 18px 28px; background: #14161a; color: #e7e7e4; font: 13px/1.6 system-ui, -apple-system, "Segoe UI", "Noto Sans KR", sans-serif; }',
      "    code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 11.5px; background: #262930; padding: 1px 5px; border-radius: 4px; color: #c7d6ff; }",
      "    .rp-badge { display: inline-flex; align-items: center; padding: 2px 8px; border-radius: 999px; background: rgba(108, 195, 154, 0.16); color: #6cc39a; font: 700 11px/1.4 ui-monospace, monospace; }",
      "    h1 { margin: 8px 0 4px; font-size: 17px; font-weight: 800; letter-spacing: -0.01em; }",
      "    .rp-sub { margin: 0 0 14px; color: #a2a6ad; font-size: 12px; }",
      "    .rp-sec { margin-top: 16px; padding: 12px 14px; border-radius: 10px; background: #1c1f24; }",
      "    .rp-sec h2 { margin: 0 0 8px; font-size: 13.5px; font-weight: 700; color: #e7e7e4; }",
      "    .rp-sec p { margin: 0 0 8px; color: #c9ccd1; }",
      "    .rp-sec ul { margin: 0; padding-left: 18px; color: #c9ccd1; }",
      "    .rp-sec li { margin: 3px 0; }",
      "    .rp-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; }",
      "    .rp-stat { padding: 9px 10px; border-radius: 8px; background: #24272d; transition: background-color 0.5s ease; }",
      "    .rp-stat.is-flash { background: rgba(108, 195, 154, 0.24); }",
      "    .rp-k { font-size: 11px; color: #a2a6ad; }",
      "    .rp-v { margin-top: 2px; font: 700 14px/1.2 ui-monospace, monospace; font-variant-numeric: tabular-nums; color: #e7e7e4; }",
      "    table { width: 100%; border-collapse: collapse; font-size: 12px; }",
      "    th, td { text-align: left; padding: 6px 8px; border-bottom: 1px solid rgba(231, 231, 228, 0.08); }",
      "    th { color: #a2a6ad; font-weight: 700; font-size: 11px; }",
      "    tr.is-new { animation: row-flash 1.4s ease-out; }",
      "    @keyframes row-flash { 0% { background: rgba(108, 195, 154, 0.28); } 100% { background: transparent; } }",
      "    @media (max-width: 440px) { .rp-grid { grid-template-columns: 1fr; } }",
      "  </style>",
      "</head>",
      "<body>",
      '  <div id="app">' + inner + "</div>",
      "  <script>",
      "    (function () {",
      "      var app = document.getElementById('app');",
      "      window.addEventListener('scroll', function () {",
      "        window.parent.postMessage({ type: 'pv-frame-scroll', top: window.scrollY || document.documentElement.scrollTop || 0, left: window.scrollX || 0 }, '*');",
      "      }, { passive: true });",
      "      window.addEventListener('message', function (e) {",
      "        var msg = e && e.data;",
      "        if (!msg || typeof msg !== 'object') return;",
      "        if (msg.type === 'pv-frame-restore') {",
      "          window.scrollTo(msg.left || 0, msg.top || 0);",
      "          if (msg.flash) {",
      "            var stats = app.querySelectorAll('.rp-stat');",
      "            for (var i = 0; i < stats.length; i++) {",
      "              stats[i].classList.add('is-flash');",
      "              (function (el) { setTimeout(function () { el.classList.remove('is-flash'); }, 900); })(stats[i]);",
      "            }",
      "          }",
      "        } else if (msg.type === 'pv-frame-patch') {",
      "          var y = window.scrollY || document.documentElement.scrollTop || 0;",
      "          var x = window.scrollX || 0;",
      "          app.innerHTML = msg.html;",
      "          window.scrollTo(x, y);",
      "          var stats2 = app.querySelectorAll('.rp-stat');",
      "          for (var j = 0; j < stats2.length; j++) {",
      "            stats2[j].classList.add('is-flash');",
      "            (function (el) { setTimeout(function () { el.classList.remove('is-flash'); }, 900); })(stats2[j]);",
      "          }",
      "        }",
      "      });",
      "      window.parent.postMessage({ type: 'pv-frame-ready' }, '*');",
      "    })();",
      "  <\/script>",
      "</body>",
      "</html>"
    ].join("\n");
  }

  function renderSyntheticImageDataUrl(rec) {
    var w = 560;
    var h = 500;
    var canvas = document.createElement("canvas");
    canvas.width = w;
    canvas.height = h;
    var ctx = canvas.getContext("2d");
    if (!ctx) return "";

    var rev = rec.rev || 1;
    var stamp = rec.updatedAt || "14:50:00";

    // Background tonal surface
    ctx.fillStyle = "#16191f";
    ctx.fillRect(0, 0, w, h);

    // Subtle dot grid
    ctx.fillStyle = "rgba(231, 231, 228, 0.08)";
    for (var gx = 20; gx < w; gx += 24) {
      for (var gy = 20; gy < h; gy += 24) {
        ctx.fillRect(gx, gy, 1.5, 1.5);
      }
    }

    // Header card region
    ctx.fillStyle = "#1e222a";
    roundRect(ctx, 20, 20, w - 40, 72, 12);
    ctx.fill();

    // Accent pill
    var accent = rev % 3 === 1 ? "#6cc39a" : (rev % 3 === 2 ? "#7aa2ff" : "#e0a36c");
    ctx.fillStyle = accent;
    roundRect(ctx, 36, 36, 118, 22, 11);
    ctx.fill();
    ctx.fillStyle = "#0e1218";
    ctx.font = "bold 11px ui-monospace, monospace";
    ctx.fillText("RENDER · REV " + rev, 48, 51);

    ctx.fillStyle = "#e7e7e4";
    ctx.font = "bold 15px system-ui, sans-serif";
    ctx.fillText("합성 프레임 & 스펙트럼 출력", 168, 52);
    ctx.fillStyle = "#a2a6ad";
    ctx.font = "12px ui-monospace, monospace";
    ctx.fillText("updated " + stamp + " · 560x500 PNG · sha " + (rec.sha256 ? rec.sha256.slice(0, 8) : "00000000"), 36, 77);

    // Bar chart panel
    ctx.fillStyle = "#1c1f26";
    roundRect(ctx, 20, 108, w - 40, 176, 12);
    ctx.fill();

    ctx.fillStyle = "#a2a6ad";
    ctx.font = "bold 11px system-ui, sans-serif";
    ctx.fillText("채널별 응답 스펙트럼 (저장마다 파형 갱신)", 36, 130);

    var barCount = 16;
    var barAreaW = w - 72;
    var step = barAreaW / barCount;
    for (var i = 0; i < barCount; i++) {
      var phase = (i * 0.65) + (rev * 1.15);
      var norm = 0.25 + 0.7 * (0.5 + 0.5 * Math.sin(phase));
      var bh = Math.round(norm * 110);
      var bx = Math.round(36 + i * step + 3);
      var by = 262 - bh;
      ctx.fillStyle = i % 4 === 0 ? accent : "#4b6bb5";
      roundRect(ctx, bx, by, Math.max(8, step - 8), bh, 4);
      ctx.fill();
    }

    // Bottom detail panel (makes image tall enough to scroll inside 460px card)
    ctx.fillStyle = "#1c1f26";
    roundRect(ctx, 20, 300, w - 40, 180, 12);
    ctx.fill();

    ctx.fillStyle = "#e7e7e4";
    ctx.font = "bold 13px system-ui, sans-serif";
    ctx.fillText("이미지 변경 검증 체크리스트", 36, 326);

    var items = [
      "• 리비전 번호: rev " + rev + " (마지막 저장: " + stamp + ")",
      "• 강조 채널: " + (rev % 3 === 1 ? "Emerald (#6cc39a)" : (rev % 3 === 2 ? "Primary (#7aa2ff)" : "Amber (#e0a36c)")),
      "• 외부 쓰기 감지 시 캐시 무효화 후 인라인 재렌더",
      "• 스크롤 오프셋 유지 상태에서 캔버스/이미지 갱신 확인"
    ];
    ctx.fillStyle = "#b7bac0";
    ctx.font = "12px system-ui, sans-serif";
    for (var m = 0; m < items.length; m++) {
      ctx.fillText(items[m], 36, 356 + m * 28);
    }

    return canvas.toDataURL("image/png");
  }

  function roundRect(ctx, x, y, w, h, r) {
    ctx.beginPath();
    ctx.moveTo(x + r, y);
    ctx.arcTo(x + w, y, x + w, y + h, r);
    ctx.arcTo(x + w, y + h, x, y + h, r);
    ctx.arcTo(x, y + h, x, y, r);
    ctx.arcTo(x, y, x + w, y, r);
    ctx.closePath();
  }

  // --------------------------------------------------------------------------
  // Fixtures
  // --------------------------------------------------------------------------
  var INITIAL_TEXT_LINES = [
    "# Werkschaft 파일 감시 · 미리보기 트래킹 설정",
    "watch:",
    "  enabled: true",
    "  backend: \"wsdirwatch\"",
    "  longpress_ms: 750",
    "  debounce_ms: 240",
    "  preserve_scroll: true",
    "  mutual_exclusion: \"edit_mode\"",
    "",
    "metrics:",
    "  active_watchers: 3",
    "  last_sync_rev: 1",
    "  coalesced_writes: 0",
    "  atomic_replace: true",
    "",
    "preview_card:",
    "  default_view_only: true",
    "  save_shortcut: \"Ctrl+S\"",
    "  optimistic_lock: \"sha256\"",
    "  supported_surfaces:",
    "    - \"text/code\"",
    "    - \"html-frame\"",
    "    - \"image\"",
    "",
    "fallback:",
    "  on_enoent: \"manual_refresh\"",
    "  on_rename: \"manual_refresh\"",
    "  silent_failure: false",
    "",
    "# 스크롤 위치 보존 테스트용 하단 섹션",
    "diagnostics:",
    "  scroll_anchor: \"bottom-section\"",
    "  highlight_changed_lines: true",
    "  flash_duration_ms: 1400",
    "  stream_protocol: \"ws/live-watch-v1\"",
    "  status_note: \"초기 로드 상태\""
  ];

  var INITIAL_FIXTURES = [
    {
      id: "text",
      tabLabel: "텍스트/코드 파일",
      name: "preview_tracker.yaml",
      path: "agents-plugin-wsflow/preview_tracker.yaml",
      root: "D:/Workspace/Repos/devenv",
      kind: "text",
      syntax: "yaml",
      writable: true,
      eol: "LF",
      text: INITIAL_TEXT_LINES.join("\n")
    },
    {
      id: "html",
      tabLabel: "HTML 프리뷰",
      name: "live-report.html",
      path: "reports/live-report.html",
      root: "D:/Workspace/Repos/devenv",
      kind: "frame",
      syntax: "html",
      writable: false,
      eol: "LF",
      text: "",
      htmlEvents: [
        { rev: 1, time: "14:50:00", event: "init", detail: "초기 샌드박스 HTML 리포트 로드" }
      ]
    },
    {
      id: "image",
      tabLabel: "이미지 카드",
      name: "render-output.png",
      path: "assets/render-output.png",
      root: "D:/Workspace/Repos/devenv",
      kind: "image",
      syntax: "image",
      writable: false,
      eol: "BIN",
      text: ""
    }
  ];

  var store = {};
  var watchers = {}; // id -> { onPush, onError, onDebounce, debounceTimer, burstCount }

  function recomputePayload(rec) {
    if (rec.kind === "frame") {
      rec.htmlBody = buildLiveReportParts(rec);
      rec.htmlSrcdoc = buildHtmlSrcdoc(rec);
      rec.sha256 = sha256Hex(rec.htmlBody);
      rec.bytes = utf8ByteLength(rec.htmlSrcdoc);
    } else if (rec.kind === "image") {
      rec.sha256 = sha256Hex("image-rev-" + rec.rev + "-" + rec.updatedAt);
      rec.imageSrc = renderSyntheticImageDataUrl(rec);
      rec.bytes = rec.imageSrc.length;
    } else {
      rec.sha256 = sha256Hex(rec.text);
      rec.bytes = utf8ByteLength(rec.text);
    }
  }

  function seedStore() {
    Object.keys(watchers).forEach(function (k) {
      if (watchers[k] && watchers[k].debounceTimer) {
        clearTimeout(watchers[k].debounceTimer);
      }
    });
    watchers = {};
    store = {};
    INITIAL_FIXTURES.forEach(function (item) {
      var copy = Object.assign({}, item);
      if (item.htmlEvents) copy.htmlEvents = item.htmlEvents.slice();
      copy.rev = 1;
      copy.updatedAt = "14:50:00";
      copy.missing = false;
      copy.changedLines = [];
      recomputePayload(copy);
      store[copy.id] = copy;
    });
  }

  seedStore();

  function cloneRecord(rec) {
    return {
      id: rec.id,
      tabLabel: rec.tabLabel,
      name: rec.name,
      path: rec.path,
      root: rec.root,
      kind: rec.kind,
      syntax: rec.syntax,
      writable: !!rec.writable,
      eol: rec.eol,
      text: rec.text,
      htmlBody: rec.htmlBody || "",
      htmlSrcdoc: rec.htmlSrcdoc || "",
      imageSrc: rec.imageSrc || "",
      sha256: rec.sha256,
      rev: rec.rev,
      updatedAt: rec.updatedAt,
      bytes: rec.bytes,
      missing: !!rec.missing,
      changedLines: (rec.changedLines || []).slice()
    };
  }

  function loadPreview(id) {
    return delay(28).then(function () {
      var rec = store[id];
      if (!rec || rec.missing) {
        return {
          ok: false,
          status: 404,
          error: "not_found",
          message: "파일을 찾을 수 없습니다 (삭제 또는 이동됨)"
        };
      }
      return { ok: true, status: 200, data: cloneRecord(rec) };
    });
  }

  function saveFile(req) {
    var payload = req || {};
    return delay(45).then(function () {
      var rec = store[payload.id];
      if (!rec || rec.missing) {
        return {
          ok: false,
          status: 404,
          error: "not_found",
          missing: true,
          message: "파일이 디스크에서 삭제되었습니다"
        };
      }
      if (!rec.writable) {
        return { ok: false, status: 403, error: "readonly", message: "읽기 전용 카드입니다" };
      }
      if (!payload.force && payload.expected_sha256 && payload.expected_sha256 !== rec.sha256) {
        return {
          ok: false,
          status: 409,
          error: "conflict",
          message: "다른 곳에서 파일이 수정되었습니다",
          current_sha256: rec.sha256,
          current_text: rec.text,
          current_rev: rec.rev,
          updated_at: rec.updatedAt
        };
      }
      var nextText = String(payload.text != null ? payload.text : "");
      if (nextText === rec.text) {
        return {
          ok: true,
          status: 200,
          noop: true,
          sha256: rec.sha256,
          rev: rec.rev,
          updated_at: rec.updatedAt,
          bytes: rec.bytes
        };
      }
      rec.text = nextText;
      rec.rev += 1;
      rec.updatedAt = nowClock();
      rec.changedLines = [];
      recomputePayload(rec);
      return {
        ok: true,
        status: 200,
        noop: false,
        sha256: rec.sha256,
        rev: rec.rev,
        updated_at: rec.updatedAt,
        bytes: rec.bytes
      };
    });
  }

  function applyExternalMutation(rec, reasonTag) {
    var stamp = nowClock();
    rec.rev += 1;
    rec.updatedAt = stamp;
    rec.missing = false;

    if (rec.kind === "text") {
      var lines = rec.text.replace(/\r\n/g, "\n").split("\n");
      var changed = [];
      for (var i = 0; i < lines.length; i++) {
        if (/^\s*last_sync_rev:/.test(lines[i])) {
          lines[i] = "  last_sync_rev: " + rec.rev;
          changed.push(i);
        } else if (/^\s*coalesced_writes:/.test(lines[i])) {
          lines[i] = "  coalesced_writes: " + (reasonTag === "debounce" ? 3 : 1);
          changed.push(i);
        } else if (/^\s*status_note:/.test(lines[i])) {
          lines[i] = '  status_note: "' + (reasonTag === "debounce" ? "연속 저장 3건 병합" : "원자 저장 반영") + " · " + stamp + '"';
          changed.push(i);
        }
      }
      if (!changed.length) {
        lines.push("# [wsdirwatch · " + stamp + "] rev " + rec.rev);
        changed.push(lines.length - 1);
      }
      rec.text = lines.join("\n");
      rec.changedLines = changed;
    } else if (rec.kind === "frame") {
      rec.htmlEvents = rec.htmlEvents || [];
      rec.htmlEvents.unshift({
        rev: rec.rev,
        time: stamp,
        event: reasonTag === "debounce" ? "atomic_burst(3->1)" : "atomic_rename",
        detail: reasonTag === "debounce" ? "연속 쓰기 3건 디바운스 병합 반영" : "wsdirwatch 원자 저장 푸시"
      });
      if (rec.htmlEvents.length > 8) rec.htmlEvents.length = 8;
      rec.changedLines = [];
    } else if (rec.kind === "image") {
      rec.changedLines = [];
    }

    recomputePayload(rec);
    return cloneRecord(rec);
  }

  function subscribeWatch(id, handlers) {
    unsubscribeWatch(id);
    watchers[id] = {
      onPush: handlers && handlers.onPush,
      onError: handlers && handlers.onError,
      onDebounce: handlers && handlers.onDebounce,
      debounceTimer: 0,
      burstCount: 0
    };
    return { ok: true, id: id, watchedAt: nowClock() };
  }

  function unsubscribeWatch(id) {
    var w = watchers[id];
    if (!w) return;
    if (w.debounceTimer) clearTimeout(w.debounceTimer);
    delete watchers[id];
  }

  function triggerExternalWrite(id) {
    var rec = store[id];
    if (!rec) return { ok: false, message: "알 수 없는 파일입니다" };
    if (rec.missing) {
      return { ok: false, missing: true, message: "삭제된 파일입니다 — 먼저 복원하세요" };
    }
    var updated = applyExternalMutation(rec, "atomic");
    var w = watchers[id];
    if (w && w.onPush) {
      w.onPush({
        kind: "atomic",
        coalescedWrites: 1,
        data: updated
      });
      return { ok: true, pushed: true, data: updated };
    }
    return { ok: true, pushed: false, data: updated };
  }

  function triggerBurstWrites(id) {
    var rec = store[id];
    if (!rec) return { ok: false, message: "알 수 없는 파일입니다" };
    if (rec.missing) {
      return { ok: false, missing: true, message: "삭제된 파일입니다 — 먼저 복원하세요" };
    }

    var w = watchers[id];
    if (!w) {
      // Even when untracked, simulate 3 rapid writes updating disk state
      applyExternalMutation(rec, "atomic");
      applyExternalMutation(rec, "atomic");
      var finalRec = applyExternalMutation(rec, "debounce");
      return { ok: true, pushed: false, coalescedWrites: 3, data: finalRec };
    }

    if (w.debounceTimer) {
      clearTimeout(w.debounceTimer);
      w.debounceTimer = 0;
    }

    var totalWrites = 3;
    var stepMs = 85;
    var debounceWindowMs = 230;

    function fireWrite(idx) {
      if (!watchers[id] || watchers[id] !== w || rec.missing) return;
      var tag = idx === totalWrites ? "debounce" : "atomic";
      applyExternalMutation(rec, tag);
      if (w.onDebounce) {
        w.onDebounce({ pendingCount: idx, totalPlanned: totalWrites, rev: rec.rev });
      }
      if (w.debounceTimer) clearTimeout(w.debounceTimer);
      w.debounceTimer = setTimeout(function () {
        w.debounceTimer = 0;
        if (!watchers[id] || watchers[id] !== w || rec.missing) return;
        if (w.onPush) {
          w.onPush({
            kind: "debounce",
            coalescedWrites: totalWrites,
            data: cloneRecord(rec)
          });
        }
      }, debounceWindowMs);
    }

    fireWrite(1);
    setTimeout(function () { fireWrite(2); }, stepMs);
    setTimeout(function () { fireWrite(3); }, stepMs * 2);

    return { ok: true, pushed: true, scheduledWrites: totalWrites };
  }

  function triggerWatchError(id) {
    var rec = store[id];
    if (!rec) return { ok: false, message: "알 수 없는 파일입니다" };
    rec.missing = true;
    var w = watchers[id];
    unsubscribeWatch(id);
    if (w && w.onError) {
      w.onError({
        code: "ENOENT",
        message: "감시 중단됨 — 수동 새로고침 모드로 전환"
      });
    }
    return { ok: true, missing: true };
  }

  function restoreMissingFile(id) {
    var rec = store[id];
    if (!rec) return { ok: false };
    rec.missing = false;
    rec.updatedAt = nowClock();
    recomputePayload(rec);
    return { ok: true, data: cloneRecord(rec) };
  }

  function resetAll() {
    seedStore();
  }

  global.MockTrackingApi = {
    listTabs: function () {
      return INITIAL_FIXTURES.map(function (f) {
        return { id: f.id, tabLabel: f.tabLabel, name: f.name, kind: f.kind };
      });
    },
    loadPreview: loadPreview,
    saveFile: saveFile,
    subscribeWatch: subscribeWatch,
    unsubscribeWatch: unsubscribeWatch,
    triggerExternalWrite: triggerExternalWrite,
    triggerBurstWrites: triggerBurstWrites,
    triggerWatchError: triggerWatchError,
    restoreMissingFile: restoreMissingFile,
    resetAll: resetAll,
    sha256Hex: sha256Hex,
    utf8ByteLength: utf8ByteLength,
    nowClock: nowClock
  };
})(typeof window !== "undefined" ? window : globalThis);
