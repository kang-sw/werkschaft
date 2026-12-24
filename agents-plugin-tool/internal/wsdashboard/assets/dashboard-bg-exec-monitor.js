  function bgRenderAll() {
    bgRenderHeader();
    bgRenderListFull();
    bgRenderDock();
  }

  function bgRenderHeader() {
    if (!bgSplitEl || !bgCountsEl) return;
    var key = [bgSt.selfRunning, bgSt.descRunning, bgSt.totalRunning, bgSt.totalFinished].join("/");
    if (bgCountsEl.bgKey === key) return;
    bgCountsEl.bgKey = key;
    if (bgSt.descRunning > 0) {
      bgSplitEl.hidden = false;
      bgSplitEl.textContent = wsT("js.bgexec.split", String(bgSt.selfRunning), String(bgSt.descRunning));
    } else {
      bgSplitEl.hidden = true;
      bgSplitEl.textContent = "";
    }
    bgCountsEl.textContent = "";
    if (bgSt.totalRunning > 0 || bgSt.totalFinished === 0) {
      bgCountsEl.appendChild(bgEl("span", "bgp-cpill is-run", wsT("js.bgexec.running", String(bgSt.totalRunning))));
    }
    if (bgSt.totalFinished > 0) {
      bgCountsEl.appendChild(bgEl("span", "bgp-cpill is-done", wsT("js.bgexec.finished", String(bgSt.totalFinished))));
    }
  }

  // --- rows ---------------------------------------------------------------------
  // Rows are keyed by job (bgRows). The full pass (an opening, a reset list)
  // reconciles every row in list order; any other update drops its removed
  // rows and places its changed ones by the model's plan (bgRowsPatch).
  // The divider stands before the first ended row when a running row precedes it.
  function bgRowEnsure(j) {
    var row = bgRows.get(j.id);
    if (!row) {
      row = bgEl("button", "bgp-row");
      row.type = "button";
      row.setAttribute("role", "option");
      row.setAttribute("data-bg-id", j.id);
      bgRows.set(j.id, row);
      bgRowFlags(j.id);
    }
    return row;
  }
  function bgRowFlags(id) {
    var row = id ? bgRows.get(id) : null;
    if (!row) return;
    var selected = id === bgSt.selId, flag = selected ? "true" : "false";
    if (row.getAttribute("aria-selected") !== flag) {
      row.setAttribute("aria-selected", flag);
      row.classList.toggle("is-selected", selected);
    }
    var grouped = !!bgGroupSet[id];
    if (row.classList.contains("is-group") !== grouped) row.classList.toggle("is-group", grouped);
  }
  function bgRowDrop(id) {
    var row = bgRows.get(id);
    if (!row) return;
    bgTickUntrack(row, id);
    row.remove();
    bgRows.delete(id);
  }
  // rowsEmpty shows the loading, error or empty line when there are no rows.
  function bgRowsEmpty() {
    if (!bgListEl) return true;
    if (bgCount()) {
      if (bgListEmpty) { bgListEmpty.remove(); bgListEmpty = null; }
      return false;
    }
    if (bgListDivider) bgListDivider.remove();
    var emptyKey = bgSt.loading ? "js.bgexec.loading" : (bgSt.error ? "js.bgexec.error" : "js.bgexec.empty");
    if (bgListEmpty && bgListEmpty.bgKey === emptyKey) return true;
    if (bgListEmpty) bgListEmpty.remove();
    bgListEmpty = bgEl("div", "bgp-empty" + (bgSt.error ? " is-err" : ""), wsT(emptyKey));
    bgListEmpty.bgKey = emptyKey;
    bgListEl.appendChild(bgListEmpty);
    return true;
  }
  function bgRenderListFull() {
    if (!bgListEl) return;
    var keys = bgM ? bgM.keys("list") : [], keep = Object.create(null);
    keys.forEach(function (id) { keep[id] = true; });
    Array.from(bgRows.keys()).forEach(function (id) { if (!keep[id]) bgRowDrop(id); });
    if (bgRowsEmpty()) return;
    var now = Date.now(), next = bgListEl.firstChild, focused = doc.activeElement;
    keys.forEach(function (id) {
      var j = bgGet(id), row = bgRowEnsure(j);
      bgRowFlags(id);
      bgRenderRow(row, j, now);
      bgTickTrack(row, id, now);
      if (next && next === bgListDivider) next = next.nextSibling;
      if (row !== next) bgListEl.insertBefore(row, next);
      next = row.nextSibling;
    });
    bgPlaceDivider();
    if (bgListEl.contains(focused) && focused !== doc.activeElement) focused.focus({ preventScroll: true });
  }
  // rowsPatch drops the removed rows, then places the changed ones by the
  // model's plan (a changed successor before its predecessor); a row whose
  // anchor has no node yet (a list never drawn in full) takes the full pass.
  function bgRowsPatch(changed, removed) {
    removed.forEach(bgRowDrop);
    if (!bgListEl || !bgSt.open || !bgM) return;
    if (bgRowsEmpty()) return;
    if (!changed.length) { bgPlaceDivider(); return; }
    var now = Date.now(), focused = doc.activeElement, plan = bgM.placements(changed, "list");
    plan.drop.forEach(bgRowDrop);
    for (var i = 0; i < plan.place.length; i++) {
      if (!bgRowPlace(plan.place[i], now)) { bgRenderListFull(); return; }
    }
    bgPlaceDivider();
    if (focused && focused !== doc.activeElement && bgListEl.contains(focused)) focused.focus({ preventScroll: true });
  }
  function bgRowPlace(p, now) {
    var ref = p.before === null ? null : bgRows.get(p.before);
    if (ref === undefined) return false;
    var j = bgGet(p.id), row = bgRowEnsure(j);
    bgRenderRow(row, j, now);
    bgTickTrack(row, p.id, now);
    // The divider is no row: a row before it, or after it, is in place.
    var nx = row.nextSibling;
    if (nx && nx === bgListDivider) nx = nx.nextSibling;
    if (row.parentNode === bgListEl && nx === ref) return true;
    // A running row that lands before the first ended one goes above the divider.
    var at = ref && j.state === "running" && bgListDivider && ref.previousSibling === bgListDivider ? bgListDivider : ref;
    // A row that moves keeps the keyboard.
    var held = doc.activeElement === row;
    bgListEl.insertBefore(row, at);
    if (held && doc.activeElement !== row) row.focus({ preventScroll: true });
    return true;
  }
  // The first ended row follows the last running one in list order.
  function bgPlaceDivider() {
    var first = bgM ? bgM.keys("live", 0, 1)[0] : "", ended = "";
    if (first) {
      var lastLive = bgM.neighbor(first, -1, "live");
      var after = bgM.neighbor(lastLive, 1, "list");
      if (after && after !== bgM.keys("list", 0, 1)[0]) ended = after;
    }
    var row = ended ? bgRows.get(ended) : null;
    if (!row) { if (bgListDivider) bgListDivider.remove(); return; }
    if (!bgListDivider) bgListDivider = bgEl("div", "bgp-div", wsT("js.bgexec.recent"));
    if (row.previousSibling !== bgListDivider) bgListEl.insertBefore(bgListDivider, row);
  }
  // applyRows draws a list update: the full pass for a reset, else a patch.
  function bgApplyRows(u) {
    // Closed, the rows wait for the opening's full pass; a removed one goes now.
    if (!bgSt.open) { u.removed.forEach(bgRowDrop); return; }
    if (u.reset) bgRenderListFull();
    else if (u.changed.length || u.removed.length) bgRowsPatch(u.changed, u.removed);
    else bgRowsEmpty();
  }

  function bgRenderRow(row, j, now) {
    var running = j.state === "running";
    var own = bgOwnerParts(j);
    var key = JSON.stringify([j.command, j.tool, j.cwd, own.full, own.crumb, j.started_at, j.last_output_at, j.ended_at, bgStateText(j), bgDotClass(j), j.exit_code]);
    if (row.bgKey === key) return;
    row.bgKey = key;
    row.classList.toggle("is-done", !running);
    row.textContent = "";
    row.appendChild(bgEl("span", "bgp-dot " + bgDotClass(j)));

    var main = bgEl("div", "bgp-main");
    var cmd = bgEl("span", "bgp-cmd", j.command || j.tool || j.id);
    cmd.title = j.command || j.id;
    main.appendChild(cmd);

    var sub = bgEl("span", "bgp-sub");
    var dep = bgEl("span", "bgp-depth" + (own.depth === 0 ? " is-self" : ""), own.badge);
    dep.title = own.full;
    sub.appendChild(dep);
    if (own.crumb) {
      var anc = bgEl("span", "bgp-anc", own.crumb);
      anc.title = own.full;
      sub.appendChild(anc);
    }
    if (j.cwd) {
      var cwdEl = bgEl("span", "bgp-cwd", (own.crumb ? "\u00b7 " : "") + bgShortCwd(j.cwd));
      cwdEl.title = j.cwd;
      sub.appendChild(cwdEl);
    }
    row.appendChild(main);
    row.appendChild(sub);

    var right;
    if (running) {
      right = bgEl("span", "bgp-el", j.started_at ? bgFmtElapsed(now - j.started_at) : "0s");
      if (j.started_at) right.setAttribute("data-bg-since", String(j.started_at));
    } else {
      var st = bgJobState(j);
      var txt = st === "ok" ? "0" : (st === "failed" && j.exit_code != null ? String(j.exit_code) : bgStateText(j));
      right = bgEl("span", "bgp-el is-st " + bgDotClass(j), txt);
      right.title = bgStateText(j);
    }
    var meta = bgEl("span", "bgp-times");
    var at = running ? (j.last_output_at || j.started_at) : j.ended_at;
    if (at) {
      var activity = bgEl("span", "bgp-age", relAgo(now - at));
      activity.setAttribute("data-bg-since", String(at));
      activity.setAttribute("data-bg-relative", "1");
      meta.appendChild(activity);
    }
    meta.appendChild(right);
    row.appendChild(meta);
  }

  function bgCopyText(command) {
    var lines = bgTailEl && bgTailEl.querySelectorAll(".bgp-line");
    if (!lines || !lines.length) return command;
    var text = Array.prototype.map.call(lines, function (line) { return line.textContent; }).join("\n");
    return lines[lines.length - 1].bgEndsLine ? text + "\n" : text;
  }

  function bgClearStop() {
    if (bgStopHold) { bgStopHold.destroy(); bgStopHold = null; }
    if (bgStopBtn) { bgStopBtn.remove(); bgStopBtn = null; }
  }

  function bgRenderDock() {
    if (!bgDockEl) return;
    var j = bgGet(bgSt.selId);
    if (!j || j.id !== bgDockJob) {
      bgClearStop();
      bgDockEl.textContent = "";
      bgDockJob = j ? j.id : "";
      bgDockHead = bgDockMeta = bgTailEl = bgTailFootEl = null;
      bgDockMetaKey = "";
    }
    bgDockEl.hidden = !j;
    if (!j) return;

    var command = j.command || j.id;
    if (!bgDockHead) {
      bgDockHead = bgEl("div", "bgp-dock-hd");
      bgDockHead.appendChild(bgEl("span", "bgp-dot"));
      bgDockHead.appendChild(bgEl("span", "bgp-dock-cmd"));
      var copyBtn = bgEl("button", "bgp-act", wsT("js.bgexec.copy"));
      copyBtn.type = "button";
      copyBtn.addEventListener("click", function () {
        var current = bgGet(bgDockJob);
        var text = bgCopyText(current && current.command || "");
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(text).then(function () {
            if (!bgSt.open || !copyBtn.isConnected) return;
            copyBtn.textContent = wsT("js.bgexec.copied");
            clearTimeout(bgCopyTimer);
            bgCopyTimer = setTimeout(function () { copyBtn.textContent = wsT("js.bgexec.copy"); }, 1400);
          }, function () {});
        }
      });
      bgDockHead.appendChild(copyBtn);
      bgDockEl.appendChild(bgDockHead);
    }
    var dot = bgDockHead.firstChild, dcmd = dot.nextSibling;
    var dotClass = "bgp-dot " + bgDotClass(j);
    if (dot.className !== dotClass) dot.className = dotClass;
    if (dcmd.title !== command) { dcmd.textContent = command; dcmd.title = command; }

    if (j.state === "running" && bgSt.canControl) {
      var stopping = !!bgSt.stopping[j.id];
      if (!bgStopBtn || bgStopBtn.disabled !== stopping) {
        bgClearStop();
        var sbtn = bgEl("button", "bgp-stop" + (stopping ? " is-busy" : ""));
        sbtn.type = "button";
        sbtn.disabled = stopping;
        sbtn.setAttribute("data-bg-stop", j.id);
        sbtn.appendChild(bgEl("span", "bgp-stop-sq"));
        sbtn.appendChild(bgEl("span", "bgp-stop-lbl", stopping ? wsT("js.bgexec.stopping") : wsT("js.bgexec.stop.hold")));
        bgDockHead.appendChild(sbtn);
        bgStopBtn = sbtn;
        if (!stopping && window.WsHoldConfirm && typeof window.WsHoldConfirm.attach === "function") {
          bgStopHold = window.WsHoldConfirm.attach(sbtn, {
            duration: 1500,
            mode: "bar",
            canStart: function () {
              var current = bgGet(j.id);
              return bgSt.open && bgSt.selId === j.id && bgSt.canControl && !bgSt.stopping[j.id] && current && current.state === "running";
            },
            onConfirm: function () { bgStopJob(j.id); }
          });
        }
      }
      var stopLabel = wsT("js.bgexec.stop.aria", command);
      if (bgStopBtn.getAttribute("aria-label") !== stopLabel) bgStopBtn.setAttribute("aria-label", stopLabel);
    } else {
      bgClearStop();
    }

    var own = bgOwnerParts(j);
    var metaKey = JSON.stringify([own.full, j.cwd, j.state, bgSt.canControl, dotClass, bgStateText(j)]);
    if (bgDockMetaKey !== metaKey) {
      bgDockMetaKey = metaKey;
      var meta = bgEl("div", "bgp-dock-meta");
      var ownEl = bgEl("span", "bgp-meta-own", own.full);
      ownEl.title = own.full;
      meta.appendChild(ownEl);
      if (j.cwd) {
        var cwdCode = bgEl("code", "bgp-meta-cwd", j.cwd);
        cwdCode.title = j.cwd;
        meta.appendChild(cwdCode);
      }
      meta.appendChild(bgEl("span", "bgp-spacer"));
      if (!bgSt.canControl && j.state === "running") {
        meta.appendChild(bgEl("span", "bgp-stpill is-stop", wsT("js.bgexec.readonly")));
      }
      meta.appendChild(bgEl("span", "bgp-stpill " + bgDotClass(j), bgStateText(j)));
      if (bgDockMeta) bgDockMeta.replaceWith(meta);
      else bgDockEl.appendChild(meta);
      bgDockMeta = meta;
    }

    if (!bgTailEl) {
      bgTailEl = bgEl("pre", "bgp-tail");
      bgTailEl.setAttribute("role", "log");
      bgTailEl.setAttribute("aria-live", "off");
      bgTailEl.setAttribute("aria-label", wsT("js.xhud.out.label"));
      bgTailEl.tabIndex = 0;
      bgTailEl.appendChild(bgEl("span", "bgp-tail-empty", wsT("js.bgexec.tail.empty")));
      bgTailEl.addEventListener("scroll", function () {
        if (!bgTailEl) return;
        bgSt.follow = bgTailEl.scrollHeight - bgTailEl.scrollTop - bgTailEl.clientHeight < 12;
      });
      bgDockEl.appendChild(bgTailEl);
    }

    if (!bgTailFootEl) {
      bgTailFootEl = bgEl("div", "bgp-dock-foot");
      bgDockEl.appendChild(bgTailFootEl);
    }
    bgRenderTailFoot(j);
  }

  function bgRenderTailFoot(j) {
    if (!bgTailFootEl || !j) return;
    var running = j.state === "running";
    var written = Math.max(j.written || 0, bgTailState && bgTailState.id === j.id ? bgTailState.written : 0);
    var evicted = Math.max(j.evicted || 0, bgTailState && bgTailState.id === j.id ? bgTailState.evicted : 0);
    var sizeText = evicted > 0 ? wsT("js.bgexec.tail.evicted", bgFmtBytes(written), bgFmtBytes(evicted)) : bgFmtBytes(written);
    var key = JSON.stringify([running, j.id, sizeText]);
    if (bgTailFootEl.bgKey === key) return;
    bgTailFootEl.bgKey = key;
    bgTailFootEl.textContent = "";
    var left = bgEl("span", "bgp-foot-l");
    left.appendChild(bgEl("span", "bgp-dot " + (running ? "is-ok" : "is-stop")));
    left.appendChild(doc.createTextNode((running ? wsT("js.bgexec.tail.live") : wsT("js.bgexec.tail.ended")) + " \u00b7 " + j.id));
    bgTailFootEl.appendChild(left);
    bgTailFootEl.appendChild(bgEl("span", "bgp-foot-r", sizeText + " \u00b7 " + wsT("js.bgexec.hint")));
  }

  // --- authenticated live tail (only while visible) --------------------------
  function bgTailPause() {
    clearTimeout(bgTailTimer);
    bgTailTimer = 0;
    var ac = bgTailAC;
    bgTailAC = null;
    bgTailTok = null;
    if (ac) ac.abort();
  }

  function bgTailStop() {
    bgTailPause();
    bgTailState = null;
  }

  function bgTailStart(j) {
    bgTailStop();
    if (!bgSt.open || !j || !bgTailEl) return;
    bgTailEl.textContent = "";
    bgTailEl.appendChild(bgEl("span", "bgp-tail-empty", wsT("js.bgexec.tail.empty")));
    var w = j.written || 0;
    var start = Math.max(0, w - BG_TAIL_BYTES);
    bgTailState = {
      id: j.id,
      next: start,
      written: w,
      evicted: j.evicted || 0,
      delay: BG_POLL_MIN,
      drained: false,
      open: false,
      openEl: null,
      openStream: "",
      retained: 0,
      skipFirstPartial: start > 0
    };
    bgTailSchedule(0);
  }

  function bgTailSchedule(ms) {
    clearTimeout(bgTailTimer);
    if (!bgSt.open || !bgTailState || bgTailState.drained || bgTailAC || bgPageHidden()) return;
    bgTailTimer = setTimeout(bgTailConnect, ms);
  }

  async function bgTailConnect() {
    bgTailTimer = 0;
    var ts = bgTailState, m = bgM;
    if (!ts || ts.drained || bgTailAC || !bgSt.open || !rid || bgPageHidden() || !m) return;
    // The stream is bound to the job's current entry: a reset or removal that
    // lands while it runs stops it (no offsets, no text, no state).
    var tok = m.issueRead(ts.id, "output");
    if (!tok) return;
    var ac = new AbortController();
    bgTailAC = ac;
    bgTailTok = tok;
    var url = "/s/" + rid + "/exec/bg/" + encodeURIComponent(ts.id) + "/output?from=" + ts.next + "&limit=" + BG_TAIL_BYTES;
    try {
      var response = await fetch(url, {
        credentials: "same-origin", cache: "no-store", headers: { Accept: "text/event-stream" }, signal: ac.signal
      });
      if (bgTailAC !== ac) { m.finishRead(tok); return; }
      if (response.status === 404 || response.status === 403 || response.status === 401) {
        ts.drained = true;
        if (response.status === 404) bgExecFetchList();
      } else if (response.ok) {
        var reader = response.body.getReader(), decoder = new TextDecoder(), buffered = "";
        while (!ts.drained && bgTailAC === ac && m.isCurrent(tok)) {
          var chunk = await reader.read();
          if (chunk.done || bgTailAC !== ac) break;
          buffered += decoder.decode(chunk.value, { stream: true });
          var end;
          while ((end = buffered.indexOf("\n\n")) >= 0 && m.isCurrent(tok)) {
            var frame = buffered.slice(0, end);
            buffered = buffered.slice(end + 2);
            var prefix = "event: output\ndata: ";
            if (frame.startsWith(prefix)) bgTailApply(ts, JSON.parse(frame.slice(prefix.length)), m, tok);
          }
        }
      }
    } catch (err) {
      // A disconnected stream can resume from the last rendered offset.
    }
    m.finishRead(tok);
    if (bgTailAC !== ac) return;
    bgTailPause();
    if (!ts.drained) {
      bgTailSchedule(ts.delay);
      ts.delay = Math.min(BG_POLL_MAX, Math.round(ts.delay * 1.6));
    }
  }

  // tailApply takes one frame of a current stream: its text and offsets
  // always, and its job record through the model (a partial read: a newer list
  // or read keeps its fields; a terminal state always lands).
  function bgTailApply(ts, res, m, tok) {
    ts.delay = BG_POLL_MIN;
    if (typeof res.next === "number") ts.next = res.next;
    if (typeof res.written === "number") ts.written = res.written;
    if (typeof res.evicted === "number") ts.evicted = res.evicted;
    bgTailAppend(res);
    var j = m.get(ts.id);
    var wasRunning = j && j.state === "running";
    if (res.job && j) {
      var patch = { written: ts.written, evicted: ts.evicted };
      ["state", "exit_code", "signal"].forEach(function (k) { if (res.job[k] !== undefined) patch[k] = res.job[k]; });
      m.applyRead(tok, patch, false);
      j = m.get(ts.id);
    }
    var running = res.job ? res.job.state === "running" : (j && j.state === "running");
    ts.drained = !running && ts.next >= ts.written;
    if (wasRunning && j && j.state !== "running") {
      bgStopRetire(ts.id);
      bgRowsPatch([ts.id], []);
      bgRenderDock();
      bgSyncTick();
    } else if (j) {
      bgRenderTailFoot(j);
    }
  }

  function bgTailAppend(res) {
    var ts = bgTailState;
    if (!ts || !bgTailEl) return;
    var segs = Array.isArray(res.segments) ? res.segments : [];
    if (ts.skipFirstPartial && segs.length) {
      ts.skipFirstPartial = false;
      var idx = -1;
      for (var k = 0; k < segs.length; k++) {
        if (segs[k].text && segs[k].text.indexOf("\n") >= 0) { idx = k; break; }
      }
      if (idx >= 0) {
        segs = segs.slice(idx);
        segs[0] = { stream: segs[0].stream, text: segs[0].text.slice(segs[0].text.indexOf("\n") + 1) };
      }
    }
    var frag = doc.createDocumentFragment();
    var changed = false;
    if (res.gap) {
      var gap = bgEl("span", "bgp-line is-sys", wsT("js.bgexec.tail.gap"));
      gap.bgBytes = 1 + bgUTF8.encode(gap.textContent).length;
      ts.retained += gap.bgBytes;
      frag.appendChild(gap);
      ts.open = false;
      ts.openEl = null;
      changed = true;
    }
    segs.forEach(function (s) {
      if (!s || !s.text) return;
      var stream = s.stream === "stderr" ? "stderr" : "stdout";
      var parts = String(s.text).replace(/\r/g, "").split("\n");
      for (var i = 0; i < parts.length; i++) {
        var part = parts[i], last = i === parts.length - 1;
        var ln = ts.open && ts.openStream === stream ? ts.openEl : null;
        if (part !== "" || (!last && !ln)) {
          if (!ln) {
            ln = bgEl("span", "bgp-line" + (stream === "stderr" ? " is-err" : ""));
            ln.bgBytes = 1; // reserve the line boundary too
            ts.retained++;
            ln.appendChild(doc.createTextNode(""));
            frag.appendChild(ln);
          }
          if (part !== "") {
            var size = bgUTF8.encode(part).length;
            ln.firstChild.appendData(part);
            ln.bgBytes += size;
            ts.retained += size;
          }
          changed = true;
        }
        if (!last) {
          if (ln) ln.bgEndsLine = true;
          ts.open = false;
          ts.openEl = null;
        }
        else if (part !== "") { ts.open = true; ts.openEl = ln; ts.openStream = stream; }
      }
    });
    if (!changed) return;
    var emp = bgTailEl.querySelector(".bgp-tail-empty");
    if (emp) emp.remove();
    if (frag.firstChild) bgTailEl.appendChild(frag);
    while (bgTailEl.firstChild) {
      var first = bgTailEl.firstChild;
      var excess = ts.retained - BG_TAIL_BYTES;
      if (bgTailEl.childNodes.length > BG_MAX_LINES || (excess > 0 && first.bgBytes <= excess)) {
        if (first === ts.openEl) { ts.open = false; ts.openEl = null; }
        ts.retained -= first.bgBytes;
        first.remove();
      } else {
        if (excess > 0) {
          var bytes = bgUTF8.encode(first.textContent);
          // Keep the suffix on a UTF-8 character boundary.
          while (excess < bytes.length && (bytes[excess] & 0xc0) === 0x80) excess++;
          first.firstChild.data = new TextDecoder("utf-8", { ignoreBOM: true }).decode(bytes.subarray(excess));
          first.bgBytes -= excess;
          ts.retained -= excess;
        }
        break;
      }
    }
    if (bgSt.follow) bgTailEl.scrollTop = bgTailEl.scrollHeight;
  }

  function bgStopJob(id) {
    var m = bgM;
    if (!m || !bgSt.canControl || !rid || bgSt.stopping[id]) return;
    // The marker is this request's: a list that removed the job (its ID may be
    // reused by a newer one), its terminal state or a session swap retires it,
    // and the late answer then touches nothing.
    var mark = bgSt.stopping[id] = {};
    bgRowsPatch([id], []);
    bgRenderDock();
    fetch("/s/" + rid + "/exec/bg/" + encodeURIComponent(id) + "/stop", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store"
    }).then(function (r) {
      if (!r.ok) return r.text().then(function (s) { throw new Error(s.trim() || ("HTTP " + r.status)); });
      return r.json();
    }).then(function () {
      if (mark.gone || m !== bgM) return;
      // The list read it asks for may answer 304: the row and the dock drop
      // "stopping" now, not on a later change.
      bgStopSettled(id, mark);
      if (bgSt.open) bgExecFetchList();
    }, function (err) {
      if (mark.gone || m !== bgM) return;
      bgStopSettled(id, mark);
      if (typeof noteWarn === "function") noteWarn(wsT("js.bgexec.stop.fail", (err && err.message) || "error"));
    });
  }
  function bgStopSettled(id, mark) {
    if (bgSt.stopping[id] !== mark) return;
    delete bgSt.stopping[id];
    if (bgSt.open && bgGet(id)) { bgRowsPatch([id], []); bgRenderDock(); }
  }

  // groupIds (optional) are the HUD badge group's exec ids; their rows stay
  // highlighted until the selection moves. A single-id jump clears them.
  window.wsBgExecJump = function (id, anchorEl, groupIds) {
    if (!rid || !bgbadge || bgbadge.tagName !== "BUTTON") return;
    var target = String(id || "");
    if (!target) return;
    bgPendingSel = target;
    bgPendingGroup = Array.isArray(groupIds) ? groupIds.map(String) : [];
    bgJumpAnchor = anchorEl && anchorEl.isConnected ? anchorEl : null;
    if (!bgSt.open) {
      bgExecOpenPop();
      return;
    }
    if (!bgSt.loading && bgGet(target)) {
      bgPendingSel = "";
      bgSelectJob(target, true);
      return;
    }
    bgExecFetchList();
  };

  if (bgbadge && bgbadge.tagName === "BUTTON") {
    bgbadge.addEventListener("click", function () {
      bgExecToggle();
    });
    doc.addEventListener("click", function (e) {
      var btn = e.target && e.target.closest ? e.target.closest("[data-bg-exec-jump]") : null;
      if (!btn || btn.hidden) return;
      var id = btn.getAttribute("data-bg-exec-jump");
      if (!id) return;
      e.preventDefault();
      window.wsBgExecJump(id, btn);
    });
    doc.addEventListener("toggle", function (e) {
      var el = e.target;
      if (!el || !el.matches || !el.matches("details.exec-notice[data-exec-id]") || !el.open) return;
      if (!bgSt.open) return;
      // Opened while the list loads: the accepted list marks every open notice.
      if (bgSt.loading || bgListRequest) { bgNoticeSweep = true; return; }
      var id = el.getAttribute("data-exec-id");
      if (id) bgNoticeMark(el, !bgGet(id));
    }, true);
  }
  // A visible page re-arms the HUD badges' 1m timer and reads a list a hidden
  // page skipped; hiding cancels the timer.
  function bgXkVis() {
    if (bgListFailed && !bgPageHidden()) { bgListFailed = false; bgListDirty = true; }
    if (hudXk) hudXk.sync();
    bgXkPull();
  }
  doc.addEventListener("visibilitychange", bgXkVis);
  doc.addEventListener("ws-page-visibility", bgXkVis);
  bgXkPull();
  // A swap (dashboard-session-swap.js) closes the monitor on the old
  // session's jobs; the next session's open reads its own.
  if (typeof onSessionReset === "function") onSessionReset(function () {
    bgExecClose(false);
    // A closed-popup read for the HUD badges must not land on the next session.
    bgAbortList();
    bgListDirty = true; bgListFailed = false;
    if (bgM) bgM.resetSession();
    bgM = null;
    bgXkFed = false;
    bgRows.forEach(function (row, id) { bgTickUntrack(row, id); if (row && row.remove) row.remove(); });
    bgRows = new Map();
    bgClock = new Map(); bgAgeNodes = new Map();
    if (bgAgeSched) bgAgeSched.clear();
    // The old session's stops, group, jump and dock action end with it.
    bgStopRetireAll();
    bgSt.stopping = Object.create(null);
    bgSetGroup([]); bgPendingGroup = null; bgGroupScroll = false; bgPendingSel = "";
    bgDockRetire(true);
    bgNoticeSweep = true;
    if (bgListDivider) bgListDivider.remove();
    bgSt.canControl = false;
    bgSt.selId = ""; bgSt.rev = -1; bgSt.loading = bgSt.error = false; bgSt.follow = true;
    bgSt.selfRunning = bgSt.descRunning = bgSt.totalRunning = bgSt.totalFinished = 0;
  });
