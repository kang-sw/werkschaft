(function () {
  function mk(doc, tag, cls, text, attrs) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    if (attrs) Object.keys(attrs).forEach(function (k) { e.setAttribute(k, attrs[k]); });
    return e;
  }
  function mkBtn(doc, cls, text, attrs) { var b = mk(doc, "button", cls, text, attrs); b.type = "button"; return b; }
  function mkInput(doc, cls, ph) {
    var i = mk(doc, "input", cls);
    i.type = "text"; i.spellcheck = false; i.setAttribute("autocomplete", "off");
    if (ph) { i.placeholder = ph; i.setAttribute("aria-label", ph); }
    return i;
  }
  function isAbsPath(s) {
    if (typeof s !== "string") return false;
    var v = s.trim();
    return !!v && (v.charAt(0) === "/" || /^[A-Za-z]:[\\/]/.test(v) || /^\\\\[^\\]/.test(v));
  }
  function parseGlobalUrl(raw) {
    var s = String(raw || "").trim();
    if (!s || /[\r\n\t]/.test(s)) return "";
    var lo = s.toLowerCase();
    if (lo.indexOf("http://") === 0 || lo.indexOf("https://") === 0) {
      var rest = s.slice(s.indexOf("://") + 3);
      return rest && !/^\s/.test(rest) ? s : "";
    }
    return /^(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(\/.*)?$/i.test(s) ? "http://" + s : "";
  }
  function errText(err, fallback) {
    if (!err) return fallback;
    if (typeof err === "string") return err;
    return (err && typeof err.message === "string" && err.message) ? err.message : fallback;
  }

  function attachLauncher(deps, o) {
    var doc = deps.doc, win = deps.win, attachSc = deps.attachSc;
    var BUILTIN_TOOLS = deps.BUILTIN_TOOLS, snapshotTools = deps.snapshotTools;
    var isGlobalEnabled = deps.isGlobalEnabled, instances = deps.instances;
    function el(tag, cls, text, attrs) { return mk(doc, tag, cls, text, attrs); }
    function btn(cls, text, attrs) { return mkBtn(doc, cls, text, attrs); }
    function inp(cls, ph) { return mkInput(doc, cls, ph); }

    // idPrefix names this instance's form ids, so two launchers coexist.
    var epoch = 0, host = o.host, t = o.t, customTools = Array.isArray(o.tools), globalUI = isGlobalEnabled(o), idp = o.idPrefix || "gal-launch";
    var isPlus = !!(host && host.classList && host.classList.contains("gal-plus"));
    var state = {
      target: (globalUI && o.initialTarget === "global" && o.globalWritable !== false) ? "global" : "session",
      writable: o.globalWritable !== false,
      defaultRoot: typeof o.defaultRoot === "string" ? o.defaultRoot : "",
      browseReady: o.globalBrowseReady !== false
    };

    host.textContent = "";
    var wrap = el("div", "gl-wrap");
    wrap.setAttribute("data-target", state.target);
    var drop = el("div", "gl-drop");
    drop.appendChild(el("span", "", t("js.pins.drop"))); wrap.appendChild(drop);
    var dock = el("div", "gl-dock"), lip = el("div", "gl-lip");
    var scopeNote = el("span", "gl-scope-note");
    wrap.appendChild(dock);

    var targetWrap = null, sessionBtn = null, globalBtn = null;
    if (globalUI) {
      targetWrap = el("div", "gl-target");
      targetWrap.setAttribute("role", "radiogroup");
      targetWrap.setAttribute("aria-label", t("js.pins.launch.target"));
      sessionBtn = btn("gl-target-btn", t("js.pins.launch.target.session"), { role: "radio", "data-target": "session" });
      globalBtn = btn("gl-target-btn", t("js.pins.launch.target.global"), { role: "radio", "data-target": "global" });
      targetWrap.appendChild(sessionBtn); targetWrap.appendChild(globalBtn); lip.appendChild(targetWrap); lip.appendChild(scopeNote); dock.appendChild(lip);
      sessionBtn.addEventListener("click", function () { setTarget("session"); });
      globalBtn.addEventListener("click", function () { setTarget("global"); });
      targetWrap.addEventListener("keydown", function (e) {
        if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
        e.preventDefault();
        setTarget(state.target === "session" ? "global" : "session");
        var active = state.target === "global" ? globalBtn : sessionBtn;
        if (active && !active.disabled) active.focus();
      });
    }

    var group = el("div", "gl-cards");
    group.setAttribute("role", "group"); group.setAttribute("aria-label", t("js.pins.launch.label"));

    var form = el("div", "gl-form"), input = inp("gl-in", ""), go = btn("gl-go", t("js.web.pop.open"));
    form.id = idp + "-form"; form.hidden = true;
    form.appendChild(input); form.appendChild(go);

    var filesForm = el("div", "gl-form gl-files-form");
    filesForm.id = idp + "-files-form"; filesForm.hidden = true;
    var filesInput = inp("gl-in", t("js.files.root.placeholder")), filesGo = btn("gl-go", t("js.web.pop.open"));
    filesForm.appendChild(filesInput); filesForm.appendChild(filesGo);

    var formErr = el("div", "gl-err");
    formErr.setAttribute("role", "alert"); formErr.hidden = true;

    dock.appendChild(group);
    var sc = isPlus ? attachSc(host, wrap, t, o, destroy, sceneryAction) : null;
    dock.appendChild(form);
    if (globalUI) dock.appendChild(filesForm);
    dock.appendChild(formErr);

    host.appendChild(wrap);

    var els = [], cardsOut = [], webBtn = null, filesBtn = null;
    function showErr(node, msg) { if (!node) return; node.textContent = msg || ""; node.hidden = !msg; }
    function syncWebPlaceholder() {
      var ph = state.target === "global" ? t("js.pins.launch.web.url_placeholder") : t("js.web.pop.placeholder");
      input.placeholder = ph; input.setAttribute("aria-label", ph);
    }
    function setForm(open) {
      form.hidden = !open;
      if (open) { filesForm.hidden = true; if (filesBtn) filesBtn.removeAttribute("aria-expanded"); }
      if (!open) showErr(formErr, "");
      if (webBtn) webBtn.setAttribute("aria-expanded", open ? "true" : "false");
    }
    function setFilesForm(open) {
      filesForm.hidden = !open;
      if (open) { setForm(false); if (!filesInput.value && state.defaultRoot) filesInput.value = state.defaultRoot; }
      else showErr(formErr, "");
      if (!filesBtn) return;
      if (open || state.target === "global") {
        filesBtn.setAttribute("aria-controls", filesForm.id);
        filesBtn.setAttribute("aria-expanded", open ? "true" : "false");
      } else {
        filesBtn.removeAttribute("aria-controls"); filesBtn.removeAttribute("aria-expanded");
      }
    }
    function fail(text) { if (o.toast) o.toast(text); }
    function finish(err, card, bEl) {
      if (bEl) { bEl.disabled = false; bEl.removeAttribute("data-busy"); }
      if (err) { fail(errText(err, t("js.pins.launch.failed"))); return; }
      if (!card) { fail(t("js.pins.launch.failed")); return; }
      if (o.pin) o.pin(card);
    }

    function dispatchLaunch(handler, payload, opts) {
      var bEl = opts && opts.btn, onOk = opts && opts.onOk, onErr = opts && opts.onErr;
      var current = epoch, settled = false;
      function settle(err, result) {
        if (settled || current !== epoch) return;
        settled = true;
        if (bEl) { bEl.disabled = false; bEl.removeAttribute("data-busy"); }
        if (err || (result && typeof result === "object" && result.ok === false)) {
          var msg = errText(err || result.error, t("js.pins.launch.failed"));
          if (onErr) onErr(msg); else fail(msg);
          return;
        }
        if (onOk) onOk(result);
        else if (payload.target === "session" && result && o.pin) o.pin(result);
      }
      try {
        var ret = handler(payload, settle);
        if (ret && typeof ret.then === "function") ret.then(function (v) { settle(null, v); }, function (e) { settle(e, null); });
        else if (ret !== undefined) settle(null, ret);
      } catch (e) { settle(t("js.pins.launch.failed"), null); }
    }
    function runStructuredLaunch(spec, opts) {
      var target = state.target, payload = { kind: spec.kind, data: spec.data || {}, target: target };
      if (spec.preset) payload.preset = spec.preset;
      var fn = target === "global" ? (o.onGlobalLaunch || o.onLaunch)
        : (spec.kind === "scratchpad" && o.onScratchpad ? o.onScratchpad : o.onLaunch);
      if (!fn) return false;
      dispatchLaunch(fn, payload, opts);
      return true;
    }

    function toolReady(tool, target) {
      target = target || state.target;
      if (target === "global" ? !(tool.global && !tool.sessionOnly) : tool.globalOnly) return false;
      var ctx = { target: target, writable: state.writable, browseReady: state.browseReady, onScratchpad: o.onScratchpad, onLaunch: o.onLaunch };
      if (target === "global") {
        if (!state.writable || ((tool.id === "web" || tool.id === "files") && !state.browseReady)) return false;
        if (tool.id === "web" || tool.id === "files" || tool.id === "scratchpad") {
          return !!(o.onGlobalLaunch || o.onLaunch || (tool.id === "web" && o.onWeb) ||
            (tool.id === "files" && o.onFiles) || (tool.id === "scratchpad" && o.onScratchpad));
        }
        return typeof tool.ready === "function" ? !!tool.ready(ctx) : true;
      }
      if (!customTools) {
        if ((tool.id === "term" && o.onTerm) || (tool.id === "files" && o.onFiles) ||
            (tool.id === "web" && o.onWeb) || (tool.id === "scratchpad" && (o.onScratchpad || o.onLaunch))) return true;
      }
      return typeof tool.ready === "function" ? !!tool.ready(ctx) : true;
    }

    function buildCards() {
      group.textContent = ""; els = []; cardsOut.length = 0; webBtn = null; filesBtn = null;
      snapshotTools(customTools ? o.tools : BUILTIN_TOOLS).forEach(function (tool) {
        var b = btn("gl-card", null, { "data-tool": tool.id, "data-launch": tool.id });
        var ic = el("span", "gl-ic"); ic.setAttribute("aria-hidden", "true"); ic.innerHTML = o.icon(tool.icon || "file-text");
        var plus = el("span", "gl-plusb", "+"); plus.setAttribute("aria-hidden", "true"); ic.appendChild(plus);
        b.appendChild(ic);
        b.appendChild(el("span", "gl-t", tool.label || (tool.title ? t(tool.title) : tool.id)));
        var sub = el("span", "gl-d"), off = el("span", "gl-off", tool.descText || (tool.desc ? t(tool.desc) : ""));
        sub.appendChild(off); sub.appendChild(el("span", "gl-on")); b.appendChild(sub);
        b.hidden = true;
        if (tool.id === "web") {
          webBtn = b; b.setAttribute("aria-controls", form.id); b.setAttribute("aria-expanded", form.hidden ? "false" : "true");
        } else if (tool.id === "files") { filesBtn = b; }

        b.addEventListener("click", function () {
          if (b.hasAttribute("data-session-only")) { fail(t("js.pins.launch.session_only.toast")); return; }
          if (b.disabled || !toolReady(tool)) return;
          if (tool.id !== "web") setForm(false);
          if (tool.id !== "files") setFilesForm(false);
          if (tool.id === "files" && state.target === "global") {
            setFilesForm(filesForm.hidden); if (!filesForm.hidden) filesInput.focus(); return;
          }
          if (tool.id === "web" && state.target === "global") {
            setForm(form.hidden); if (!form.hidden) input.focus(); return;
          }
          if (tool.id === "scratchpad") {
            b.disabled = true; b.setAttribute("data-busy", "");
            if (runStructuredLaunch({ kind: "scratchpad", data: { title: "", text: "" } }, { btn: b })) return;
            var C = win("WsCards"); finish(null, C && C.open ? C.open("scratchpad", { title: "", text: "" }) : null, b);
            return;
          }
          if (!customTools && state.target === "session") {
            if (tool.id === "term" && o.onTerm) {
              b.disabled = true; b.setAttribute("data-busy", "");
              dispatchLaunch(o.onTerm, { kind: "terminal", data: {}, target: "session" }, { btn: b }); return;
            }
            if (tool.id === "files" && o.onFiles) {
              b.disabled = true; b.setAttribute("data-busy", "");
              dispatchLaunch(o.onFiles, { kind: "explorer", data: {}, target: "session" }, { btn: b }); return;
            }
          }
          b.disabled = true; b.setAttribute("data-busy", "");
          var current = epoch, settled = false, runFn = tool.launch || tool.run;
          if (!runFn) {
            if (!runStructuredLaunch({ kind: tool.kind || tool.id, data: {} }, { btn: b })) finish(t("js.pins.launch.failed"), null, b);
            return;
          }
          try {
            var ret = runFn({
              target: state.target, tool: tool, toast: fail,
              done: function (err, card) { if (settled || current !== epoch) return; settled = true; finish(err, card, b); },
              launch: function (spec) {
                if (settled || current !== epoch) return;
                settled = true;
                if (!runStructuredLaunch(spec || { kind: tool.kind || tool.id, data: {} }, { btn: b })) finish(t("js.pins.launch.failed"), null, b);
              },
              form: function () {
                if (current !== epoch) return;
                settled = true; b.disabled = false; b.removeAttribute("data-busy");
                setForm(form.hidden); if (!form.hidden) input.focus();
              }
            });
            if (ret && typeof ret.then === "function") {
              ret.then(function (card) {
                if (settled || current !== epoch) return;
                settled = true; b.disabled = false; b.removeAttribute("data-busy");
                if (state.target === "session" && card && o.pin) o.pin(card);
              }, function (err) { if (!settled && current === epoch) { settled = true; finish(err, null, b); } });
            } else if (tool.launch && ret === undefined && !settled) {
              settled = true; b.disabled = false; b.removeAttribute("data-busy");
            }
          } catch (e) { if (!settled) { settled = true; finish(t("js.pins.launch.failed"), null, b); } }
        });
        group.appendChild(b); els.push({ tool: tool, el: b, off: off, on: sub.children[1] }); cardsOut.push(b);
      });
    }

    function submitWeb() {
      showErr(formErr, "");
      if (state.target === "global") {
        var url = parseGlobalUrl(input.value);
        if (!url) { showErr(formErr, t("js.pins.launch.web.url_only")); input.focus(); return; }
        var handler = o.onGlobalLaunch || o.onLaunch || o.onWeb;
        if (!handler) { showErr(formErr, t("js.pins.launch.failed")); input.focus(); return; }
        go.disabled = true;
        dispatchLaunch(handler, { kind: "web", data: { url: url }, target: "global" }, {
          btn: go, onOk: function () { input.value = ""; setForm(false); },
          onErr: function (msg) { showErr(formErr, msg); input.focus(); }
        });
        return;
      }
      var W = win("WsWeb"), target = W && W.target ? W.target(input.value) : null;
      if (!target) { input.focus(); return; }
      if (!customTools && o.onWeb) {
        go.disabled = true;
        dispatchLaunch(o.onWeb, { kind: "web", data: target, target: "session" }, {
          btn: go,
          onOk: function (card) {
            if (!card) { fail(t("js.pins.launch.failed")); input.focus(); return; }
            input.value = ""; setForm(false); if (o.pin) o.pin(card);
          }
        });
        return;
      }
      var card = W.open(target);
      if (!card) { fail(t("js.pins.launch.failed")); input.focus(); return; }
      input.value = ""; setForm(false); if (o.pin) o.pin(card);
    }

    function submitFiles() {
      showErr(formErr, "");
      var rootPath = String(filesInput.value || "").trim();
      if (!isAbsPath(rootPath)) { showErr(formErr, t("js.pins.launch.path_abs")); filesInput.focus(); return; }
      var handler = o.onGlobalLaunch || o.onLaunch || o.onFiles;
      if (!handler) { showErr(formErr, t("js.pins.launch.failed")); filesInput.focus(); return; }
      filesGo.disabled = true;
      dispatchLaunch(handler, { kind: "explorer", data: { root: rootPath, dir: "" }, target: "global" }, {
        btn: filesGo, onOk: function () { setFilesForm(false); },
        onErr: function (msg) { showErr(formErr, msg); filesInput.focus(); }
      });
    }

    function bindKey(node, onEnter, onEsc, errEl) {
      node.addEventListener("input", function () { if (errEl && !errEl.hidden) showErr(errEl, ""); });
      node.addEventListener("keydown", function (e) {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") { e.preventDefault(); onEnter(); }
        else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); onEsc(); }
      });
    }
    go.addEventListener("click", submitWeb);
    bindKey(input, submitWeb, function () { setForm(false); if (webBtn && !webBtn.hidden) webBtn.focus(); }, formErr);
    filesGo.addEventListener("click", submitFiles);
    bindKey(filesInput, submitFiles, function () { setFilesForm(false); if (filesBtn && !filesBtn.hidden) filesBtn.focus(); }, formErr);

    function sceneryAction(m) {
      var files = m.form === "files", targetInp = files ? filesInput : input;
      if (m.action === "target") setTarget(m.target);
      else if (m.action === "launch" || m.action === "form-open") {
        var entry = els.find(function (x) {return x.tool.id === m.tool;});
        if (entry && !entry.el.hidden && !entry.el.disabled) entry.el.click();
      } else if (m.action === "form-input") targetInp.value = m.value || "";
      else if (m.action === "form-submit") {
        if (typeof m.value === "string") targetInp.value = m.value;
        if (files) {if (!filesForm.hidden && !filesGo.disabled) submitFiles();}
        else if (!form.hidden && !go.disabled) submitWeb();
      } else if (m.action === "form-cancel") {if (files) setFilesForm(false); else setForm(false);}
    }

    function syncTargetUI() {
      if (state.target === "global" && !state.writable) state.target = "session";
      wrap.setAttribute("data-target", state.target);
      scopeNote.textContent = t(state.target === "global" ? "js.pins.launch.scope.global" : "js.pins.launch.scope.session");
      syncWebPlaceholder();
      if (!targetWrap) return;
      sessionBtn.setAttribute("aria-checked", state.target === "session" ? "true" : "false");
      globalBtn.setAttribute("aria-checked", state.target === "global" ? "true" : "false");
      globalBtn.disabled = !state.writable;
      if (!state.writable) { globalBtn.setAttribute("aria-disabled", "true"); globalBtn.title = t("js.pins.launch.global_readonly"); }
      else { globalBtn.removeAttribute("aria-disabled"); globalBtn.title = ""; }
    }
    function setTarget(next) {
      var want = next === "global" && globalUI && state.writable ? "global" : "session";
      if (state.target === want) { syncTargetUI(); return state.target; }
      state.target = want; setForm(false); setFilesForm(false); showErr(formErr, "");
      syncTargetUI(); refresh();
      return state.target;
    }
    function refresh() {
      syncTargetUI();
      var any = false, web = false, files = false, visibleCount = 0;
      els.forEach(function (x) {
        var ok = toolReady(x.tool), sessionOnly = state.target === "global" && x.tool.id === "term" && toolReady(x.tool, "session");
        var visible = ok || sessionOnly;
        if (x.el.hidden === visible) x.el.hidden = !visible;
        if (sessionOnly) { x.el.setAttribute("aria-disabled", "true"); x.el.setAttribute("data-session-only", ""); x.el.removeAttribute("data-launch"); }
        else { x.el.removeAttribute("aria-disabled"); x.el.removeAttribute("data-session-only"); x.el.setAttribute("data-launch", x.tool.id); }
        x.off.textContent = sessionOnly ? t("js.pins.launch.session_only") : (x.tool.descText || (x.tool.desc ? t(x.tool.desc) : ""));
        x.on.textContent = x.tool.id === "web" ? t("js.pins.launch.enter_url") : t(state.target === "global" ? "js.pins.launch.add.global" : "js.pins.launch.add.session");
        x.el.title = sessionOnly ? t("js.pins.launch.session_only.toast") : "";
        if (visible) visibleCount++;
        if (ok) any = true;
        if (ok && x.tool.id === "web") web = true;
        if (ok && x.tool.id === "files") files = true;
      });
      group.style.setProperty("--gl-cols", Math.max(1, Math.min(visibleCount, 4)));
      group.style.setProperty("--gl-cols-narrow", Math.max(1, Math.min(visibleCount, 2)));
      if (group.hidden === !!visibleCount) group.hidden = !visibleCount;
      if (!web && !form.hidden) setForm(false);
      if ((!files || state.target !== "global") && !filesForm.hidden) setFilesForm(false);
      if (any) host.setAttribute("data-launch", ""); else host.removeAttribute("data-launch");
    }
    function rebuild() { buildCards(); refresh(); }
    function setGlobalState(patch) {
      if (!patch || typeof patch !== "object") return;
      // Legacy preset snapshots remain accepted; the default launcher has no preset UI.
      if (typeof patch.writable === "boolean") state.writable = patch.writable;
      if (typeof patch.defaultRoot === "string") state.defaultRoot = patch.defaultRoot;
      if (typeof patch.browseReady === "boolean") state.browseReady = patch.browseReady;
      if (!state.writable && state.target === "global") state.target = "session";
      refresh();
    }
    function reset() {
      epoch++; input.value = ""; filesInput.value = "";
      setForm(false); setFilesForm(false);
      showErr(formErr, "");
      go.disabled = false; filesGo.disabled = false;
      els.forEach(function (x) { x.el.disabled = false; x.el.removeAttribute("data-busy"); });
      sc && sc.sync();
    }
    function focus() {
      for (var i = 0; i < els.length; i++) if (!els[i].el.hidden && !els[i].el.disabled && !els[i].el.hasAttribute("data-session-only")) { els[i].el.focus(); return; }
      if (sessionBtn) sessionBtn.focus();
    }

    var inst = { rebuild: rebuild };
    instances.push(inst);
    function destroy() {
      var idx = instances.indexOf(inst); if (idx >= 0) instances.splice(idx, 1);
      sc && sc.drop();
    }

    group.hidden = true;
    buildCards();
    refresh();
    sc && sc.init();
    return {
      reset: reset, refresh: refresh, cards: cardsOut, form: form, input: input,
      filesForm: filesForm, filesInput: filesInput,
      setGlobalState: setGlobalState, setTarget: setTarget,
      getTarget: function () { return state.target; }, focus: focus, destroy: destroy, dispose: destroy
    };
  }

  // Scenery ground picker. The first ground is the default; ids match the
  // gallery ground registry (frontend/src/scenery/ground-registry.ts).
  var SCENERY_GROUNDS = ["pasture", "gyeonghoeru", "alps", "thaw", "granada", "namsan", "alhambra", "gwangalli"], GROUND_KEY = "ws.gallery.sceneryGround.v1";
  // Temporary JS-local labels until these keys move to the wsi18n tables;
  // a real translation from t() always wins over this dictionary.
  var SCENERY_TEXT = {
    ko: {"js.pins.launch.scenery.pick": "풍경 고르기", "js.pins.launch.scenery.ground.pasture": "초원", "js.pins.launch.scenery.ground.gyeonghoeru": "경회루", "js.pins.launch.scenery.ground.alps": "알프스", "js.pins.launch.scenery.ground.thaw": "해빙", "js.pins.launch.scenery.ground.granada": "그라나다", "js.pins.launch.scenery.ground.namsan": "남산", "js.pins.launch.scenery.ground.alhambra": "알함브라", "js.pins.launch.scenery.ground.gwangalli": "광안리"},
    en: {"js.pins.launch.scenery.pick": "Choose scenery", "js.pins.launch.scenery.ground.pasture": "Pasture", "js.pins.launch.scenery.ground.gyeonghoeru": "Gyeonghoeru", "js.pins.launch.scenery.ground.alps": "Alps", "js.pins.launch.scenery.ground.thaw": "Thaw", "js.pins.launch.scenery.ground.granada": "Granada", "js.pins.launch.scenery.ground.namsan": "Namsan", "js.pins.launch.scenery.ground.alhambra": "Alhambra", "js.pins.launch.scenery.ground.gwangalli": "Gwangalli"}
  };
  function sceneryText(doc, t, key, extra) {
    var v = t ? t(key) : "";
    if (v && v !== key) return v;
    var r = doc && doc.documentElement, lang = String((r && r.getAttribute && (r.getAttribute("data-lang") || r.getAttribute("lang"))) || "").toLowerCase().slice(0, 2);
    var dict = extra || SCENERY_TEXT;
    return (dict[lang] || dict.en)[key] || key;
  }
  // Reads (value == null) or stores the chosen ground id; unknown ids read as the default.
  function groundPreference(value) {
    try {
      var store = typeof localStorage !== "undefined" && localStorage;
      if (value != null) { if (store) store.setItem(GROUND_KEY, String(value)); return value; }
      var v = store && store.getItem(GROUND_KEY);
      if (SCENERY_GROUNDS.indexOf(v) >= 0) return v;
      // The stored value stays; only what is shown changes.
      if (v && typeof console !== "undefined") console.warn("scenery: unknown stored ground id \"" + v + "\", showing \"" + SCENERY_GROUNDS[0] + "\"");
      return SCENERY_GROUNDS[0];
    } catch (_) { return value != null ? value : SCENERY_GROUNDS[0]; }
  }
  // Button-only menu: the shell portal mirror forwards button clicks, never native selects.
  // The trigger carries data-scenery-menu=<menu>; each item carries data-menu=<section> and
  // data-<section>=<id>. spec = {name, label, wrap, trig, menu, sections:[{name, title, ids, text}]};
  // without spec this is the ground menu.
  function groundPicker(doc, t, idp, onPick, spec) {
    var C = "gl-scenery-";
    spec = spec || {name: "ground", label: sceneryText(doc, t, "js.pins.launch.scenery.pick"), wrap: C + "ground", trig: C + "pick", menu: C + "menu", suffix: "menu",
      sections: [{name: "ground", ids: SCENERY_GROUNDS, text: function (g) { return sceneryText(doc, t, "js.pins.launch.scenery.ground." + g); }}]};
    var id = (idp || "gal") + "-scenery-" + (spec.suffix || spec.name + "-menu"), values = {}, open = false, items = [], first = spec.sections[0].name;
    var el = mk(doc, "div", spec.wrap);
    var trig = mkBtn(doc, C + "pill " + spec.trig, spec.label, {"aria-haspopup": "menu", "aria-expanded": "false", "aria-controls": id, "data-scenery-menu": spec.name, title: spec.label});
    var menu = mk(doc, "div", spec.menu, null, {id: id, role: "menu", "aria-label": spec.label});
    menu.hidden = true;
    spec.sections.forEach(function (s) {
      var box = menu;
      if (s.title) { box = mk(doc, "div", C + "group", null, {role: "group", "aria-label": s.title}); box.appendChild(mk(doc, "span", C + "head", s.title, {"aria-hidden": "true"})); menu.appendChild(box); }
      s.ids.forEach(function (g) {
        var attrs = {role: "menuitemradio", "data-menu": s.name, "aria-checked": "false"}; attrs["data-" + s.name] = g;
        var b = mkBtn(doc, C + "item", s.text(g), attrs);
        b.addEventListener("click", function () { onPick(g, s.name); });
        box.appendChild(b); items.push(b);
      });
    });
    el.appendChild(trig); el.appendChild(menu);
    function outside(e) { if (!el.contains(e.target)) setOpen(false); }
    function setOpen(v) {
      v = !!v; if (v === open) return; open = v;
      trig.setAttribute("aria-expanded", String(v)); menu.hidden = !v;
      doc[v ? "addEventListener" : "removeEventListener"]("pointerdown", outside, true);
      // One mark per document tells a mirrored copy (the shell portal) where focus belongs after this transition.
      var prev = doc.querySelector && doc.querySelector("[data-scenery-focus]"); if (prev) prev.removeAttribute("data-scenery-focus");
      (v ? items.find(function (b) { return b.getAttribute("aria-checked") === "true"; }) || items[0] : trig).setAttribute("data-scenery-focus", "");
    }
    // Idempotent: attribute writes would wake the launcher's MutationObserver.
    function setValue(g, section) {
      section = section || first;
      var mine = items.filter(function (b) { return b.getAttribute("data-menu") === section; });
      if (g === values[section] || !mine.some(function (b) { return b.getAttribute("data-" + section) === g; })) return;
      values[section] = g;
      mine.forEach(function (b) { b.setAttribute("aria-checked", String(b.getAttribute("data-" + section) === g)); });
    }
    // A dynamic trigger shows the current choice; its accessible name keeps the menu purpose.
    function setLabel(text) { if (trig.textContent !== text) { trig.textContent = text; trig.title = text; trig.setAttribute("aria-label", spec.label + ": " + text); } }
    trig.addEventListener("click", function () {
      setOpen(!open);
      if (open) (items.find(function (b) { return b.getAttribute("aria-checked") === "true"; }) || items[0]).focus();
    });
    el.addEventListener("keydown", function (e) {
      if (!open) return;
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); setOpen(false); trig.focus(); }
      else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        var i = items.indexOf(doc.activeElement), n = items.length;
        e.preventDefault(); items[i < 0 ? 0 : (i + (e.key === "ArrowDown" ? 1 : n - 1)) % n].focus();
      }
    });
    spec.sections.forEach(function (s) { setValue(s.ids[0], s.name); });
    return {el: el, setOpen: setOpen, isOpen: function () { return open; }, setValue: setValue, setLabel: setLabel,
      value: function (section) { return values[section || first]; }, dispose: function () { setOpen(false); }};
  }

  var helpers = {
    mk: mk, mkBtn: mkBtn, mkInput: mkInput,
    isAbsPath: isAbsPath, parseGlobalUrl: parseGlobalUrl, errText: errText,
    attachLauncher: attachLauncher,
    SCENERY_GROUNDS: SCENERY_GROUNDS, sceneryText: sceneryText, groundPreference: groundPreference, groundPicker: groundPicker
  };
  if (typeof module !== "undefined" && module.exports) module.exports = helpers;
  if (typeof window !== "undefined") window.__WsGalLaunchHelpers = helpers;
})();
