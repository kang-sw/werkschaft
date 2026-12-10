/* Interactive view controller for Preview Card Region Capture, Note Mention & DOM Lineage mockup. */
(function () {
  "use strict";

  var Api = window.WsPreviewCaptureMockApi;
  if (!Api) return;

  var doc = document;
  var MIN_RECT = 16;

  var ICON_SVG = {
    "file-code":
      '<svg class="li" viewBox="0 0 24 24" aria-hidden="true">' +
      '<path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z"/>' +
      '<polyline points="14 2 14 8 20 8"/>' +
      '<path d="m10 13-2 2 2 2"/><path d="m14 17 2-2-2-2"/></svg>',
    image:
      '<svg class="li" viewBox="0 0 24 24" aria-hidden="true">' +
      '<rect width="18" height="18" x="3" y="3" rx="2" ry="2"/>' +
      '<circle cx="9" cy="9" r="2"/>' +
      '<path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/></svg>'
  };

  var state = {
    scenarioId: "html-electron",
    capturing: false,
    folded: false,
    pinned: false,
    closed: false,
    zoom: 1,
    rect: null,          // { x, y, w, h } relative to #card-body
    lastCapture: null,   // latest captureRegion() result data
    drag: null,          // active pointer gesture
    captureReqSeq: 0,
    liveTimer: null,
    toastTimer: null,
    attachments: []
  };

  // DOM references
  var els = {
    tabs: Array.prototype.slice.call(doc.querySelectorAll(".mk-tab[data-scenario]")),
    envStatusPill: doc.getElementById("env-status-pill"),
    btnDemoCapture: doc.getElementById("btn-demo-capture"),

    card: doc.getElementById("preview-card"),
    cardInner: doc.querySelector("#preview-card .bc-in"),
    cardClosedBanner: doc.getElementById("card-closed-banner"),
    btnReopenCard: doc.getElementById("btn-reopen-card"),

    cardIcon: doc.getElementById("card-icon"),
    cardFilename: doc.getElementById("card-filename"),
    cardFilepath: doc.getElementById("card-filepath"),
    cardKindBadge: doc.getElementById("card-kind-badge"),
    cardFoldedSummary: doc.getElementById("card-folded-summary"),
    cardBody: doc.getElementById("card-body"),
    cardGrip: doc.getElementById("card-grip"),

    btnRefresh: doc.getElementById("btn-refresh"),
    btnCamera: doc.getElementById("btn-camera"),
    btnPin: doc.getElementById("btn-pin"),
    btnFold: doc.getElementById("btn-fold"),
    btnClose: doc.getElementById("btn-close"),

    htmlView: doc.getElementById("html-view"),
    htmlStage: doc.getElementById("html-stage"),
    sampleHtmlDoc: doc.getElementById("sample-html-doc"),
    pvCapLabel: doc.getElementById("pv-cap-label"),
    pvEnvBadge: doc.getElementById("pv-env-badge"),
    zoomOut: doc.getElementById("zoom-out"),
    zoomReset: doc.getElementById("zoom-reset"),
    zoomIn: doc.getElementById("zoom-in"),

    imageView: doc.getElementById("image-view"),
    sourceImageCanvas: doc.getElementById("source-image-canvas"),

    captureOverlay: doc.getElementById("capture-overlay"),
    capHintBanner: doc.getElementById("cap-hint-banner"),
    capSelBox: doc.getElementById("cap-sel-box"),
    capDimBadge: doc.getElementById("cap-dim-badge"),

    mentionBox: doc.getElementById("cap-mention-box"),
    cmbPathChip: doc.getElementById("cmb-path-chip"),
    cmbRectChip: doc.getElementById("cmb-rect-chip"),
    cmbReselectBtn: doc.getElementById("cmb-reselect-btn"),
    cmbThumbWrap: doc.getElementById("cmb-thumb-wrap"),
    cmbThumbImg: doc.getElementById("cmb-thumb-img"),
    cmbThumbBadge: doc.getElementById("cmb-thumb-badge"),
    cmbOmittedNotice: doc.getElementById("cmb-omitted-notice"),
    cmbLineageBox: doc.getElementById("cmb-lineage-box"),
    cmbLineageCount: doc.getElementById("cmb-lineage-count"),
    cmbLineageChain: doc.getElementById("cmb-lineage-chain"),
    cmbLineageExcerpt: doc.getElementById("cmb-lineage-excerpt"),
    cmbNoteInput: doc.getElementById("cmb-note-input"),
    cmbTrashBtn: doc.getElementById("cmb-trash-btn"),
    cmbCancelBtn: doc.getElementById("cmb-cancel-btn"),
    cmbAttachBtn: doc.getElementById("cmb-attach-btn"),

    btnClearComposer: doc.getElementById("btn-clear-composer"),
    chatFeed: doc.getElementById("chat-feed"),
    compEmptyState: doc.getElementById("comp-empty-state"),
    compCimgs: doc.getElementById("comp-cimgs"),
    compOmittedBanner: doc.getElementById("comp-omitted-banner"),
    compCchips: doc.getElementById("comp-cchips"),
    compPayloadDrawer: doc.getElementById("comp-payload-drawer"),
    compPayloadSummaryTxt: doc.getElementById("comp-payload-summary-txt"),
    compBundleInspector: doc.getElementById("comp-bundle-inspector"),
    compTextarea: doc.getElementById("comp-textarea"),
    compSendBtn: doc.getElementById("comp-send-btn"),
    toast: doc.getElementById("mk-toast")
  };

  function showToast(msg) {
    if (!els.toast) return;
    clearTimeout(state.toastTimer);
    els.toast.textContent = msg;
    els.toast.hidden = false;
    state.toastTimer = setTimeout(function () {
      els.toast.hidden = true;
    }, 2400);
  }

  function flashCard() {
    els.card.classList.remove("flash");
    void els.card.offsetWidth;
    els.card.classList.add("flash");
  }

  function clamp(val, min, max) {
    return Math.min(max, Math.max(min, val));
  }

  function getOverlayBounds() {
    var r = els.cardBody.getBoundingClientRect();
    return { width: Math.max(100, r.width), height: Math.max(100, r.height) };
  }

  function clampRect(r, bounds) {
    var w = clamp(Math.round(r.w), MIN_RECT, bounds.width);
    var h = clamp(Math.round(r.h), MIN_RECT, bounds.height);
    var x = clamp(Math.round(r.x), 0, Math.max(0, bounds.width - w));
    var y = clamp(Math.round(r.y), 0, Math.max(0, bounds.height - h));
    return { x: x, y: y, w: w, h: h };
  }

  /* ===== Scenario Switching ===== */
  function applyScenario(scenarioId, opts) {
    opts = opts || {};
    state.scenarioId = scenarioId;
    var sc = Api.getScenario(scenarioId);

    els.tabs.forEach(function (tab) {
      var active = tab.getAttribute("data-scenario") === sc.id;
      tab.setAttribute("aria-selected", String(active));
    });

    // Update env status pill
    els.envStatusPill.textContent = sc.envPillText;
    els.envStatusPill.classList.remove("is-fallback", "is-canvas");
    if (sc.env === "browser") els.envStatusPill.classList.add("is-fallback");
    else if (sc.env === "canvas") els.envStatusPill.classList.add("is-canvas");

    // Card header metadata
    els.cardIcon.innerHTML = sc.kind === "image" ? ICON_SVG.image : ICON_SVG["file-code"];
    els.cardFilename.textContent = sc.filename;
    els.cardFilepath.textContent = sc.absPath;
    els.cardFilepath.title = sc.absPath;
    els.cardKindBadge.textContent = sc.badge;
    els.cardFoldedSummary.textContent = sc.absPath;

    // Body view switch
    if (sc.kind === "image") {
      els.htmlView.hidden = true;
      els.imageView.hidden = false;
      Api.drawArchitectureDiagram(els.sourceImageCanvas);
    } else {
      els.imageView.hidden = true;
      els.htmlView.hidden = false;
      els.pvCapLabel.textContent = sc.capLabel;
      els.pvEnvBadge.textContent = sc.env === "browser" ? "브라우저 폴백" : "Electron";
      els.pvEnvBadge.classList.toggle("is-browser", sc.env === "browser");
    }

    if (state.closed) setCardClosed(false);
    if (state.folded) setCardFolded(false);

    if (opts.autoDemo) {
      enterCaptureMode(sc.defaultRect);
    } else if (state.capturing) {
      // Refresh capture output if already in capture mode with a selection
      if (state.rect) {
        updateSelectionUI();
        scheduleCaptureRefresh(true);
      } else {
        updateCaptureOverlayState();
      }
    }
  }

  /* ===== Card Fold / Pin / Close / Zoom ===== */
  function setCardFolded(folded) {
    state.folded = !!folded;
    els.card.setAttribute("data-size", state.folded ? "fold" : "base");
    els.btnFold.setAttribute("aria-expanded", String(!state.folded));
    if (state.folded && state.capturing) exitCaptureMode();
  }

  function setCardClosed(closed) {
    state.closed = !!closed;
    els.cardInner.hidden = state.closed;
    els.cardClosedBanner.hidden = !state.closed;
    if (state.closed && state.capturing) exitCaptureMode();
  }

  function applyZoom(nextZoom) {
    state.zoom = clamp(Math.round(nextZoom * 100) / 100, 0.75, 1.25);
    els.zoomReset.textContent = Math.round(state.zoom * 100) + "%";
    els.sampleHtmlDoc.style.transform = state.zoom === 1 ? "" : "scale(" + state.zoom + ")";
    if (state.capturing && state.rect) {
      scheduleCaptureRefresh(true);
    }
  }

  /* ===== Capture Mode Lifecycle ===== */
  function enterCaptureMode(initialRect) {
    if (state.closed) setCardClosed(false);
    if (state.folded) setCardFolded(false);
    state.capturing = true;
    els.btnCamera.setAttribute("aria-pressed", "true");
    els.cardBody.classList.add("is-capturing");
    els.captureOverlay.hidden = false;

    if (initialRect) {
      var bounds = getOverlayBounds();
      state.rect = clampRect(initialRect, bounds);
      updateCaptureOverlayState();
      updateSelectionUI();
      positionMentionBox();
      scheduleCaptureRefresh(true);
    } else {
      state.rect = null;
      state.lastCapture = null;
      updateCaptureOverlayState();
    }
  }

  function syncPopoverTextState() {
    var hasText = els.cmbNoteInput.value.trim().length > 0;
    els.mentionBox.setAttribute("data-has-text", hasText ? "1" : "0");
  }

  function exitCaptureMode() {
    state.capturing = false;
    state.drag = null;
    state.rect = null;
    state.lastCapture = null;
    clearTimeout(state.liveTimer);
    els.btnCamera.setAttribute("aria-pressed", "false");
    els.cardBody.classList.remove("is-capturing");
    els.captureOverlay.hidden = true;
    els.captureOverlay.classList.remove("has-selection");
    els.capSelBox.hidden = true;
    els.mentionBox.hidden = true;
    els.cmbNoteInput.value = "";
    syncPopoverTextState();
  }

  function clearSelectionOnly() {
    state.rect = null;
    state.lastCapture = null;
    updateCaptureOverlayState();
    els.capSelBox.hidden = true;
    els.mentionBox.hidden = true;
  }

  function updateCaptureOverlayState() {
    var hasSel = !!(state.rect && state.rect.w >= MIN_RECT && state.rect.h >= MIN_RECT);
    els.captureOverlay.classList.toggle("has-selection", hasSel);
    els.capHintBanner.hidden = hasSel;
  }

  function updateSelectionUI() {
    if (!state.rect) return;
    var r = state.rect;
    els.capSelBox.hidden = false;
    els.capSelBox.style.left = r.x + "px";
    els.capSelBox.style.top = r.y + "px";
    els.capSelBox.style.width = r.w + "px";
    els.capSelBox.style.height = r.h + "px";
    els.capSelBox.classList.toggle("is-near-top", r.y < 28);
    els.capDimBadge.textContent = Math.round(r.w) + " × " + Math.round(r.h) + " px";
    els.cmbRectChip.textContent =
      Math.round(r.x) + ", " + Math.round(r.y) + " · " + Math.round(r.w) + "×" + Math.round(r.h);
  }

  function positionMentionBox() {
    if (!state.rect || state.drag && state.drag.mode === "draw") {
      els.mentionBox.hidden = true;
      return;
    }
    var bounds = getOverlayBounds();
    els.mentionBox.hidden = false;
    var boxW = els.mentionBox.offsetWidth || 380;
    var boxH = els.mentionBox.offsetHeight || 220;
    var r = state.rect;
    var pad = 8;

    var left = clamp(r.x, pad, Math.max(pad, bounds.width - boxW - pad));
    var belowTop = r.y + r.h + 8;
    var top = belowTop;

    // Flip above selection box if below overflows card bounds
    if (belowTop + boxH > bounds.height - pad) {
      var aboveTop = r.y - boxH - 8;
      if (aboveTop >= pad) {
        top = aboveTop;
      } else {
        top = clamp(bounds.height - boxH - pad, pad, Math.max(pad, bounds.height - boxH - pad));
      }
    }

    els.mentionBox.style.left = Math.round(left) + "px";
    els.mentionBox.style.top = Math.round(top) + "px";
  }

  /* ===== Live Capture + DOM Lineage Rendering inside Mention Box ===== */
  function scheduleCaptureRefresh(immediate) {
    clearTimeout(state.liveTimer);
    if (immediate) {
      runCaptureRefresh();
    } else {
      state.liveTimer = setTimeout(runCaptureRefresh, 48);
    }
  }

  function runCaptureRefresh() {
    if (!state.capturing || !state.rect) return;
    var reqId = ++state.captureReqSeq;
    var sc = Api.getScenario(state.scenarioId);

    els.cmbPathChip.textContent = "@" + sc.filename;
    els.cmbPathChip.title = sc.absPath;

    Api.captureRegion({
      scenarioId: state.scenarioId,
      rect: state.rect,
      cardBodyEl: els.cardBody,
      stageEl: els.htmlStage,
      docRoot: els.sampleHtmlDoc,
      sourceCanvas: els.sourceImageCanvas
    }).then(function (res) {
      if (reqId !== state.captureReqSeq || !state.capturing || !res || !res.ok) return;
      var data = res.data;
      state.lastCapture = data;
      renderMentionPreview(data);
      positionMentionBox();
    });
  }

  function renderMentionPreview(data) {
    if (data.raster && data.raster.captured && data.raster.dataUrl) {
      els.cmbThumbWrap.hidden = false;
      els.cmbThumbImg.src = data.raster.dataUrl;
      els.cmbThumbBadge.textContent = data.env === "electron" ? "SNAP" : "CROP";
      els.cmbOmittedNotice.hidden = true;
    } else if (data.raster && data.raster.omitted) {
      els.cmbThumbWrap.hidden = true;
      els.cmbThumbImg.removeAttribute("src");
      els.cmbOmittedNotice.hidden = false;
    } else {
      els.cmbThumbWrap.hidden = true;
      els.cmbThumbImg.removeAttribute("src");
      els.cmbOmittedNotice.hidden = false;
      els.cmbOmittedNotice.querySelector("span").textContent =
        (data.raster && data.raster.notice) || "영역 이미지가 없습니다.";
    }

    if (data.kind === "frame" && data.lineage) {
      els.cmbLineageBox.hidden = false;
      var nodes = data.lineage.matchedNodes || [];
      els.cmbLineageCount.textContent = nodes.length + "개 노드";
      els.cmbLineageChain.textContent = data.lineage.ancestorChain || "교차 요소 없음";
      els.cmbLineageChain.title = data.lineage.ancestorChain || "";
      els.cmbLineageExcerpt.textContent = data.lineage.textExcerpt
        ? "텍스트: " + data.lineage.textExcerpt
        : "선택 영역과 겹치는 텍스트가 없습니다.";
    } else {
      els.cmbLineageBox.hidden = true;
    }
  }

  /* ===== Pointer Events for Draw / 8-Handle Resize / Interior & Center-Grip Move ===== */
  function toLocalCoords(clientX, clientY) {
    var box = els.captureOverlay.getBoundingClientRect();
    return {
      x: clientX - box.left,
      y: clientY - box.top,
      width: box.width,
      height: box.height
    };
  }

  function onOverlayPointerDown(e) {
    if (!state.capturing) return;
    if (e.button !== undefined && e.button !== 0) return;

    // Ignore clicks inside the floating Note Mention Box
    if (els.mentionBox.contains(e.target)) return;

    var handleEl = e.target.closest("[data-handle]");
    var pt = toLocalCoords(e.clientX, e.clientY);

    if (handleEl && state.rect) {
      var mode = handleEl.getAttribute("data-handle");
      state.drag = {
        mode: mode,
        pointerId: e.pointerId,
        startX: pt.x,
        startY: pt.y,
        orig: Object.assign({}, state.rect)
      };
      if (mode === "move") els.capSelBox.classList.add("is-moving");
    } else if (els.capSelBox.contains(e.target) && state.rect) {
      state.drag = {
        mode: "move",
        pointerId: e.pointerId,
        startX: pt.x,
        startY: pt.y,
        orig: Object.assign({}, state.rect)
      };
      els.capSelBox.classList.add("is-moving");
    } else {
      // Draw a fresh selection box on the scrim
      var startX = clamp(pt.x, 0, pt.width);
      var startY = clamp(pt.y, 0, pt.height);
      state.drag = {
        mode: "draw",
        pointerId: e.pointerId,
        startX: startX,
        startY: startY,
        orig: { x: startX, y: startY, w: 0, h: 0 }
      };
      state.rect = { x: startX, y: startY, w: 0, h: 0 };
      els.mentionBox.hidden = true;
      els.captureOverlay.classList.add("has-selection");
      els.capHintBanner.hidden = true;
    }

    try {
      els.captureOverlay.setPointerCapture(e.pointerId);
    } catch (err) { /* ignore unsupported pointer capture */ }
    e.preventDefault();
  }

  function onOverlayPointerMove(e) {
    if (!state.drag || e.pointerId !== state.drag.pointerId) return;
    var pt = toLocalCoords(e.clientX, e.clientY);
    var bounds = { width: pt.width, height: pt.height };
    var d = state.drag;

    if (d.mode === "draw") {
      var curX = clamp(pt.x, 0, bounds.width);
      var curY = clamp(pt.y, 0, bounds.height);
      var x = Math.min(d.startX, curX);
      var y = Math.min(d.startY, curY);
      var w = Math.abs(curX - d.startX);
      var h = Math.abs(curY - d.startY);
      state.rect = { x: Math.round(x), y: Math.round(y), w: Math.round(w), h: Math.round(h) };
      updateSelectionUI();
      return;
    }

    var dx = pt.x - d.startX;
    var dy = pt.y - d.startY;
    var o = d.orig;

    if (d.mode === "move") {
      state.rect = {
        x: Math.round(clamp(o.x + dx, 0, Math.max(0, bounds.width - o.w))),
        y: Math.round(clamp(o.y + dy, 0, Math.max(0, bounds.height - o.h))),
        w: o.w,
        h: o.h
      };
      updateSelectionUI();
      positionMentionBox();
      scheduleCaptureRefresh(false);
      return;
    }

    // 8-handle resize math anchored on opposite edge/corner
    var left = o.x;
    var top = o.y;
    var right = o.x + o.w;
    var bottom = o.y + o.h;

    if (d.mode.indexOf("w") !== -1) left = clamp(o.x + dx, 0, right - MIN_RECT);
    if (d.mode.indexOf("e") !== -1) right = clamp(o.x + o.w + dx, left + MIN_RECT, bounds.width);
    if (d.mode.indexOf("n") !== -1) top = clamp(o.y + dy, 0, bottom - MIN_RECT);
    if (d.mode.indexOf("s") !== -1) bottom = clamp(o.y + o.h + dy, top + MIN_RECT, bounds.height);

    state.rect = {
      x: Math.round(left),
      y: Math.round(top),
      w: Math.round(right - left),
      h: Math.round(bottom - top)
    };
    updateSelectionUI();
    positionMentionBox();
    scheduleCaptureRefresh(false);
  }

  function onOverlayPointerUp(e) {
    if (!state.drag || e.pointerId !== state.drag.pointerId) return;
    var mode = state.drag.mode;
    state.drag = null;
    els.capSelBox.classList.remove("is-moving");
    try {
      els.captureOverlay.releasePointerCapture(e.pointerId);
    } catch (err) { /* ignore */ }

    if (!state.rect || state.rect.w < MIN_RECT || state.rect.h < MIN_RECT) {
      if (mode === "draw") {
        clearSelectionOnly();
      }
      return;
    }

    updateCaptureOverlayState();
    updateSelectionUI();
    scheduleCaptureRefresh(true);
    setTimeout(function () {
      if (state.capturing && state.rect) {
        positionMentionBox();
        if (mode === "draw") els.cmbNoteInput.focus({ preventScroll: true });
      }
    }, 0);
  }

  /* ===== Attach to Composer & Render Attachment Bundle ===== */
  function attachCurrentRegion() {
    if (!state.rect) return;
    var finishAttach = function (captureData) {
      var bundle = Api.buildComposerAttachment(captureData, els.cmbNoteInput.value);
      state.attachments.push(bundle);
      renderComposerAttachments();
      exitCaptureMode();
      showToast("선택 영역을 대화 입력창에 첨부했습니다.");
    };

    if (state.lastCapture) {
      finishAttach(state.lastCapture);
      return;
    }

    Api.captureRegion({
      scenarioId: state.scenarioId,
      rect: state.rect,
      cardBodyEl: els.cardBody,
      stageEl: els.htmlStage,
      docRoot: els.sampleHtmlDoc,
      sourceCanvas: els.sourceImageCanvas
    }).then(function (res) {
      if (res && res.ok) finishAttach(res.data);
    });
  }

  function removeAttachment(id) {
    state.attachments = state.attachments.filter(function (a) { return a.id !== id; });
    renderComposerAttachments();
  }

  function envLabel(att) {
    if (att.env === "electron") return "Electron 픽셀+DOM";
    if (att.env === "browser") return "브라우저 폴백 (캡처 생략)";
    return "공통 <canvas> 크롭";
  }

  function renderComposerAttachments() {
    var list = state.attachments;
    els.compEmptyState.hidden = list.length > 0;
    els.btnClearComposer.hidden = list.length === 0;
    els.compPayloadDrawer.hidden = list.length === 0;
    els.compPayloadSummaryTxt.textContent = "전송 페이로드 상세 보기 · " + list.length + "건";

    els.compCimgs.textContent = "";
    els.compCchips.textContent = "";
    els.compBundleInspector.textContent = "";

    var imgCounter = 0;
    var hasOmitted = false;

    list.forEach(function (att) {
      // 1. Canonical .ichip thumbnail in .cimgs (omitted in browser fallback)
      if (att.raster && att.raster.captured && att.raster.dataUrl) {
        imgCounter += 1;
        att._imgTag = "[Image #" + imgCounter + "]";
        var ichip = doc.createElement("div");
        ichip.className = "ichip";
        var img = doc.createElement("img");
        img.src = att.raster.dataUrl;
        img.alt = att._imgTag + " " + att.filename;
        var inum = doc.createElement("span");
        inum.className = "inum";
        inum.textContent = "#" + imgCounter;
        var rmImg = doc.createElement("button");
        rmImg.type = "button";
        rmImg.className = "unimg";
        rmImg.textContent = "×";
        rmImg.title = "첨부 제거";
        rmImg.addEventListener("click", function () { removeAttachment(att.id); });
        ichip.appendChild(img);
        ichip.appendChild(inum);
        ichip.appendChild(rmImg);
        els.compCimgs.appendChild(ichip);
      } else if (att.raster && att.raster.omitted) {
        att._imgTag = null;
        hasOmitted = true;
      } else {
        att._imgTag = null;
      }

      // 2. Canonical shared .selection-bundle.achip.mchip.selection-chip capsule in .cchips
      var group = doc.createElement("span");
      group.className = "selection-bundle achip mchip selection-chip";
      group.setAttribute("role", "group");

      var edit = doc.createElement("button");
      edit.type = "button";
      edit.className = "mchip-open selection-edit";
      edit.title = att.absPath + "\n영역: " + att.rect.w + "×" + att.rect.h + "px" + (att.note ? "\n메모: " + att.note : "");
      edit.addEventListener("click", function () {
        els.compPayloadDrawer.open = !els.compPayloadDrawer.open;
      });

      var source = doc.createElement("span");
      source.className = "selection-source";
      var b = doc.createElement("b");
      b.textContent = "@" + att.filename + " (" + att.rect.w + "×" + att.rect.h + ")";
      source.appendChild(b);

      var summaryTxt = "";
      if (att.kind === "frame" && att.lineage && att.lineage.matchedNodes && att.lineage.matchedNodes.length) {
        summaryTxt = att.lineage.matchedNodes[0].selector +
          (att.lineage.textExcerpt ? " · " + att.lineage.textExcerpt : "");
      } else if (att.note) {
        summaryTxt = att.note;
      }
      if (summaryTxt) {
        var anote = doc.createElement("span");
        anote.className = "anote";
        anote.textContent = summaryTxt;
        source.appendChild(anote);
      }
      edit.appendChild(source);

      if (att.note) {
        var noteGlyph = doc.createElement("span");
        noteGlyph.className = "selection-note";
        noteGlyph.textContent = "✎";
        noteGlyph.title = att.note;
        edit.appendChild(noteGlyph);
      }

      var refTag = doc.createElement("span");
      refTag.className = "imgtag" + (att._imgTag ? "" : " is-omitted");
      refTag.textContent = att._imgTag || "캡처 생략";

      var unchip = doc.createElement("button");
      unchip.type = "button";
      unchip.className = "unchip";
      unchip.textContent = "×";
      unchip.title = "첨부 제거";
      unchip.addEventListener("click", function () { removeAttachment(att.id); });

      group.appendChild(edit);
      group.appendChild(refTag);
      group.appendChild(unchip);
      els.compCchips.appendChild(group);

      // 3. Expandable serialized payload detail inside drawer
      var card = doc.createElement("div");
      card.className = "mk-bundle-card";

      var head = doc.createElement("div");
      head.className = "mk-bundle-head";
      var title = doc.createElement("span");
      title.className = "mk-bundle-title";
      title.textContent = (att._imgTag ? att._imgTag + " · " : "") + att.filename;
      var tag = doc.createElement("span");
      tag.className = "mk-bundle-tag" + (att.env === "browser" ? " is-warn" : "");
      tag.textContent = envLabel(att);
      head.appendChild(title);
      head.appendChild(tag);
      card.appendChild(head);

      var kv = doc.createElement("div");
      kv.className = "mk-bundle-kv";

      var kAbs = doc.createElement("span");
      kAbs.className = "mk-bundle-k";
      kAbs.textContent = "Abs";
      var vAbs = doc.createElement("span");
      vAbs.className = "mk-bundle-v";
      vAbs.textContent = att.absPath;

      var kRect = doc.createElement("span");
      kRect.className = "mk-bundle-k";
      kRect.textContent = "영역";
      var vRect = doc.createElement("span");
      vRect.className = "mk-bundle-v";
      vRect.textContent =
        "x=" + att.rect.x + ", y=" + att.rect.y + " (" + att.rect.w + " × " + att.rect.h + " px)";

      kv.appendChild(kAbs);
      kv.appendChild(vAbs);
      kv.appendChild(kRect);
      kv.appendChild(vRect);
      card.appendChild(kv);

      if (att.kind === "frame" && att.lineage) {
        var pre = doc.createElement("pre");
        pre.className = "mk-lineage-block";
        pre.textContent = att.lineage.structuredText;
        card.appendChild(pre);
      }

      if (att.note) {
        var noteEl = doc.createElement("div");
        noteEl.className = "mk-bundle-note";
        noteEl.textContent = "메모: " + att.note;
        card.appendChild(noteEl);
      }

      els.compBundleInspector.appendChild(card);
    });

    els.compOmittedBanner.hidden = !hasOmitted;
  }

  function simulateSendToChat() {
    var text = els.compTextarea.value.trim();
    if (!state.attachments.length && !text) {
      showToast("첨부된 캡처 영역이나 메시지를 먼저 입력해 주세요.");
      return;
    }

    var msg = doc.createElement("div");
    msg.className = "msg user";

    var mh = doc.createElement("div");
    mh.className = "mh";
    var timeStr = new Date().toLocaleTimeString("ko-KR", { hour: "2-digit", minute: "2-digit" });
    var mhTime = doc.createElement("span");
    mhTime.textContent = timeStr;
    var mhWho = doc.createElement("b");
    mhWho.textContent = "사용자";
    mh.appendChild(mhTime);
    mh.appendChild(mhWho);

    var bub = doc.createElement("div");
    bub.className = "bub";

    state.attachments.forEach(function (att) {
      if (att.raster && att.raster.captured && att.raster.dataUrl) {
        var img = doc.createElement("img");
        img.className = "msg-sent-thumb";
        img.src = att.raster.dataUrl;
        img.alt = att.filename;
        bub.appendChild(img);
      }
      var meta = doc.createElement("div");
      meta.className = "msg-sent-meta";
      meta.textContent =
        (att._imgTag ? att._imgTag + " " : "[캡처 생략] ") +
        "Abs: " + att.absPath + " (" + att.rect.w + "×" + att.rect.h + "px)";
      bub.appendChild(meta);

      if (att.kind === "frame" && att.lineage && att.lineage.structuredText) {
        var pre = doc.createElement("pre");
        pre.className = "msg-sent-lineage";
        pre.textContent = att.lineage.structuredText;
        bub.appendChild(pre);
      }

      if (att.note) {
        var noteP = doc.createElement("div");
        noteP.textContent = att.note;
        bub.appendChild(noteP);
      }
    });

    if (text) {
      var userTxt = doc.createElement("div");
      userTxt.textContent = text;
      bub.appendChild(userTxt);
    }

    msg.appendChild(mh);
    msg.appendChild(bub);
    els.chatFeed.appendChild(msg);
    els.chatFeed.scrollTop = els.chatFeed.scrollHeight;

    state.attachments = [];
    els.compTextarea.value = "";
    renderComposerAttachments();
    showToast("대화 스레드에 첨부 번들을 전송했습니다 (시뮬레이션).");
  }

  /* ===== Card Bottom Grip Resize (cards-unit.js) ===== */
  function wireCardGrip() {
    var drag = null;
    els.cardGrip.addEventListener("pointerdown", function (e) {
      if (e.button !== undefined && e.button !== 0) return;
      drag = { y: e.clientY, h: els.cardBody.getBoundingClientRect().height };
      els.card.classList.add("drag");
      try { els.cardGrip.setPointerCapture(e.pointerId); } catch (err) {}
      e.preventDefault();
    });
    els.cardGrip.addEventListener("pointermove", function (e) {
      if (!drag) return;
      var next = clamp(Math.round(drag.h + e.clientY - drag.y), 320, 760);
      els.cardBody.style.height = next + "px";
      if (state.capturing && state.rect) {
        state.rect = clampRect(state.rect, getOverlayBounds());
        updateSelectionUI();
        positionMentionBox();
      }
    });
    function endGrip() {
      if (!drag) return;
      drag = null;
      els.card.classList.remove("drag");
    }
    els.cardGrip.addEventListener("pointerup", endGrip);
    els.cardGrip.addEventListener("pointercancel", endGrip);
    els.cardGrip.addEventListener("dblclick", function () {
      els.cardBody.style.height = "500px";
      if (state.capturing && state.rect) {
        state.rect = clampRect(state.rect, getOverlayBounds());
        updateSelectionUI();
        positionMentionBox();
      }
    });
  }

  /* ===== Event Wiring ===== */
  els.tabs.forEach(function (tab) {
    tab.addEventListener("click", function () {
      var nextId = tab.getAttribute("data-scenario");
      applyScenario(nextId, { autoDemo: state.capturing });
    });
  });

  els.btnDemoCapture.addEventListener("click", function () {
    var sc = Api.getScenario(state.scenarioId);
    enterCaptureMode(sc.defaultRect);
  });

  els.btnCamera.addEventListener("click", function () {
    if (state.capturing) exitCaptureMode();
    else enterCaptureMode(null);
  });

  els.btnRefresh.addEventListener("click", function () {
    flashCard();
    if (state.scenarioId === "image-canvas") {
      Api.drawArchitectureDiagram(els.sourceImageCanvas);
    }
    if (state.capturing && state.rect) {
      scheduleCaptureRefresh(true);
    }
    showToast("미리보기를 새로고침했습니다.");
  });

  els.btnPin.addEventListener("click", function () {
    state.pinned = !state.pinned;
    els.btnPin.setAttribute("aria-pressed", String(state.pinned));
  });

  els.btnFold.addEventListener("click", function () {
    setCardFolded(!state.folded);
  });

  els.btnClose.addEventListener("click", function () {
    setCardClosed(true);
  });

  els.btnReopenCard.addEventListener("click", function () {
    setCardClosed(false);
    flashCard();
  });

  els.zoomOut.addEventListener("click", function () { applyZoom(state.zoom - 0.1); });
  els.zoomReset.addEventListener("click", function () { applyZoom(1); });
  els.zoomIn.addEventListener("click", function () { applyZoom(state.zoom + 0.1); });

  els.captureOverlay.addEventListener("pointerdown", onOverlayPointerDown);
  els.captureOverlay.addEventListener("pointermove", onOverlayPointerMove);
  els.captureOverlay.addEventListener("pointerup", onOverlayPointerUp);
  els.captureOverlay.addEventListener("pointercancel", onOverlayPointerUp);

  els.cmbReselectBtn.addEventListener("click", function () {
    clearSelectionOnly();
  });

  els.cmbCancelBtn.addEventListener("click", function () {
    exitCaptureMode();
  });

  els.cmbAttachBtn.addEventListener("click", function () {
    attachCurrentRegion();
  });

  els.cmbNoteInput.addEventListener("input", syncPopoverTextState);

  els.cmbTrashBtn.addEventListener("click", function () {
    els.cmbNoteInput.value = "";
    syncPopoverTextState();
    els.cmbNoteInput.focus({ preventScroll: true });
  });

  els.cmbNoteInput.addEventListener("keydown", function (e) {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      attachCurrentRegion();
    }
  });

  els.btnClearComposer.addEventListener("click", function () {
    state.attachments = [];
    renderComposerAttachments();
    showToast("첨부 항목을 비웠습니다.");
  });

  els.compSendBtn.addEventListener("click", simulateSendToChat);

  doc.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && state.capturing) {
      e.preventDefault();
      exitCaptureMode();
    }
  });

  window.addEventListener("resize", function () {
    if (state.capturing && state.rect) {
      state.rect = clampRect(state.rect, getOverlayBounds());
      updateSelectionUI();
      positionMentionBox();
    }
  });

  wireCardGrip();
  applyScenario("html-electron", { autoDemo: false });
  renderComposerAttachments();
})();
