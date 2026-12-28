  // --- outbox -------------------------------------------------------------------
  // Only an acknowledged POST gets a held bubble. Restored deliveries stay
  // in the composer until the user chooses to send or discard each one.
  var outbox = [], outboxPosting = false, outboxRows = null, recoveredRows = null, deliverySequence = 0, OUTBOX_LINGER = 30000, OUTBOX_WAIT = 30000, OUTBOX_ROUTER_WAIT = 305000;
  function outboxUnsent() { return outbox.some(function (m) { return !m.acked; }); }
  function outboxInFlight() { return outbox.some(function (m) { return !m.acked && !m.paused; }); }
  // A batch (sends the session read in one turn) carries its key on its
  // .user-batch wrapper; the bubbles inside it carry none.
  function lastUserEntry() {
    var us = q("#r-entries .msg.user[data-entry], #r-entries .user-batch[data-entry]");
    return us.length ? us[us.length - 1].getAttribute("data-entry") : "";
  }
  // heldAct is a copy of the server held bubble's steer or cancel button
  // (kind) for id, cloned from the composer's heldacts template; none on a
  // page without one.
  function heldAct(kind, id) {
    var tpl = doc.querySelector("#heldacts"), b = tpl && tpl.content.querySelector("[data-" + kind + "]");
    if (!b) return null;
    b = b.cloneNode(true);
    b.setAttribute("data-" + kind, id);
    return b;
  }
  function ucmdUnescapeXml(text) {
    var entities = { "&#91;": "[", "&lt;": "<", "&gt;": ">", "&quot;": '"', "&apos;": "'", "&#39;": "'", "&amp;": "&" };
    return String(text || "").replace(/&#91;|&lt;|&gt;|&quot;|&apos;|&#39;|&amp;/g, function (s) { return entities[s]; });
  }
  // parseUcmdAddBlock mirrors wsinbox.parseUserCommandAdd: the request text of
  // a <ws:ucmd-add> block (the agent-facing guidance is never shown).
  function parseUcmdAddBlock(norm) {
    var open = '<ws:ucmd-add scope="worktree" tool="session.register_user_command">';
    var firstNL = norm.indexOf("\n");
    if (firstNL < 0 || norm.slice(0, firstNL) !== open || norm.slice(-15) !== "\n</ws:ucmd-add>") return null;
    var body = norm.slice(firstNL + 1, -14).trim();
    if (body.indexOf("<request>") !== 0) return null;
    var end = body.indexOf("</request>");
    if (end < 0) return null;
    var req = body.slice(9, end), rest = body.slice(end + 10).trim();
    if (rest.indexOf("<attachments>") === 0) {
      var ae = rest.indexOf("</attachments>");
      if (ae < 0) return null;
      rest = rest.slice(ae + 14).trim();
    }
    if (rest.indexOf("<mcp-guidance>") !== 0 || rest.slice(-15) !== "</mcp-guidance>") return null;
    if (req.indexOf("<") >= 0 || !req.trim()) return null;
    return { add: true, request: ucmdUnescapeXml(req), label: "", cmd: "", cwd: "", prompt: "", edited: false };
  }
  function parseUcmdBlock(raw) {
    var norm = String(raw || "").replace(/\r\n/g, "\n");
    if (norm.indexOf("<ws:ucmd-add") === 0) return parseUcmdAddBlock(norm);
    if (norm.indexOf("<ws:ucmd") !== 0 || norm.slice(-11) !== "\n</ws:ucmd>") return null;
    var firstNL = norm.indexOf("\n");
    if (firstNL < 0 || norm.charAt(firstNL - 1) !== ">") return null;
    var attrStr = norm.slice(8, firstNL - 1), label = "", edited = false, seenLabel = false, seenEdited = false;
    while (attrStr) {
      if (attrStr.charAt(0) !== " ") return null;
      attrStr = attrStr.slice(1);
      var am = /^([a-z]+)="([^"<]*)"/.exec(attrStr);
      if (!am) return null;
      if (am[1] === "label") {
        if (seenLabel) return null;
        seenLabel = true;
        label = ucmdUnescapeXml(am[2]);
      } else if (am[1] === "edited") {
        if (seenEdited || am[2] !== "true") return null;
        seenEdited = true;
        edited = true;
      } else {
        return null;
      }
      attrStr = attrStr.slice(am[0].length);
    }
    var body = norm.slice(firstNL + 1, -11);
    var cmdIdx = body.indexOf("<cmd");
    if (cmdIdx < 0) return null;
    if (cmdIdx > 0) {
      var lead = body.slice(0, cmdIdx);
      if (lead.charAt(lead.length - 1) !== "\n" || lead.indexOf("<") >= 0) return null;
    }
    var rest = body.slice(cmdIdx), cm = /^<cmd(?: cwd="([^"<]*)")?>/.exec(rest);
    if (!cm) return null;
    var cwd = cm[1] ? ucmdUnescapeXml(cm[1]) : "";
    rest = rest.slice(cm[0].length);
    var cmdEnd = rest.indexOf("</cmd>");
    if (cmdEnd < 0 || rest.slice(0, cmdEnd).indexOf("<") >= 0) return null;
    var cmd = ucmdUnescapeXml(rest.slice(0, cmdEnd));
    if (!cmd.trim()) return null;
    var tail = rest.slice(cmdEnd + 6), prompt = "";
    if (tail) {
      if (tail.indexOf("\n<prompt>") !== 0 || tail.slice(-9) !== "</prompt>") return null;
      var pBody = tail.slice(9, -9);
      if (pBody.indexOf("<") >= 0) return null;
      prompt = ucmdUnescapeXml(pBody);
    }
    return { label: label, edited: edited, cwd: cwd, cmd: cmd, prompt: prompt };
  }
  function splitUcmdParts(text) {
    if (!text || text.indexOf("<ws:ucmd") < 0) return [{ text: text || "" }];
    var tags = [], depth = 0, pos = 0;
    while (pos < text.length) {
      var start = text.indexOf("<", pos);
      if (start < 0) break;
      var opaqueEnd = window.WsCapsules.skipAttachment(text, start);
      if (opaqueEnd > start) { pos = opaqueEnd; continue; }
      var body = text.slice(start);
      var term = body.indexOf("<!--") === 0 ? "-->" : body.indexOf("<![CDATA[") === 0 ? "]]>" : body.indexOf("<?") === 0 ? "?>" : "";
      if (!term && body.indexOf("<!") === 0) break;
      if (term) {
        var stop = body.indexOf(term);
        if (stop < 0) break;
        pos = start + stop + term.length; continue;
      }
      var candidate = /^<\/?ws:ucmd(?:-add)?(?:[^A-Za-z0-9_.:-]|$)/.test(body), quote = "", end = start + 1;
      for (; end < text.length; end++) {
        var ch = text.charAt(end);
        if (quote) { if (ch === quote) quote = ""; continue; }
        if (ch === '"' || ch === "'") quote = ch;
        else if (ch === ">" || ch === "<") break;
      }
      if (end === text.length || text.charAt(end) !== ">") {
        if (candidate) { tags.push([start, text.length]); break; }
        if (depth > 0) break;
        pos = start + 1; continue;
      }
      pos = end + 1;
      if (candidate) {
        tags.push([start, pos]);
        if (text.charAt(start + 1) !== "/") depth++;
        else if (depth > 0) depth--;
      }
    }
    var parts = [], last = 0;
    for (var i = 0; i < tags.length; i++) {
      var s = tags[i][0];
      if (text.charAt(s + 1) === "/") continue;
      if (s > last) parts.push({ text: text.slice(last, s) });
      var d = 1, e = text.length;
      for (i++; i < tags.length; i++) {
        d += text.charAt(tags[i][0] + 1) === "/" ? -1 : 1;
        if (!d) { e = tags[i][1]; break; }
      }
      var raw = text.slice(s, e);
      var cmd = (s === 0 || text.charAt(s - 1) === "\n") && (e === text.length || /^\r?\n/.test(text.slice(e))) ? parseUcmdBlock(raw) : null;
      if (cmd) parts.push({ text: raw, ucmd: cmd });
      else parts.push({ text: raw });
      last = e;
    }
    if (last < text.length) parts.push({ text: text.slice(last) });
    return parts;
  }
  function formatUcmdPreview(text) {
    if (!text || text.indexOf("<ws:ucmd") < 0) return text || "";
    var out = [];
    splitUcmdParts(text).forEach(function (p) {
      if (p.ucmd && p.ucmd.add) {
        out.push(p.ucmd.request.replace(/\s+/g, " ").trim());
      } else if (p.ucmd) {
        var cmdLine = p.ucmd.cmd.replace(/\s+/g, " ").trim();
        if (p.ucmd.label && cmdLine) out.push("[" + p.ucmd.label + "] " + cmdLine);
        else if (cmdLine) out.push(cmdLine);
        else if (p.ucmd.label) out.push("[" + p.ucmd.label + "]");
      } else if (p.text && p.text.trim()) {
        out.push(p.text.trim());
      }
    });
    return out.join(" ");
  }
  function outboxText(m) {
    var s = typeof stripTextBlocks === "function" ? stripTextBlocks(m.back.text || "").text : (typeof stripTextRefs === "function" ? stripTextRefs(m.back.text || "").text : (m.back.text || ""));
    return formatUcmdPreview(s);
  }
  function outboxActionText(m) {
    return (m.back.stagedActions || []).map(function (a) {
      return (a.on ? wsT("js.wb.stamp.on") : wsT("js.wb.stamp.off")) + " · " + (a.title || a.topic);
    }).join(" · ");
  }
  // outboxRow is an unanswered send's place in the composer: its text on
  // one line, or its image markers or staged actions when it has no text, and
  // its cancel.
  function outboxRow(m) {
    var el = doc.createElement("div"), spin = animationSpinBlocks(), text = doc.createElement("span"), cancel = heldAct("cancel", "");
    el.className = "d-outbox-row";
    text.className = "d-outbox-text";
    text.textContent = outboxText(m) || outboxAttachmentSummary(m) || outboxActionText(m);
    el.appendChild(spin);
    el.appendChild(text);
    if (cancel) {
      cancel.addEventListener("click", function () { outboxCancel(m); });
      el.appendChild(cancel);
    }
    return el;
  }
  function outboxShowRows() {
    var row = ctext.closest && ctext.closest(".crow");
    if (!outboxRows && row) {
      outboxRows = doc.createElement("div");
      outboxRows.className = "d-outbox";
      outboxRows.setAttribute("aria-busy", "true");
      row.parentNode.insertBefore(outboxRows, row);
    }
    if (!outboxRows) return;
    outboxRouteSweep();
    outbox.forEach(function (m) { if (!m.acked && !m.paused && !m.cancel && m.row.parentNode !== outboxRows) outboxRows.appendChild(m.row); });
    outboxRowsRefresh();
  }
  function outboxRowsRefresh() {
    if (outboxRows) outboxRows.hidden = !Array.prototype.some.call(outboxRows.children, function (el) { return !el.classList.contains("d-outbox-row--routing-hidden"); });
  }
  function outboxUnrow(m) {
    outboxRouteClear(m);
    if (m.row.parentNode) m.row.parentNode.removeChild(m.row);
    outboxRowsRefresh();
  }
  // A router-eligible POST in flight shows a dock provisional card instead of
  // its outbox row. Hiding is fail-open: without a usable routerStack the
  // row stays visible. The captured id is the only id ever cleared.
  function outboxRouteSet(m) {
    if (typeof routerStack === "undefined" || !routerStack || typeof routerStack.setProvisional !== "function") return;
    m.routingInFlight = true;
    m.provisionalID = m.recoveryID;
    m.row.classList.add("d-outbox-row--routing-hidden");
    var pid = m.provisionalID;
    routerStack.setProvisional({ id: pid, summary: outboxText(m), startedAt: Date.now(), cancel: function () { outboxCancel(m); }, dropped: function () { if (m.provisionalID === pid) outboxRouteUnhide(m); } });
    outboxRowsRefresh();
  }
  // Only restores the row; the stack already dropped (or will clear) the card.
  function outboxRouteUnhide(m) {
    if (!m.routingInFlight) return;
    m.routingInFlight = false;
    m.row.classList.remove("d-outbox-row--routing-hidden");
    outboxRowsRefresh();
  }
  function outboxRouteClear(m) {
    if (!m.routingInFlight) return;
    outboxRouteUnhide(m);
    if (typeof routerStack !== "undefined" && routerStack && typeof routerStack.clearProvisional === "function") routerStack.clearProvisional(m.provisionalID);
  }
  function outboxRouteSweep() {
    outbox.forEach(function (m) {
      if (m.routingInFlight && (m.recoveryState !== "posting" || m.acked || m.paused || m.cancel)) outboxRouteClear(m);
    });
  }
  function nextDeliveryID() {
    return Date.now().toString(36) + "-" + Math.random().toString(36).slice(2) + "-" + ++deliverySequence;
  }
  function outboxAdd(m) {
    m.recoveryID = nextDeliveryID();
    m.recoveryState = "queued";
    m.row = outboxRow(m);
    outbox.push(m);
    outboxShowRows();
    followConvo();
    if (outboxPosting) saveDraft();
    else outboxPump();
  }
  function restoreDeliveries(deliveries) {
    if (!ctext || !deliveries.length) return;
    deliveries.forEach(function (m) {
      m.pics = (m.pics || []).map(loadDraftImage);
      m.pics.forEach(function (p) { imgSeq = Math.max(imgSeq, p.n); });
      m.tfiles = (m.tfiles || []).map(loadDraftTextFile);
      m.tfiles.forEach(function (f) {
        if (f.binary) binSeq = Math.max(binSeq, f.n);
        else txtSeq = Math.max(txtSeq, f.n);
      });
      outbox.push({ id: m.entryID, recoveryID: m.id, recoveryState: m.state, body: m.body,
        pics: m.pics, tfiles: m.tfiles, back: m.back, own: [], user: lastUserEntry(), paused: true, recoveryRestored: true, recoveryCommitted: true, row: outboxRow(m) });
    });
    showRecoveredDeliveries();
  }
  function showRecoveredDeliveries() {
    outboxRouteSweep();
    var paused = outbox.filter(function (m) { return m.paused && !m.skewCancelling; });
    if (!recoveredRows && !paused.length) return;
    if (!recoveredRows) {
      var row = ctext.closest(".crow");
      if (!row) return;
      recoveredRows = doc.createElement("div");
      recoveredRows.className = "d-outbox d-outbox-recovery";
      row.parentNode.insertBefore(recoveredRows, row);
    }
    recoveredRows.replaceChildren();
    recoveredRows.hidden = !paused.length;
    paused.forEach(function (m) {
      var row = doc.createElement("div"), title = doc.createElement("strong"), text = doc.createElement("span");
      row.className = "d-outbox-row";
      title.textContent = wsT(m.recoveryState === "queued" ? "js.delivery.unsent" : "js.delivery.unknown");
      text.className = "d-outbox-text";
      text.textContent = outboxText(m) || outboxAttachmentSummary(m) ||
        (m.back.chips || []).map(function (c) { return c.note || c.answer || c.id; }).join(" · ") ||
        (m.back.topics || []).map(function (n) { return n.note || n.topic; }).join(" · ") || outboxActionText(m);
      row.append(title, text);
      function action(label, click) {
        var button = doc.createElement("button");
        button.type = "button";
        button.textContent = wsT(label);
        button.addEventListener("click", click);
        row.appendChild(button);
      }
      action(m.recoveryState === "queued" ? "js.delivery.send" : "js.delivery.resend", async function () {
        if (!m.paused || outbox.indexOf(m) < 0) return;
        if (m.recoveryState !== "queued" && !await window.wsConfirm(wsT("js.delivery.confirm"), {
          accept: wsT("js.delivery.resend"), opener: doc.activeElement
        })) return;
        if (!m.paused || outbox.indexOf(m) < 0) return;
        // A retrying autosave may already have acquired this renderer's
        // proposed ID while the paused controls were open. Reuse it until
        // a POST actually started; a response with unknown outcome still
        // requires a new explicit claim.
        var acquiredUnsent = m.recoveryClaimed && !m.sent;
        m.paused = false;
        m.cancel = false;
        m.sent = false;
        if (m.recoveryState !== "queued" && !m.recoveryClaim && !acquiredUnsent) {
          m.recoveryClaim = m.recoveryID; m.recoveryID = nextDeliveryID();
        }
        m.user = lastUserEntry();
        showRecoveredDeliveries();
        outboxShowRows();
        outboxPump();
        ctext.focus();
      });
      action("js.delivery.discard", function () {
        if (!m.paused || outbox.indexOf(m) < 0) return;
        outboxDrop(m);
        showRecoveredDeliveries();
        saveDraft();
        ctext.focus();
      });
      recoveredRows.appendChild(row);
    });
  }
  function pauseDeliveries(m, state) {
    cancelComposerFlush();
    m.recoveryState = state;
    outbox.forEach(function (entry) {
      if (entry.acked) return;
      entry.paused = true;
      outboxUnrow(entry);
    });
    showRecoveredDeliveries();
    saveDraft();
  }
  function prepareDelivery(m, submit, fail) {
    var files = m.tfiles || [];
    if ((files.length || m.body.textFileRefs || m.body.fileRefs) && assetsSkewed) {
      fail(false, wsT(m.body.fileRefs || files.some(function (f) { return f.binary; }) ? "js.binfile.skew.reload" : "js.textfile.skew.reload"));
      return;
    }
    var uploads = m.pics.filter(function (p) { return !p.ref; });
    var pending = files.filter(function (f) { return !f.ref; });
    if (!uploads.length && !pending.length) { submit(m.body); return; }
    Promise.all([
      Promise.all(uploads.map(async function (p) {
        return { name: p.name, data: p.data === null ? await imageData(p.blob) : p.data, n: p.n };
      })),
      Promise.all(pending.map(async function (f) {
        return { name: f.name || "", data: await textFileBase64(f.blob), n: f.n };
      }))
    ]).then(function (res) {
      var patch = {};
      if (res[0].length) patch.images = res[0];
      res[1].forEach(function (file, i) {
        var key = pending[i].binary ? "files" : "textFiles";
        if (!patch[key]) patch[key] = [];
        patch[key].push(file);
      });
      submit(Object.assign({}, m.body, patch));
    }, function () { fail(false, wsT("js.send.reading")); });
  }
  function persistOutbox(done) { saveDraft().then(done); }
  function outboxPump() {
    if (outboxPosting || draftDetached) return;
    var m = outbox.find(function (x) { return !x.acked && !x.paused; });
    if (!m) { pumpComposerFlush(); return; }
    outboxPosting = true;
    var previous = m.recoveryState, settled = false, wait = null, postingOutbox = outbox;
    function current() { return !draftDetached && outbox === postingOutbox; }
    m.recoveryState = "posting";
    m.cancelPreparation = function () {
      settled = true;
      if (!current()) return;
      outboxPosting = false;
      outboxPump();
    };
    function settle(ok, res, unknown) {
      if (settled) return;
      outboxRouteClear(m);
      if (!current()) return;
      settled = true;
      clearTimeout(wait);
      outboxPosting = false;
      if (unknown || !ok && previous !== "queued") {
        pauseDeliveries(m, "unknown");
        if (!unknown) noteWarn(wsT("js.send.fail", res));
        return;
      }
      if (!ok) { outboxFail(res); return; }
      if (!res || typeof res.id !== "string" || !/^[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[0-9a-f]{8}$/.test(res.id)) {
        pauseDeliveries(m, "unknown");
        return;
      }
      if (res.routed === true) {
        // The auxiliary slot owns this ID. There is no Lead inbox entry
        // to echo, promote, or cancel even if cancel raced the response.
        outboxUnrow(m);
        outboxDrop(m);
        releaseTopics(m);
        if (typeof composerFlush !== "undefined" && composerFlush && (typeof rid === "undefined" || composerFlush.rid === rid)) {
          composerFlush.routed = true;
          composerFlush.heldBefore = composerFlush.steerFallback;
        }
        saveDraft();
        outboxPump();
        return;
      }
      var files = m.tfiles || [], binary = files.filter(function (f) { return f.binary; }).length;
      var missing = binary > 0 && res.files !== binary;
      if (missing || files.length > binary && res.textFiles !== files.length - binary) {
        cancelSkewedFileEntry(m, res.id, missing);
        return;
      }
      outboxAcked(m, res.id, res.steered);
      outboxPump();
    }
    persistOutbox(function (saved) {
      if (settled || !current()) return;
      if (m.recoveryConflict) { loseClaim(); return; }
      if (!saved) {
        outboxPosting = false;
        pauseDeliveries(m, previous);
        noteWarn(wsT("js.delivery.savefailed"));
        return;
      }
      prepareDelivery(m, function (body) {
        if (settled || !current()) return;
        function submit() {
          if (settled || !current()) return;
          // A reload can become necessary during encoding or the claim check.
          if ((body.files || body.fileRefs || body.textFiles || body.textFileRefs) && assetsSkewed) {
            settle(false, wsT(body.files || body.fileRefs ? "js.binfile.skew.reload" : "js.textfile.skew.reload"));
            return;
          }
          m.sent = true;
          m.live = doc.querySelector("#r-convlive .clive");
          // Compute pre-router eligibility once before arming the watchdog so
          // the 305s cold-start window and X-WS-Router header share one verdict.
          var routerEligible = preRouterEligible(body);
          wait = setTimeout(function () { settle(false, wsT("js.post.unreachable"), true); }, routerEligible ? OUTBOX_ROUTER_WAIT : OUTBOX_WAIT);
          if (routerEligible) outboxRouteSet(m);
          post("message", body, settle, routerEligible);
        }
        if (!m.recoveryClaimed && !(m.recoveryRestored && previous === "queued")) { submit(); return; }
        // Encoding uploads can yield. Recheck the acquired ID only
        // at final submission, even if the draft save used its no-op cache.
        verifyRecoveryClaim(m).then(function (owned) {
          if (settled || !current()) return;
          if (!owned) { m.recoveryConflict = true; loseClaim(); return; }
          submit();
        }, function () {
          if (settled || !current()) return;
          outboxPosting = false;
          pauseDeliveries(m, previous);
          noteWarn(wsT("js.delivery.savefailed"));
        });
      }, settle);
    });
    function loseClaim() {
      outboxUnrow(m);
      outboxDrop(m);
      releaseTopics(m);
      saveDraft();
      m.cancelPreparation();
    }
  }
  function outboxAcked(m, id, steered) {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("composer", "outboxAcked") : null;
    try {
      m.acked = true;
      m.id = id;
      m.steered = steered === true;
      m.steerDeclined = !!(m.body && m.body.steer && steered === false);
      m.at = Date.now();
      if (typeof composerFlush !== "undefined" && composerFlush && (typeof rid === "undefined" || composerFlush.rid === rid)) {
        if (m.body && m.body.steer) {
          if (steered === false) composerFlush.steerDeclined = true;
          else if (m.steered) composerFlush.steerSent = true;
          else composerFlush.steerFallback = true;
        } else {
          composerFlush.steerFallback = true;
        }
      }
      outboxUnrow(m);
      if (m.body.command) outboxDrop(m);
      else {
        var live = doc.querySelector("#r-convlive .clive");
        // A replacement empty live region already reflects an authoritative
        // render; do not resurrect the held message after that render.
        var emptyRender = m.live && live && m.live !== live && !Array.prototype.some.call(live.children, function (el) { return el.classList.contains("held"); });
        if (lastUserEntry() !== m.user || emptyRender) outboxDrop(m);
        else {
          m.el = outboxBubble(m);
          m.lingerTimer = setTimeout(function () { outboxDrop(m); }, OUTBOX_LINGER);
        }
        if (typeof boardScheduleFlushViewed === "function") boardScheduleFlushViewed();
        else if (typeof requestAnimationFrame === "function") {
          if (!outboxAcked._flushRaf) {
            outboxAcked._flushRaf = requestAnimationFrame(function () {
              outboxAcked._flushRaf = 0;
              boardFlushViewed(false);
            });
          }
        } else {
          boardFlushViewed(false);
        }
      }
      // A fresh draft numbers its images from 1 again once nothing, sent or
      // not, could name a number.
      if (!outboxUnsent() && !imgs.length && !(typeof textRefs !== "undefined" && textRefs.length) && !textFiles.length && !binFiles.length && !ctext.value && !chipList().length && !topicNotes().length) {
        imgSeq = 0;
        txtSeq = binSeq = 0;
      }
      saveDraft();
      outboxSync();
      followConvo();
      if (m.cancel) cancelEntry(id, function () { m.cancel = false; outboxSync(); followConvo(); });
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  function outboxDrop(m) {
    var i = outbox.indexOf(m);
    if (i < 0) return;
    outbox.splice(i, 1);
    clearTimeout(m.lingerTimer);
    if (m.el && m.el.parentNode) {
      m.el.parentNode.removeChild(m.el);
      if (m.back?.stagedActions?.length) outboxSync.syncStamps?.();
    }
    m.pics.forEach(function (p) { if (imgs.indexOf(p) < 0 && imgTrash[p.n] !== p) release(p); });
  }
  function outboxFail(res) {
    cancelComposerFlush();
    var saved = outboxReturn(outbox.filter(function (m) { return !m.acked && !m.paused; }));
    noteWarn(wsT("js.send.fail", res));
    if (res === "board-replaced") {
      // Preserve returned text; boardDraft strips stale IDs after reload.
      saved.then(function (ok) { if (ok && !draftDetached) window.location.reload(); });
    }
  }
  function releaseTopics(m) {
    m.own.forEach(function (k) { if (!outbox.some(function (o) { return o.own.indexOf(k) >= 0; })) delete boardOwn[k]; });
  }
  function cancelSkewedFileEntry(m, id, binary) {
    cancelComposerFlush();
    var originRid = typeof rid === "undefined" ? null : rid;
    var url = originRid === null ? "cancel" : "/s/" + originRid + "/cancel";
    m.id = id;
    m.skewCancelling = true;
    m.paused = true;
    m.recoveryState = "unknown";
    saveDraft();
    post(url, { id: id }, function (ok, res) {
      m.skewCancelling = false;
      if (outbox.indexOf(m) < 0) return;
      if (!ok) {
        outboxUnrow(m);
        showRecoveredDeliveries();
        saveDraft();
        noteWarn(wsT("js.cancel.fail", res));
        outboxPump();
        return;
      }
      outboxReturn([m]);
      if (!outbox.includes(m)) noteWarn(wsT(binary ? "js.binfile.skew.missing" : "js.textfile.skew.missing"));
      outboxPump();
    });
  }
  function outboxReturn(back) {
    var previous = imgs.length;
    var restored = restoreHeld(back.map(function (m) {
      m.pics.forEach(function (p) { if (imgs.indexOf(p) < 0) imgs.push(p); });
      // Keep provenance on the restore copy only. Even a text-only send
      // can quote a valid file tag for this session.
      var files = m.tfiles || [];
      return Object.assign({}, m.back, {
        fromOutbox: true,
        textFiles: files.filter(function (f) { return !f.binary; }),
        binFiles: files.filter(function (f) { return f.binary; })
      });
    }));
    if (restored === false) {
      imgs.length = previous;
      back.forEach(function (m) {
        m.paused = true;
        m.recoveryState = "queued";
        outboxUnrow(m);
      });
      showRecoveredDeliveries();
    } else {
      back.forEach(function (m) {
        var idx = outbox.indexOf(m);
        if (idx >= 0) outbox.splice(idx, 1);
        outboxUnrow(m);
        releaseTopics(m);
      });
    }
    return Promise.resolve(saveDraft());
  }
  function outboxCancel(m) {
    cancelComposerFlush();
    if (m.acked || m.cancel || outbox.indexOf(m) < 0) return;
    if (m.sent) { m.cancel = true; outboxUnrow(m); return; }
    outboxReturn([m]);
    if (m.cancelPreparation) m.cancelPreparation();
    if (!outbox.includes(m)) noteOk(wsT("js.cancel.ok"));
    ctext.focus();
  }
  function cancelEntry(id, failed) {
    var originRid = typeof rid === "undefined" ? null : rid;
    var originals = cancelOriginals(originRid);
    var epoch = typeof composerInputEpoch === "undefined" ? null : composerInputEpoch;
    post(originRid === null ? "cancel" : "/s/" + originRid + "/cancel", { id: id }, trackCancelResponse(function (ok, res) {
      if ((originRid !== null && originRid !== rid) || (epoch !== null && epoch !== composerInputEpoch) || cancelRestoreBooted === false) {
        if (ok) queueCancelRestore(originRid, id, res, originals);
        return;
      }
      if (!ok) { failed(); noteWarn(wsT("js.cancel.fail", res)); return; }
      if (hasWindowCapture(res)) {
        queueCancelRestore(originRid, id, res, originals);
        outbox.filter(function (m) { return m.acked && m.id === id; }).forEach(outboxDrop);
        return;
      }
      outbox.filter(function (m) { return m.acked && m.id === id; }).forEach(outboxDrop);
      if (restoreHeld([res]) === false) { queueCancelRestore(originRid, id, res, originals); return; }
      noteOk(wsT("js.cancel.ok"));
      ctext.focus();
    }));
  }
  function outboxAdoptSteered(oldID, newID) {
    outbox.filter(function (m) { return m.acked && m.id === oldID; }).forEach(function (m) {
      if (typeof newID !== "string" || !newID) { outboxDrop(m); return; }
      m.id = newID;
      if (m.el) {
        m.el.setAttribute("data-entry", newID);
        var cancel = m.el.querySelector("[data-cancel]");
        if (cancel) cancel.setAttribute("data-cancel", newID);
        var steer = m.el.querySelector("[data-steer]");
        if (steer) steer.parentNode.removeChild(steer);
      }
    });
    outboxSync();
  }
  function outboxSync() {
    var shown = outbox.filter(function (m) { return m.acked; });
    if (!shown.length) { outboxSync.syncStamps?.(); return; }
    var c = doc.querySelector("#r-convlive .clive"), kids = c ? Array.prototype.slice.call(c.children) : [];
    var user = lastUserEntry(), now = Date.now();
    var held = function (m) {
      return m.id && kids.some(function (k) {
        return k !== m.el && k.classList.contains("held") &&
          (k.getAttribute("data-entry") === m.id || k.getAttribute("data-steered-from") === m.id);
      });
    };
    shown = shown.filter(function (m) {
      if (user === m.user && now - m.at <= OUTBOX_LINGER && !held(m)) return true;
      outboxDrop(m);
      return false;
    });
    if (!c) return;
    // A bubble whose cancel is out stays hidden (outboxAcked).
    shown = shown.filter(function (m) { return !m.cancel; });
    var at = kids.filter(function (k) { return k.classList.contains("sentdata"); })[0] || null;
    if (shown.some(function (m) { return m.el.parentNode !== c; })) shown.forEach(function (m) { c.insertBefore(m.el, at); });
    outboxSync.syncStamps?.();
  }
