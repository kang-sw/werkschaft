(function () {
  // File cards keep paths in records; capability answers live only in shell memory.
  // Outside links are revalidated on every load. Transient previews remain memory-only.
  var doc = document, root = doc.documentElement, cards = window.WsCards;
  if (!cards) return;
  var KIND = "preview", hooks = {}, lastRenderDiff = null, sessionEpoch = 0, sessionActive = true, panes = [], globalPreviews = [];
  function rid() { return root.hasAttribute("data-worktree") ? "host0" : hooks.rid || root.getAttribute("data-rid"); }
  function ridFor(card) { return card && card._global ? "host0" : rid(); }
  function isActive(card) { return card && !card._previewClosed && (card._global ? true : sessionActive); }
  function epochOf(card) { return card && card._global ? (card._globalEpoch || 0) : sessionEpoch; }
  function epochOk(card, epoch) {
    if (!card || card._previewClosed) return false;
    return card._global ? epoch === (card._globalEpoch || 0) : (sessionActive && epoch === sessionEpoch);
  }
  function hostPost(route, body, done) {
    if (typeof fetch !== "function") { done(false, wsT("js.post.nobrowser")); return; }
    fetch("/s/host0/" + route, {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify(body)
    }).then(function (r) {
      return r.text().then(function (s) {
        if (!r.ok) { done(false, (s || "").trim() || "HTTP " + r.status); return; }
        var v = {};
        try { v = JSON.parse(s); } catch (e) { v = {}; }
        done(true, v);
      }, function () { done(false, wsT("js.post.unreachable")); });
    }, function () { done(false, wsT("js.post.unreachable")); });
  }
  function shellMemo(name, count, size) {
    try { if (window.top.WsShell && window.top.WsShell.memo) return window.top.WsShell.memo(name, count, size); } catch (e) {}
    return window.WsShell && window.WsShell.memo ? window.WsShell.memo(name, count, size) : null;
  }
  function answerKey(d, card) {
    return d.out || attachmentURL.test(d.path) ? null :
      (card._global ? "host0" : root.hasAttribute("data-worktree") ? "wt:" + root.getAttribute("data-worktree") : rid()) + "\n" + (d.root || "") + "\n" + d.path + (d.line ? "\ntext=1" : "");
  }
  // Explorer preflight answers are one-shot, never part of a saved card record.
  var answers = new WeakMap();
  // LINE is the text view's line height in px (the stylesheet's .pv-txt), which
  // a jump to a line multiplies.
  var LINE = 18;

  function mk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function baseName(p) { var s = p.replace(/[\\/]+$/, ""); return s.slice(Math.max(s.lastIndexOf("/"), s.lastIndexOf("\\")) + 1) || p; }
  function ext(p) { var b = baseName(p), i = b.lastIndexOf("."); return i > 0 ? b.slice(i + 1).toLowerCase() : ""; }
  function local() { return root.hasAttribute("data-sysopen"); }
  // place splits an absolute path into its folder and its file name: the
  // host route takes a root and a path under it.
  function place(p) {
    var i = Math.max(p.lastIndexOf("/"), p.lastIndexOf("\\"));
    return { root: p.slice(0, i + 1), path: p.slice(i + 1) };
  }
  function query(d) {
    return "?path=" + encodeURIComponent(d.path) + (d.root ? "&root=" + encodeURIComponent(d.root) : "") + (d.line ? "&text=1" : "");
  }

  // OPAQUE keeps link handling unchanged, including outside-root PDFs. An
  // explorer explicitly asks the guarded preview route, whose pdf answer
  // alone opts a card into the native viewer.
  var OPAQUE = {};
  ("zip gz tgz bz2 xz zst 7z rar tar jar war pdf doc docx xls xlsx ppt pptx odt ods odp exe dll so dylib a o obj bin dat db sqlite class pyc wasm iso dmg img deb rpm msi apk " +
    "ttf otf woff woff2 eot mp3 wav flac aac m4a mov avi mkv wmv psd heic tif tiff").split(" ").forEach(function (x) { OPAQUE[x] = true; });
  function takes(path) { return !OPAQUE[ext(path)]; }

  var ICON = { image: "image", video: "film", audio: "file", pdf: "file-text", frame: "file-code", markdown: "file-text", diff: "file-diff", text: "file-text", none: "file" };
  function badge(v) {
    if (v.kind === "image") return wsT("js.preview.kind.image");
    if (v.kind === "video") return wsT("js.preview.kind.video");
    if (v.kind === "audio") return wsT("js.preview.kind.audio");
    if (v.kind === "pdf") return wsT("js.preview.kind.pdf");
    if (v.kind === "frame") return wsT("js.preview.kind.frame");
    if (v.kind === "markdown") return wsT("js.preview.kind.markdown");
    if (v.kind === "diff") return wsT("js.preview.kind.diff");
    if (v.kind === "text") return v.source ? wsT("js.preview.kind.source") : wsT("js.preview.kind.text");
    return "";
  }
  // guess is the header icon before the server has answered.
  function guess(path) {
    var x = ext(path);
    if (/^(png|jpe?g|gif|webp|avif|bmp|ico)$/.test(x)) return "image";
    if (/^(mp4|webm|mov|ogv|m4v)$/.test(x)) return "film";
    if (/^(mp3|wav|ogg|oga|flac|m4a|aac|opus)$/.test(x)) return "file";
    if (/^(html?|svg)$/.test(x)) return "file-code";
    if (/^(diff|patch)$/.test(x)) return "file-diff";
    return "file-text";
  }

  var attachmentURL = /^\/s\/[a-z0-9]{1,64}\/attachment\/[0-9a-f]{16}-[1-9][0-9]?\.(png|jpg|gif|webp|txt)$/;
  function openExternal(card) {
    if (!isActive(card)) return;
    var postFn = card._global ? (card.post || hostPost) : hooks.post;
    if (!postFn) return;
    var epoch = epochOf(card);
    var d = card.data, at = d.out ? place(d.path) : { root: d.root || "", path: d.path };
    postFn(attachmentURL.test(d.path) ? "open" : "fs/act", attachmentURL.test(d.path) ? { target: d.path } : { path: at.path, action: "open", root: at.root }, function (ok, v) {
      var toastFn = card._global ? (card.toast || hooks.toast) : hooks.toast;
      if (epochOk(card, epoch) && toastFn) toastFn(ok ? wsT("js.toast.openednative") : wsT("js.toast.openfail", v));
    });
  }
  // The header's own action, open in the default app, runs a host command:
  // only a browser on the daemon's machine is offered it, and the daemon
  // checks again.
  // The reload action loads the card again, whatever it shows: the route is
  // asked afresh (a new capability for a frame, so it works for a sandboxed
  // frame, whose window is opaque to the page), and the content is redrawn.
  // An HTML file also opens in a web card (webcard.js, which a page offers
  // a browser on the daemon's machine only), where its scripts run on a
  // proxy origin of its own; the registration route decides whether the
  // file is under the session root. Global previews omit session-bound openWeb.
  function actions(card) {
    var a = local() ? [{ icon: "external-link", title: wsT("js.preview.openext"), run: openExternal }] : [];
    if (!card._global) {
      if (window.WsWeb && /^html?$/.test(ext(card.data.path))) a.push({ icon: "globe", title: wsT("js.web.menu.open"), run: openWeb });
    }
    a.push({ icon: "refresh-cw", title: wsT("js.preview.reload"), run: function (c) { load(c, true); } });
    return a;
  }
  // openWeb opens the card's file in a web card, by the path the
  // registration route takes: relative to the session root, or absolute.
  function openWeb(card) {
    if (!sessionActive || card._previewClosed || card._global) return;
    var d = card.data, p = d.path;
    if (!d.out && d.root) p = d.root.replace(/[\\/]+$/, "") + "/" + d.path;
    window.WsWeb.open({ path: p });
  }
  function head(card, icon, text) {
    var d = card.data;
    if (typeof card.title === "function") card.title({ icon: icon, name: baseName(d.path), sub: d.path, badge: text });
    else if (typeof card.setTitle === "function") card.setTitle(baseName(d.path));
    if (typeof card.actions === "function") card.actions(actions(card));
  }
  function fill(card, node) {
    card.body.textContent = "";
    card.body.appendChild(node);
    card._previewFilled = true;
    if (!card._previewScroll) card.body.scrollTop = card.body.scrollLeft = 0;
    resumeView(card);
  }
  function viewState(card) {
    if (card._previewScroll || !card._previewFilled || !cards.viewLive(card.body)) return null;
    return { scrollTop: card.body.scrollTop, scrollLeft: card.body.scrollLeft,
      zoom: card._previewZoom || 1, zoomRaw: card._previewZoomRaw || 1 };
  }
  function restoreView(card, state) {
    card._previewFilled = false; card._previewScroll = state;
    state = state || { zoom: card.data.zoom || 1 };
    card._previewZoomKey = previewKey(card.data);
    card._previewZoom = normPreviewZoom(state.zoom);
    card._previewZoomRaw = state.zoomRaw || card._previewZoom;
  }
  function resumeView(card) {
    var state = card._previewScroll;
    if (!state || !card._previewFilled || !cards.viewLive(card.body)) return;
    card.body.scrollTop = state.scrollTop || 0; card.body.scrollLeft = state.scrollLeft || 0;
    card._previewScroll = null;
  }
  function note(card, text, offerOpen) {
    var box = mk("div", "pv-none");
    box.appendChild(mk("p", "", text));
    if (offerOpen && local()) {
      var b = mk("button", "btn", wsT("js.preview.openext"));
      b.type = "button";
      b.addEventListener("click", function () { openExternal(card); });
      box.appendChild(b);
    }
    fill(card, box);
  }

  // jump scrolls a text view to line and marks it.
  function jump(card, box, line) {
    card._previewScroll = null;
    var mark = mk("div", "pv-mark");
    mark.style.top = (line - 1) * LINE + "px";
    box.appendChild(mark);
    card.body.scrollTop = Math.max(0, (line - 1) * LINE - Math.round(card.body.clientHeight / 3));
  }
  // Token text is never HTML. Reject a lexer-normalized/mismatched answer
  // rather than changing the source (and content-search line offsets).
  function codeText(v) {
    var pre = mk("pre", "pv-txt"), lines = v.highlighted_lines, text = v.text || "";
    if (!Array.isArray(lines) || lines.map(function (line) { return (line || []).map(function (p) { return p.s; }).join(""); }).join("\n") !== text) {
      pre.textContent = text;
      return pre;
    }
    pre.className += " chroma";
    lines.forEach(function (line, i) {
      if (i) pre.appendChild(mk("span", "", "\n"));
      (line || []).forEach(function (p) { pre.appendChild(mk("span", p.c ? "t-" + p.c : "", p.s)); });
    });
    return pre;
  }
  function pdfView(card, v) {
    var box = mk("div", "pv-pdf"), link = mk("a", "btn pv-pdf-open", wsT("js.preview.pdf.open"));
    link.href = v.src;
    link.target = "_blank";
    link.rel = "noopener noreferrer";
    // Keep an unobtrusive escape hatch inside the preview even when the
    // browser advertises a viewer but a policy/plugin failure leaves it blank.
    box.appendChild(link);
    if (window.navigator && window.navigator.pdfViewerEnabled === true) {
      var frame = mk("iframe");
      frame.title = card.data.path;
      frame.setAttribute("referrerpolicy", "no-referrer");
      frame.addEventListener("error", function () {
        if (frame.parentNode === box) box.removeChild(frame);
        box.removeAttribute("data-viewer");
      });
      frame.src = v.src;
      box.setAttribute("data-viewer", "");
      box.appendChild(frame);
    }
    return box;
  }
  var ZOOM_STEPS = cards.zoomSteps || [0.25, 0.33, 0.5, 0.67, 0.75, 0.9, 1, 1.25, 1.5, 2];
  var MIN_ZOOM = ZOOM_STEPS[0], MAX_ZOOM = ZOOM_STEPS[ZOOM_STEPS.length - 1];
  var previewFrames = [];
  var zoomMsgBound = false;

  function normPreviewZoom(z) {
    if (cards.normZoom) return cards.normZoom(z);
    var n = Number(z);
    if (!isFinite(n) || n <= 0) return 1;
    var clamped = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, n));
    return Math.round(clamped * 100) / 100;
  }
  function stepPreviewZoomVal(cur, dir) {
    if (cards.stepZoom) return cards.stepZoom(cur, dir);
    if (dir === 0) return 1;
    var z = normPreviewZoom(cur);
    if (dir > 0) {
      for (var i = 0; i < ZOOM_STEPS.length; i++) {
        if (ZOOM_STEPS[i] > z + 1e-6) return ZOOM_STEPS[i];
      }
      return MAX_ZOOM;
    }
    for (var j = ZOOM_STEPS.length - 1; j >= 0; j--) {
      if (ZOOM_STEPS[j] < z - 1e-6) return ZOOM_STEPS[j];
    }
    return MIN_ZOOM;
  }
  function wheelPreviewZoomVal(cur, deltaY, deltaMode) {
    if (cards.wheelZoom) return cards.wheelZoom(cur, deltaY, deltaMode);
    var n = Number(cur);
    var base = isFinite(n) && n > 0 ? Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, n)) : 1;
    var dy = Number(deltaY);
    if (!isFinite(dy) || !dy) return base;
    // Discrete notch (line/page mode or >=48px, cf. gallery.js RAIL_WHEEL_MOUSE_PX) steps one
    // ZOOM_STEPS notch; a smooth trackpad pinch (<48px, pixel mode) stays continuous.
    if (deltaMode !== 0 || Math.abs(dy) >= 48) return stepPreviewZoomVal(base, dy < 0 ? 1 : -1);
    return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, base * Math.exp(-dy * 0.008)));
  }
  function previewZoomSvg(pathD) {
    return '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><path d="' + pathD + '"/></svg>';
  }
  function previewTxt(translated, key, fallback) {
    return translated && translated !== key ? translated : fallback;
  }
  function buildPreviewZoom(onAction) {
    if (cards.buildZoomGroup) return cards.buildZoomGroup(onAction);
    var grp = mk("span", "d-zoom-grp");
    if (grp.setAttribute) grp.setAttribute("role", "group");
    var tOut = previewTxt(typeof wsT === "function" ? wsT("js.preview.zoom.out") : "", "js.preview.zoom.out", "Zoom out");
    var tReset = previewTxt(typeof wsT === "function" ? wsT("js.preview.zoom.reset") : "", "js.preview.zoom.reset", "Reset zoom (100%)");
    var tIn = previewTxt(typeof wsT === "function" ? wsT("js.preview.zoom.in") : "", "js.preview.zoom.in", "Zoom in");
    var outBtn = mk("button", "ibtn d-zoom-btn d-zoom-out");
    outBtn.type = "button";
    outBtn.title = tOut;
    if (outBtn.setAttribute) outBtn.setAttribute("aria-label", tOut);
    outBtn.innerHTML = previewZoomSvg("M5 12h14");
    var pctBtn = mk("button", "d-zoom-pct", "100%");
    pctBtn.type = "button";
    pctBtn.title = tReset;
    if (pctBtn.setAttribute) pctBtn.setAttribute("aria-label", tReset);
    var inBtn = mk("button", "ibtn d-zoom-btn d-zoom-in");
    inBtn.type = "button";
    inBtn.title = tIn;
    if (inBtn.setAttribute) inBtn.setAttribute("aria-label", tIn);
    inBtn.innerHTML = previewZoomSvg("M12 5v14M5 12h14");
    grp._zp = { out: outBtn, pct: pctBtn, in: inBtn };
    grp.appendChild(outBtn);
    grp.appendChild(pctBtn);
    grp.appendChild(inBtn);
    if (grp.addEventListener) grp.addEventListener("click", function (e) { if (e.preventDefault) e.preventDefault(); if (e.stopPropagation) e.stopPropagation(); });
    if (outBtn.addEventListener) outBtn.addEventListener("click", function (e) { if (e.preventDefault) e.preventDefault(); if (e.stopPropagation) e.stopPropagation(); onAction(-1); });
    if (pctBtn.addEventListener) pctBtn.addEventListener("click", function (e) { if (e.preventDefault) e.preventDefault(); if (e.stopPropagation) e.stopPropagation(); onAction(0); });
    if (inBtn.addEventListener) inBtn.addEventListener("click", function (e) { if (e.preventDefault) e.preventDefault(); if (e.stopPropagation) e.stopPropagation(); onAction(1); });
    return grp;
  }
  function applyPreviewZoomGroup(grp, z) {
    if (cards.applyZoomGroup) { cards.applyZoomGroup(grp, z); return; }
    if (!grp) return;
    var pct = Math.round(z * 100), p = grp._zp;
    var outBtn = p && p.out, pctBtn = p && p.pct, inBtn = p && p.in;
    if (pctBtn) pctBtn.textContent = pct + "%";
    if (outBtn) outBtn.disabled = z <= MIN_ZOOM;
    if (inBtn) inBtn.disabled = z >= MAX_ZOOM;
    if (z === 1) grp.removeAttribute && grp.removeAttribute("data-zoom-custom");
    else grp.setAttribute && grp.setAttribute("data-zoom-custom", String(pct));
  }
  function applyPreviewZoomTarget(stage, z) {
    if (cards.applyZoomTarget) { cards.applyZoomTarget(stage, z); return; }
    if (!stage) return;
    if (z === 1) {
      if (stage.removeAttribute) stage.removeAttribute("data-zoom");
      if (stage.style) {
        if (stage.style.removeProperty) stage.style.removeProperty("--wb-zoom");
        else delete stage.style["--wb-zoom"];
      }
    } else {
      if (stage.setAttribute) stage.setAttribute("data-zoom", String(Math.round(z * 100)));
      if (stage.style) {
        if (stage.style.setProperty) stage.style.setProperty("--wb-zoom", String(z));
        else stage.style["--wb-zoom"] = String(z);
      }
    }
  }
  function persistZoom(card, wheel) {
    if (!card.save) return; // Inline panes have no durable record.
    clearTimeout(card._previewZoomTimer); card._previewZoomTimer = null;
    function save() {
      card._previewZoomTimer = null;
      var z = card._previewZoom || 1;
      if ((card.data.zoom || 1) === z) return;
      if (z === 1) delete card.data.zoom; else card.data.zoom = z;
      card.save();
    }
    if (wheel) card._previewZoomTimer = setTimeout(save, 180); else save();
  }
  function previewKey(d) {
    return (d.out ? "o:" : "r:") + (d.root || "") + "\n" + d.path + (d.line ? "#L" + d.line : "");
  }
  function clearPreviewFrame(owner) {
    if (owner) {
      owner._previewZoomStep = null;
      owner._previewZoomWheel = null;
    }
    for (var i = previewFrames.length - 1; i >= 0; i--) {
      if (previewFrames[i].owner === owner) previewFrames.splice(i, 1);
    }
  }
  function onPreviewZoomMessage(e) {
    if (!e || !e.source || !e.data || typeof e.data !== "object") return;
    var dir = e.data.wsPreviewZoom;
    if (dir !== 1 && dir !== -1 && dir !== 0) return;
    for (var i = previewFrames.length - 1; i >= 0; i--) {
      var item = previewFrames[i];
      if (!item.frame || !item.step) { previewFrames.splice(i, 1); continue; }
      if (item.frame.contentWindow && e.source === item.frame.contentWindow) {
        if (dir === 0) {
          item.step(0);
        } else if (typeof e.data.deltaY === "number" && isFinite(e.data.deltaY)) {
          if (e.data.deltaY) {
            if (item.wheel) item.wheel(e.data.deltaY, e.data.deltaMode);
            else item.step(dir);
          }
        } else {
          item.step(dir);
        }
        return;
      }
    }
  }
  function bindPreviewHostWheel(host, owner) {
    if (!host || !host.addEventListener || owner._previewWheelBound) return;
    owner._previewWheelBound = true;
    function wheel(e) {
      if (!e || e.defaultPrevented || e._wsZoomHandled || !(e.ctrlKey || e.metaKey) || (!owner._previewZoomStep && !owner._previewZoomWheel)) return;
      e._wsZoomHandled = true;
      if (e.preventDefault) e.preventDefault();
      if (typeof e.deltaY !== "number" || !isFinite(e.deltaY) || !e.deltaY) return;
      if (owner._previewZoomWheel) owner._previewZoomWheel(e.deltaY, e.deltaMode);
      else owner._previewZoomStep(e.deltaY < 0 ? 1 : -1);
    }
    host.addEventListener("wheel", wheel, { passive: false });
    return function () { host.removeEventListener("wheel", wheel); owner._previewWheelBound = false; };
  }
  function ensureZoomMsgListener() {
    if (zoomMsgBound || typeof window === "undefined" || !window.addEventListener) return;
    zoomMsgBound = true;
    window.addEventListener("message", onPreviewZoomMessage);
  }

  function draw(card, v) {
    var d = card.data, box;
    clearPreviewFrame(card);
    // Monospace text views are code, regardless of the HTML/SVG source flag;
    // rendered Markdown is prose. Use renderer kinds, not extensions or MIME.
    if (card.el && card.el.setAttribute) card.el.setAttribute("data-preview-kind", v.kind === "text" ? "code" : v.kind);
    if (typeof card.paint === "function") card.paint();
    head(card, ICON[v.kind] || "file", badge(v));
    if (v.kind === "image") {
      box = mk("div", "pv-img");
      var img = mk("img");
      img.alt = baseName(d.path);
      img.src = v.src;
      box.appendChild(img);
    } else if (v.kind === "video" || v.kind === "audio") {
      box = mk("div", v.kind === "video" ? "pv-vid" : "pv-audio");
      var media = mk(v.kind), turn = card.turn;
      media.controls = true;
      media.preload = "metadata";
      media.addEventListener("error", function () {
        // Ignore a late event from a replaced player or a pending reload.
        if (card.turn === turn && card.body.firstChild === box) {
          if (card.mediaError && card.mediaError(card)) return;
          draw(card, { kind: "none", reason: wsT("js.preview.media.unsupported") });
        }
      });
      media.src = v.src;
      box.appendChild(media);
    } else if (v.kind === "pdf") {
      box = pdfView(card, v);
    } else if (v.kind === "frame") {
      // allow-scripts without allow-same-origin: the document runs in an
      // opaque origin, apart from the dashboard page, its cookie, and its
      // routes. The capability route's own policy says the same.
      box = mk("div", "pv-sand");
      var cap = mk("div", "pv-cap");
      cap.appendChild(mk("span", "pv-cap-txt", wsT("js.preview.sandbox")));
      var stage = mk("div", "pv-sand-stage");
      var fr = mk("iframe");
      fr.setAttribute("sandbox", "allow-scripts");
      fr.setAttribute("referrerpolicy", "no-referrer");
      fr.title = d.path;
      fr.src = v.frame;
      stage.appendChild(fr);
      var pkey = previewKey(d);
      var sameKey = card._previewZoomKey === pkey;
      var curZ = sameKey && card._previewZoom ? normPreviewZoom(card._previewZoom) : 1;
      var curRaw = sameKey && typeof card._previewZoomRaw === "number" && isFinite(card._previewZoomRaw) && card._previewZoomRaw > 0 ? card._previewZoomRaw : curZ;
      card._previewZoomKey = pkey;
      card._previewZoom = curZ;
      card._previewZoomRaw = curRaw;
      var zoomGrp = buildPreviewZoom(function (dir) {
        if (card._previewZoomStep) card._previewZoomStep(dir);
      });
      function setFrameZoom(nextZ, nextRaw) {
        card._previewScroll = null;
        curZ = card._previewZoom = normPreviewZoom(nextZ);
        curRaw = card._previewZoomRaw = (typeof nextRaw === "number" && isFinite(nextRaw) && nextRaw > 0)
          ? Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, nextRaw))
          : curZ;
        applyPreviewZoomTarget(stage, curZ);
        applyPreviewZoomGroup(zoomGrp, curZ);
      }
      card._previewZoomStep = function (dir) {
        setFrameZoom(stepPreviewZoomVal(curZ, dir));
        persistZoom(card, false);
      };
      card._previewZoomWheel = function (deltaY, deltaMode) {
        var rawNext = wheelPreviewZoomVal(curRaw, deltaY, deltaMode);
        setFrameZoom(Math.round(rawNext * 100) / 100, rawNext);
        persistZoom(card, true);
      };
      var pendingScroll = card._previewScroll;
      setFrameZoom(curZ, curRaw);
      card._previewScroll = pendingScroll;
      cap.appendChild(zoomGrp);
      box.appendChild(cap);
      box.appendChild(stage);
      if (box.addEventListener) {
        box.addEventListener("wheel", function (e) {
          if (!e || e.defaultPrevented || e._wsZoomHandled || !(e.ctrlKey || e.metaKey)) return;
          e._wsZoomHandled = true;
          if (e.preventDefault) e.preventDefault();
          if (typeof e.deltaY !== "number" || !isFinite(e.deltaY) || !e.deltaY) return;
          if (card._previewZoomWheel) card._previewZoomWheel(e.deltaY, e.deltaMode);
        }, { passive: false });
      }
      previewFrames.push({ owner: card, frame: fr, step: card._previewZoomStep, wheel: card._previewZoomWheel });
      ensureZoomMsgListener();
    } else if (v.kind === "markdown") {
      box = mk("article", "md pv-md");
      box.innerHTML = v.html;
    } else if (v.kind === "diff") {
      box = mk("div", "pv-diff");
      var renderDiff = (card._global && card.renderDiff) || hooks.renderDiff || lastRenderDiff;
      (v.diff || []).forEach(function (f) {
        var sec = mk("section", "pv-dfile");
        if (f.path) sec.appendChild(mk("div", "pv-dpath", f.path));
        if (renderDiff) renderDiff(sec, f);
        box.appendChild(sec);
      });
    } else if (v.kind === "text") {
      box = mk("div", "pv-txtbox");
      if (v.source) box.appendChild(mk("div", "pv-cap", wsT("js.preview.source.note")));
      var wrap = mk("div", "pv-lines");
      wrap.appendChild(codeText(v));
      box.appendChild(wrap);
      fill(card, box);
      if (d.line) jump(card, wrap, d.line);
      return;
    } else {
      note(card, wsT("js.preview.none", v.reason || ""), true);
      return;
    }
    fill(card, box);
  }
  // ask requests what the card shows: the preview route, or for an outside
  // card a POST of its path to the outside-link route, whose answer has the
  // same shape.
  function ask(d, card) {
    var r = card ? ridFor(card) : rid();
    if (attachmentURL.test(d.path)) {
      return fetch(d.path, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
        if (!r.ok) return r;
        if (!/\.txt$/.test(d.path)) return { ok: true, json: function () { return Promise.resolve({kind: "image", src: d.path}); } };
        return r.text().then(function (text) {
          return { ok: true, json: function () { return Promise.resolve({kind: "text", text: text}); } };
        });
      });
    }
    if (!d.out) return fetch("/s/" + r + "/fs/preview" + query(d), { credentials: "same-origin", cache: "no-store" });
    return fetch("/s/" + r + "/fs/outside", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify({ path: d.path })
    });
  }
  // load asks for the card's file and draws the answer. The card keeps what
  // it shows until the answer is here; a later load cancels an earlier
  // one's answer.
  function load(card, reload) {
    if (!isActive(card)) return;
    var epoch = epochOf(card), d = card.data, turn = card.turn = (card.turn || 0) + 1;
    if (card.el && card.el.removeAttribute) card.el.removeAttribute("data-preview-kind");
    if (typeof card.paint === "function") card.paint();
    head(card, guess(d.path), "");
    var memo = shellMemo("ws.preview.answers", 16, 2 * 1024 * 1024), key = answerKey(d, card), cached = null;
    var saved = memo && key && !reload && memo.get(key);
    if (saved) {
      try {
        var split = saved.indexOf("\n"), v = JSON.parse(saved.slice(split + 1));
        if (v.kind === "frame" && Date.now() >= +saved.slice(0, split) + (v.ttl || 0) * 1000) memo.delete(key);
        else { cached = saved.slice(split + 1); draw(card, v); }
      } catch (e) { memo.delete(key); }
    }
    var answer = answers.get(d);
    answers.delete(d);
    var request = answer ? Promise.resolve(answer) : ask(d, card).then(function (r) {
      if (!r.ok) throw r.status;
      return r.json();
    });
    request.then(function (v) {
      if (!epochOk(card, epoch) || card.turn !== turn) return;
      var text = JSON.stringify(v);
      if (memo && key) {
        if (v.kind && v.kind !== "none") memo.set(key, Date.now() + "\n" + text);
        else memo.delete(key);
      }
      if (text !== cached) {
        if (cached && !card._previewScroll) card._previewScroll = viewState(card);
        draw(card, v);
      }
    }, function (status) {
      if (!epochOk(card, epoch) || card.turn !== turn) return;
      if (memo && key) memo.delete(key);
      head(card, "file", "");
      note(card, status === 403 ? wsT("js.preview.protected") : status === 404 ? wsT(d.out ? "js.preview.gone" : "js.preview.missing") : wsT("js.preview.failed"), false);
    });
  }
  function isDocked(card) { return !!(card.pinned || card.convo); }
  function slots() { return cards.list(KIND).filter(function (c) { return c.preview && !isDocked(c); }); }
  function state(card) { return isDocked(card) ? "pinned" : card.preview ? "preview" : "open"; }
  function changed(card) {
    card.el.setAttribute("data-file-state", state(card));
    var label = card.fileState;
    if (label) {
      label.textContent = wsT("js.preview.state.preview");
      label.hidden = state(card) !== "preview";
    }
    doc.dispatchEvent(new Event("ws-file-cards"));
  }
  function promote(card) {
    if (!card.preview) return;
    card.preview = false;
    changed(card);
    cards.relayout();
  }
  function matches(card, data) {
    return card.data.path === data.path && !card.data.out === !data.out && (card.data.root || "") === (data.root || "");
  }

  function clearBody(card) {
    if (card.body.querySelectorAll) Array.prototype.forEach.call(card.body.querySelectorAll("video, audio"), function (media) {
      media.pause();
      media.removeAttribute("src");
      media.load();
    });
    card.body.textContent = "";
  }
  function stop(card) {
    clearTimeout(card._previewZoomTimer); card._previewZoomTimer = null;
    card._previewClosed = true;
    card.turn = (card.turn || 0) + 1;
    card.mediaError = null;
    clearPreviewFrame(card);
    clearBody(card);
  }
  cards.register(KIND, {
    viewState: viewState, restoreView: restoreView, sized: resumeView,
    open: function (card) {
      card._previewClosed = false;
      // The flag and state label never enter card.data or the stored record.
      if (!card.fileState) {
        card.preview = false;
        card.fileState = mk("span", "pv-state");
        card.name.parentNode.insertBefore(card.fileState, card.name.nextSibling);
        card.el.addEventListener("dblclick", function (e) {
          if (e.target.closest(".bc-hd") && !e.target.closest("button")) promote(card);
        });
      }
      bindPreviewHostWheel(card.el, card);
      changed(card);
      load(card);
    },
    close: function (card) { stop(card); if (sessionActive) doc.dispatchEvent(new Event("ws-file-cards")); },
    // Both pinning and unpinning end the transient preview state.
    pinned: function (card) { card.preview = false; changed(card); }
  });

  function findGlobalPreview(cardOrId) {
    if (!cardOrId) return -1;
    for (var i = 0; i < globalPreviews.length; i++) {
      if (globalPreviews[i] === cardOrId || (typeof cardOrId === "string" && globalPreviews[i].id === cardOrId)) return i;
    }
    return -1;
  }
  function normGlobalData(d) {
    var out = { root: String(d && d.root || ""), path: String(d && d.path || "") };
    if (d && +d.line > 0) out.line = Math.floor(+d.line);
    if (d && d.zoom > 0 && d.zoom !== 1) out.zoom = normPreviewZoom(d.zoom);
    return out;
  }
  function unmountGlobal(cardOrId) {
    var i = findGlobalPreview(cardOrId);
    if (i < 0) return false;
    var card = globalPreviews.splice(i, 1)[0];
    card._globalEpoch = (card._globalEpoch || 0) + 1;
    stop(card);
    if (card._unbindGlobalWheel) { card._unbindGlobalWheel(); card._unbindGlobalWheel = null; }
    return true;
  }
  function updateGlobal(cardOrId, data) {
    var i = findGlobalPreview(cardOrId);
    if (i < 0) return false;
    var card = globalPreviews[i], next = normGlobalData(data);
    if (!next.path || (next.root === (card.data.root || "") && next.path === card.data.path && (next.line || 0) === (card.data.line || 0))) return false;
    card.data = next;
    card._globalEpoch = (card._globalEpoch || 0) + 1;
    load(card);
    return true;
  }
  function mountGlobal(card) {
    if (!card || !card.body) return null;
    if (card.id) unmountGlobal(card.id);
    card._global = true;
    card._previewClosed = false;
    card._globalEpoch = (card._globalEpoch || 0) + 1;
    card.el = card.el || card.body;
    card.data = normGlobalData(card.data);
    if (!card._previewScroll && card.data.zoom > 0) {
      card._previewZoomKey = previewKey(card.data);
      card._previewZoom = normPreviewZoom(card.data.zoom);
      card._previewZoomRaw = card._previewZoom;
    }
    card._unbindGlobalWheel = bindPreviewHostWheel(card.el, card);
    globalPreviews.push(card);
    load(card);
    return {
      card: card, shown: function () { resumeView(card); },
      reload: function () { load(card, true); },
      update: function (data) { return updateGlobal(card, data); },
      unmount: function () { return unmountGlobal(card); }
    };
  }

  window.WsPreview = {
    // setup hands the kind the page's own pieces: renderDiff (the commit
    // window's file diff renderer), post (a session write route), toast.
    setup: function (h) {
      hooks = h || {};
      if (hooks.renderDiff) lastRenderDiff = hooks.renderDiff;
      sessionActive = true;
    },
    unmount: function () {
      sessionActive = false;
      sessionEpoch++;
      cards.list(KIND).forEach(stop);
      panes.forEach(function (pane) { pane.close(true); });
      panes = [];
      previewFrames = previewFrames.filter(function (item) { return !!(item && item.owner && item.owner._global); });
      answers = new WeakMap();
      hooks = {};
    },
    viewState: viewState, restoreView: restoreView, resumeView: resumeView,
    mountGlobal: mountGlobal,
    unmountGlobal: unmountGlobal,
    updateGlobal: updateGlobal,
    takes: takes,
    // A memory-only surface using the very same loaders and renderers as cards.
    // It never enters WsCards, so existing durable/pinned cards stay untouched.
    createPane: function (el, closed, opts) {
      opts = opts || {};
      var header = mk("header", "file-preview-head"), name = mk("strong"), path = mk("span", "file-preview-path");
      var keep = mk("button", "btn", wsT("js.preview.keep")), exit = mk("button", "ibtn");
      keep.type = exit.type = "button";
      exit.innerHTML = cards.icon("x");
      exit.title = wsT("js.card.close");
      exit.setAttribute("aria-label", exit.title);
      header.appendChild(name); header.appendChild(path);
      (opts.leadingControls || []).forEach(function (control) { header.appendChild(control); });
      var actionBar = opts.renderActions ? mk("span", "d-exp-acts") : null;
      if (actionBar) header.appendChild(actionBar);
      header.appendChild(keep); header.appendChild(exit);
      var body = mk("div", "file-preview-body"), current = null, destroyed = false;
      el.appendChild(header); el.appendChild(body);
      el.hidden = true;
      var view = {
        el: el, body: body, paint: function () {}, actions: function (items) {
          if (!actionBar) return;
          actionBar.textContent = "";
          items.forEach(function (action) {
            var button = mk("button", "ibtn"); button.type = "button";
            button.innerHTML = cards.icon(action.icon); button.title = action.title;
            button.setAttribute("aria-label", action.title);
            button.onclick = function () { action.run(view); };
            actionBar.appendChild(button);
          });
        },
        title: function (v) { name.textContent = v.name; path.textContent = v.sub; path.title = v.sub; },
        close: function () { pane.close(); }
      };
      var unbindWheel = bindPreviewHostWheel(el, view);
      var pane = {
        open: function (p, o) {
          if (!sessionActive || destroyed) return;
          if (panes.indexOf(pane) < 0) panes.push(pane);
          view._previewClosed = false;
          current = { path: p, options: o || {} };
          view.data = { path: p };
          if (o && o.root) view.data.root = o.root;
          if (o && o.line) view.data.line = o.line;
          restoreView(view, o && o.scrollTop != null ? o : null);
          if (o && o.zoom > 0) {
            view._previewZoomKey = previewKey(view.data);
            view._previewZoom = normPreviewZoom(o.zoom);
            view._previewZoomRaw = view._previewZoom;
          }
          view.mediaError = o && o.mediaError;
          if (o && o.answer) answers.set(view.data, o.answer);
          clearPreviewFrame(view);
          clearBody(view);
          el.hidden = false;
          load(view);
          if (opts.onOpen) opts.onOpen(current);
        },
        close: function (silent) {
          if (!current) return null;
          var previous = current, hadFocus = el.contains(doc.activeElement);
          // A surface transfer must revalidate the file and mint fresh sandbox
          // capabilities, not reuse an arbitrarily old explorer preflight.
          previous = { path: previous.path, options: Object.assign({}, previous.options) };
          if (view._previewZoom > 0) previous.zoom = view._previewZoom;
          delete previous.options.answer;
          current = null;
          // Increment, never reset: an old answer must not match a later open.
          view._previewClosed = true;
          view.turn = (view.turn || 0) + 1;
          view.mediaError = null;
          view._previewZoom = null;
          view._previewZoomRaw = null;
          view._previewZoomKey = null;
          clearPreviewFrame(view);
          clearBody(view);
          el.hidden = true;
          if (closed && !silent) closed(hadFocus);
          if (opts.onClose) opts.onClose(previous, hadFocus, silent);
          return previous;
        },
        viewState: function () {
          if (!current) return undefined;
          var state = viewState(view);
          return state && Object.assign({ path: current.path, root: view.data.root || "", line: view.data.line }, state);
        },
        resumeView: function () { resumeView(view); },
        current: function () { return current; },
        destroy: function () {
          if (destroyed) return;
          destroyed = true;
          pane.close(true);
          var index = panes.indexOf(pane);
          if (index >= 0) panes.splice(index, 1);
          if (unbindWheel) unbindWheel();
          keep.removeEventListener("click", onKeep);
          exit.removeEventListener("click", onExit);
          el.removeEventListener("keydown", onKey);
          if (actionBar) actionBar.textContent = "";
        }
      };
      function onKeep() {
        var previous = pane.close();
        if (previous) window.WsPreview.open(previous.path, Object.assign({}, previous.options, previous.zoom ? { keep: true, zoom: previous.zoom } : { keep: true }));
      }
      function onExit() { pane.close(); }
      function onKey(e) {
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); pane.close(); }
      }
      keep.addEventListener("click", onKeep);
      exit.addEventListener("click", onExit);
      el.addEventListener("keydown", onKey);
      return pane;
    },
    state: function (path, o) {
      var data = { path: path, root: o && o.root, out: o && o.out };
      var card = cards.list(KIND).filter(function (c) { return matches(c, data); })[0];
      return card ? state(card) : "";
    },
    // open shows the file at path (relative to the browsing root) in a
    // preview card. o.root is a root the explorer changed to; o.line a line
    // to show, which also asks for the file as plain text; o.out marks path
    // as the absolute path of a linked file outside the session root.
    // o.origin is the exact validated topic node for one-time placement;
    // it is never part of the kind's persisted data or sandbox capability.
    // o.answer reuses explorer preflight; o.mediaError offers its row menu.
    // o.keep opens for real (double click/Enter); default callers preview.
    // None is persisted: restored cards request fresh content as usual.
    open: function (path, o) {
      if (!sessionActive) return null;
      o = o || {};
      var data = { path: path };
      if (o.out) data.out = true;
      else {
        if (o.root) data.root = o.root;
        if (o.line > 0) data.line = o.line;
      }
      if (o.answer) answers.set(data, o.answer);
      var card = cards.list(KIND).filter(function (c) {
        return matches(c, data);
      })[0];
      if (card) {
        if (o.keep) promote(card);
        card.data = data;
        card.save();
        if (card.preview && !isDocked(card)) card.bump(o.origin);
        load(card);
      } else if (!o.keep && (card = slots()[0])) {
        card.data = data;
        card.bump(o.origin);
        load(card);
      } else {
        card = cards.open(KIND, data, undefined, o.origin);
        if (card) card.preview = !o.keep;
      }
      if (!card) return null;
      if (o.zoom > 0) {
        card._previewZoomKey = previewKey(data);
        card._previewZoom = normPreviewZoom(o.zoom);
        card._previewZoomRaw = card._previewZoom;
      }
      changed(card);
      cards.relayout();
      card.mediaError = o.mediaError || null;
      card.fold(false);
      card.show();
      return card;
    }
  };
})();
