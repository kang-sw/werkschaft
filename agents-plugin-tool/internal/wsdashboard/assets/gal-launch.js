// Quick-launch cards on the empty pinned page (.gal-plus, window.WsGalLaunch).
// Supports Session and Global pin targets, built-in tools (terminal, files,
// web, scratchpad), runtime panel-type registration (WsGalLaunch.register),
// and saved url/file/folder presets. Legacy callers passing {host, t, icon,
// pin, toast, tools} keep the exact original session-only behavior; the drop
// hint stays whatever is ready and dropping on the page is untouched.
(function () {
  var doc = typeof document !== "undefined" ? document : null;
  var registered = [], instances = [];
  var W=typeof window<"u"?window:0,scC={},GA=["inert","hidden","data-away","data-session-hold"],win=n=>W&&W[n];
  function loadSc(u,f,c){
    f=typeof f==="function"?f:0;
    if(!f&&!u)return Promise.resolve(null);
    c=f?c:scC;
    return c.p&&(f||c.u===u)?c.p:(c.u=u,c.p=Promise.resolve().then(()=>f?f(u):import(u)).then(m=>m||(c.p=null),()=>(c.p=null)));
  }
  function attachSc(host,wrap,t,o,onEnd){
    var on,dead,ep=0,h,bg,mo,io,gal,obs,see=1,loc={},C="gl-scenery-",H={"aria-hidden":"true"};
    var bar=mk("div",C+"bar"),tog=mkBtn(C+"pill "+C+"toggle"),rsd=mkBtn(C+"pill "+C+"reseed",t("js.pins.launch.scenery.reseed"));
    rsd.hidden=true;bar.appendChild(tog);bar.appendChild(rsd);wrap.appendChild(bar);
    var R=()=>doc.documentElement,has=(e,a)=>e&&e.hasAttribute&&e.hasAttribute(a),bgal=()=>gal||(host.closest&&host.closest("#bgal"));
    var ui=v=>{tog.setAttribute("aria-pressed",!!v+"");tog.textContent=t(v?"js.pins.launch.scenery.off":"js.pins.launch.scenery.on");rsd.hidden=!v;};
    var ls=v=>{try{var s=typeof localStorage<"u"&&localStorage,k="ws.gallery.scenery.v1";return s&&(v==null?s.getItem(k)==="1":s.setItem(k,+!!v+""));}catch(e){return false;}};
    var ob=(e,f)=>e&&mo&&mo.observe(e,{attributes:true,attributeFilter:f});
    var vis=()=>{
      var s=host.style,f=s&&(s.getPropertyValue?s.getPropertyValue("--gal-off"):s["--gal-off"]),b=bgal();
      return !!(!doc.hidden&&!has(R(),"data-animation-paused")&&has(host,"data-active")&&!host.inert&&!has(host,"inert")&&(!f||/^\s*(0|0px|0%)\s*$/.test(f))&&!(b&&(b.inert||GA.some(a=>has(b,a))))&&see);
    };
    var sync=()=>{if(h&&!dead){if(!gal&&mo)ob(gal=bgal(),GA);h.setActive(vis());}};
    function watch(v){
      if(!obs!==v)return;obs=v;
      var m=v?"addEventListener":"removeEventListener",ev=(x,n,f)=>x&&x[m]&&x[m](n,f);
      ev(doc,"ws-page-visibility",sync);ev(doc,"visibilitychange",sync);ev(W,"pagehide",onEnd);
      if(!v)return mo&&mo.disconnect(),io&&io.disconnect(),mo=io=gal=null;
      var MO=win("MutationObserver"),IO=win("IntersectionObserver");
      if(MO){mo=new MO(sync);ob(host,["data-active","inert","style"]);ob(R(),["data-animation-paused"]);ob(gal=bgal(),GA);}
      if(IO){see=0;(io=new IO(es=>{var e=es.find(x=>x.target===host);if(e)see=!!e.isIntersecting;sync();})).observe(host);}
    }
    function clear(u){
      watch(false);if(h){try{h.dispose&&h.dispose();}catch(e){}h=null;}
      if(bg){bg.remove?bg.remove():host.children&&host.children.splice(host.children.indexOf(bg),1);bg=null;}
      host.removeAttribute("data-scenery");if(u){on=0;ui(0);}
    }
    function set(v,save){
      if(dead)return;if(save)ls(v);on=!!v;var my=++ep,ok=()=>on&&!dead&&my===ep,fail=()=>{(o.loadScenery?loc:scC).p=null;ep++;clear(1);};
      if(!on)return clear(1);ui(1);if(bg)return;
      host.setAttribute("data-scenery","");bg=mk("div",C+"bg",null,H);bg.appendChild(mk("canvas",C+"canvas",null,H));
      host.insertBefore?host.insertBefore(bg,wrap):host.appendChild(bg);watch(true);
      var r=R(),u=r&&r.getAttribute?r.getAttribute("data-gallery-scenery-module"):"";
      loadSc(u,o.loadScenery,loc).then(mod=>{
        if(!ok())return;if(!mod||typeof mod.mount!=="function")return fail();
        var m,mm=win("matchMedia");
        try{m=mod.mount({host:bg,t,reduced:!!(mm&&mm("(prefers-reduced-motion: reduce)").matches),onFallback:fail});}catch(e){}
        if(!ok()||!m){try{m&&m.dispose&&m.dispose();}catch(e){}return ok()&&fail();}
        h=m;sync();
      });
    }
    ui(0);tog.addEventListener("click",()=>set(!on,1));rsd.addEventListener("click",()=>{h&&h.reseed&&h.reseed();});
    return{init:()=>{ls(null)&&set(1,0);},sync,drop:()=>{if(!dead){dead=1;ep++;clear();}}};
  }
  function mk(tag, cls, text, attrs) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    if (attrs) Object.keys(attrs).forEach(function (k) { e.setAttribute(k, attrs[k]); });
    return e;
  }
  function mkBtn(cls, text, attrs) { var b = mk("button", cls, text, attrs); b.type = "button"; return b; }
  function mkInput(cls, ph) {
    var i = mk("input", cls);
    i.type = "text"; i.spellcheck = false; i.setAttribute("autocomplete", "off");
    if (ph) { i.placeholder = ph; i.setAttribute("aria-label", ph); }
    return i;
  }
  function isAbsPath(s) {
    if (typeof s !== "string") return false;
    var v = s.trim();
    return !!v && (v.charAt(0) === "/" || /^[A-Za-z]:[\\/]/.test(v) || /^\\\\[^\\]/.test(v));
  }
  function isAbsFilePath(s) {
    if (!isAbsPath(s)) return false;
    var v = s.trim();
    if (v === "/" || /[\\/]$/.test(v)) return false;
    var slash = Math.max(v.lastIndexOf("/"), v.lastIndexOf("\\"));
    return slash >= 0 && slash < v.length - 1;
  }
  function splitAbsFile(abs) {
    var v = String(abs || "").trim(), slash = Math.max(v.lastIndexOf("/"), v.lastIndexOf("\\"));
    if (slash <= 0) return { root: "/", path: v.replace(/^\/+/, "") };
    var root = v.slice(0, slash);
    if (/^[A-Za-z]:$/.test(root)) root += v.charAt(slash);
    return { root: root, path: v.slice(slash + 1) };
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
  function defaultPresetLabel(kind, data) {
    if (kind === "url") return String((data && data.url) || "").replace(/^https?:\/\//i, "").replace(/\/+$/, "") || "URL";
    var p = (data && data.abs_path) ? String(data.abs_path)
      : (data && data.root && data.path) ? String(data.root) + "/" + String(data.path)
      : (data && data.root) ? String(data.root) + (data.dir ? "/" + String(data.dir) : "") : "";
    p = p.replace(/[\\/]+$/, "");
    var idx = Math.max(p.lastIndexOf("/"), p.lastIndexOf("\\"));
    return (idx >= 0 ? p.slice(idx + 1) : p) || p;
  }
  function presetSubtitle(preset) {
    var d = (preset && preset.data) || {};
    if (preset.kind === "url") return String(d.url || "");
    if (d.abs_path) return String(d.abs_path);
    var tail = preset.kind === "file" ? d.path : d.dir;
    return d.root ? (tail ? String(d.root).replace(/[\\/]+$/, "") + "/" + String(tail) : String(d.root)) : String(tail || "");
  }
  function mapPresetLaunch(preset) {
    var d = (preset && preset.data) || {};
    if (preset.kind === "url") return { kind: "web", data: { url: String(d.url || "") } };
    if (preset.kind === "file") {
      return { kind: "preview", data: (d.root || d.path) ? { root: String(d.root || ""), path: String(d.path || "") } : splitAbsFile(d.abs_path || "") };
    }
    return { kind: "explorer", data: { root: String(d.root || d.abs_path || ""), dir: String(d.dir || "") } };
  }
  function presetIcon(kind) { return kind === "url" ? "globe" : (kind === "file" ? "file" : "folder-open"); }
  function presetKindLabel(t, kind) {
    if (kind === "url") return t("js.pins.launch.preset.kind.url");
    if (kind === "file") return t("js.pins.launch.preset.kind.file");
    return t("js.pins.launch.preset.kind.folder");
  }
  function errText(err, fallback) {
    if (!err) return fallback;
    if (typeof err === "string") return err;
    return (err && typeof err.message === "string" && err.message) ? err.message : fallback;
  }

  // TOOLS keeps the original 3 session tools in display order so existing
  // callers and tests that destructure WsGalLaunch.TOOLS stay compatible.
  var TOOLS = [
    {
      // WsTerm hands its create's callback no card, but opens the new one
      // (WsCards.open) in the very run that calls back: the card opened in
      // that run is the one. A card another path opened since the click (a
      // reconcile of restored terminals) is never taken for it; when the
      // create reused such a card, the newest opened since the click is it.
      id: "term", kind: "terminal", icon: "square-terminal",
      title: "js.pins.launch.term", desc: "js.pins.launch.term.desc",
      global: false, sessionOnly: true,
      ready: function () { return !!(win("WsTerm") && win("WsTerm").create && doc && doc.querySelector(".board-action.tnew")); },
      run: function (ctx) {
        var C = win("WsCards"), since = C && C.mark ? C.mark() : 0;
        win("WsTerm").create({}, function (err) {
          if (err) { ctx.done(err, null); return; }
          ctx.done(null, C && C.fresh ? C.fresh("terminal", since, true) || C.fresh("terminal", since, false) : null);
        });
      }
    },
    {
      id: "files", kind: "explorer", icon: "folder-open",
      title: "js.pins.launch.files", desc: "js.pins.launch.files.desc",
      global: true, sessionOnly: false,
      ready: function () { var F = win("WsFiles"); return !!(F && F.open && F.ready && F.ready()); },
      run: function (ctx) { var F = win("WsFiles"); ctx.done(null, F.open(F.defaultLocation())); }
    },
    {
      id: "web", kind: "web", icon: "globe",
      title: "js.pins.launch.web", desc: "js.pins.launch.web.desc",
      global: true, sessionOnly: false,
      ready: function () { var W = win("WsWeb"); return !!(W && W.open && W.target && W.ready && W.ready()); },
      run: function (ctx) { ctx.form(); }
    }
  ];

  // Built-in Scratchpad / Memo tool included in default attach() (when o.tools
  // is omitted) and in WsGalLaunch.tools(), portable across Session and Global.
  var SCRATCHPAD = {
    id: "scratchpad", kind: "scratchpad", icon: "file-text",
    title: "js.pins.launch.scratchpad", desc: "js.pins.launch.scratchpad.desc",
    global: true, sessionOnly: false,
    ready: function (ctx) {
      if (ctx && (ctx.target === "global" || ctx.onScratchpad || ctx.onLaunch)) return true;
      var C = win("WsCards");
      return !!(C && C.open);
    },
    run: function (ctx) {
      if (ctx && ctx.launch) { ctx.launch({ kind: "scratchpad", data: { title: "", text: "" } }); return; }
      var C = win("WsCards");
      ctx.done(null, C && C.open ? C.open("scratchpad", { title: "", text: "" }) : null);
    }
  };
  var BUILTIN_TOOLS = TOOLS.concat([SCRATCHPAD]);

  function normalizeDef(def) {
    if (!def || typeof def.id !== "string" || !def.id.trim()) return null;
    var id = def.id.trim(), isGlobal = !!def.global && !def.sessionOnly;
    return {
      id: id, kind: def.kind || id, icon: def.icon || "file-text",
      title: def.labelKey || def.title || "", label: def.label || "",
      desc: def.descKey || def.desc || "",
      descText: def.descKey ? "" : (def.desc && def.desc.indexOf("js.") !== 0 ? def.desc : ""),
      global: isGlobal, sessionOnly: !!def.sessionOnly || !isGlobal, globalOnly: !!def.globalOnly,
      ready: typeof def.ready === "function" ? def.ready : null, form: def.form || null,
      launch: typeof def.launch === "function" ? def.launch : null,
      run: typeof def.run === "function" ? def.run : null
    };
  }
  function register(def) {
    var norm = normalizeDef(def);
    if (!norm) return null;
    var idx = registered.findIndex(function (d) { return d.id === norm.id; });
    if (idx >= 0) registered[idx] = norm; else registered.push(norm);
    instances.slice().forEach(function (inst) { inst.rebuild(); });
    return norm;
  }
  function unregister(id) {
    var key = String(id || "").trim(), before = registered.length;
    registered = registered.filter(function (d) { return d.id !== key; });
    if (registered.length === before) return false;
    instances.slice().forEach(function (inst) { inst.rebuild(); });
    return true;
  }
  function snapshotTools(base) {
    var out = (base || BUILTIN_TOOLS).slice();
    registered.forEach(function (ext) {
      var idx = out.findIndex(function (x) { return x.id === ext.id; });
      if (idx >= 0) out[idx] = ext; else out.push(ext);
    });
    return out;
  }
  function tools() { return snapshotTools(BUILTIN_TOOLS).map(function (x) { return Object.assign({}, x); }); }
  function isGlobalEnabled(o) {
    return !!(o.globalEnabled || o.onLaunch || o.onGlobalLaunch || o.onPresetLaunch ||
      o.onSavePreset || o.onRemovePreset || typeof o.globalWritable === "boolean" || Array.isArray(o.presets));
  }

  function attach(o) {
    // idPrefix names this instance's form ids, so two launchers coexist.
    var epoch = 0, host = o.host, t = o.t, customTools = Array.isArray(o.tools), globalUI = isGlobalEnabled(o), idp = o.idPrefix || "gal-launch";
    var isPlus = !!(host && host.classList && host.classList.contains("gal-plus"));
    var state = {
      target: (globalUI && o.initialTarget === "global" && o.globalWritable !== false) ? "global" : "session",
      writable: o.globalWritable !== false,
      presets: Array.isArray(o.presets) ? o.presets.slice() : [],
      defaultRoot: typeof o.defaultRoot === "string" ? o.defaultRoot : "",
      browseReady: o.globalBrowseReady !== false,
      presetKind: "url"
    };

    host.textContent = "";
    var wrap = mk("div", "gl-wrap");
    wrap.setAttribute("data-target", state.target);
    wrap.appendChild(mk("div", "gl-drop", t("js.pins.drop")));

    var targetWrap = null, sessionBtn = null, globalBtn = null;
    if (globalUI) {
      targetWrap = mk("div", "gl-target");
      targetWrap.setAttribute("role", "radiogroup");
      targetWrap.setAttribute("aria-label", t("js.pins.launch.target"));
      sessionBtn = mkBtn("gl-target-btn", t("js.pins.launch.target.session"), { role: "radio", "data-target": "session" });
      globalBtn = mkBtn("gl-target-btn", t("js.pins.launch.target.global"), { role: "radio", "data-target": "global" });
      targetWrap.appendChild(sessionBtn); targetWrap.appendChild(globalBtn); wrap.appendChild(targetWrap);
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

    var group = mk("div", "gl-cards");
    group.setAttribute("role", "group"); group.setAttribute("aria-label", t("js.pins.launch.label"));

    var form = mk("div", "gl-form"), input = mkInput("gl-in", ""), go = mkBtn("gl-go", t("js.web.pop.open"));
    form.id = idp + "-form"; form.hidden = true;
    form.appendChild(input); form.appendChild(go);

    var filesForm = mk("div", "gl-form gl-files-form");
    filesForm.id = idp + "-files-form"; filesForm.hidden = true;
    var filesInput = mkInput("gl-in", t("js.files.root.placeholder")), filesGo = mkBtn("gl-go", t("js.web.pop.open"));
    filesForm.appendChild(filesInput); filesForm.appendChild(filesGo);

    var formErr = mk("div", "gl-err");
    formErr.setAttribute("role", "alert"); formErr.hidden = true;

    wrap.appendChild(group);
    var sc = isPlus ? attachSc(host, wrap, t, o, destroy) : null;
    wrap.appendChild(form);
    if (globalUI) wrap.appendChild(filesForm);
    wrap.appendChild(formErr);

    var presetsWrap = null, presetAddBtn = null, presetForm = null, presetKindBtns = [];
    var presetLabelIn = null, presetValIn = null, presetErr = null, presetSaveBtn = null, presetCancelBtn = null;
    var presetList = null, presetEmpty = null;
    if (globalUI) {
      presetsWrap = mk("div", "gl-presets");
      var presetsHd = mk("div", "gl-presets-hd");
      presetsHd.appendChild(mk("span", "gl-presets-t", t("js.pins.launch.presets")));
      presetAddBtn = mkBtn("gl-preset-add", null, { "data-preset-add": "" });
      var addIc = mk("span", "gl-preset-add-ic"); addIc.setAttribute("aria-hidden", "true"); addIc.innerHTML = o.icon("plus");
      presetAddBtn.appendChild(addIc); presetAddBtn.appendChild(mk("span", "", t("js.pins.launch.preset.add")));
      presetsHd.appendChild(presetAddBtn); presetsWrap.appendChild(presetsHd);

      presetForm = mk("div", "gl-preset-form"); presetForm.hidden = true;
      var kindBar = mk("div", "gl-preset-kinds");
      kindBar.setAttribute("role", "radiogroup"); kindBar.setAttribute("aria-label", t("js.pins.launch.preset.kind"));
      ["url", "file", "folder"].forEach(function (k) {
        var kb = mkBtn("gl-preset-kind", presetKindLabel(t, k), { role: "radio", "data-preset-kind": k });
        kb.addEventListener("click", function () { setPresetKind(k); });
        kindBar.appendChild(kb); presetKindBtns.push({ kind: k, el: kb });
      });
      presetForm.appendChild(kindBar);
      presetLabelIn = mkInput("gl-in gl-preset-label", t("js.pins.launch.preset.label_ph"));
      presetValIn = mkInput("gl-in gl-preset-val", "");
      presetErr = mk("div", "gl-err gl-preset-err"); presetErr.setAttribute("role", "alert"); presetErr.hidden = true;
      var presetActs = mk("div", "gl-preset-acts");
      presetSaveBtn = mkBtn("gl-go", t("js.pins.launch.preset.save"), { "data-preset-save": "" });
      presetCancelBtn = mkBtn("gl-cancel", t("js.pins.launch.preset.cancel"), { "data-preset-cancel": "" });
      presetActs.appendChild(presetSaveBtn); presetActs.appendChild(presetCancelBtn);
      presetForm.appendChild(presetLabelIn); presetForm.appendChild(presetValIn);
      presetForm.appendChild(presetErr); presetForm.appendChild(presetActs);
      presetsWrap.appendChild(presetForm);

      presetList = mk("div", "gl-preset-list");
      presetEmpty = mk("div", "gl-preset-empty", t("js.pins.launch.presets.empty"));
      presetsWrap.appendChild(presetList); presetsWrap.appendChild(presetEmpty);
      wrap.appendChild(presetsWrap);
    }

    wrap.appendChild(mk("div", "gl-hint", t("js.pins.launch.hint")));
    host.appendChild(wrap);

    var els = [], cardsOut = [], webBtn = null, filesBtn = null;
    function showErr(el, msg) { if (!el) return; el.textContent = msg || ""; el.hidden = !msg; }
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
    function setPresetKind(k) {
      state.presetKind = k;
      presetKindBtns.forEach(function (x) { x.el.setAttribute("aria-checked", x.kind === k ? "true" : "false"); });
      if (!presetValIn) return;
      var ph = k === "url" ? t("js.pins.launch.web.url_placeholder")
        : (k === "file" ? t("js.pins.launch.preset.file_ph") : t("js.files.root.placeholder"));
      presetValIn.placeholder = ph; presetValIn.setAttribute("aria-label", ph);
      if (k === "folder" && !presetValIn.value && state.defaultRoot) presetValIn.value = state.defaultRoot;
      showErr(presetErr, "");
    }
    function setPresetForm(open) {
      if (!presetForm) return;
      presetForm.hidden = !open;
      if (presetAddBtn) presetAddBtn.setAttribute("aria-expanded", open ? "true" : "false");
      if (open) { setPresetKind(state.presetKind || "url"); if (presetValIn) presetValIn.focus(); }
      else showErr(presetErr, "");
    }
    function fail(text) { if (o.toast) o.toast(text); }
    function finish(err, card, btn) {
      if (btn) { btn.disabled = false; btn.removeAttribute("data-busy"); }
      if (err) { fail(errText(err, t("js.pins.launch.failed"))); return; }
      if (!card) { fail(t("js.pins.launch.failed")); return; }
      if (o.pin) o.pin(card);
    }

    function dispatchLaunch(handler, payload, opts) {
      var btn = opts && opts.btn, onOk = opts && opts.onOk, onErr = opts && opts.onErr;
      var current = epoch, settled = false;
      function settle(err, result) {
        if (settled || current !== epoch) return;
        settled = true;
        if (btn) { btn.disabled = false; btn.removeAttribute("data-busy"); }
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

    function toolReady(tool) {
      if (state.target === "global" ? !(tool.global && !tool.sessionOnly) : tool.globalOnly) return false;
      var ctx = { target: state.target, writable: state.writable, browseReady: state.browseReady, onScratchpad: o.onScratchpad, onLaunch: o.onLaunch };
      if (state.target === "global") {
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
        var b = mkBtn("gl-card", null, { "data-launch": tool.id });
        var ic = mk("span", "gl-ic"); ic.setAttribute("aria-hidden", "true"); ic.innerHTML = o.icon(tool.icon || "file-text");
        b.appendChild(ic);
        b.appendChild(mk("span", "gl-t", tool.label || (tool.title ? t(tool.title) : tool.id)));
        b.appendChild(mk("span", "gl-d", tool.descText || (tool.desc ? t(tool.desc) : "")));
        b.hidden = true;
        if (tool.id === "web") {
          webBtn = b; b.setAttribute("aria-controls", form.id); b.setAttribute("aria-expanded", form.hidden ? "false" : "true");
        } else if (tool.id === "files") { filesBtn = b; }

        b.addEventListener("click", function () {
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
        group.appendChild(b); els.push({ tool: tool, el: b }); cardsOut.push(b);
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

    function bindKey(inp, onEnter, onEsc, errEl) {
      inp.addEventListener("input", function () { if (errEl && !errEl.hidden) showErr(errEl, ""); });
      inp.addEventListener("keydown", function (e) {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") { e.preventDefault(); onEnter(); }
        else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); onEsc(); }
      });
    }
    go.addEventListener("click", submitWeb);
    bindKey(input, submitWeb, function () { setForm(false); if (webBtn && !webBtn.hidden) webBtn.focus(); }, formErr);
    filesGo.addEventListener("click", submitFiles);
    bindKey(filesInput, submitFiles, function () { setFilesForm(false); if (filesBtn && !filesBtn.hidden) filesBtn.focus(); }, formErr);

    function launchPreset(preset, btn) {
      var mapped = mapPresetLaunch(preset), target = state.target;
      if (o.onPresetLaunch) {
        if (btn) { btn.disabled = true; btn.setAttribute("data-busy", ""); }
        var current = epoch, settled = false;
        function done(err, res) {
          if (settled || current !== epoch) return;
          settled = true;
          if (btn) { btn.disabled = false; btn.removeAttribute("data-busy"); }
          if (err || (res && typeof res === "object" && res.ok === false)) {
            fail(errText(err || res.error, t("js.pins.launch.failed"))); return;
          }
          if (target === "session" && res && o.pin) o.pin(res);
        }
        try {
          var ret = o.onPresetLaunch(preset, target, mapped, done);
          if (ret && typeof ret.then === "function") ret.then(function (v) { done(null, v); }, function (e) { done(e, null); });
          else if (ret !== undefined || o.onPresetLaunch.length < 4) done(null, ret);
        } catch (e) { done(t("js.pins.launch.failed"), null); }
        return;
      }
      if (btn) { btn.disabled = true; btn.setAttribute("data-busy", ""); }
      if (runStructuredLaunch({ kind: mapped.kind, data: mapped.data, preset: preset }, { btn: btn })) return;
      if (target === "session") {
        var card = mapped.kind === "web" && win("WsWeb") && win("WsWeb").open ? win("WsWeb").open(mapped.data)
          : mapped.kind === "explorer" && win("WsFiles") && win("WsFiles").open ? win("WsFiles").open(mapped.data)
          : mapped.kind === "preview" && win("WsCards") && win("WsCards").open ? win("WsCards").open("preview", mapped.data) : null;
        finish(null, card, btn); return;
      }
      finish(t("js.pins.launch.failed"), null, btn);
    }

    function submitPreset() {
      if (!o.onSavePreset || !state.writable) return;
      showErr(presetErr, "");
      var kind = state.presetKind || "url", rawVal = String(presetValIn.value || "").trim(), data;
      if (kind === "url") {
        var url = parseGlobalUrl(rawVal);
        if (!url) { showErr(presetErr, t("js.pins.launch.web.url_only")); presetValIn.focus(); return; }
        data = { url: url };
      } else if (kind === "file") {
        if (!isAbsFilePath(rawVal)) { showErr(presetErr, t("js.pins.launch.preset.file_abs")); presetValIn.focus(); return; }
        data = { abs_path: rawVal };
      } else {
        if (!isAbsPath(rawVal)) { showErr(presetErr, t("js.pins.launch.path_abs")); presetValIn.focus(); return; }
        data = { abs_path: rawVal };
      }
      var label = String(presetLabelIn.value || "").trim() || defaultPresetLabel(kind, data);
      presetSaveBtn.disabled = true;
      dispatchLaunch(o.onSavePreset, { kind: kind, label: label, data: data }, {
        btn: presetSaveBtn,
        onOk: function () { presetLabelIn.value = ""; presetValIn.value = ""; setPresetForm(false); },
        onErr: function (msg) { showErr(presetErr, msg); presetValIn.focus(); }
      });
    }

    function renderPresets() {
      if (!presetsWrap) return;
      var canSave = !!(state.writable && o.onSavePreset), canRemove = !!(state.writable && o.onRemovePreset);
      if (presetAddBtn) presetAddBtn.hidden = !canSave;
      if (!canSave && presetForm && !presetForm.hidden) setPresetForm(false);
      presetList.textContent = "";
      var list = state.presets || [];
      presetsWrap.hidden = !(list.length > 0 || canSave);
      presetEmpty.hidden = list.length > 0;
      presetList.hidden = list.length === 0;
      list.forEach(function (preset) {
        if (!preset || !preset.kind) return;
        var row = mk("div", "gl-preset-row");
        if (preset.id) row.setAttribute("data-preset-id", preset.id);
        row.setAttribute("data-preset-kind", preset.kind);
        var btn = mkBtn("gl-preset-btn");
        var ic = mk("span", "gl-preset-ic"); ic.setAttribute("aria-hidden", "true"); ic.innerHTML = o.icon(presetIcon(preset.kind));
        btn.appendChild(ic);
        var body = mk("span", "gl-preset-body"), top = mk("span", "gl-preset-top");
        top.appendChild(mk("span", "gl-preset-name", preset.label || defaultPresetLabel(preset.kind, preset.data)));
        top.appendChild(mk("span", "gl-preset-badge", presetKindLabel(t, preset.kind)));
        body.appendChild(top);
        var sub = presetSubtitle(preset);
        if (sub) body.appendChild(mk("span", "gl-preset-sub", sub));
        btn.appendChild(body);
        btn.addEventListener("click", function () { if (!btn.disabled) launchPreset(preset, btn); });
        row.appendChild(btn);
        if (canRemove && preset.id) {
          var rm = mkBtn("gl-preset-rm", null, { "data-preset-remove": preset.id, "aria-label": t("js.pins.launch.preset.remove") });
          rm.title = t("js.pins.launch.preset.remove"); rm.innerHTML = o.icon("x");
          rm.addEventListener("click", function (e) {
            e.stopPropagation();
            if (rm.disabled) return;
            rm.disabled = true;
            var done = function (err) { rm.disabled = false; if (err) fail(errText(err, t("js.pins.launch.failed"))); };
            try {
              var ret = o.onRemovePreset(preset.id, preset, done);
              if (ret && typeof ret.then === "function") {
                ret.then(function (r) { done(r && r.ok === false ? (r.error || t("js.pins.launch.failed")) : null); }, done);
              } else if (o.onRemovePreset.length < 3) {
                done(ret && ret.ok === false ? (ret.error || t("js.pins.launch.failed")) : null);
              }
            } catch (ex) { done(t("js.pins.launch.failed")); }
          });
          row.appendChild(rm);
        }
        presetList.appendChild(row);
      });
    }

    if (globalUI) {
      presetAddBtn.addEventListener("click", function () { if (state.writable && o.onSavePreset) setPresetForm(presetForm.hidden); });
      presetCancelBtn.addEventListener("click", function () { setPresetForm(false); });
      presetSaveBtn.addEventListener("click", submitPreset);
      bindKey(presetLabelIn, submitPreset, function () { setPresetForm(false); }, presetErr);
      bindKey(presetValIn, submitPreset, function () { setPresetForm(false); }, presetErr);
      setPresetKind("url");
    }

    function syncTargetUI() {
      if (state.target === "global" && !state.writable) state.target = "session";
      wrap.setAttribute("data-target", state.target);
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
      var any = false, web = false, files = false;
      els.forEach(function (x) {
        var ok = toolReady(x.tool);
        if (x.el.hidden === ok) x.el.hidden = !ok;
        if (ok) any = true;
        if (ok && x.tool.id === "web") web = true;
        if (ok && x.tool.id === "files") files = true;
      });
      if (group.hidden === any) group.hidden = !any;
      if (!web && !form.hidden) setForm(false);
      if ((!files || state.target !== "global") && !filesForm.hidden) setFilesForm(false);
      if (globalUI) renderPresets();
      var hasPresets = !!(presetsWrap && !presetsWrap.hidden && state.presets.length > 0);
      if (any || hasPresets) host.setAttribute("data-launch", ""); else host.removeAttribute("data-launch");
    }
    function rebuild() { buildCards(); refresh(); }
    function setGlobalState(patch) {
      if (!patch || typeof patch !== "object") return;
      if (Array.isArray(patch.presets)) state.presets = patch.presets.slice();
      if (typeof patch.writable === "boolean") state.writable = patch.writable;
      if (typeof patch.defaultRoot === "string") state.defaultRoot = patch.defaultRoot;
      if (typeof patch.browseReady === "boolean") state.browseReady = patch.browseReady;
      if (!state.writable && state.target === "global") state.target = "session";
      refresh();
    }
    function reset() {
      epoch++; input.value = ""; filesInput.value = "";
      setForm(false); setFilesForm(false); setPresetForm(false);
      showErr(formErr, ""); showErr(presetErr, "");
      go.disabled = false; filesGo.disabled = false;
      if (presetSaveBtn) presetSaveBtn.disabled = false;
      els.forEach(function (x) { x.el.disabled = false; x.el.removeAttribute("data-busy"); });
      sc && sc.sync();
    }
    function focus() {
      for (var i = 0; i < els.length; i++) if (!els[i].el.hidden && !els[i].el.disabled) { els[i].el.focus(); return; }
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

  var api = { attach: attach, register: register, unregister: unregister, tools: tools, TOOLS: TOOLS };
  if (typeof module !== "undefined" && module.exports) module.exports = api;
  if (W) W.WsGalLaunch = api;
})();
