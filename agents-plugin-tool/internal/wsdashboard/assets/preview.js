(function () {
  var doc = document, root = doc.documentElement, cards = window.WsCards;
  if (!cards) return;
  var KIND = "preview", hooks = {}, lastRenderDiff = null, sessionEpoch = 0, sessionActive = true, panes = [], globalPreviews = [];
  var unloadAllowed = false, beforeUnloadBound = false;
  var MEDIA_OR_FRAME_KINDS = { image: true, video: true, audio: true, pdf: true, frame: true };
  var EYE_READONLY_REASONS = {
    outside_file: true, too_large: true, binary: true, git_path: true,
    sensitive_path: true, startup_guard: true, symlink_escape: true,
    remote_viewer: true, attachment: true, readonly_fs: true
  };
  var READONLY_REASON_KEYS = {
    remote_viewer: "js.preview.edit.ro.remote_viewer",
    outside_file: "js.preview.edit.ro.outside_file",
    attachment: "js.preview.edit.ro.attachment",
    git_path: "js.preview.edit.ro.git_path",
    sensitive_path: "js.preview.edit.ro.sensitive_path",
    startup_guard: "js.preview.edit.ro.startup_guard",
    symlink_escape: "js.preview.edit.ro.symlink_escape",
    too_large: "js.preview.edit.ro.too_large",
    binary: "js.preview.edit.ro.binary",
    unsupported_kind: "js.preview.edit.ro.unsupported_kind",
    readonly_fs: "js.preview.edit.ro.readonly_fs"
  };
  var PV_ICONS = {
    "eye": '<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>',
    "save": '<path d="M15.2 3a2 2 0 0 1 1.4.6l3.8 3.8a2 2 0 0 1 .6 1.4V19a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z"/><path d="M17 21v-7a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v7"/><path d="M7 3v4a1 1 0 0 0 1 1h7"/>',
    "rotate-ccw": '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>',
    "alert-triangle": '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>',
    "x": '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>'
  };
  function pvSvg(name) {
    return '<svg class="pv-li" viewBox="0 0 24 24" aria-hidden="true">' + (PV_ICONS[name] || "") + "</svg>";
  }
  function directChild(el, cls) {
    if (!el || !el.firstElementChild) return null;
    for (var n = el.firstElementChild; n; n = n.nextElementSibling) {
      if (n.classList && n.classList.contains(cls)) return n;
    }
    return null;
  }
  function textMetrics(str) {
    var lines = 1, bytes = 0;
    for (var i = 0; i < str.length; i++) {
      var c = str.charCodeAt(i);
      if (c === 0x0a) lines++;
      if (c <= 0x7f) bytes++;
      else if (c <= 0x7ff) bytes += 2;
      else if (c >= 0xd800 && c <= 0xdbff && i + 1 < str.length &&
        str.charCodeAt(i + 1) >= 0xdc00 && str.charCodeAt(i + 1) <= 0xdfff) {
        bytes += 4;
        i++;
      } else bytes += 3;
    }
    return { lines: lines, bytes: bytes };
  }
  function shortSha(sha) { return sha ? String(sha).slice(0, 8) : "--------"; }
  function formatCount(n) {
    try { return Number(n || 0).toLocaleString(); } catch (e) { return String(n || 0); }
  }
  function readonlyReasonText(reason) {
    var k = (reason && READONLY_REASON_KEYS[reason]) || "js.preview.edit.ro.generic";
    return wsT(k);
  }
  function isEditAttemptKey(e) {
    if (!e || e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return false;
    if (e.key === "Backspace" || e.key === "Delete" || e.key === "Enter") return true;
    return typeof e.key === "string" && e.key.length === 1;
  }
  function isSaveShortcut(e) {
    return !!(e && (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && String(e.key || "").toLowerCase() === "s");
  }
  function isCardDirty(st) {
    return !!(st && !st.viewOnly && st.sourceLoaded && st.draftText !== st.baseText);
  }
  function isCardEditing(card) {
    var st = card && card._pvEdit;
    if (!st) return false;
    return !st.viewOnly || isCardDirty(st) || !!(st.editor && doc.activeElement === st.editor);
  }
  function hasDirtyPreview() {
    var list = cards.list(KIND);
    for (var i = 0; i < list.length; i++) if (isCardDirty(list[i]._pvEdit)) return true;
    for (var j = 0; j < globalPreviews.length; j++) if (isCardDirty(globalPreviews[j]._pvEdit)) return true;
    return false;
  }
  function onBeforeUnload(e) {
    if (unloadAllowed || !hasDirtyPreview()) return;
    e.preventDefault();
    e.returnValue = "";
  }
  if (!beforeUnloadBound && typeof window !== "undefined" && window.addEventListener) {
    beforeUnloadBound = true;
    window.addEventListener("beforeunload", onBeforeUnload);
  }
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
  var answers = new WeakMap();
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
  function place(p) {
    var i = Math.max(p.lastIndexOf("/"), p.lastIndexOf("\\"));
    return { root: p.slice(0, i + 1), path: p.slice(i + 1) };
  }
  function query(d) {
    return "?path=" + encodeURIComponent(d.path) + (d.root ? "&root=" + encodeURIComponent(d.root) : "") + (d.line ? "&text=1" : "");
  }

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
  function actions(card) {
    var a = local() ? [{ icon: "external-link", title: wsT("js.preview.openext"), run: openExternal }] : [];
    if (!card._global) {
      if (window.WsWeb && /^html?$/.test(ext(card.data.path))) a.push({ icon: "globe", title: wsT("js.web.menu.open"), run: openWeb });
    }
    var st = !card._isPane && card._pvEdit;
    if (st && st.showEye && st.eyeBtn) a.push(st.eyeBtn);
    a.push({ icon: "refresh-cw", title: wsT("js.preview.reload"), run: function (c) { requestReload(c); } });
    return a;
  }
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
    card._scrollFillReset = true;
    card._previewShownKey = previewKeyNoLine(card.data);
    card.body.textContent = "";
    card.body.appendChild(node);
    card._previewFilled = true; card._previewDrawTurn = card.turn;
    if (!card._previewScroll) card.body.scrollTop = card.body.scrollLeft = 0;
    if (typeof cards !== "undefined" && cards && cards.scrollFill) cards.scrollFill(card);
    else card._scrollFillReset = false;
    resumeView(card);
  }
  function viewState(card) {
    var state = typeof cards !== "undefined" && cards && cards.scrollState ? cards.scrollState(card, card._previewScroll, card._previewFilled) :
      card._previewScroll || (card._previewFilled && (!cards.viewLive || cards.viewLive(card.body)) ? { scrollTop: card.body.scrollTop, scrollLeft: card.body.scrollLeft } : card._lastScroll);
    var frame = typeof cards !== "undefined" && cards && cards.frameState ? cards.frameState(card) : card._previewFramePending || card._previewFrameScroll;
    return state || frame ? Object.assign({}, state, { zoom: card._previewZoom || 1, zoomRaw: card._previewZoomRaw || 1, frame: frame || undefined }) : null;
  }
  function restoreView(card, state) {
    card._previewFilled = false; card._previewScroll = state;
    if (typeof cards !== "undefined" && cards && cards.frameRestore) cards.frameRestore(card, state && state.frame);
    state = state || { zoom: card.data.zoom || 1 };
    card._previewZoomKey = previewKey(card.data);
    card._previewZoom = normPreviewZoom(state.zoom);
    card._previewZoomRaw = state.zoomRaw || card._previewZoom;
  }
  function resumeView(card) {
    if (typeof cards !== "undefined" && cards && cards.scrollResume) { cards.scrollResume(card, "_previewScroll", card._previewFilled); return; }
    var state = card._previewScroll;
    if (!state || !card._previewFilled || (cards.viewLive && !cards.viewLive(card.body))) return;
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

  function jump(card, box, line) {
    card._previewScroll = null;
    var mark = mk("div", "pv-mark");
    mark.style.top = (line - 1) * LINE + "px";
    box.appendChild(mark);
    card.body.scrollTop = Math.max(0, (line - 1) * LINE - Math.round(card.body.clientHeight / 3));
  }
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
  function previewKeyNoLine(d) { return previewKey(Object.assign({}, d, { line: 0 })); }
  function resetPreviewScroll(card, d) {
    if (!d.line && (!card.data || previewKeyNoLine(card.data) === previewKeyNoLine(d))) return;
    card._previewScroll = card._previewFramePending = card._previewFrameScroll = card._lastScroll = null;
    card._previewFilled = false; card._previewShownKey = null;
    if (typeof cards !== "undefined" && cards && cards.frameUnbind) cards.frameUnbind(card);
  }
  function carryPreviewScroll(card, d, reload) {
    if (!d.line && (reload === true || card._previewShownKey === previewKeyNoLine(d))) {
      var state = viewState(card);
      if (!card._previewScroll) card._previewScroll = state;
      if (state && state.frame && typeof cards !== "undefined" && cards && cards.frameRestore) cards.frameRestore(card, state.frame);
    }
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

  function captureScrollRatio(el) {
    if (!el) return { top: 0, ratio: 0 };
    var top = el.scrollTop || 0, max = Math.max(0, (el.scrollHeight || 0) - (el.clientHeight || 0));
    return { top: top, ratio: max > 0 ? top / max : 0 };
  }
  function applyScrollRatio(el, snap) {
    if (!el || !snap) return;
    var max = Math.max(0, (el.scrollHeight || 0) - (el.clientHeight || 0));
    if (max <= 0) { el.scrollTop = 0; return; }
    el.scrollTop = snap.ratio > 0 ? Math.round(snap.ratio * max) : Math.min(snap.top || 0, max);
  }
  function clearEditTimers(st) {
    if (!st) return;
    if (st.savedTimer) { clearTimeout(st.savedTimer); st.savedTimer = 0; }
    if (st.footerTimer) { clearTimeout(st.footerTimer); st.footerTimer = 0; }
    if (st.eyeFlashTimer) { clearTimeout(st.eyeFlashTimer); st.eyeFlashTimer = 0; }
    if (st.eyePopTimer) { clearTimeout(st.eyePopTimer); st.eyePopTimer = 0; }
  }
  function unbindPopDoc(st) {
    if (st && st.unbindPopDoc) { st.unbindPopDoc(); st.unbindPopDoc = null; }
  }
  function hideEyePopover(st) {
    if (!st) return;
    if (st.eyePopTimer) { clearTimeout(st.eyePopTimer); st.eyePopTimer = 0; }
    unbindPopDoc(st);
    st.eyePopOpen = false;
    if (st.eyePop) st.eyePop.classList.remove("is-open");
  }
  function scheduleEyePopoverFade(st) {
    if (!st) return;
    if (st.eyePopTimer) clearTimeout(st.eyePopTimer);
    st.eyePopTimer = setTimeout(function () {
      st.eyePopTimer = 0;
      if (!st.eyePopHover && !st.eyePopFocus) hideEyePopover(st);
    }, 2500);
  }
  function positionEyePopover(st) {
    if (!st || !st.eyePop || !st.eyeBtn || !st.inner) return;
    var innerRect = st.inner.getBoundingClientRect ? st.inner.getBoundingClientRect() : null;
    var eyeRect = st.eyeBtn.getBoundingClientRect ? st.eyeBtn.getBoundingClientRect() : null;
    if (!innerRect || !eyeRect || !innerRect.width) return;
    var pop = st.eyePop;
    var popW = pop.offsetWidth || Math.min(280, Math.max(180, innerRect.width - 16));
    var eyeCenterX = (eyeRect.left + eyeRect.width / 2) - innerRect.left;
    var topPx = Math.round(eyeRect.bottom - innerRect.top + 6);
    var maxLeft = Math.max(8, innerRect.width - popW - 8);
    var leftPx = Math.round(Math.max(8, Math.min(eyeCenterX - popW / 2, maxLeft)));
    var caretPx = Math.round(Math.max(12, Math.min(eyeCenterX - leftPx - 4, popW - 20)));
    pop.style.top = topPx + "px";
    pop.style.left = leftPx + "px";
    pop.style.right = "auto";
    pop.style.setProperty("--pv-eye-caret", caretPx + "px");
  }
  function openEyePopover(st, customText, allowUnlock) {
    if (!st || !st.eyePop || !st.eyePopAct) return;
    var canUnlock = allowUnlock !== undefined ? !!allowUnlock : !!st.editable;
    st.eyePop.classList.toggle("is-readonly", !canUnlock);
    if (canUnlock) {
      st.eyePopAct.disabled = false;
      st.eyePopAct.textContent = customText || wsT("js.preview.edit.locked_pop");
    } else {
      st.eyePopAct.disabled = true;
      st.eyePopAct.textContent = customText || readonlyReasonText(st.readonlyReason);
    }
    st.eyePopOpen = true;
    st.eyePop.classList.add("is-open");
    positionEyePopover(st);
    unbindPopDoc(st);
    function onDocPointer(e) {
      if (!st.eyePopOpen) return;
      if (st.eyePop.contains(e.target) || (st.eyeBtn && st.eyeBtn.contains(e.target))) return;
      hideEyePopover(st);
    }
    function onDocKey(e) {
      if (e.key === "Escape" && st.eyePopOpen) hideEyePopover(st);
    }
    doc.addEventListener("pointerdown", onDocPointer, true);
    doc.addEventListener("keydown", onDocKey, true);
    st.unbindPopDoc = function () {
      doc.removeEventListener("pointerdown", onDocPointer, true);
      doc.removeEventListener("keydown", onDocKey, true);
    };
    scheduleEyePopoverFade(st);
  }
  function triggerLockedKeyFeedback(st) {
    if (!st || !st.eyeBtn || !st.showEye) return;
    if (st.eyeFlashTimer) { clearTimeout(st.eyeFlashTimer); st.eyeFlashTimer = 0; }
    var btn = st.eyeBtn;
    btn.classList.remove("is-denied-flash");
    void btn.offsetWidth;
    btn.classList.add("is-denied-flash");
    st.eyeFlashTimer = setTimeout(function () {
      st.eyeFlashTimer = 0;
      if (st.eyeBtn) st.eyeBtn.classList.remove("is-denied-flash");
    }, 920);
    openEyePopover(st);
  }
  function resolvePendingGuard(st, verdict) {
    if (!st) return;
    if (st.guard) {
      var g = st.guard;
      st.guard = null;
      if (typeof g.resolve === "function") g.resolve(!!verdict);
    }
    if (st.savePendingResolve) st.savePendingResolve(!!verdict);
    if (st.conflict && typeof st.conflict.pendingResolve === "function") {
      var fn = st.conflict.pendingResolve;
      st.conflict.pendingResolve = null;
      fn(!!verdict);
    }
  }
  function syncCardClasses(st) {
    if (!st || !st.card || !st.card.el || !st.card.el.classList) return;
    var cl = st.card.el.classList;
    cl.toggle("pv-is-view-only", !!(st.showEye && st.viewOnly));
    cl.toggle("pv-is-editing", !!(st.showEye && !st.viewOnly));
    cl.toggle("pv-is-dirty", isCardDirty(st));
  }
  function syncBodyTabIndex(st) {
    if (!st || !st.card || !st.card.body) return;
    var body = st.card.body;
    if (st.showEye && st.viewOnly) {
      body.tabIndex = 0;
      body.setAttribute("data-pv-view-only", "1");
      body.setAttribute("aria-label", wsT("js.preview.edit.view_label", baseName(st.card.data && st.card.data.path || "")));
    } else if (!st.viewOnly && st.kind === "markdown" && st.mdMode === "preview") {
      body.tabIndex = 0;
      body.removeAttribute("data-pv-view-only");
      body.removeAttribute("aria-label");
    } else {
      body.removeAttribute("tabindex");
      body.removeAttribute("data-pv-view-only");
      body.removeAttribute("aria-label");
    }
  }
  function syncEditBarControls(st) {
    if (!st || !st.edBar) return;
    var editing = !st.viewOnly && st.sourceLoaded;
    st.edBar.hidden = !editing;
    if (!editing) return;
    var isMd = st.kind === "markdown";
    if (st.mdSeg) st.mdSeg.hidden = !isMd;
    if (st.edTag) st.edTag.hidden = isMd;
    if (isMd && st.mdEditBtn && st.mdPreviewBtn) {
      st.mdEditBtn.setAttribute("aria-pressed", String(st.mdMode === "edit"));
      st.mdPreviewBtn.setAttribute("aria-pressed", String(st.mdMode === "preview"));
    }
  }
  function syncHeaderState(st) {
    if (!st) return;
    var dirty = isCardDirty(st);
    syncCardClasses(st);
    if (st.eyeBtn) {
      if (!st.editable) {
        st.eyeBtn.disabled = true;
        st.eyeBtn.setAttribute("aria-pressed", "true");
        var roTip = readonlyReasonText(st.readonlyReason);
        st.eyeBtn.title = roTip;
        st.eyeBtn.setAttribute("aria-label", roTip);
      } else {
        st.eyeBtn.disabled = !!st.loadingSource;
        st.eyeBtn.setAttribute("aria-pressed", String(!!st.viewOnly));
        var tip = st.viewOnly ? wsT("js.preview.edit.eye.locked") : wsT("js.preview.edit.eye.unlocked");
        st.eyeBtn.title = tip;
        st.eyeBtn.setAttribute("aria-label", tip);
      }
    }
    if (st.statePill) {
      if (st.saving) {
        st.statePill.hidden = false;
        st.statePill.setAttribute("data-state", "saving");
        st.statePill.textContent = wsT("js.preview.edit.pill.saving");
      } else if (dirty) {
        st.statePill.hidden = false;
        st.statePill.setAttribute("data-state", "dirty");
        st.statePill.textContent = wsT("js.preview.edit.pill.dirty");
      } else if (st.justSaved) {
        st.statePill.hidden = false;
        st.statePill.setAttribute("data-state", "saved");
        st.statePill.textContent = wsT("js.preview.edit.pill.saved");
      } else {
        st.statePill.hidden = true;
        st.statePill.removeAttribute("data-state");
        st.statePill.textContent = "";
      }
    }
    syncEditBarControls(st);
    if (st.revertBtn) st.revertBtn.hidden = !dirty;
    if (st.saveBtn) st.saveBtn.disabled = !dirty || st.saving;
  }
  function syncFooter(st) {
    if (!st) return;
    if (st.footerTimer) { clearTimeout(st.footerTimer); st.footerTimer = 0; }
    if (!st.foot) return;
    var showFoot = !st.viewOnly && st.sourceLoaded;
    st.foot.hidden = !showFoot;
    if (!showFoot) return;
    var eolText = String(st.eol || "lf").toUpperCase();
    if (st.footEol && st.footEol.textContent !== eolText) st.footEol.textContent = eolText;
    var encText = st.hasBom ? "UTF-8 BOM" : "UTF-8";
    if (st.footEnc && st.footEnc.textContent !== encText) st.footEnc.textContent = encText;
    var metrics = textMetrics(st.draftText);
    var statsText = wsT("js.preview.edit.foot.stats", formatCount(metrics.lines), formatCount(metrics.bytes));
    if (st.footStats && st.footStats.textContent !== statsText) st.footStats.textContent = statsText;
    var hintText = wsT("js.preview.edit.foot.hint");
    if (st.footR && st.footR.textContent !== hintText) st.footR.textContent = hintText;
  }
  function scheduleFooterSync(st) {
    if (st.draftText.length <= 16384) { syncFooter(st); return; }
    if (st.footerTimer) clearTimeout(st.footerTimer);
    st.footerTimer = setTimeout(function () { syncFooter(st); }, 150);
  }
  function setSavedPillBriefly(st) {
    if (!st) return;
    if (st.savedTimer) clearTimeout(st.savedTimer);
    st.justSaved = true;
    syncHeaderState(st);
    st.savedTimer = setTimeout(function () {
      st.savedTimer = 0;
      st.justSaved = false;
      syncHeaderState(st);
    }, 2400);
  }
  function guardMessage(reason) {
    if (reason === "relock") return wsT("js.preview.edit.guard.relock");
    if (reason === "reload") return wsT("js.preview.edit.guard.reload");
    if (reason === "replace") return wsT("js.preview.edit.guard.replace");
    return wsT("js.preview.edit.guard.close");
  }
  function renderBanners(st) {
    if (!st || !st.bannerSlot) return;
    var slot = st.bannerSlot;
    slot.textContent = "";
    var hasAny = false;

    if (st.guard) {
      hasAny = true;
      var g = st.guard;
      var box = mk("div", "pv-banner guard");
      box.setAttribute("role", "alert");
      box.setAttribute("data-pv-banner", "guard");

      var top = mk("div", "pv-banner-top");
      var ic = mk("span", "pv-banner-ic");
      ic.innerHTML = pvSvg("alert-triangle");
      var copy = mk("div", "pv-banner-copy");
      copy.appendChild(mk("div", "pv-banner-title", guardMessage(g.reason)));
      top.appendChild(ic);
      top.appendChild(copy);

      var acts = mk("div", "pv-banner-acts");
      var bSave = mk("button", "pv-bact primary", wsT("js.preview.edit.guard.save"));
      bSave.type = "button";
      bSave.setAttribute("data-pv-guard", "save");
      bSave.disabled = !!st.saving;
      bSave.addEventListener("click", function () {
        if (!st.guard || st.saving) return;
        var resolveFn = st.guard.resolve;
        st.guard = null;
        renderBanners(st);
        saveDraft(st.card, { _pendingResolve: resolveFn });
      });

      var bDiscard = mk("button", "pv-bact danger", wsT("js.preview.edit.guard.discard"));
      bDiscard.type = "button";
      bDiscard.setAttribute("data-pv-guard", "discard");
      bDiscard.addEventListener("click", function () {
        st.draftText = st.baseText;
        st.error = null;
        if (st.conflict) {
          var pending = st.conflict.pendingResolve;
          st.conflict.pendingResolve = null;
          st.conflict = null;
          if (typeof pending === "function") pending(false);
        }
        if (st.editor) st.editor.value = st.draftText;
        syncHeaderState(st);
        syncFooter(st);
        var resolveFn = st.guard && st.guard.resolve;
        st.guard = null;
        renderBanners(st);
        if (typeof resolveFn === "function") resolveFn(true);
      });

      var bCancel = mk("button", "pv-bact ghost", wsT("js.preview.edit.guard.cancel"));
      bCancel.type = "button";
      bCancel.setAttribute("data-pv-guard", "cancel");
      bCancel.addEventListener("click", function () {
        resolvePendingGuard(st, false);
        renderBanners(st);
      });

      acts.appendChild(bSave);
      acts.appendChild(bDiscard);
      acts.appendChild(bCancel);
      box.appendChild(top);
      box.appendChild(acts);
      slot.appendChild(box);
    }

    if (st.conflict) {
      hasAny = true;
      var c = st.conflict;
      var cbox = mk("div", "pv-banner conflict");
      cbox.setAttribute("role", "alert");
      cbox.setAttribute("data-pv-banner", "conflict");
      if (c.missing) cbox.setAttribute("data-pv-missing", "1");

      var ctop = mk("div", "pv-banner-top");
      var cic = mk("span", "pv-banner-ic");
      cic.innerHTML = pvSvg("alert-triangle");
      var ccopy = mk("div", "pv-banner-copy");
      if (c.missing) {
        ccopy.appendChild(mk("div", "pv-banner-title", wsT("js.preview.edit.conflict.missing_title")));
        ccopy.appendChild(mk("div", "pv-banner-meta", wsT("js.preview.edit.conflict.missing_meta")));
      } else {
        ccopy.appendChild(mk("div", "pv-banner-title", wsT("js.preview.edit.conflict.title")));
        ccopy.appendChild(mk("div", "pv-banner-meta", wsT("js.preview.edit.conflict.meta", shortSha(st.sha256), shortSha(c.sha256))));
      }
      ctop.appendChild(cic);
      ctop.appendChild(ccopy);

      var cacts = mk("div", "pv-banner-acts");
      var cReload = mk("button", "pv-bact primary", wsT("js.preview.edit.conflict.reload"));
      cReload.type = "button";
      cReload.setAttribute("data-pv-conflict", "reload");
      cReload.disabled = !!st.saving;
      cReload.addEventListener("click", function () {
        resolvePendingGuard(st, false);
        st.conflict = null;
        renderBanners(st);
        reloadSourceInPlace(st.card);
      });

      var cForce = mk("button", "pv-bact warn", wsT("js.preview.edit.conflict.force"));
      cForce.type = "button";
      cForce.setAttribute("data-pv-conflict", "force");
      cForce.disabled = !!st.saving;
      cForce.addEventListener("click", function () {
        if (st.saving) return;
        saveDraft(st.card, { force: true });
      });

      var cKeep = mk("button", "pv-bact ghost", wsT("js.preview.edit.conflict.keep"));
      cKeep.type = "button";
      cKeep.setAttribute("data-pv-conflict", "keep");
      cKeep.addEventListener("click", function () {
        resolvePendingGuard(st, false);
        st.conflict = null;
        renderBanners(st);
        if (st.editor) st.editor.focus();
      });

      cacts.appendChild(cReload);
      cacts.appendChild(cForce);
      cacts.appendChild(cKeep);
      cbox.appendChild(ctop);
      cbox.appendChild(cacts);
      slot.appendChild(cbox);
    }

    if (st.error) {
      hasAny = true;
      var ebox = mk("div", "pv-banner error");
      ebox.setAttribute("role", "alert");
      ebox.setAttribute("data-pv-banner", "error");

      var etop = mk("div", "pv-banner-top");
      var eic = mk("span", "pv-banner-ic");
      eic.innerHTML = pvSvg("alert-triangle");
      var ecopy = mk("div", "pv-banner-copy");
      ecopy.appendChild(mk("div", "pv-banner-title", st.error.title || wsT("js.preview.edit.error.title")));
      if (st.error.detail) ecopy.appendChild(mk("div", "pv-banner-meta", st.error.detail));
      etop.appendChild(eic);
      etop.appendChild(ecopy);

      var eacts = mk("div", "pv-banner-acts");
      var eDismiss = mk("button", "pv-bact ghost", wsT("js.preview.edit.guard.cancel"));
      eDismiss.type = "button";
      eDismiss.setAttribute("data-pv-error", "dismiss");
      eDismiss.addEventListener("click", function () {
        st.error = null;
        renderBanners(st);
      });
      eacts.appendChild(eDismiss);
      ebox.appendChild(etop);
      ebox.appendChild(eacts);
      slot.appendChild(ebox);
    }

    slot.hidden = !hasAny;
  }
  function ensureEditUI(card) {
    if (!card || card._isPane || !card.el || !card.body) return null;
    if (card._pvEdit) return card._pvEdit;
    var inner = directChild(card.el, "bc-in");
    var hd = inner && directChild(inner, "bc-hd");
    if (!inner || !hd) return null;

    var st = {
      card: card, inner: inner, hd: hd,
      showEye: false, editable: false, readonlyReason: "", kind: "",
      lastAnswer: null, needsPreviewRefresh: false,
      viewOnly: true, loadingSource: false, sourceLoaded: false,
      sourceSeq: 0, mdPreviewSeq: 0, editRev: 0, footerTimer: 0,
      baseText: "", draftText: "", sha256: "", mtimeNs: 0, size: 0,
      eol: "lf", hasBom: false, sourceRoot: "",
      mdMode: "edit", mdDraftHtml: "", mdDraftFor: null,
      saving: false, justSaved: false, savedTimer: 0,
      guard: null, conflict: null, error: null, savePendingResolve: null,
      eyePopOpen: false, eyePopHover: false, eyePopFocus: false,
      eyeFlashTimer: 0, eyePopTimer: 0,
      eyeBtn: null, statePill: null, edBar: null, mdSeg: null,
      mdEditBtn: null, mdPreviewBtn: null, edTag: null,
      revertBtn: null, saveBtn: null,
      eyePop: null, eyePopDot: null, eyePopAct: null, eyePopX: null,
      bannerSlot: null, foot: null, footL: null, footR: null,
      footEol: null, footEnc: null, footStats: null,
      editor: null, unbindCard: null, unbindPopDoc: null
    };

    var eyeBtn = mk("button", "ibtn pv-eye-btn");
    eyeBtn.type = "button";
    eyeBtn.setAttribute("data-pv-eye", "");
    eyeBtn.innerHTML = pvSvg("eye");
    eyeBtn.addEventListener("click", function (e) {
      e.stopPropagation();
      if (!st.editable || st.loadingSource) return;
      if (st.viewOnly) unlockEditing(card);
      else relockEditing(card);
    });
    st.eyeBtn = eyeBtn;

    var statePill = mk("span", "pv-state-pill");
    statePill.hidden = true;
    if (card.acts && card.acts.parentNode === hd) hd.insertBefore(statePill, card.acts);
    else hd.appendChild(statePill);
    st.statePill = statePill;

    var edBar = mk("div", "bc-edbar");
    edBar.hidden = true;
    var edL = mk("div", "bc-edbar-l");
    var mdSeg = mk("div", "pv-mode-seg");
    mdSeg.setAttribute("role", "group");
    mdSeg.setAttribute("aria-label", wsT("js.preview.edit.tab.group"));
    var mdEditBtn = mk("button", "", wsT("js.preview.edit.tab.edit"));
    mdEditBtn.type = "button";
    mdEditBtn.setAttribute("data-pv-md-mode", "edit");
    mdEditBtn.setAttribute("aria-pressed", "true");
    mdEditBtn.addEventListener("click", function () { setMarkdownMode(card, "edit"); });
    var mdPreviewBtn = mk("button", "", wsT("js.preview.edit.tab.preview"));
    mdPreviewBtn.type = "button";
    mdPreviewBtn.setAttribute("data-pv-md-mode", "preview");
    mdPreviewBtn.setAttribute("aria-pressed", "false");
    mdPreviewBtn.addEventListener("click", function () { setMarkdownMode(card, "preview"); });
    mdSeg.appendChild(mdEditBtn);
    mdSeg.appendChild(mdPreviewBtn);
    mdSeg.hidden = true;

    var edTag = mk("span", "pv-ed-tag");
    var edDot = mk("span", "pv-ed-dot");
    edDot.setAttribute("aria-hidden", "true");
    edTag.appendChild(edDot);
    edTag.appendChild(mk("span", "", wsT("js.preview.edit.badge")));
    edL.appendChild(mdSeg);
    edL.appendChild(edTag);

    var edR = mk("div", "bc-edbar-r");
    var revertBtn = mk("button", "pv-act-btn ghost pv-revert-btn");
    revertBtn.type = "button";
    revertBtn.setAttribute("data-pv-act", "revert");
    revertBtn.innerHTML = pvSvg("rotate-ccw");
    revertBtn.appendChild(mk("span", "", wsT("js.preview.edit.revert")));
    revertBtn.title = wsT("js.preview.edit.revert.tip");
    revertBtn.hidden = true;
    revertBtn.addEventListener("click", function () { revertDraft(card); });

    var saveBtn = mk("button", "pv-act-btn primary pv-save-btn");
    saveBtn.type = "button";
    saveBtn.setAttribute("data-pv-act", "save");
    saveBtn.innerHTML = pvSvg("save");
    saveBtn.appendChild(mk("span", "", wsT("js.preview.edit.save")));
    saveBtn.appendChild(mk("kbd", "pv-kbd", "Ctrl+S"));
    saveBtn.title = wsT("js.preview.edit.save.tip");
    saveBtn.disabled = true;
    saveBtn.addEventListener("click", function () { saveDraft(card); });

    edR.appendChild(revertBtn);
    edR.appendChild(saveBtn);
    edBar.appendChild(edL);
    edBar.appendChild(edR);
    st.edBar = edBar;
    st.mdSeg = mdSeg;
    st.mdEditBtn = mdEditBtn;
    st.mdPreviewBtn = mdPreviewBtn;
    st.edTag = edTag;
    st.revertBtn = revertBtn;
    st.saveBtn = saveBtn;

    var eyePop = mk("div", "pv-eye-pop");
    eyePop.setAttribute("role", "status");
    eyePop.setAttribute("aria-live", "polite");
    var eyePopDot = mk("span", "pv-eye-pop-dot");
    eyePopDot.setAttribute("aria-hidden", "true");
    var eyePopAct = mk("button", "pv-eye-pop-act");
    eyePopAct.type = "button";
    eyePopAct.addEventListener("click", function () {
      if (st.editable && st.viewOnly) unlockEditing(card);
    });
    var eyePopX = mk("button", "pv-eye-pop-x");
    eyePopX.type = "button";
    eyePopX.title = wsT("js.card.close");
    eyePopX.setAttribute("aria-label", wsT("js.preview.edit.pop_dismiss"));
    eyePopX.innerHTML = pvSvg("x");
    eyePopX.addEventListener("click", function () { hideEyePopover(st); });
    eyePop.addEventListener("mouseenter", function () {
      st.eyePopHover = true;
      if (st.eyePopTimer) { clearTimeout(st.eyePopTimer); st.eyePopTimer = 0; }
    });
    eyePop.addEventListener("mouseleave", function () {
      st.eyePopHover = false;
      if (st.eyePopOpen && !st.eyePopFocus) scheduleEyePopoverFade(st);
    });
    eyePop.addEventListener("focusin", function () {
      st.eyePopFocus = true;
      if (st.eyePopTimer) { clearTimeout(st.eyePopTimer); st.eyePopTimer = 0; }
    });
    eyePop.addEventListener("focusout", function () {
      st.eyePopFocus = false;
      if (st.eyePopOpen && !st.eyePopHover) scheduleEyePopoverFade(st);
    });
    eyePop.appendChild(eyePopDot);
    eyePop.appendChild(eyePopAct);
    eyePop.appendChild(eyePopX);
    st.eyePop = eyePop;
    st.eyePopDot = eyePopDot;
    st.eyePopAct = eyePopAct;
    st.eyePopX = eyePopX;

    var bannerSlot = mk("div", "pv-banner-slot");
    bannerSlot.hidden = true;
    st.bannerSlot = bannerSlot;

    var foot = mk("div", "pv-foot");
    foot.hidden = true;
    var footL = mk("span", "pv-foot-l");
    var footEol = mk("span", "pv-eol-pill", "LF");
    var footEnc = mk("span", "pv-enc", "UTF-8");
    var footStats = mk("span", "pv-stats");
    footL.appendChild(footEol);
    footL.appendChild(footEnc);
    footL.appendChild(footStats);
    var footR = mk("span", "pv-foot-r");
    foot.appendChild(footL);
    foot.appendChild(footR);
    st.foot = foot;
    st.footL = footL;
    st.footR = footR;
    st.footEol = footEol;
    st.footEnc = footEnc;
    st.footStats = footStats;

    // Preserve .bc-hd and .bc-body as direct children of .bc-in.
    var afterHd = hd.nextSibling;
    inner.insertBefore(edBar, afterHd);
    inner.insertBefore(eyePop, afterHd);
    inner.insertBefore(bannerSlot, afterHd);
    inner.insertBefore(foot, card.body.nextSibling);

    function onBodyKeyDown(e) {
      if (!st.showEye || !st.viewOnly) return;
      if (e.target && e.target.closest && e.target.closest("button, a, input, textarea, select, [contenteditable]")) return;
      if (e.key === "Escape" && st.eyePopOpen) {
        e.preventDefault();
        hideEyePopover(st);
        return;
      }
      if (isEditAttemptKey(e)) {
        e.preventDefault();
        triggerLockedKeyFeedback(st);
      }
    }
    function onInnerKeyDown(e) {
      if (isSaveShortcut(e) && !st.viewOnly && st.sourceLoaded) {
        e.preventDefault();
        saveDraft(card);
      }
    }
    card.body.addEventListener("keydown", onBodyKeyDown);
    inner.addEventListener("keydown", onInnerKeyDown);
    st.unbindCard = function () {
      card.body.removeEventListener("keydown", onBodyKeyDown);
      inner.removeEventListener("keydown", onInnerKeyDown);
    };

    card._pvEdit = st;
    return st;
  }
  function destroyEditUI(card) {
    var st = card && card._pvEdit;
    if (!st) return;
    st.sourceSeq++;
    st.mdPreviewSeq++;
    clearEditTimers(st);
    hideEyePopover(st);
    resolvePendingGuard(st, false);
    if (st.unbindCard) { st.unbindCard(); st.unbindCard = null; }
    [st.statePill, st.edBar, st.eyePop, st.bannerSlot, st.foot].forEach(function (n) {
      if (n && n.parentNode) n.parentNode.removeChild(n);
    });
    if (card.el && card.el.classList) {
      card.el.classList.remove("pv-is-view-only", "pv-is-editing", "pv-is-dirty");
    }
    if (card.body && card.body.removeAttribute) {
      card.body.removeAttribute("tabindex");
      card.body.removeAttribute("data-pv-view-only");
      card.body.removeAttribute("aria-label");
    }
    st.editor = null;
    card._pvEdit = null;
  }
  function resetEditState(card) {
    var st = card && card._pvEdit;
    if (!st) return;
    st.sourceSeq++;
    st.mdPreviewSeq++;
    clearEditTimers(st);
    hideEyePopover(st);
    resolvePendingGuard(st, false);
    st.showEye = false;
    st.editable = false;
    st.readonlyReason = "";
    st.kind = "";
    st.lastAnswer = null;
    st.viewOnly = true;
    st.loadingSource = false;
    st.sourceLoaded = false;
    st.needsPreviewRefresh = false;
    st.baseText = "";
    st.draftText = "";
    st.sha256 = "";
    st.mtimeNs = 0;
    st.size = 0;
    st.eol = "lf";
    st.hasBom = false;
    st.sourceRoot = "";
    st.mdMode = "edit";
    st.mdDraftHtml = "";
    st.mdDraftFor = null;
    st.saving = false;
    st.justSaved = false;
    st.conflict = null;
    st.error = null;
    st.editor = null;
    renderBanners(st);
    syncHeaderState(st);
    syncFooter(st);
    syncBodyTabIndex(st);
  }
  function applyPreviewEditMeta(card, v) {
    if (card._isPane) return;
    var st = ensureEditUI(card);
    if (!st) return;
    var d = card.data || {};
    var isAttachment = attachmentURL.test(d.path || "");
    var isOutside = !!d.out;
    var editable = v.editable === true && !isOutside && !isAttachment && !v.source;
    var reason = v.readonly_reason || "";
    if (!editable && !reason) {
      if (isOutside) reason = "outside_file";
      else if (isAttachment) reason = "attachment";
      else if (v.source) reason = "unsupported_kind";
    }
    var showEye = false;
    if (!MEDIA_OR_FRAME_KINDS[v.kind]) {
      if (v.kind === "text" || v.kind === "markdown") showEye = true;
      else if (v.editable === false && reason && EYE_READONLY_REASONS[reason]) showEye = true;
    }
    st.lastAnswer = v;
    st.kind = v.kind || "";
    st.editable = editable;
    st.readonlyReason = reason;
    st.showEye = showEye;
    st.viewOnly = true;
    st.needsPreviewRefresh = false;
  }
  function explicitRootForRequest(card, st) {
    var d = card && card.data || {};
    if (d.root) return d.root;
    if (card && card._global && st && st.sourceRoot) return st.sourceRoot;
    return "";
  }
  function fetchPreviewSource(card) {
    var d = card.data || {};
    var url = "/s/" + ridFor(card) + "/fs/source?path=" + encodeURIComponent(d.path || "") +
      (d.root ? "&root=" + encodeURIComponent(d.root) : "");
    return fetch(url, { credentials: "same-origin", cache: "no-store" });
  }
  function renderEditorBody(card, scrollSnap, shouldFocus) {
    var st = card && card._pvEdit;
    if (!st || st.viewOnly) return;
    var body = card.body;
    body.textContent = "";
    st.editor = null;
    syncBodyTabIndex(st);

    if (st.kind === "markdown" && st.mdMode === "preview") {
      var noteBar = mk("div", "pv-draft-note");
      var noteTxt = mk("span", "pv-draft-note-txt", wsT(isCardDirty(st) ? "js.preview.edit.draft_preview.dirty" : "js.preview.edit.draft_preview.clean"));
      var backBtn = mk("button", "", wsT("js.preview.edit.draft_preview.back"));
      backBtn.type = "button";
      backBtn.setAttribute("data-pv-md-back", "");
      backBtn.addEventListener("click", function () { setMarkdownMode(card, "edit"); });
      noteBar.appendChild(noteTxt);
      noteBar.appendChild(backBtn);
      body.appendChild(noteBar);

      var art = mk("article", "md pv-md");
      body.appendChild(art);

      if (!isCardDirty(st) && st.lastAnswer && typeof st.lastAnswer.html === "string" && !st.needsPreviewRefresh) {
        art.innerHTML = st.lastAnswer.html;
        applyScrollRatio(body, scrollSnap);
        return;
      }
      if (st.mdDraftFor === st.draftText && typeof st.mdDraftHtml === "string") {
        art.innerHTML = st.mdDraftHtml;
        applyScrollRatio(body, scrollSnap);
        return;
      }
      art.textContent = wsT("js.preview.edit.draft_preview.loading");
      var seq = ++st.mdPreviewSeq, epoch = epochOf(card), turn = card.turn, sentDraft = st.draftText;
      var payload = { path: card.data.path, content: sentDraft };
      var reqRoot = explicitRootForRequest(card, st);
      if (reqRoot) payload.root = reqRoot;
      fetch("/s/" + ridFor(card) + "/fs/preview-markdown", {
        method: "POST", credentials: "same-origin", cache: "no-store",
        headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload)
      }).then(function (r) {
        return r.json().catch(function () { return null; }).then(function (j) { return { status: r.status, ok: r.ok, json: j }; });
      }, function () { return { status: 0, ok: false, json: null }; }).then(function (res) {
        if (!epochOk(card, epoch) || card.turn !== turn || st.mdPreviewSeq !== seq || st.viewOnly || st.mdMode !== "preview") return;
        if (res.ok && res.json && typeof res.json.html === "string") {
          st.mdDraftHtml = res.json.html;
          st.mdDraftFor = sentDraft;
          art.innerHTML = res.json.html;
          applyScrollRatio(body, scrollSnap);
        } else {
          var detail = res.status === 413 ? wsT("js.preview.edit.error.too_large")
            : (res.json && res.json.readonly_reason ? readonlyReasonText(res.json.readonly_reason)
              : res.status === 0 ? wsT("js.preview.edit.error.network") : "");
          art.textContent = "";
          st.error = { title: wsT("js.preview.edit.draft_preview.failed"), detail: detail };
          renderBanners(st);
        }
      });
      return;
    }

    var edWrap = mk("div", "pv-ed-wrap");
    var ta = mk("textarea", "pv-editor");
    ta.spellcheck = false;
    ta.setAttribute("aria-label", wsT("js.preview.edit.editor_label", baseName(card.data && card.data.path || "")));
    ta.value = st.draftText;
    ta.addEventListener("input", function () {
      st.editRev++;
      if (st.sourceLoaded && st.loadingSource) {
        st.sourceSeq++;
        st.loadingSource = false;
      }
      st.draftText = ta.value;
      if (st.justSaved) {
        if (st.savedTimer) { clearTimeout(st.savedTimer); st.savedTimer = 0; }
        st.justSaved = false;
      }
      syncHeaderState(st);
      scheduleFooterSync(st);
    });
    edWrap.appendChild(ta);
    body.appendChild(edWrap);
    st.editor = ta;
    applyScrollRatio(ta, scrollSnap);
    if (shouldFocus) {
      try { ta.focus({ preventScroll: true }); } catch (e) { ta.focus(); }
    }
  }
  function setMarkdownMode(card, mode) {
    var st = card && card._pvEdit;
    if (!st || st.viewOnly || st.kind !== "markdown" || st.mdMode === mode) return;
    var snap = captureScrollRatio(st.editor || card.body);
    st.mdMode = mode;
    st.error = null;
    renderBanners(st);
    syncHeaderState(st);
    renderEditorBody(card, snap, mode === "edit");
  }
  function unlockEditing(card) {
    var st = card && card._pvEdit;
    if (!st || !st.editable || !st.viewOnly || st.loadingSource) return;
    hideEyePopover(st);
    var scrollSnap = captureScrollRatio(card.body);
    card.turn = (card.turn || 0) + 1;
    var seq = ++st.sourceSeq, epoch = epochOf(card), turn = card.turn;
    st.loadingSource = true;
    st.error = null;
    syncHeaderState(st);
    fetchPreviewSource(card).then(function (r) {
      return r.json().catch(function () { return null; }).then(function (j) { return { status: r.status, ok: r.ok, json: j }; });
    }, function () { return { status: 0, ok: false, json: null }; }).then(function (res) {
      if (!epochOk(card, epoch) || card.turn !== turn || st.sourceSeq !== seq) return;
      st.loadingSource = false;
      if (res.status === 404) {
        st.editable = false;
        st.viewOnly = true;
        st.readonlyReason = "";
        syncHeaderState(st);
        syncFooter(st);
        syncBodyTabIndex(st);
        return;
      }
      var j = res.json;
      if (!res.ok || !j || j.editable === false || typeof j.raw_text !== "string") {
        if (j && j.editable === false) {
          st.editable = false;
          st.viewOnly = true;
          st.readonlyReason = j.readonly_reason || (res.status === 413 ? "too_large" : "");
          syncHeaderState(st);
          syncFooter(st);
          syncBodyTabIndex(st);
          openEyePopover(st, readonlyReasonText(st.readonlyReason), false);
          return;
        }
        st.error = {
          title: wsT("js.preview.edit.error.load_title"),
          detail: res.status === 0 ? wsT("js.preview.edit.error.network") : (j && j.error) || ("HTTP " + res.status)
        };
        renderBanners(st);
        syncHeaderState(st);
        return;
      }
      st.baseText = j.raw_text;
      st.draftText = j.raw_text;
      st.sha256 = j.sha256 || "";
      st.mtimeNs = j.mtime_ns || 0;
      st.size = typeof j.size === "number" ? j.size : 0;
      st.eol = j.eol || "lf";
      st.hasBom = !!j.has_bom;
      st.sourceRoot = j.root || (card.data && card.data.root) || "";
      if (j.kind === "text" || j.kind === "markdown") st.kind = j.kind;
      st.sourceLoaded = true;
      st.viewOnly = false;
      st.mdMode = "edit";
      st.conflict = null;
      st.error = null;
      st.guard = null;
      renderBanners(st);
      syncHeaderState(st);
      syncFooter(st);
      renderEditorBody(card, scrollSnap, true);
    });
  }
  function relockEditing(card) {
    var st = card && card._pvEdit;
    if (!st || st.viewOnly) return Promise.resolve(true);
    return confirmDiscard(card, "relock").then(function (ok) {
      if (!ok || !isActive(card) || !card._pvEdit || card._pvEdit !== st) return false;
      var scrollSnap = captureScrollRatio(st.editor || card.body);
      st.conflict = null;
      st.error = null;
      st.viewOnly = true;
      st.mdMode = "edit";
      st.draftText = st.baseText;
      st.editor = null;
      renderBanners(st);
      syncHeaderState(st);
      syncFooter(st);
      if (st.needsPreviewRefresh || !st.lastAnswer) {
        st.needsPreviewRefresh = false;
        load(card, true);
        return true;
      }
      draw(card, st.lastAnswer);
      applyScrollRatio(card.body, scrollSnap);
      return true;
    });
  }
  function revertDraft(card) {
    var st = card && card._pvEdit;
    if (!st || st.viewOnly) return;
    resolvePendingGuard(st, false);
    st.draftText = st.baseText;
    st.conflict = null;
    st.error = null;
    if (st.editor) st.editor.value = st.draftText;
    renderBanners(st);
    syncHeaderState(st);
    syncFooter(st);
    if (st.kind === "markdown" && st.mdMode === "preview") {
      renderEditorBody(card, captureScrollRatio(card.body), false);
    }
  }
  function reloadSourceInPlace(card) {
    var st = card && card._pvEdit;
    if (!st || st.viewOnly) { load(card, true); return; }
    var memo = shellMemo("ws.preview.answers", 16, 2 * 1024 * 1024), key = answerKey(card.data, card);
    if (memo && key) memo.delete(key);
    st.needsPreviewRefresh = true;
    var scrollSnap = captureScrollRatio(st.editor || card.body);
    var seq = ++st.sourceSeq, epoch = epochOf(card), turn = card.turn;
    st.loadingSource = true;
    st.error = null;
    resolvePendingGuard(st, false);
    st.conflict = null;
    renderBanners(st);
    syncHeaderState(st);
    var startRev = st.editRev;
    fetchPreviewSource(card).then(function (r) {
      return r.json().catch(function () { return null; }).then(function (j) { return { status: r.status, ok: r.ok, json: j }; });
    }, function () { return { status: 0, ok: false, json: null }; }).then(function (res) {
      if (!epochOk(card, epoch) || card.turn !== turn || card._pvEdit !== st || st.sourceSeq !== seq) return;
      st.loadingSource = false;
      if (st.editRev !== startRev) {
        syncHeaderState(st);
        return;
      }
      var j = res.json;
      if (!res.ok || !j || j.editable === false || typeof j.raw_text !== "string") {
        resetEditState(card);
        load(card, true);
        return;
      }
      st.baseText = j.raw_text;
      st.draftText = j.raw_text;
      st.sha256 = j.sha256 || "";
      st.mtimeNs = j.mtime_ns || 0;
      st.size = typeof j.size === "number" ? j.size : 0;
      st.eol = j.eol || "lf";
      st.hasBom = !!j.has_bom;
      st.sourceRoot = j.root || (card.data && card.data.root) || "";
      st.mdDraftHtml = "";
      st.mdDraftFor = null;
      st.justSaved = false;
      if (st.savedTimer) { clearTimeout(st.savedTimer); st.savedTimer = 0; }
      syncHeaderState(st);
      syncFooter(st);
      if (st.editor) {
        st.editor.value = st.draftText;
        applyScrollRatio(st.editor, scrollSnap);
      } else {
        renderEditorBody(card, scrollSnap, false);
      }
    });
  }
  function requestReload(card) {
    var st = card && card._pvEdit;
    if (!st || !isCardDirty(st)) {
      if (st && !st.viewOnly) reloadSourceInPlace(card);
      else load(card, true);
      return;
    }
    confirmDiscard(card, "reload").then(function (ok) {
      if (!ok || !isActive(card)) return;
      if (card._pvEdit && !card._pvEdit.viewOnly) reloadSourceInPlace(card);
      else load(card, true);
    });
  }
  function saveDraft(card, opts) {
    opts = opts || {};
    var st = card && card._pvEdit;
    // A second shortcut must not take the resolver owned by the active save.
    if (st && st.saving) {
      if (typeof opts._pendingResolve === "function") opts._pendingResolve(false);
      return Promise.resolve(false);
    }
    var heldResolve = st && st.conflict && st.conflict.pendingResolve;
    var rawResolve = typeof opts._pendingResolve === "function" ? opts._pendingResolve
      : (typeof heldResolve === "function" ? heldResolve : null);
    if (st && st.conflict && typeof heldResolve === "function") {
      st.conflict.pendingResolve = null;
      if (heldResolve !== rawResolve) heldResolve(false);
    }
    var settled = false;
    function settlePending(val) {
      if (settled) return;
      settled = true;
      if (st && st.savePendingResolve === settlePending) st.savePendingResolve = null;
      if (typeof rawResolve === "function") rawResolve(!!val);
    }
    if (!st || st.viewOnly || !st.sourceLoaded) { settlePending(false); return Promise.resolve(false); }
    if (!opts.force && !isCardDirty(st)) { settlePending(true); return Promise.resolve(true); }
    // Reset/unmount can cancel this owner before the request settles.
    st.savePendingResolve = settlePending;
    var d = card.data || {};
    var sentContent = st.draftText;
    var epoch = epochOf(card), turn = card.turn;
    var payload = {
      path: d.path,
      content: sentContent,
      expected_sha256: st.sha256 || "",
      force: !!opts.force
    };
    var reqRoot = explicitRootForRequest(card, st);
    if (reqRoot) payload.root = reqRoot;

    st.saving = true;
    st.justSaved = false;
    if (st.savedTimer) { clearTimeout(st.savedTimer); st.savedTimer = 0; }
    st.error = null;
    syncHeaderState(st);
    if (st.conflict) renderBanners(st);

    return fetch("/s/" + ridFor(card) + "/fs/save", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload)
    }).then(function (r) {
      return r.json().catch(function () { return null; }).then(function (j) { return { status: r.status, ok: r.ok, json: j }; });
    }, function () { return { status: 0, ok: false, json: null }; }).then(function (res) {
      if (!epochOk(card, epoch) || card.turn !== turn || card._pvEdit !== st) {
        settlePending(false);
        return false;
      }
      st.saving = false;
      var j = res.json;
      if (res.ok && j) {
        st.baseText = sentContent;
        if (j.sha256) st.sha256 = j.sha256;
        if (typeof j.mtime_ns === "number") st.mtimeNs = j.mtime_ns;
        if (typeof j.size === "number") st.size = j.size;
        if (j.eol) st.eol = j.eol;
        if (typeof j.has_bom === "boolean") st.hasBom = j.has_bom;
        st.conflict = null;
        st.error = null;
        var memo = shellMemo("ws.preview.answers", 16, 2 * 1024 * 1024), key = answerKey(d, card);
        if (st.lastAnswer) {
          var updated = Object.assign({}, st.lastAnswer);
          if (st.kind === "markdown") {
            if (typeof j.rendered_html === "string") {
              updated.html = j.rendered_html;
              st.mdDraftHtml = j.rendered_html;
              st.mdDraftFor = sentContent;
              st.needsPreviewRefresh = false;
            } else {
              st.needsPreviewRefresh = true;
            }
          } else {
            updated.text = sentContent;
            if (Array.isArray(j.highlighted_lines)) updated.highlighted_lines = j.highlighted_lines;
            else delete updated.highlighted_lines;
            st.needsPreviewRefresh = false;
          }
          st.lastAnswer = updated;
          if (memo && key) {
            if (st.needsPreviewRefresh) memo.delete(key);
            else memo.set(key, Date.now() + "\n" + JSON.stringify(updated));
          }
        } else if (memo && key) {
          memo.delete(key);
        }
        if (st.kind === "markdown" && st.mdMode === "preview") {
          var prevTop = card.body.scrollTop;
          var noteTxt = card.body.querySelector(".pv-draft-note-txt");
          if (noteTxt) noteTxt.textContent = wsT(isCardDirty(st) ? "js.preview.edit.draft_preview.dirty" : "js.preview.edit.draft_preview.clean");
          if (!isCardDirty(st) && typeof j.rendered_html === "string") {
            var art = card.body.querySelector("article.pv-md");
            if (art) art.innerHTML = j.rendered_html;
          }
          card.body.scrollTop = prevTop;
        }
        renderBanners(st);
        if (!isCardDirty(st)) setSavedPillBriefly(st);
        else syncHeaderState(st);
        syncFooter(st);
        settlePending(!isCardDirty(st));
        return true;
      }
      if (res.status === 409) {
        // Transfer ownership to the banner for ordinary Save, force, or dismissal.
        st.savePendingResolve = null;
        st.conflict = {
          missing: !!(j && j.missing),
          sha256: (j && j.sha256) || "",
          mtime_ns: (j && j.mtime_ns) || 0,
          size: (j && j.size) || 0,
          pendingResolve: settlePending
        };
        renderBanners(st);
        syncHeaderState(st);
        return false;
      }
      var detail = "";
      if (res.status === 0) detail = wsT("js.preview.edit.error.network");
      else if (res.status === 413) detail = wsT("js.preview.edit.error.too_large");
      else if (res.status === 404) detail = wsT("js.preview.edit.error.missing_parent");
      else if (j && j.readonly_reason) detail = readonlyReasonText(j.readonly_reason);
      else if (j && j.error) detail = j.error;
      else detail = "HTTP " + res.status;
      st.error = { title: wsT("js.preview.edit.error.title"), detail: detail };
      renderBanners(st);
      syncHeaderState(st);
      settlePending(false);
      return false;
    });
  }
  function confirmDiscard(card, reason) {
    var st = card && card._pvEdit;
    if (!st || !isCardDirty(st)) return Promise.resolve(true);
    resolvePendingGuard(st, false);
    if (card.fold) card.fold(false);
    if (card.show) card.show();
    return new Promise(function (resolve) {
      st.guard = { reason: reason || "close", resolve: resolve };
      renderBanners(st);
      var saveBtn = st.bannerSlot && st.bannerSlot.querySelector('[data-pv-guard="save"]');
      if (saveBtn && saveBtn.focus) {
        try { saveBtn.focus({ preventScroll: true }); } catch (e) {}
      }
    });
  }

  function draw(card, v) {
    var d = card.data, box;
    clearPreviewFrame(card);
    if (typeof cards !== "undefined" && cards && cards.frameUnbind) cards.frameUnbind(card);
    if (card.el && card.el.setAttribute) card.el.setAttribute("data-preview-kind", v.kind === "text" ? "code" : v.kind);
    applyPreviewEditMeta(card, v);
    if (typeof card.paint === "function") card.paint();
    head(card, ICON[v.kind] || "file", badge(v));
    if (card._pvEdit) {
      syncHeaderState(card._pvEdit);
      syncFooter(card._pvEdit);
      syncBodyTabIndex(card._pvEdit);
    }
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
      if (typeof cards !== "undefined" && cards && cards.frameBind) cards.frameBind(card, fr);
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
  function ask(d, card) {
    var r = card ? ridFor(card) : rid();
    if (attachmentURL.test(d.path)) {
      return fetch(d.path, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
        if (!r.ok) return r;
        if (!/\.txt$/.test(d.path)) return { ok: true, json: function () { return Promise.resolve({kind: "image", src: d.path}); } };
        return r.text().then(function (text) {
          return { ok: true, json: function () { return Promise.resolve({kind: "text", text: text, editable: false, readonly_reason: "attachment"}); } };
        });
      });
    }
    if (!d.out) return fetch("/s/" + r + "/fs/preview" + query(d), { credentials: "same-origin", cache: "no-store" });
    return fetch("/s/" + r + "/fs/outside", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify({ path: d.path })
    });
  }
  function load(card, reload) {
    if (!isActive(card)) return;
    resetEditState(card);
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
        else { cached = saved.slice(split + 1); carryPreviewScroll(card, d, reload); draw(card, v); }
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
      if (card._pvEdit && (isCardEditing(card) || card._pvEdit.loadingSource)) {
        card._pvEdit.needsPreviewRefresh = true;
        return;
      }
      if (text !== cached) {
        carryPreviewScroll(card, d, reload);
        draw(card, v);
      }
    }, function (status) {
      if (!epochOk(card, epoch) || card.turn !== turn) return;
      if (memo && key) memo.delete(key);
      if (card._pvEdit && (isCardEditing(card) || card._pvEdit.loadingSource)) return;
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
  function sessionPreviewData(path, o) {
    o = o || {};
    var data = { path: path };
    if (o.out) data.out = true;
    else {
      if (o.root) data.root = o.root;
      if (o.line > 0) data.line = o.line;
    }
    return data;
  }
  function findSessionPreview(data) {
    return cards.list(KIND).filter(function (c) { return matches(c, data); })[0];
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
    destroyEditUI(card);
    clearPreviewFrame(card);
    if (typeof cards !== "undefined" && cards && cards.scrollForget) cards.scrollForget(card);
    clearBody(card);
  }
  cards.register(KIND, {
    viewState: viewState, restoreView: restoreView, sized: resumeView,
    closing: function (card, opener) { return confirmDiscard(card, "close", opener); },
    open: function (card) {
      card._previewClosed = false;
      if (typeof cards !== "undefined" && cards && cards.scrollTrack) cards.scrollTrack(card);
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
    if (isCardEditing(card)) return false;
    if (!next.path || (next.root === (card.data.root || "") && next.path === card.data.path && (next.line || 0) === (card.data.line || 0))) return false;
    resetPreviewScroll(card, next);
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
    if (typeof cards !== "undefined" && cards && cards.scrollTrack) cards.scrollTrack(card);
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
      reload: function () { requestReload(card); },
      update: function (data) { return updateGlobal(card, data); },
      unmount: function () { return unmountGlobal(card); }
    };
  }

  window.WsPreview = {
    setup: function (h) {
      hooks = h || {};
      if (hooks.renderDiff) lastRenderDiff = hooks.renderDiff;
      unloadAllowed = false;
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
    isDirty: function (card) { return isCardDirty(card && card._pvEdit); },
    isEditing: isCardEditing,
    hasDirty: hasDirtyPreview,
    allowUnload: function (flag) { unloadAllowed = !!flag; },
    confirmDiscard: function (card, reason, opener) { return confirmDiscard(card, reason, opener); },
    takes: takes,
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
        kind: KIND, _isPane: true, el: el, body: body, paint: function () {}, actions: function (items) {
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
      if (typeof cards !== "undefined" && cards && cards.scrollTrack) cards.scrollTrack(view);
      var unbindWheel = bindPreviewHostWheel(el, view);
      var pane = {
        open: function (p, o) {
          if (!sessionActive || destroyed) return;
          if (panes.indexOf(pane) < 0) panes.push(pane);
          view._previewClosed = false;
          var carried = current && current.path === p && !o?.line && previewKeyNoLine(view.data) === previewKeyNoLine({path:p, root:o && o.root}) ? viewState(view) : null;
          current = { path: p, options: o || {} };
          resetPreviewScroll(view, { path: p, root: o && o.root });
          view.data = { path: p };
          if (o && o.root) view.data.root = o.root;
          if (o && o.line) view.data.line = o.line;
          restoreView(view, o && o.scrollTop != null ? o : carried);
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
          previous = { path: previous.path, options: Object.assign({}, previous.options) };
          if (view._previewZoom > 0) previous.zoom = view._previewZoom;
          delete previous.options.answer;
          current = null;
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
          if (typeof cards !== "undefined" && cards && cards.scrollForget) cards.scrollForget(view);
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
      var card = findSessionPreview(data);
      return card ? state(card) : "";
    },
    prepareOpen: function (path, o) {
      if (!sessionActive) return Promise.resolve(false);
      var card = findSessionPreview(sessionPreviewData(path, o));
      if (!card || !isCardDirty(card._pvEdit)) return Promise.resolve(true);
      card.fold(false);
      card.show();
      return confirmDiscard(card, "reload");
    },
    open: function (path, o) {
      if (!sessionActive) return null;
      o = o || {};
      var data = sessionPreviewData(path, o);
      if (o.answer) answers.set(data, o.answer);
      var card = findSessionPreview(data);
      function finishOpen(target) {
        if (!target) return null;
        if (o.zoom > 0) {
          target._previewZoomKey = previewKey(data);
          target._previewZoom = normPreviewZoom(o.zoom);
          target._previewZoomRaw = target._previewZoom;
        }
        changed(target);
        cards.relayout();
        target.mediaError = o.mediaError || null;
        target.fold(false);
        target.show();
        return target;
      }
      if (card) {
        if (isCardDirty(card._pvEdit)) {
          var sameEpoch = sessionEpoch;
          confirmDiscard(card, "reload").then(function (ok) {
            if (!ok || !sessionActive || sameEpoch !== sessionEpoch || card._previewClosed) {
              answers.delete(data);
              return;
            }
            if (o.keep) promote(card);
            resetPreviewScroll(card, data);
            card.data = data;
            card.save();
            if (card.preview && !isDocked(card)) card.bump(o.origin);
            load(card);
            finishOpen(card);
          });
          return card;
        }
        if (o.keep) promote(card);
        resetPreviewScroll(card, data);
        card.data = data;
        card.save();
        if (card.preview && !isDocked(card)) card.bump(o.origin);
        load(card);
      } else if (!o.keep && (card = slots()[0])) {
        if (isCardDirty(card._pvEdit)) {
          var slotEpoch = sessionEpoch;
          confirmDiscard(card, "replace").then(function (ok) {
            if (!ok || !sessionActive || slotEpoch !== sessionEpoch || card._previewClosed) {
              answers.delete(data);
              return;
            }
            resetPreviewScroll(card, data);
            card.data = data;
            card.bump(o.origin);
            load(card);
            finishOpen(card);
          });
          return card;
        }
        resetPreviewScroll(card, data);
        card.data = data;
        card.bump(o.origin);
        load(card);
      } else {
        card = cards.open(KIND, data, undefined, o.origin);
        if (card) card.preview = !o.keep;
      }
      return finishOpen(card);
    }
  };
})();
