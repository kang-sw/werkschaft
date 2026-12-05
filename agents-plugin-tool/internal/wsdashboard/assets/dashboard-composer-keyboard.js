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
  // The mention bundle loads WsInput before the composer fragments.
  var canonicalListEdit = window.WsInput.canonicalListEdit;
  var listIndentEdit = window.WsInput.listIndentEdit;
  // Session chords. Mod+Shift+Enter sends and steers from anywhere in this
  // session's own surfaces without requiring focus in the composer. The messenger, open modals,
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
    return !!t.closest && !t.closest("#companion-messenger") && !!t.closest("#bcol, #convo, #composer, .bpc-pop");
  }
  function ownComposer(t) {
    return ctext.contains(t) || !!(ctext.wsc && ctext.wsc.editor && ctext.wsc.editor.contains(t));
  }
  function sessionChord(e) {
    if (e.key !== "Enter" || e.defaultPrevented || e.isComposing || e.keyCode === 229 || mcomposing) return;
    if (!(e.ctrlKey || e.metaKey) || e.altKey) return;
    var t = e.target;
    if (!chordScope(t) || ownComposer(t) || modalOpen()) return;
    if (t.closest && t.closest(".bpc-pop")) return;
    if (!e.shiftKey) return;
    e.preventDefault();
    if (e.repeat) return;
    commitOpenMention();
    if (!composerHasDraft()) return;
    sendAndSteerAll();
  }
  // Pointer dual-action for the session composer Send button. Keyboard
  // activation remains the button's native click path; this helper only starts
  // when a primary pointer press finds the lead in a working phase.
  function attachComposerSendHold(button, opts) {
    opts = opts || {};
    var duration = Number(opts.duration) > 0 ? Number(opts.duration) : 750;
    var ownerDocument = opts.document || button.ownerDocument || (typeof document !== "undefined" ? document : null);
    var ownerWindow = opts.window || (ownerDocument && ownerDocument.defaultView) || (typeof window !== "undefined" ? window : null);
    var timer = null, hold = null, gesture = null, clickGuard = null, disabledObserver = null;
    function clearTimer() { if (timer !== null) { clearTimeout(timer); timer = null; } }
    function clearClickGuard() {
      if (!clickGuard) return;
      if (clickGuard.raf !== null && ownerWindow && typeof ownerWindow.cancelAnimationFrame === "function") ownerWindow.cancelAnimationFrame(clickGuard.raf);
      if (clickGuard.timeout !== null) clearTimeout(clickGuard.timeout);
      clickGuard = null;
    }
    function armClickGuard(pointerId) {
      clearClickGuard();
      var guard = { pointerId: pointerId, raf: null, timeout: null };
      var clear = function () { if (clickGuard === guard) clearClickGuard(); };
      clickGuard = guard;
      if (ownerWindow && typeof ownerWindow.requestAnimationFrame === "function") guard.raf = ownerWindow.requestAnimationFrame(clear);
      else guard.timeout = setTimeout(clear, 0);
    }
    function watchDisabled() {
      if (disabledObserver || typeof MutationObserver === "undefined") return;
      disabledObserver = new MutationObserver(function (records) {
        if (button.disabled || records.some(function (record) { return record.attributeName === "disabled"; })) cancel(true);
      });
      disabledObserver.observe(button, { attributes: true, attributeFilter: ["disabled"], attributeOldValue: true });
    }
    function disconnectDisabled() {
      if (!disabledObserver) return;
      disabledObserver.disconnect(); disabledObserver = null;
    }
    function resetVisuals() {
      clearTimer(); hold = null; disconnectDisabled();
      if (ownerDocument) ownerDocument.removeEventListener("pointermove", pointerMove);
      button.classList.remove("ws-csend-hold-active", "ws-csend-hold-armed");
      button.removeAttribute("data-ws-csend-hold");
    }
    function inside(event) {
      var rect = button.getBoundingClientRect();
      if (![event.clientX, event.clientY].every(function (n) { return typeof n === "number" && isFinite(n); })) return event.target === button || button.contains(event.target);
      return event.clientX >= rect.left && event.clientX <= rect.right && event.clientY >= rect.top && event.clientY <= rect.bottom;
    }
    function cancel(suppress) {
      if (suppress && gesture) gesture.cancelled = true;
      if (hold) resetVisuals();
    }
    function arm() {
      timer = null;
      if (!hold || button.disabled) { cancel(true); return; }
      hold.armed = true; button.classList.add("ws-csend-hold-armed"); button.setAttribute("data-ws-csend-hold", "armed");
    }
    function pointerDown(event) {
      if (event.button !== 0 || event.isPrimary === false || button.disabled || !opts.isBusy || !opts.isBusy()) return;
      clearClickGuard();
      gesture = { pointerId: event.pointerId, cancelled: false };
      hold = { pointerId: event.pointerId, armed: false };
      button.classList.add("ws-csend-hold-active"); button.setAttribute("data-ws-csend-hold", "progress");
      watchDisabled();
      if (ownerDocument) ownerDocument.addEventListener("pointermove", pointerMove);
      timer = setTimeout(arm, duration);
    }
    function pointerUp(event) {
      if (!gesture || (gesture.pointerId != null && event.pointerId != null && gesture.pointerId !== event.pointerId)) return;
      var activeHold = hold, armed = activeHold && activeHold.armed;
      var canSend = !!activeHold && !gesture.cancelled && inside(event) && !button.disabled;
      var pointerId = gesture.pointerId;
      resetVisuals(); armClickGuard(pointerId); gesture = null;
      if (!canSend) return;
      if (armed) opts.onSteer(); else opts.onFollowUp();
    }
    function pointerMove(event) {
      // Implicit touch/pen capture suppresses pointerleave while dragging.
      if (hold && event.pointerId === hold.pointerId && !inside(event)) cancel(true);
    }
    function pointerLeave() { cancel(true); }
    function pointerCancel(event) {
      if (!gesture || (gesture.pointerId != null && event.pointerId != null && gesture.pointerId !== event.pointerId)) return;
      cancel(true); gesture = null;
    }
    function blur() { cancel(true); }
    function click(event) {
      if (event.detail === 0 || event.pointerType === "" || !clickGuard) return;
      clearClickGuard(); event.preventDefault();
      if (event.stopImmediatePropagation) event.stopImmediatePropagation();
    }
    button.addEventListener("pointerdown", pointerDown);
    button.addEventListener("pointerleave", pointerLeave);
    button.addEventListener("click", click, true);
    if (ownerDocument) { ownerDocument.addEventListener("pointerup", pointerUp); ownerDocument.addEventListener("pointercancel", pointerCancel); }
    if (ownerWindow) ownerWindow.addEventListener("blur", blur);
    return function detach() {
      resetVisuals(); gesture = null; clearClickGuard(); button.removeEventListener("pointerdown", pointerDown); button.removeEventListener("pointerleave", pointerLeave); button.removeEventListener("click", click, true);
      if (ownerDocument) { ownerDocument.removeEventListener("pointerup", pointerUp); ownerDocument.removeEventListener("pointercancel", pointerCancel); }
      if (ownerWindow) ownerWindow.removeEventListener("blur", blur);
    };
  }

  if (ctext) {
    var csend = $("csend");
    if (csend) {
      attachComposerSendHold(csend, {
        isBusy: function () { return typeof leadWorking === "function" && leadWorking(); },
        onFollowUp: function () { sendMessage(); ctext.focus(); },
        onSteer: function () { sendAndSteerAll(); ctext.focus(); }
      });
      csend.addEventListener("click", function () { sendMessage(); ctext.focus(); });
    }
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

