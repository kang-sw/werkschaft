/* mock-api.js — fixture adapter mirroring the live launcher contracts.
   UI code (app.js) only talks to WsMockApi; swap this file for the real
   WsGalLaunch callbacks (onLaunch / toast / scenery storage) when porting.
   Envelope: every call resolves { ok: true, ... } | { ok: false, error }. */
(function (g) {
  "use strict";
  // Mirrors gal-launch.js TOOLS + SCRATCHPAD (id, kind, icon, global/sessionOnly).
  var TOOLS = [
    { id: "term", kind: "terminal", icon: "square-terminal", title: "터미널", cardTitle: "새 터미널", desc: "셸 열기", global: false, sessionOnly: true },
    { id: "files", kind: "explorer", icon: "folder-open", title: "파일", cardTitle: "파일 탐색기", desc: "폴더 탐색", global: true, sessionOnly: false },
    { id: "web", kind: "web", icon: "globe", title: "웹", cardTitle: "웹 카드", desc: "URL 열기", global: true, sessionOnly: false, form: true },
    { id: "scratchpad", kind: "scratchpad", icon: "file-text", title: "메모장", cardTitle: "메모장", desc: "빠른 메모", global: true, sessionOnly: false }
  ];
  var ERR = {
    failed: "새 카드를 열지 못했습니다",
    sessionOnly: "터미널은 현재 세션에만 고정할 수 있어요",
    urlOnly: "전역에는 http:// 또는 https:// URL만 고정할 수 있습니다"
  };
  var pinned = { session: [], global: [] }, seq = 0;
  var scenery = { on: true, mode: "day", seed: 7 };
  var weather = { enabled: false, city: "" };

  function later(v, ms) { return new Promise(function (r) { setTimeout(function () { r(v); }, ms == null ? 0 : ms); }); }
  function find(id) { for (var i = 0; i < TOOLS.length; i++) if (TOOLS[i].id === id) return TOOLS[i]; return null; }
  function copy(o) { return JSON.parse(JSON.stringify(o)); }
  function normUrl(raw) {
    var s = String(raw || "").trim();
    if (/^https?:\/\/\S+$/i.test(s)) return s;
    return /^(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(\/\S*)?$/i.test(s) ? "http://" + s : "";
  }

  g.WsMockApi = {
    tools: function () { return later({ ok: true, tools: copy(TOOLS) }); },
    // launch({ tool, target: "session"|"global", data? }) -> { ok, card, count }
    launch: function (req) {
      var t = find(req && req.tool), target = req && req.target === "global" ? "global" : "session";
      return later(null, 360 + Math.round(Math.random() * 260)).then(function () {
        if (!t) return { ok: false, error: ERR.failed };
        if (target === "global" && !(t.global && !t.sessionOnly)) return { ok: false, error: ERR.sessionOnly };
        var title = t.cardTitle;
        if (t.form) {
          var u = normUrl(req.data && req.data.url);
          if (!u) return { ok: false, error: ERR.urlOnly };
          title = u.replace(/^https?:\/\//, "").replace(/\/$/, "");
        }
        var card = { id: "c" + (++seq), tool: t.id, kind: t.kind, icon: t.icon, title: title, target: target };
        pinned[target].push(card);
        return { ok: true, card: copy(card), count: pinned[target].length };
      });
    },
    pinned: function (target) { return later({ ok: true, cards: copy(pinned[target === "global" ? "global" : "session"]) }); },
    unpin: function (id) {
      ["session", "global"].forEach(function (k) { pinned[k] = pinned[k].filter(function (c) { return c.id !== id; }); });
      return later({ ok: true });
    },
    scenery: {
      get: function () { return later({ ok: true, scenery: copy(scenery) }); },
      set: function (patch) { Object.assign(scenery, patch || {}); return later({ ok: true, scenery: copy(scenery) }); },
      reseed: function () { scenery.seed = (Math.random() * 1e9) | 0; return later({ ok: true, seed: scenery.seed }); }
    },
    weather: {
      get: function () { return later({ ok: true, weather: copy(weather) }); },
      set: function (patch) { Object.assign(weather, patch || {}); return later({ ok: true, weather: copy(weather) }, 120); }
    }
  };
})(window);
