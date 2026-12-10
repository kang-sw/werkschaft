  function scrollSessionKey() { return opt && opt.key.slice("ws.dashboard.cards.".length); }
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
    var out = {}, store = viewStore();
    if (table && store) store.keys(table.prefix).forEach(function (fullKey) {
      var key = fullKey.slice(table.prefix.length), raw;
      try { raw = JSON.parse(store.get(fullKey)); } catch (e) { return; }
      var enc = scrollEncode(scrollDecode(raw));
      if (!enc) return;
      if (raw.k != null) enc.k = raw.k;
      out[key] = enc;
    });
    return out;
  }
  function exportViewState() {
    var key = scrollSessionKey(), now = Date.now(), current = scrollExportTable(viewTable(false));
    var d = { v: 1, global: { ts: now, cards: scrollExportTable(viewTable(true)) }, sessions: {} };
    if (key && Object.keys(current).length) d.sessions[key] = { ts: now, cards: current };
    return d;
  }
  function importViewState(d) {
    if (!d || d.v !== 1 || !d.sessions || !d.global) return;
    function hydrate(table, row) {
      var store = viewStore();
      if (!table || !store || !row || !row.cards || typeof row.cards !== "object" || Array.isArray(row.cards)) return;
      Object.keys(row.cards).forEach(function (key) {
        if (store.has(table.prefix + key)) return;
        var enc = row.cards[key], state = scrollDecode(enc);
        if (state) viewWrite(table, key, state, enc.k);
      });
    }
    hydrate(viewTable(false), d.sessions[scrollSessionKey()]); hydrate(viewTable(true), d.global);
  }
