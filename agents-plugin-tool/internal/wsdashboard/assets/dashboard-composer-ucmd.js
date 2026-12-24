// User commands v3: compact always-visible .cbadges trigger button after
// #bgbadge and a floating borderless popover above #composer. Each command is
// one 40px row keyed by source+id (scope badge, title, prompt glyph, cwd chip,
// right-side [▶] [↗] [⋯]). A row-body click opens its single shared accordion
// drawer in Instance Mode (a one-off edit of the bash command and prompt, sent
// with the row's own ▶/↗); [⋯] opens the Permanent Edit / Delete drawer (see
// dashboard-composer-ucmd-card.js). ▶ / ↗ / delete confirm by 1s
// press-and-hold (WsHoldConfirm): with the drawer closed they dispatch the saved
// template, with the row's Instance Mode drawer open the edited instance.
// Inline Create form and agent request, and composer-preserving Ask Agent
// dispatch, are unchanged.
  var ucmdEnabled = cexecEnabled;
  var ucmdDrawer = null, ucmdInst = null, ucmdFormLine = null;
  var ucmdList = [], ucmdRev = "", ucmdDirty = false, ucmdDenied = false;
  var ucmdOpen = false, ucmdAdding = false, ucmdFetching = false;
  var ucmdBusy = Object.create(null), ucmdDrafts = Object.create(null);
  var ucmdByKey = Object.create(null), ucmdNodes = Object.create(null);
  var ucmdBadge = null, ucmdBadgeCnt = null, ucmdPop = null;
  var ucmdCountEl = null, ucmdSubEl = null, ucmdAddBtn = null;
  var ucmdForm = null, ucmdFormErr = null, ucmdFormSave = null;
  var ucmdAddMode = "agent", ucmdAgentBox = null, ucmdAgentTa = null, ucmdAgentErr = null, ucmdAgentSend = null;
  var ucmdAgentSending = false, ucmdMcpOpen = false;
  var ucmdEmptyEl = null, ucmdListEl = null;
  var ucmdAttemptKey = "ws.ucmd.attempt." + rid, ucmdGuardMs = 600, ucmdGen = 0;
  var UCMD_HOLD_MS = 1000, ucmdHold = null, ucmdHoldControl = null;
  var UCMD_FIELDS = ["label", "description", "cwd", "line", "prompt"];
  // Hold status keys by action; irun / iask are the Instance Mode variants.
  var UCMD_SUB_HOLDING = {
    run: "js.ucmd.sub.holding.run",
    ask: "js.ucmd.sub.holding.ask",
    irun: "js.ucmd.sub.holding.irun",
    iask: "js.ucmd.sub.holding.iask",
    del: "js.ucmd.sub.holding.del"
  };
  var UCMD_SUB_READY = {
    run: "js.ucmd.sub.ready.run",
    ask: "js.ucmd.sub.ready.ask",
    irun: "js.ucmd.sub.ready.irun",
    iask: "js.ucmd.sub.ready.iask",
    del: "js.ucmd.sub.ready.del"
  };
  var UCMD_EARLY = {
    run: "js.ucmd.hold.early.run",
    ask: "js.ucmd.hold.early.ask",
    del: "js.ucmd.hold.early.del"
  };

  function ucmdKey(c) {
    return (c && c.source ? c.source : "agent") + ":" + (c ? c.id : "");
  }
  // The attempt in flight per command (submission id, displayed revision,
  // effective line and cwd) is stored in sessionStorage and cleared once the
  // daemon settles it. Keyed by source:id so agent and user scopes never collide.
  function ucmdAttempts() {
    try {
      var a = JSON.parse(window.sessionStorage.getItem(ucmdAttemptKey) || "{}");
      return Object.assign(Object.create(null), a && typeof a === "object" ? a : {});
    } catch (e) { return Object.create(null); }
  }
  function ucmdSaveAttempts(a) {
    try { window.sessionStorage.setItem(ucmdAttemptKey, JSON.stringify(a)); } catch (e) {}
  }

  function ucmdSetSub(i18nKey, cls) {
    if (!ucmdSubEl) return;
    ucmdSubEl.textContent = wsT(i18nKey || "js.ucmd.sub.default");
    ucmdSubEl.className = "ucmd-pop-sub" + (cls ? " " + cls : "");
  }
  function ucmdResetSub() { ucmdSetSub("js.ucmd.sub.default", ""); }

  function ucmdSyncHud() {
    if (typeof xhLayout === "function") xhLayout();
  }
  function ucmdHoldBusy() {
    return !!(window.WsHoldConfirm && (
      (typeof window.WsHoldConfirm.isHolding === "function" && window.WsHoldConfirm.isHolding()) ||
      (typeof window.WsHoldConfirm.wasJustCancelled === "function" && window.WsHoldConfirm.wasJustCancelled())
    ));
  }

  function ucmdBuildForm() {
    var form = doc.createElement("form");
    form.className = "ucmd-add-form";
    form.hidden = true;
    form.noValidate = true;

    var hd = doc.createElement("div");
    hd.className = "ucmd-form-hd";
    var ht = doc.createElement("span");
    ht.textContent = wsT("js.ucmd.form.title");
    var hs = doc.createElement("span");
    hs.className = "ucmd-form-sub";
    hs.textContent = wsT("js.ucmd.form.sub");
    hd.appendChild(ht);
    hd.appendChild(hs);
    form.appendChild(hd);

    function makeField(name, labelText, opt, ph, kind, maxLen) {
      var wrap = doc.createElement("label");
      wrap.className = "ucmd-field";
      var lbl = doc.createElement("span");
      lbl.className = "ucmd-lbl";
      lbl.textContent = labelText;
      if (opt) {
        var o = doc.createElement("span");
        o.className = "ucmd-lbl-opt";
        o.textContent = wsT("js.ucmd.form.opt");
        lbl.appendChild(o);
      }
      var inp = doc.createElement(kind === "ta" || kind === "code" ? "textarea" : "input");
      if (kind === "ta") {
        inp.className = "ucmd-ta";
        inp.rows = 2;
      } else if (kind === "code") {
        inp.className = "ucmd-form-code";
      } else {
        inp.type = "text";
        inp.className = kind === "mono" ? "ucmd-input is-mono" : "ucmd-input";
      }
      inp.setAttribute("data-f", name);
      inp.placeholder = ph;
      inp.maxLength = maxLen;
      inp.autocomplete = "off";
      inp.spellcheck = false;
      wrap.appendChild(lbl);
      if (kind !== "code") {
        wrap.appendChild(inp);
        return wrap;
      }
      // The new command's shell line uses the same highlighted editor as
      // the tiles; Enter submits, Shift+Enter adds a line.
      var ed = ucmdFormLine = ucmdCodeEditor(inp);
      inp.addEventListener("input", function () { ucmdCodePaint(ed); });
      inp.addEventListener("keydown", function (ev) {
        if (ev.key === "Enter" && !ev.shiftKey && !ev.isComposing) {
          ev.preventDefault();
          ucmdCreateSubmit();
        }
      });
      ucmdCodePaint(ed);
      wrap.appendChild(ed.wrap);
      return wrap;
    }

    var grid = doc.createElement("div");
    grid.className = "ucmd-grid2";
    grid.appendChild(makeField("label", wsT("js.ucmd.form.label"), false, wsT("js.ucmd.form.label.ph"), "text", 80));
    grid.appendChild(makeField("cwd", wsT("js.ucmd.form.cwd"), true, wsT("js.ucmd.form.cwd.ph"), "mono", 256));
    form.appendChild(grid);
    form.appendChild(makeField("line", wsT("js.ucmd.form.line"), false, wsT("js.ucmd.form.line.ph"), "code", 2048));
    form.appendChild(makeField("prompt", wsT("js.ucmd.form.prompt"), true, wsT("js.ucmd.form.prompt.ph"), "ta", 2048));

    ucmdFormErr = doc.createElement("div");
    ucmdFormErr.className = "ucmd-form-err";
    ucmdFormErr.setAttribute("role", "alert");
    ucmdFormErr.hidden = true;
    form.appendChild(ucmdFormErr);

    var acts = doc.createElement("div");
    acts.className = "ucmd-form-acts";
    var back = doc.createElement("button");
    back.type = "button";
    back.className = "ucmd-link-btn";
    back.setAttribute("data-act", "agent");
    back.textContent = wsT("js.ucmd.agent.back");
    back.addEventListener("click", function () { ucmdSetAddMode("agent"); });
    acts.appendChild(back);
    var cancel = doc.createElement("button");
    cancel.type = "button";
    cancel.className = "ucmd-btn-ghost";
    cancel.textContent = wsT("js.ucmd.form.cancel");
    cancel.addEventListener("click", function () { ucmdSetAdding(false); });
    ucmdFormSave = doc.createElement("button");
    ucmdFormSave.type = "submit";
    ucmdFormSave.className = "ucmd-btn-save";
    ucmdFormSave.textContent = wsT("js.ucmd.form.save");
    acts.appendChild(cancel);
    acts.appendChild(ucmdFormSave);
    form.appendChild(acts);

    form.addEventListener("submit", function (ev) {
      ev.preventDefault();
      ucmdCreateSubmit();
    });
    return form;
  }

  // The agent-request box (the default of "+ New command"): a natural-language
  // textarea whose Send posts a <ws:ucmd-add> turn with the tool guidance; the
  // four-field manual form is one link away (ucmdSetAddMode).
  function ucmdAddGuidance() {
    return [
      "To handle this request, call the MCP tool `session.register_user_command` to register a user command for the current worktree.",
      '(Harnesses with callFallback, such as `agy`, call it as `call(tool: "session.register_user_command", arguments: {...})`.)',
      "",
      "Required arguments:",
      "- session_key: your lead session key",
      "- id: a stable command id (`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)",
      "- label: the button's display name (max 64 chars)",
      "- line: the bash command or script to run (the command line, max 4KiB)",
      "",
      "Optional arguments:",
      "- description: a one-line description (max 256 chars)",
      "- prompt: the default instruction sent when the user asks the agent with the ask button (max 4KiB)",
      "- cwd: working directory relative to the worktree (max 512B)",
      "",
      "Storage: kept per worktree in SQLite and persists across restarts (max 32 commands per worktree)."
    ].join("\n");
  }

  function ucmdAddText(request) {
    return [
      '<ws:ucmd-add scope="worktree" tool="session.register_user_command">',
      "  <request>" + ucmdEscapeXml(request, false) + "</request>",
      "  <mcp-guidance>",
      ucmdEscapeXml(ucmdAddGuidance(), false),
      "  </mcp-guidance>",
      "</ws:ucmd-add>"
    ].join("\n");
  }

  function ucmdAgentError(on) {
    if (!ucmdAgentErr) return;
    ucmdAgentErr.hidden = !on;
    ucmdAgentErr.textContent = on ? wsT("js.ucmd.agent.err") : "";
  }

  function ucmdAgentSubmit() {
    if (ucmdAgentSending || !ucmdAgentTa) return;
    var request = ucmdAgentTa.value.trim();
    if (!request) {
      ucmdAgentError(true);
      ucmdAgentTa.focus();
      return;
    }
    ucmdAgentError(false);
    ucmdAgentSending = true;
    if (ucmdAgentSend) ucmdAgentSend.disabled = true;
    post("message", {
      utcOffsetMinutes: -new Date().getTimezoneOffset(),
      text: ucmdAddText(request),
      chips: [],
      topics: [],
      mentions: []
    }, function (ok, ans) {
      ucmdAgentSending = false;
      if (ucmdAgentSend) ucmdAgentSend.disabled = false;
      if (ok) {
        ucmdAgentTa.value = "";
        ucmdClosePopover(false);
        noteOk(wsT("js.ucmd.agent.sent"));
      } else {
        noteWarn(wsT("js.send.fail", ans));
      }
    });
  }

  function ucmdBuildAgentBox() {
    var box = doc.createElement("div");
    box.className = "ucmd-agent-box";
    box.hidden = true;

    var hd = doc.createElement("div");
    hd.className = "ucmd-agent-hd";
    var row = doc.createElement("div");
    row.className = "ucmd-agent-title-row";
    var h = doc.createElement("h3");
    h.className = "ucmd-agent-title";
    var dot = doc.createElement("span");
    dot.className = "ucmd-agent-title-dot";
    h.appendChild(dot);
    var ht = doc.createElement("span");
    ht.textContent = wsT("js.ucmd.agent.title");
    h.appendChild(ht);
    row.appendChild(h);
    var sub = doc.createElement("p");
    sub.className = "ucmd-agent-sub";
    sub.textContent = wsT("js.ucmd.agent.sub");
    hd.appendChild(row);
    hd.appendChild(sub);
    box.appendChild(hd);

    var ta = ucmdAgentTa = doc.createElement("textarea");
    ta.className = "ucmd-agent-ta";
    ta.placeholder = wsT("js.ucmd.agent.ph");
    ta.maxLength = 2048;
    ta.spellcheck = false;
    ta.addEventListener("input", function () { ucmdAgentError(false); });
    ta.addEventListener("keydown", function (ev) {
      if (ev.isComposing) return;
      if (ev.key === "Enter" && !ev.shiftKey) {
        ev.preventDefault();
        ucmdAgentSubmit();
      }
    });
    box.appendChild(ta);

    var chips = doc.createElement("div");
    chips.className = "ucmd-quick-chips";
    var lbl = doc.createElement("span");
    lbl.className = "ucmd-quick-lbl";
    lbl.textContent = wsT("js.ucmd.agent.chips");
    chips.appendChild(lbl);
    [
      ["js.ucmd.agent.chip.1", "js.ucmd.agent.chip.1.req"],
      ["js.ucmd.agent.chip.2", "js.ucmd.agent.chip.2.req"],
      ["js.ucmd.agent.chip.3", "js.ucmd.agent.chip.3.req"]
    ].forEach(function (k) {
      var b = doc.createElement("button");
      b.type = "button";
      b.className = "ucmd-qchip";
      b.textContent = wsT(k[0]);
      b.addEventListener("click", function () {
        ta.value = wsT(k[1]);
        ucmdAgentError(false);
        ta.focus();
      });
      chips.appendChild(b);
    });
    box.appendChild(chips);

    var det = doc.createElement("details");
    det.className = "ucmd-mcp-details";
    det.open = ucmdMcpOpen;
    det.addEventListener("toggle", function () { ucmdMcpOpen = det.open; });
    var sum = doc.createElement("summary");
    sum.className = "ucmd-mcp-summary";
    var left = doc.createElement("span");
    left.className = "ucmd-mcp-sum-left";
    var lt = doc.createElement("span");
    lt.textContent = wsT("js.ucmd.agent.mcp");
    left.appendChild(lt);
    var pill = doc.createElement("code");
    pill.className = "ucmd-mcp-pill";
    pill.textContent = "session.register_user_command";
    left.appendChild(pill);
    var more = doc.createElement("span");
    more.textContent = wsT("js.ucmd.agent.mcp.more");
    sum.appendChild(left);
    sum.appendChild(more);
    var mbody = doc.createElement("div");
    mbody.className = "ucmd-mcp-body";
    mbody.textContent = wsT("js.ucmd.agent.mcp.body");
    var code = doc.createElement("pre");
    code.className = "ucmd-mcp-code";
    code.textContent = "tool: session.register_user_command\nrequired: session_key, id, label, line\noptional: description, prompt, cwd";
    mbody.appendChild(code);
    det.appendChild(sum);
    det.appendChild(mbody);
    box.appendChild(det);

    ucmdAgentErr = doc.createElement("p");
    ucmdAgentErr.className = "ucmd-form-err";
    ucmdAgentErr.setAttribute("role", "alert");
    ucmdAgentErr.hidden = true;
    box.appendChild(ucmdAgentErr);

    var foot = doc.createElement("div");
    foot.className = "ucmd-agent-foot";
    var sw = doc.createElement("button");
    sw.type = "button";
    sw.className = "ucmd-link-btn";
    sw.setAttribute("data-act", "manual");
    sw.textContent = wsT("js.ucmd.agent.manual");
    sw.addEventListener("click", function () { ucmdSetAddMode("manual"); });
    var grp = doc.createElement("div");
    grp.className = "ucmd-btn-group";
    var cancel = doc.createElement("button");
    cancel.type = "button";
    cancel.className = "ucmd-btn-cancel";
    cancel.textContent = wsT("js.ucmd.form.cancel");
    cancel.addEventListener("click", function () { ucmdSetAdding(false); });
    ucmdAgentSend = doc.createElement("button");
    ucmdAgentSend.type = "button";
    ucmdAgentSend.className = "ucmd-btn-primary";
    ucmdAgentSend.setAttribute("data-act", "send");
    ucmdAgentSend.textContent = wsT("js.ucmd.agent.send");
    ucmdAgentSend.addEventListener("click", ucmdAgentSubmit);
    grp.appendChild(cancel);
    grp.appendChild(ucmdAgentSend);
    foot.appendChild(sw);
    foot.appendChild(grp);
    box.appendChild(foot);
    return box;
  }

  function ucmdEnsureUI() {
    if (ucmdBadge || !composer || !ucmdEnabled) return;

    // 1) The rightmost pill of .sbwrap: a green play glyph and the count.
    ucmdBadge = doc.createElement("button");
    ucmdBadge.type = "button";
    ucmdBadge.id = "ucmdbadge";
    ucmdBadge.className = "ucmd-trigger is-empty";
    ucmdBadge.setAttribute("aria-expanded", "false");
    ucmdBadge.setAttribute("aria-haspopup", "dialog");
    ucmdBadge.setAttribute("aria-label", wsT("js.ucmd.trigger.title", "0"));
    ucmdBadge.title = wsT("js.ucmd.trigger.title", "0");
    var play = ucmdPlayIcon();
    play.setAttribute("class", "ucmd-play");
    ucmdBadge.appendChild(play);
    ucmdBadgeCnt = doc.createElement("span");
    ucmdBadgeCnt.className = "ucmd-trigger-cnt";
    ucmdBadge.appendChild(ucmdBadgeCnt);
    ucmdBadge.addEventListener("click", function () {
      if (ucmdOpen) ucmdClosePopover();
      else ucmdOpenPopover();
    });

    var wrap = ((composer.parentNode && composer.parentNode.querySelector(".cbadges .sbwrap")) || composer.querySelector(".cbadges .sbwrap")) || ((composer.parentNode && composer.parentNode.querySelector(".cbadges")) || composer.querySelector(".cbadges"));
    if (wrap) wrap.appendChild(ucmdBadge);
    if (typeof xhRo !== "undefined" && xhRo) xhRo.observe(ucmdBadge);

    // 2) Floating borderless popover anchored above #composer.
    ucmdPop = doc.createElement("div");
    ucmdPop.className = "ucmd-pop";
    ucmdPop.setAttribute("role", "dialog");
    ucmdPop.setAttribute("aria-label", wsT("js.ucmd.aria"));
    ucmdPop.hidden = true;

    var hd = doc.createElement("div");
    hd.className = "ucmd-pop-hd";
    var titleWrap = doc.createElement("span");
    titleWrap.className = "ucmd-pop-title";
    var ico = doc.createElement("span");
    ico.className = "ucmd-pop-ico";
    ico.appendChild(ucmdTermIcon(14));
    var titleTxt = doc.createElement("span");
    titleTxt.textContent = wsT("js.ucmd.title");
    ucmdCountEl = doc.createElement("span");
    ucmdCountEl.className = "ucmd-count";
    titleWrap.appendChild(ico);
    titleWrap.appendChild(titleTxt);
    titleWrap.appendChild(ucmdCountEl);

    ucmdSubEl = doc.createElement("span");
    ucmdSubEl.className = "ucmd-pop-sub";
    ucmdResetSub();

    ucmdAddBtn = doc.createElement("button");
    ucmdAddBtn.type = "button";
    ucmdAddBtn.className = "ucmd-add-btn";
    ucmdAddBtn.textContent = wsT("js.ucmd.add");
    ucmdAddBtn.setAttribute("aria-expanded", "false");
    ucmdAddBtn.addEventListener("click", function () { ucmdSetAdding(!ucmdAdding); });

    var closeBtn = doc.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "ucmd-close-btn";
    closeBtn.appendChild(ucmdIcon(15, [ucmdPath("M18 6 6 18"), ucmdPath("m6 6 12 12")]));
    closeBtn.title = wsT("js.ucmd.close");
    closeBtn.setAttribute("aria-label", wsT("js.ucmd.close"));
    closeBtn.addEventListener("click", function () { ucmdClosePopover(true); });

    hd.appendChild(titleWrap);
    hd.appendChild(ucmdSubEl);
    hd.appendChild(ucmdAddBtn);
    hd.appendChild(closeBtn);
    ucmdPop.appendChild(hd);

    var body = doc.createElement("div");
    body.className = "ucmd-pop-body";

    ucmdAgentBox = ucmdBuildAgentBox();
    body.appendChild(ucmdAgentBox);
    ucmdForm = ucmdBuildForm();
    body.appendChild(ucmdForm);

    ucmdEmptyEl = doc.createElement("div");
    ucmdEmptyEl.className = "ucmd-empty";
    var emptyText = doc.createElement("div");
    var emptyStrong = doc.createElement("strong");
    emptyStrong.textContent = wsT("js.ucmd.empty");
    var emptySub = doc.createElement("span");
    emptySub.className = "ucmd-empty-sub";
    emptySub.textContent = wsT("js.ucmd.empty.sub");
    emptyText.appendChild(emptyStrong);
    emptyText.appendChild(emptySub);
    var emptyCta = doc.createElement("button");
    emptyCta.type = "button";
    emptyCta.className = "ucmd-add-btn";
    emptyCta.textContent = wsT("js.ucmd.add");
    emptyCta.addEventListener("click", function () { ucmdSetAdding(true); });
    ucmdEmptyEl.appendChild(emptyText);
    ucmdEmptyEl.appendChild(emptyCta);
    body.appendChild(ucmdEmptyEl);

    ucmdListEl = doc.createElement("div");
    ucmdListEl.className = "ucmd-list";
    ucmdListEl.setAttribute("role", "list");
    ucmdListEl.setAttribute("aria-label", wsT("js.ucmd.aria"));
    body.appendChild(ucmdListEl);

    ucmdPop.appendChild(body);
    composer.appendChild(ucmdPop);

    if (window.WsHoldConfirm && typeof window.WsHoldConfirm.delegate === "function") {
      ucmdHoldControl = window.WsHoldConfirm.delegate(ucmdListEl, ".is-hold[data-ucmd-key]", {
        mode: "radial",
        duration: UCMD_HOLD_MS,
        canStart: function (btn) {
          if (btn.disabled) return false;
          var key = btn.getAttribute("data-ucmd-key") || "";
          return !!ucmdByKey[key] && !ucmdBusy[key];
        },
        onStart: function (btn) {
          var act = btn.getAttribute("data-act") || "";
          var key = btn.getAttribute("data-ucmd-key") || "";
          var c = ucmdByKey[key];
          ucmdHold = { key: key, act: act, command: c, plan: ucmdHoldPlan(c, act) };
          ucmdSetSub(UCMD_SUB_HOLDING[ucmdHold.plan.sub], "is-holding-" + act);
        },
        onReady: function (btn) {
          if (ucmdHold) ucmdSetSub(UCMD_SUB_READY[ucmdHold.plan.sub], "is-holding-" + (btn.getAttribute("data-act") || ""));
        },
        onCancel: function (btn, reason) {
          ucmdHold = null;
          ucmdResetSub();
          if (reason === "early-release") {
            var act = btn.getAttribute("data-act") || "";
            if (UCMD_EARLY[act]) noteWarn(wsT(UCMD_EARLY[act]));
          }
        },
        onConfirm: function () {
          var hold = ucmdHold;
          ucmdHold = null;
          ucmdResetSub();
          if (!hold || !ucmdHoldCurrent(hold)) return;
          if (hold.act === "run") ucmdRun(hold.command, hold.plan);
          else if (hold.act === "ask") ucmdAsk(hold.command, hold.plan);
          else if (hold.act === "del") ucmdRemove(hold.command);
        }
      });
    }

    doc.addEventListener("mousedown", function (ev) {
      if (!ucmdOpen || ucmdHoldBusy()) return;
      if (ucmdPop.contains(ev.target) || ucmdBadge.contains(ev.target)) return;
      ucmdClosePopover(false);
    });
    doc.addEventListener("keydown", function (ev) {
      if (!ucmdOpen || ev.key !== "Escape" || ev.isComposing) return;
      if (ucmdHoldBusy()) return;
      ev.preventDefault();
      ev.stopPropagation();
      if (ucmdDrawer) ucmdCloseDrawer(true);
      else if (ucmdAdding) ucmdSetAdding(false);
      else ucmdClosePopover(true);
    });
    ucmdSyncHud();
  }

  var ucmdLoadedGen = -1;
  function ucmdOpenPopover() {
    if (!ucmdEnabled || ucmdDenied) return;
    ucmdEnsureUI();
    if (!ucmdPop) return;
    ucmdOpen = true;
    if (ucmdLoadedGen !== ucmdGen && !ucmdFetching) ucmdFetch();
    ucmdPop.hidden = false;
    ucmdBadge.setAttribute("aria-expanded", "true");
    ucmdResetSub();
    ucmdRender();
  }
  function ucmdClosePopover(refocus) {
    if (!ucmdOpen) return;
    if (ucmdHoldControl) ucmdHoldControl.cancel();
    ucmdCloseDrawer(false);
    ucmdOpen = false;
    ucmdAdding = false;
    if (ucmdPop) ucmdPop.hidden = true;
    if (ucmdForm) ucmdForm.hidden = true;
    if (ucmdAgentBox) ucmdAgentBox.hidden = true;
    if (ucmdAddBtn) {
      ucmdAddBtn.classList.remove("is-active");
      ucmdAddBtn.setAttribute("aria-expanded", "false");
    }
    if (ucmdBadge) {
      ucmdBadge.setAttribute("aria-expanded", "false");
      if (refocus) ucmdBadge.focus();
    }
    ucmdResetSub();
  }
  function ucmdSetAdding(on) {
    ucmdAdding = !!on;
    if (ucmdAdding) {
      ucmdAddMode = "agent";
      ucmdCloseDrawer(false);
    }
    ucmdSyncAddSurface(ucmdAdding);
  }
  // ucmdSetAddMode switches an open add surface between the agent request and
  // the manual four-field form (the typed text of each is kept).
  function ucmdSetAddMode(mode) {
    ucmdAddMode = mode === "manual" ? "manual" : "agent";
    ucmdAdding = true;
    ucmdSyncAddSurface(true);
  }
  function ucmdSyncAddSurface(focus) {
    var manual = ucmdAdding && ucmdAddMode === "manual";
    if (ucmdForm) ucmdForm.hidden = !manual;
    if (ucmdAgentBox) ucmdAgentBox.hidden = !(ucmdAdding && !manual);
    if (ucmdAddBtn) {
      ucmdAddBtn.classList.toggle("is-active", ucmdAdding);
      ucmdAddBtn.setAttribute("aria-expanded", ucmdAdding ? "true" : "false");
    }
    if (ucmdFormErr) { ucmdFormErr.hidden = true; ucmdFormErr.textContent = ""; }
    ucmdAgentError(false);
    ucmdSyncEmpty();
    if (!ucmdAdding || !focus) return;
    var first = manual ? ucmdForm && ucmdForm.querySelector('[data-f="label"]') : ucmdAgentTa;
    if (first) first.focus();
  }
