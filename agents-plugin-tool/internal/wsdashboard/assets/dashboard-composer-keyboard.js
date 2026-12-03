// Composer keyboard and board input handlers.
  // indentLines indents by two spaces: at the cursor, or every line a
  // multi-line selection touches (blank lines stay blank). out removes up to
  // two leading spaces from each line the cursor or selection touches
  // instead. The selection follows the lines it covered.
  function indentLines(out) {
    var v = ctext.value, a = ctext.selectionStart, b = ctext.selectionEnd;
    var multi = v.slice(a, b).indexOf("\n") >= 0;
    if (!out && !multi) {
      if (a === b) {
        var sls = a > 0 ? v.lastIndexOf("\n", a - 1) + 1 : 0;
        var sle = v.indexOf("\n", a);
        if (sle < 0) sle = v.length;
        var sline = v.slice(sls, sle);
        if (!/^[ \t]*\d+[.)] /.test(sline) && (/^[ \t]*(?:[-*+] |> )/.test(sline) || /^[ \t]*$/.test(v.slice(sls, a)))) {
          editText(sls, sls, "  ");
          ctext.setSelectionRange(a + 2, a + 2);
          return;
        }
      }
      if (a !== b || !/^[ \t]*\d+[.)] /.test(sline)) {
        editText(a, b, "  ");
        return;
      }
    }
    var last = b > a && v.charAt(b - 1) === "\n" ? b - 1 : b;
    var ls = a > 0 ? v.lastIndexOf("\n", a - 1) + 1 : 0, le = v.indexOf("\n", last);
    if (le < 0) le = v.length;
    var first = 0, total = 0;
    var prior = ls ? v.slice(0, ls - 1).split("\n") : [];
    var lines = v.slice(ls, le).split("\n").map(function (line, i) {
      var d = 0;
      if (out) { d = -/^ {0,2}/.exec(line)[0].length; line = line.slice(-d); }
      else if (line) { d = 2; line = "  " + line; }
      var ordered = /^([ \t]*)(\d+)([.)] )/.exec(line);
      if (d && ordered) {
        var number = String(orderedListNumber(prior, ordered[1].length));
        line = ordered[1] + number + line.slice(ordered[1].length + ordered[2].length);
        d += number.length - ordered[2].length;
      }
      prior.push(line);
      if (i === 0) first = d;
      total += d;
      return line;
    });
    if (lines.join("\n") === v.slice(ls, le)) return;
    editText(ls, le, lines.join("\n"));
    // A selection that starts at its line's start keeps starting there.
    var na = a === ls ? ls : Math.max(ls, a + first);
    ctext.setSelectionRange(na, a === b ? na : Math.max(na, b + total));
  }
  // Blank lines end the typing run; nested lines do not interrupt siblings.
  function orderedListNumber(lines, targetIndent) {
    for (var i = lines.length - 1; i >= 0; i--) {
      var line = lines[i];
      if (!line.trim() || /^[ \t]*(?:`{3,}|~{3,})/.test(line)) break;
      var indent = /^[ \t]*/.exec(line)[0].length;
      if (indent > targetIndent) continue;
      if (indent < targetIndent) break;
      var m = /^[ \t]*(\d+)[.)][ \t]+/.exec(line);
      return m ? parseInt(m[1], 10) + 1 : 1;
    }
    return 1;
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
      else if ((nm = /^(\d+)([.)]) /.exec(nrest))) { nmarker = nm[0]; nnext = orderedListNumber(nv.slice(0, na).split("\n"), nindent.length) + nm[2] + " "; }
      else if ((nm = /^(?:>[ \t]?)+/.exec(nrest))) { nmarker = nm[0]; nnext = nm[0]; }
      if (na === nb && nmarker && /^[ \t]*$/.test(nline.slice(nindent.length + nmarker.length))) {
        editText(nls, nle, "");
      } else {
        editText(na, nb, "\n" + nindent + nnext);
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

