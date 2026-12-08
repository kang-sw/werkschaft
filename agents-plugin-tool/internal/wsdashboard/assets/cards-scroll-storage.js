  var cardScrollKey = "ws.dashboard.card-scroll.v1";
  function scrollSessionKey() { return opt && opt.key.slice("ws.dashboard.cards.".length); }
  function scrollDoc() {
    try {
      var raw = window.sessionStorage.getItem(cardScrollKey), d = raw && JSON.parse(raw);
      if (!d) return { v: 1, global: { ts: 0, cards: {} }, sessions: {} };
      if (d.v !== 1 || !d.sessions || typeof d.sessions !== "object" || Array.isArray(d.sessions) || !d.global || !d.global.cards) throw new Error("invalid card view");
      Object.keys(d.sessions).forEach(function (key) { var r = d.sessions[key]; if (!r || typeof r !== "object" || !r.cards || typeof r.cards !== "object" || Array.isArray(r.cards)) delete d.sessions[key]; });
      return d;
    } catch (e) {
      try { window.sessionStorage.removeItem(cardScrollKey); } catch (_) {}
      return { v: 1, global: { ts: 0, cards: {} }, sessions: {} };
    }
  }
  function scrollEncode(s) {
    if (!s || typeof s !== "object") return null;
    var r = { x: Number.isFinite(s.scrollLeft) ? Math.max(0, s.scrollLeft) : 0, y: Number.isFinite(s.scrollTop) ? Math.max(0, s.scrollTop) : 0 };
    var frame = cleanFrame(s.frame);
    if (frame && (frame.x || frame.y || frame.targets.length)) r.frame = frame;
    if (s.inlinePreview && typeof s.inlinePreview.path === "string") {
      r.inlinePreview = Object.assign({ path: s.inlinePreview.path, root: s.inlinePreview.root || "", line: s.inlinePreview.line }, scrollDecode(scrollEncode(s.inlinePreview)));
    }
    if (s.zoom > 0 && s.zoom !== 1) r.zoom = s.zoom;
    if (s.zoomRaw > 0 && s.zoomRaw !== 1) r.zoomRaw = s.zoomRaw;
    return r.x || r.y || r.frame || r.inlinePreview || r.zoom || r.zoomRaw ? r : null;
  }
  function scrollDecode(s) {
    if (!s || typeof s !== "object" || !Number.isFinite(s.x) || !Number.isFinite(s.y)) return null;
    return { scrollTop: Math.max(0, s.y), scrollLeft: Math.max(0, s.x), frame: cleanFrame(s.frame), inlinePreview: s.inlinePreview,
      zoom: Number.isFinite(s.zoom) && s.zoom > 0 ? s.zoom : 1, zoomRaw: Number.isFinite(s.zoomRaw) && s.zoomRaw > 0 ? s.zoomRaw : 1 };
  }
  function scrollExportTable(table) {
    var out = {};
    if (table) table.forEach(function (text, key) {
      var s = scrollEncode(viewRead(table, key)); if (s) out[key] = s;
    });
    // viewWrite moves a changed card to the end of its table, giving stable update order.
    Object.keys(out).slice(0, Math.max(0, Object.keys(out).length - 32)).forEach(function (key) { delete out[key]; });
    return out;
  }
  function exportViewState() {
    var d = scrollDoc(), key = scrollSessionKey(), now = Date.now(), current = scrollExportTable(viewTable(false));
    if (key) { if (Object.keys(current).length) d.sessions[key] = { ts: now, cards: current }; else delete d.sessions[key]; }
    d.global = { ts: now, cards: scrollExportTable(viewTable(true)) };
    var keys = Object.keys(d.sessions).sort(function (a, b) { return (d.sessions[a].ts || 0) - (d.sessions[b].ts || 0); });
    while (keys.length > 50) delete d.sessions[keys.shift()];
    var json = JSON.stringify(d);
    while (new TextEncoder().encode(json).length > 262144) {
      if (keys.length) delete d.sessions[keys.shift()];
      else { var globals = Object.keys(d.global.cards); if (!globals.length) break; delete d.global.cards[globals[0]]; }
      json = JSON.stringify(d);
    }
    return d;
  }
  function importViewState(d) {
    if (!d || d.v !== 1 || !d.sessions || !d.global) return;
    function hydrate(table, row) {
      if (!table || table.size || !row || !row.cards || typeof row.cards !== "object" || Array.isArray(row.cards)) return;
      Object.keys(row.cards).slice(-32).forEach(function (key) { var state = scrollDecode(row.cards[key]); if (state) viewWrite(table, key, state); });
    }
    hydrate(viewTable(false), d.sessions[scrollSessionKey()]); hydrate(viewTable(true), d.global);
  }
