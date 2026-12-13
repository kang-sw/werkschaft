(function () {
  var doc = typeof document !== "undefined" ? document : null;
  var registered = [], instances = [];
  var W = typeof window !== "undefined" ? window : null, win = n => W && W[n];
  var localManager = null, localUsers = 0, slotSequence = 0;
  var GA = ["inert", "hidden", "data-away", "data-session-hold"];
  function attachSc(host, wrap, t, o, onEnd, runAction) {
    var on = false, dead = false, mo, gate, io, ro, gal, lease = null, watching = false, see = true, clips = null, hostWidth = null, barWidth = null, chipDirty = true, pendingActivate = false, lastSnapshot = "", lastState = null;
    var manager, remote, C = "gl-scenery-", slotId = host.id || (o.idPrefix === "conv-launch" ? "conv-plus" : o.idPrefix || "board-gallery");
    // Callers may attach more than one anonymous launcher in a standalone document.
    if (!host.id && !o.idPrefix && localUsers) slotId += "-" + (++slotSequence);
    localUsers++;
    var scheduler = W && W.wsLayoutScheduler, owner = {name:"gal-launch", slot:slotId};
    var bar = mk("div", C+"bar"), tog = mkBtn(C+"pill "+C+"toggle"), rsd = mkBtn(C+"pill "+C+"reseed", t("js.pins.launch.scenery.reseed"));
    rsd.hidden = true; bar.appendChild(tog); bar.appendChild(rsd); wrap.appendChild(bar);
    var root = () => doc.documentElement, has = (e,a) => !!(e && e.hasAttribute && e.hasAttribute(a));
    function ui() {
      tog.setAttribute("aria-pressed", String(on)); tog.textContent = t(on ? "js.pins.launch.scenery.off" : "js.pins.launch.scenery.on"); rsd.hidden = !on;
    }
    function preference(value) {
      try { var store = typeof localStorage !== "undefined" && localStorage, key = "ws.gallery.scenery.v1";
        return store && (value == null ? store.getItem(key) === "1" : store.setItem(key, String(+!!value)));
      } catch (_) { return false; }
    }
    function visible() {
      var style = host.style, off = style && (style.getPropertyValue ? style.getPropertyValue("--gal-off") : style["--gal-off"]);
      var board = gal || (host.closest && host.closest("#bgal"));
      return !!(!doc.hidden && !has(root(),"data-animation-paused") && has(host,"data-active") && !host.hidden && !has(host,"hidden") && !host.inert && !has(host,"inert") &&
        (!off || /^\s*(0|0px|0%)\s*$/.test(off)) && !(board && (board.inert || GA.some(a => has(board,a)))) && see);
    }
    function geometry() {
      var r = host.getBoundingClientRect ? host.getBoundingClientRect() : {left:0, top:0, width:host.clientWidth || 1, height:host.clientHeight || 1};
      var rect = {left:r.left, top:r.top, width:r.width, height:r.height};
      var l = Math.max(0,r.left), top = Math.max(0,r.top), right = Math.min(W.innerWidth || r.left+r.width, r.left+r.width), bottom = Math.min(W.innerHeight || r.top+r.height, r.top+r.height);
      if (!clips) {
        clips = [];
        for (var el = host.parentElement; el && W.getComputedStyle; el = el.parentElement) {
          var cs = W.getComputedStyle(el), x = /auto|scroll|hidden|clip/.test(cs.overflowX), y = /auto|scroll|hidden|clip/.test(cs.overflowY);
          if (x || y) clips.push({el:el, x:x, y:y});
        }
      }
      for (var i = 0; i < clips.length; i++) {
        var c = clips[i], x = c.x, y = c.y, b = c.el.getBoundingClientRect();
        if (x) { l = Math.max(l,b.left); right = Math.min(right,b.right); }
        if (y) { top = Math.max(top,b.top); bottom = Math.min(bottom,b.bottom); }
      }
      return {rect:rect, clip:{left:l, top:top, width:Math.max(0,right-l), height:Math.max(0,bottom-top)}};
    }
    function receive(s) {
      if (dead || !scheduler) return;
      function applyReceived() {
        if (dead) return;
        var portal = remote && s.portalOwner === slotId && on;
        if (portal) host.setAttribute("data-scenery-portal","1"); else host.removeAttribute("data-scenery-portal");
        ["seed","archetype"].forEach(function (k) { if (s[k] != null) host.setAttribute("data-scenery-"+k, s[k]); });
        if (on && (s.contextLost || s.yielded || !s.ready || !awake())) host.setAttribute("data-scenery-paused","");
        else host.removeAttribute("data-scenery-paused");
        if (s.state === "fallback") set(false, false);
      }
      if (scheduler.phase() === "write") applyReceived();
      else scheduler.writePhase(applyReceived, {owner:owner, key:"receive"});
    }
    var weather = win("WsGalLaunchWeather"), weatherBridge = weather && weather.attach({host:host, bar:bar, t:t});
    function ensureManager() {
      if (remote || manager) return;
      if (!o.loadScenery && has(root(),"data-frame") && W.parent && W.parent !== W && W.WsShellBridgeScenery) {
        remote = W.WsShellBridgeScenery.attach(slotId, receive, function (m) {
          if (m.action === "toggle") set(!on,true);
          else if (m.action === "reseed") remote.send("reseed");
          else if (m.action === "weather-hint") { var a = bar.querySelector(".gl-weather-hint"); if (a) a.click(); }
          else runAction(m);
          schedule();
        }, function () {lastSnapshot = ""; schedule();});
      } else {
        var factory = win("WsSceneryManager");
        if (!factory && typeof module !== "undefined" && module.exports) factory = require("./dashboard-scenery-manager.js");
        if (!localManager) localManager = factory.create({window:W, document:doc});
        manager = localManager;
      }
    }
    var weatherHandle = {applyWeatherState:function (payload) {
      if (remote) remote.send("weather", {weather:payload});
      else if (manager) manager.setWeatherState(payload,slotId,"");
    }};
    function apply(state, activate, chipAbove) {
      if (dead) return;
      if (on && !state.visible) host.setAttribute("data-scenery-paused",""); else host.removeAttribute("data-scenery-paused");
      if (chipAbove) host.setAttribute("data-chip-above",""); else host.removeAttribute("data-chip-above");
      lastState = state;
      var key = JSON.stringify(state);
      if (manager || remote) {
        if (activate || key !== lastSnapshot) {
          lastSnapshot = key; state.activate = activate === true;
          if (remote) remote.send("presentation", state);
          else manager.setPresentation(state, {host:host, notify:receive, fallback:function () {set(false,false);},
            options:{url:root().getAttribute("data-gallery-scenery-module") || "", loadScenery:o.loadScenery, t:t}});
        }
      }
      if (weatherBridge) weatherBridge.sync(on && state.visible, weatherHandle);
    }
    function measure() {
      if (dead || !awake()) return;
      var g = geometry(), dock = wrap.querySelector && wrap.querySelector(".gl-dock"), drop = wrap.querySelector && wrap.querySelector(".gl-drop");
      var web = wrap.querySelector && wrap.querySelector(".gl-form:not(.gl-files-form) .gl-in"), files = wrap.querySelector && wrap.querySelector(".gl-files-form .gl-in");
      var state = {slotId:slotId, rid:remote ? root().getAttribute("data-rid") || "" : "", on:on, visible: g.clip.width > 0 && g.clip.height > 0,
          rect:g.rect, clip:g.clip, theme:root().getAttribute("data-theme") || "dark",
          dragging:has(root(),"data-bdrag"), dropOver:!!(host.classList && host.classList.contains("drop")),
          chipAbove:has(host,"data-chip-above"), launch:has(host,"data-launch"), dockHtml:dock && dock.outerHTML || "",
          barHtml:bar.outerHTML || "", dropHtml:drop && drop.outerHTML || "", webValue:web && web.value || "", filesValue:files && files.value || ""};
      var above = has(host,"data-chip-above");
      if (chipDirty) {
        var w = hostWidth == null ? host.clientWidth : hostWidth, bw = barWidth == null ? bar.offsetWidth : barWidth;
        if (w && bw) above = w < 1200 || (w-Math.min(w-32,720))/2 < bw+28;
        chipDirty = false;
      }
      state.chipAbove = above;
      var activate = pendingActivate; pendingActivate = false;
      scheduler.writePhase(function () {apply(state, activate, above);}, {owner:owner, key:"presentation"});
    }
    // The activity lease is the one gate: active only while scenery is on and
    // visible() (document, host, board and on-screen). Its producers (scroll,
    // resize, transition, click and pointermove listeners, the geometry
    // MutationObserver and the ResizeObserver) attach only while it is active,
    // so hidden, off-screen or disabled scenery runs no recurring callbacks.
    function awake() { return !!(lease && lease.isActive()); }
    // Scroll is an intent-only adapter: it queues one coalesced read per frame.
    function schedule() {
      if (dead || !awake() || !scheduler) return;
      scheduler.readPhase(measure, {owner:owner, key:"geometry"});
    }
    function sleep() {
      scheduler.cancelOwner(owner);
      scheduler.writePhase(function () {
        apply(Object.assign({}, lastState, {slotId:slotId, rid:lastState ? lastState.rid : "", on:on, visible:false}), false, false);
      }, {owner:owner, key:"presentation"});
    }
    function sync(activate) {
      if (dead || !scheduler) return;
      pendingActivate = pendingActivate || activate === true;
      if (lease) lease.sync("scenery-sync");
      if (awake()) { schedule(); return; }
      sleep();
    }
    // Wake: clip ancestors, reparenting and the chip placement may have changed
    // while suspended, so rebind and remeasure once through the read phase.
    function wake() {
      if (dead) return;
      clips = null; chipDirty = true; bindGate(); bindMutationTargets(); schedule();
    }
    function suspend() {
      if (mo) mo.disconnect();
      if (lease) lease.setCount("observers", 0);
      if (!dead && scheduler) sleep();
    }
    function invalidate() { clips = null; chipDirty = true; bindGate(); bindMutationTargets(); sync(); }
    function activate() { sync(true); }
    function transition(e) {
      if (e.propertyName === "transform" && (e.target === host || e.target.contains && e.target.contains(host))) schedule();
    }
    // leave() stays synchronous and final: it advances pointerSeq so a move
    // still queued in either stage cannot republish coordinates after it.
    var pointerSeq = 0;
    function pointer(e) {
      if (!awake() || !scheduler || !host.getBoundingClientRect) return;
      var cx = e.clientX, cy = e.clientY, seq = pointerSeq;
      scheduler.readPhase(function () {
        if (seq !== pointerSeq) return;
        var r = host.getBoundingClientRect(), p = {nx:Math.max(-1,Math.min(1,(cx-r.left)/r.width*2-1)), ny:Math.max(-1,Math.min(1,1-(cy-r.top)/r.height*2))};
        scheduler.writePhase(function () {
          if (seq !== pointerSeq) return;
          if (remote) remote.send("pointer",p); else if (manager) manager.setPointer(p.nx,p.ny);
        }, {owner:owner, key:"pointer"});
      }, {owner:owner, key:"pointer"});
    }
    function leave() { pointerSeq++; if (remote) remote.send("pointer",{nx:null,ny:null}); else if (manager) manager.setPointer(null,null); }
    function observe(m, el, attrs, childList) { if (m && el) m.observe(el,{attributes:true, attributeFilter:attrs, childList:childList !== false}); }
    // Wake signal: the attributes visible() reads on the host, its board and
    // the root. They change on discrete pane, session and page switches, never
    // per frame, and re-evaluate the lease even while it is suspended.
    function bindGate() {
      if (!gate) return;
      gate.disconnect();
      gal = host.closest && host.closest("#bgal");
      observe(gate,host,["data-active","hidden","inert","style","class"]);
      observe(gate,gal,GA.concat(["style","class","data-layout"]));
      observe(gate,root(),["data-animation-paused"],false);
    }
    // Geometry producer: bound only while the lease is active.
    function bindMutationTargets() {
      if (!mo) return;
      mo.disconnect();
      if (!awake()) return;
      for (var ancestor = host.parentElement; ancestor; ancestor = ancestor.parentElement) {
        if (ancestor !== gal) observe(mo,ancestor,["style","class","hidden","inert","data-layout"]);
      }
      observe(mo,root(),["style","class","hidden","inert","data-layout","data-bdrag","data-theme","data-rid"]);
      // Rebind after mount/reparent changes so the new clipping ancestors also
      // invalidate the cache; steady scroll never traverses this chain.
      mo.observe(wrap,{subtree:true,childList:true,attributes:true,characterData:true,
        attributeFilter:["hidden","disabled","data-busy","aria-expanded","aria-checked","data-target","data-launch","data-session-only","title"]});
      lease.setCount("observers", 1);
    }
    function watch(value) {
      if (watching === value) return; watching = value;
      var method = value ? "addEventListener" : "removeEventListener";
      function event(el,name,fn,capture) { if (el && el[method]) el[method](name,fn,capture); }
      // Wake signals stay attached while scenery is on, also while the lease is
      // suspended: visibility and teardown events, pointer intent and the final
      // pointer/drag edges fire only on discrete events, never per frame or per
      // scroll. With the gate observer and the IntersectionObserver below they
      // re-evaluate the lease when the launcher can become visible again.
      event(doc,"ws-page-visibility",sync); event(doc,"visibilitychange",sync); event(W,"pagehide",onEnd);
      event(host,"pointerdown",activate); event(host,"focusin",activate);
      event(host,"pointerleave",leave); event(W,"blur",leave);
      event(host,"dragover",dragOver); event(host,"dragleave",dragLeave); event(host,"drop",dragLeave);
      if (!value) {
        if (lease) lease.dispose("scenery-off");
        if (mo) mo.disconnect(); if (gate) gate.disconnect(); if (io) io.disconnect(); if (ro) ro.disconnect();
        lease = mo = gate = io = ro = gal = null; return;
      }
      lease = W.wsActivityLease.register({owner:"gal-launch", surface:"scenery:"+slotId, deferSync:true,
        releaseCondition:"scenery off | document hidden | launcher inactive, hidden or inert | board away or held | off-screen | dropped",
        isActive:function () { return !dead && on && visible() && host.isConnected !== false; },
        onActive:wake, onSuspend:suspend});
      lease.addListener(W,"resize",invalidate); lease.addListener(doc,"scroll",schedule,true);
      // A page transform changes its viewport position without resizing it.
      // Publish final geometry once the destination transition settles.
      lease.addListener(doc,"transitionend",transition,true); lease.addListener(doc,"transitioncancel",transition,true);
      lease.addListener(host,"click",schedule); lease.addListener(host,"pointermove",pointer);
      if (W.MutationObserver) {
        gate = new W.MutationObserver(invalidate); mo = new W.MutationObserver(invalidate);
        bindGate();
      }
      if (W.ResizeObserver) {
        ro = new W.ResizeObserver(function (entries) {
          var changed = !entries || !entries.length;
          entries && entries.forEach(function (entry) {
            var box = entry.borderBoxSize, size = box && (box[0] || box), width = size ? size.inlineSize : null;
            if (entry.target === host && width !== hostWidth) { hostWidth = width; changed = true; }
            if (entry.target === bar && width !== barWidth) { barWidth = width; changed = true; }
          });
          // Reattaching on wake reports each target once; unchanged sizes add no second measure.
          if (changed) invalidate();
        });
        lease.observe(ro,host); lease.observe(ro,bar);
      }
      if (W.IntersectionObserver) { see = false; io = new W.IntersectionObserver(function (es) {
        var e = es.find(x => x.target === host); if (e) see = !!e.isIntersecting; sync();
      }); io.observe(host); }
    }
    var nativeDrag = false;
    function dragOver() { if (!nativeDrag) {nativeDrag = true; if (remote) remote.send("drag", {dragging:true});} }
    function dragLeave() { if (nativeDrag) {nativeDrag = false; if (remote) remote.send("drag", {dragging:false});} }
    function set(value, save) {
      if (dead) return;
      on = !!value; if (save) preference(on); ui();
      if (on) {host.setAttribute("data-scenery",""); ensureManager(); watch(true); clips = null; chipDirty = true;}
      else {host.removeAttribute("data-scenery"); host.removeAttribute("data-scenery-portal"); host.removeAttribute("data-scenery-paused"); host.removeAttribute("data-chip-above");}
      sync(save && on);
      if (!on) watch(false);
    }
    ui(); tog.addEventListener("click",function () {set(!on,true);});
    rsd.addEventListener("click",function () {if (remote) remote.send("reseed"); else if (manager) manager.reseed();});
    return {init:function () {if (preference(null)) set(true,false);}, sync:sync,
      drop:function () {
        if (dead) return; dead = true; watch(false);
        if (scheduler) scheduler.cancelOwner(owner); clips = null;
        if (remote) remote.drop();
        if (manager) manager.unregister("",slotId);
        localUsers--; if (!localUsers && localManager) {localManager.dispose(); localManager = null;}
        if (weatherBridge) weatherBridge.dispose();
        ["data-scenery","data-scenery-paused","data-scenery-portal","data-chip-above"].forEach(a => host.removeAttribute(a));
      }};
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
      defaultRoot: typeof o.defaultRoot === "string" ? o.defaultRoot : "",
      browseReady: o.globalBrowseReady !== false
    };

    host.textContent = "";
    var wrap = mk("div", "gl-wrap");
    wrap.setAttribute("data-target", state.target);
    var drop = mk("div", "gl-drop");
    drop.appendChild(mk("span", "", t("js.pins.drop"))); wrap.appendChild(drop);
    var dock = mk("div", "gl-dock"), lip = mk("div", "gl-lip");
    var scopeNote = mk("span", "gl-scope-note");
    wrap.appendChild(dock);

    var targetWrap = null, sessionBtn = null, globalBtn = null;
    if (globalUI) {
      targetWrap = mk("div", "gl-target");
      targetWrap.setAttribute("role", "radiogroup");
      targetWrap.setAttribute("aria-label", t("js.pins.launch.target"));
      sessionBtn = mkBtn("gl-target-btn", t("js.pins.launch.target.session"), { role: "radio", "data-target": "session" });
      globalBtn = mkBtn("gl-target-btn", t("js.pins.launch.target.global"), { role: "radio", "data-target": "global" });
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

    dock.appendChild(group);
    var sc = isPlus ? attachSc(host, wrap, t, o, destroy, sceneryAction) : null;
    dock.appendChild(form);
    if (globalUI) dock.appendChild(filesForm);
    dock.appendChild(formErr);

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
        var b = mkBtn("gl-card", null, { "data-tool": tool.id, "data-launch": tool.id });
        var ic = mk("span", "gl-ic"); ic.setAttribute("aria-hidden", "true"); ic.innerHTML = o.icon(tool.icon || "file-text");
        var plus = mk("span", "gl-plusb", "+"); plus.setAttribute("aria-hidden", "true"); ic.appendChild(plus);
        b.appendChild(ic);
        b.appendChild(mk("span", "gl-t", tool.label || (tool.title ? t(tool.title) : tool.id)));
        var sub = mk("span", "gl-d"), off = mk("span", "gl-off", tool.descText || (tool.desc ? t(tool.desc) : ""));
        sub.appendChild(off); sub.appendChild(mk("span", "gl-on")); b.appendChild(sub);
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

    function sceneryAction(m) {
      var files = m.form === "files", inp = files ? filesInput : input;
      if (m.action === "target") setTarget(m.target);
      else if (m.action === "launch" || m.action === "form-open") {
        var entry = els.find(function (x) {return x.tool.id === m.tool;});
        if (entry && !entry.el.hidden && !entry.el.disabled) entry.el.click();
      } else if (m.action === "form-input") inp.value = m.value || "";
      else if (m.action === "form-submit") {
        if (typeof m.value === "string") inp.value = m.value;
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

  var api = { attach: attach, register: register, unregister: unregister, tools: tools, TOOLS: TOOLS };
  if (typeof module !== "undefined" && module.exports) module.exports = api;
  if (W) W.WsGalLaunch = api;
})();
