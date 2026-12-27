  // The spawn modal for one worktree or plain folder (v3 hybrid layout):
  // header with inline searchable Named Tier pill + close button, hero Start
  // CTA with live launch summary, full-width Harness segmented bar, matched
  // side-by-side Model combobox + horizontal Effort drag knob, and a quiet
  // recessed tonal footer band holding permission capsules (with collapsed
  // Advanced native modes), plugin isolation and embedded session controls.
  // Start spawns the session and opens its page; a refused or failed spawn
  // shows in the modal's error line and keeps it open.
  // A picked permission level decides the native mode; Start re-reads the
  // daemon's support, and "full" first opens the warning, whose grant alone
  // carries permission_full_ack. A re-read that finds no support sends nothing
  // and says so (P.dropped): the user may then start on a native mode by hand.
  // A daemon that refuses the selection route (P.refused) is shown, and Start
  // becomes a re-check; nothing is resent on the legacy route.
  var LEAD_DANGER_MODE = { bypassPermissions: 1, "danger-full-access": 1 };
  // The label route's limit (maxLabelRunes in label_route.go).
  var LEAD_LABEL_MAX = 64;
  function leadHarnessDisabled(k) {
    return typeof wsDisabledHarness === "function" && wsDisabledHarness(k);
  }
  // leadLabelClean is the label the field holds as the route reads it: control
  // characters become spaces, the ends are trimmed, and at most LEAD_LABEL_MAX
  // characters stay.
  function leadLabelClean(text) {
    var v = String(text || "").replace(/[\u0000-\u001f\u007f-\u009f\u2028\u2029]+/g, " ").trim();
    return Array.from(v).slice(0, LEAD_LABEL_MAX).join("").trim();
  }
  function rpLeadMake() {
    var P = { gen: 0, busy: false, loading: false, root: "", harness: "claude", model: "", effort: "", mode: "", iso: "default", level: "", dropped: "", refused: 0, statusText: "", workflowMode: "", wmWorkspaceDefault: "wsflow", wmPlainFolder: false };
    var settingsKey = "ws.dashboard.newSession", saved = {}, picks = Object.create(null);
    function readSettings() {
      try {
        var v = JSON.parse(localStorage.getItem(settingsKey));
        return v && typeof v === "object" && !Array.isArray(v) ? v : {};
      } catch (_) { return {}; }
    }
    function pick(k) {
      var v = picks[k];
      return v && typeof v === "object" && !Array.isArray(v) ? v : {};
    }
    function defaultMode(k) {
      var modes = leadModes(k), h = supHarness(k) || {};
      var preferred = h.default_permission_mode || { claude: "auto", codex: "danger-full-access", agy: "bypass", werk: "full-access" }[k];
      return modes.indexOf(preferred) >= 0 ? preferred : modes[0] || "";
    }
    function setValues(k, v) {
      var modes = leadModes(k);
      P.model = v.model || "";
      P.effort = v.effort || "";
      P.mode = modes.indexOf(v.mode) >= 0 ? v.mode : defaultMode(k);
    }
    function showPick(k) {
      var v = pick(k), models = leadModels(k, "", true), model = leadModelKey(v.model, v.provider);
      setValues(k, { model: models.indexOf(model) >= 0 ? model : "", effort: v.effort || "", mode: v.mode });
      P.iso = v.iso === "isolated" ? "isolated" : "default";
      permDraw();
    }
    function modelOff() {
      return P.busy || P.loading || off(P.harness) || (!leadModels(P.harness, "", true).length && !P.model);
    }
    function effortOff() {
      return P.busy || P.loading || off(P.harness) || (!leadEfforts(P.harness, P.model).length && !P.effort);
    }
    function freeMode() {
      var modes = leadModes(P.harness);
      if (off(P.harness) || !modes.length) return "";
      return modes.indexOf(P.mode) >= 0 ? P.mode : defaultMode(P.harness);
    }
    function currentPick() {
      var chosen = leadModelPick(modelOff() ? "" : P.model);
      chosen.mode = freeMode();
      chosen.effort = effortOff() ? "" : P.effort;
      chosen.iso = P.iso;
      return chosen;
    }
    var el = P.el = rpPop(wsT("js.lead.title"));
    if (el.classList && el.classList.add) el.classList.add("ns-modal");
    else if (el.classList) el.classList.toggle("ns-modal", true);
    var xBtn = el.appendChild(rpBtn("ns-x", "×"));
    xBtn.setAttribute("aria-label", wsT("js.lead.ns.close"));
    xBtn.title = wsT("js.lead.ns.close");

    // Header: title + location
    var hd = el.appendChild(mk("div", "ns-hd"));
    hd.appendChild(mk("h1", "sphd", wsT("js.lead.title")));
    var loc = hd.appendChild(mk("div", "sploc ns-loc"));

    // Two symmetric recessed wells: core run setup on the left; permission,
    // workflow, and session controls on the right. At narrow viewports the
    // stylesheet stacks them into one column and the workflow and session
    // control cards become accordion sections (pure CSS, no layout reads).
    var nsBody = el.appendChild(mk("div", "ns-body"));
    var colL = nsBody.appendChild(mk("div", "ns-col ns-col-l"));
    colL.appendChild(mk("div", "ns-eyebrow", wsT("js.lead.ns.col.core")));
    var colR = nsBody.appendChild(mk("div", "ns-col ns-col-r"));
    colR.appendChild(mk("div", "ns-eyebrow", wsT("js.lead.ns.col.session")));
    var accs = [];
    function setAcc(tg, open) { tg.setAttribute("aria-expanded", String(!!open)); }
    function accordion(cls, title) {
      var box = colR.appendChild(mk("div", "ns-card ns-acc " + cls));
      var tg = box.appendChild(rpBtn("ns-acc-tg", ""));
      tg.type = "button";
      tg.appendChild(mk("span", "ns-ar", "▸")).setAttribute("aria-hidden", "true");
      tg.appendChild(mk("span", "ns-acc-t", title));
      var part = box.appendChild(mk("div", "ns-acc-body"));
      part.id = rpId();
      tg.setAttribute("aria-controls", part.id);
      setAcc(tg, false);
      tg.addEventListener("click", function () {
        setAcc(tg, tg.getAttribute("aria-expanded") !== "true");
        railPopPlace();
      });
      accs.push(tg);
      return { box: box, tg: tg, body: part };
    }

    // Named Tier card (searchable grouped dropdown)
    var tierCard = colL.appendChild(mk("div", "ns-card ns-tier-card"));
    tierCard.appendChild(mk("div", "ns-lbl", wsT("js.lead.tier")));
    var tierBox = tierCard.appendChild(mk("div", "ns-tier ns-cb sptiers"));
    var tierPick = leadTierPicker(tierBox, tierUsable, applyTier);

    // Footer bar: messages row, Claude import with the compact danger badge,
    // then the optional session name directly left of the primary Start CTA.
    var ft = mk("div", "ns-ft");
    var ftMsg = ft.appendChild(mk("div", "ns-ft-msg"));
    ftMsg.hidden = true;
    var ctaHint = ftMsg.appendChild(mk("p", "ns-ctahint"));
    ctaHint.hidden = true;
    var err = ftMsg.appendChild(mk("p", "spnote err"));
    err.setAttribute("aria-live", "polite");
    err.hidden = true;
    var ftAux = ft.appendChild(mk("div", "ns-ft-aux"));
    var importBtn = ftAux.appendChild(rpBtn("ns-import-btn", wsT("js.claude_import.trigger")));
    importBtn.type = "button";
    importBtn.setAttribute("data-claude-import-trigger", "1");
    importBtn.setAttribute("data-testid", "ns-claude-import-btn");
    importBtn.title = wsT("js.claude_import.trigger.hint");
    var startWarn = ftAux.appendChild(mk("span", "ns-cta-warn", wsT("js.lead.ns.danger.badge")));
    startWarn.hidden = true;
    var ftLaunch = ft.appendChild(mk("div", "ns-launch"));
    // Optional session label, persisted during creation (never saved
    // with the remembered picks: the field starts empty on every open).
    var nameBox = ftLaunch.appendChild(mk("div", "ns-name"));
    var labelIn = nameBox.appendChild(mk("input", "ns-label-in"));
    labelIn.type = "text";
    labelIn.maxLength = LEAD_LABEL_MAX;
    labelIn.autocomplete = "off";
    labelIn.spellcheck = false;
    labelIn.placeholder = wsT("js.lead.label.placeholder");
    labelIn.setAttribute("aria-label", wsT("js.lead.label.aria"));
    labelIn.setAttribute("data-session-label", "1");
    var nameCnt = nameBox.appendChild(mk("span", "ns-name-cnt", "0/" + LEAD_LABEL_MAX));
    nameCnt.setAttribute("aria-hidden", "true");
    var start = ftLaunch.appendChild(rpBtn("ns-cta pbtn go", ""));
    var startLbl = start.appendChild(mk("span", "ns-cta-lbl", wsT("js.lead.start")));
    function drawMsg() { ftMsg.hidden = err.hidden && ctaHint.hidden; }
    // drawName mirrors the label length and flags a double quote inline;
    // submit still refuses it with the same message.
    function drawName() {
      var v = labelIn.value, quoted = v.indexOf('"') !== -1;
      nameCnt.textContent = Array.from(v).length + "/" + LEAD_LABEL_MAX;
      if (quoted) labelIn.setAttribute("aria-invalid", "true");
      else labelIn.removeAttribute("aria-invalid");
      if (nameBox.classList) nameBox.classList.toggle("invalid", quoted);
      return quoted;
    }

    // Harness card: segmented bar + one-line AgY ACP usage caption
    var hsec = colL.appendChild(mk("div", "ns-card ns-har spsec"));
    hsec.appendChild(mk("div", "ns-lbl", wsT("js.sup.harness")));
    var seg = hsec.appendChild(mk("div", "ns-hs spseg"));
    seg.setAttribute("role", "radiogroup");
    seg.setAttribute("aria-label", wsT("js.sup.harness"));
    var hwarn = hsec.appendChild(mk("p", "spnote spterms", wsT("js.lead.agy.terms")));
    hwarn.setAttribute("role", "note");
    hwarn.title = wsT("js.lead.agy.terms");
    hwarn.hidden = true;
    var hbtn = Object.create(null), harnessSig = "";
    function harnessButtons(keep) {
      var hs = leadHarnesses().filter(function (h) { return h && h.harness && !leadHarnessDisabled(h.harness); });
      var sig = hs.map(function (h) { return h.harness; }).join("\n");
      if (harnessSig !== sig) {
        harnessSig = sig;
        seg.textContent = "";
        hbtn = Object.create(null);
        hs.forEach(function (h) {
          var k = h.harness, b = hbtn[k] = rpBtn("", "");
          b.appendChild(mk("b", null, permHarness(k)));
          b.setAttribute("role", "radio");
          b.setAttribute("data-harness", k);
          seg.appendChild(b);
        });
      }
      if (!keep && (!hbtn[P.harness] || off(P.harness))) {
        P.harness = hs.filter(function (h) { return !off(h.harness); }).map(function (h) { return h.harness; })[0] ||
          (hs.filter(function (h) { return !leadHarnessDisabled(h.harness); }).map(function (h) { return h.harness; })[0] || "");
      }
    }

    // Model card: editable combobox stacked over the Effort Jog slider
    var meCard = colL.appendChild(mk("div", "ns-card ns-me"));
    var modSec = meCard.appendChild(mk("div", "ns-mod"));
    var modLbl = modSec.appendChild(mk("div", "ns-lbl"));
    modLbl.appendChild(mk("span", "ns-l", wsT("js.sup.model")));
    var modelTag = modLbl.appendChild(mk("span", "ns-tag", wsT("js.lead.ns.model.custom")));
    modelTag.hidden = true;
    var modelBox = modSec.appendChild(mk("div", "ns-cb"));
    var modelAnchor = modelBox.appendChild(mk("div", "ns-cb-in"));
    var modelInput = modelAnchor.appendChild(mk("input"));
    modelInput.type = "text";
    modelInput.value = P.model;
    modelInput.setAttribute("data-model-input", "1");
    var modelToggle;
    if (window.WsModelPicker) {
      modelToggle = modelAnchor.appendChild(rpBtn("ns-cb-tg", "▾"));
      modelToggle.tabIndex = -1;
      modelToggle.setAttribute("aria-hidden", "true");
    } else {
      modelInput.setAttribute("aria-label", wsT("js.sup.model"));
    }
    var modelPicker = window.WsModelPicker?.attach(modelInput, {
      label: wsT("js.sup.model"), tr: wsT, anchor: modelAnchor, toggle: modelToggle,
      choices: function () {
        if (leadHarnessDisabled(P.harness)) return [];
        var items = leadModelChoices(P.harness, "", true);
        if (P.harness !== "werk" && items.length) items.unshift({ harness: P.harness, id: "", isDefault: true });
        return items;
      },
      onPick: function (value) {
        if (value !== P.model) { P.model = value; tierPick.manual(); }
        edited();
      }
    });
    modelInput.addEventListener("input", function () {
      var value = modelInput.value.trim();
      if (value !== P.model) { P.model = value; tierPick.manual(); }
      if (!P.busy) setErr("");
      drawModelAndEffort(true);
      drawCta();
      tierPick.draw();
    });
    modelInput.addEventListener("blur", function () {
      modelInput.value = P.model;
      edited();
    });
    var modelNote = modSec.appendChild(mk("p", "ns-note spdesc"));
    modelNote.id = rpId();
    modelNote.hidden = true;
    modelInput.setAttribute("aria-describedby", modelNote.id);

    var effSec = meCard.appendChild(mk("div", "ns-eff"));
    var effLbl = effSec.appendChild(mk("div", "ns-lbl"));
    var effL = effLbl.appendChild(mk("span", "ns-l", wsT("js.sup.effort")));
    var effVal = effL.appendChild(mk("span", "ns-v"));
    var effRst = effLbl.appendChild(rpBtn("ns-rst", wsT("js.sup.default")));
    effRst.hidden = true;
    var effJogEl = effSec.appendChild(mk("div", "ns-jog"));
    var effNote = effSec.appendChild(mk("p", "ns-note spdesc"));
    effNote.hidden = true;
    // Discrete Jog stops: the default plus the model's efforts (count varies).
    var effortJog = nsEffortJog(effJogEl, function (val) {
      if (val !== P.effort) { P.effort = val; tierPick.manual(); }
      edited();
    }, function (shown, offNow) {
      effVal.textContent = offNow ? "" : (shown || wsT("js.sup.default"));
    });

    // Permission card (built below) leads the right well; the workflow and
    // session-control cards follow it as narrow-mode accordion sections.
    var foot = colR.appendChild(mk("div", "ns-foot"));
    var wfAcc = accordion("ns-acc-wf", wsT("js.lead.ns.sec.workflow"));
    wfAcc.box.hidden = true;
    var ctlAcc = accordion("ns-acc-ctl", wsT("js.controls.title"));
    // One optional workflow row holds the mode selector and the delegation
    // switch; it is hidden while neither capability is advertised.
    var wfRow = wfAcc.body.appendChild(mk("div", "ns-wf"));
    wfRow.hidden = true;
    // Optional per-session workflow mode selector (always resets to workspace
    // default on open; hidden when the daemon omits workflow_mode capability).
    var wmSec = wfRow.appendChild(mk("div", "ns-wm spsec"));
    wmSec.hidden = true;
    wmSec.appendChild(mk("div", "ns-lbl", wsT("js.lead.workflow_mode.label")));
    var wmSeg = wmSec.appendChild(mk("div", "ns-hs spseg"));
    wmSeg.setAttribute("role", "radiogroup");
    wmSeg.setAttribute("aria-label", wsT("js.lead.workflow_mode.label"));
    var wmDefBtn = wmSeg.appendChild(rpBtn("", ""));
    wmDefBtn.setAttribute("role", "radio");
    wmDefBtn.setAttribute("data-wm", "");
    var wmWsflowBtn = wmSeg.appendChild(rpBtn("", wsT("js.workflow.mode.wsflow.title")));
    wmWsflowBtn.setAttribute("role", "radio");
    wmWsflowBtn.setAttribute("data-wm", "wsflow");
    var wmVanillaBtn = wmSeg.appendChild(rpBtn("", wsT("js.workflow.mode.vanilla.title")));
    wmVanillaBtn.setAttribute("role", "radio");
    wmVanillaBtn.setAttribute("data-wm", "vanilla");
    var wmHint = wmSec.appendChild(mk("p", "ns-wm-hint spdesc", wsT("js.lead.workflow_mode.plain_hint")));
    wmHint.setAttribute("role", "note");
    wmHint.hidden = true;
    // Optional two-state delegation posture. It shows the workspace value and
    // becomes the session override only once the user touches it; every open
    // starts untouched, and nothing about it is remembered.
    var dgSec = wfRow.appendChild(mk("div", "ns-dg spsec"));
    dgSec.hidden = true;
    var dgLbl = dgSec.appendChild(mk("div", "ns-lbl", wsT("js.lead.workflow_prefer_subagent.label")));
    dgLbl.id = rpId();
    var dgRowEl = dgSec.appendChild(mk("div", "ns-dg-row"));
    var dgSw = dgRowEl.appendChild(rpBtn("ns-sw", ""));
    dgSw.setAttribute("role", "switch");
    dgSw.setAttribute("data-prefer-subagent-switch", "1");
    dgSw.setAttribute("aria-checked", "true");
    dgSw.setAttribute("aria-labelledby", dgLbl.id);
    dgSw.appendChild(mk("i"));
    var dgDesc = dgRowEl.appendChild(mk("p", "ns-dg-desc spdesc", wsT("js.lead.workflow_prefer_subagent.description")));
    dgDesc.id = rpId();
    dgSw.setAttribute("aria-describedby", dgDesc.id);
    // Source builds without the generated draft keep the same touch-only
    // delegation rule here; the draft owns it otherwise.
    var dgPlain = { base: "on", value: "on", touched: false };
    function choicesKnown() {
      return !!(supChoices && !supChoices.error && !supChoices.wsStale && supChoices.wsEpoch === permEpoch);
    }
    function preferAdvertised(h) {
      return Boolean(h && h.lead === true && h.available === true && h.workflow_prefer_subagent === true);
    }
    function dgCapable() {
      if (draft) return Boolean(draft.state.workflowPreferSubagentSupported);
      return choicesKnown() && !!P.harness && preferAdvertised(supHarness(P.harness));
    }
    // dgExplicit is the touched posture a launch sends, or undefined.
    function dgExplicit() {
      if (draft) return draft.snapshot().workflowPreferSubagent;
      return dgPlain.touched ? dgPlain.value : undefined;
    }
    function drawDelegation() {
      var cap = dgCapable(), explicit = dgExplicit();
      // A touched posture stays visible (disabled) while support is unknown,
      // so a launch never carries a value the form does not show.
      var shown = cap || explicit !== undefined;
      dgSec.hidden = !shown;
      if (!shown) return false;
      var value = draft ? draft.state.workflowPreferSubagent : dgPlain.value;
      dgSw.setAttribute("aria-checked", String(value === "on"));
      dgSw.disabled = !cap || P.busy || !!P.loading;
      return true;
    }
    function setPreferDefault(value) {
      if (draft) { draft.setWorkflowPreferSubagentDefault(value); return; }
      dgPlain.base = value === "off" ? "off" : "on";
      if (!dgPlain.touched) dgPlain.value = dgPlain.base;
    }
    function wmCapable() {
      if (draft) return Boolean(draft.state.workflowModeSupported);
      var known = supChoices && !supChoices.error && !supChoices.wsStale && supChoices.wsEpoch === permEpoch;
      if (!known || !P.harness) return false;
      var h = supHarness(P.harness);
      return Boolean(h && h.lead === true && h.available === true && h.workflow_mode === true);
    }
    function drawWorkflowMode() {
      var cap = wmCapable(), dg = drawDelegation();
      wmSec.hidden = !cap;
      wfRow.hidden = !cap && !dg;
      wfAcc.box.hidden = wfRow.hidden;
      if (el.classList) el.classList.toggle("ns-has-wm", cap || dg);
      if (!cap) return;
      if (P.wmPlainFolder && P.workflowMode === "wsflow") P.workflowMode = "";
      var defModeLabel = wsT(P.wmWorkspaceDefault === "vanilla" ? "js.workflow.mode.vanilla.title" : "js.workflow.mode.wsflow.title");
      wmDefBtn.textContent = wsT("js.lead.workflow_mode.default", defModeLabel);
      wmDefBtn.setAttribute("aria-checked", String(P.workflowMode === ""));
      wmDefBtn.disabled = P.busy;
      wmWsflowBtn.setAttribute("aria-checked", String(P.workflowMode === "wsflow"));
      wmWsflowBtn.disabled = P.busy || P.wmPlainFolder;
      if (P.wmPlainFolder) {
        wmWsflowBtn.setAttribute("aria-disabled", "true");
        wmWsflowBtn.title = wsT("js.lead.workflow_mode.plain_hint");
      } else {
        wmWsflowBtn.removeAttribute("aria-disabled");
        wmWsflowBtn.title = "";
      }
      wmVanillaBtn.setAttribute("aria-checked", String(P.workflowMode === "vanilla"));
      wmVanillaBtn.disabled = P.busy;
      wmHint.hidden = !P.wmPlainFolder;
    }
    function readWorkflowModeTarget(btn) {
      var wsTarget = "", wtTarget = "";
      if (!btn || typeof btn.closest !== "function") return { target: "", worktree: "" };
      var rws = btn.closest(".rws");
      var proj = rws && typeof rws.querySelector === "function" ? rws.querySelector('.wsbar [data-scope-entry="project"]') : null;
      if (proj) wsTarget = (proj.getAttribute && proj.getAttribute("data-settings-target")) || (proj.dataset && proj.dataset.settingsTarget) || "";
      var rwt = btn.closest(".rwt");
      var repo = rwt && typeof rwt.querySelector === "function" ? rwt.querySelector('[data-scope-entry="repo"][data-settings-target]') : null;
      if (repo) wtTarget = (repo.getAttribute && repo.getAttribute("data-settings-target")) || (repo.dataset && repo.dataset.settingsTarget) || "";
      return { target: String(wsTarget || "").trim(), worktree: String(wtTarget || "").trim() };
    }
    function fetchWorkflowModeDefault(gen, btn, btnPlainFolder) {
      var info = readWorkflowModeTarget(btn);
      if (!info.target) return;
      var wmUI = window.WsWorkflowModeUI;
      if (!wmUI || typeof wmUI.projectSnapshotUrl !== "function") return;
      var url = wmUI.projectSnapshotUrl({ target: info.target, worktree: info.worktree });
      if (!url || typeof fetch !== "function") return;
      var opts = { credentials: "same-origin", cache: "no-store" };
      if (lifetime && lifetime.signal) opts.signal = lifetime.signal;
      Promise.resolve(fetch(url, opts)).then(function (res) {
        if (!res || !res.ok || typeof res.json !== "function") return null;
        return res.json();
      }).then(function (snap) {
        if (!rpLive(P, gen) || !snap || typeof snap !== "object") return;
        // The workspace-effective posture seeds an untouched switch only.
        setPreferDefault(snap.workspace_workflow_prefer_subagent);
        var eff = typeof wmUI.effectiveMode === "function" ? wmUI.effectiveMode(snap) : "";
        var snapPlain = typeof wmUI.isPlainFolderFallback === "function" && wmUI.isPlainFolderFallback(snap);
        var wsMode = snap.workspace_workflow_mode;
        var isPlain = snapPlain || (btnPlainFolder && !(wsMode && wsMode.effective_mode === "wsflow"));
        if (eff === "vanilla" || eff === "wsflow") P.wmWorkspaceDefault = eff;
        else P.wmWorkspaceDefault = isPlain ? "vanilla" : "wsflow";
        P.wmPlainFolder = isPlain;
        if (isPlain && P.workflowMode === "wsflow") P.workflowMode = "";
        drawWorkflowMode();
        railPopPlace();
      }).catch(function () { /* fail gracefully without surfacing an error */ });
    }

    // Permission card: level capsules + plugin isolation switch, notes, and
    // the Advanced native mode disclosure
    var footMain = foot.appendChild(mk("div", "ns-foot-main"));
    var psec = footMain.appendChild(mk("div", "ns-fg pmsec"));
    var pLbl = psec.appendChild(mk("span", "ns-fl", wsT("js.perm.title")));
    var pseg = permSeg(psec, function (level) {
      if (P.busy || P.level === level) return;
      P.level = level;
      P.autoPre = false;
      P.refused = 0;
      edited();
    });
    if (pseg.el.classList) pseg.el.classList.toggle("ns-cap", true);
    var pNativeCap = psec.appendChild(mk("span", "ns-cap ns-native-cap"));
    pNativeCap.setAttribute("role", "radiogroup");
    pNativeCap.setAttribute("aria-label", wsT("js.lead.mode"));
    pNativeCap.hidden = true;
    var pmap = psec.appendChild(mk("span", "ns-map pmmap"));
    pmap.hidden = true;
    var poff = psec.appendChild(mk("span", "ns-offnote pmoff"));
    poff.hidden = true;

    var isoSw = footMain.appendChild(rpBtn("ns-sw", ""));
    isoSw.setAttribute("role", "switch");
    isoSw.setAttribute("data-iso-switch", "1");
    isoSw.setAttribute("aria-label", wsT("js.lead.iso"));
    isoSw.setAttribute("aria-checked", "false");
    isoSw.appendChild(mk("i"));
    var isoLbl = isoSw.appendChild(mk("span", null, wsT("js.lead.iso") + " · " + wsT("js.lead.iso.default")));

    var pNativeNote = foot.appendChild(mk("p", "ns-adv-note spdesc"));
    pNativeNote.hidden = true;

    var controlsHost = ctlAcc.body.appendChild(mk("div", "ns-controls"));
    var draft, panel, lifetime;
    function disposeControls() {
      if (lifetime) lifetime.abort();
      if (panel) panel.destroy();
      if (draft) draft.destroy();
      panel = draft = lifetime = null;
    }
    function mountControls(gen) {
      disposeControls();
      lifetime = new AbortController();
      // Source builds without the optional generated asset can still
      // launch a plain session with the saved whiteboard preference.
      if (!window.WsSessionControls) {
        controlsHost.textContent = wsT("js.controls.unsupported");
        return;
      }
      draft = window.WsSessionControls.createDraft(saved);
      panel = window.WsSessionControls.mount(controlsHost, {
        surface: "new", tr: wsT,
        change: function (key, value) {
          if (!rpLive(P, gen) || P.busy) return;
          draft.change(key, value);
          draft.state.notice = "";
          setErr("");
          syncControls();
        },
        // Picking an SSH profile only selects it; the remote switch grants.
        profile: function (name) {
          if (!rpLive(P, gen) || P.busy) return;
          draft.pickProfile(name);
          draft.state.notice = "";
          setErr("");
          syncControls();
        },
        close: function () { railPopClose(true); },
        resize: function () {
          wsReadPhase(function () { if (rpLive(P, gen)) railPopPlace(true); });
        }
      });
      // Preserve the dashboard inspection hook on the shared switch.
      controlsHost.querySelector('[data-control="dashboardControl"]').setAttribute("data-dashboard-control-switch", "1");
      draft.discover().then(function (current) {
        if (current && rpLive(P, gen)) syncControls();
      });
    }
    function syncControls() {
      if (!panel) return false;
      var known = supChoices && !supChoices.error && !supChoices.wsStale && supChoices.wsEpoch === permEpoch;
      var lost = draft.update(known && P.harness ? supHarness(P.harness) : undefined, P.busy || P.loading, P.level === "read-only");
      if (lost) { setErr(wsT("js.controls.changed")); setAcc(ctlAcc.tg, true); }
      panel.update(draft.state);
      return lost;
    }

    var pfine = foot.appendChild(mk("p", "ns-fine pmfine", wsT("js.perm.fine.intent")));
    pfine.hidden = true;
    var perr = foot.appendChild(mk("p", "pmerr")), perrHd = perr.appendChild(mk("b"));
    perr.appendChild(mk("span", null, wsT("js.perm.refused.create")));
    perr.hidden = true;

    // The footer bar follows both wells.
    el.appendChild(ft);

    var footBot = foot.appendChild(mk("div", "ns-foot-bot"));
    var adv = footBot.appendChild(mk("details", "ns-adv pmadv"));
    adv.hidden = true;
    var advSum = adv.appendChild(mk("summary"));
    var advAr = advSum.appendChild(mk("span", "ns-ar", "▸"));
    advAr.setAttribute("aria-hidden", "true");
    advSum.appendChild(mk("span", null, wsT("js.perm.adv")));
    var advOwn = advSum.appendChild(mk("span", "pmown", wsT("js.perm.adv.owned")));
    advOwn.hidden = true;
    var advBody = adv.appendChild(mk("div", "ns-adv-body"));
    var advCap = advBody.appendChild(mk("span", "ns-cap ns-adv-cap"));
    advCap.setAttribute("role", "radiogroup");
    advCap.setAttribute("aria-label", wsT("js.lead.mode"));
    var advNote = advBody.appendChild(mk("p", "ns-adv-note spdesc"));
    advNote.hidden = true;

    function fillCaps(box, modes, cur, dis, onPick) {
      var sig = modes.join("\n");
      if (box.wsSig !== sig) {
        box.wsSig = sig;
        box.textContent = "";
        modes.forEach(function (m) {
          var b = box.appendChild(rpBtn(LEAD_DANGER_MODE[m] ? "dng" : "", m));
          b.setAttribute("role", "radio");
          b.setAttribute("data-mode", m);
          b.addEventListener("click", function () { if (!b.disabled) onPick(m); });
        });
      }
      Array.prototype.forEach.call(box.children, function (b) {
        var m = b.getAttribute("data-mode");
        b.setAttribute("aria-checked", String(m === cur));
        b.disabled = !!dis;
      });
    }
    function setErr(text) { err.textContent = text || ""; err.hidden = !text; drawMsg(); }
    function rawDraft() {
      var m = leadModelPick(P.model);
      return { model: m.model, provider: m.provider, mode: P.mode, effort: P.effort, iso: P.iso };
    }
    // A disabled selected harness is never rerouted silently on an active form:
    // keep its per-harness draft, clear the choice and dependent controls, show
    // the recovery hint, and wait for the user to pick an enabled target.
    function clearDisabledHarness() {
      if (!P.harness || !leadHarnessDisabled(P.harness)) return false;
      var disabled = P.harness;
      picks[disabled] = rawDraft();
      tierPick.manual();
      P.harness = "";
      P.model = "";
      modelInput.value = "";
      if (doc.activeElement === modelInput) modelInput.blur();
      P.effort = "";
      P.mode = "";
      P.level = P.dropped = "";
      P.refused = 0;
      if (draft) {
        // Revoke grants even during preflight without unlocking the form or
        // changing the whiteboard preferences or the immutable launch snapshot.
        Object.assign(draft.state, { dashboardControl: false, convHistory: false, computerUse: false, computerUseRemote: false, curlAccess: false, curlSlotGrants: [], extChat: [] });
      }
      P.iso = "default";
      P.autoPre = true;
      setErr(wsT("js.hb.disabled.title", permHarness(disabled)));
      return true;
    }
    function tierUsable(t) {
      return !!t.harness && !leadHarnessDisabled(t.harness) && !!hbtn[t.harness] && !off(t.harness) && (!t.model || leadModels(t.harness, "", true).length > 0) && (!t.effort || leadEfforts(t.harness, t.model, t.provider).length > 0);
    }
    function applyTier(t) {
      if (P.busy || P.loading || leadHarnessDisabled(t.harness)) return;
      var mode = freeMode();
      if (t.harness !== P.harness) {
        if (P.harness) picks[P.harness] = currentPick();
        P.harness = t.harness;
        P.dropped = "";
        P.refused = 0;
        mode = pick(t.harness).mode;
      }
      setValues(P.harness, { model: leadModelKey(t.model, t.provider) || "", effort: t.effort || "", mode: mode });
      return edited();
    }
    function tierAgrees() {
      var t = tierPick.name && tierPick.current();
      if (!tierPick.name) return true;
      return !!t && P.harness === t.harness && P.model === (leadModelKey(t.model, t.provider) || "") &&
        leadModelPick(P.model).provider === (t.provider || "") && P.effort === (t.effort || "");
    }
    function reapplyTier() {
      if (!tierPick.name) return false;
      var t = tierPick.current();
      if (!t) { tierPick.manual(); return false; }
      var lost = applyTier(t);
      return !lost && tierAgrees();
    }
    function off(k) {
      var h = supHarness(k);
      return leadHarnessDisabled(k) || !hbtn[k] || (!!h && (h.lead === true ? h.available !== true : h.available === false));
    }
    function dropped() {
      var levels = permWithAuto(P.harness, permLevels(P.harness));
      return P.dropped || (P.level && levels && (levels.indexOf(P.level) < 0 || P.level === "auto" && !permAutoOK(P.harness)) ? P.level : "");
    }
    // autoPre starts a new lead on Auto where the harness classifies
    // natively, until the user picks a level; a harness without it falls
    // back to no level rather than a dropped Auto.
    function autoPre() {
      var levels = permLevels(P.harness);
      if (!P.autoPre || P.busy || !levels) return;
      var ok = permAutoOK(P.harness) && levels.indexOf("workdir-write") >= 0;
      if (!P.level && ok) P.level = "auto";
      else if (P.level === "auto" && !ok) P.level = "";
    }
    function drawModelTag() {
      var known = leadModels(P.harness, "", true);
      modelTag.hidden = !(P.model && known.indexOf(P.model) < 0);
    }
    function drawModelAndEffort(typing) {
      var h = supHarness(P.harness), efforts = leadEfforts(P.harness, P.model);
      modelInput.placeholder = wsT(P.harness === "werk" ? "js.lead.ns.model.required" : "js.lead.ns.model.placeholder");
      var disabled = modelOff(), changed = modelInput.disabled !== disabled;
      if (changed) modelInput.disabled = disabled;
      modelAnchor.toggleAttribute("data-off", modelInput.disabled);
      if (doc.activeElement !== modelInput && modelInput.value !== P.model) modelInput.value = P.model;
      // The shared input handler already filtered the popup for this keystroke.
      if (!typing || changed) modelPicker?.refresh();
      drawModelTag();
      var notice = h && h.model_notice || "";
      if (modelNote.textContent !== notice) modelNote.textContent = notice;
      modelNote.hidden = !notice;
      var effDisabled = effortOff();
      effortJog.set([""].concat(efforts), P.effort, effDisabled);
      var noEff = !efforts.length && !P.effort;
      effRst.hidden = effDisabled || !P.effort;
      effNote.hidden = !noEff;
      if (noEff) effNote.textContent = wsT("js.sup.noefforts");
    }
    function dangerNow() {
      var levels = permLevels(P.harness), supported = !!(levels && levels.length), gone = dropped(), level = gone ? "" : P.level;
      var modes = leadModes(P.harness), mode = freeMode();
      if (supported && !gone && level === "full") return "level";
      if (modes.length > 0 && !level && !!LEAD_DANGER_MODE[mode]) return "native";
      return "";
    }
    function drawCta() {
      var levels = permLevels(P.harness), supported = !!(levels && levels.length), gone = dropped(), level = gone ? "" : P.level;
      var modes = leadModes(P.harness), danger = dangerNow();
      var missingModel = P.harness === "werk" && !P.model && !P.loading;
      start.disabled = P.busy || P.loading || off(P.harness) || (P.harness === "werk" && !P.model);
      importBtn.disabled = start.disabled;
      if (start.classList) start.classList.toggle("danger", !!danger);
      startLbl.textContent = P.busy && P.statusText ? P.statusText : wsT(P.refused ? "js.perm.recheck" : gone ? (modes.length ? "js.perm.start.native" : "js.perm.start.plain") : (supported && level === "full") ? "js.perm.start.full" : "js.lead.start");
      startWarn.hidden = !danger;
      var hint = danger === "level" ? wsT("js.lead.ns.danger.confirm") : danger === "native" ? wsT("js.lead.ns.danger.bypass") : missingModel ? wsT("js.lead.ns.model.need", permHarness(P.harness)) : "";
      ctaHint.textContent = hint;
      ctaHint.hidden = !hint;
      if (ctaHint.classList) ctaHint.classList.toggle("danger", !!danger);
      drawMsg();
    }
    function permDraw() {
      autoPre();
      var levels = permLevels(P.harness), supported = !!(levels && levels.length), modes = leadModes(P.harness);
      var gone = dropped(), level = gone ? "" : P.level, unavail = off(P.harness);
      // A level picked before support became unknown stays visible.
      var show = !gone && (supported || (!levels && !!P.level));
      pLbl.textContent = wsT(show ? "js.perm.title" : "js.lead.mode");
      pseg.el.hidden = !show;
      if (show) pseg.set([""].concat(supported ? permWithAuto(P.harness, levels) : PERM_LEVELS), level, "", P.busy || !supported, !permAutoOK(P.harness));
      var offText = gone ? wsT("js.perm.off.again", wsT(PERM_LABEL[gone])) : show ? "" : !levels ? wsT("js.perm.checking") : modes.length ? wsT("js.perm.off.create") : wsT("js.perm.off.plain", permHarness(P.harness));
      poff.textContent = offText;
      poff.hidden = !offText;
      var mapped = level && PERM_NATIVE[P.harness] ? PERM_NATIVE[P.harness][level] || "" : "";
      var modeNow = freeMode();
      if (show && modes.length) {
        var shownMode = level ? mapped : modeNow;
        pmap.textContent = "";
        if (shownMode) {
          pmap.appendChild(mk("span", null, "→"));
          pmap.appendChild(mk("code", null, shownMode));
          pmap.title = wsT(PERM_WHAT[level]);
          pmap.hidden = false;
        } else pmap.hidden = true;
      } else pmap.hidden = true;
      var owned = show && modes.length ? mapped : "";
      var showNativeInline = (!supported || !!gone) && modes.length > 0 && !show;
      pNativeCap.hidden = !showNativeInline;
      if (showNativeInline) {
        fillCaps(pNativeCap, modes, modeNow, P.busy || unavail, function (m) {
          if (P.mode === m) return;
          P.mode = m;
          edited();
        });
        var claudeInline = P.harness === "claude";
        var desc = (claudeInline && LEAD_MODE_NOTE[modeNow]) ? wsT(LEAD_MODE_NOTE[modeNow]) : "";
        var own = gone ? wsT("js.perm.native.own") : "";
        var inlineNote = desc && own ? desc + " " + own : (desc || own);
        pNativeNote.textContent = inlineNote;
        pNativeNote.hidden = !inlineNote;
        if (pNativeNote.classList) pNativeNote.classList.toggle("warn", !!inlineNote && !!LEAD_DANGER_MODE[modeNow]);
      } else {
        pNativeNote.textContent = "";
        pNativeNote.hidden = true;
        if (pNativeNote.classList) pNativeNote.classList.toggle("warn", false);
      }
      var showAdv = supported && !gone && modes.length > 0;
      adv.hidden = !showAdv;
      advOwn.hidden = !owned;
      if (showAdv) {
        var shownAdvMode = owned || modeNow;
        fillCaps(advCap, modes, shownAdvMode, P.busy || unavail || !!owned, function (m) {
          if (P.mode === m) return;
          P.mode = m;
          edited();
        });
        var claude = P.harness === "claude";
        var noteText = owned ? wsT("js.perm.adv.owned.note", wsT(PERM_LABEL[level])) : (claude && LEAD_MODE_NOTE[modeNow] ? wsT(LEAD_MODE_NOTE[modeNow]) : "");
        advNote.textContent = noteText;
        advNote.hidden = !noteText;
        if (advNote.classList) advNote.classList.toggle("warn", !owned && !!noteText && !!LEAD_DANGER_MODE[modeNow]);
      }
      pfine.textContent = wsT(level === "auto" ? "js.perm.what.auto" : "js.perm.fine.intent");
      pfine.hidden = !supported || !!gone;
      perr.hidden = !P.refused;
      perrHd.textContent = P.refused ? wsT("js.perm.refused", P.refused) : "";
      drawCta();
    }
    function sync() {
      Object.keys(hbtn).forEach(function (k) {
        var h = supHarness(k);
        hbtn[k].setAttribute("aria-checked", String(P.harness === k));
        hbtn[k].disabled = P.busy || P.loading || off(k);
        hbtn[k].title = off(k) ? wsT("js.sup.unavail", k, h && h.error || "") : "";
      });
      hwarn.hidden = P.harness !== "agy";
      var isolated = P.iso === "isolated";
      isoSw.setAttribute("aria-checked", String(isolated));
      isoSw.disabled = P.busy;
      labelIn.disabled = P.busy;
      isoLbl.textContent = wsT("js.lead.iso") + " · " + wsT(isolated ? "js.lead.iso.isolated" : "js.lead.iso.default");
      isoSw.title = wsT(isolated ? "js.lead.iso.isolated.hint" : "js.lead.iso.default.hint");
      drawModelAndEffort();
      tierPick.busy = P.busy || !!P.loading;
      tierPick.draw();
      tierCard.hidden = !!tierBox.hidden;
      if (el.classList) el.classList.toggle("ns-has-tiers", !tierBox.hidden);
      var lost = syncControls();
      var known = choicesKnown();
      if (!P.busy && known && P.harness && P.workflowMode && !wmCapable()) {
        P.workflowMode = "";
        lost = true;
        setErr(wsT("js.controls.changed"));
      }
      // The draft reports its own delegation loss through syncControls.
      if (!draft && !P.busy && !P.loading && known && P.harness && dgPlain.touched && !dgCapable()) {
        dgPlain.touched = false;
        dgPlain.value = dgPlain.base;
        lost = true;
        setErr(wsT("js.controls.changed"));
      }
      drawWorkflowMode();
      drawCta();
      return lost;
    }
    function edited() {
      if (!P.busy) setErr("");
      permDraw();
      var lost = sync();
      railPopPlace();
      return lost;
    }
    function setHarness(k) {
      if (P.harness === k || leadHarnessDisabled(k)) return;
      tierPick.manual();
      if (P.harness) picks[P.harness] = currentPick();
      P.harness = k;
      P.level = P.dropped = "";
      P.autoPre = true;
      P.refused = 0;
      showPick(k);
      edited();
    }
    function locText() {
      return [loc.wsName, loc.wsBranch, permHarness(P.harness)].filter(Boolean).join(" · ");
    }
    function submit() {
      if (sync() || start.disabled) return;
      if (labelIn.value.indexOf('"') !== -1) { setErr(wsT("js.session.label.no_double_quotes")); return; }
      // Never launch while the picked tier and the fields disagree: put the
      // tier back, or, when it is gone, send nothing and show manual.
      if (!tierAgrees() && !reapplyTier()) return;
      if (P.refused) { recheck(); return; }
      var level = dropped() ? "" : P.level;
      if (level === "full") {
        // The grant launches what the warning named: a refresh that
        // re-applies the tier while the warning is open (or any other
        // redraw) cannot change the harness, model, or effort it sends.
        var gen = P.gen, asked = launchSnap("full", true);
        permFullAsk({ harness: asked.harness, path: locText() }, function () { if (rpLive(P, gen)) launch(asked); }, function () {});
        return;
      }
      launch(launchSnap(level, false));
    }
    function buildClaudeImportLaunch(snap, label) {
      var form = snap.form, perm = !!form.level;
      var body = WsRail.leadBody(P.root, form);
      var iso = body.plugin_isolation !== undefined ? body.plugin_isolation : form.isolation;
      var wbFirst = typeof body.whiteboard_first === "boolean" ? body.whiteboard_first : !!form.whiteboardFirst;
      var convHist = typeof body.conv_history_access === "boolean" ? body.conv_history_access : !!form.convHistoryAccess;
      var dashCtrl = typeof body.dashboard_control_access === "boolean" ? body.dashboard_control_access : !!form.dashboardControl;
      var launch = {
        root: body.root || P.root,
        harness: body.harness || form.harness || "",
        provider: body.provider || form.provider || "",
        model: body.model || form.model || "",
        effort: body.effort || form.effort || "",
        label: label || "",
        permission_level: perm ? (body.permission_level || form.level || "") : "",
        permission_full_ack: !!(perm && (body.permission_full_ack || form.ack)),
        approval_strategy: perm && form.strategy ? form.strategy : "",
        permission_mode: perm ? "" : (body.permission_mode || form.mode || ""),
        isolation: iso === "isolated",
        whiteboard_first: wbFirst,
        conversation_history: convHist,
        dashboard_control: dashCtrl,
        tier_bundle: body.tier_bundle || ""
      };
      if (body.tier_bundle && body.tier_bundle_tier) {
        launch.tier_bundle_tier = body.tier_bundle_tier;
      }
      return launch;
    }
    function dispatchClaudeImport(snap, gen) {
      if (snap.epoch !== permEpoch || snap.account !== leadAccountEpoch()) {
        setErr(wsT("js.controls.changed"));
        return;
      }
      var launchSpec = buildClaudeImportLaunch(snap, snap.label);
      var hasEff = leadEfforts(snap.harness, snap.form.model).length > 0 || !!snap.form.effort;
      var targetParts = [permHarness(snap.harness), snap.form.model || wsT("js.sup.default"), hasEff ? (snap.form.effort || wsT("js.sup.default")) : null].filter(Boolean);
      var detail = {
        root: launchSpec.root,
        launch: launchSpec,
        targetLabel: targetParts.join(" · "),
        onOpenSession: function (sessionUrl, sessionId) {
          if (snap.controls.whiteboardOnly && sessionId) {
            try { localStorage.setItem("ws.dashboard.whiteboardFirst." + String(sessionId), "1"); } catch (_) { /* storage may be unavailable */ }
          }
          if (rpLive(P, gen)) railPopClose(false);
          railOpen(false);
          saveDraft();
          go(sessionUrl);
        }
      };
      if (doc && typeof doc.dispatchEvent === "function") {
        var ev = typeof CustomEvent === "function"
          ? new CustomEvent("ws:claude-import-open", { detail: detail })
          : { type: "ws:claude-import-open", detail: detail };
        doc.dispatchEvent(ev);
      }
    }
    function openClaudeImport() {
      if (sync() || start.disabled) return;
      // Import has its own launch schema and cannot honor these selections.
      if ((draft ? draft.importBlocked() : dgPlain.touched) || (wmCapable() && !!P.workflowMode)) {
        // A delegation touch has its own recovery; the shared copy names other switches.
        var refusal = wsT(dgExplicit() !== undefined ? "js.controls.import_delegation" : "js.controls.import_unsupported");
        if (draft) {
          draft.state.notice = refusal;
          panel.update(draft.state);
          setAcc(ctlAcc.tg, true);
          railPopPlace();
        } else {
          setErr(refusal);
        }
        return;
      }
      if (!tierAgrees() && !reapplyTier()) return;
      if (P.refused) { recheck(); return; }
      if (labelIn.value.indexOf('"') !== -1) { setErr(wsT("js.session.label.no_double_quotes")); return; }
      var level = dropped() ? "" : P.level;
      if (level === "full") {
        var gen = P.gen, asked = launchSnap("full", true);
        permFullAsk({ harness: asked.harness, path: locText() }, function () { if (rpLive(P, gen)) dispatchClaudeImport(asked, gen); }, function () {});
        return;
      }
      dispatchClaudeImport(launchSnap(level, false), P.gen);
    }
    function launchSnap(level, ack) {
      // Without the draft no sidecar is shown, so none is requested.
      var chosen = currentPick(), controls = draft ? draft.snapshot() : {
        whiteboardOnly: saved.whiteboardOnly !== false, whiteboardSidecar: false, convHistory: false, curlAccess: false, extChat: [],
        workflowPreferSubagent: dgExplicit()
      };
      var form = {
        harness: P.harness,
        model: chosen.model,
        provider: chosen.provider,
        effort: effortOff() ? "" : P.effort,
        mode: level ? "" : freeMode(),
        isolation: P.iso,
        level: permWire(level),
        ack: ack,
        convHistoryAccess: controls.convHistory,
        whiteboardFirst: controls.whiteboardOnly,
        whiteboardSidecar: controls.whiteboardSidecar,
        computerUseAccess: controls.computerUse,
        curlAccess: controls.curlAccess,
        // Per-session explicit slot grants; the snapshot keeps none without curl access.
        curlSlotGrants: controls.curlAccess && controls.curlSlotGrants ? controls.curlSlotGrants.slice() : [],
        extChatAccess: controls.extChat,
        dashboardControl: controls.dashboardControl
      };
      // Omit the pre-router field on daemons that do not advertise support.
      if (draft && draft.state.preRouterSupported) form.userMessagePreRouter = controls.userMessagePreRouter;
      // Only a draft whose daemon advertised the remote grant can turn it on;
      // the preflight rechecks the profile before anything is sent.
      if (controls.computerUseRemote === true) {
        form.computerUseRemoteAccess = true;
        form.computerUseRemoteProfile = controls.computerUseRemoteProfile;
      }
      // Omit workflow_mode when following workspace default or unsupported.
      if (wmCapable() && P.workflowMode) form.workflowMode = P.workflowMode;
      // A touched posture is kept even while support is unknown; the forced
      // preflight refuses it visibly instead of dropping it.
      if (controls.workflowPreferSubagent === "on" || controls.workflowPreferSubagent === "off") {
        form.workflowPreferSubagent = controls.workflowPreferSubagent;
      }
      var snap = {
        harness: P.harness, epoch: permEpoch, account: leadAccountEpoch(),
        chosen: chosen, controls: controls, label: leadLabelClean(labelIn.value),
        form: form,
        // A pure helper that outlives the draft when the modal closes first.
        sidecarSettings: draft ? draft.sidecarSettings : null
      };
      var tier = tierPick.current();
      if (tier) {
        // A legacy tier only fills concrete fields. Provenance requires
        // the bundle metadata returned by a supporting catalog.
        if (tier.bundle) snap.form.tier_bundle = tier.bundle;
        if (typeof tier.tier_bundle_tier === "string" && tier.tier_bundle_tier) {
          snap.form.tier_bundle_tier = tier.tier_bundle_tier;
        }
        snap.form.tier_resolution = Object.freeze(Object.assign({}, tier));
      }
      if (level === "auto") snap.form.strategy = "native_auto";
      return snap;
    }
    function launch(snap) {
      if (leadHarnessDisabled(snap.harness)) return;
      notifAsk();
      var gen = P.gen, form = snap.form, level = form.level, grants = snap.controls;
      var check = level || grants.needsCheck || snap.label || form.tier_bundle || !!form.workflowMode || !!form.workflowPreferSubagent;
      P.busy = true;
      P.statusText = wsT(check ? "js.perm.checking" : "js.lead.starting");
      setErr("");
      permDraw();
      sync();
      if (!check) { post(gen, snap); return; }

      function refused(key) {
        P.busy = false;
        P.statusText = "";
        setErr(wsT(key));
        permDraw();
        sync();
        railPopPlace();
      }
      function verify(discovered) {
        if (!rpLive(P, gen)) return;
        if (!discovered || snap.epoch !== permEpoch || snap.account !== leadAccountEpoch()) {
          refused("js.controls.changed");
          return;
        }
        leadPreflight(snap.harness, level, function (ok, h) {
          if (!rpLive(P, gen)) return;
          if (h === undefined) { refused("js.controls.changed"); return; }
          if (!ok || (form.strategy && !permAutoOK(snap.harness))) {
            if (level && P.harness === snap.harness) P.dropped = form.strategy ? "auto" : level;
            refused(level ? "js.perm.unsent" : "js.controls.changed");
            return;
          }
          if (draft) {
            var error = draft.validate(grants, h, supChoices.tiers, snap.label, form.tier_resolution, form.workflowMode);
            if (error) { refused(error); return; }
            // Bind the launch to this answer: a default sidecar it no longer
            // supports is dropped, and the saved choice is carried instead.
            grants = draft.settle(grants, h);
            snap.controls = grants;
            form.whiteboardSidecar = grants.whiteboardSidecar;
          } else if (snap.label || form.tier_bundle) {
            refused("js.controls.unsupported");
            return;
          } else if (form.workflowMode && !(h && h.lead === true && h.available === true && h.workflow_mode === true)) {
            refused("js.controls.changed");
            return;
          } else if (form.workflowPreferSubagent && !preferAdvertised(h)) {
            refused("js.controls.changed");
            return;
          }
          P.statusText = wsT("js.lead.starting");
          drawCta();
          post(gen, snap);
        }, lifetime.signal);
      }
      if (grants.extChat.length || (grants.curlSlotGrants && grants.curlSlotGrants.length)) draft.discover().then(verify);
      else verify(true);
    }
    function post(gen, snap) {
      if (leadHarnessDisabled(snap.harness)) {
        P.busy = false;
        P.statusText = "";
        permDraw();
        sync();
        railPopPlace();
        return;
      }
      var form = snap.form, perm = !!form.level;
      // The delegation recheck reads the answer itself, not the drawn state.
      if ((form.workflowMode && !wmCapable()) || (form.workflowPreferSubagent && !(choicesKnown() && preferAdvertised(supHarness(snap.harness))))) {
        P.busy = false;
        P.statusText = "";
        setErr(wsT("js.controls.changed"));
        permDraw();
        sync();
        railPopPlace();
        return;
      }
      var route = perm ? "/agents/leads/permission" : "/agents/leads";
      var body = WsRail.leadBody(P.root, form);
      // Auto rides on the workdir-write level as its approval strategy.
      if (perm && form.strategy) body.approval_strategy = form.strategy;
      if (snap.label) body.label = snap.label;
      railPost(route, body, function (st, v, s) {
        var created = st === 201 && v.id;
        if (rpLive(P, gen)) {
          P.busy = false;
          P.statusText = "";
        }
        if (created) { opened(gen, snap, v); return; }
        if (perm && permRefused(st)) {
          if (supChoices) supChoices.wsEpoch = -1;
          if (!rpLive(P, gen)) { toast(wsT("js.perm.refused", st)); return; }
          P.refused = st;
          permDraw();
          sync();
          railPopPlace();
          return;
        }
        if (!rpLive(P, gen)) { toast(leadErr(st, s)); return; }
        permDraw();
        setErr(leadErr(st, s));
        sync();
        railPopPlace();
      }, 20000);
    }
    // opened remembers the picks of a started session and opens its page.
    function opened(gen, snap, v) {
      var chosenHarness = snap.harness, chosen = snap.chosen, wbOnly = snap.controls.whiteboardOnly;
      var stored = readSettings(), byHarness = stored.harnesses;
      if (!byHarness || typeof byHarness !== "object" || Array.isArray(byHarness)) byHarness = {};
      byHarness[chosenHarness] = chosen;
      var nextSettings = { harness: chosenHarness, harnesses: byHarness, whiteboardOnly: wbOnly, userMessagePreRouter: snap.controls.userMessagePreRouter === true };
      // Only a Whiteboard-ON launch with a supported sidecar writes the
      // sidecar choice; otherwise the saved choice and marker are carried.
      Object.assign(nextSettings, snap.sidecarSettings ? snap.sidecarSettings(stored, snap.controls) : carriedSidecar(stored));
      try { localStorage.setItem(settingsKey, JSON.stringify(nextSettings)); } catch (_) { /* storage may be unavailable */ }
      if (wbOnly) {
        try { localStorage.setItem("ws.dashboard.whiteboardFirst." + String(v.id), "1"); } catch (_) { /* storage may be unavailable */ }
      }
      if (rpLive(P, gen)) railPopClose(false);
      railOpen(false);
      saveDraft();
      go("/s/" + encodeURIComponent(String(v.id)));
    }
    function carriedSidecar(stored) {
      var out = {};
      if (typeof stored.whiteboardSidecar !== "boolean") return out;
      out.whiteboardSidecar = stored.whiteboardSidecar;
      if (stored.whiteboardSidecarExplicit === true) out.whiteboardSidecarExplicit = true;
      return out;
    }
    function recheck() {
      var gen = P.gen, level = P.level;
      P.busy = true;
      P.statusText = wsT("js.perm.checking");
      sync();
      leadPreflight(P.harness, permWire(level), function (ok, h) {
        if (!rpLive(P, gen)) return;
        P.busy = false;
        P.statusText = "";
        if (h === undefined) setErr(wsT("js.controls.changed"));
        else {
          P.refused = 0;
          if (!ok) P.dropped = level;
        }
        permDraw();
        sync();
        railPopPlace();
      }, lifetime.signal);
    }
    isoSw.addEventListener("click", function () { if (P.busy) return; P.iso = P.iso === "isolated" ? "default" : "isolated"; sync(); });
    seg.addEventListener("click", function (e) { var b = e.target.closest && e.target.closest("[data-harness]"); if (b && !b.disabled) setHarness(b.getAttribute("data-harness")); });
    wmSeg.addEventListener("click", function (e) {
      var b = e.target && e.target.closest ? e.target.closest("[data-wm]") : null;
      if (!b || b.disabled || P.busy) return;
      var next = b.getAttribute("data-wm") || "";
      if (next === "wsflow" && P.wmPlainFolder) return;
      if (P.workflowMode === next) return;
      P.workflowMode = next;
      if (draft) { draft.state.notice = ""; panel.update(draft.state); }
      if (!P.busy) setErr("");
      drawWorkflowMode();
    });
    dgSw.addEventListener("click", function () {
      if (dgSw.disabled || P.busy || P.loading || !dgCapable()) return;
      if (draft) {
        draft.toggleWorkflowPreferSubagent();
        draft.state.notice = "";
        panel.update(draft.state);
      } else {
        dgPlain.touched = true;
        dgPlain.value = dgPlain.value === "on" ? "off" : "on";
      }
      setErr("");
      drawWorkflowMode();
    });
    effRst.addEventListener("click", function () { if (P.busy || P.loading || !P.effort) return; P.effort = ""; tierPick.manual(); edited(); });
    xBtn.addEventListener("click", function () { railPopClose(true); });
    start.addEventListener("click", submit);
    importBtn.addEventListener("click", openClaudeImport);
    labelIn.addEventListener("input", function () {
      var quoted = drawName(), msg = wsT("js.session.label.no_double_quotes");
      if (quoted) setErr(msg);
      else if (err.textContent === msg) setErr("");
    });
    labelIn.addEventListener("keydown", function (e) {
      if (e.isComposing || e.keyCode === 229 || e.key !== "Enter") return;
      e.preventDefault();
      if (!P.busy) submit();
    });
    P.open = function (key, label, btn) {
      var gen = ++P.gen, name = btn.getAttribute("data-name") || label, branch = btn.getAttribute("data-branch") || "";
      var btnPlainFolder = Boolean(btn && btn.getAttribute && btn.getAttribute("data-plain-folder") === "1");
      P.busy = false;
      P.statusText = "";
      P.root = key;
      P.level = P.dropped = "";
      P.autoPre = true;
      P.refused = 0;
      P.workflowMode = "";
      dgPlain = { base: "on", value: "on", touched: false };
      P.wmPlainFolder = btnPlainFolder;
      P.wmWorkspaceDefault = btnPlainFolder ? "vanilla" : "wsflow";
      adv.open = false;
      labelIn.value = "";
      drawName();
      accs.forEach(function (tg) { setAcc(tg, false); });
      saved = readSettings();
      picks = Object.create(null);
      if (saved.harnesses && typeof saved.harnesses === "object" && !Array.isArray(saved.harnesses)) {
        Object.keys(saved.harnesses).forEach(function (k) { picks[k] = saved.harnesses[k]; });
      }
      P.harness = "claude";
      P.iso = "default";
      P.loading = true;
      mountControls(gen);
      fetchWorkflowModeDefault(gen, btn, btnPlainFolder);
      P.recheckChoices = false;
      loc.textContent = "";
      loc.wsName = name;
      loc.wsBranch = branch;
      loc.appendChild(gIcon(branch ? "repo" : "wsfolder"));
      loc.appendChild(mk("span", null, name));
      if (branch) { loc.appendChild(gIcon("branch")); loc.appendChild(mk("b", null, branch)); }
      loc.appendChild(mk("code", null, key)).title = key;
      setErr("");
      if (typeof wsAdoptChoicesDisabled === "function" && supChoices && !supChoices.wsStale) wsAdoptChoicesDisabled(supChoices);
      tierPick.reset();
      harnessButtons();
      setValues(P.harness, { model: "", effort: "", mode: "" });
      permDraw();
      sync();
      openChoices(gen);
    };
    function openChoices(gen) {
      leadChoices(function () {
        if (!rpLive(P, gen)) return;
        P.loading = false;
        P.harness = typeof saved.harness === "string" ? saved.harness : "claude";
        harnessButtons();
        showPick(P.harness);
        sync();
        railPopPlace();
        if (P.recheckChoices) {
          P.recheckChoices = false;
          P.permSync(true);
        }
      }, function () {
        if (rpLive(P, gen)) choicesArrived();
      }, function () { return rpLive(P, gen); });
    }
    function choicesArrived() {
      harnessButtons(true);
      if (clearDisabledHarness() || !P.harness) {
        permDraw();
        sync();
        railPopPlace();
        return;
      }
      var shown = { model: P.model, effort: P.effort, mode: freeMode() };
      picks[P.harness] = currentPick();
      setValues(P.harness, shown);
      permDraw();
      reapplyTier();
      sync();
      railPopPlace();
    }
    P.permSync = function (read) {
      var gen = P.gen, live = function () { return rpLive(P, gen) && !P.loading; };
      var arrived = function () { if (live()) choicesArrived(); };
      if (live()) {
        harnessButtons(true);
        clearDisabledHarness();
        permDraw();
        sync();
        railPopPlace();
      } else if (read && rpLive(P, gen) && P.loading) {
        // The account change invalidated the first pending read; restart it
        // with the same open completion path and ignore the stale response.
        harnessButtons(true);
        P.recheckChoices = false;
        openChoices(gen);
        return;
      }
      if (read) leadChoices(arrived, arrived, live);
    };
    P.back = function () {
      return !!(panel?.back() || tierPick.close() || modelPicker?.close(true));
    };
    P.focus = function () { (hbtn[P.harness] && !hbtn[P.harness].disabled ? hbtn[P.harness] : xBtn).focus(); };
    P.close = function () { disposeControls(); tierPick.close(); modelPicker?.close(); permFullDrop(); };
    return P;
  }
