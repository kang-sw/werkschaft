// Composer keyboard and board input handlers.
  // indentLines indents by two spaces: at the cursor, or every line a
  // multi-line selection touches (blank lines stay blank). out removes up to
  // two leading spaces from each line the cursor or selection touches
  // instead. The selection follows the lines it covered.
  function indentLines(out) {
    var change = listIndentEdit(ctext.value, ctext.selectionStart, ctext.selectionEnd, out, true);
    if (change.start !== change.end || change.insert) editText(change.start, change.end, change.insert);
    ctext.setSelectionRange(change.caret, change.selectionEnd);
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
  // Session chords. Mod+Shift+Enter sends and steers from anywhere in this
  // session's own surfaces, and Mod+Enter sends from a whiteboard field, so
  // neither first needs focus in the composer. The messenger, open modals,
  // the composer's own handler and IME composition keep their behavior.
  var chordModal = 'dialog[open], [aria-modal="true"], [role="alertdialog"], .gal-overlay';
  // Dialogs may stay mounted while hidden; only a shown one blocks the chord.
  // Shown means not [hidden] or aria-hidden, and not CSS-hidden (display or
  // visibility), as the native-browser relay judges it.
  function modalOpen() {
    return Array.prototype.some.call(doc.querySelectorAll(chordModal), function (m) {
      if (m.closest("[hidden], [aria-hidden='true']")) return false;
      var s = window.getComputedStyle(m);
      return s.display !== "none" && s.visibility !== "hidden";
    });
  }
  function chordScope(t) {
    if (!rid || !t) return false;
    if (t === doc.body || t === doc.documentElement) return true;
    return !!t.closest && !t.closest("#companion-messenger") && !!t.closest("#bcol, #convo, #composer, [data-wbmention-pop]");
  }
  function ownComposer(t) {
    return ctext.contains(t) || !!(ctext.wsc && ctext.wsc.editor && ctext.wsc.editor.contains(t));
  }
  function boardField(t) {
    var f = (window.WsCapsules && window.WsCapsules.fieldFor && window.WsCapsules.fieldFor(t)) || t;
    return !!f.matches && f.matches("textarea.note, .tnote[data-topic], .wbmention-note");
  }
  function sessionChord(e) {
    if (e.key !== "Enter" || e.defaultPrevented || e.isComposing || e.keyCode === 229 || mcomposing) return;
    if (!(e.ctrlKey || e.metaKey) || e.altKey) return;
    var t = e.target;
    if (!chordScope(t) || ownComposer(t) || modalOpen()) return;
    if (!e.shiftKey && !boardField(t)) return;
    e.preventDefault();
    if (e.repeat) return;
    commitOpenMention();
    if (!composerHasDraft()) return;
    if (e.shiftKey) sendAndSteerAll(); else sendMessage();
  }
  if (ctext) {
    var csend = $("csend");
    if (csend) csend.addEventListener("click", function () { sendMessage(); ctext.focus(); });
    var crevert = $("csend-revert");
    if (crevert) crevert.addEventListener("click", function () { if (typeof revertAutoMultiline === "function") revertAutoMultiline(); });
    ctext.addEventListener("input", function () { grow(); syncMarkers(); trackMentions(); paintMentions(); if (typeof syncAutoMultilineFromValue === "function") syncAutoMultilineFromValue(); });
    // Tab indents rather than leaving the composer; Escape, then Tab,
    // leaves it (the keyboard way out).
    var tabOut = false, allowLineBreak = false;
    ctext.addEventListener("blur", function () { tabOut = false; allowLineBreak = false; });
    // Guard against native contenteditable Enter inserting a stray newline
    // during CJK/Korean IME composition in single-line "enter" mode.
    ctext.addEventListener("beforeinput", function (e) {
      if (e.inputType !== "insertParagraph" && e.inputType !== "insertLineBreak") return;
      var effMode = typeof effectiveInputMode === "function" ? effectiveInputMode() : inputMode;
      if (effMode === "enter" && !allowLineBreak) e.preventDefault();
      allowLineBreak = false;
    });
    ctext.addEventListener("keydown", function (e) {
      if (e.key === "Enter" || e.code === "Enter" || e.code === "NumpadEnter") allowLineBreak = !!(e.shiftKey || e.altKey);
      else if (e.key !== "Shift" && e.key !== "Alt") allowLineBreak = false;
      // A key that confirms an IME composition (Korean, Japanese, Chinese)
      // must never send or indent: browsers report it as isComposing, and
      // Safari reports the first keydown after compositionend as keyCode 229.
      if (e.defaultPrevented || e.isComposing || e.keyCode === 229) return;
      // While the file popup shows, it takes Up/Down, Tab and Enter (which
      // pick, never send), and Escape (which closes it without arming
      // Tab-out).
      if ((mention && mention.key(e)) || (slash && slash.key(e)) || (typeof bangHistKey === "function" && bangHistKey(e))) { tabOut = false; return; }
      if (e.key === "Backspace" && cmdSel && !ctext.value) { e.preventDefault(); uncommand(); queueDraft(); return; }
      if (e.key === "Tab") {
        if (e.ctrlKey || e.metaKey || e.altKey) return;
        if (tabOut) { tabOut = false; return; }
        e.preventDefault();
        indentLines(e.shiftKey);
        return;
      }
      if (e.key === "Escape") {
        // In shell mode the first Esc removes the leading `!`; the next one
        // prepares Tab-out as before.
        if (bangMode() && !e.ctrlKey && !e.metaKey && !e.altKey) { e.preventDefault(); tabOut = false; bangLeave(); return; }
        tabOut = true; return;
      }
      if (e.key !== "Shift") tabOut = false;
      if (e.key !== "Enter") return;
      var mod = e.ctrlKey || e.metaKey;
      if (mod && e.shiftKey && !e.altKey) {
        e.preventDefault();
        allowLineBreak = false;
        if (!e.repeat) sendAndSteerAll();
        return;
      }
      var effMode = typeof effectiveInputMode === "function" ? effectiveInputMode() : inputMode;
      var isSend = effMode === "enter" ? !e.shiftKey && !e.altKey : mod;
      // Ignore auto-repeated Enter/send-chord keydowns (e.g. holding Enter right
      // after picking a command history entry) so only a fresh press submits.
      if (e.repeat && isSend) { e.preventDefault(); return; }
      if (isSend) { e.preventDefault(); sendMessage(); return; }
      if (inputMode === "enter" && !e.repeat && e.shiftKey && !mod && !e.altKey && typeof setAutoMultiline === "function") setAutoMultiline(true);
      if (bangMode()) return;
      e.preventDefault();
      var nv = ctext.value, na = ctext.selectionStart, nb = ctext.selectionEnd;
      var nls = na > 0 ? nv.lastIndexOf("\n", na - 1) + 1 : 0;
      var nle = nv.indexOf("\n", na);
      if (nle < 0) nle = nv.length;
      var nbefore = nv.slice(nls, na), nline = nv.slice(nls, nle);
      var nindent = /^[ \t]*/.exec(nbefore)[0], nrest = nbefore.slice(nindent.length);
      var nmarker = "", nnext = "", nm;
      if ((nm = /^([-*+]) \[[ xX]\] /.exec(nrest))) { nmarker = nm[0]; nnext = nm[1] + " [ ] "; }
      else if ((nm = /^([-*+]) /.exec(nrest))) { nmarker = nm[0]; nnext = nm[0]; }
      else if ((nm = /^(\d+)([.)]) /.exec(nrest))) { nmarker = nm[0]; nnext = (parseInt(nm[1], 10) + 1) + nm[2] + " "; }
      else if ((nm = /^(?:>[ \t]?)+/.exec(nrest))) { nmarker = nm[0]; nnext = nm[0]; }
      if (na === nb && nmarker && /^[ \t]*$/.test(nline.slice(nindent.length + nmarker.length))) {
        var exit = canonicalListEdit(nv, nls, nle, "", nls, nls);
        editText(exit.start, exit.end, exit.insert);
        ctext.setSelectionRange(exit.caret, exit.selectionEnd);
      } else {
        var insertion = "\n" + nindent + nnext;
        if (nmarker) {
          var change = canonicalListEdit(nv, na, nb, insertion, na + insertion.length, na + insertion.length);
          editText(change.start, change.end, change.insert);
          ctext.setSelectionRange(change.caret, change.selectionEnd);
        } else editText(na, nb, insertion);
      }
    });
    doc.addEventListener("keydown", sessionChord);
    // The form script's own listeners have rebuilt the reply line by the
    // time an event bubbles here.
    ["input", "change"].forEach(function (type) {
      doc.addEventListener(type, function (e) {
        if (!inBoard(e.target)) return;
        syncChips(e.target);
        syncMarkers();
        followImgs();
      });
    });
  }

