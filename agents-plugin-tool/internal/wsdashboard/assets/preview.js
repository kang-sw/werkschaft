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
  ("zip gz tgz bz2 xz zst 7z rar tar jar war doc docx xls xlsx ppt pptx odt ods odp exe dll so dylib a o obj bin dat db sqlite class pyc wasm iso dmg img deb rpm msi apk " +
    "ttf otf woff woff2 eot avi mkv wmv psd heic tif tiff").split(" ").forEach(function (x) { OPAQUE[x] = true; });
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
    var attachment = !d.out && attachmentURL.test(d.path);
    postFn(attachment ? "open" : "fs/act", attachment ? { target: d.path } : { path: at.path, action: "open", root: at.root }, function (ok, v) {
      var toastFn = card._global ? (card.toast || hooks.toast) : hooks.toast;
      if (epochOk(card, epoch) && toastFn) toastFn(ok ? wsT("js.toast.openednative") : wsT("js.toast.openfail", v));
    });
  }
  function actions(card) {
    var a = local() ? [{ icon: "external-link", title: wsT("js.preview.openext"), run: openExternal }] : [];
    if (webPath(card)) a.push({ icon: "globe", title: wsT("js.web.menu.open"), run: openWeb });
    var st = !card._isPane && card._pvEdit;
    if (st && st.showEye && st.eyeBtn) a.push(st.eyeBtn);
    a.push(trackAction(card));
    var cam = regionAction(card);
    if (cam) a.push(cam);
    return a;
  }
  // Explorer previews can carry a separate absolute root without d.out.
  // Check again on activation because the preview may have been retargeted.
  function webPath(card) {
    if (!window.WsWeb || !isActive(card) || card._global || card.disposed || root.hasAttribute("data-worktree")) return "";
    var d = card.data, p = d.path;
    if (d.out || !/^html?$/.test(ext(p)) || /^~[\\/]/.test(p)) return "";
    var absolute = /^(?:[\\/]|[a-z]:)/i, parent = /(^|[\\/])\.\.([\\/]|$)/;
    if (parent.test(p) || (d.root && (parent.test(d.root) || absolute.test(p)))) return "";
    if (!d.root && !absolute.test(p)) return p;
    var project = root.getAttribute("data-project");
    if (!project) return "";
    var prefix = project.replace(/[\\/]+$/, "") + "/";
    var base = d.root ? d.root.replace(/[\\/]+$/, "") + "/" : "";
    var path = base + p;
    if (/^[a-z]:[\\/]/i.test(project)) {
      prefix = prefix.replace(/\\/g, "/").toLowerCase();
      path = path.replace(/\\/g, "/").toLowerCase();
    }
    return path.startsWith(prefix) ? base + p : "";
  }
  function openWeb(card) {
    var path = webPath(card);
    if (path) window.WsWeb.open({ path: path });
  }
  function head(card, icon, text) {
    var d = card.data;
    if (typeof card.title === "function") card.title({ icon: icon, name: baseName(d.path), sub: d.path, badge: text });
    else if (typeof card.setTitle === "function") card.setTitle(baseName(d.path));
    if (typeof card.actions === "function") card.actions(actions(card));
  }
  function fill(card, node) {
    regionTeardown(card, "redraw");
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
    var top = Math.max(0, (line - 1) * LINE - Math.round(card.body.clientHeight / 3));
    // A body that is not laid out (another tab is up) scrolls once it shows.
    if (card.body.clientHeight === 0) card._previewScroll = { scrollTop: top, scrollLeft: 0 };
    else card.body.scrollTop = top;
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
    if (!d.line && card.data && previewKeyNoLine(card.data) === previewKeyNoLine(d)) return;
    var seed = cards && cards.viewRetarget ? cards.viewRetarget(card, d) : null;
    card._previewScroll = card._previewFramePending = card._previewFrameScroll = card._lastScroll = null;
    card._previewFilled = false; card._previewShownKey = null;
    if (typeof cards !== "undefined" && cards && cards.frameUnbind) cards.frameUnbind(card);
    return seed;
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

  function draw(card, v) {
    var d = card.data, box;
    card._previewAbs = v && v.abs || "";
    trackSeen(card, v, false);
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
      img.src = trackImageSrc(card, v.src);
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
        card._viewInput = (card._viewInput || 0) + 1;
        setFrameZoom(stepPreviewZoomVal(curZ, dir));
        persistZoom(card, false);
      };
      card._previewZoomWheel = function (deltaY, deltaMode) {
        card._viewInput = (card._viewInput || 0) + 1;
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
    if (!d.out && attachmentURL.test(d.path)) {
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
    regionTeardown(card, "retarget");
    if (!isActive(card)) return;
    card._previewAbs = "";
    resetEditState(card);
    var epoch = epochOf(card), d = card.data, turn = card.turn = (card.turn || 0) + 1;
    if (reload) trackReloading(card);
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
    // The returned promise settles (never rejects) once this request is applied or dropped.
    return request.then(function (v) {
      if (!epochOk(card, epoch) || card.turn !== turn) return;
      trackSeen(card, v, true);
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
      trackSeen(card, null, false, status === 404);
      head(card, "file", "");
      note(card, status === 403 ? wsT("js.preview.protected") : status === 404 ? wsT(d.out ? "js.preview.gone" : "js.preview.missing") : wsT("js.preview.failed"), false);
    });
  }
  function isDocked(card) { return !!(card.pinned || card.convo); }
