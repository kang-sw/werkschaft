  // --- inline frame assets: no external fetch from an opaque-origin frame ----
  // A topic-body frame's srcdoc names its shared stylesheet and scripts as
  // relative files (wswhiteboard framedDoc: wb-frame-<hash>.css/.js). The
  // frame is sandboxed without allow-same-origin, so its origin is opaque and
  // every mount re-fetches each of them through the browser's resource
  // loader outside the host's caches: Chromium kept a Resource entry and
  // about a quarter megabyte of renderer memory per load after collection
  // (ticket 261123 Phase 1 and 3). The host page, which owns the daemon's
  // origin, fetches each named asset once into memory (frameAssetLoad) and
  // mountFrame inlines the text as <style> and <script> right before it sets
  // the iframe's srcdoc. The server's data-srcdoc stays small and unchanged,
  // so a standalone page and an older client still load the files by name.
  //
  // Only the exact tags framedDoc writes, with a hashed wb-frame name, are
  // replaced, so a body's own markup cannot name another file for the host
  // to fetch. The sandbox is never touched: this adds no capability to the
  // frame, only moves bytes the frame would have loaded anyway. The session
  // page's CSP names no script-src or style-src (sessionPageCSP), so an
  // inline <style> and <script> run in the srcdoc document as they did as
  // files; the stylesheet has no url() or @import, and the scripts read no
  // document.currentScript, so no relative reference changes meaning.
  var frameAssetText = new Map(), frameAssetLoad = new Map(), frameAssetFail = new Map();
  var FRAME_ASSET_RE = /<link rel="stylesheet" href="(wb-frame-[0-9a-f]{12}\.css)">|<script src="(wb-frame-[0-9a-f]{12}\.js)"><\/script>/g;
  var FRAME_ASSET_RETRY_MS = 15000, FRAME_ASSET_TIMEOUT_MS = 5000;
  function frameAssetURL(name) {
    try { return new URL(name, doc.baseURI).href; } catch (x) { return ""; }
  }
  // frameAssetEscape keeps the text inside its element: the closing tag is
  // broken (\/ reads as / in a script string, regex or comment) and, in a
  // script, so is the comment opener that starts HTML's escaped script state.
  function frameAssetEscape(text, script) {
    if (!script) return text.replace(/<\/(style)/gi, "<\\/$1");
    return text.replace(/<\/(script)/gi, "<\\/$1").replace(/<!\-\-/g, "<\\!--");
  }
  // frameAssetFetch returns the promise of name's text (once per URL), or null
  // when the asset cannot be fetched now (no fetch, or it failed a moment
  // ago). A failure resolves null and is not cached beyond a short pause.
  function frameAssetFetch(name) {
    var url = frameAssetURL(name);
    if (!url || !window.fetch) return null;
    var p = frameAssetLoad.get(url);
    if (p) return p;
    var failed = frameAssetFail.get(url);
    if (failed && Date.now() - failed < FRAME_ASSET_RETRY_MS) return null;
    var ctl = window.AbortController ? new AbortController() : null;
    var timer = ctl ? setTimeout(function () { ctl.abort(); }, FRAME_ASSET_TIMEOUT_MS) : 0;
    p = fetch(url, { credentials: "same-origin", signal: ctl ? ctl.signal : undefined }).then(function (r) {
      var type = (r.headers.get("Content-Type") || "").split(";")[0].trim().toLowerCase();
      if (!r.ok || !/^(text\/css|text\/javascript|application\/javascript)$/.test(type)) throw new Error("frame asset");
      return r.text();
    }).then(function (text) {
      clearTimeout(timer);
      frameAssetText.set(url, text);
      return text;
    }, function () {
      clearTimeout(timer);
      frameAssetLoad.delete(url);
      frameAssetFail.set(url, Date.now());
      return null;
    });
    frameAssetLoad.set(url, p);
    return p;
  }
  // frameSrcdoc is srcdoc with its named assets inlined, or srcdoc itself
  // when any of them is not in memory yet (its fetch starts and a later mount
  // gets them) or the fetch failed: the frame then loads the files as before
  // and never fails to render.
  function frameSrcdoc(srcdoc) {
    if (typeof srcdoc !== "string" || srcdoc.indexOf("wb-frame-") < 0) return srcdoc;
    var cold = false;
    var out = srcdoc.replace(FRAME_ASSET_RE, function (tag, css, js) {
      var name = css || js, url = frameAssetURL(name), text = url ? frameAssetText.get(url) : undefined;
      if (text === undefined) { cold = true; frameAssetFetch(name); return tag; }
      return css ? "<style>" + frameAssetEscape(text, false) + "</style>" : "<script>" + frameAssetEscape(text, true) + "<\/script>";
    });
    return cold ? srcdoc : out;
  }
  // frameInlineWait is the promise of the assets placeholder p's document
  // still lacks (all settled, fetched or failed), or null when none is
  // outstanding; the paced mount waits for it once, so a page's first frames
  // do not load files by name.
  function frameInlineWait(p) {
    var s = p && p.getAttribute ? p.getAttribute("data-srcdoc") : "";
    if (!s || s.indexOf("wb-frame-") < 0) return null;
    var waits = [];
    s.replace(FRAME_ASSET_RE, function (tag, css, js) {
      var url = frameAssetURL(css || js), w = url && !frameAssetText.has(url) ? frameAssetFetch(css || js) : null;
      if (w) waits.push(w);
      return tag;
    });
    return waits.length ? Promise.all(waits) : null;
  }
  window.wbFrameSrcdoc = frameSrcdoc;
