  function ucmdSyncEmpty() {
    if (!ucmdEmptyEl || !ucmdListEl) return;
    var empty = !ucmdList.length;
    ucmdEmptyEl.hidden = !empty || ucmdAdding;
    ucmdListEl.hidden = empty;
  }

  // ucmdSaved is a field's stored value as its editor shows it before any
  // edit; a command without a label shows (and renames from) its id.
  function ucmdSaved(c, field) {
    if (field === "label") return c.label || c.id || "";
    return c[field] || "";
  }
  // ucmdEffective is a command's Permanent Edit draft over its stored fields.
  // It feeds Save and the drawer; ▶ / ↗ never read it (see ucmdHoldPlan).
  function ucmdEffective(c) {
    var draft = ucmdDrafts[ucmdKey(c)] || {};
    var out = {};
    UCMD_FIELDS.forEach(function (f) {
      out[f] = draft[f] === undefined ? ucmdSaved(c, f) : draft[f];
      out[f + "Dirty"] = out[f] !== ucmdSaved(c, f);
    });
    out.saveDirty = UCMD_FIELDS.some(function (f) { return out[f + "Dirty"]; });
    return out;
  }
  // ucmdInstEff is the open Instance Mode draft of command c against its stored
  // line and prompt as the drawer shows them.
  function ucmdInstEff(c) {
    var a = ucmdInst && ucmdInst.key === ucmdKey(c) ? ucmdInst : null;
    var line = a ? a.line : ucmdEditorValue(c.line || "", true);
    var prompt = a ? a.prompt : ucmdEditorValue(c.prompt || "", true);
    var lineDirty = line !== ucmdEditorValue(c.line || "", true);
    var prDirty = prompt !== ucmdEditorValue(c.prompt || "", true);
    return { line: line, prompt: prompt, lineDirty: lineDirty, prDirty: prDirty, dirty: lineDirty || prDirty, persist: !!(a && a.persist) && (lineDirty || prDirty) };
  }
  function ucmdInstOpen(key) {
    return !!(ucmdDrawer && ucmdDrawer.kind === "inst" && ucmdDrawer.key === key && ucmdInst && ucmdInst.key === key);
  }

  // ucmdHoldPlan decides what a ▶ / ↗ hold dispatches. With the row's Instance
  // Mode drawer closed (or its Permanent Edit drawer open) it is the saved
  // template; with the Instance Mode drawer open it is the edited instance.
  // sig changes whenever the payload would, so an edit during a hold cancels it.
  function ucmdHoldPlan(c, act) {
    var key = ucmdKey(c), inst = act !== "del" && ucmdInstOpen(key);
    var plan = { act: act, mode: inst ? "inst" : "tpl", sub: inst ? "i" + act : act };
    if (act === "del") { plan.sig = ""; return plan; }
    var ie = inst ? ucmdInstEff(c) : null;
    plan.line = inst ? ie.line : c.line || "";
    plan.prompt = inst ? ie.prompt : c.prompt || "";
    plan.edited = !!(ie && ie.dirty);
    plan.lineDirty = !!(ie && ie.lineDirty);
    // Template write-back of an instance edit: /run carries it as persist (+
    // line, prompt); ask sends first and then PUTs the same fields.
    plan.persist = null;
    if (ie && ie.persist) {
      plan.persist = {};
      if (ie.lineDirty) plan.persist.line = ie.line;
      if (ie.prDirty) plan.persist.prompt = ie.prompt;
    }
    if (act === "run") {
      plan.payload = {};
      if (plan.lineDirty) plan.payload.line = plan.line;
      if (plan.persist) {
        plan.payload.persist = true;
        if (plan.persist.prompt !== undefined) plan.payload.prompt = plan.persist.prompt;
      }
      plan.sig = JSON.stringify(plan.payload) + "|" + plan.line;
    } else {
      plan.text = ucmdAskText(c, plan);
      plan.sig = plan.text + "|" + JSON.stringify(plan.persist);
    }
    return plan;
  }

  function ucmdHoldCurrent(hold) {
    var c = ucmdByKey[hold.key];
    if (!c || c.revision !== hold.command.revision || ucmdBusy[hold.key]) return false;
    if (hold.act === "del") return true;
    return ucmdHoldPlan(c, hold.act).sig === hold.plan.sig && c.cwd === hold.command.cwd;
  }

  function ucmdCheckHold() {
    if (ucmdHold && !ucmdHoldCurrent(ucmdHold)) ucmdHoldControl.cancel();
  }

  // Editors normalize line endings for display. Keep untouched fields in the
  // stored representation and record only individual fields the user changed.
  function ucmdEditorValue(value, multi) {
    return multi ? value.replace(/\r\n?/g, "\n") : value.replace(/[\r\n]/g, "");
  }

  function ucmdEdit(key, field, value, multi) {
    var c = ucmdByKey[key];
    if (!c || ucmdBusy[key] === "save") return;
    var draft = ucmdDrafts[key] || {};
    if (value === ucmdEditorValue(ucmdSaved(c, field), multi)) delete draft[field];
    else draft[field] = value;
    if (!UCMD_FIELDS.some(function (f) { return draft[f] !== undefined; })) delete ucmdDrafts[key];
    else ucmdDrafts[key] = draft;
    ucmdSyncDirty(key);
    ucmdCheckHold();
  }

  function ucmdRender() {
    if (!ucmdEnabled) return;
    if (ucmdDenied) {
      if (ucmdBadge) ucmdBadge.hidden = true;
      ucmdClosePopover(false);
      ucmdSyncHud();
      return;
    }
    ucmdEnsureUI();
    if (!ucmdBadge) return;
    ucmdBadge.hidden = false;

    var count = ucmdList.length;
    ucmdBadge.classList.toggle("is-empty", count === 0);
    ucmdBadgeCnt.textContent = count > 0 ? String(count) : "";
    var trigTitle = wsT("js.ucmd.trigger.title", String(count));
    ucmdBadge.title = trigTitle;
    ucmdBadge.setAttribute("aria-label", trigTitle);
    ucmdCountEl.textContent = wsT("js.ucmd.count", String(count));

    var seen = Object.create(null);
    ucmdByKey = Object.create(null);
    for (var i = 0; i < count; i++) {
      var c = ucmdList[i];
      var key = ucmdKey(c);
      seen[key] = true;
      ucmdByKey[key] = c;
    }
    ucmdCheckHold();
    Object.keys(ucmdDrafts).forEach(function (k) { if (!seen[k]) delete ucmdDrafts[k]; });
    Object.keys(ucmdNodes).forEach(function (k) {
      if (!seen[k]) {
        if (ucmdDrawer && ucmdDrawer.key === k) { ucmdDrawer = null; ucmdInst = null; }
        if (ucmdNodes[k].el.parentNode) ucmdNodes[k].el.parentNode.removeChild(ucmdNodes[k].el);
        delete ucmdNodes[k];
      }
    });

    // Rows are patched in place by key, so an open drawer keeps its focus and
    // unsaved draft across a list refresh.
    for (var j = 0; j < count; j++) {
      var cmd = ucmdList[j];
      var k = ucmdKey(cmd);
      var node = ucmdNodes[k];
      if (!node) {
        node = ucmdBuildCard(cmd);
        ucmdNodes[k] = node;
      }
      ucmdUpdateCard(node, cmd);
      var at = ucmdListEl.children[j];
      if (at !== node.el) {
        if (at) ucmdListEl.insertBefore(node.el, at);
        else ucmdListEl.appendChild(node.el);
      }
    }
    ucmdSyncEmpty();
    ucmdSyncHud();
  }

  // The list revision is "epoch.N.rootTag": N only grows within one daemon run
  // (epoch) and one worktree (rootTag). ucmdCompare orders rev against the one on
  // screen: -1 older, 0 equal, 1 newer, and null when they are not comparable.
  function ucmdCompare(rev) {
    if (typeof rev !== "string" || !ucmdRev) return null;
    var a = rev.split("."), b = ucmdRev.split(".");
    if (a.length < 2 || b.length < 2 || a[0] !== b[0] || a.slice(2).join(".") !== b.slice(2).join(".")) return null;
    var x = parseInt(a[1], 10), y = parseInt(b[1], 10);
    if (x !== x || y !== y) return null;
    return x < y ? -1 : x > y ? 1 : 0;
  }
  function ucmdOlder(rev) { return ucmdCompare(rev) === -1; }
  function ucmdApply(list, post) {
    if (typeof list.token === "string" && list.token && !cexecToken) cexecToken = list.token;
    var order = ucmdCompare(list.rev);
    if (post ? order !== 0 && order !== 1 : order === -1) {
      if (post) {
        ucmdRender();
        ucmdRefresh();
      }
      return;
    }
    ucmdDenied = false;
    ucmdList = list.commands || [];
    ucmdRev = typeof list.rev === "string" ? list.rev : ucmdRev;
    ucmdRender();
    if (typeof bangHistSyncBinding === "function") bangHistSyncBinding();
  }
  function ucmdRefresh() {
    if (ucmdFetching) ucmdDirty = true;
    else ucmdFetch();
  }
  function ucmdFetch() {
    if (!ucmdEnabled || ucmdFetching) return;
    if (!sessionAuxiliaryReady("user-commands", ucmdFetch, ucmdOpen)) return;
    ucmdFetching = true;
    ucmdDirty = false;
    var gen = ucmdGen;
    fetch("/s/" + rid + "/user-commands", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (r.status === 401 || r.status === 403 || r.status === 404 || r.status === 405) return { denied: true };
      if (!r.ok) return null;
      return r.json();
    }).catch(function () { return null; }).then(function (list) {
      if (gen !== ucmdGen) return;
      ucmdLoadedGen = gen;
      ucmdFetching = false;
      if (list && list.denied) {
        ucmdDenied = true;
        ucmdList = [];
        ucmdRev = "";
        ucmdRender();
        if (typeof bangHistSyncBinding === "function") bangHistSyncBinding();
      } else if (list && Array.isArray(list.commands)) {
        ucmdApply(list, false);
      }
      if (ucmdDirty) ucmdFetch();
    });
  }
  function ucmdWake(rev) {
    if (!ucmdEnabled || typeof rev !== "string" || rev === ucmdRev || ucmdOlder(rev)) return;
    ucmdRefresh();
  }

  // ucmdSend sends a mutation and answers { r, s } (s is "" for a body that
  // cannot be read). ucmdGen counts session swaps (resetSession): an answer
  // or failure for a session a swap since ended never settles, so nothing it
  // carries lands in the next session's list, attempts or busy marks.
  function ucmdSend(url, opts) {
    var gen = ucmdGen, never = function () { return new Promise(function () {}); };
    return fetch(url, opts).then(function (r) {
      return r.text().then(function (s) { return { r: r, s: s }; }, function () { return { r: r, s: "" }; });
    }).then(function (x) { return gen === ucmdGen ? x : never(); }, function (e) { if (gen === ucmdGen) throw e; return never(); });
  }
  function ucmdParseError(s, status) {
    var body = null;
    try { body = JSON.parse(s); } catch (e) { body = null; }
    var msg = (body && typeof body.error === "string" && body.error) ? body.error : (s.trim() || "HTTP " + status);
    return { body: body, msg: msg };
  }

  function ucmdCreateSubmit() {
    if (!ucmdForm || !ucmdFormSave || ucmdFormSave.disabled) return;
    var fLabel = ucmdForm.querySelector('[data-f="label"]');
    var fCwd = ucmdForm.querySelector('[data-f="cwd"]');
    var fLine = ucmdForm.querySelector('[data-f="line"]');
    var fPrompt = ucmdForm.querySelector('[data-f="prompt"]');
    var label = (fLabel.value || "").trim();
    var line = (fLine.value || "").trim();
    var cwd = (fCwd.value || "").trim();
    var prompt = fPrompt.value;
    if (!label || !line) {
      ucmdFormErr.textContent = wsT("js.ucmd.form.req");
      ucmdFormErr.hidden = false;
      (label ? fLine : fLabel).focus();
      return;
    }
    ucmdFormErr.hidden = true;
    function setSaving(on) {
      ucmdFormSave.disabled = on;
      fLabel.readOnly = fCwd.readOnly = fLine.readOnly = fPrompt.readOnly = on;
    }
    setSaving(true);
    ucmdSend("/s/" + rid + "/user-commands", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ label: label, line: line, cwd: cwd, prompt: prompt })
    }).then(function (x) {
      setSaving(false);
      var parsed = ucmdParseError(x.s, x.r.status);
      if (x.r.ok && parsed.body && Array.isArray(parsed.body.commands)) {
        fLabel.value = "";
        fCwd.value = "";
        fLine.value = "";
        fPrompt.value = "";
        if (ucmdFormLine) ucmdCodePaint(ucmdFormLine);
        ucmdSetAdding(false);
        var before = Object.assign(Object.create(null), ucmdNodes);
        ucmdApply(parsed.body, true);
        noteOk(wsT("js.ucmd.created", label));
        // The new row flashes once so it is easy to find in the list.
        var fresh = Object.keys(ucmdNodes).filter(function (k) { return !before[k]; })[0];
        if (fresh && ucmdOpen) ucmdFlash(fresh, "is-new");
        return;
      }
      ucmdFormErr.textContent = parsed.msg;
      ucmdFormErr.hidden = false;
    }, function () {
      setSaving(false);
      ucmdFormErr.textContent = wsT("js.post.unreachable");
      ucmdFormErr.hidden = false;
    });
  }

  function ucmdSave(c) {
    var key = ucmdKey(c);
    if (ucmdBusy[key]) return;
    var eff = ucmdEffective(c);
    if (!eff.line.trim()) {
      ucmdDrawerError(key, wsT("js.ucmd.save.empty"));
      noteWarn(wsT("js.ucmd.save.empty"));
      return;
    }
    if (eff.labelDirty && !eff.label.trim()) {
      ucmdDrawerError(key, wsT("js.ucmd.label.empty"));
      noteWarn(wsT("js.ucmd.label.empty"));
      return;
    }
    if (!eff.saveDirty) return;
    ucmdDrawerError(key, "");
    var patch = { source: c.source || "agent", revision: c.revision };
    if (eff.labelDirty) patch.label = eff.label.trim();
    if (eff.descriptionDirty) patch.description = eff.description.trim();
    if (eff.cwdDirty) patch.cwd = eff.cwd.trim();
    if (eff.lineDirty) patch.line = eff.line;
    if (eff.promptDirty) patch.prompt = eff.prompt;
    ucmdBusy[key] = "save";
    ucmdRender();
    ucmdSend("/s/" + rid + "/user-commands/" + encodeURIComponent(c.id), {
      method: "PUT", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(patch)
    }).then(function (x) {
      delete ucmdBusy[key];
      var parsed = ucmdParseError(x.s, x.r.status);
      if (x.r.ok && parsed.body && Array.isArray(parsed.body.commands)) {
        delete ucmdDrafts[key];
        ucmdApply(parsed.body, true);
        ucmdCloseDrawer(false);
        ucmdFlash(key, "is-sent");
        noteOk(wsT("js.ucmd.saved", c.label || c.id));
        return;
      }
      if (x.r.status === 409 && parsed.body && Array.isArray(parsed.body.commands)) {
        ucmdApply(parsed.body, true);
        noteWarn(wsT(parsed.body.error === "withdrawn" ? "js.ucmd.withdrawn" : "js.ucmd.stale"));
        return;
      }
      ucmdRender();
      ucmdDrawerError(key, parsed.msg);
      noteWarn(wsT("js.send.fail", parsed.msg));
    }, function () {
      delete ucmdBusy[key];
      ucmdRender();
      ucmdDrawerError(key, wsT("js.post.unreachable"));
      noteWarn(wsT("js.post.unreachable"));
    });
  }

  // ucmdRun posts /run for the hold's plan: the saved template (an empty
  // instance body, as older pages sent) or the open Instance Mode draft (line,
  // and persist + prompt when it also saves to the template).
  function ucmdRun(c, plan) {
    var key = ucmdKey(c);
    if (ucmdBusy[key]) return;
    if (!plan.line.trim()) {
      noteWarn(wsT("js.ucmd.save.empty"));
      return;
    }
    var inst = plan.mode === "inst";
    var effCwd = c.cwd || "";
    var attempts = ucmdAttempts(), prior = attempts[key];
    var retry = !!(prior && prior.rev === c.revision && prior.sig === plan.sig && prior.cwd === effCwd && typeof prior.id === "string");
    var id = retry ? prior.id : cexecNewID();
    attempts[key] = { id: id, rev: c.revision, sig: plan.sig, cwd: effCwd };
    ucmdSaveAttempts(attempts);
    ucmdBusy[key] = true;
    ucmdRender();
    function finish() {
      window.setTimeout(function () { delete ucmdBusy[key]; ucmdRender(); }, ucmdGuardMs);
    }
    function settled() {
      var a = ucmdAttempts();
      if (a[key] && a[key].id === id) { delete a[key]; ucmdSaveAttempts(a); }
    }
    function sendRun() {
      var payload = {
        submission_id: id,
        revision: c.revision,
        retry: retry,
        token: cexecToken,
        source: c.source || "agent"
      };
      Object.keys(plan.payload).forEach(function (k) { payload[k] = plan.payload[k]; });
      ucmdSend("/s/" + rid + "/user-commands/" + encodeURIComponent(c.id) + "/run", {
        method: "POST", credentials: "same-origin", cache: "no-store",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload)
      }).then(function (x) {
        var r = x.r, s = x.s, parsed = ucmdParseError(s, r.status), body = parsed.body;
        if (r.ok) {
          finish();
          if (body && typeof body.token === "string" && body.token) cexecToken = body.token;
          settled();
          // The saved template's run hands over to the exec HUD; an instance
          // run keeps the popover and its drawer open for a quick tweak.
          if (!inst) ucmdClosePopover(false);
          if (plan.persist) {
            // The server writes the instance back after admitting the run: the
            // card says whether it landed, and a list read shows the template.
            if (ucmdInst && ucmdInst.key === key) ucmdInst.persist = false;
            if (body && body.persisted) ucmdRefresh();
            else if (body && !body.unknown) noteWarn(wsT("js.ucmd.persist.fail"));
          }
          if (body && body.unknown) {
            cexecTrackSubmission(id, plan.line, { id: id, command: plan.line, label: c.label, phase: "done", unknown: true }, "ucmd");
            return;
          }
          cexecTrackSubmission(id, plan.line, body && body.id === id ? body : null, "ucmd");
          return;
        }
        delete ucmdBusy[key];
        if (r.status === 409 && body && Array.isArray(body.commands)) {
          settled();
          ucmdApply(body, true);
          noteWarn(wsT(body.error === "withdrawn" ? "js.ucmd.withdrawn" : "js.ucmd.stale"));
          return;
        }
        ucmdRender();
        if (r.status === 404 || r.status === 405) noteWarn(wsT("js.ucmd.unsupported"));
        else noteWarn(wsT("js.send.fail", parsed.msg));
        if (r.status < 500) settled();
      }, function () {
        delete ucmdBusy[key];
        ucmdRender();
        noteWarn(cexecUnreachable(wsT("js.cexec.neterr")));
      });
    }
    if (cexecToken || retry) sendRun();
    else cexecList(function (list, why) {
      if (!list) {
        finish();
        settled();
        noteWarn(cexecUnreachable(why));
        return;
      }
      sendRun();
    });
  }

  function ucmdEscapeXml(text, attr) {
    var out = String(text || "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
    if (attr) out = out.replace(/"/g, "&quot;").replace(/'/g, "&#39;");
    return out.replace(/\[Image #([1-9][0-9]{0,5})\]/g, "&#91;Image #$1]");
  }

  // ucmdAskText is the <ws:ucmd> turn for an ask: eff carries the line and prompt
  // (the saved template's, or the edited instance's with edited set).
  function ucmdAskText(c, eff) {
    var label = c.label || c.id || "";
    var open = "<ws:ucmd";
    if (label) open += ' label="' + ucmdEscapeXml(label, true) + '"';
    if (eff.edited) open += ' edited="true"';
    open += ">";
    var cmdTag = "<cmd" + (c.cwd ? ' cwd="' + ucmdEscapeXml(c.cwd, true) + '"' : "") + ">" + ucmdEscapeXml(eff.line, false) + "</cmd>";
    var lines = [open, "User requested execution of the following command.", cmdTag];
    var prompt = eff.prompt || wsT("js.ucmd.ask.default");
    if (prompt) lines.push("<prompt>" + ucmdEscapeXml(prompt, false) + "</prompt>");
    lines.push("</ws:ucmd>");
    return lines.join("\n");
  }

  // ucmdAsk sends the hold's plan to the agent as a message turn; an Instance
  // Mode ask that also saves to the template then PUTs the edited fields.
  function ucmdAsk(c, plan) {
    var key = ucmdKey(c);
    if (ucmdBusy[key]) return;
    if (!plan.line.trim()) {
      noteWarn(wsT("js.ucmd.save.empty"));
      return;
    }
    // The ask belongs to the session it was held in: a swap (ucmdGen) before the
    // post answers must not close, mark or warn in the next session, and the
    // template write-back stays on that session's own commands.
    var gen = ucmdGen, targetRid = rid;
    ucmdBusy[key] = true;
    ucmdRender();
    post("message", {
      utcOffsetMinutes: -new Date().getTimezoneOffset(),
      text: plan.text,
      chips: [],
      topics: [],
      mentions: []
    }, function (ok, ans) {
      var live = gen === ucmdGen;
      if (live) {
        delete ucmdBusy[key];
        ucmdRender();
      }
      if (ok) {
        if (live) {
          ucmdClosePopover(false);
          noteOk(wsT("js.ucmd.ask.sent", c.label || c.id));
        }
        if (plan.persist) ucmdPersistAsk(c, plan.persist, targetRid, gen);
      } else if (live) {
        noteWarn(wsT("js.send.fail", ans));
      }
    });
  }

  // ucmdPersistAsk writes an Instance Mode ask's edits back to the template
  // through the ordinary guarded PUT; the ask itself has already gone out.
  // It targets the session that sent the ask (targetRid) and only touches this
  // page's list and toasts while that session is still the open one (gen).
  function ucmdPersistAsk(c, fields, targetRid, gen) {
    var patch = { source: c.source || "agent", revision: c.revision };
    if (fields.line !== undefined) patch.line = fields.line;
    if (fields.prompt !== undefined) patch.prompt = fields.prompt;
    fetch("/s/" + targetRid + "/user-commands/" + encodeURIComponent(c.id), {
      method: "PUT", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(patch)
    }).then(function (r) {
      return r.text().then(function (s) { return { r: r, s: s }; }, function () { return { r: r, s: "" }; });
    }).then(function (x) {
      if (gen !== ucmdGen) return;
      var parsed = ucmdParseError(x.s, x.r.status);
      if (x.r.ok && parsed.body && Array.isArray(parsed.body.commands)) {
        ucmdApply(parsed.body, true);
        return;
      }
      if (x.r.status === 409 && parsed.body && Array.isArray(parsed.body.commands)) ucmdApply(parsed.body, true);
      noteWarn(wsT("js.ucmd.persist.fail"));
    }, function () {
      if (gen === ucmdGen) noteWarn(wsT("js.ucmd.persist.fail"));
    });
  }

  function ucmdRemove(c) {
    var key = ucmdKey(c);
    if (ucmdBusy[key]) return;
    ucmdBusy[key] = true;
    ucmdRender();
    ucmdSend("/s/" + rid + "/user-commands/" + encodeURIComponent(c.id) + "/remove", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ revision: c.revision, source: c.source || "agent" })
    }).then(function (x) {
      delete ucmdBusy[key];
      var parsed = ucmdParseError(x.s, x.r.status);
      if (x.r.ok && parsed.body && Array.isArray(parsed.body.commands)) {
        delete ucmdDrafts[key];
        ucmdApply(parsed.body, true);
        noteOk(wsT("js.ucmd.deleted", c.label || c.id));
        return;
      }
      if (x.r.status === 409 && parsed.body && Array.isArray(parsed.body.commands)) {
        if (parsed.body.error === "withdrawn") delete ucmdDrafts[key];
        ucmdApply(parsed.body, true);
        noteWarn(wsT(parsed.body.error === "withdrawn" ? "js.ucmd.withdrawn" : "js.ucmd.stale"));
        return;
      }
      ucmdRender();
      noteWarn(wsT("js.send.fail", parsed.msg));
    }, function () {
      delete ucmdBusy[key];
      ucmdRender();
      noteWarn(wsT("js.post.unreachable"));
    });
  }

  ucmdEnsureUI();
  ucmdFetch();

  window.WsUcmdBridge = {
    list: function () { return Array.isArray(ucmdList) ? ucmdList.slice() : []; },
    run: function (item) {
      if (!item) return;
      var c = ucmdByKey[ucmdKey(item)] || item;
      ucmdRun(c, { mode: "saved", line: c.line || "", sig: c.line || "", payload: {}, persist: false });
    },
    ask: function (item) {
      if (!item) return;
      var c = ucmdByKey[ucmdKey(item)] || item;
      var eff = { line: c.line || "", prompt: c.prompt || "", edited: false };
      ucmdAsk(c, { line: eff.line, text: ucmdAskText(c, eff), persist: null });
    },
    edit: function (item) {
      if (!item) return;
      var c = ucmdByKey[ucmdKey(item)] || item;
      ucmdEnsureUI();
      if (typeof ucmdOpenPopover === "function") ucmdOpenPopover();
      if (typeof ucmdOpenDrawer === "function") ucmdOpenDrawer(c, "edit");
    }
  };
