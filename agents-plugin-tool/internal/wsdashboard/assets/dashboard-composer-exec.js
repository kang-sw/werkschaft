// Composer `!` commands: a message whose very first character is `!` is
// posted to the session's composer-exec route (never to message), tracked
// headlessly until admitted into the exec HUD (or refused/unknown). The server
// owns the grammar; this file only sends the raw first-character candidate
// before any trim, mention or selection assembly. Nothing here falls back to
// sending the text as a prompt: a daemon that does not know the route refuses,
// and the draft stays.
  var cexecEnabled = !!(composer && composer.getAttribute("data-cexec") === "1" && rid && window.fetch);
  var CEXEC_POLL_MAX = 20, CEXEC_POLL_MS = 30000;
  var cexecSubs = Object.create(null), cexecPending = null, cexecBusy = false, cexecToken = "", cexecTrack = null, cexecAttemptKey = "ws.cexec.attempt." + rid, cexecGen = 0;
  // Private card timing exists only during synchronous dispatch. The public
  // admission event keeps its exact legacy detail shape.
  var cexecAdmissionStarts = new WeakMap();
  function cexecNewID() {
    var bytes = new Uint8Array(12);
    if (window.crypto && window.crypto.getRandomValues) window.crypto.getRandomValues(bytes);
    else for (var i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
    return "cx" + Array.prototype.map.call(bytes, function (b) { return (b < 16 ? "0" : "") + b.toString(16); }).join("");
  }
  // The attempt in flight (its submission id and raw text) is recorded before
  // the request goes out and cleared once the daemon's answer settles it. An
  // attempt that outlives a reload or a lost response is a retry: it asks the
  // daemon for that id's submission state and never starts the command again.
  function cexecSaveAttempt(a) {
    try {
      if (a) window.sessionStorage.setItem(cexecAttemptKey, JSON.stringify({ id: a.id, text: a.text, tag: a.tag || "" }));
      else window.sessionStorage.removeItem(cexecAttemptKey);
    } catch (e) {}
  }
  function cexecLoadAttempt() {
    try {
      var a = JSON.parse(window.sessionStorage.getItem(cexecAttemptKey) || "null");
      return a && typeof a.id === "string" && typeof a.text === "string" ? { id: a.id, text: a.text, tag: typeof a.tag === "string" ? a.tag : "" } : null;
    } catch (e) { return null; }
  }
  cexecPending = cexecEnabled ? cexecLoadAttempt() : null;
  // Headless submission tracking: polls GET /s/<rid>/composer-exec/<id> (bounded
  // by CEXEC_POLL_MAX polls and CEXEC_POLL_MS elapsed) until exec_id arrives,
  // or surfaces refused/unknown outcomes through noteWarn.
  function cexecHandleCard(sub, card) {
    if (!sub || sub.settled || (cexecSubs[sub.id] && cexecSubs[sub.id] !== sub)) return;
    if (!card) { cexecWatch(sub); return; }
    if (card.command) sub.command = card.command;
    if (card.unknown) {
      sub.settled = true;
      clearTimeout(sub.timer);
      if (cexecSubs[sub.id] === sub) delete cexecSubs[sub.id];
      if (typeof histSubTags !== "undefined") delete histSubTags[sub.id];
      noteWarn(wsT("js.cexec.unknown"));
      return;
    }
    if (card.phase === "refused") {
      sub.settled = true;
      clearTimeout(sub.timer);
      if (cexecSubs[sub.id] === sub) delete cexecSubs[sub.id];
      if (typeof histSubTags !== "undefined") delete histSubTags[sub.id];
      noteWarn(wsT("js.cexec.refused", card.error || ""));
      return;
    }
    if (typeof card.exec_id === "string" && card.exec_id) {
      sub.settled = true;
      clearTimeout(sub.timer);
      if (cexecSubs[sub.id] === sub) delete cexecSubs[sub.id];
      if (!sub.admitted) {
        sub.admitted = true;
        var admitted = new CustomEvent("ws:cexec-admitted", {
          detail: { submission_id: sub.id, command: sub.command, exec_id: card.exec_id, origin: sub.origin }
        });
        cexecAdmissionStarts.set(admitted, card.started_at);
        try { window.dispatchEvent(admitted); } catch (e) {}
        finally { cexecAdmissionStarts.delete(admitted); }
        if (typeof histSubTags !== "undefined" && !cexecSubs[sub.id]) delete histSubTags[sub.id];
        if (typeof execWake === "function") execWake();
        else if (typeof xhFetch === "function") xhFetch();
      }
      return;
    }
    if (card.phase !== "running" && card.phase !== "async") {
      sub.settled = true;
      clearTimeout(sub.timer);
      if (cexecSubs[sub.id] === sub) delete cexecSubs[sub.id];
      if (typeof histSubTags !== "undefined") delete histSubTags[sub.id];
      return;
    }
    cexecWatch(sub);
  }
  function cexecTrackSubmission(id, command, card, origin) {
    var sub = cexecSubs[id];
    if (!sub) {
      sub = cexecSubs[id] = { id: id, command: command, origin: origin || "cexec", polls: 0, timer: 0, startedAt: Date.now(), settled: false, admitted: false };
    } else {
      if (command) sub.command = command;
      if (origin) sub.origin = origin;
    }
    cexecHandleCard(sub, card);
    return sub;
  }
  function cexecWatch(sub) {
    clearTimeout(sub.timer);
    if (!sub || sub.settled) return;
    if (sub.polls >= CEXEC_POLL_MAX || (Date.now() - sub.startedAt) >= CEXEC_POLL_MS) {
      sub.settled = true;
      if (cexecSubs[sub.id] === sub) delete cexecSubs[sub.id];
      return;
    }
    sub.polls++;
    sub.timer = setTimeout(function () { cexecPoll(sub); }, Math.min(5000, 700 + sub.polls * 400));
  }
  function cexecPoll(sub) {
    if (!sub || sub.settled) return;
    fetch("/s/" + rid + "/composer-exec/" + encodeURIComponent(sub.id), { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (r.status === 404) { cexecHandleCard(sub, { id: sub.id, command: sub.command, phase: "done", unknown: true }); return null; }
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (card) {
      if (!card || sub.settled) return;
      cexecHandleCard(sub, card);
    }, function () {
      if (!sub.settled) cexecWatch(sub);
    });
  }
  // Prime the admission token (no command history is restored).
  function cexecPrime() {
    if (!cexecEnabled || cexecToken) return;
    if (!sessionAuxiliaryReady("composer-exec", cexecPrime, false)) return;
    cexecList(function () {});
  }
  // cexecList reads the daemon's private card list once and keeps its admission
  // token; done gets the list, or null when the read was denied or failed.
  function cexecList(done) {
    sessionAuxiliaryReady("composer-exec", cexecPrime, true);
    // A transport failure, and a body that fails to read or parse, both end as
    // null: done always runs (a waiting send clears its busy state and keeps
    // the draft), with this read's own cause (the HTTP status and the server's
    // short reason, or "network error") so the user is told why. A read a
    // session swap overtook (cexecGen) never calls done.
    var why = "", gen = cexecGen;
    fetch("/s/" + rid + "/composer-exec", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (r.ok) return r.json();
      return r.text().then(function (s) { return s; }, function () { return ""; }).then(function (s) {
        why = r.status + (s && s.trim() ? ": " + s.trim().slice(0, 120) : "");
        return null;
      });
    }, function () { why = wsT("js.cexec.neterr"); return null; }).catch(function () { why = why || wsT("js.cexec.badreply"); return null; }).then(function (list) {
      if (gen !== cexecGen) return;
      if (!list || !Array.isArray(list.cards)) { done(null, why || wsT("js.cexec.badreply")); return; }
      if (typeof list.token === "string" && list.token) cexecToken = list.token;
      done(list, "");
    });
  }
  // cexecUnreachable is the warning for a send the dashboard could not take,
  // with the recorded cause when one is known.
  function cexecUnreachable(why) {
    return why ? wsT("js.post.unreachable.why", why) : wsT("js.post.unreachable");
  }
  // cexecAttached reports whether the draft carries any composer state beyond
  // its plain text: images, binary files, answer chips, topic notes, board selections,
  // mentions, picks, console references, close requests, staged actions, a selected command, or
  // an inline capsule. A command takes none of it; a regular send does.
  function cexecAttached() {
    try {
      if (typeof imgs !== "undefined" && imgs.length) return true;
      if (binFiles.length) return true;
      if (typeof chipList === "function" && chipList().length) return true;
      if (typeof topicNotes === "function" && topicNotes().length) return true;
      if (typeof bmentions !== "undefined" && bmentions && bmentions.length) return true;
      if (typeof bselections !== "undefined" && bselections && bselections.length) return true;
      if (typeof wpicks !== "undefined" && wpicks && wpicks.length) return true;
      if (typeof wconsoles !== "undefined" && wconsoles && wconsoles.length) return true;
      if (typeof closeRequests !== "undefined" && closeRequests && closeRequests.length) return true;
      if (stagedActions.length) return true;
      if (typeof cmdSel !== "undefined" && cmdSel) return true;
      if (typeof inlineEditor === "function") {
        var edit = inlineEditor();
        if (edit && edit.ordered().length) return true;
      }
    } catch (e) { return true; }
    return false;
  }
  // The draft's edits while a command is pending are tracked, so an
  // acknowledgement can tell the draft it acknowledged from a newer one. Only
  // plain appends at the very end keep it "intact"; any other edit (a
  // replacement, a deletion, an insertion inside, whatever the text ends up as,
  // even the same text typed again) makes the draft a different revision.
  if (cexecEnabled && ctext) {
    var cexecSel = null;
    // The edit happens in the composer's editor (or the plain textarea); the
    // caret is read from the field before the browser applies it.
    doc.addEventListener("beforeinput", function (e) {
      var editor = ctext.wsc && ctext.wsc.editor;
      if (e.target !== ctext && (!editor || e.target !== editor)) return;
      cexecSel = cexecTrack ? [ctext.selectionStart, ctext.selectionEnd, ctext.value.length] : null;
    }, true);
    ctext.addEventListener("input", function () {
      var inputJank = window.WsJank, inputTok = inputJank ? inputJank.begin("input", { op: "div:oninput", target: ctext.wsc && ctext.wsc.editor || ctext }, true) : null;
      try {
        var t = cexecTrack;
        if (!t || !t.intact) return;
        var sel = cexecSel;
        cexecSel = null;
        var append = sel && sel[0] === sel[1] && sel[0] === sel[2] && sel[2] === t.cur.length && ctext.value.length >= t.cur.length && ctext.value.indexOf(t.cur) === 0;
        if (append) t.cur = ctext.value; else t.intact = false;
      } finally { if (inputTok) inputJank.end(inputTok); }
    });
  }
  // cexecAcknowledged clears the draft the daemon acknowledged and nothing
  // more: while the draft is still that revision (only appended to since) the
  // acknowledged text goes, with its mentions when nothing was appended and
  // what was appended stays; a draft replaced, edited elsewhere, or begun anew
  // meanwhile, whatever its text, is left whole.
  function cexecAcknowledged(text, track) {
    var now = ctext.value;
    if (!track || !track.intact || now.indexOf(text) !== 0) return;
    if (now === text) {
      ctext.value = ""; grow(); clearMentions();
      if (typeof resetAutoMultiline === "function") resetAutoMultiline();
    } else {
      ctext.value = now.slice(text.length); grow();
      if (typeof resetAutoMultiline === "function") resetAutoMultiline();
      if (typeof syncAutoMultilineFromValue === "function") syncAutoMultilineFromValue();
    }
    if (typeof bangHistClose === "function") bangHistClose(false);
    bangSync();
    saveDraft();
  }
  // cexecSend takes the composer's raw text when its very first character is
  // `!` and posts it. It returns true when it took the send (the caller does
  // nothing else), false for an ordinary message.
  function cexecSend() {
    if (!cexecEnabled || !ctext || typeof ctext.value !== "string" || ctext.value.charAt(0) !== "!") return false;
    if (cexecBusy) return true;
    if (cexecAttached()) { noteWarn(wsT("js.cexec.attachments")); return true; }
    var text = ctext.value;
    // The same text after an unresolved attempt is its retry (same id, asked
    // not to run); anything else is a fresh submission. The attempt is
    // recorded before the request goes out.
    var retry = !!(cexecPending && cexecPending.text === text);
    if (!retry) cexecPending = { id: cexecNewID(), text: text, tag: typeof bangHistTag === "function" ? bangHistTag() : "" };
    var attempt = cexecPending;
    if (typeof histSubTags !== "undefined") histSubTags[attempt.id] = attempt.tag || "";
    cexecSaveAttempt(attempt);
    cexecBusy = true;
    // The draft revision this send acknowledges; an answer a session swap
    // overtook (gen) settles nothing.
    var gen = cexecGen, track = cexecTrack = { text: text, cur: text, intact: true };
    function settled() { cexecPending = null; cexecSaveAttempt(null); if (cexecTrack === track) cexecTrack = null; }
    function post() {
      fetch("/s/" + rid + "/composer-exec", {
        method: "POST", credentials: "same-origin", cache: "no-store",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ submission_id: attempt.id, text: text, retry: retry, token: cexecToken })
      }).then(function (r) {
        // A body that cannot be read leaves the status as the answer.
        return r.text().then(function (s) { return { r: r, s: s }; }, function () { return { r: r, s: "" }; });
      }).then(function (x) {
        if (gen !== cexecGen) return;
        var r = x.r, s = x.s;
        cexecBusy = false;
        if (r.ok) {
          var card = {};
          try { card = JSON.parse(s); } catch (e) { card = {}; }
          if (card && typeof card.token === "string" && card.token) cexecToken = card.token;
          settled();
          if (card && card.unknown) {
            // The daemon cannot say what became of an earlier attempt, or cannot
            // tell this request from a delayed copy of one it forgot, and ran
            // nothing: the draft stays, and sending again is a deliberate new run.
            cexecTrackSubmission(attempt.id, text.slice(1), { id: attempt.id, command: text.slice(1), phase: "done", unknown: true }, "cexec");
            return;
          }
          // The draft goes only now that the daemon holds the submission, and
          // only the acknowledged revision of it.
          cexecAcknowledged(text, track);
          cexecTrackSubmission(attempt.id, text.slice(1), card && card.id === attempt.id ? card : null, "cexec");
          return;
        }
        // An old daemon (route unknown) or any definite refusal: nothing was
        // sent, as a prompt or otherwise, and the draft stays. A server error
        // leaves the attempt unresolved (its retry asks, never runs).
        if (r.status === 404 || r.status === 405) noteWarn(wsT("js.cexec.unsupported"));
        else noteWarn(wsT("js.send.fail", s.trim() || "HTTP " + r.status));
        if (r.status < 500) settled();
      }, function () {
        if (gen !== cexecGen) return;
        cexecBusy = false;
        // Outcome unknown: the draft and the recorded attempt stay, so sending
        // the same text again is a retry of the same submission.
        noteWarn(cexecUnreachable(wsT("js.cexec.neterr")));
      });
    }
    if (cexecToken || retry) post();
    else cexecList(function (list, why) {
      // No admission token yet (the page's first list read has not landed, or
      // was denied): a fresh submission needs one, so read it first.
      if (!list) {
        cexecBusy = false;
        settled();
        noteWarn(cexecUnreachable(why));
        return;
      }
      post();
    });
    return true;
  }
  // Shell mode is only a look over the shipped grammar: the draft's first
  // character is `!` (the same test cexecSend makes), shown by a data-bang flag
  // on the composer (terminal-tinted mono input, Run button) and an amber `!`
  // painted by the CSS highlight registry over the editor's own text, which
  // adds no markup and no layout work. The flag and the paint are written only
  // when the first character changes.
  var bangOn = false, bangDesc = null;
  function bangMode() {
    return !!(cexecEnabled && ctext && typeof ctext.value === "string" && ctext.value.charAt(0) === "!");
  }
  function bangPaint(on) {
    if (!(window.CSS && CSS.highlights && typeof window.Highlight === "function")) return;
    var node = null, editor = ctext.wsc && ctext.wsc.editor;
    if (on && editor) {
      node = editor.firstChild;
      while (node && node.nodeType === 1 && node.firstChild && !node.hasAttribute("data-wsc-kind")) node = node.firstChild;
      if (!node || node.nodeType !== 3 || node.nodeValue.charAt(0) !== "!") node = null;
    }
    if (!node) { CSS.highlights.delete("ws-bang"); return; }
    var r = doc.createRange();
    r.setStart(node, 0); r.setEnd(node, 1);
    CSS.highlights.set("ws-bang", new Highlight(r));
  }
  function bangSync() {
    if (!cexecEnabled || !ctext) return;
    var on = bangMode();
    if (on !== bangOn) {
      bangOn = on;
      composer.toggleAttribute("data-bang", on);
      var csendBtn = $("csend");
      if (on) {
        bangDesc = ctext.getAttribute("aria-description") || "";
        ctext.setAttribute("aria-description", wsT("js.cexec.bang.aria"));
        if (csendBtn) { csendBtn.title = wsT("js.cexec.bang.send"); csendBtn.setAttribute("aria-label", wsT("js.cexec.bang.send")); }
      } else {
        if (bangDesc !== null) ctext.setAttribute("aria-description", bangDesc);
        if (typeof syncSendButtonLabel === "function") syncSendButtonLabel();
        else if (csendBtn) { csendBtn.title = wsT("js.composer.send"); csendBtn.setAttribute("aria-label", wsT("js.composer.send")); }
      }
    }
    bangPaint(on);
    bangHistSyncInput();
  }
  // bangLeave is the first Esc: it removes the leading `!` through the editing
  // command (undo keeps it, an input event follows) and keeps the caret on the
  // same text.
  function bangLeave() {
    var caret = ctext.selectionEnd;
    editText(0, 1, "");
    var at = Math.max(0, caret - 1);
    ctext.setSelectionRange(at, at);
  }

  // --- per-worktree `!` command history -----------------------------------
  // Stored per worktree in localStorage keyed by rootTag parsed from ucmdRev.
  // Persistence happens only after an admitted cexec job's cwd in the owner
  // exec model (/exec/changes, or /exec/jobs on an older daemon)
  // hashes to its verified launch worktree rootTag, and exit codes are tracked
  // with a bounded poll independent of HUD chip dismissal or fading.
  var BANG_HIST_PREFIX = "ws.cexec.history.", BANG_HIST_MAX = 200, BANG_HIST_BYTES = 2048;
  var BANG_HIST_POLL_MAX = 20, BANG_HIST_POLL_MS = 30000, BANG_HIST_CLEAR_MS = 3000;
  var histPending = Object.create(null), histSubTags = Object.create(null), histJobsAbsent = false, histClock = 0;
  if (cexecPending && cexecPending.id) histSubTags[cexecPending.id] = cexecPending.tag || "";
  var histOpen = false, histManual = false, histSuppressAuto = false;
  var histSelIdx = -1, histMatches = [], histClearArmed = false, histClearTimer = 0;
  var histPop = null, histListEl = null, histCountEl = null, histEmptyEl = null, histEmptyHintEl = null, histHintsEl = null, histClearBtn = null;
  var histBadge = null, histRowMap = Object.create(null), histBoundTag = "";

  function bangHistNow() {
    var t = Date.now();
    histClock = t > histClock ? t : histClock + 1;
    return histClock;
  }
  function bangHistTag() {
    if (typeof ucmdRev !== "string" || !ucmdRev) return "";
    var parts = ucmdRev.split(".");
    if (parts.length < 3) return "";
    return parts.slice(2).join(".");
  }
  function bangUtf8Bytes(s) {
    if (window.TextEncoder) return new TextEncoder().encode(s).length;
    try { return unescape(encodeURIComponent(s)).length; } catch (e) { return s.length * 3; }
  }
  function bangCleanPath(p) {
    if (typeof p !== "string" || !p) return "";
    var vol = "", rest = p, isWin = false;
    var unc = /^(\\\\|\/\/)([^\\/]+)[\\/]([^\\/]+)([\s\S]*)$/.exec(p);
    if (unc) {
      isWin = true;
      vol = "\\\\" + unc[2] + "\\" + unc[3];
      rest = unc[4] || "\\";
    } else if (/^[A-Za-z]:/.test(p)) {
      isWin = true;
      vol = p.slice(0, 2);
      rest = p.slice(2);
    } else if (p.indexOf("\\") >= 0) {
      isWin = true;
    }
    var sep = isWin ? "\\" : "/";
    if (isWin) rest = rest.replace(/\//g, "\\");
    var rooted = rest.charAt(0) === sep;
    var raw = rest.split(sep), out = [];
    for (var i = 0; i < raw.length; i++) {
      var seg = raw[i];
      if (!seg || seg === ".") continue;
      if (seg === "..") {
        if (out.length && out[out.length - 1] !== "..") out.pop();
        else if (!rooted) out.push("..");
      } else out.push(seg);
    }
    if (!out.length) {
      if (rooted) return vol + sep;
      return vol ? vol + "." : ".";
    }
    return vol + (rooted ? sep : "") + out.join(sep);
  }
  function bangFnv1a32(s) {
    var bytes;
    if (window.TextEncoder) bytes = new TextEncoder().encode(s);
    else {
      var enc = unescape(encodeURIComponent(s));
      bytes = [];
      for (var i = 0; i < enc.length; i++) bytes.push(enc.charCodeAt(i));
    }
    var h = 0x811c9dc5;
    for (var j = 0; j < bytes.length; j++) {
      h ^= bytes[j];
      h = Math.imul(h, 0x01000193) >>> 0;
    }
    return (h >>> 0).toString(36);
  }
  function bangRootTag(cwd) {
    var c = bangCleanPath(cwd);
    return c ? bangFnv1a32(c) : "";
  }
  function histStorageKey(tag) { return BANG_HIST_PREFIX + tag; }
  function histNormalizeStore(raw) {
    var clearedAt = 0, deleted = Object.create(null), list = [];
    if (Array.isArray(raw)) {
      list = raw;
    } else if (raw && typeof raw === "object") {
      if (typeof raw.clearedAt === "number" && isFinite(raw.clearedAt)) clearedAt = raw.clearedAt;
      if (raw.deleted && typeof raw.deleted === "object") {
        Object.keys(raw.deleted).forEach(function (k) {
          var v = raw.deleted[k];
          if (typeof v === "number" && isFinite(v) && v > clearedAt) deleted[k] = v;
        });
      }
      if (Array.isArray(raw.rows)) list = raw.rows;
    }
    var seen = Object.create(null), rows = [];
    list.slice().sort(function (a, b) { return ((b && b.ts) || 0) - ((a && a.ts) || 0); }).forEach(function (r) {
      if (!r || typeof r.cmd !== "string" || !r.cmd || seen[r.cmd]) return;
      var ts = typeof r.ts === "number" && isFinite(r.ts) ? r.ts : 0;
      if (!ts) return;
      var rec = { cmd: r.cmd, ts: ts };
      if (typeof r.exit === "number" && isFinite(r.exit)) rec.exit = r.exit;
      if (typeof r.eid === "string" && r.eid) rec.eid = r.eid;
      if (bangUtf8Bytes(JSON.stringify(rec)) > BANG_HIST_BYTES) return;
      seen[r.cmd] = true;
      rows.push(rec);
    });
    return { v: 1, clearedAt: clearedAt, deleted: deleted, rows: rows.slice(0, BANG_HIST_MAX) };
  }
  function histReadStore(tag) {
    if (!tag) return { v: 1, clearedAt: 0, deleted: Object.create(null), rows: [] };
    try {
      var s = window.localStorage.getItem(histStorageKey(tag));
      if (!s) return { v: 1, clearedAt: 0, deleted: Object.create(null), rows: [] };
      return histNormalizeStore(JSON.parse(s));
    } catch (e) {
      return { v: 1, clearedAt: 0, deleted: Object.create(null), rows: [] };
    }
  }
  function histWriteStore(tag, store) {
    if (!tag) return false;
    var norm = histNormalizeStore(store);
    var keys = Object.keys(norm.deleted);
    if (keys.length > BANG_HIST_MAX) {
      keys.sort(function (a, b) { return norm.deleted[b] - norm.deleted[a]; }).slice(BANG_HIST_MAX).forEach(function (k) { delete norm.deleted[k]; });
    }
    try {
      window.localStorage.setItem(histStorageKey(tag), JSON.stringify(norm));
      return true;
    } catch (e) { return false; }
  }
  function bangHistRows(tag) {
    var t = tag || bangHistTag();
    return t ? histReadStore(t).rows : [];
  }
  function histEntryFits(rec) {
    return bangUtf8Bytes(JSON.stringify(rec)) <= BANG_HIST_BYTES;
  }
  function histRecordVerified(tag, entry, exitCode) {
    var store = histReadStore(tag);
    if ((store.clearedAt && entry.launchTs <= store.clearedAt) || (store.deleted[entry.cmd] && entry.launchTs <= store.deleted[entry.cmd])) {
      return false;
    }
    var idx = store.rows.findIndex(function (r) { return r.cmd === entry.cmd; });
    var cur = idx >= 0 ? store.rows[idx] : null;
    if (cur && cur.eid && cur.eid !== entry.exec_id && cur.ts > entry.launchTs) {
      return true;
    }
    if (!entry.recorded) {
      var rec = { cmd: entry.cmd, ts: entry.launchTs, eid: entry.exec_id };
      if (exitCode !== null) rec.exit = exitCode;
      if (!histEntryFits(rec)) {
        entry.recorded = true;
        return true;
      }
      if (idx >= 0) store.rows.splice(idx, 1);
      store.rows.unshift(rec);
      store.rows = store.rows.slice(0, BANG_HIST_MAX);
      histWriteStore(tag, store);
      entry.recorded = true;
      return true;
    }
    if (!cur || cur.eid !== entry.exec_id || cur.ts !== entry.launchTs) {
      return false;
    }
    if (exitCode === null || cur.exit === exitCode) return true;
    var updated = { cmd: cur.cmd, ts: cur.ts, eid: cur.eid, exit: exitCode };
    if (!histEntryFits(updated)) return true;
    store.rows[idx] = updated;
    histWriteStore(tag, store);
    return true;
  }
  function histCancelPending(tag, cmd) {
    Object.keys(histPending).forEach(function (eid) {
      var p = histPending[eid];
      var pTag = p.verifiedTag || p.launchTag;
      if (pTag !== tag) return;
      if (cmd !== undefined && p.cmd !== cmd) return;
      p.cancelled = true;
      clearTimeout(p.timer);
      delete histPending[eid];
    });
  }
  function histJobExit(j) {
    return j && j.state === "exited" && typeof j.exit_code === "number" && isFinite(j.exit_code) ? j.exit_code : null;
  }
  // bangHistOnModel settles the pending entries against the owner model: an
  // entry looks up its own job (never a pass over the list), verifies its cwd,
  // records it, and finishes once the job ended. An entry whose job has not
  // appeared is dropped at the poll limits.
  function bangHistOnModel() {
    var m = xoModel;
    if (!m) return;
    var dirty = false, now = Date.now();
    Object.keys(histPending).forEach(function (eid) {
      var entry = histPending[eid], j = entry.verifiedTag ? m.get(eid) : m.getAdmission(eid, entry.cmd, entry.jobStartedAt);
      if (!j) {
        if (entry.polls >= BANG_HIST_POLL_MAX || (now - entry.startedAt) >= BANG_HIST_POLL_MS) {
          clearTimeout(entry.timer);
          delete histPending[eid];
        }
        return;
      }
      if (!entry.verifiedTag) {
        var cwdTag = bangRootTag(j.cwd);
        if (!cwdTag) {
          if (j.state !== "running") {
            clearTimeout(entry.timer);
            delete histPending[eid];
          }
          return;
        }
        entry.verifiedTag = cwdTag;
      }
      var kept = histRecordVerified(entry.verifiedTag, entry, histJobExit(j));
      if (!kept) {
        entry.cancelled = true;
        clearTimeout(entry.timer);
        delete histPending[eid];
        return;
      }
      if (entry.verifiedTag === bangHistTag()) dirty = true;
      if (j.state !== "running") {
        entry.finished = true;
        clearTimeout(entry.timer);
        delete histPending[eid];
      }
    });
    if (dirty) {
      histSyncBadge();
      if (histOpen) histRender();
    }
  }
  function histSchedulePoll(entry) {
    if (!entry || histPending[entry.exec_id] !== entry || entry.finished || entry.cancelled) return;
    clearTimeout(entry.timer);
    if (entry.polls >= BANG_HIST_POLL_MAX || (Date.now() - entry.startedAt) >= BANG_HIST_POLL_MS) {
      delete histPending[entry.exec_id];
      return;
    }
    entry.polls++;
    entry.timer = setTimeout(function () {
      if (histPending[entry.exec_id] !== entry || entry.finished || entry.cancelled) return;
      entry.timer = 0;
      histFetchJobs(entry.exec_id);
    }, Math.min(5000, 700 + entry.polls * 400));
  }
  // histRetire: an entry that already matched its job is done when that job
  // leaves the list; were the ID reused by a newer job in the same delta, that
  // job is not this entry's to record. An entry that never matched keeps
  // waiting within its limits.
  function histRetire(ids) {
    ids.forEach(function (eid) {
      var p = histPending[eid];
      if (!p || !p.verifiedTag) return;
      p.finished = true;
      clearTimeout(p.timer);
      delete histPending[eid];
    });
  }
  function histHasPending() { for (var k in histPending) return true; return false; }
  function histDropPending() {
    Object.keys(histPending).forEach(function (eid) {
      histPending[eid].cancelled = true;
      clearTimeout(histPending[eid].timer);
      delete histPending[eid];
    });
  }
  // Each pending entry without a timer polls again, within its limits.
  function histReschedule() {
    Object.keys(histPending).forEach(function (eid) {
      var e = histPending[eid];
      if (!e.finished && !e.cancelled && !e.timer) histSchedulePoll(e);
    });
  }
  function histFetchJobs(triggerId) {
    if (!cexecEnabled || histJobsAbsent || !histHasPending()) return;
    // No model bundle (a checkout without the frontend build): nothing can be
    // verified, so nothing is recorded.
    if (!xoGet()) { histDropPending(); return; }
    xoRefresh("hist");
  }
