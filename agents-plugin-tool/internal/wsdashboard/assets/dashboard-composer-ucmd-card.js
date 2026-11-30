// User command rows (approved popover UX): ucmdBuildCard assembles one compact
// 40px row (scope badge, title, prompt glyph, cwd chip, right-side [▶] [↗] [⋯]),
// ucmdUpdateCard patches it by key, and a single shared accordion drawer opens
// under one row at a time: Instance Mode (row-body click; a one-off edit of the
// bash command and prompt that the row's own ▶/↗ dispatch) or Permanent Edit /
// Delete ([⋯]; the template's own fields, with a draft that survives closing).
// Drawers are built when opened and removed when closed. Shares state with
// dashboard-composer-ucmd.js (same IIFE).
  function ucmdMk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }
  // ucmdFlash tints a row once (is-new for a created command, is-sent for a
  // dispatch or save); the class is dropped after the animation.
  function ucmdFlash(key, cls) {
    var node = ucmdNodes[key];
    if (!node) return;
    node.el.classList.remove("is-sent", "is-new");
    node.el.classList.add(cls);
    if (node.flashTimer) window.clearTimeout(node.flashTimer);
    node.flashTimer = window.setTimeout(function () {
      node.flashTimer = 0;
      node.el.classList.remove(cls);
    }, 1700);
  }
  function ucmdDrawerError(key, text) {
    var node = ucmdNodes[key], err = node && node.dw && node.dw.err;
    if (!err) return;
    err.textContent = text || "";
    err.hidden = !text;
  }
  function ucmdLabel(text, opt, tag) {
    var l = ucmdMk(tag || "span", "uc-lbl", text);
    if (opt) l.appendChild(ucmdMk("i", "", opt));
    return l;
  }

  // ---- row -----------------------------------------------------------------
  function ucmdBuildCard(c) {
    var key = ucmdKey(c);
    var el = ucmdMk("div", "uc-item ucmd-card");
    el.setAttribute("role", "listitem");
    el.setAttribute("data-ucmd-key", key);
    el.setAttribute("data-ucmd", c.id);
    el.setAttribute("data-source", c.source || "agent");
    var node = { key: key, el: el, dw: null, flashTimer: 0 };

    var row = ucmdMk("div", "uc-row");
    var body = ucmdMk("div", "uc-body");
    body.tabIndex = 0;
    body.setAttribute("tabindex", "0");
    body.setAttribute("role", "button");
    body.setAttribute("aria-expanded", "false");
    body.title = wsT("js.ucmd.row.title");
    var srcEl = ucmdMk("span", "ucmd-src");
    var main = ucmdMk("div", "uc-main");
    var titleEl = ucmdMk("span", "uc-title");
    var cwdEl = ucmdMk("span", "ucmd-cwd");
    var pmark = ucmdMk("span", "uc-pmark");
    pmark.appendChild(ucmdChatIcon());
    main.appendChild(titleEl);
    main.appendChild(cwdEl);
    main.appendChild(pmark);
    var chev = ucmdMk("span", "uc-chev");
    chev.setAttribute("aria-hidden", "true");
    chev.appendChild(ucmdChevIcon());
    body.appendChild(srcEl);
    body.appendChild(main);
    body.appendChild(chev);
    // The whole row body is the Instance Mode toggle (click, Enter, Space).
    body.addEventListener("click", function () { ucmdOpenDrawer(key, "inst"); });
    body.addEventListener("keydown", function (ev) {
      if (ev.target !== body || (ev.key !== "Enter" && ev.key !== " ")) return;
      ev.preventDefault();
      ucmdOpenDrawer(key, "inst");
    });

    var acts = ucmdMk("div", "ucmd-acts");
    function actBtn(cls, act, icon, hold) {
      var b = ucmdMk("button", "ucmd-ibtn " + cls + (hold ? " is-hold" : ""));
      b.type = "button";
      b.setAttribute("data-act", act);
      b.setAttribute("data-ucmd-key", key);
      b.appendChild(icon);
      return b;
    }
    var runBtn = actBtn("ucmd-ibtn-run", "run", ucmdPlayIcon(), true);
    var askBtn = actBtn("ucmd-ibtn-ask", "ask", ucmdAskIcon(), true);
    var moreBtn = actBtn("ucmd-ibtn-more", "more", ucmdMoreIcon(), false);
    moreBtn.setAttribute("aria-expanded", "false");
    moreBtn.addEventListener("click", function () { ucmdOpenDrawer(key, "edit"); });
    acts.appendChild(runBtn);
    acts.appendChild(askBtn);
    acts.appendChild(moreBtn);

    row.appendChild(body);
    row.appendChild(acts);
    el.appendChild(row);

    node.body = body; node.srcEl = srcEl; node.titleEl = titleEl; node.cwdEl = cwdEl; node.pmark = pmark;
    node.runBtn = runBtn; node.askBtn = askBtn; node.moreBtn = moreBtn;
    return node;
  }

  function ucmdSetText(el, text) {
    if (el.textContent !== text) el.textContent = text;
  }

  function ucmdUpdateCard(node, c) {
    var key = node.key;
    var src = c.source === "user" ? "user" : "agent";
    var open = ucmdDrawer && ucmdDrawer.key === key ? ucmdDrawer.kind : "";
    var inst = open === "inst";
    node.el.setAttribute("data-source", src);
    node.el.classList.toggle("is-open", !!open);
    node.srcEl.className = "ucmd-src " + src;
    ucmdSetText(node.srcEl, wsT(src === "user" ? "js.ucmd.source.user" : "js.ucmd.source.agent"));
    node.srcEl.title = node.srcEl.textContent;
    var name = c.label || c.id;
    ucmdSetText(node.titleEl, name);
    node.titleEl.title = c.description || name;
    if (c.cwd) {
      ucmdSetText(node.cwdEl, c.cwd);
      node.cwdEl.title = "cwd: " + c.cwd;
      node.cwdEl.hidden = false;
    } else {
      ucmdSetText(node.cwdEl, "");
      node.cwdEl.hidden = true;
    }
    node.pmark.hidden = !c.prompt;
    node.pmark.title = c.prompt ? wsT("js.ucmd.prompt.saved", c.prompt) : "";
    node.body.setAttribute("aria-expanded", inst ? "true" : "false");

    var busy = !!ucmdBusy[key];
    node.runBtn.disabled = busy;
    node.askBtn.disabled = busy;
    node.moreBtn.disabled = busy && ucmdBusy[key] === "save";
    // While this row's Instance Mode drawer is open, ▶ / ↗ carry the instance:
    // an accent ring ties them to the drawer, and the tooltips say so.
    node.runBtn.classList.toggle("is-inst", inst);
    node.askBtn.classList.toggle("is-inst", inst);
    var rt = wsT(inst ? "js.ucmd.run.inst.title" : "js.ucmd.run.title", name);
    node.runBtn.title = rt;
    node.runBtn.setAttribute("aria-label", rt);
    var at = wsT(inst ? "js.ucmd.ask.inst.title" : "js.ucmd.ask.title", name);
    node.askBtn.title = at;
    node.askBtn.setAttribute("aria-label", at);
    node.moreBtn.setAttribute("aria-expanded", open === "edit" ? "true" : "false");

    if (node.dw && node.dw.kind === "inst") ucmdSyncInst(node, c);
    ucmdSyncDirty(key);
  }

  // ucmdSyncDirty marks the [⋯] button (and an open Permanent Edit drawer's
  // footer) with the command's unsaved Permanent Edit draft.
  function ucmdSyncDirty(key) {
    var c = ucmdByKey[key], node = ucmdNodes[key];
    if (!c || !node) return;
    var dirty = ucmdEffective(c).saveDirty;
    node.el.classList.toggle("is-dirty", dirty);
    node.moreBtn.classList.toggle("has-dirty", dirty);
    var t = wsT(dirty ? "js.ucmd.more.dirty" : "js.ucmd.more.title");
    node.moreBtn.title = t;
    node.moreBtn.setAttribute("aria-label", t);
    if (node.dw && node.dw.kind === "edit") ucmdSyncEdit(node, c);
  }

  // ---- drawer open / close ---------------------------------------------------
  function ucmdOpenDrawer(key, kind) {
    var node = ucmdNodes[key], c = ucmdByKey[key];
    if (!node || !c) return;
    if (ucmdDrawer && ucmdDrawer.key === key && ucmdDrawer.kind === kind) {
      ucmdCloseDrawer(true);
      return;
    }
    ucmdCloseDrawer(false);
    ucmdDrawer = { key: key, kind: kind };
    if (kind === "inst") {
      var bl = ucmdEditorValue(c.line || "", true), bp = ucmdEditorValue(c.prompt || "", true);
      ucmdInst = { key: key, line: bl, prompt: bp, persist: false, baseLine: bl, basePrompt: bp };
    }
    node.dw = kind === "inst" ? ucmdBuildInst(node) : ucmdBuildEdit(node);
    node.dw.kind = kind;
    node.el.appendChild(node.dw.el);
    ucmdUpdateCard(node, c);
    node.dw.first.focus();
    if (typeof node.el.scrollIntoView === "function") node.el.scrollIntoView({ block: "nearest" });
    ucmdCheckHold();
    ucmdSyncHud();
  }
  // ucmdCloseDrawer folds the open drawer: an Instance Mode draft is dropped, a
  // Permanent Edit draft stays in ucmdDrafts (the [⋯] warning dot marks it).
  function ucmdCloseDrawer(refocus) {
    if (!ucmdDrawer) return;
    var key = ucmdDrawer.key, node = ucmdNodes[key];
    ucmdDrawer = null;
    ucmdInst = null;
    if (node) {
      if (node.dw && node.dw.el.parentNode) node.dw.el.parentNode.removeChild(node.dw.el);
      node.dw = null;
      if (ucmdByKey[key]) ucmdUpdateCard(node, ucmdByKey[key]);
      if (refocus) node.body.focus();
    }
    ucmdCheckHold();
    ucmdSyncHud();
  }

  // ---- Instance Mode drawer ----------------------------------------------------
  function ucmdBuildInst(node) {
    var key = node.key;
    var d = ucmdMk("div", "uc-drawer");
    d.setAttribute("data-kind", "inst");
    var dh = ucmdMk("div", "uc-dh");
    var pill = ucmdMk("span", "uc-pill inst");
    pill.setAttribute("data-pill", "");
    dh.appendChild(pill);
    dh.appendChild(ucmdMk("span", "", wsT("js.ucmd.inst.note")));
    d.appendChild(dh);

    var lf = ucmdMk("div", "uc-field");
    var lines = ucmdMk("span", "uc-lines");
    var ll = ucmdLabel(wsT("js.ucmd.form.line"));
    ll.appendChild(lines);
    lf.appendChild(ll);
    var codeIn = ucmdMk("textarea", "ucmd-inline-input is-cmd");
    codeIn.placeholder = wsT("js.ucmd.placeholder.cmd");
    codeIn.setAttribute("data-f", "line");
    var code = ucmdCodeEditor(codeIn);
    lf.appendChild(code.wrap);
    d.appendChild(lf);

    var pf = ucmdMk("label", "uc-field");
    pf.appendChild(ucmdLabel(wsT("js.ucmd.form.prompt"), wsT("js.ucmd.form.opt")));
    var prIn = ucmdMk("textarea", "ucmd-ta");
    prIn.rows = 2;
    prIn.placeholder = wsT("js.ucmd.placeholder.prompt");
    prIn.setAttribute("data-f", "prompt");
    pf.appendChild(prIn);
    d.appendChild(pf);

    // Shown only once the instance differs from the template.
    var meta = ucmdMk("div", "uc-meta");
    meta.hidden = true;
    var chkWrap = ucmdMk("label", "uc-chk");
    var chk = ucmdMk("input");
    chk.type = "checkbox";
    chk.setAttribute("data-f", "persist");
    chkWrap.appendChild(chk);
    chkWrap.appendChild(ucmdMk("span", "", wsT("js.ucmd.inst.persist")));
    var reset = ucmdMk("button", "uc-link", wsT("js.ucmd.inst.reset"));
    reset.type = "button";
    reset.setAttribute("data-act", "inst-reset");
    meta.appendChild(chkWrap);
    meta.appendChild(reset);
    d.appendChild(meta);

    var err = ucmdMk("div", "uc-err");
    err.setAttribute("role", "alert");
    err.hidden = true;
    d.appendChild(err);

    function sync() {
      var cur = ucmdByKey[key];
      if (cur) ucmdSyncDrawer(node, cur);
      ucmdCheckHold();
    }
    codeIn.addEventListener("input", function () {
      if (ucmdInst && ucmdInst.key === key) { ucmdInst.line = codeIn.value; sync(); }
    });
    prIn.addEventListener("input", function () {
      if (ucmdInst && ucmdInst.key === key) { ucmdInst.prompt = prIn.value; sync(); }
    });
    chk.addEventListener("change", function () {
      if (ucmdInst && ucmdInst.key === key) { ucmdInst.persist = !!chk.checked; sync(); }
    });
    reset.addEventListener("click", function () {
      var cur = ucmdByKey[key];
      if (!cur || !ucmdInst || ucmdInst.key !== key) return;
      ucmdInst.line = ucmdEditorValue(cur.line || "", true);
      ucmdInst.prompt = ucmdEditorValue(cur.prompt || "", true);
      ucmdInst.persist = false;
      sync();
    });
    return { el: d, first: codeIn, pill: pill, lines: lines, codeIn: codeIn, code: code, prIn: prIn, meta: meta, chk: chk, err: err };
  }

  // ucmdInstFollow keeps an untouched instance field in step with its template:
  // when the stored line or prompt changes under an open drawer (the agent
  // re-registered it, or a persisted run saved it) a field the user has not
  // edited adopts the new value instead of showing up as a phantom edit.
  function ucmdInstFollow(c) {
    var a = ucmdInst;
    if (!a || a.key !== ucmdKey(c)) return;
    var sl = ucmdEditorValue(c.line || "", true), sp = ucmdEditorValue(c.prompt || "", true);
    if (a.baseLine !== sl) {
      if (a.line === a.baseLine) a.line = sl;
      a.baseLine = sl;
    }
    if (a.basePrompt !== sp) {
      if (a.prompt === a.basePrompt) a.prompt = sp;
      a.basePrompt = sp;
    }
  }

  function ucmdSyncInst(node, c) {
    ucmdInstFollow(c);
    var dw = node.dw, ie = ucmdInstEff(c);
    if (ucmdInst && !ie.dirty) ucmdInst.persist = false;
    var persist = !!(ucmdInst && ucmdInst.persist);
    if (dw.codeIn.value !== ie.line) dw.codeIn.value = ie.line;
    ucmdCodePaint(dw.code);
    if (dw.prIn.value !== ie.prompt) dw.prIn.value = ie.prompt;
    ucmdSetText(dw.lines, wsTn("js.ucmd.ed.meta", ucmdLineCount(ie.line)));
    dw.code.wrap.classList.toggle("is-changed", ie.lineDirty);
    dw.prIn.classList.toggle("is-changed", ie.prDirty);
    dw.meta.hidden = !ie.dirty;
    if (dw.chk.checked !== persist) dw.chk.checked = persist;
    ucmdSetText(dw.pill, wsT(persist ? "js.ucmd.inst.badge.persist" : "js.ucmd.inst.badge"));
    dw.pill.classList.toggle("is-persist", persist);
  }

  // ---- Permanent Edit / Delete drawer -------------------------------------------
  function ucmdBuildEdit(node) {
    var key = node.key;
    var d = ucmdMk("div", "uc-drawer");
    d.setAttribute("data-kind", "edit");
    var dh = ucmdMk("div", "uc-dh");
    dh.appendChild(ucmdMk("span", "uc-pill edit", wsT("js.ucmd.edit.badge")));
    dh.appendChild(ucmdMk("span", "", wsT("js.ucmd.edit.note")));
    d.appendChild(dh);

    var opt = wsT("js.ucmd.form.opt");
    function input(field, mono, ph, max) {
      var i = ucmdMk("input", "ucmd-input" + (mono ? " mono" : ""));
      i.type = "text";
      i.maxLength = max;
      i.autocomplete = "off";
      i.spellcheck = false;
      i.placeholder = ph || "";
      i.setAttribute("data-f", field);
      i.addEventListener("input", function () { ucmdEdit(key, field, i.value, false); });
      i.addEventListener("keydown", function (ev) {
        if (ev.key !== "Enter" || ev.isComposing) return;
        ev.preventDefault();
        var cur = ucmdByKey[key];
        if (cur && ucmdEffective(cur).saveDirty) saveBtn.focus();
        else i.blur();
      });
      return i;
    }
    var grid = ucmdMk("div", "uc-grid2");
    var labelF = ucmdMk("label", "uc-field");
    labelF.appendChild(ucmdLabel(wsT("js.ucmd.form.label")));
    var labelIn = input("label", false, "", 80);
    labelF.appendChild(labelIn);
    var cwdF = ucmdMk("label", "uc-field");
    cwdF.appendChild(ucmdLabel(wsT("js.ucmd.form.cwd"), opt));
    var cwdIn = input("cwd", true, wsT("js.ucmd.form.cwd.ph"), 512);
    cwdF.appendChild(cwdIn);
    grid.appendChild(labelF);
    grid.appendChild(cwdF);
    d.appendChild(grid);

    var descF = ucmdMk("label", "uc-field");
    descF.appendChild(ucmdLabel(wsT("js.ucmd.edit.desc"), opt + " · " + wsT("js.ucmd.edit.desc.hint")));
    var descIn = input("description", false, wsT("js.ucmd.edit.desc.ph"), 256);
    descF.appendChild(descIn);
    d.appendChild(descF);

    var lf = ucmdMk("div", "uc-field");
    var lines = ucmdMk("span", "uc-lines");
    var ll = ucmdLabel(wsT("js.ucmd.form.line"));
    ll.appendChild(lines);
    lf.appendChild(ll);
    var codeIn = ucmdMk("textarea", "ucmd-inline-input is-cmd");
    codeIn.placeholder = wsT("js.ucmd.placeholder.cmd");
    codeIn.setAttribute("data-f", "line");
    var code = ucmdCodeEditor(codeIn);
    codeIn.addEventListener("input", function () { ucmdEdit(key, "line", codeIn.value, true); });
    lf.appendChild(code.wrap);
    d.appendChild(lf);

    var pf = ucmdMk("label", "uc-field");
    pf.appendChild(ucmdLabel(wsT("js.ucmd.form.prompt"), opt + " · " + wsT("js.ucmd.edit.prompt.hint")));
    var prIn = ucmdMk("textarea", "ucmd-ta");
    prIn.rows = 2;
    prIn.placeholder = wsT("js.ucmd.placeholder.prompt");
    prIn.setAttribute("data-f", "prompt");
    prIn.addEventListener("input", function () { ucmdEdit(key, "prompt", prIn.value, true); });
    pf.appendChild(prIn);
    d.appendChild(pf);

    var err = ucmdMk("div", "uc-err");
    err.setAttribute("role", "alert");
    err.hidden = true;
    d.appendChild(err);

    var foot = ucmdMk("div", "uc-foot");
    var delBtn = ucmdMk("button", "uc-tbtn del is-hold");
    delBtn.type = "button";
    delBtn.setAttribute("data-act", "del");
    delBtn.setAttribute("data-ucmd-key", key);
    var delIco = ucmdMk("span");
    delIco.appendChild(ucmdDelIcon());
    var delLab = ucmdMk("span", "uc-lab");
    delLab.appendChild(ucmdMk("span", "when-idle", wsT("js.ucmd.edit.delete")));
    delLab.appendChild(ucmdMk("span", "when-ready", wsT("js.ucmd.edit.delete.ready")));
    delBtn.appendChild(delIco);
    delBtn.appendChild(delLab);
    var tag = ucmdMk("span", "uc-dirtytag", "● " + wsT("js.ucmd.edit.dirty"));
    tag.hidden = true;
    var grow = ucmdMk("span", "uc-grow");
    var closeBtn = ucmdMk("button", "uc-btn uc-btn-quiet", wsT("js.ucmd.close"));
    closeBtn.type = "button";
    closeBtn.setAttribute("data-act", "close-drawer");
    closeBtn.addEventListener("click", function () { ucmdCloseDrawer(true); });
    var revBtn = ucmdMk("button", "uc-btn warn");
    revBtn.type = "button";
    revBtn.setAttribute("data-act", "revert");
    revBtn.disabled = true;
    revBtn.appendChild(ucmdUndoIcon());
    revBtn.appendChild(ucmdText(wsT("js.ucmd.edit.revert")));
    revBtn.addEventListener("click", function () {
      var cur = ucmdByKey[key];
      if (!cur) return;
      delete ucmdDrafts[key];
      ucmdDrawerError(key, "");
      ucmdUpdateCard(node, cur);
      ucmdCheckHold();
    });
    var saveBtn = ucmdMk("button", "uc-btn green");
    saveBtn.type = "button";
    saveBtn.setAttribute("data-act", "save");
    saveBtn.disabled = true;
    saveBtn.appendChild(ucmdSaveIcon());
    saveBtn.appendChild(ucmdText(wsT("js.ucmd.form.save")));
    saveBtn.addEventListener("click", function () {
      var cur = ucmdByKey[key];
      if (cur) ucmdSave(cur);
    });
    foot.appendChild(delBtn);
    foot.appendChild(tag);
    foot.appendChild(grow);
    foot.appendChild(closeBtn);
    foot.appendChild(revBtn);
    foot.appendChild(saveBtn);
    d.appendChild(foot);
    return {
      el: d, first: labelIn, err: err, lines: lines, code: code, codeIn: codeIn, prIn: prIn, tag: tag,
      inputs: { label: labelIn, cwd: cwdIn, description: descIn, line: codeIn, prompt: prIn },
      delBtn: delBtn, revBtn: revBtn, saveBtn: saveBtn
    };
  }

  function ucmdSyncEdit(node, c) {
    var dw = node.dw, eff = ucmdEffective(c), key = node.key;
    var saving = ucmdBusy[key] === "save", busy = !!ucmdBusy[key];
    UCMD_FIELDS.forEach(function (f) {
      var inp = dw.inputs[f], multi = f === "line" || f === "prompt";
      // A draft is shown verbatim (it came from the editor); an untouched field
      // shows its normalized stored value.
      var target = eff[f + "Dirty"] ? eff[f] : ucmdEditorValue(eff[f], multi);
      if (inp.value !== target) inp.value = target;
      inp.readOnly = saving;
      (f === "line" ? dw.code.wrap : inp).classList.toggle("is-changed", eff[f + "Dirty"]);
    });
    ucmdCodePaint(dw.code);
    ucmdSetText(dw.lines, wsTn("js.ucmd.ed.meta", ucmdLineCount(dw.codeIn.value)));
    dw.saveBtn.disabled = busy || !eff.saveDirty;
    dw.revBtn.disabled = saving || !eff.saveDirty;
    dw.delBtn.disabled = busy;
    var dt = wsT("js.ucmd.remove", c.label || c.id);
    dw.delBtn.title = dt;
    dw.delBtn.setAttribute("aria-label", dt);
    dw.tag.hidden = !eff.saveDirty;
  }

  function ucmdSyncDrawer(node, c) {
    if (node.dw.kind === "inst") ucmdSyncInst(node, c);
    else ucmdSyncEdit(node, c);
  }
