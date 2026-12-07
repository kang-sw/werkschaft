/* Machine-global Dashboard Memos with live SSE sync. Basic Markdown via WsMdParser, never raw HTML. */
(function (window) {
  "use strict";
  // Shortest column first, in list order; ties go left. keep maps a memo id to
  // the column it already holds, so saving an edit never moves other notes.
  function layout(ids, heights, count, keep) {
    var sums = [], out = {};
    for (var c = 0; c < count; c++) sums.push(0);
    ids.forEach(function (id, i) {
      var col = keep && keep[id] < count ? keep[id] : sums.indexOf(Math.min.apply(null, sums));
      out[id] = col; sums[col] += heights[i] || 0;
    });
    return out;
  }
  function hasWord(cls, word) {
    if (!cls) return false;
    var parts = cls.split(" ");
    for (var i = 0; i < parts.length; i++) if (parts[i] === word) return true;
    return false;
  }
  function setClass(el, name, on) {
    if (!el) return;
    var parts = (el.className || "").split(" ").filter(function (c) { return c && c !== name; });
    if (on) parts.push(name);
    el.className = parts.join(" ");
  }
  function safeHref(raw) {
    if (typeof raw !== "string") return null;
    var s = raw.trim();
    if (!s || /[\x00-\x1f\x7f\s]/.test(s) || !/^https?:\/\//i.test(s)) return null;
    var URLCtor = window.URL || (typeof URL === "function" ? URL : null);
    if (URLCtor) {
      try {
        var u = new URLCtor(s);
        if (u.protocol !== "http:" && u.protocol !== "https:") return null;
        return s;
      } catch (_) {
        return null;
      }
    }
    if (!/^https?:\/\/[^\/\s?#]+/i.test(s)) return null;
    return s;
  }
  function stripIndentCols(str, maxCols) {
    var cols = 0, i = 0;
    while (i < str.length && cols < maxCols) {
      var ch = str.charAt(i);
      if (ch === " ") { cols += 1; i++; }
      else if (ch === "\t") {
        var step = 4 - (cols % 4);
        if (cols + step > maxCols) {
          var pad = "";
          for (var k = 0; k < cols + step - maxCols; k++) pad += " ";
          return pad + str.slice(i + 1);
        }
        cols += step; i++;
      } else break;
    }
    return str.slice(i);
  }
  function findTaskToken(rawText, index) {
    if (typeof rawText !== "string" || typeof index !== "number" || !isFinite(index) || index < 0 || Math.floor(index) !== index) return null;
    if (!window.WsMdParser || typeof window.WsMdParser.parse !== "function") return null;
    var parsed = window.WsMdParser.parse(rawText);
    var lines = parsed && parsed.lines ? parsed.lines : [];
    var seen = 0;
    for (var i = 0; i < lines.length; i++) {
      var toks = lines[i].tokens || [];
      for (var j = 0; j < toks.length; j++) {
        if (hasWord(toks[j].cls, "wsmd-task")) {
          if (seen === index) return toks[j];
          seen++;
        }
      }
    }
    return null;
  }
  function toggleTaskItem(rawText, index) {
    var tok = findTaskToken(rawText, index);
    if (!tok) return null;
    var pos = tok.start + 1;
    if (pos < 0 || pos >= rawText.length) return null;
    var ch = rawText.charAt(pos);
    var next = (ch === "x" || ch === "X") ? " " : "x";
    return rawText.slice(0, pos) + next + rawText.slice(pos + 1);
  }
  function isTaskCheckedAt(rawText, index) {
    var tok = findTaskToken(rawText, index);
    return !!(tok && hasWord(tok.cls, "wsmd-task-done"));
  }
  function normalizeTaskStates(rawText) {
    if (typeof rawText !== "string") return "";
    if (!window.WsMdParser || typeof window.WsMdParser.parse !== "function") return rawText;
    var parsed = window.WsMdParser.parse(rawText);
    var lines = parsed && parsed.lines ? parsed.lines : [];
    var chars = null;
    for (var i = 0; i < lines.length; i++) {
      var toks = lines[i].tokens || [];
      for (var j = 0; j < toks.length; j++) {
        if (hasWord(toks[j].cls, "wsmd-task")) {
          var pos = toks[j].start + 1;
          if (pos >= 0 && pos < rawText.length && rawText.charAt(pos) !== " ") {
            if (!chars) chars = rawText.split("");
            chars[pos] = " ";
          }
        }
      }
    }
    return chars ? chars.join("") : rawText;
  }
  function appendFormatted(doc, parent, str, cls) {
    if (!str) return;
    var node = doc.createTextNode(str);
    if (hasWord(cls, "wsmd-code")) {
      var code = doc.createElement("code");
      code.className = "memo-md-code";
      code.appendChild(node);
      node = code;
    }
    if (hasWord(cls, "wsmd-strike")) {
      var s = doc.createElement("s");
      s.appendChild(node);
      node = s;
    }
    if (hasWord(cls, "wsmd-em")) {
      var em = doc.createElement("em");
      em.appendChild(node);
      node = em;
    }
    if (hasWord(cls, "wsmd-strong")) {
      var strong = doc.createElement("strong");
      strong.appendChild(node);
      node = strong;
    }
    parent.appendChild(node);
  }
  function renderInlineTokens(doc, parent, text, tokens, startIdx, endIdx, inLink, trimLeadSpace) {
    var leading = !!trimLeadSpace;
    var i = startIdx;
    while (i < endIdx) {
      var tok = tokens[i];
      var cls = tok.cls || "";
      if (hasWord(cls, "wsmd-marker")) {
        if (hasWord(cls, "wsmd-table-pipe")) {
          parent.appendChild(doc.createTextNode(text.slice(tok.start, tok.end)));
          leading = false;
        }
        i++;
        continue;
      }
      if (hasWord(cls, "wsmd-link-url")) {
        i++;
        continue;
      }
      if (!inLink && hasWord(cls, "wsmd-link")) {
        var runEnd = i + 1;
        while (runEnd < endIdx && hasWord(tokens[runEnd].cls, "wsmd-link")) runEnd++;
        var after = runEnd < endIdx ? tokens[runEnd] : null;
        var afterIsMarker = !!(after && hasWord(after.cls, "wsmd-marker"));
        var afterText = afterIsMarker ? text.slice(after.start, after.end) : "";
        if (afterIsMarker && afterText.charAt(0) === "]") {
          var href = null;
          if (afterText.slice(0, 2) === "](" && runEnd + 1 < endIdx && hasWord(tokens[runEnd + 1].cls, "wsmd-link-url") && !hasWord(tokens[runEnd + 1].cls, "wsmd-link")) {
            href = safeHref(text.slice(tokens[runEnd + 1].start, tokens[runEnd + 1].end));
          }
          if (href) {
            var a = doc.createElement("a");
            a.className = "memo-md-link";
            a.href = href;
            a.target = "_blank";
            a.rel = "noopener noreferrer";
            renderInlineTokens(doc, a, text, tokens, i, runEnd, true, false);
            parent.appendChild(a);
          } else {
            renderInlineTokens(doc, parent, text, tokens, i, runEnd, true, false);
          }
          leading = false;
          i = runEnd;
          continue;
        }
        for (var k = i; k < runEnd; k++) {
          var atok = tokens[k];
          var acls = atok.cls || "";
          if (hasWord(acls, "wsmd-marker") || hasWord(acls, "wsmd-link-url")) continue;
          var astr = text.slice(atok.start, atok.end);
          var autoHref = hasWord(acls, "wsmd-autolink") ? safeHref(astr) : null;
          if (autoHref) {
            var aa = doc.createElement("a");
            aa.className = "memo-md-link";
            aa.href = autoHref;
            aa.target = "_blank";
            aa.rel = "noopener noreferrer";
            appendFormatted(doc, aa, astr, acls);
            parent.appendChild(aa);
          } else {
            appendFormatted(doc, parent, astr, acls);
          }
          leading = false;
        }
        i = runEnd;
        continue;
      }
      var str = text.slice(tok.start, tok.end);
      if (leading) {
        str = str.replace(/^[ \t]+/, "");
        if (!str) { i++; continue; }
        leading = false;
      }
      appendFormatted(doc, parent, str, cls);
      i++;
    }
  }
  var KEYS_FULL = "<span><kbd>Ctrl</kbd>+<kbd>Enter</kbd> save</span><span><kbd>Enter</kbd> newline</span><span><kbd>Esc</kbd> cancel</span>";
  var KEYS_SHORT = "<span><kbd>Ctrl↵</kbd> save</span><span><kbd>↵</kbd> newline</span><span><kbd>Esc</kbd> cancel</span>";
  window.WsMemo = { layout: layout, toggleTaskItem: toggleTaskItem, mount: function (doc, rail, panel, close) {
    var input = doc.getElementById("memo-input"), list = doc.getElementById("memo-list");
    var title = doc.getElementById("memo-workspace"), status = doc.getElementById("memo-status");
    var counter = doc.getElementById("memo-n");
    var undo = doc.getElementById("memo-undo"), session = "", items = [];
    var shown = false, writable = false, busy = false, loaded = false, generation = 0, syncGen = 0, deleted = null, timer = 0, wide = false;
    // deferredMemos holds the latest SSE payload while an inline edit textarea
    // is open, so live updates never discard active typing.
    var deferredMemos = null;
    // toggling maps memo id -> { text, gen } for in-flight task checkbox writes.
    var toggling = {};
    // renderedTexts maps memo id -> text currently represented by its DOM card,
    // so retained checkboxes detect structural drift from deferred SSE updates.
    var renderedTexts = {};
    // slots: memo id -> column from the last placement; placed: the list width
    // it was made for; stale: the width changed while an edit was open.
    var slots = {}, placed = -1, stale = false;
    if (title) { title.textContent = ""; title.title = ""; }
    var narrow = window.matchMedia ? window.matchMedia("(max-width: 699.98px)") : null;
    function columns() { return (narrow && narrow.matches) || list.clientWidth < 390 ? 1 : 2; }
    function isToggling(id) { return Object.prototype.hasOwnProperty.call(toggling, id); }
    function latestMemo(id) {
      var listSrc = deferredMemos !== null ? deferredMemos : items;
      for (var i = 0; i < listSrc.length; i++) {
        if (listSrc[i].id === id) return listSrc[i];
      }
      return null;
    }
    function displayText(m) { return isToggling(m.id) ? toggling[m.id].text : m.text; }
    function sameIds(a, b) {
      if (!a || !b || a.length !== b.length) return false;
      for (var i = 0; i < a.length; i++) if (a[i].id !== b[i].id) return false;
      return true;
    }
    function mergeRow(arr, id, updated) {
      if (!Array.isArray(arr)) return arr;
      var out = [];
      for (var i = 0; i < arr.length; i++) {
        if (arr[i].id === id) {
          if (updated) out.push(updated);
        } else {
          out.push(arr[i]);
        }
      }
      return out;
    }
    function findMemoRow(id) {
      var rows = list.querySelectorAll(".memo-note");
      for (var i = 0; i < rows.length; i++) {
        if (rows[i].getAttribute("data-memo-id") === id) return rows[i];
      }
      return null;
    }
    function findTaskCheckbox(row, taskIdx) {
      if (!row) return null;
      var inputs = row.querySelectorAll(".memo-task-input");
      var target = String(taskIdx);
      for (var i = 0; i < inputs.length; i++) {
        if (inputs[i].getAttribute("data-task-idx") === target) return inputs[i];
      }
      return null;
    }
    function setMemoControlsDisabled(row, disabled) {
      if (!row) return;
      var cbs = row.querySelectorAll(".memo-task-input");
      for (var i = 0; i < cbs.length; i++) cbs[i].disabled = !writable || !!disabled;
      var del = row.querySelector(".memo-delete");
      if (del) del.disabled = busy || !!disabled;
    }
    var pickers = [], topicGeneration = 0;
    function closePickers() {
      ++topicGeneration;
      pickers.forEach(function (picker) {
        if (!picker) return;
        if (typeof picker.closePopups === "function") picker.closePopups();
        else if (typeof picker.close === "function") picker.close();
      });
    }
    function activeSourceWindow(rid) {
      if (!rid) return null;
      try {
        var frame = doc.querySelector(".sframe.on");
        var sw = frame ? frame.contentWindow : window;
        if (!sw || sw.document.documentElement.getAttribute("data-rid") !== rid) return null;
        return sw;
      } catch (_) { return null; }
    }
    function topics(done) {
      var rid = session, gen = topicGeneration, sw = activeSourceWindow(rid);
      if (!sw || !sw.wsCapsuleTopics) { done([]); return; }
      try {
        sw.wsCapsuleTopics(function (rows) {
          if (gen === topicGeneration && session === rid) done(rows);
        });
      } catch (_) { done([]); }
    }
    function files(q, done) {
      var rid = session, gen = topicGeneration, sw = activeSourceWindow(rid);
      if (!sw || !sw.wsComposerFiles) { done([]); return; }
      try {
        sw.wsComposerFiles(q, function (rows) {
          if (gen === topicGeneration && session === rid) done(rows);
        });
      } catch (_) { done([]); }
    }
    function commands(q, done) {
      var rid = session, gen = topicGeneration, sw = activeSourceWindow(rid);
      if (!sw || !sw.wsComposerCommands) { done([]); return; }
      try {
        sw.wsComposerCommands(q, function (rows) {
          if (gen === topicGeneration && session === rid) done(rows);
        });
      } catch (_) { done([]); }
    }
    function attach(area, cfg) {
      if (window.WsInput) {
        var inst = window.WsInput.attach(area, {
          keymap: "mod-send",
          voice: true,
          features: {
            markdown: true,
            capsules: true,
            mentions: true,
            topics: true,
            slash: true,
            imagePaste: false,
            longPaste: false,
            listContinuation: true,
            bangMode: false,
            autoGrow: true
          },
          providers: { topics: topics, files: files, commands: commands },
          preformattedCommands: true,
          onChange: function (val) { fits(val); },
          onSubmit: cfg && cfg.onSubmit,
          onCancel: cfg && cfg.onCancel
        });
        pickers.push(inst);
        return inst;
      }
      if (!window.WsCapsules) return null;
      window.WsCapsules.attach(area);
      pickers.push(window.WsCapsules.topicPicker(area, topics));
      return null;
    }
    function say(text) { status.textContent = text; }
    // The server refuses trimmed text over 8000 UTF-8 bytes (a lone surrogate
    // is stored as U+FFFD, 3 bytes); maxLength counts UTF-16 units and cannot.
    function byteLength(text) {
      var n = 0;
      for (var i = 0; i < text.length; i++) {
        var c = text.charCodeAt(i);
        if (c < 0x80) n += 1;
        else if (c < 0x800) n += 2;
        else if (c >= 0xd800 && c < 0xdc00 && i + 1 < text.length && (text.charCodeAt(i + 1) & 0xfc00) === 0xdc00) { n += 4; i++; }
        else n += 3;
      }
      return n;
    }
    var overMsg = "";
    function fits(text) {
      var n = byteLength(text.trim());
      if (n <= 8000) {
        if (overMsg && status.textContent === overMsg) say("");
        overMsg = ""; return true;
      }
      overMsg = wsT("js.memo.toolong", n, 8000); say(overMsg); return false;
    }
    function isEditing() {
      return !!(list && list.querySelector("textarea"));
    }
    function finishCancelledEdit() {
      fits(input.value);
      if (deferredMemos !== null) {
        var keep = sameIds(items, deferredMemos);
        items = deferredMemos;
        deferredMemos = null;
        render(keep);
        return;
      }
      render(true);
    }
    function setExpanded(on) {
      var val = String(!!on);
      if (doc.querySelectorAll) {
        Array.prototype.forEach.call(doc.querySelectorAll(".memo-count"), function (el) {
          el.setAttribute("aria-expanded", val);
        });
      } else if (doc.getElementById) {
        var btn = doc.getElementById("memo-trigger");
        if (btn) btn.setAttribute("aria-expanded", val);
      }
    }
    function badge(overrideCount) {
      var val = typeof overrideCount === "number" ? overrideCount : (loaded ? items.length : null);
      if (val === null) return;
      var text = String(val);
      if (doc.querySelectorAll) {
        Array.prototype.forEach.call(doc.querySelectorAll("[data-memo-count]"), function (el) {
          el.textContent = text;
        });
      } else if (rail && rail.querySelectorAll) {
        Array.prototype.forEach.call(rail.querySelectorAll(".memo-count span"), function (el) {
          el.textContent = text;
        });
      }
      if (counter) counter.textContent = text;
    }
    function textLinks(box, text) {
      var re = /https?:\/\/[^\s<>]+/g, from = 0, match;
      while ((match = re.exec(text))) {
        box.appendChild(doc.createTextNode(text.slice(from, match.index)));
        var a = doc.createElement("a"); a.textContent = match[0]; a.href = match[0];
        a.target = "_blank"; a.rel = "noopener noreferrer"; box.appendChild(a);
        from = re.lastIndex;
      }
      box.appendChild(doc.createTextNode(text.slice(from)));
    }
    function applyQuote(el, qDepth) {
      if (qDepth > 0) {
        el.className += " memo-md-quote";
        el.style.setProperty("--memo-qdepth", String(qDepth));
        el.setAttribute("data-qdepth", String(qDepth));
      }
    }
    function renderMarkdown(box, text, opts) {
      if (!window.WsMdParser || typeof window.WsMdParser.parse !== "function") {
        textLinks(box, text);
        return;
      }
      var parsed = window.WsMdParser.parse(text);
      var lines = parsed && parsed.lines ? parsed.lines : [];
      var taskIdx = 0;
      var li = 0;
      while (li < lines.length) {
        var line = lines[li];
        var kind = line.kind;
        if (kind === "setext-marker" || kind === "fence-open" || kind === "fence-close") {
          li++;
          continue;
        }
        if (kind === "fence-body" || kind === "indented-code") {
          var codeLines = [];
          while (li < lines.length && lines[li].kind === kind) {
            var rawLine = text.slice(lines[li].start, lines[li].end);
            codeLines.push(kind === "indented-code" ? stripIndentCols(rawLine, 4) : rawLine);
            li++;
          }
          var pre = doc.createElement("pre");
          pre.className = "memo-md-pre";
          var code = doc.createElement("code");
          code.appendChild(doc.createTextNode(codeLines.join("\n")));
          pre.appendChild(code);
          box.appendChild(pre);
          continue;
        }
        if (kind === "hr") {
          var hr = doc.createElement("div");
          hr.className = "memo-md-hr";
          hr.setAttribute("role", "separator");
          applyQuote(hr, line.qDepth);
          box.appendChild(hr);
          li++;
          continue;
        }
        if (kind === "blank") {
          var blank = doc.createElement("div");
          blank.className = "memo-md-line";
          box.appendChild(blank);
          li++;
          continue;
        }
        if (kind === "refdef" || kind === "table-delim") {
          var rawDiv = doc.createElement("div");
          rawDiv.className = "memo-md-line";
          rawDiv.appendChild(doc.createTextNode(text.slice(line.start, line.end)));
          box.appendChild(rawDiv);
          li++;
          continue;
        }
        if (kind === "atx-head" || kind === "setext-head") {
          var hm = /(?:^| )wsmd-h([1-6])(?:$| )/.exec(line.blockClass || "");
          var level = hm ? hm[1] : "1";
          var hd = doc.createElement("div");
          hd.className = "memo-md-line memo-md-h" + level;
          hd.setAttribute("role", "heading");
          hd.setAttribute("aria-level", level);
          applyQuote(hd, line.qDepth);
          var hStart = 0;
          if (kind === "atx-head") {
            for (var ht = 0; ht < line.tokens.length; ht++) {
              var hcls = line.tokens[ht].cls || "";
              if (hasWord(hcls, "wsmd-marker") && !hasWord(hcls, "wsmd-qbar")) {
                hStart = ht + 1;
                break;
              }
            }
          }
          renderInlineTokens(doc, hd, text, line.tokens, hStart, line.tokens.length, false, false);
          box.appendChild(hd);
          li++;
          continue;
        }
        if (kind === "list") {
          var taskTokIdx = -1;
          for (var tt = 0; tt < line.tokens.length; tt++) {
            if (hasWord(line.tokens[tt].cls, "wsmd-task")) { taskTokIdx = tt; break; }
          }
          if (taskTokIdx >= 0) {
            var myIdx = taskIdx++;
            var checked = hasWord(line.tokens[taskTokIdx].cls, "wsmd-task-done");
            var tItem = doc.createElement("div");
            tItem.className = "memo-md-line memo-md-li memo-task" + (checked ? " memo-task-done" : "");
            if (line.indent > 0) {
              tItem.style.setProperty("--memo-indent", String(line.indent));
              tItem.setAttribute("data-indent", String(line.indent));
            }
            applyQuote(tItem, line.qDepth);
            var lbl = doc.createElement("label");
            lbl.className = "memo-task-box";
            var cb = doc.createElement("input");
            cb.type = "checkbox";
            cb.setAttribute("type", "checkbox");
            cb.className = "memo-task-input";
            cb.setAttribute("data-task-idx", String(myIdx));
            cb.checked = checked;
            cb.disabled = !!(opts && opts.disabled);
            lbl.appendChild(cb);
            tItem.appendChild(lbl);
            var body = doc.createElement("span");
            body.className = "memo-task-body";
            renderInlineTokens(doc, body, text, line.tokens, taskTokIdx + 1, line.tokens.length, false, true);
            tItem.appendChild(body);
            cb.setAttribute("aria-label", body.textContent.trim() || "Task");
            if (opts && typeof opts.onTaskCheckbox === "function") {
              opts.onTaskCheckbox(cb, myIdx, tItem);
            }
            box.appendChild(tItem);
            li++;
            continue;
          }
          var lItem = doc.createElement("div");
          lItem.className = "memo-md-line memo-md-li";
          if (line.indent > 0) {
            lItem.style.setProperty("--memo-indent", String(line.indent));
            lItem.setAttribute("data-indent", String(line.indent));
          }
          applyQuote(lItem, line.qDepth);
          var markerIdx = -1;
          for (var mt = 0; mt < line.tokens.length; mt++) {
            if (hasWord(line.tokens[mt].cls, "wsmd-list-marker")) { markerIdx = mt; break; }
          }
          var bullet = doc.createElement("span");
          bullet.className = "memo-md-bullet";
          var markerText = markerIdx >= 0 ? text.slice(line.tokens[markerIdx].start, line.tokens[markerIdx].end) : "-";
          if (/^[-*+]$/.test(markerText)) {
            bullet.setAttribute("aria-hidden", "true");
            bullet.textContent = "•";
          } else {
            bullet.textContent = markerText;
          }
          lItem.appendChild(bullet);
          var liBody = doc.createElement("span");
          liBody.className = "memo-md-li-body";
          renderInlineTokens(doc, liBody, text, line.tokens, markerIdx >= 0 ? markerIdx + 1 : 0, line.tokens.length, false, true);
          lItem.appendChild(liBody);
          box.appendChild(lItem);
          li++;
          continue;
        }
        var p = doc.createElement("div");
        p.className = "memo-md-line";
        applyQuote(p, line.qDepth);
        renderInlineTokens(doc, p, text, line.tokens, 0, line.tokens.length, false, false);
        box.appendChild(p);
        li++;
      }
    }
    function toggleTask(id, taskIdx, next, cb, lineEl, row) {
      var gen = generation;
      var sentSyncGen = syncGen;
      var sentMemo = latestMemo(id);
      var sentText = sentMemo && sentMemo.text;
      var hadFocus = doc.activeElement === cb;
      toggling[id] = { text: next, gen: gen };
      var nowChecked = isTaskCheckedAt(next, taskIdx);
      cb.checked = nowChecked;
      setClass(lineEl, "memo-task-done", nowChecked);
      setMemoControlsDisabled(row, true);
      function settle() {
        if (!isEditing()) {
          var active = doc.activeElement;
          var shouldRestore = hadFocus && (!active || active === doc.body || active === cb);
          render(true);
          if (shouldRestore) {
            var curRow = findMemoRow(id);
            var curCb = findTaskCheckbox(curRow, taskIdx);
            if (curCb && !curCb.disabled) curCb.focus();
          }
          return;
        }
        var curRow = findMemoRow(id);
        if (!curRow) return;
        var src = latestMemo(id);
        if (src && !curRow.querySelector("textarea")) {
          var curText = displayText(src);
          var curTextEl = curRow.querySelector(".memo-text");
          if (curTextEl && normalizeTaskStates(renderedTexts[id]) !== normalizeTaskStates(curText)) {
            fillMemoText(curRow, curTextEl, id, curText);
          } else {
            renderedTexts[id] = curText;
            var curCb = findTaskCheckbox(curRow, taskIdx);
            if (curCb) {
              var settledChecked = isTaskCheckedAt(curText, taskIdx);
              curCb.checked = settledChecked;
              var curLine = curCb.closest ? curCb.closest(".memo-md-line") : null;
              if (curLine) setClass(curLine, "memo-task-done", settledChecked);
            }
          }
        }
        setMemoControlsDisabled(curRow, isToggling(id));
      }
      request("/rail/memos", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action: "edit", id: id, text: next })
      }).then(function (data) {
        if (gen !== generation) {
          if (toggling[id] && toggling[id].gen === gen) delete toggling[id];
          return;
        }
        delete toggling[id];
        // An unrelated snapshot may still contain the pre-write text. Merge
        // this row before enabling the next toggle, while preserving any
        // genuinely changed or removed row received during the request.
        var current = latestMemo(id);
        if (sentSyncGen === syncGen || (current && current.text === sentText)) {
          var memos = data && Array.isArray(data.memos) ? data.memos : [];
          var updated = null;
          for (var i = 0; i < memos.length; i++) {
            if (memos[i].id === id) { updated = memos[i]; break; }
          }
          items = mergeRow(items, id, updated);
          if (deferredMemos !== null) deferredMemos = mergeRow(deferredMemos, id, updated);
        }
        settle();
      }).catch(function (e) {
        if (gen !== generation) {
          if (toggling[id] && toggling[id].gen === gen) delete toggling[id];
          return;
        }
        delete toggling[id];
        say(e.message);
        settle();
      });
    }
    function fillMemoText(row, textEl, memoId, textStr) {
      textEl.textContent = "";
      renderedTexts[memoId] = textStr;
      renderMarkdown(textEl, textStr, {
        disabled: !writable || isToggling(memoId),
        onTaskCheckbox: function (cb, taskIdx, lineEl) {
          cb.addEventListener("change", function () {
            var curMemo = latestMemo(memoId);
            if (!writable || isToggling(memoId) || !curMemo) {
              cb.checked = hasWord(lineEl.className, "memo-task-done");
              return;
            }
            var curText = displayText(curMemo);
            if (normalizeTaskStates(renderedTexts[memoId]) !== normalizeTaskStates(curText)) {
              // Deferred SSE changed the task sequence while another memo's editor
              // stayed open: refresh only this card in place rather than toggling
              // an unseen task by stale index.
              fillMemoText(row, textEl, memoId, curText);
              return;
            }
            var next = toggleTaskItem(curText, taskIdx);
            if (next === null) {
              cb.checked = hasWord(lineEl.className, "memo-task-done");
              return;
            }
            toggleTask(memoId, taskIdx, next, cb, lineEl, row);
          });
        }
      });
    }
    // keep: hold each memo in its previous column (edit save, edit cancel,
    // toggle settle, and text-only SSE updates). Everything else re-places, as
    // does a keep render after a width change.
    function render(keep) {
      closePickers(); pickers = pickers.slice(0, 1);
      if (window.WsInput && window.WsInput.sweep) window.WsInput.sweep(list);
      list.textContent = "";
      renderedTexts = {};
      if (window.WsCapsules && window.WsCapsules.sweep) window.WsCapsules.sweep();
      input.hidden = !writable; input.disabled = busy;
      if (counter) counter.textContent = loaded ? String(items.length) : "";
      if (loaded && !items.length) {
        var empty = doc.createElement("p"); empty.className = "memo-empty"; empty.textContent = "No memos yet.";
        list.appendChild(empty);
      }
      var count = items.length ? columns() : 1, cols = [], rows = [];
      for (var c = 0; items.length && c < count; c++) {
        cols.push(list.appendChild(doc.createElement("div"))); cols[c].className = "memo-col";
      }
      items.forEach(function (m) {
        var row = doc.createElement("article"), text = doc.createElement("div");
        var rowToggling = isToggling(m.id);
        row.className = "memo-note"; row.setAttribute("data-memo-id", m.id);
        text.className = "memo-text";
        fillMemoText(row, text, m.id, displayText(m));
        row.appendChild(text);
        if (writable) {
          text.tabIndex = 0; text.setAttribute("tabindex", "0");
          text.setAttribute("aria-description", "Click or press Enter to edit");
          function edit() {
            var curMemo = latestMemo(m.id);
            if (busy || isToggling(m.id) || !curMemo || row.querySelector("textarea")) return;
            var area = doc.createElement("textarea"); area.value = curMemo.text; area.maxLength = 8000;
            area.setAttribute("aria-label", "Edit memo"); text.hidden = true; row.appendChild(area);
            var areaInst = attach(area, {
              onSubmit: function () {
                var val = areaInst ? areaInst.sendText() : area.value;
                if (val.trim()) change("edit", m.id, val);
              },
              onCancel: function (_inst, e) {
                if (e && e.stopPropagation) e.stopPropagation();
                finishCancelledEdit();
              }
            });
            var keys = doc.createElement("div"); keys.className = "memo-hint"; keys.setAttribute("aria-hidden", "true");
            keys.innerHTML = count > 1 ? KEYS_SHORT : KEYS_FULL;
            row.appendChild(keys); row.className = "memo-note memo-editing"; area.focus();
            if (!areaInst) {
              area.addEventListener("input", function () { fits(area.value); });
              area.addEventListener("keydown", function (e) {
                if (e.defaultPrevented || e.isComposing || e.keyCode === 229) return;
                if (e.key === "Escape") {
                  // The cancelled edit's over-limit refusal no longer applies; recheck the add draft instead.
                  e.preventDefault(); e.stopPropagation(); finishCancelledEdit();
                }
                if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !e.altKey) {
                  e.preventDefault();
                  if (area.value.trim()) change("edit", m.id, area.value);
                }
              });
            }
          }
          text.addEventListener("click", function (e) {
            if (e.target && e.target.closest && (e.target.closest("a") || e.target.closest(".memo-task-box") || e.target.closest("input"))) return;
            edit();
          });
          text.addEventListener("keydown", function (e) { if (e.key === "Enter" && e.target === text) { e.preventDefault(); edit(); } });
          var del = doc.createElement("button"); del.className = "memo-delete";
          del.textContent = "✕"; del.setAttribute("aria-label", "Delete memo"); del.disabled = busy || rowToggling;
          del.addEventListener("click", function () {
            if (isToggling(m.id)) return;
            var delText = (latestMemo(m.id) || m).text;
            change("delete", m.id, "").then(function (ok) {
              if (!ok) return;
              clearTimeout(timer); deleted = { text: delText }; undo.hidden = false;
              timer = setTimeout(function () { deleted = null; undo.hidden = true; }, 5000);
            });
          });
          row.appendChild(del);
        }
        cols[0].appendChild(row); rows.push(row);
      });
      // Every column has the same width, so heights measured in the first one
      // hold in any; one layout read, then the notes move to their columns.
      // Each note also costs the column's row gap, so a column of many short
      // notes is not mistaken for the shorter one.
      var gap = count > 1 && window.getComputedStyle ? parseFloat(window.getComputedStyle(cols[0]).rowGap) || 0 : 0;
      var ids = items.map(function (m) { return m.id; }), prior = keep && !stale ? slots : null, width = list.clientWidth;
      function place() {
        slots = layout(ids, count > 1 ? rows.map(function (row) { return row.offsetHeight + gap; }) : [], count, prior);
        rows.forEach(function (row, i) { cols[slots[items[i].id]].appendChild(row); });
      }
      place();
      // The one-column measuring stack can show a layout scrollbar the split
      // columns do not (or the reverse), so its heights were read at another
      // width; measure once more in place at the final width.
      if (count > 1 && list.clientWidth !== width) place();
      placed = list.clientWidth; stale = false;
      badge();
    }
    function refit() {
      if (!shown || !loaded || list.clientWidth === placed) return;
      if (list.querySelector("textarea")) stale = true; else render();
    }
    function request(url, options) {
      return window.fetch(url, options).then(function (r) {
        if (!r.ok) return r.text().then(function (text) { throw new Error(text || "Memo request failed"); });
        return r.json();
      });
    }
    function reload() {
      var gen = ++generation, itemGen = ++syncGen;
      loaded = false; writable = false; items = []; deferredMemos = null; toggling = {}; renderedTexts = {}; render(); say("Loading…");
      request("/rail/memos", { credentials: "same-origin" }).then(function (data) {
        if (gen !== generation || !shown) return;
        writable = data.writable;
        if (itemGen === syncGen) { loaded = true; items = data.memos; deferredMemos = null; render(); }
        else if (!isEditing()) render();
        say(writable ? "" : "Read-only on LAN");
        if (writable && !isEditing()) input.focus();
      }).catch(function (e) { if (gen === generation) say(e.message); });
    }
    function receive(data) {
      if (!data || !Array.isArray(data.memos)) return;
      ++syncGen;
      var next = data.memos;
      var nextCount = typeof data.count === "number" ? data.count : next.length;
      if (isEditing()) {
        deferredMemos = next;
        badge(nextCount);
        return;
      }
      var keep = sameIds(items, next);
      deferredMemos = null;
      items = next;
      loaded = true;
      if (shown) render(keep);
      else badge(nextCount);
    }
    function change(action, id, text) {
      if (busy || !writable) return Promise.resolve(false);
      if (action !== "delete" && !fits(text)) return Promise.resolve(false);
      var gen = generation;
      busy = true; input.disabled = true; say("");
      return request("/rail/memos", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action: action, id: id, text: text })
      }).then(function (data) {
        if (gen !== generation) return false;
        ++syncGen;
        items = data.memos;
        deferredMemos = null;
        if (action === "add") {
          if (input.wsInput) input.wsInput.setValue("");
          else input.value = "";
        }
        return true;
      }).catch(function (e) { if (gen === generation) say(e.message); return false; }).then(function (ok) {
        busy = false; input.disabled = false;
        if (ok) render(action === "edit");
        return ok;
      });
    }
    function sync(rid) {
      if (session !== rid) {
        closePickers();
        session = rid;
      }
      if (shown) badge();
    }
    function position() {
      var rect = rail ? rail.getBoundingClientRect() : { right: 0, width: 0, top: 12 };
      var left = wide ? (rect.width > 0 ? rect.right : 12) : (rect.width > 0 ? 12 + rect.width : 12);
      panel.style.setProperty("--memo-left", left + "px");
      panel.style.setProperty("--memo-top", (wide && rect.width > 0 ? Math.max(12, rect.top) : 12) + "px");
    }
    function open(on, isWide) {
      shown = on; wide = isWide; panel.setAttribute("aria-hidden", String(!on));
      setExpanded(on);
      if ("inert" in panel) panel.inert = !on;
      position();
      if (on) reload(); else { ++generation; deferredMemos = null; toggling = {}; renderedTexts = {}; closePickers(); input.blur(); }
    }
    var inputInst = attach(input, {
      onSubmit: function () {
        var val = inputInst ? inputInst.sendText() : input.value;
        if (val.trim()) change("add", "", val);
      }
    });
    if (!inputInst) {
      input.addEventListener("input", function () { fits(input.value); });
      input.addEventListener("keydown", function (e) {
        if (e.defaultPrevented || e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !e.altKey) {
          e.preventDefault(); if (input.value.trim()) change("add", "", input.value);
        }
      });
    }
    undo.querySelector("button").addEventListener("click", function () {
      if (!deleted) return;
      var text = deleted.text, draft = input.value;
      change("add", "", text).then(function (ok) { if (ok) { input.value = draft; deleted = null; undo.hidden = true; clearTimeout(timer); } });
    });
    doc.getElementById("memo-close").addEventListener("click", function () { close(false); });
    if (doc.addEventListener) {
      doc.addEventListener("ws-memos", function (e) { if (e && e.detail) receive(e.detail); });
    }
    rail.addEventListener("click", function (e) {
      var button = e.target.closest(".memo-count");
      if (button) { e.preventDefault(); e.stopPropagation(); close(!shown); }
    }, true);
    window.addEventListener("resize", function () { position(); refit(); });
    return { open: open, toggle: function () { close(!shown); }, sync: sync, receive: receive, remember: function () {
      try { window.sessionStorage.setItem("ws.memo.resume", shown ? "1" : ""); } catch (_) {}
    }, resume: function () {
      try { var on = window.sessionStorage.getItem("ws.memo.resume") === "1"; window.sessionStorage.removeItem("ws.memo.resume"); return on; } catch (_) { return false; }
    } };
  } };
})(window);
