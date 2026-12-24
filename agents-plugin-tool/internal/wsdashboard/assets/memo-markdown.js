/* Markdown/task/inline helpers for Dashboard Memos (loaded before memo.js). */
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
  function textLinks(doc, box, text) {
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
  function renderMarkdown(doc, box, text, opts) {
    if (!window.WsMdParser || typeof window.WsMdParser.parse !== "function") {
      textLinks(doc, box, text);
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
  window.__WsMemoMarkdown = {
    layout: layout,
    hasWord: hasWord,
    setClass: setClass,
    stripIndentCols: stripIndentCols,
    findTaskToken: findTaskToken,
    toggleTaskItem: toggleTaskItem,
    isTaskCheckedAt: isTaskCheckedAt,
    normalizeTaskStates: normalizeTaskStates,
    appendFormatted: appendFormatted,
    renderInlineTokens: renderInlineTokens,
    textLinks: textLinks,
    applyQuote: applyQuote,
    renderMarkdown: renderMarkdown,
    KEYS_FULL: KEYS_FULL,
    KEYS_SHORT: KEYS_SHORT
  };
})(window);
