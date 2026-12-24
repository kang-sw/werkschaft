(function () {
  // Shared editing, list, command, voice, and clipboard helpers for window.WsInput.

  function wsT(key, vars) {
    return typeof window.wsT === "function" ? window.wsT(key, vars) : key;
  }

  // --- Shared editing helpers -----------------------------------------------
  function indentLines(field, out, editFn) {
    if (!field) return false;
    var change = listIndentEdit(field.value, field.selectionStart, field.selectionEnd, out, false);
    var apply = editFn || function (a, b, text) {
      field.setRangeText(text, a, b, "end");
      field.dispatchEvent(new Event("input", { bubbles: true }));
    };
    if (change.start !== change.end || change.insert) apply(change.start, change.end, change.insert);
    field.setSelectionRange(change.caret, change.selectionEnd);
    return true;
  }

  // Structural edits reindex only the surrounding contiguous list block.
  // Blank lines, fences and root prose separate runs; typing never calls this.
  function canonicalListEdit(value, start, end, insert, a, b, moved) {
    var next = value.slice(0, start) + insert + value.slice(end);
    function lineStart(at) { return at > 0 ? next.lastIndexOf("\n", at - 1) + 1 : 0; }
    function lineEnd(at) { var n = next.indexOf("\n", at); return n < 0 ? next.length : n; }
    function inBlock(line) {
      return !!line.trim() && !/^[ \t]*(?:`{3,}|~{3,})/.test(line) &&
        (/^[ \t]+/.test(line) || /^(?:\d+[.)]|[-*+])(?:[ \t]+|$)/.test(line));
    }
    // Fence state is document-scoped: a delimiter alone cannot identify code.
    // Inspect the original text so indenting a delimiter cannot expose its body.
    var fence = null, skip = false, pos = 0, touchedEnd = end > start ? end - 1 : end;
    while (pos <= touchedEnd && pos < value.length) {
      var stop = value.indexOf("\n", pos);
      if (stop < 0) stop = value.length;
      var sourceLine = value.slice(pos, stop);
      var delimiter = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(sourceLine);
      var opening = !fence && delimiter && (delimiter[1].charAt(0) !== "`" || delimiter[2].indexOf("`") < 0);
      if (stop >= start && (fence || opening)) skip = true;
      if (fence) {
        if (delimiter && delimiter[1].charAt(0) === fence.char && delimiter[1].length >= fence.length && /^[ \t]*$/.test(delimiter[2])) fence = null;
      } else if (opening) fence = { char: delimiter[1].charAt(0), length: delimiter[1].length };
      pos = stop + 1;
    }
    var lo = lineStart(start), hi = lineEnd(Math.max(start, start + insert.length - 1));
    // Expand only from non-blank seed lines, never through a new separator.
    while (!skip && inBlock(next.slice(lo, lineEnd(lo))) && lo > 0) {
      var prev = lineStart(lo - 1);
      if (!inBlock(next.slice(prev, lo - 1))) break;
      lo = prev;
    }
    while (!skip && inBlock(next.slice(lineStart(hi), hi)) && hi < next.length) {
      var following = lineEnd(hi + 1);
      if (!inBlock(next.slice(hi + 1, following))) break;
      hi = following;
    }
    var stack = [], changes = [], parts = [], offset = lo;
    next.slice(lo, hi).split("\n").forEach(function (line) {
      if (skip) return;
      var indent = /^[ \t]*/.exec(line)[0].length;
      var ol = /^([ \t]*)(\d+)([.)])([ \t]+|$)/.exec(line);
      var ul = /^[ \t]*[-*+](?:[ \t]+|$)/.test(line);
      if (!inBlock(line)) stack = [];
      // Continuation text leaves all active sibling counters intact.
      else if (ol || ul) {
        while (stack.length && stack[stack.length - 1].indent > indent) stack.pop();
        var top = stack[stack.length - 1];
        if (ul) {
          while (stack.length && stack[stack.length - 1].indent >= indent) stack.pop();
          stack.push({ indent: indent, kind: "ul" });
        } else {
          var number;
          if (top && top.indent === indent && top.kind === "ol") number = ++top.count;
          else {
            if (top && top.indent === indent) stack.pop();
            number = stack.length || (moved && moved[offset]) ? 1 : parseInt(ol[2], 10);
            stack.push({ indent: indent, kind: "ol", count: number });
          }
          var digits = String(number);
          if (digits !== ol[2]) changes.push({ start: offset + indent, end: offset + indent + ol[2].length, text: digits });
        }
      }
      offset += line.length + 1;
    });
    function map(at) {
      var delta = 0;
      for (var i = 0; i < changes.length; i++) {
        var c = changes[i];
        if (at <= c.start) break;
        if (at < c.end) return c.start + delta + Math.min(at - c.start, c.text.length);
        delta += c.text.length - (c.end - c.start);
      }
      return at + delta;
    }
    var caret = map(a), selectionEnd = map(b), cursor = 0;
    changes.forEach(function (c) { parts.push(next.slice(cursor, c.start), c.text); cursor = c.end; });
    parts.push(next.slice(cursor));
    next = parts.join("");
    // The suffix outside the block is identical; bound diff work to the block.
    var first = lo, oldEnd = hi - insert.length + end - start, newEnd = hi;
    changes.forEach(function (c) { newEnd += c.text.length - (c.end - c.start); });
    while (first < oldEnd && first < newEnd && value.charAt(first) === next.charAt(first)) first++;
    while (oldEnd > first && newEnd > first && value.charAt(oldEnd - 1) === next.charAt(newEnd - 1)) { oldEnd--; newEnd--; }
    return { start: first, end: oldEnd, insert: next.slice(first, newEnd), caret: caret, selectionEnd: selectionEnd };
  }

  function listIndentEdit(value, a, b, out, smart) {
    var ls = a > 0 ? value.lastIndexOf("\n", a - 1) + 1 : 0;
    var last = b > a && value.charAt(b - 1) === "\n" ? b - 1 : b;
    var le = value.indexOf("\n", last);
    if (le < 0) le = value.length;
    var multi = value.slice(a, b).indexOf("\n") >= 0;
    var line = value.slice(ls, le);
    var ordered = /^[ \t]*\d+[.)](?:[ \t]+|$)/.test(line);
    var inline = smart ? a !== b || (!ordered && !/^[ \t]*(?:[-*+] |> )/.test(line) && !/^[ \t]*$/.test(value.slice(ls, a))) : a === b && !ordered;
    if (!out && !multi && inline) {
      return { start: a, end: b, insert: "  ", caret: a + 2, selectionEnd: a + 2 };
    }
    var moved = {}, first = 0, total = 0, offset = ls;
    var lines = line.split("\n").map(function (text, i) {
      var drop = out ? (smart ? /^ {0,2}/ : /^(?: {1,2}|\t)?/).exec(text)[0].length : 0;
      var delta = out ? -drop : (!smart || text ? 2 : 0);
      var result = out ? text.slice(drop) : delta ? "  " + text : text;
      if (delta) moved[offset] = true;
      if (i === 0) first = delta;
      total += delta;
      offset += result.length + 1;
      return result;
    }).join("\n");
    var na = a === ls && a !== b ? ls : Math.max(ls, a + first);
    return canonicalListEdit(value, ls, le, lines, na, a === b ? na : Math.max(na, b + total), moved);
  }
  function listContinuation(value, caret) {
    var change = listContinuationDraft(value, caret);
    return change ? canonicalListEdit(value, change.start, change.end, change.insert, change.caret, change.caret) : null;
  }

  // listContinuation inspects the current line at caret and returns an edit
  // descriptor { start, end, insert, caret } to continue or exit a markdown
  // list or blockquote on Enter, or null when the line is not a list/quote.
  function listContinuationDraft(value, caret) {
    if (typeof value !== "string" || caret < 0 || caret > value.length) return null;
    var ls = value.lastIndexOf("\n", caret - 1) + 1;
    var le = value.indexOf("\n", caret);
    if (le < 0) le = value.length;
    var before = value.slice(ls, caret);
    var after = value.slice(caret, le);
    var m;

    // Task list: - [ ] / * [x] / + [X]
    m = /^([ \t]*)([-*+])([ \t]+)\[[ xX]\]([ \t]+)(.*)$/.exec(before);
    if (m) {
      if (!m[5].trim() && !after.trim()) return { start: ls, end: le, insert: "", caret: ls };
      var tIns = "\n" + m[1] + m[2] + m[3] + "[ ]" + m[4];
      return { start: caret, end: caret, insert: tIns, caret: caret + tIns.length };
    }
    // Unordered list: -, *, +
    m = /^([ \t]*)([-*+])([ \t]+)(.*)$/.exec(before);
    if (m) {
      if (!m[4].trim() && !after.trim()) return { start: ls, end: le, insert: "", caret: ls };
      var uIns = "\n" + m[1] + m[2] + m[3];
      return { start: caret, end: caret, insert: uIns, caret: caret + uIns.length };
    }
    // Ordered list: 1. or 1)
    m = /^([ \t]*)(\d+)([.)])([ \t]+)(.*)$/.exec(before);
    if (m) {
      if (!m[5].trim() && !after.trim()) return { start: ls, end: le, insert: "", caret: ls };
      var nIns = "\n" + m[1] + (parseInt(m[2], 10) + 1) + m[3] + m[4];
      return { start: caret, end: caret, insert: nIns, caret: caret + nIns.length };
    }
    // Blockquote: > ...
    m = /^([ \t]*(?:>[ \t]?)+)(.*)$/.exec(before);
    if (m) {
      if (!m[2].trim() && !after.trim()) return { start: ls, end: le, insert: "", caret: ls };
      var qPrefix = m[1];
      if (!/[ \t]$/.test(qPrefix)) qPrefix += " ";
      var qIns = "\n" + qPrefix;
      return { start: caret, end: caret, insert: qIns, caret: caret + qIns.length };
    }
    return null;
  }

  // formatCommandRows filters and sorts slash commands matching q.
  function formatCommandRows(list, q) {
    var needle = String(q || "").toLowerCase();
    var hits = (list || []).filter(function (c) {
      return !needle || (c.name || "").toLowerCase().indexOf(needle) >= 0 || (c.description || "").toLowerCase().indexOf(needle) >= 0;
    });
    hits.sort(function (a, b) {
      var ga = a.group || "", gb = b.group || "";
      if (ga !== gb) return ga === "User" ? -1 : gb === "User" ? 1 : ga.localeCompare(gb);
      var pa = (a.name || "").toLowerCase().indexOf(needle) === 0 ? 0 : 1;
      var pb = (b.name || "").toLowerCase().indexOf(needle) === 0 ? 0 : 1;
      return pa - pb || (a.name || "").localeCompare(b.name || "");
    });
    return hits;
  }

  function renderCommandRow(li, it) {
    var ownerDoc = (li && li.ownerDocument) || (typeof document !== "undefined" ? document : null);
    var name = ownerDoc.createElement("span"), desc = ownerDoc.createElement("span");
    name.className = "wsm-name"; name.textContent = "/" + it.name;
    desc.className = "wsm-desc"; desc.textContent = it.description || "";
    li.appendChild(name); li.appendChild(desc);
    if (it.source) {
      var src = ownerDoc.createElement("span");
      src.className = "wsm-src"; src.textContent = it.source;
      li.appendChild(src);
    }
    li.title = "/" + it.name + (it.description ? " — " + it.description : "");
  }

  // defaultSlashToken matches a `/command` token at start of line or after
  // whitespace so paths like `foo/bar` never open the slash picker.
  function defaultSlashToken(v, caret) {
    var ls = v.lastIndexOf("\n", caret - 1) + 1;
    var le = v.indexOf("\n", caret);
    if (le < 0) le = v.length;
    var line = v.slice(ls, le), c = caret - ls;
    for (var i = line.lastIndexOf("/", c - 1); i >= 0; i = i > 0 ? line.lastIndexOf("/", i - 1) : -1) {
      if (i > 0 && !/\s/.test(line.charAt(i - 1))) continue;
      var body = line.slice(i + 1, c);
      if (/\s/.test(body)) return null;
      var tail = /^\S*/.exec(line.slice(c))[0];
      return { start: ls + i, end: ls + c + tail.length, q: body };
    }
    return null;
  }

  // --- WsInput core ---------------------------------------------------------
  var DEFAULTS = {
    markdown: true,
    capsules: true,
    mentions: true,
    topics: true,
    slash: true,
    imagePaste: false,
    longPaste: false,
    listContinuation: true,
    bangMode: false,
    autoGrow: true,
    voice: false
  };

  var instances = [];
  var voiceQueue = [];

  function attachVoice(api) {
    if (!api || !api.features || !api.features.voice) return;
    if (api.voice) return;
    if (window.WsVoiceInput && typeof window.WsVoiceInput.attachField === "function") {
      api.voice = window.WsVoiceInput.attachField(api.field, api.voiceOptions);
      // fires now, or from flushVoice() when voice-input.js loaded after the mount
      if (api.voice && typeof api.notifyVoiceReady === "function") api.notifyVoiceReady();
      return;
    }
    if (voiceQueue.indexOf(api) < 0) voiceQueue.push(api);
  }

  function flushVoice() {
    voiceQueue.slice().forEach(function (api) {
      var i = voiceQueue.indexOf(api);
      if (i >= 0) voiceQueue.splice(i, 1);
      if (api && !api.destroyed) attachVoice(api);
    });
  }

  function mergeFeatures(raw) {
    var out = {};
    Object.keys(DEFAULTS).forEach(function (k) {
      out[k] = raw && Object.prototype.hasOwnProperty.call(raw, k) ? !!raw[k] : DEFAULTS[k];
    });
    return out;
  }

  function clipboardImageFiles(dt) {
    var files = [];
    if (!dt) return files;
    if (dt.items) {
      for (var i = 0; i < dt.items.length; i++) {
        var it = dt.items[i];
        if (it.kind === "file" && /^image\//.test(it.type)) {
          var f = it.getAsFile && it.getAsFile();
          if (f) files.push(f);
        }
      }
    }
    if (!files.length && dt.files) {
      for (var j = 0; j < dt.files.length; j++) {
        if (/^image\//.test(dt.files[j].type)) files.push(dt.files[j]);
      }
    }
    return files;
  }

  window.__WsInputHelpers = {
    wsT: wsT,
    indentLines: indentLines,
    canonicalListEdit: canonicalListEdit,
    listIndentEdit: listIndentEdit,
    listContinuation: listContinuation,
    listContinuationDraft: listContinuationDraft,
    formatCommandRows: formatCommandRows,
    renderCommandRow: renderCommandRow,
    defaultSlashToken: defaultSlashToken,
    DEFAULTS: DEFAULTS,
    instances: instances,
    voiceQueue: voiceQueue,
    attachVoice: attachVoice,
    flushVoice: flushVoice,
    mergeFeatures: mergeFeatures,
    clipboardImageFiles: clipboardImageFiles
  };
})();
