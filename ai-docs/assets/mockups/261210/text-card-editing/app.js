/* ==========================================================================
   Werkschaft Text & Markdown Preview Card Editing — Interactive Controller
   Uses MockPreviewApi (./mock-api.js) with zero external dependencies.
   ========================================================================== */
(function () {
  "use strict";

  var Api = window.MockPreviewApi;
  if (!Api) return;

  // Vendored / standard Lucide SVG paths (14x14 viewBox 0 0 24 24)
  var ICONS = {
    "file-text": '<path d="M6 22a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h8a2.4 2.4 0 0 1 1.704.706l3.588 3.588A2.4 2.4 0 0 1 20 8v12a2 2 0 0 1-2 2z"/><path d="M14 2v5a1 1 0 0 0 1 1h5"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>',
    "file-code": '<path d="M6 22a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h8a2.4 2.4 0 0 1 1.704.706l3.588 3.588A2.4 2.4 0 0 1 20 8v12a2 2 0 0 1-2 2z"/><path d="M14 2v5a1 1 0 0 0 1 1h5"/><path d="M10 12.5 8 15l2 2.5"/><path d="m14 12.5 2 2.5-2 2.5"/>',
    "eye": '<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>',
    "refresh-cw": '<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>',
    "x": '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
    "save": '<path d="M15.2 3a2 2 0 0 1 1.4.6l3.8 3.8a2 2 0 0 1 .6 1.4V19a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z"/><path d="M17 21v-7a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v7"/><path d="M7 3v4a1 1 0 0 0 1 1h7"/>',
    "rotate-ccw": '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>',
    "lock": '<rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
    "globe": '<circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/>',
    "alert-triangle": '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>',
    "check": '<path d="M20 6 9 17l-5-5"/>'
  };

  function svgIcon(name) {
    return '<svg class="li" viewBox="0 0 24 24" aria-hidden="true">' + (ICONS[name] || ICONS["file-text"]) + "</svg>";
  }

  function escHtml(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function formatInlineMd(raw) {
    var s = escHtml(raw);
    // Inline code first with placeholders so inner markdown chars are untouched
    var codes = [];
    s = s.replace(/`([^`]+)`/g, function (_m, inner) {
      var idx = codes.length;
      codes.push("<code>" + inner + "</code>");
      return "\u0000CODE" + idx + "\u0000";
    });
    s = s.replace(/\[([^\]]+)\]\(([^)]+)\)/g, function (_m, label, url) {
      return '<a href="#' + escHtml(url) + '" onclick="return false" title="' + escHtml(url) + '">' + label + "</a>";
    });
    s = s.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
    s = s.replace(/\*([^*]+)\*/g, "<em>$1</em>");
    s = s.replace(/\u0000CODE(\d+)\u0000/g, function (_m, idx) {
      return codes[Number(idx)] || "";
    });
    return s;
  }

  function renderMarkdownHtml(text) {
    var lines = String(text || "").replace(/\r\n/g, "\n").split("\n");
    var html = [];
    var i = 0;

    function isTableRow(ln) {
      return /^\s*\|.*\|\s*$/.test(ln);
    }
    function isTableSep(ln) {
      return /^\s*\|(?:\s*:?-{2,}:?\s*\|)+\s*$/.test(ln);
    }
    function splitCells(ln) {
      return ln.trim().replace(/^\|/, "").replace(/\|$/, "").split("|").map(function (c) { return c.trim(); });
    }

    while (i < lines.length) {
      var line = lines[i];

      if (/^\s*$/.test(line)) {
        i++;
        continue;
      }

      // Fenced code block
      var fence = line.match(/^```(\S*)\s*$/);
      if (fence) {
        var lang = fence[1] || "";
        var buf = [];
        i++;
        while (i < lines.length && !/^```\s*$/.test(lines[i])) {
          buf.push(lines[i]);
          i++;
        }
        if (i < lines.length) i++;
        html.push('<pre><code' + (lang ? ' class="language-' + escHtml(lang) + '"' : "") + ">" + escHtml(buf.join("\n")) + "</code></pre>");
        continue;
      }

      // Horizontal rule
      if (/^\s*(?:---+|===+|\*\*\*+)\s*$/.test(line)) {
        html.push("<hr>");
        i++;
        continue;
      }

      // Headings h1..h4
      var hd = line.match(/^(#{1,4})\s+(.+)$/);
      if (hd) {
        var lvl = hd[1].length;
        html.push("<h" + lvl + ">" + formatInlineMd(hd[2]) + "</h" + lvl + ">");
        i++;
        continue;
      }

      // Table
      if (isTableRow(line) && i + 1 < lines.length && isTableSep(lines[i + 1])) {
        var headers = splitCells(line);
        i += 2;
        var rows = [];
        while (i < lines.length && isTableRow(lines[i])) {
          rows.push(splitCells(lines[i]));
          i++;
        }
        var ths = headers.map(function (h) { return "<th>" + formatInlineMd(h) + "</th>"; }).join("");
        var trs = rows.map(function (r) {
          return "<tr>" + headers.map(function (_h, ci) { return "<td>" + formatInlineMd(r[ci] || "") + "</td>"; }).join("") + "</tr>";
        }).join("");
        html.push("<table><thead><tr>" + ths + "</tr></thead><tbody>" + trs + "</tbody></table>");
        continue;
      }

      // Blockquote
      if (/^\s*>\s?/.test(line)) {
        var bq = [];
        while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
          bq.push(lines[i].replace(/^\s*>\s?/, ""));
          i++;
        }
        html.push("<blockquote><p>" + bq.map(formatInlineMd).join("<br>") + "</p></blockquote>");
        continue;
      }

      // Unordered / task list
      if (/^\s*[-*]\s+/.test(line)) {
        var items = [];
        while (i < lines.length && /^\s*[-*]\s+/.test(lines[i])) {
          var itemRaw = lines[i].replace(/^\s*[-*]\s+/, "");
          var task = itemRaw.match(/^\[( |x|X)\]\s+(.*)$/);
          if (task) {
            var checked = task[1].toLowerCase() === "x" ? " checked" : "";
            items.push('<li class="task-item"><input type="checkbox" disabled' + checked + ">" + formatInlineMd(task[2]) + "</li>");
          } else {
            items.push("<li>" + formatInlineMd(itemRaw) + "</li>");
          }
          i++;
        }
        html.push("<ul>" + items.join("") + "</ul>");
        continue;
      }

      // Ordered list
      if (/^\s*\d+\.\s+/.test(line)) {
        var oitems = [];
        while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
          oitems.push("<li>" + formatInlineMd(lines[i].replace(/^\s*\d+\.\s+/, "")) + "</li>");
          i++;
        }
        html.push("<ol>" + oitems.join("") + "</ol>");
        continue;
      }

      // Paragraph
      var para = [line];
      i++;
      while (
        i < lines.length &&
        !/^\s*$/.test(lines[i]) &&
        !/^(#{1,4})\s+/.test(lines[i]) &&
        !/^```/.test(lines[i]) &&
        !/^\s*>\s?/.test(lines[i]) &&
        !/^\s*[-*]\s+/.test(lines[i]) &&
        !/^\s*\d+\.\s+/.test(lines[i]) &&
        !(isTableRow(lines[i]) && i + 1 < lines.length && isTableSep(lines[i + 1]))
      ) {
        para.push(lines[i]);
        i++;
      }
      html.push("<p>" + para.map(formatInlineMd).join(" ") + "</p>");
    }

    return html.join("\n") || '<p style="color:var(--wb-muted-fg)">(빈 문서)</p>';
  }

  function renderYamlPre(text) {
    var pre = document.createElement("pre");
    pre.className = "pv-txt chroma";
    var lines = String(text || "").replace(/\r\n/g, "\n").split("\n");
    lines.forEach(function (ln, idx) {
      if (idx > 0) pre.appendChild(document.createTextNode("\n"));
      var trimmed = ln.trimStart();
      if (trimmed.charAt(0) === "#") {
        var cSpan = document.createElement("span");
        cSpan.className = "t-c";
        cSpan.textContent = ln;
        pre.appendChild(cSpan);
        return;
      }
      var kv = ln.match(/^(\s*)([A-Za-z0-9_.-]+)(\s*:\s*)(.*)$/);
      if (kv) {
        if (kv[1]) pre.appendChild(document.createTextNode(kv[1]));
        var kSpan = document.createElement("span");
        kSpan.className = "t-k";
        kSpan.textContent = kv[2];
        pre.appendChild(kSpan);
        pre.appendChild(document.createTextNode(kv[3]));
        var val = kv[4];
        if (val) {
          var vSpan = document.createElement("span");
          if (/^["'].*["']$/.test(val.trim())) vSpan.className = "t-s";
          else if (/^(true|false|null|\d+(?:\.\d+)?)$/.test(val.trim())) vSpan.className = "t-m";
          vSpan.textContent = val;
          pre.appendChild(vSpan);
        }
        return;
      }
      pre.appendChild(document.createTextNode(ln));
    });
    return pre;
  }

  function renderPlainPre(text) {
    var pre = document.createElement("pre");
    pre.className = "pv-txt";
    pre.textContent = String(text || "");
    return pre;
  }

  // --------------------------------------------------------------------------
  // Application State
  // --------------------------------------------------------------------------
  var state = {
    presetId: "config",
    widthMode: "wide",
    closed: false,
    loading: false,
    file: null,
    viewOnly: true, // Browser session default: editing Off -> View-Only ON
    baseText: "",
    baseSha256: "",
    draftText: "",
    mdMode: "edit", // "edit" | "preview" while editing markdown
    saving: false,
    justSaved: false,
    guard: null,    // { action: "relock" | "reload" | "close" }
    conflict: null, // { current_sha256, current_text, current_eol, current_rev, updated_at }
    eyePopOpen: false,
    eyePopHover: false,
    externalNote: ""
  };

  var timers = {
    eyeFlash: 0,
    eyePop: 0,
    saved: 0,
    extNote: 0
  };

  // DOM References
  var dom = {
    stage: document.getElementById("stage"),
    cardHost: document.getElementById("card-host"),
    segPreset: document.getElementById("seg-preset"),
    segWidth: document.getElementById("seg-width"),
    btnSimKey: document.getElementById("btn-sim-key"),
    btnSimConflict: document.getElementById("btn-sim-conflict"),
    readout: document.getElementById("readout")
  };

  // Card DOM nodes (rebuilt on preset load / reopen, updated surgically on input)
  var cardDom = null;

  function isDirty() {
    return !!(state.file && state.file.writable && !state.viewOnly && state.draftText !== state.baseText);
  }

  function shortSha(sha) {
    return sha ? String(sha).slice(0, 8) : "--------";
  }

  function lineCount(txt) {
    if (!txt) return 1;
    return String(txt).replace(/\r\n/g, "\n").split("\n").length;
  }

  function clearTimer(key) {
    if (timers[key]) {
      clearTimeout(timers[key]);
      timers[key] = 0;
    }
  }

  // --------------------------------------------------------------------------
  // Preset Loading & Actions
  // --------------------------------------------------------------------------
  function loadPreset(id) {
    clearTimer("saved");
    clearTimer("eyeFlash");
    clearTimer("eyePop");
    state.presetId = id;
    state.closed = false;
    state.loading = true;
    state.viewOnly = true;
    state.mdMode = "edit";
    state.saving = false;
    state.justSaved = false;
    state.guard = null;
    state.conflict = null;
    state.eyePopOpen = false;
    state.externalNote = "";

    syncDemoBar();
    Api.loadPreview(id).then(function (res) {
      if (state.presetId !== id) return;
      state.loading = false;
      if (!res.ok) return;
      state.file = res.data;
      state.baseText = res.data.text;
      state.draftText = res.data.text;
      state.baseSha256 = res.data.sha256;
      renderCardFull();
      syncDemoBar();
    });
  }

  function reloadFromDisk() {
    if (!state.file) return;
    var id = state.file.id;
    clearTimer("saved");
    state.loading = true;
    state.justSaved = false;
    state.guard = null;
    state.conflict = null;
    Api.loadPreview(id).then(function (res) {
      if (state.presetId !== id || !res.ok) return;
      state.loading = false;
      state.file = res.data;
      state.baseText = res.data.text;
      state.draftText = res.data.text;
      state.baseSha256 = res.data.sha256;
      renderCardFull();
      syncDemoBar();
    });
  }

  function setSavedPillBriefly() {
    clearTimer("saved");
    state.justSaved = true;
    syncHeaderState();
    timers.saved = setTimeout(function () {
      state.justSaved = false;
      syncHeaderState();
      syncDemoBar();
    }, 2400);
  }

  function saveDraft(opts) {
    opts = opts || {};
    if (!state.file || !state.file.writable || state.saving) return Promise.resolve(false);
    var expected = opts.forceSha256 || state.baseSha256;
    if (!opts.force && !isDirty()) {
      return Promise.resolve(true);
    }
    state.saving = true;
    state.justSaved = false;
    syncHeaderState();
    syncDemoBar();

    return Api.saveFile({
      id: state.file.id,
      text: state.draftText,
      expected_sha256: expected,
      eol: state.file.eol
    }).then(function (res) {
      state.saving = false;
      if (res.ok) {
        state.baseText = state.draftText;
        state.baseSha256 = res.sha256;
        state.file.sha256 = res.sha256;
        state.file.rev = res.rev;
        state.file.updatedAt = res.updated_at;
        state.conflict = null;
        state.guard = null;
        setSavedPillBriefly();
        renderBanners();
        syncHeaderState();
        syncFooter();
        syncDemoBar();
        return true;
      }
      if (res.status === 409) {
        state.guard = null;
        state.conflict = res;
        renderBanners();
        syncHeaderState();
        syncDemoBar();
        return false;
      }
      syncHeaderState();
      syncDemoBar();
      return false;
    });
  }

  function unlockEditing() {
    if (!state.file || !state.file.writable) return;
    hideEyePopover();
    state.viewOnly = false;
    state.mdMode = "edit";
    state.guard = null;
    renderCardFull();
    syncDemoBar();
    if (cardDom && cardDom.editor) {
      cardDom.editor.focus();
      var len = cardDom.editor.value.length;
      cardDom.editor.setSelectionRange(len, len);
    }
  }

  function completePendingAction(action) {
    state.guard = null;
    if (action === "relock") {
      state.viewOnly = true;
      state.mdMode = "edit";
      state.conflict = null;
      renderCardFull();
      syncDemoBar();
    } else if (action === "reload") {
      reloadFromDisk();
    } else if (action === "close") {
      state.closed = true;
      state.conflict = null;
      renderCardFull();
      syncDemoBar();
    }
  }

  function requestAction(action) {
    if (isDirty()) {
      state.guard = { action: action };
      renderBanners();
      syncDemoBar();
      return;
    }
    completePendingAction(action);
  }

  function revertDraft() {
    if (!state.file) return;
    state.draftText = state.baseText;
    state.guard = null;
    state.conflict = null;
    if (cardDom && cardDom.editor) {
      cardDom.editor.value = state.draftText;
    }
    if (state.file.kind === "markdown" && state.mdMode === "preview") {
      renderBody();
    }
    renderBanners();
    syncHeaderState();
    syncFooter();
    syncDemoBar();
  }

  // --------------------------------------------------------------------------
  // View-Only Eye Flash & Anchored Popover
  // --------------------------------------------------------------------------
  function hideEyePopover() {
    clearTimer("eyePop");
    state.eyePopOpen = false;
    if (cardDom && cardDom.eyePop) {
      cardDom.eyePop.classList.remove("is-open");
    }
  }

  function scheduleEyePopoverFade() {
    clearTimer("eyePop");
    timers.eyePop = setTimeout(function () {
      if (!state.eyePopHover) hideEyePopover();
    }, 2500);
  }

  function triggerLockedKeyFeedback() {
    if (!cardDom || !cardDom.eyeBtn || !state.file) return;
    clearTimer("eyeFlash");
    var btn = cardDom.eyeBtn;
    btn.classList.remove("is-denied-flash");
    void btn.offsetWidth;
    btn.classList.add("is-denied-flash");
    timers.eyeFlash = setTimeout(function () {
      btn.classList.remove("is-denied-flash");
    }, 920);

    var pop = cardDom.eyePop;
    var act = cardDom.eyePopAct;
    var isReadonly = !state.file.writable;
    pop.classList.toggle("is-readonly", isReadonly);
    if (isReadonly) {
      act.disabled = true;
      act.textContent = state.file.readonlyReason || "외부 링크 파일은 읽기 전용입니다";
    } else {
      act.disabled = false;
      act.textContent = "보기 전용 모드입니다 · 눌러서 해제하기";
    }
    state.eyePopOpen = true;
    pop.classList.add("is-open");
    scheduleEyePopoverFade();
  }

  function isEditAttemptKey(e) {
    if (!e || e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return false;
    if (e.key === "Backspace" || e.key === "Delete" || e.key === "Enter") return true;
    return typeof e.key === "string" && e.key.length === 1;
  }

  // --------------------------------------------------------------------------
  // Card Rendering (full shell + surgical sub-updates)
  // --------------------------------------------------------------------------
  function kindBadgeText(f) {
    if (!f.writable) return "외부 · 읽기 전용";
    if (f.global) return "전역 · Markdown";
    if (f.kind === "markdown") return "Markdown";
    return "텍스트";
  }

  function kindScopeAttr(f) {
    if (!f.writable) return "outside";
    if (f.global) return "global";
    return "workspace";
  }

  function renderCardFull() {
    var host = dom.cardHost;
    host.textContent = "";
    cardDom = null;

    if (state.closed) {
      var closedBox = document.createElement("div");
      closedBox.className = "pv-closed-box";
      var p = document.createElement("p");
      p.textContent = (state.file ? state.file.name : "파일") + " 카드가 닫혔습니다.";
      var reopen = document.createElement("button");
      reopen.type = "button";
      reopen.className = "pv-bact primary";
      reopen.textContent = "카드 다시 열기";
      reopen.addEventListener("click", function () {
        loadPreset(state.presetId);
      });
      closedBox.appendChild(p);
      closedBox.appendChild(reopen);
      host.appendChild(closedBox);
      return;
    }

    var f = state.file;
    if (!f) return;

    var card = document.createElement("article");
    card.className = "bcard";
    card.setAttribute("data-kind", "preview");
    card.setAttribute("data-preview-kind", f.kind);

    var inner = document.createElement("div");
    inner.className = "bc-in";

    // Header wrapper
    var headWrap = document.createElement("div");
    headWrap.className = "bc-head-wrap";

    var hd = document.createElement("header");
    hd.className = "bc-hd";

    var ic = document.createElement("span");
    ic.className = "bc-ic";
    ic.innerHTML = svgIcon(f.global ? "globe" : (f.syntax === "yaml" ? "file-code" : "file-text"));

    var nm = document.createElement("span");
    nm.className = "bc-nm";
    nm.textContent = f.name;
    nm.title = f.name;

    var sub = document.createElement("span");
    sub.className = "bc-sub";
    sub.textContent = f.global ? (f.root + "/" + f.path) : f.path;
    sub.title = f.root + "/" + f.path;

    var kind = document.createElement("span");
    kind.className = "bc-kind";
    kind.setAttribute("data-scope", kindScopeAttr(f));
    if (!f.writable) {
      kind.innerHTML = svgIcon("lock") + "<span>" + escHtml(kindBadgeText(f)) + "</span>";
      kind.title = f.readonlyReason || "외부 링크 파일은 읽기 전용입니다";
    } else {
      kind.textContent = kindBadgeText(f);
    }

    var statePill = document.createElement("span");
    statePill.className = "pv-state-pill";
    statePill.hidden = true;

    var acts = document.createElement("span");
    acts.className = "bc-acts";

    var eyeBtn = document.createElement("button");
    eyeBtn.type = "button";
    eyeBtn.className = "ibtn pv-eye-btn";
    eyeBtn.innerHTML = svgIcon("eye");
    eyeBtn.addEventListener("click", function () {
      if (!f.writable) return;
      if (state.viewOnly) unlockEditing();
      else requestAction("relock");
    });

    var reloadBtn = document.createElement("button");
    reloadBtn.type = "button";
    reloadBtn.className = "ibtn";
    reloadBtn.innerHTML = svgIcon("refresh-cw");
    reloadBtn.title = "새로고침";
    reloadBtn.setAttribute("aria-label", "새로고침");
    reloadBtn.addEventListener("click", function () {
      requestAction("reload");
    });

    var closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "ibtn bc-close";
    closeBtn.innerHTML = svgIcon("x");
    closeBtn.title = "닫기";
    closeBtn.setAttribute("aria-label", "닫기");
    closeBtn.addEventListener("click", function () {
      requestAction("close");
    });

    acts.appendChild(eyeBtn);
    acts.appendChild(reloadBtn);
    acts.appendChild(closeBtn);

    hd.appendChild(ic);
    hd.appendChild(nm);
    hd.appendChild(sub);
    hd.appendChild(kind);
    hd.appendChild(statePill);
    hd.appendChild(acts);
    headWrap.appendChild(hd);

    // Editing sub-header bar (.bc-edbar)
    var edBar = document.createElement("div");
    edBar.className = "bc-edbar";
    edBar.hidden = state.viewOnly || !f.writable;

    var edL = document.createElement("div");
    edL.className = "bc-edbar-l";

    var mdSeg = null, mdEditBtn = null, mdPreviewBtn = null;
    if (f.kind === "markdown" && f.writable) {
      mdSeg = document.createElement("div");
      mdSeg.className = "pv-mode-seg";
      mdSeg.setAttribute("role", "group");
      mdSeg.setAttribute("aria-label", "마크다운 보기 전환");

      mdEditBtn = document.createElement("button");
      mdEditBtn.type = "button";
      mdEditBtn.textContent = "편집";
      mdEditBtn.addEventListener("click", function () {
        if (state.mdMode === "edit") return;
        state.mdMode = "edit";
        renderBody();
        syncHeaderState();
        syncDemoBar();
        if (cardDom && cardDom.editor) cardDom.editor.focus();
      });

      mdPreviewBtn = document.createElement("button");
      mdPreviewBtn.type = "button";
      mdPreviewBtn.textContent = "미리보기";
      mdPreviewBtn.addEventListener("click", function () {
        if (state.mdMode === "preview") return;
        state.mdMode = "preview";
        renderBody();
        syncHeaderState();
        syncDemoBar();
      });

      mdSeg.appendChild(mdEditBtn);
      mdSeg.appendChild(mdPreviewBtn);
      edL.appendChild(mdSeg);
    } else if (f.writable) {
      var edTag = document.createElement("span");
      edTag.className = "pv-ed-tag";
      edTag.innerHTML = '<span class="pv-ed-dot" aria-hidden="true"></span><span>편집 모드</span>';
      edL.appendChild(edTag);
    }

    var edR = document.createElement("div");
    edR.className = "bc-edbar-r";

    var revertBtn = document.createElement("button");
    revertBtn.type = "button";
    revertBtn.className = "pv-act-btn ghost";
    revertBtn.innerHTML = svgIcon("rotate-ccw") + "<span>되돌리기</span>";
    revertBtn.title = "디스크 기준으로 변경 되돌리기";
    revertBtn.addEventListener("click", revertDraft);

    var saveBtn = document.createElement("button");
    saveBtn.type = "button";
    saveBtn.className = "pv-act-btn primary";
    saveBtn.innerHTML = svgIcon("save") + '<span>저장</span><kbd class="pv-kbd">Ctrl+S</kbd>';
    saveBtn.title = "저장 (Ctrl+S)";
    saveBtn.addEventListener("click", function () { saveDraft(); });

    edR.appendChild(revertBtn);
    edR.appendChild(saveBtn);
    edBar.appendChild(edL);
    edBar.appendChild(edR);
    headWrap.appendChild(edBar);

    // Anchored Eye Popover Tooltip
    var eyePop = document.createElement("div");
    eyePop.className = "pv-eye-pop";
    eyePop.setAttribute("role", "status");
    eyePop.setAttribute("aria-live", "polite");

    var eyePopDot = document.createElement("span");
    eyePopDot.className = "pv-eye-pop-dot";
    eyePopDot.setAttribute("aria-hidden", "true");

    var eyePopAct = document.createElement("button");
    eyePopAct.type = "button";
    eyePopAct.className = "pv-eye-pop-act";
    eyePopAct.addEventListener("click", function () {
      if (f.writable && state.viewOnly) unlockEditing();
    });

    var eyePopX = document.createElement("button");
    eyePopX.type = "button";
    eyePopX.className = "pv-eye-pop-x";
    eyePopX.title = "닫기";
    eyePopX.setAttribute("aria-label", "알림 닫기");
    eyePopX.innerHTML = svgIcon("x");
    eyePopX.addEventListener("click", hideEyePopover);

    eyePop.addEventListener("mouseenter", function () {
      state.eyePopHover = true;
      clearTimer("eyePop");
    });
    eyePop.addEventListener("mouseleave", function () {
      state.eyePopHover = false;
      if (state.eyePopOpen) scheduleEyePopoverFade();
    });

    eyePop.appendChild(eyePopDot);
    eyePop.appendChild(eyePopAct);
    eyePop.appendChild(eyePopX);
    headWrap.appendChild(eyePop);

    // Banners Slot
    var bannerSlot = document.createElement("div");

    // Body
    var body = document.createElement("div");
    body.className = "bc-body";
    body.addEventListener("keydown", function (e) {
      if (!state.viewOnly) return;
      if (e.target && e.target.closest && e.target.closest("button, a, input, textarea")) return;
      if (e.key === "Escape" && state.eyePopOpen) {
        hideEyePopover();
        return;
      }
      if (isEditAttemptKey(e)) {
        e.preventDefault();
        triggerLockedKeyFeedback();
      }
    });

    // Footer strip
    var foot = document.createElement("div");
    foot.className = "pv-foot";
    var footL = document.createElement("span");
    footL.className = "pv-foot-l";
    var footR = document.createElement("span");
    footR.className = "pv-foot-r";
    foot.appendChild(footL);
    foot.appendChild(footR);

    var grip = document.createElement("div");
    grip.className = "bc-grip";
    grip.setAttribute("aria-hidden", "true");

    inner.appendChild(headWrap);
    inner.appendChild(bannerSlot);
    inner.appendChild(body);
    inner.appendChild(foot);
    inner.appendChild(grip);
    card.appendChild(inner);
    host.appendChild(card);

    cardDom = {
      card: card,
      eyeBtn: eyeBtn,
      eyePop: eyePop,
      eyePopAct: eyePopAct,
      statePill: statePill,
      edBar: edBar,
      mdEditBtn: mdEditBtn,
      mdPreviewBtn: mdPreviewBtn,
      revertBtn: revertBtn,
      saveBtn: saveBtn,
      bannerSlot: bannerSlot,
      body: body,
      footL: footL,
      footR: footR,
      editor: null
    };

    renderBanners();
    renderBody();
    syncHeaderState();
    syncFooter();
  }

  function renderBanners() {
    if (!cardDom) return;
    var slot = cardDom.bannerSlot;
    slot.textContent = "";

    if (state.guard) {
      var g = state.guard;
      var msg = g.action === "relock"
        ? "저장하지 않은 변경사항이 있습니다. 보기 전용으로 전환할까요?"
        : g.action === "reload"
          ? "저장하지 않은 변경사항이 있습니다. 디스크에서 다시 불러올까요?"
          : "저장하지 않은 변경사항이 있습니다. 카드를 닫을까요?";

      var box = document.createElement("div");
      box.className = "pv-banner guard";
      box.setAttribute("role", "alert");

      var top = document.createElement("div");
      top.className = "pv-banner-top";
      top.innerHTML = '<span class="pv-banner-ic">' + svgIcon("alert-triangle") + "</span>";

      var copy = document.createElement("div");
      copy.className = "pv-banner-copy";
      var title = document.createElement("div");
      title.className = "pv-banner-title";
      title.textContent = msg;
      copy.appendChild(title);
      top.appendChild(copy);

      var acts = document.createElement("div");
      acts.className = "pv-banner-acts";

      var bSave = document.createElement("button");
      bSave.type = "button";
      bSave.className = "pv-bact primary";
      bSave.textContent = "저장 후 계속";
      bSave.addEventListener("click", function () {
        saveDraft().then(function (ok) {
          if (ok) completePendingAction(g.action);
        });
      });

      var bDiscard = document.createElement("button");
      bDiscard.type = "button";
      bDiscard.className = "pv-bact danger";
      bDiscard.textContent = "변경 버리고 계속";
      bDiscard.addEventListener("click", function () {
        state.draftText = state.baseText;
        completePendingAction(g.action);
      });

      var bCancel = document.createElement("button");
      bCancel.type = "button";
      bCancel.className = "pv-bact ghost";
      bCancel.textContent = "취소";
      bCancel.addEventListener("click", function () {
        state.guard = null;
        renderBanners();
        syncDemoBar();
      });

      acts.appendChild(bSave);
      acts.appendChild(bDiscard);
      acts.appendChild(bCancel);
      box.appendChild(top);
      box.appendChild(acts);
      slot.appendChild(box);
    }

    if (state.conflict) {
      var c = state.conflict;
      var cbox = document.createElement("div");
      cbox.className = "pv-banner conflict";
      cbox.setAttribute("role", "alert");

      var ctop = document.createElement("div");
      ctop.className = "pv-banner-top";
      ctop.innerHTML = '<span class="pv-banner-ic">' + svgIcon("alert-triangle") + "</span>";

      var ccopy = document.createElement("div");
      ccopy.className = "pv-banner-copy";
      var ctitle = document.createElement("div");
      ctitle.className = "pv-banner-title";
      ctitle.textContent = "409 충돌 · 다른 곳에서 파일이 수정되었습니다";
      var cmeta = document.createElement("div");
      cmeta.className = "pv-banner-meta";
      cmeta.textContent = "기준 SHA " + shortSha(state.baseSha256) + " → 디스크 최신 " + shortSha(c.current_sha256) + " (rev " + c.current_rev + ", " + c.updated_at + ")";

      var csnip = document.createElement("div");
      csnip.className = "pv-banner-snippet";
      var diskLines = String(c.current_text || "").trim().split(/\r?\n/);
      csnip.textContent = "디스크 마지막 줄: " + (diskLines[diskLines.length - 1] || "");

      ccopy.appendChild(ctitle);
      ccopy.appendChild(cmeta);
      ccopy.appendChild(csnip);
      ctop.appendChild(ccopy);

      var cacts = document.createElement("div");
      cacts.className = "pv-banner-acts";

      var cReload = document.createElement("button");
      cReload.type = "button";
      cReload.className = "pv-bact primary";
      cReload.textContent = "디스크 버전 다시 불러오기";
      cReload.addEventListener("click", function () {
        reloadFromDisk();
      });

      var cForce = document.createElement("button");
      cForce.type = "button";
      cForce.className = "pv-bact warn";
      cForce.textContent = "내 변경으로 덮어쓰기";
      cForce.addEventListener("click", function () {
        saveDraft({ force: true, forceSha256: c.current_sha256 });
      });

      var cKeep = document.createElement("button");
      cKeep.type = "button";
      cKeep.className = "pv-bact ghost";
      cKeep.textContent = "계속 편집";
      cKeep.addEventListener("click", function () {
        state.conflict = null;
        renderBanners();
        syncDemoBar();
        if (cardDom && cardDom.editor) cardDom.editor.focus();
      });

      cacts.appendChild(cReload);
      cacts.appendChild(cForce);
      cacts.appendChild(cKeep);
      cbox.appendChild(ctop);
      cbox.appendChild(cacts);
      slot.appendChild(cbox);
    }
  }

  function renderBody() {
    if (!cardDom || !state.file) return;
    var f = state.file;
    var body = cardDom.body;
    body.textContent = "";
    cardDom.editor = null;

    if (state.viewOnly || !f.writable) {
      body.tabIndex = 0;
      body.setAttribute("aria-label", f.name + " 보기 전용 미리보기");
      if (f.kind === "markdown") {
        var art = document.createElement("article");
        art.className = "md pv-md";
        art.innerHTML = renderMarkdownHtml(state.baseText);
        body.appendChild(art);
      } else {
        var txtBox = document.createElement("div");
        txtBox.className = "pv-txtbox";
        var lines = document.createElement("div");
        lines.className = "pv-lines";
        lines.appendChild(f.syntax === "yaml" ? renderYamlPre(state.baseText) : renderPlainPre(state.baseText));
        txtBox.appendChild(lines);
        body.appendChild(txtBox);
      }
      return;
    }

    // Editing mode
    if (f.kind === "markdown" && state.mdMode === "preview") {
      body.tabIndex = 0;
      body.setAttribute("aria-label", f.name + " 편집 초안 미리보기");
      var note = document.createElement("div");
      note.className = "pv-draft-note";
      var noteTxt = document.createElement("span");
      noteTxt.textContent = isDirty() ? "미저장 초안 미리보기" : "현재 문서 미리보기";
      var backBtn = document.createElement("button");
      backBtn.type = "button";
      backBtn.textContent = "편집으로 돌아가기";
      backBtn.addEventListener("click", function () {
        state.mdMode = "edit";
        renderBody();
        syncHeaderState();
        syncDemoBar();
        if (cardDom && cardDom.editor) cardDom.editor.focus();
      });
      note.appendChild(noteTxt);
      note.appendChild(backBtn);
      body.appendChild(note);

      var mdPreview = document.createElement("article");
      mdPreview.className = "md pv-md";
      mdPreview.innerHTML = renderMarkdownHtml(state.draftText);
      body.appendChild(mdPreview);
      return;
    }

    body.removeAttribute("tabindex");
    var edWrap = document.createElement("div");
    edWrap.className = "pv-ed-wrap";
    var ta = document.createElement("textarea");
    ta.className = "pv-editor";
    ta.spellcheck = false;
    ta.setAttribute("aria-label", f.name + " 편집기");
    ta.value = state.draftText;
    ta.addEventListener("input", function () {
      state.draftText = ta.value;
      if (state.justSaved) {
        clearTimer("saved");
        state.justSaved = false;
      }
      syncHeaderState();
      syncFooter();
      syncDemoBar();
    });
    edWrap.appendChild(ta);
    body.appendChild(edWrap);
    cardDom.editor = ta;
  }

  function syncHeaderState() {
    if (!cardDom || !state.file) return;
    var f = state.file;
    var dirty = isDirty();

    // Eye button
    var eyeBtn = cardDom.eyeBtn;
    if (!f.writable) {
      eyeBtn.disabled = true;
      eyeBtn.setAttribute("aria-pressed", "true");
      eyeBtn.title = f.readonlyReason || "외부 링크 파일은 읽기 전용입니다";
      eyeBtn.setAttribute("aria-label", eyeBtn.title);
    } else {
      eyeBtn.disabled = false;
      eyeBtn.setAttribute("aria-pressed", String(state.viewOnly));
      var eyeTip = state.viewOnly
        ? "보기 전용 모드 — 눌러서 해제하기"
        : "편집 중 — 눌러서 보기 전용으로 잠그기";
      eyeBtn.title = eyeTip;
      eyeBtn.setAttribute("aria-label", eyeTip);
    }

    // Dirty / Saved pill
    var pill = cardDom.statePill;
    if (state.saving) {
      pill.hidden = false;
      pill.setAttribute("data-state", "saving");
      pill.textContent = "저장 중…";
    } else if (dirty) {
      pill.hidden = false;
      pill.setAttribute("data-state", "dirty");
      pill.textContent = "미저장";
    } else if (state.justSaved) {
      pill.hidden = false;
      pill.setAttribute("data-state", "saved");
      pill.textContent = "저장됨";
    } else {
      pill.hidden = true;
      pill.removeAttribute("data-state");
      pill.textContent = "";
    }

    // Editing sub-header bar
    cardDom.edBar.hidden = state.viewOnly || !f.writable;
    if (cardDom.mdEditBtn && cardDom.mdPreviewBtn) {
      cardDom.mdEditBtn.setAttribute("aria-pressed", String(state.mdMode === "edit"));
      cardDom.mdPreviewBtn.setAttribute("aria-pressed", String(state.mdMode === "preview"));
    }
    cardDom.revertBtn.hidden = !dirty;
    cardDom.saveBtn.disabled = !dirty || state.saving;
  }

  function syncFooter() {
    if (!cardDom || !state.file) return;
    var f = state.file;
    var activeText = state.viewOnly ? state.baseText : state.draftText;
    var lines = lineCount(activeText);
    var bytes = Api.utf8ByteLength(activeText);

    cardDom.footL.innerHTML =
      '<span class="pv-eol-pill">' + escHtml(f.eol) + "</span>" +
      "<span>UTF-8</span>" +
      "<span>" + lines + "줄 · " + bytes.toLocaleString("ko-KR") + " B</span>";

    if (!f.writable) {
      cardDom.footR.textContent = "외부 링크 · 읽기 전용";
    } else if (state.viewOnly) {
      cardDom.footR.textContent = "보기 전용 · 눈 버튼으로 편집";
    } else {
      cardDom.footR.textContent = "Ctrl+S로 저장";
    }
  }

  // --------------------------------------------------------------------------
  // Outer Demo Harness Bar Sync & Keyboard Shortcuts
  // --------------------------------------------------------------------------
  function syncDemoBar() {
    dom.stage.setAttribute("data-w", state.widthMode);

    Array.prototype.forEach.call(dom.segPreset.querySelectorAll("button[data-preset]"), function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-preset") === state.presetId));
    });
    Array.prototype.forEach.call(dom.segWidth.querySelectorAll("button[data-width]"), function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-width") === state.widthMode));
    });

    var f = state.file;
    dom.btnSimKey.disabled = state.closed || !f || !state.viewOnly;
    dom.btnSimKey.title = !state.viewOnly
      ? "보기 전용 상태에서만 시뮬레이션할 수 있습니다"
      : "카드에 포커스한 뒤 키를 누른 것과 동일하게 빨간 펄스와 툴팁을 확인합니다";

    dom.btnSimConflict.disabled = state.closed || !f || !f.writable;
    dom.btnSimConflict.title = f && !f.writable
      ? "읽기 전용 파일에는 충돌을 시뮬레이션할 수 없습니다"
      : "디스크 파일의 SHA-256을 몰래 변경해 다음 Ctrl+S에서 409 충돌을 유발합니다";

    // Live state readout
    if (!f) {
      dom.readout.textContent = "불러오는 중…";
      return;
    }
    var modePillClass = !f.writable ? "readonly" : (state.viewOnly ? "locked" : "editing");
    var modeText = !f.writable ? "읽기 전용" : (state.viewOnly ? "보기 전용 (잠김)" : "편집 중");
    var dirtyText = state.conflict
      ? "409 충돌 대기"
      : isDirty()
        ? "미저장 변경 있음"
        : (state.justSaved ? "저장됨" : "깨끗함");
    var dirtyClass = isDirty() || state.conflict ? "dirty" : modePillClass;

    var parts = [
      '<span class="mk-pill ' + modePillClass + '">모드: ' + modeText + "</span>",
      '<span class="mk-pill ' + dirtyClass + '">상태: ' + dirtyText + "</span>",
      "<span>기준 SHA <b>" + shortSha(state.baseSha256) + "</b></span>",
      "<span>디스크 SHA <b>" + shortSha(f.sha256) + "</b> (rev " + f.rev + ")</span>",
      "<span>개행 <b>" + escHtml(f.eol) + "</b></span>"
    ];
    if (state.externalNote) {
      parts.push('<span style="color:var(--wb-warn)">' + escHtml(state.externalNote) + "</span>");
    }
    dom.readout.innerHTML = parts.join("");
  }

  dom.segPreset.addEventListener("click", function (e) {
    var btn = e.target.closest("button[data-preset]");
    if (!btn) return;
    loadPreset(btn.getAttribute("data-preset"));
  });

  dom.segWidth.addEventListener("click", function (e) {
    var btn = e.target.closest("button[data-width]");
    if (!btn) return;
    state.widthMode = btn.getAttribute("data-width");
    syncDemoBar();
  });

  dom.btnSimKey.addEventListener("click", function () {
    if (!cardDom || !state.viewOnly || state.closed) return;
    if (cardDom.body && cardDom.body.focus) cardDom.body.focus();
    triggerLockedKeyFeedback();
  });

  dom.btnSimConflict.addEventListener("click", function () {
    if (!state.file || !state.file.writable || state.closed) return;
    var res = Api.simulateExternalChange(state.file.id);
    if (!res.ok) return;
    state.file.sha256 = res.sha256;
    state.file.rev = res.rev;
    clearTimer("extNote");
    state.externalNote = "외부 변경 적용됨 (rev " + res.rev + " · 저장 시 409 충돌)";
    syncDemoBar();
    timers.extNote = setTimeout(function () {
      state.externalNote = "";
      syncDemoBar();
    }, 4500);
  });

  // Global Ctrl+S / Cmd+S handler when editing
  document.addEventListener("keydown", function (e) {
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && String(e.key).toLowerCase() === "s") {
      if (state.closed || !state.file || !state.file.writable || state.viewOnly) return;
      e.preventDefault();
      saveDraft();
    }
  });

  // Initialize default preset
  loadPreset("config");
})();
