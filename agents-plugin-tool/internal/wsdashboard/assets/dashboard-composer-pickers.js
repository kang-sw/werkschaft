// Composer file mention and command pickers.
  // --- composer file mentions ------------------------------------------------
  // Typing @ opens the file popup (mention.js) on the files route: paths in
  // the session root by fuzzy search, or, for a browser on this machine, an
  // absolute path one directory at a time. A pick is recorded as a mention:
  // its range in the text and the text it inserted. An edit before a mention
  // moves it; an edit inside it, or one that glues text to either end, drops
  // it, so a mention is only ever what a pick inserted, and typed text such
  // as "@mary" is never one. The layer behind the textarea draws each mention
  // as a pill, and a send strips each one's @, so the session reads a plain
  // path (a code span when the path holds spaces). Held messages a cancel
  // returns come back as plain text: they were sent without the @.
  var chl = $("chl"), mentions = [], mentionWas = "", mention = null;
  function liveMention(m, v) {
    var before = v.charAt(m.start - 1), after = v.charAt(m.end);
    return v.slice(m.start, m.end) === m.text && (!before || /\s/.test(before)) && (!after || /\s/.test(after));
  }
  // trackMentions follows an edit, found as the span between the common
  // prefix and suffix of the text before and after it.
  function trackMentions() {
    if (ctext && ctext.wsInput) {
      ctext.wsInput.trackMentions();
      mentions = ctext.wsInput.getMentions();
      mentionWas = ctext.value;
      return;
    }
    var v = ctext.value, was = mentionWas, a = 0, s = 0;
    mentionWas = v;
    if (!mentions.length) return;
    while (a < was.length && a < v.length && was.charCodeAt(a) === v.charCodeAt(a)) a++;
    while (s < was.length - a && s < v.length - a && was.charCodeAt(was.length - 1 - s) === v.charCodeAt(v.length - 1 - s)) s++;
    var end = was.length - s, d = v.length - was.length;
    mentions = mentions.filter(function (m) {
      if (end <= m.start) { m.start += d; m.end += d; } else if (a < m.end) return false;
      return liveMention(m, v);
    });
  }
  // shiftMentions moves every mention by d after the text was set whole.
  function shiftMentions(d) {
    if (ctext && ctext.wsInput) {
      ctext.wsInput.shiftMentions(d);
      mentions = ctext.wsInput.getMentions();
      mentionWas = ctext.value;
      paintMentions();
      return;
    }
    var v = ctext.value;
    mentions = mentions.filter(function (m) { m.start += d; m.end += d; return liveMention(m, v); });
    mentionWas = v;
    paintMentions();
  }
  function clearMentions() {
    if (ctext && ctext.wsInput) {
      ctext.wsInput.clearMentions();
    }
    mentions = [];
    mentionWas = ctext ? ctext.value : "";
    paintMentions();
  }
  function paintMentions() {
    // A text set whole (a restored draft, a cleared send) reaches the shell-mode
    // flag here, as it does the mention layer.
    if (typeof bangSync === "function") bangSync();
    if (typeof scheduleComposerHighlights === "function") scheduleComposerHighlights();
    if (!ctext || !chl || !window.wsMention) return;
    if (ctext.wsc) { chl.hidden = true; return; }
    // The textarea's scrollbar narrows its text; the layer narrows alike.
    chl.style.paddingRight = (parseFloat(getComputedStyle(ctext).paddingRight) + ctext.offsetWidth - ctext.clientWidth) + "px";
    window.wsMention.paint(chl, ctext.value, mentions);
    chl.scrollTop = ctext.scrollTop;
  }
  // sendText is the composer's text with each mention's @ stripped.
  function sendText() {
    if (ctext && ctext.wsInput) return ctext.wsInput.sendText();
    var v = ctext.value, out = "", at = 0;
    mentions.slice().sort(function (x, y) { return x.start - y.start; }).forEach(function (m) {
      if (m.start < at || !liveMention(m, v)) return;
      out += v.slice(at, m.start) + m.text.slice(1);
      at = m.end;
    });
    return out + v.slice(at);
  }
  // fileCandidates asks the files route for the candidates of q.
  function fileCandidates(q, done) {
    if (!window.fetch) { done([]); return; }
    fetch("/s/" + rid + "/files?q=" + encodeURIComponent(q), { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      return r.ok ? r.json() : { items: [] };
    }).then(function (v) { done((v && v.items) || []); }, function () { done([]); });
  }
  window.wsComposerFiles = fileCandidates;
  if (ctext && rid && window.wsMention) {
    if (!window.WsInput) {
      mention = window.wsMention.attach(ctext, {
        label: wsT("js.mention.label"),
        source: fileCandidates,
        // No file popup in shell mode: an @ in a command is just an @.
        token: function (v, caret) { return bangMode() ? null : window.wsMention.tokenAt(v, caret); },
        insert: editText,
        onPick: function (p) {
          mentions.push({ start: p.start, end: p.end, text: p.text });
          paintMentions();
        }
      });
    }
    ctext.addEventListener("scroll", function () { if (chl) chl.scrollTop = ctext.scrollTop; });
    window.addEventListener("resize", paintMentions);
  }
  // --- composer slash commands ---------------------------------------------
  // A session whose adapter runs slash commands lists them in the composer's
  // cmds region (one <i> each: data-name, data-desc, data-src, and data-layer
  // when the host tells who may invoke the command), which the stream keeps
  // current. A caret-local / token opens their fuzzy picker. Picks are atomic
  // inline capsules: only one at position zero invokes through {command,args};
  // a mid-text capsule sends its literal name, without a slash. The legacy
  // separate selection remains for returned commands holding fixed arguments.
  // A command selection is sent alone:
  // answer chips, topic notes, and board mentions stay in the composer for
  // the next message, and a send with images attached is refused (the
  // markers would read as arguments). Backspace in an empty box, or the
  // capsule's x, removes the selection.
  //
  // A cancel or interrupt that returns a command restores it (restoreHeld):
  // when nothing else lands in the message box, as a fresh pick's inline
  // capsule at offset zero followed by its arguments; else as the separate
  // selection holding them (cmdSel.args a string), which sends them as they
  // are and leaves the box's text for a later send.
  var ccmd = $("ccmd"), cmdSel = null, slash = null, ctextHint = ctext ? ctext.getAttribute("placeholder") || "" : "";
  function hostCommandList() {
    var r = region("cmds");
    return (r ? q("i[data-name]", r) : []).map(function (el) {
      return { name: el.getAttribute("data-name"), description: el.getAttribute("data-desc") || "", source: el.getAttribute("data-src") || "", layer: el.getAttribute("data-layer") || "" };
    });
  }
  // Local session actions never enter board-note or companion providers.
  function composerCanSleep() {
    return !!(rid && typeof hostedPage !== "undefined" && hostedPage && root.hasAttribute("data-sysopen") &&
      typeof lead !== "undefined" && lead.st && lead.st.id === rid &&
      leadCan() && lead.st.process);
  }
  function composerCanAlarm() {
    return !!(rid && typeof hostedPage !== "undefined" && hostedPage &&
      !root.hasAttribute("data-child") && !root.hasAttribute("data-handed") &&
      root.hasAttribute("data-sysopen") &&
      (typeof liveMode === "undefined" || liveMode));
  }
  // Dashboard-local commands take precedence: a host command of the same name
  // is dropped from this list (it stays available in the harness terminal).
  function commandList() {
    var list = hostCommandList().filter(function (c) { return c.name !== "sleep" && c.name !== "alarm" && c.name !== "insights" && c.name !== "computer-use"; });
    if (composerCanComputerUse()) list.unshift({ name: "computer-use", description: wsT("js.computer_use.command"), source: "", layer: "" });
    if (rid) list.unshift({ name: "insights", description: wsT("js.insights.command.description"), source: "", layer: "" });
    if (typeof composerCanAlarm === "function" && composerCanAlarm()) {
      list.unshift({ name: "alarm", description: wsT("js.alarm.description"), source: "", layer: "" });
    }
    if (composerCanSleep()) list.unshift({ name: "sleep", description: wsT("js.sleep.description"), source: "", layer: "" });
    return list;
  }
  function composerCanComputerUse() {
    return !!(rid && typeof hostedPage !== "undefined" && hostedPage &&
      !root.hasAttribute("data-child") && !root.hasAttribute("data-handed") &&
      root.hasAttribute("data-sysopen") && typeof lead !== "undefined" &&
      lead.st && lead.st.id === rid && lead.st.lead && !lead.st.is_child &&
      !lead.st.parent_id && !lead.st.parent);
  }
  var computerUseCommandPending = false;
  function composerComputerUseIntercept(inline, opts) {
    var raw = ctext.value, selected = cmdSel;
    var match = !selected && /^\s*\/computer-use(?:\s([\s\S]*))?$/i.exec(raw);
    var args = selected && selected.name === "computer-use"
      ? (selected.args || "") + (selected.args && raw ? " " : "") + raw
      : inline && inline.name === "computer-use" ? sendText().slice(inline.end) : match ? match[1] || "" : null;
    if (args === null) return false;
    if (!composerCanComputerUse()) { noteWarn(wsT("js.computer_use.lead_only")); return true; }
    if (computerUseCommandPending) return true;
    computerUseCommandPending = true;
    var target = rid, epoch = typeof composerInputEpoch === "undefined" ? null : composerInputEpoch;
    function current() {
      return rid === target && ctext.value === raw && cmdSel === selected &&
        (epoch === null || epoch === composerInputEpoch) && composerCanComputerUse();
    }
    import("/computer-use.mjs").then(function (mod) {
      if (!current()) return;
      return mod.createComputerUseCommand({
        target: function () { return lead.st; }, current: current, tr: wsT, warn: noteWarn,
        enable: function (id) {
          return new Promise(function (resolve, reject) {
            var stateEpoch = typeof leadEpoch === "number" ? leadEpoch : null;
            railPost("/agents/" + encodeURIComponent(id) + "/settings", { computer_use_access: true }, function (status, value, text) {
              if (status !== 200 || !value.computer_use_access) { reject(new Error(leadErr(status, text))); return; }
              // A model choice settled meanwhile: read again, never publish over it.
              if (rid === id && stateEpoch !== null && stateEpoch !== leadEpoch) leadFetch();
              else if (rid === id) { lead.st = value; leadDraw(); }
              resolve(value);
            });
          });
        },
        commit: function (text) {
          if (cmdSel) clearCommand();
          if (inline) ctext.value = "";
          ctext.value = text; grow(); clearMentions(); saveDraft();
          if (text) sendMessageNow(Object.assign({}, opts, { computerUsePlain: true }));
          else {
            if (typeof resetAutoMultiline === "function") resetAutoMultiline();
            if (typeof voiceInput !== "undefined" && voiceInput) setVoiceInput(false);
          }
        }
      })(args);
    }).catch(function () { noteWarn(wsT("js.computer_use.failed")); })
      .finally(function () { computerUseCommandPending = false; });
    return true;
  }
  var composerSleepBusy = false, composerSleepDialog = null;
  function composerSleepConfirm(target) {
    if (composerSleepDialog) return;
    var dialog = doc.createElement("dialog"), title = doc.createElement("h2"),
      body = doc.createElement("p"), actions = doc.createElement("div"),
      cancel = doc.createElement("button"), confirm = doc.createElement("button");
    dialog.className = "composer-sleep-dialog";
    title.id = "composer-sleep-title"; title.textContent = wsT("js.sleep.title");
    body.id = "composer-sleep-body"; body.textContent = wsT("js.sleep.body");
    dialog.setAttribute("aria-labelledby", title.id);
    dialog.setAttribute("aria-describedby", body.id);
    cancel.textContent = wsT("js.sleep.cancel"); cancel.autofocus = true;
    confirm.textContent = wsT("js.sleep.confirm"); confirm.className = "sleep-confirm";
    actions.appendChild(cancel); actions.appendChild(confirm);
    dialog.appendChild(title); dialog.appendChild(body); dialog.appendChild(actions);
    function close() { dialog.close(); }
    cancel.addEventListener("click", close);
    dialog.addEventListener("click", function (e) {
      var r = dialog.getBoundingClientRect();
      if (e.target === dialog && (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom)) close();
    });
    dialog.addEventListener("close", function () {
      dialog.remove(); composerSleepDialog = null;
      if (rid === target) ctext.focus();
    });
    confirm.addEventListener("click", function () {
      close();
      if (rid === target && composerCanSleep()) composerSleepPost(target, true);
    });
    composerSleepDialog = dialog;
    doc.body.appendChild(dialog); dialog.showModal(); cancel.focus();
  }
  function composerSleepPost(target, force) {
    if (composerSleepBusy) return;
    composerSleepBusy = true;
    railPost("/agents/" + encodeURIComponent(target) + "/stop", force ? {} : { safe_only: true }, function (status, v, text) {
      composerSleepBusy = false;
      if (status === 200) { if (rid === target) leadFetch(); }
      else if (status === 409 && !force && rid === target && composerCanSleep()) composerSleepConfirm(target);
      else noteWarn(leadErr(status, text));
    });
  }
  function composerSleepInvoke() {
    if (!composerCanSleep()) { noteWarn(wsT("js.sleep.unavailable")); return; }
    if (composerSleepBusy || composerSleepDialog) return;
    if (cmdSel) clearCommand();
    ctext.value = ""; grow(); clearMentions();
    if (typeof resetAutoMultiline === "function") resetAutoMultiline();
    saveDraft();
    composerSleepPost(rid, false);
  }
  // /insights opens the Insights page's Gallery tab with the generate drawer
  // open and the machine-wide scope selected. It posts nothing to the
  // session: only the user's Generate press in that drawer spends tokens.
  function composerInsightsInvoke() {
    if (cmdSel) clearCommand();
    ctext.value = ""; grow(); clearMentions();
    if (typeof resetAutoMultiline === "function") resetAutoMultiline();
    saveDraft();
    if (typeof go === "function") go("/insights#tab=gallery&drawer=1");
  }
  var userAlarmApi = null, userAlarmLoading = null, userAlarmQueue = [], userAlarmBridgeGen = 0;
  function clearComposerForAlarm(targetRid, targetGen) {
    if (targetGen !== userAlarmBridgeGen || targetRid !== rid) return;
    if (cmdSel) clearCommand();
    ctext.value = ""; grow(); clearMentions();
    if (typeof resetAutoMultiline === "function") resetAutoMultiline();
    saveDraft();
  }
  function userAlarmsFlush(api) {
    var pending = userAlarmQueue;
    userAlarmQueue = [];
    pending.forEach(function (item) {
      if (item.gen !== userAlarmBridgeGen || item.rid !== rid) return;
      if (item.kind === "boot") api.boot();
      else if (item.kind === "wake") api.wake(item.rev);
      else if (item.kind === "invoke") {
        api.invoke(item.args, function () { clearComposerForAlarm(item.rid, item.gen); });
      }
    });
  }
  function reportUserAlarmCount(count) {
    var sm = window.WsCompanion && window.WsCompanion.stateMachine;
    if (!sm) {
      try {
        if (window.parent && window.parent !== window && window.parent.WsCompanion) {
          sm = window.parent.WsCompanion.stateMachine;
        }
      } catch (e) {}
    }
    if (sm && typeof sm.reportMetadata === "function") sm.reportMetadata({ alarms: { armedCount: count } });
  }
  function userAlarmsEnsure() {
    if (userAlarmApi) return userAlarmApi;
    if (userAlarmLoading || !root) return null;
    var modPath = root.getAttribute("data-alarm-command-module");
    if (!modPath) return null;
    userAlarmLoading = import(modPath).then(function (mod) {
      userAlarmLoading = null;
      if (!mod || typeof mod.mountUserAlarms !== "function") { userAlarmQueue = []; return; }
      userAlarmApi = mod.mountUserAlarms({
        doc: doc,
        root: root,
        getRid: function () { return rid; },
        canAlarm: composerCanAlarm,
        translate: typeof wsT === "function" ? wsT : undefined,
        onOk: function (msg) { if (typeof noteOk === "function") noteOk(msg); },
        onWarn: function (msg) { if (typeof noteWarn === "function") noteWarn(msg); },
        onArmedCount: reportUserAlarmCount,
        focusComposer: function () { if (ctext && typeof ctext.focus === "function") ctext.focus(); }
      });
      userAlarmsFlush(userAlarmApi);
    }).catch(function () {
      userAlarmLoading = null;
      userAlarmQueue = [];
    });
    return null;
  }
  function userAlarmsBoot() {
    if (!composerCanAlarm()) { userAlarmsReset(); return; }
    var api = userAlarmsEnsure();
    if (api) api.boot();
    else userAlarmQueue.push({ kind: "boot", rid: rid, gen: userAlarmBridgeGen });
  }
  function userAlarmsWake(rev) {
    if (!composerCanAlarm()) return;
    var api = userAlarmsEnsure();
    if (api) api.wake(rev);
    else userAlarmQueue.push({ kind: "wake", rev: rev, rid: rid, gen: userAlarmBridgeGen });
  }
  function userAlarmsReset() {
    userAlarmBridgeGen++;
    userAlarmQueue = [];
    if (userAlarmApi) userAlarmApi.reset();
  }
  function composerAlarmInvoke(args) {
    if (!composerCanAlarm()) { noteWarn(wsT("js.alarm.unavailable")); return; }
    var targetRid = rid, targetGen = userAlarmBridgeGen;
    var api = userAlarmsEnsure();
    if (api) {
      api.invoke(args, function () { clearComposerForAlarm(targetRid, targetGen); });
      return;
    }
    userAlarmQueue.push({ kind: "invoke", args: args, rid: targetRid, gen: targetGen });
  }
  // Fuzzy rows keep stable host order on ties and retain the advertised
  // user/agent layer headings.
  function commandRows(list, q) {
    var rows = window.WsCapsules ? window.WsCapsules.rank(list, q, function (c) { return c.name; }) : list.filter(function (c) { return c.name.toLowerCase().indexOf(q.toLowerCase()) === 0; });
    if (!list.some(function (c) { return c.layer; })) return rows;
    var user = [], agent = [], other = [];
    rows.forEach(function (c) { (c.layer === "user" ? user : c.layer === "agent" ? agent : other).push(c); });
    var out = [];
    [[user, wsT("js.cmd.group.user")], [agent, wsT("js.cmd.group.agent")], [other, wsT("js.cmd.group.rest")]].forEach(function (g) {
      g[0].forEach(function (c) { out.push({ name: c.name, description: c.description, source: c.source, layer: c.layer, group: g[1] }); });
    });
    return out;
  }
  // A slash token is local to the caret; only whitespace may follow it.
  // Local actions remain available without host commands.
  function slashToken(v, caret) {
    if (cmdSel || !commandList().length || bangMode()) return null;
    if (window.WsCapsules) return window.WsCapsules.token(v, caret, "/");
    if (!/^\/\S*$/.test(v) || caret < 1) return null;
    return { start: 0, end: v.length, q: v.slice(1, caret) };
  }
  function commandRow(li, c) {
    var name = doc.createElement("span"), desc = doc.createElement("span");
    name.className = "wsm-name";
    name.textContent = "/" + c.name;
    desc.className = "wsm-desc";
    desc.textContent = c.description;
    li.appendChild(name);
    li.appendChild(desc);
    if (c.source) {
      var src = doc.createElement("span");
      src.className = "wsm-src";
      src.textContent = c.source;
      li.appendChild(src);
    }
    li.title = "/" + c.name + (c.description ? " \u2014 " + c.description : "");
  }
  // renderCmd shows the selection: the capsule, its fixed arguments when it
  // holds them, and the message box's hint.
  function renderCmd() {
    if (!ccmd) return;
    var fixed = !!cmdSel && typeof cmdSel.args === "string", name = ccmd.querySelector(".ccmd-name"), args = ccmd.querySelector(".ccmd-args");
    ccmd.hidden = !cmdSel;
    ccmd.parentNode.classList.toggle("hascmd", !!cmdSel);
    if (name) name.textContent = cmdSel ? "/" + cmdSel.name : "";
    if (args) { args.textContent = fixed ? cmdSel.args : ""; args.hidden = !fixed || !cmdSel.args; }
    ctext.setAttribute("placeholder", cmdSel && !fixed ? wsT("js.cmd.args", cmdSel.name) : ctextHint);
    grow();
  }
  // setCommand selects command name; args, when a string, stays on the
  // capsule, and otherwise the message box holds the arguments.
  function setCommand(name, args) {
    cmdSel = { name: name, args: typeof args === "string" ? args : null };
    renderCmd();
  }
  function clearCommand() {
    cmdSel = null;
    renderCmd();
  }
  // uncommand is Backspace in an empty message box: a capsule holding its
  // arguments puts them in the box to edit, an empty one goes.
  function uncommand() {
    var a = cmdSel.args;
    if (typeof a === "string" && a) {
      cmdSel.args = null;
      editText(0, ctext.value.length, a);
      renderCmd();
    } else clearCommand();
  }
  function submitCommand(name, args, clearText) {
    saveDraft();
    if (cmdSel) clearCommand();
    if (clearText) { ctext.value = ""; grow(); clearMentions(); if (typeof resetAutoMultiline === "function") resetAutoMultiline(); }
    // A command that empties the composer takes the voice marker with it.
    if (clearText && voiceInput) setVoiceInput(false);
    if (typeof clearOwnUnloadJournal === "function") clearOwnUnloadJournal(rid);
    var typed = "/" + name + (args ? " " + args : "");
    outboxAdd({ body: { command: name, args: args }, pics: [], own: [],
      back: { text: typed, command: { name: name, args: args } } });
  }
  // The bootstrap prompt's one-click start: a playbook command, or a plain
  // message where the host adapter lists no playbook commands (Codex).
  window.wsComposerRunCommand = function (name) { submitCommand(name, "", false); };
  window.wsComposerSendPlain = function (text) {
    saveDraft();
    outboxAdd({ body: { utcOffsetMinutes: -new Date().getTimezoneOffset(), text: text, chips: [], topics: [], mentions: [] },
      pics: [], own: [], user: lastUserEntry(),
      back: { text: text, chips: [], topics: [], mentions: [], sentAt: Date.now() } });
  };
  // A command with fixed arguments leaves unrelated composer input intact.
  function sendCommand() {
    var sel = cmdSel, fixed = typeof sel.args === "string";
    if (!fixed && (imgs.length || (typeof textRefs !== "undefined" && textRefs.length))) { noteWarn(wsT("js.cmd.images")); return; }
    submitCommand(sel.name, fixed ? sel.args : sendText().trim(), !fixed);
  }
  function commandCandidates(q, done) { done(commandRows(commandList(), q)); }
  window.wsComposerCommands = commandCandidates;
  if (ctext && rid && ccmd && window.wsMention && !window.WsInput) {
    slash = window.wsMention.attach(ctext, {
      label: wsT("js.cmd.label"),
      max: 500,
      token: slashToken,
      source: commandCandidates,
      render: commandRow,
      exact: function (c, q) { return c.name === q; },
      choose: function (c, at) {
        if (ctext.wsc) ctext.wsc.insert("skill", c.name, c.name, at);
        else { setCommand(c.name); editText(at.start, at.end, ""); }
        queueDraft();
      }
    });
  }
  function sendInlineCommand(sel) {
    if (imgs.length || (typeof textRefs !== "undefined" && textRefs.length)) { noteWarn(wsT("js.cmd.images")); return; }
    submitCommand(sel.name, sendText().slice(sel.end).trim(), true);
  }
  // Board mounts still call this hook; the shared popup owns the one editor.
  function bindCapsuleNotes(scope) {
    if (window.BoardPopupComposer) ensureBoardPopup();
    if (window.WsBoardNotes) window.WsBoardNotes.syncPills(scope || region("board"));
  }
  if (ctext && window.WsCapsules) window.WsCapsules.topicPicker(ctext, capsuleTopics);
  if (ctext && window.WsInput) {
    var ctextInput = window.WsInput.attach(ctext, {
      managedKeydown: true,
      features: {
        markdown: true,
        capsules: true,
        mentions: true,
        topics: true,
        slash: true,
        imagePaste: true,
        longPaste: true,
        listContinuation: true,
        bangMode: true,
        autoGrow: true
      },
      isBang: function () { return typeof bangMode === "function" && bangMode(); },
      onMarkdownReconciled: function () {
        if (typeof bangMode === "function" && bangMode() && typeof bangPaint === "function") bangPaint(true);
      },
      providers: {
        files: rid ? fileCandidates : null,
        topics: capsuleTopics,
        commands: rid && ccmd ? commandCandidates : null
      },
      preformattedCommands: true,
      mentionLabel: wsT("js.mention.label"),
      slashLabel: wsT("js.cmd.label"),
      slashMax: 500,
      slashToken: slashToken,
      renderCommand: commandRow,
      slashExact: function (c, q) { return c.name === q; },
      onSlashPick: function (c, at) {
        if (ctext.wsc) ctext.wsc.insert("skill", c.name, c.name, at);
        else { setCommand(c.name); editText(at.start, at.end, ""); }
        queueDraft();
      },
      onMentionPick: function () {
        mentions = ctextInput.getMentions();
        paintMentions();
      }
    });
    var ctextPops = ctextInput.getPopups();
    if (ctextPops.mention) mention = ctextPops.mention;
    if (ctextPops.slash) slash = ctextPops.slash;
  }
