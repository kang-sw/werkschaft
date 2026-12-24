  // --- output ------------------------------------------------------------------
  function xhLineEl(stream) {
    var d = xhEl("span", "l" + (stream === "stderr" ? " e" : ""));
    return d;
  }
  function xhSystemLine(text) {
    var d = xhEl("span", "l xp-sys", text);
    xhOutEl.appendChild(d);
    xhOut.open = false;
  }
  // xhAppendText adds one stream's text: it continues the open (not yet
  // newline-terminated) line of the same stream, else starts a line. cut marks
  // the first line it starts as the tail of a longer one (the window began
  // inside it).
  function xhAppendText(stream, text, frag, cut) {
    var o = xhOut, made = 0, first = true;
    text = text.replace(/\r/g, "");
    var parts = text.split("\n");
    for (var i = 0; i < parts.length; i++) {
      var part = parts[i], last = i === parts.length - 1, ln = o.open && o.openStream === stream ? o.openEl : null;
      // A window that begins mid-character starts with replacement characters.
      if (cut && first) part = part.replace(/^\uFFFD{1,3}/, "");
      if (part !== "" || (!last && !ln)) {
        if (!ln) { ln = xhLineEl(stream); if (cut && first) ln.className += " cut"; frag.appendChild(ln); made++; }
        if (part !== "") { ln.appendChild(doc.createTextNode(part)); ln._n = (ln._n || 0) + part.length; o.units += part.length; }
      }
      first = false;
      if (!last) o.open = false;
      else if (part !== "") { o.open = true; o.openEl = ln; o.openStream = stream; }
    }
    return made;
  }
  // trim keeps what the panel retains bounded by size as well as by lines. The
  // size is counted in UTF-16 code units (string length), not bytes: 196608 of
  // them. Old lines go first, and a single endless line loses its oldest text.
  function xhTrim() {
    var o = xhOut, el = xhOutEl;
    while (el.childNodes.length > XH_MAX_LINES || o.units > XH_MAX_UNITS) {
      var f = el.firstChild;
      if (!f) break;
      if (el.childNodes.length === 1) {
        if (f.childNodes.length < 2) break;
        o.units -= f.firstChild.data.length;
        f._n = Math.max(0, (f._n || 0) - f.firstChild.data.length);
        f.removeChild(f.firstChild);
        f.classList.add("cut");
        continue;
      }
      o.units -= f._n || 0;
      if (f === o.openEl) { o.open = false; o.openEl = null; }
      el.removeChild(f);
    }
  }
  function xhAddOutput(res) {
    var o = xhOut;
    if (!o || !xhOutEl) return;
    var frag = doc.createDocumentFragment(), made = 0, segs = res.segments || [], cut = false;
    // The tail window begins at an arbitrary byte: its first partial line is
    // dropped when a newline follows in the window; a window with no newline
    // at all is one long line, kept as a bounded suffix marked as cut.
    if (o.skip && segs.length) {
      o.skip = false;
      var k = -1;
      for (var i = 0; i < segs.length; i++) if (segs[i].text.indexOf("\n") >= 0) { k = i; break; }
      if (k >= 0) { segs = segs.slice(k); segs[0] = { stream: segs[0].stream, text: segs[0].text.slice(segs[0].text.indexOf("\n") + 1) }; }
      else cut = true;
    }
    if (res.gap || o.gap) { o.gap = false; frag.appendChild(xhEl("span", "l xp-sys", wsT("js.xhud.out.gap"))); o.open = false; made++; }
    segs.forEach(function (s) { made += xhAppendText(s.stream, s.text, frag, cut); cut = false; });
    if (frag.childNodes.length || made) {
      var emp = xhOutEl.querySelector(".xempty");
      if (emp) emp.parentNode.removeChild(emp);
      // The open line may sit in the live DOM already: appending to it needs no node.
      xhOutEl.appendChild(frag);
      if (xhPk.follow) xhOutEl.scrollTop = xhOutEl.scrollHeight;
      else { xhPk.pending += made; xhUpdateNewBtn(); }
    } else if (xhPk.follow && xhOutEl.scrollHeight - xhOutEl.scrollTop - xhOutEl.clientHeight > 10) xhOutEl.scrollTop = xhOutEl.scrollHeight;
    // Text that only continued the open line made no node, and still counts.
    if (segs.length) xhTrim();
  }
  function xhEndLine(j) {
    if (!xhOut || xhOut.ended) return;
    xhOut.ended = true;
    var s = xhSt(j), text = "";
    if (j.state === "exited" && j.signal != null) text = wsT("js.xhud.out.sigexit", String(j.signal));
    else if (j.state === "exited") text = wsT("js.xhud.out.exit", String(j.exit_code == null ? 0 : j.exit_code));
    else if (s === "stopped") text = j.stopped_by_user ? wsT("js.xhud.out.stopped.user") : wsT("js.xhud.out.stopped");
    else if (s === "lost") text = wsT("js.xhud.out.lost");
    if (!text) return;
    var emp = xhOutEl.querySelector(".xempty");
    if (emp) emp.parentNode.removeChild(emp);
    xhSystemLine(text);
    if (xhPk.follow) xhOutEl.scrollTop = xhOutEl.scrollHeight;
  }
  // --- polling -----------------------------------------------------------------
  function xhPollStop() { clearTimeout(xhPollT); xhPollT = 0; xhPollGen++; }
  function xhPollStart() {
    xhPollStop();
    if (!xhPk.open || !xoModel) return;
    var j = xoModel.get(xhPk.id);
    if (!j || !xhOut) return;
    var w = j.written || 0;
    xhOut.start = Math.max(0, w - XH_TAIL_BYTES);
    xhOut.next = xhOut.start;
    xhOut.skip = xhOut.start > 0;
    xhOut.gen = xhPollGen;
    xhOut.first = true;
    xhOut.gap = false;
    xhPollSchedule(0);
  }
  function xhPollNow() {
    if (!xhPk.open || !xhOut || xhOut.drained) return;
    // A read in flight is never doubled: one more follows it.
    if (xhOut.busy) { xhOut.again = true; return; }
    clearTimeout(xhPollT);
    xhPollSchedule(0);
  }
  function xhPollSchedule(ms) {
    clearTimeout(xhPollT);
    var gen = xhPollGen;
    xhPollT = setTimeout(function () { xhPollOnce(gen); }, ms);
  }
  // pollOnce is one read of this tab's output: at most one is ever in flight
  // (a wake-up during it is coalesced into one more read after it), so two
  // answers never carry the same offsets, and an older answer never lands after
  // a newer one.
  function xhPollOnce(gen) {
    if (gen !== xhPollGen || !xhPk.open || !xhOut || xhOut.drained) return;
    if (doc.hidden) return;
    var o = xhOut, id = o.id, m = xoModel;
    if (o.busy) { o.again = true; return; }
    // The read is bound to the job's current entry: a reset or a removal that
    // lands while it is out makes its answer not current (no offsets, no text).
    var tok = m && m.issueRead(id, "output");
    if (!tok) return;
    o.busy = true;
    o.again = false;
    xhGet("/s/" + rid + "/exec/" + encodeURIComponent(id) + "/output?from=" + o.next).then(function (x) {
      if (x.status === 404) return { gone: true };
      if (x.status !== 200) throw new Error("HTTP " + x.status);
      return x.body;
    }).then(function (res) {
      o.busy = false;
      if (gen !== xhPollGen || !xhPk.open || xhOut !== o || m !== xoModel) { m.finishRead(tok); return; }
      if (res.gone) {
        m.finishRead(tok);
        xhFetch();
        // A wake-up that came while this read was out is not lost with its 404.
        if (o.again) xhPollSchedule(0);
        return;
      }
      if (!m.isCurrent(tok)) { m.finishRead(tok); xhPollSchedule(o.again ? 0 : XH_POLL_MIN); return; }
      var t0 = window.performance && performance.now ? performance.now() : 0;
      xhPollApply(res, o, id, tok, m);
      if (t0 && performance.measure) { try { performance.measure("ws.xhud.poll", { start: t0, end: performance.now(), detail: { bytes: res.next - res.from } }); } catch (e) {} }
    }, function () {
      o.busy = false;
      m.finishRead(tok);
      if (gen !== xhPollGen || xhOut !== o) return;
      o.delay = Math.min(5000, o.delay * 2);
      xhPollSchedule(o.again ? 0 : o.delay);
    });
  }
  // pollApply takes one current read: the job's record (the model keeps it
  // only if no newer list or read overtook it; the text and offsets of a read
  // bound to the current entry are taken either way), the new runs, the next
  // offset, and the delay to the following read (short while more is waiting,
  // growing while idle, none once an ended job is drained).
  function xhPollApply(res, o, id, tok, m) {
    var before = o.next;
    if (res.job) xhOnRead(m.applyRead(tok, res.job)); else m.finishRead(tok);
    o.written = res.written;
    // The list's size is as old as its last event (output does not raise one):
    // when the first read finds far more waiting than the tail window, it is
    // dropped and the real tail is read, so opening never pages through the log.
    if (o.first) {
      o.first = false;
      if (res.written - res.from > XH_TAIL_BYTES + 1) {
        // The first request may have asked below what the ring still holds (the list's
        // size was stale): the daemon clamped it and said so. That eviction is real
        // although this answer is dropped: the notice is shown with the tail.
        if (res.gap) o.gap = true;
        o.start = Math.max(0, res.written - XH_TAIL_BYTES);
        o.next = o.start;
        o.skip = o.start > 0;
        xhPollSchedule(0);
        return;
      }
    }
    xhAddOutput(res);
    o.next = res.next;
    var j = m.get(id);
    // Drained: the read's own record was terminal (not an older, running snapshot
    // answered after the job ended) and the cursor reached its end.
    var term = !!res.job && res.job.state !== "running";
    if (j && term && xhEnded(j) && o.next >= res.written) { o.drained = true; xhEndLine(j); xhRender(false); xhFootText(j); return; }
    if (res.next > before) o.delay = o.next < res.written ? 20 : XH_POLL_MIN;
    else o.delay = Math.min(XH_POLL_MAX, Math.round(o.delay * 1.5));
    if (j) xhFootText(j);
    xhPollSchedule(o.again ? 0 : o.delay);
  }
  // onRead redraws what a read's record changed (the strip, the job's tab,
  // the head) and settles a stop that the record shows ended.
  function xhOnRead(u) {
    if (u && u.changed.length) {
      xhRender(false);
      if (xhPk.open) { xhTabsPatch(u.changed, []); xhPeekRender(false); }
    }
    xhStopSettle();
  }
  // --- stop --------------------------------------------------------------------
  function xhAskStop(id, origin) {
    var j = xoModel && xoModel.get(id);
    if (!j || xhEnded(j) || xoModel.isStopping(id)) return;
    xhPeekNode();
    var same = xhPk.open && xhPk.id === id, was = xhPk.open;
    xhPk.open = true;
    xhPk.id = id;
    if (origin) xhPk.origin = origin;
    if (!same) { xhPk.follow = true; xhPk.pending = 0; }
    xhPk.confirm = id;
    xhHideTip();
    xhPk.sig = "";
    // A closed panel's tabs were not patched: an opening draws them anew.
    if (!was || !xhTabsEl) xhTabsFull(); else if (!same) xhTabSelect(id);
    xhPeekRender(!same);
    xhRender(false);
    if (!same) xhPollStart();
    var c = xhPeekEl.querySelector('[data-xact="cancel"]');
    if (c) c.focus();
    clearInterval(xhConfT);
    xhConfLeft = XH_CONFIRM_S;
    xhConfT = setInterval(function () {
      xhConfLeft--;
      var s = xhPeekEl.querySelector("[data-xconf-left]");
      if (xhConfLeft <= 0) { clearInterval(xhConfT); xhCancelStop(false); }
      else if (s) s.textContent = wsT("js.xhud.conf.auto", String(xhConfLeft));
    }, 1000);
  }
  function xhCancelStop(focusBack) {
    clearInterval(xhConfT);
    if (!xhPk.confirm) return;
    xhPk.confirm = "";
    xhPk.sig = "";
    xhPeekRender(false);
    if (focusBack) { var b = xhPeekEl.querySelector('[data-xact="stop"]'); if (b) b.focus(); }
  }
  function xhStopRequest(id, done) {
    fetch("/s/" + rid + "/exec/" + encodeURIComponent(id) + "/stop", { method: "POST", credentials: "same-origin", cache: "no-store" }).then(function (r) {
      return r.text().then(function (s) { return { r: r, s: s }; }, function () { return { r: r, s: "" }; });
    }).then(function (x) {
      var body = null;
      try { body = JSON.parse(x.s); } catch (e) { body = null; }
      done(x.r, body, x.s);
    }, function () { done(null, null, wsT("js.post.unreachable")); });
  }
  // stopApply takes a stop answer's record through the model when the request
  // is still bound to the job's current entry (a reset or a newer list wins).
  function xhStopApply(m, tok, body) {
    if (body && body.job && m.isCurrent(tok)) xhOnRead(m.applyRead(tok, body.job));
    else m.finishRead(tok);
  }
  function xhDoStop(id) {
    clearInterval(xhConfT);
    var m = xoModel, j = m && m.get(id);
    if (!j) return;
    xhPk.confirm = "";
    // Stopping lasts exactly as long as the request: its answer clears it
    // whatever any list or reset did meanwhile (a reset re-marks it, xhOnList).
    var mark = xhStopReq[id] = {};
    m.setStopping(id, true);
    var tok = m.issueRead(id, "stop");
    xhPk.sig = "";
    xhPeekRender(false);
    xhRender(false);
    xhPeekJobsChanged({ reset: false, changed: [id], removed: [] });
    var sel = xhTabEls[xhPk.id];
    if (sel && xhPk.open) sel.focus();
    xhStopRequest(id, function (r, body, text) {
      var mine = xhStopReq[id] === mark;
      if (mine) delete xhStopReq[id];
      // A session swap dropped the model with this job: nothing of it is shown.
      if (m !== xoModel) return;
      // The job left the list meanwhile (xhRetire): its ID may already name a
      // newer job, which this answer must not touch.
      if (!mine) { m.finishRead(tok); xhFetch(); return; }
      m.setStopping(id, false);
      var accepted = !!(r && r.ok && body && body.job);
      // The stop was accepted: its outcome toast is owed once the job is seen ended,
      // by this answer, by a list, or by a read, whichever comes first.
      if (accepted) xhStopWait[id] = Date.now();
      xhStopApply(m, tok, body);
      // The answer is one snapshot among others and may be older than a list that
      // already arrived: the list is read again now, and the newest one wins.
      xhFetch();
      if (accepted) { xhAfterStop(id); return; }
      // The job may still run (its holder did not go), or is not found.
      xhRender(false);
      xhPeekJobsChanged({ reset: false, changed: [id], removed: [] });
      var head = xhCmdHead((m.get(id) || j).command), why = body && body.error ? body.error : (text || "HTTP " + (r ? r.status : 0));
      if (window.WsToast) window.WsToast.show(wsT("js.xhud.toast.stop.fail", head, why), { kind: "warn" });
    });
  }
  // afterStop shows the job as it stands now (not as the answer said, which a
  // newer list may have overtaken).
  function xhAfterStop(id) {
    xhRender(false);
    xhPeekJobsChanged({ reset: false, changed: [id], removed: [] });
    if (xhOut && xhOut.id === id) xhPollNow();
    xhStopSettle();
  }
  // stopSettle shows the toast of every stop this page made, once, when the job
  // is first seen ended (and nowhere the panel already shows it: that has the
  // notice card). A stop's answer can be rejected as older than a list, or the
  // list read after it can still be running; the toast waits for the ended state
  // to land, up to XH_STOP_WAIT_MS, and is dropped with a job that left the list.
  var XH_STOP_WAIT_MS = 30000;
  function xhStopSettle() {
    var now = Date.now();
    Object.keys(xhStopWait).forEach(function (id) {
      var j = xoModel && xoModel.get(id);
      if (!j || now - xhStopWait[id] > XH_STOP_WAIT_MS) { delete xhStopWait[id]; return; }
      if (j.state === "running") return;
      delete xhStopWait[id];
      if (!(xhPk.open && xhPk.id === id)) xhToast(j);
    });
  }
  function xhRetryNotice(id) {
    var m = xoModel, j = m && m.get(id);
    if (!j || xhNoticeBusy[id]) return;
    var mark = xhNoticeBusy[id] = {};
    xhPk.sig = "";
    xhPeekRender(false);
    var tok = m.issueRead(id, "stop");
    xhStopRequest(id, function (r, body, text) {
      var mine = xhNoticeBusy[id] === mark;
      if (mine) delete xhNoticeBusy[id];
      if (m !== xoModel) return;
      if (!mine) { m.finishRead(tok); xhFetch(); return; }
      xhStopApply(m, tok, body);
      xhFetch();
      xhRender(false);
      xhPk.sig = "";
      xhPeekRender(false);
      xhToastRefresh();
    });
  }
  // The notice card: how the owning agent learned of the user's stop.
  function xhNoticeState(j) {
    if (j.state !== "stopped" || !j.stopped_by_user) return "";
    if (j.origin === "user") return "none";
    if (xhNoticeBusy[j.id]) return "sending";
    if (j.stop_notice === "sent") return "sent";
    if (j.stop_notice === "pending") return "sending";
    if (j.stop_notice === "closed") return "closed";
    if (j.stop_notice === "failed") return "failed";
    return "";
  }
  var XH_NOTICE_KEY = { sending: "js.xhud.nt.sending", sent: "js.xhud.nt.sent", closed: "js.xhud.nt.closed", failed: "js.xhud.nt.failed", none: "js.xhud.nt.none" };
  function xhNoticeCard(j) {
    var ns = xhNoticeState(j);
    if (!ns) return null;
    var c = xhEl("div", "xnotice");
    c.setAttribute("data-ns", ns);
    c.setAttribute("aria-live", "polite");
    var h = xhEl("div", "nh");
    h.appendChild(xhEl("span", null, (ns === "sent" ? "✓ " : ns === "sending" ? "… " : ns === "none" ? "– " : "⚠ ") + wsT(XH_NOTICE_KEY[ns])));
    if (ns === "failed") h.appendChild(xhBtn("xbtn", "retry", wsT("js.xhud.nt.retry")));
    c.appendChild(h);
    return c;
  }
  // toastText: what the stop did. A job that exited before the stop was
  // accepted was not stopped by it (the daemon marks only the job a stop ended),
  // and an agent's job says how its notice stands now.
  function xhToastText(j) {
    var head = xhCmdHead(j.command);
    if (j.state === "running") return "";
    if (j.state !== "stopped" || !j.stopped_by_user) return wsT("js.xhud.toast.ended", head);
    var ns = xhNoticeState(j);
    if (j.origin === "user" || ns === "") return wsT("js.xhud.toast.user", head);
    if (ns === "sent") return wsT("js.xhud.toast.agent", head);
    if (ns === "sending") return wsT("js.xhud.toast.agent.pending", head);
    return wsT("js.xhud.toast.agent.fail", head);
  }
  function xhToast(j) {
    xhPeekNode();
    xhToastEl.setAttribute("data-xid", j.id);
    xhToastEl.hidden = false;
    xhToastEl.textContent = "";
    // Above the panel when it is open (the stylesheet puts it above the strip).
    xhToastEl.style.bottom = xhPk.open && !xhPeekEl.hidden ? "calc(100% + " + (xhPeekEl.offsetHeight + 34) + "px)" : "";
    xhToastEl.appendChild(xhEl("span", "tm"));
    var tx = xhEl("span", "xtt-text", xhToastText(j));
    xhToastEl.appendChild(tx);
    xhToastEl.appendChild(xhBtn("", "toast-view", wsT("js.xhud.toast.view")));
    clearTimeout(xhToastT);
    xhToastT = setTimeout(function () { xhToastEl.hidden = true; }, 6500);
  }
  // A toast that is still up follows the job's notice (notifying, then sent or
  // failed), as the notice card does; its timer and its View button stay.
  function xhToastRefresh() {
    if (!xhToastEl || xhToastEl.hidden) return;
    var j = xoModel && xoModel.get(xhToastEl.getAttribute("data-xid")), tx = xhToastEl.querySelector(".xtt-text");
    if (!j || !tx) return;
    var t = xhToastText(j);
    if (tx.textContent !== t) tx.textContent = t;
  }
  // --- copy, clicks -----------------------------------------------------------------
  // dismissFromPeek: the keyboard's way to clear an ended job when the strip is
  // folded to its aggregate. The panel moves to the neighbouring tab, or closes
  // when it was the last one.
  function xhDismissFromPeek(id) {
    // The neighbouring tab element (the next one, else the previous one): the
    // tab row is in start order, so no list is enumerated.
    var tb = xhTabEls[id], nb = tb && (tb.nextElementSibling || tb.previousElementSibling), to = nb ? nb.getAttribute("data-xtab") : "";
    xhDismiss(id);
    xhTabDrop(id);
    if (!to || !xoModel || !xoModel.get(to)) { xhClosePeek(true); return; }
    xhPk.id = "";
    xhSwitchTab(to, true);
  }
  function xhPeekClick(e) {
    var tab = e.target.closest && e.target.closest("[data-xtab]");
    if (tab) { xhSwitchTab(tab.getAttribute("data-xtab"), false); return; }
    var a = e.target.closest && e.target.closest("[data-xact]");
    if (!a) return;
    var act = a.getAttribute("data-xact"), j = xoModel && xoModel.get(xhPk.id);
    if (!j) return;
    if (act === "close") xhClosePeek(true);
    else if (act === "pin") { xhPk.pinned = !xhPk.pinned; xhPk.sig = ""; xhPeekRender(false); }
    else if (act === "stop") xhAskStop(xhPk.id);
    else if (act === "cancel") xhCancelStop(true);
    else if (act === "confirm") xhDoStop(xhPk.id);
    else if (act === "retry") xhRetryNotice(xhPk.id);
    else if (act === "cmd") { xhPk.cmdOpen = !xhPk.cmdOpen; a.classList.toggle("open", xhPk.cmdOpen); }
    else if (act === "wrap") { xhPk.wrap = !xhPk.wrap; a.setAttribute("aria-pressed", xhPk.wrap ? "true" : "false"); xhOutEl.classList.toggle("nowrap", !xhPk.wrap); }
    else if (act === "follow") { xhPk.follow = true; xhPk.pending = 0; xhUpdateNewBtn(); xhOutEl.scrollTop = xhOutEl.scrollHeight; xhFootText(j); }
    else if (act === "copy") {
      // The label follows the outcome: copyText resolves to whether it copied.
      var old = a.getAttribute("data-xlabel") || a.textContent;
      a.setAttribute("data-xlabel", old);
      // Where the keyboard stays while the copy runs: the last element the user had
      // (the focus the fallback's scratch field borrows and drops is not theirs).
      var last = doc.activeElement;
      var track = function (ev) { var t = ev.target; if (t && !(t.tagName === "TEXTAREA" && t.readOnly)) last = t; };
      doc.addEventListener("focusin", track, true);
      Promise.resolve(copyText(j.command, true)).then(function (ok) { return ok === true; }, function () { return false; }).then(function (ok) {
        doc.removeEventListener("focusin", track, true);
        // The scratch field of the fallback borrowed the keyboard and left it on the page:
        // it goes back to where the user last had it, if that is still there. Only when it
        // was the Copy button the panel has since replaced does the current Copy button take
        // it; a control of another job (its Wrap, say) keeps it.
        if (!doc.activeElement || doc.activeElement === doc.body) {
          var back = last && last !== doc.body && last.isConnected && last.getClientRects().length ? last : null;
          if (!back && last === a && xhPeekEl) back = xhPeekEl.querySelector('[data-xact="copy"]');
          if (back && back.focus) back.focus();
        }
        if (!a.isConnected) return;
        a.textContent = ok ? "✓ " + wsT("js.xhud.pk.copied") : "⚠ " + wsT("js.xhud.pk.copyfail");
        clearTimeout(xhCopiedT);
        xhCopiedT = setTimeout(function () { a.textContent = old; }, 1400);
      });
    } else if (act === "dismiss") xhDismissFromPeek(j.id);
  }
