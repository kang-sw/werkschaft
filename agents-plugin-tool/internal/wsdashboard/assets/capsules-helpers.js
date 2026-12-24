/* Pure and top-level helpers for atomic client-local capsules. */
(function () {
  "use strict";
  var kinds = { skill: true, topic: true, answer: true, "topic-note": true, mention: true, ticket: true, pick: true, console: true, capture: true, panel: true, selection: true, mailbox: true, handoff: true };
  function wbTopicTarget(name) {
    if (typeof name !== "string" || !name) return "";
    var bytes;
    if (typeof TextEncoder !== "undefined") {
      bytes = new TextEncoder().encode(name);
    } else {
      var encoded = unescape(encodeURIComponent(name));
      bytes = [];
      for (var i = 0; i < encoded.length; i++) bytes.push(encoded.charCodeAt(i));
    }
    var hex = "";
    for (var j = 0; j < bytes.length; j++) hex += ("0" + bytes[j].toString(16)).slice(-2);
    return hex ? "topic-" + hex : "";
  }
  function validWbNavTarget(nav, topicID) {
    if (typeof nav !== "string" || !nav) return "";
    if (nav === topicID || /^(?:(?:item|check)-[1-9][0-9]{0,5}|[ep][1-9][0-9]*)$/.test(nav)) return nav;
    return "";
  }
  function capsuleNavTarget(kind, id, key, payload) {
    if (kind === "skill" || kind === "ticket" || kind === "mailbox" || kind === "topic") return null;
    var p = payload && typeof payload === "object" ? payload : null;
    if (!p) return null;
    var wbTopic = typeof p.wbTopic === "string" && /^topic-(?:[0-9a-f]{2})+$/.test(p.wbTopic) ? p.wbTopic : "";
    var wbNav = wbTopic ? validWbNavTarget(p.wbNav, wbTopic) : "";
    if (wbTopic) return { topic: wbTopic, nav: wbNav || wbTopic };
    if (kind === "answer") {
      var ans = p.answer && typeof p.answer === "object" ? p.answer : null;
      var rawTopic = (ans && typeof ans.topic === "string" && ans.topic) || (typeof p.topic === "string" ? p.topic : "");
      wbTopic = wbTopicTarget(rawTopic);
      var num = ans && ans.id ? parseInt(ans.id, 10) : (id ? parseInt(id, 10) : 0);
      return wbTopic && num > 0 ? { topic: wbTopic, nav: "item-" + num } : null;
    }
    if (kind === "topic-note") {
      wbTopic = wbTopicTarget((typeof p.topic === "string" && p.topic) || key || "");
      return wbTopic ? { topic: wbTopic, nav: wbTopic } : null;
    }
    if (kind === "mention" || kind === "selection" || kind === "panel") {
      var m = p.mention && typeof p.mention === "object" ? p.mention : null;
      if (!m && p.selection && Array.isArray(p.selection.mentions) && p.selection.mentions.length) {
        m = p.selection.mentions[0];
      }
      var mTopic = (m && typeof m.topic === "string" && m.topic) || (typeof p.topic === "string" ? p.topic : "");
      wbTopic = wbTopicTarget(mTopic);
      if (!wbTopic) return null;
      var itemId = m && m.id ? Number(m.id) : 0;
      var target = (typeof p.panel === "string" && validWbNavTarget(p.panel, wbTopic)) ||
        (typeof p.entry === "string" && validWbNavTarget(p.entry, wbTopic)) ||
        (m && typeof m.entry === "string" && validWbNavTarget(m.entry, wbTopic)) ||
        (itemId > 0 && itemId <= 999999 && Math.floor(itemId) === itemId ? "item-" + itemId : "") ||
        wbTopic;
      return { topic: wbTopic, nav: target };
    }
    if (kind === "pick" || kind === "console") {
      var src = kind === "pick" ? (p.pick || p) : (p.console || p);
      var t = (src && typeof src.topic === "string" && src.topic) || (typeof p.topic === "string" ? p.topic : "");
      wbTopic = wbTopicTarget(t);
      if (!wbTopic) return null;
      var srcItem = src && src.id ? Number(src.id) : 0;
      var cand = (src && (src.panel || src.entry)) || p.panel || p.entry ||
        (srcItem > 0 && srcItem <= 999999 && Math.floor(srcItem) === srcItem ? "item-" + srcItem : "");
      return { topic: wbTopic, nav: validWbNavTarget(String(cand || ""), wbTopic) || wbTopic };
    }
    return null;
  }
  function syncNavAttrs(chip, kind, id, key, payload) {
    if (!chip) return;
    var nav = capsuleNavTarget(kind, id, key, payload);
    if (nav && nav.topic && nav.nav) {
      chip.setAttribute("data-wb-topic", nav.topic);
      chip.setAttribute("data-wb-nav", nav.nav);
    } else if (typeof chip.removeAttribute === "function") {
      chip.removeAttribute("data-wb-topic");
      chip.removeAttribute("data-wb-nav");
    }
  }
  function isRawPasteChord(e) {
    return !!(e && (e.ctrlKey || e.metaKey) && e.shiftKey && !e.altKey && (e.key === "v" || e.key === "V" || e.code === "KeyV"));
  }
  function isRawPasteRelease(e) {
    return !!(e && (e.key === "v" || e.key === "V" || e.code === "KeyV" || e.key === "Shift" || e.key === "Control" || e.key === "Meta"));
  }
  function unescapeMailboxXml(s, allowQuot) {
    if (!s || s.indexOf("&") < 0) return s;
    return s.replace(allowQuot ? /&(amp|lt|gt|quot);/g : /&(amp|lt|gt);/g, function (m, name) {
      return name === "amp" ? "&" : name === "lt" ? "<" : name === "gt" ? ">" : '"';
    });
  }
  function skipTextref(s, start) {
    if (!s || s.slice(start, start + 14) !== '<textref id="#') return -1;
    var m = /^<textref id="#([1-9][0-9]*)" bytes="([0-9]+)">/.exec(s.slice(start));
    if (!m) return -1;
    var targetBytes = Number(m[2]);
    if (!Number.isFinite(targetBytes) || targetBytes < 0) return -1;
    var pos = start + m[0].length, bytes = 0;
    while (bytes < targetBytes && pos < s.length) {
      var code = s.charCodeAt(pos);
      if (code <= 0x7f) { bytes += 1; pos += 1; }
      else if (code <= 0x7ff) { bytes += 2; pos += 1; }
      else if (code >= 0xd800 && code <= 0xdbff && pos + 1 < s.length && s.charCodeAt(pos + 1) >= 0xdc00 && s.charCodeAt(pos + 1) <= 0xdfff) { bytes += 4; pos += 2; }
      else { bytes += 3; pos += 1; }
    }
    if (bytes !== targetBytes || s.slice(pos, pos + 10) !== "</textref>") return -1;
    return pos + 10;
  }
  function skipTextfile(s, start) {
    if (window.WsTextFile) return window.WsTextFile.skipTextFile(s, start);
    // Isolated legacy fixtures may omit the helpers; keep previews opaque.
    return s.slice(start, start + 10) === "<textfile " ? s.length : -1;
  }
  function skipBinFile(s, start) {
    var files = window.WsTextFile;
    return files && files.skipBinFile ? files.skipBinFile(s, start) : -1;
  }
  function skipAttachment(s, start) {
    if (s.startsWith("<file ", start)) return skipBinFile(s, start);
    if (s.startsWith("<textfile ", start)) return skipTextfile(s, start);
    if (s.startsWith("<textref ", start)) return skipTextref(s, start);
    return -1;
  }
  // Rejected attachment tags remain literal prose. Never renumber markers in
  // their metadata or previews. Preserve native replace offsets for ranges.
  function replaceAttachmentMarkers(text, re, replace) {
    var open = text.indexOf("<"), end = -1;
    if (open < 0) return text.replace(re, replace);
    return text.replace(re, function (mark) {
      var offset = arguments[arguments.length - 2];
      if (typeof offset !== "number") offset = arguments[arguments.length - 3]; // Named groups.
      while (open >= 0 && open < offset) {
        end = skipAttachment(text, open);
        open = text.indexOf("<", end > open ? end : open + 1);
      }
      return offset < end ? mark : replace.apply(null, arguments);
    });
  }
  function parseMailboxTag(s, start) {
    start = start || 0;
    if (!s || s.slice(start, start + 9) !== "<mailbox ") return null;
    var p = start + 9, seen = {}, tag = { id: "", dir: "", root: "", branch: "", harness: "", label: "" };
    while (p < s.length) {
      while (p < s.length && s.charAt(p) === " ") p++;
      if (p >= s.length) return null;
      if (s.slice(p, p + 2) === "/>") {
        if (!tag.id) return null;
        return { start: start, end: p + 2, raw: s.slice(start, p + 2), tag: tag };
      }
      if (s.charAt(p) === ">") {
        if (!tag.id) return null;
        var bodyStart = p + 1, closeAt = s.indexOf("</mailbox>", bodyStart);
        if (closeAt < 0) return null;
        var rawLabel = s.slice(bodyStart, closeAt);
        if (/[<>\r\n]/.test(rawLabel)) return null;
        tag.label = unescapeMailboxXml(rawLabel, false);
        var end = closeAt + 10;
        return { start: start, end: end, raw: s.slice(start, end), tag: tag };
      }
      var nm = /^[a-z][a-z0-9_-]*/.exec(s.slice(p));
      if (!nm) return null;
      var name = nm[0];
      p += name.length;
      if (seen[name] || s.slice(p, p + 2) !== '="') return null;
      seen[name] = true;
      p += 2;
      var valStart = p;
      while (p < s.length && s.charAt(p) !== '"') {
        var ch = s.charAt(p);
        if (ch === "<" || ch === ">" || ch === "\r" || ch === "\n") return null;
        p++;
      }
      if (p >= s.length || s.charAt(p) !== '"') return null;
      var val = unescapeMailboxXml(s.slice(valStart, p), true);
      p++;
      if (name === "id" || name === "dir" || name === "root" || name === "branch" || name === "harness") tag[name] = val;
      if (p < s.length && s.charAt(p) !== " " && s.charAt(p) !== ">" && s.slice(p, p + 2) !== "/>") return null;
    }
    return null;
  }
  function scanMailboxTags(s) {
    var out = [];
    if (!s || s.indexOf("<mailbox ") < 0) return out;
    for (var i = 0; i < s.length;) {
      if (s.charAt(i) === "<") {
        var end = skipAttachment(s, i);
        if (end > i) { i = end; continue; }
        if (s.slice(i, i + 9) === "<mailbox ") {
          var m = parseMailboxTag(s, i);
          if (m) { out.push(m); i = m.end; continue; }
        }
      }
      i++;
    }
    return out;
  }
  function normalizeMailboxDir(dir) {
    var s = String(dir || "").replace(/\\/g, "/");
    while (s.length > 1 && s.charAt(s.length - 1) === "/") {
      if (s.length === 3 && /^[A-Za-z]:\/$/.test(s)) break;
      s = s.slice(0, -1);
    }
    if (/^[A-Za-z]:/.test(s)) s = s.toLowerCase();
    return s;
  }
  function mailboxDirBase(dir) {
    var s = String(dir || "").replace(/\\/g, "/");
    while (s.length > 1 && s.charAt(s.length - 1) === "/") s = s.slice(0, -1);
    var idx = s.lastIndexOf("/");
    return idx >= 0 && idx + 1 < s.length ? s.slice(idx + 1) : s;
  }
  function shortMailboxId(id) {
    id = String(id || "");
    var hasPrefix = id.indexOf("id:") === 0;
    var rest = hasPrefix ? id.slice(3) : id;
    var runes = Array.from(rest);
    var short = runes.length > 6 ? runes.slice(0, 6).join("") : rest;
    return hasPrefix ? "id:" + short : short;
  }
  function formatMailboxLabel(tag, ctx) {
    ctx = ctx || {};
    var sameDir = !tag.dir || (!!ctx.dir && normalizeMailboxDir(tag.dir) === normalizeMailboxDir(ctx.dir));
    var sameBranch = (tag.branch || "") === (ctx.branch || "");
    var prefix = "";
    if (!sameDir) {
      var base = mailboxDirBase(tag.dir);
      prefix = tag.branch ? base + ":" + tag.branch : base;
    } else if (!sameBranch && tag.branch) {
      prefix = tag.branch;
    }
    if (prefix && tag.label) return prefix + " · " + tag.label;
    if (prefix) return prefix;
    if (tag.label) return tag.label;
    return shortMailboxId(tag.id);
  }
  function formatMailboxTooltip(tag) {
    var lines = ["id: " + (tag.id || "")];
    if (tag.dir) lines.push("dir: " + tag.dir);
    if (tag.root) lines.push("root: " + tag.root);
    if (tag.branch) lines.push("branch: " + tag.branch);
    if (tag.harness) lines.push("harness: " + tag.harness);
    return lines.join("\n");
  }
  function viewingContext(root) {
    root = root || (typeof document !== "undefined" ? document : null);
    var btn = root && root.querySelector ? root.querySelector("#r-head .snm[data-mailbox-open], .snm[data-mailbox-open]") : null;
    var open = btn && btn.getAttribute("data-mailbox-open");
    if (!open) return { dir: "", branch: "" };
    var parsed = parseMailboxTag(open + "/>", 0);
    return parsed ? { dir: parsed.tag.dir, branch: parsed.tag.branch } : { dir: "", branch: "" };
  }
  function token(value, caret, sigil) {
    if (!/^\s*$/.test(value.slice(caret))) return null;
    var before = value.slice(0, caret), re = new RegExp("(^|\\s)\\" + sigil + "([^\\s" + sigil + "]*)$"), m = re.exec(before);
    return m ? { start: m.index + m[1].length, end: caret, q: m[2] } : null;
  }
  // Stable subsequence ranking: exact, prefix, contiguous, then compact fuzzy matches.
  function rank(rows, query, label) {
    // Composed and decomposed Hangul (NFC/NFD) must match each other.
    var needle = query.normalize("NFC").toLocaleLowerCase();
    return rows.map(function (row, index) {
      var text = label(row).normalize("NFC").toLocaleLowerCase(), at = -1, first = -1, gaps = 0;
      for (var i = 0; i < needle.length; i++) {
        var next = text.indexOf(needle.charAt(i), at + 1);
        if (next < 0) return null;
        if (first < 0) first = next;
        if (at >= 0) gaps += next - at - 1;
        at = next;
      }
      var score = !needle ? 0 : text === needle ? -3000 : text.indexOf(needle) === 0 ? -2000 : text.indexOf(needle) >= 0 ? -1000 + text.indexOf(needle) : gaps * 10 + first;
      return { row: row, index: index, score: score };
    }).filter(Boolean).sort(function (a, b) { return a.score - b.score || a.index - b.index; }).map(function (r) { return r.row; });
  }
  function valid(text, ranges) {
    var end = 0;
    return (Array.isArray(ranges) ? ranges : []).filter(function (r) {
      if (!r || !Object.prototype.hasOwnProperty.call(kinds, r.kind) || typeof r.id !== "string" || !r.id || typeof r.label !== "string" ||
          !Number.isInteger(r.start) || !Number.isInteger(r.end) || r.start < end || r.end <= r.start || r.end > text.length ||
          text.slice(r.start, r.end) !== marker(r) ||
          (r.kind !== "skill" && r.kind !== "topic" && (typeof r.key !== "string" || !r.key || !r.payload || typeof r.payload !== "object" || typeof r.payload.anchor !== "string"))) return false;
      end = r.end; return true;
    }).map(function (r) {
      var copy = { start: r.start, end: r.end, kind: r.kind, id: r.id, label: r.label };
      if (r.kind !== "skill" && r.kind !== "topic") { copy.key = r.key; copy.payload = Object.assign({}, r.payload); }
      return copy;
    });
  }
  function windowCapture(r) { return r && r.kind === "capture" && r.payload && r.payload.capture && r.payload.capture.card === "window"; }
  function marker(r) { return r.kind === "skill" ? r.id : r.kind === "topic" ? "[" + r.id + "]" : r.payload && r.payload.anchor; }
  function shifted(was, text, ranges) {
    var a = 0, s = 0;
    while (a < was.length && a < text.length && was.charAt(a) === text.charAt(a)) a++;
    while (s < was.length - a && s < text.length - a && was.charAt(was.length - s - 1) === text.charAt(text.length - s - 1)) s++;
    return valid(text, ranges.map(function (r) {
      r = Object.assign({}, r);
      if (was.length - s <= r.start) { r.start += text.length - was.length; r.end += text.length - was.length; }
      else if (a < r.end) return null;
      return r;
    }));
  }
  function stripMarkers(text, ranges, lost) {
    ranges = valid(text, ranges);
    var cuts = [];
    replaceAttachmentMarkers(text, /\[Image #([1-9][0-9]{0,5})\] ?/g, function (mark, n, offset) {
      if (lost.indexOf(+n) >= 0) cuts.push([offset, offset + mark.length]);
      return mark;
    });
    cuts.reverse().forEach(function (cut) {
      ranges = ranges.filter(function (r) { return r.end <= cut[0] || r.start >= cut[1]; }).map(function (r) {
        r = Object.assign({}, r);
        if (r.start >= cut[1]) { r.start -= cut[1] - cut[0]; r.end -= cut[1] - cut[0]; }
        return r;
      });
      text = text.slice(0, cut[0]) + text.slice(cut[1]);
    });
    return { text: text, ranges: ranges };
  }
  function command(field) {
    var r = field && field.wsc && field.wsc.snapshot()[0];
    return r && r.kind === "skill" && r.start === 0 ? { name: r.id, end: r.end } : null;
  }
  function focused(field) {
    var doc = typeof document !== "undefined" ? document : null;
    return !!doc && (doc.activeElement === field || !!(field && field.wsc && doc.activeElement === field.wsc.editor));
  }
  function fieldFor(node) { return node && node.closest && node.closest(".wsc-editor") ? node.closest(".wsc-editor").wscField : node; }
  function editorCaretRect(editor) {
    var doc = (editor && editor.ownerDocument) || (typeof document !== "undefined" ? document : null);
    var sel = window.getSelection && window.getSelection();
    if (!sel || !sel.rangeCount) return null;
    var r = sel.getRangeAt(0);
    if (!editor.contains(r.endContainer)) return null;
    var cr = r.cloneRange ? r.cloneRange() : r;
    if (cr.collapse) cr.collapse(false);
    var rect = cr.getBoundingClientRect ? cr.getBoundingClientRect() : null;
    if (rect && rect.height > 0) return rect;
    if (cr.getClientRects) {
      var list = cr.getClientRects();
      if (list && list.length && list[0].height > 0) return list[0];
    }
    var node = cr.endContainer, off = cr.endOffset;
    if (node && node.nodeType === 3) {
      var txt = node.nodeValue || "";
      if (off < txt.length && doc && doc.createRange) {
        var probe = doc.createRange();
        probe.setStart(node, off); probe.setEnd(node, off + 1);
        var rects = probe.getClientRects ? probe.getClientRects() : null;
        rect = rects && rects.length ? rects[rects.length - 1] : probe.getBoundingClientRect();
        if (rect && rect.height > 0) return rect;
      }
      if (off > 0 && doc && doc.createRange) {
        var prev = doc.createRange();
        prev.setStart(node, off - 1); prev.setEnd(node, off);
        var prects = prev.getClientRects ? prev.getClientRects() : null;
        rect = prects && prects.length ? prects[prects.length - 1] : prev.getBoundingClientRect();
        if (rect && rect.height > 0) {
          return txt.charAt(off - 1) === "\n" ? { top: rect.bottom, bottom: rect.bottom + rect.height, height: rect.height } : rect;
        }
      }
    } else if (node && node.nodeType === 1) {
      if (node !== editor && node.getBoundingClientRect) {
        rect = node.getBoundingClientRect();
        if (rect && rect.height > 0) return rect;
      }
      var child = node.childNodes && (node.childNodes[off] || node.childNodes[off - 1]);
      if (child) {
        if (child.nodeType === 1 && child.getBoundingClientRect) {
          rect = child.getBoundingClientRect();
          if (rect && rect.height > 0) return rect;
        } else if (child.nodeType === 3 && child.nodeValue && doc && doc.createRange) {
          var cprobe = doc.createRange();
          var at = node.childNodes[off] ? 0 : Math.max(0, child.nodeValue.length - 1);
          cprobe.setStart(child, at); cprobe.setEnd(child, at + 1);
          rect = cprobe.getBoundingClientRect();
          if (rect && rect.height > 0) return rect;
        }
      }
    }
    return null;
  }
  window.__WsCapsulesHelpers = {
    kinds: kinds, wbTopicTarget: wbTopicTarget, validWbNavTarget: validWbNavTarget,
    capsuleNavTarget: capsuleNavTarget, syncNavAttrs: syncNavAttrs,
    isRawPasteChord: isRawPasteChord, isRawPasteRelease: isRawPasteRelease,
    unescapeMailboxXml: unescapeMailboxXml, skipTextref: skipTextref, skipTextfile: skipTextfile,
    skipBinFile: skipBinFile, skipAttachment: skipAttachment, replaceAttachmentMarkers: replaceAttachmentMarkers,
    parseMailboxTag: parseMailboxTag, scanMailboxTags: scanMailboxTags,
    normalizeMailboxDir: normalizeMailboxDir, mailboxDirBase: mailboxDirBase,
    shortMailboxId: shortMailboxId, formatMailboxLabel: formatMailboxLabel,
    formatMailboxTooltip: formatMailboxTooltip, viewingContext: viewingContext,
    token: token, rank: rank, valid: valid, windowCapture: windowCapture, marker: marker,
    shifted: shifted, stripMarkers: stripMarkers, command: command,
    focused: focused, fieldFor: fieldFor, editorCaretRect: editorCaretRect
  };
})();
