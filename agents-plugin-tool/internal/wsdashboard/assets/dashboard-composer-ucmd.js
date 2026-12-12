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

    // 1) Insert after #bgbadge, falling back to #sbadge
    ucmdBadge = doc.createElement("button");
    ucmdBadge.type = "button";
    ucmdBadge.id = "ucmdbadge";
    ucmdBadge.className = "ucmd-trigger is-empty";
    ucmdBadge.setAttribute("aria-expanded", "false");
    ucmdBadge.setAttribute("aria-haspopup", "dialog");
    ucmdBadge.setAttribute("aria-label", wsT("js.ucmd.trigger.title", "0"));
    ucmdBadge.title = wsT("js.ucmd.trigger.title", "0");
    ucmdBadge.appendChild(ucmdTermIcon(13));
    ucmdBadgeCnt = doc.createElement("span");
    ucmdBadgeCnt.className = "ucmd-trigger-cnt";
    ucmdBadge.appendChild(ucmdBadgeCnt);
    ucmdBadge.addEventListener("click", function () {
      if (ucmdOpen) ucmdClosePopover();
      else ucmdOpenPopover();
    });

    var wrap = ((composer.parentNode && composer.parentNode.querySelector(".cbadges .sbwrap")) || composer.querySelector(".cbadges .sbwrap")) || ((composer.parentNode && composer.parentNode.querySelector(".cbadges")) || composer.querySelector(".cbadges"));
    if (wrap) {
      var sb = $("bgbadge") || $("sbadge");
      wrap.insertBefore(ucmdBadge, sb && sb.parentNode === wrap ? sb.nextSibling : null);
    }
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
