(function () {
  var doc = typeof document !== "undefined" ? document : null;
  var registered = [], instances = [];
  var W = typeof window !== "undefined" ? window : null, win = n => W && W[n];
  var helpers = (W && W.__WsGalLaunchHelpers) || (typeof module !== "undefined" && module.exports ? require("./gal-launch-helpers.js") : null);
  var mk = function (tag, cls, text, attrs) { return helpers.mk(doc, tag, cls, text, attrs); };
  var mkBtn = function (cls, text, attrs) { return helpers.mkBtn(doc, cls, text, attrs); };
  var localManager = null, localUsers = 0, slotSequence = 0, groundChoice = null, placeChoice = null;
  // One choice shared by every launcher in this document; read again when scenery turns on or another document stores one.
  function currentGround() { return groundChoice || (groundChoice = helpers.groundPreference(null)); }
  function currentPlace(wx) { return placeChoice || (placeChoice = {city:wx.placePreference("city"), weather:wx.placePreference("weather"), season:wx.placePreference("season")}); }
  var GA = ["inert", "hidden", "data-away", "data-session-hold"];
  function attachSc(host, wrap, t, o, onEnd, runAction) {
    var on = false, dead = false, mo, gate, io, ro, gal, lease = null, watching = false, see = true, clips = null, hostWidth = null, barWidth = null, chipDirty = true, pendingActivate = false, resend = false, lastSnapshot = "", lastState = null;
    var manager, remote, C = "gl-scenery-", slotId = host.id || (o.idPrefix === "conv-launch" ? "conv-plus" : o.idPrefix || "board-gallery");
    // Callers may attach more than one anonymous launcher in a standalone document.
    if (!host.id && !o.idPrefix && localUsers) slotId += "-" + (++slotSequence);
    localUsers++;
    var scheduler = W && W.wsLayoutScheduler, owner = {name:"gal-launch", slot:slotId};
    var bar = mk("div", C+"bar"), tog = mkBtn(C+"pill "+C+"toggle"), rsd = mkBtn(C+"pill "+C+"reseed", t("js.pins.launch.scenery.reseed"));
    rsd.hidden = true; rsd.title = rsd.textContent; bar.appendChild(tog); bar.appendChild(rsd); wrap.appendChild(bar);
    var ground = helpers.groundPicker(doc, t, slotId, pickGround); bar.insertBefore(ground.el, tog); ground.setValue(currentGround());
    function pickGround(g) {
      if (dead || helpers.SCENERY_GROUNDS.indexOf(g) < 0) return;
      groundChoice = g; helpers.groundPreference(g); ground.setValue(g); ground.setOpen(false); schedule();
    }
    var root = () => doc.documentElement, has = (e,a) => !!(e && e.hasAttribute && e.hasAttribute(a));
    function ui() {
      tog.setAttribute("aria-pressed", String(on)); tog.textContent = t(on ? "js.pins.launch.scenery.off" : "js.pins.launch.scenery.on"); if (tog.title !== tog.textContent) tog.title = tog.textContent; rsd.hidden = !on;
      ground.el.hidden = !on; if (!on) ground.setOpen(false);
      if (place) { place.el.hidden = !on; if (!on) place.setOpen(false); }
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
    var yielded = false;
    function syncWeather() {
      if (weatherBridge) weatherBridge.sync(on && !yielded && awake() && !!lastState && lastState.visible, weatherHandle);
    }
    function receive(s) {
      if (dead || !scheduler) return;
      // Stop the feed immediately, even if the queued write is later cancelled.
      if (yielded !== s.yielded) { yielded = s.yielded; syncWeather(); }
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
    var weather = win("WsGalLaunchWeather"), weatherBridge = weather && weather.attach({host:host, bar:bar, t:t, place:function () { return currentPlace(weather); }});
    // City badge above the dock's left edge; one menu holds the city, weather and season sections.
    var place = weatherBridge ? placePicker() : null;
    function placeLabel() {
      var c = currentPlace(weather);
      var names = weather.LABELS;
      return t(names.city[c.city]) + (c.weather === "auto" ? "" : " · " + t(names.weather[c.weather])) + (c.season === "auto" ? "" : " · " + t(names.season[c.season]));
    }
    function placePicker() {
      var c = currentPlace(weather), dock = wrap.querySelector && wrap.querySelector(".gl-dock"), box = dock || bar;
      var p = helpers.groundPicker(doc, t, slotId, pickPlace, {name:"city", label:t("js.pins.launch.scenery.city.pick"), wrap:C+"city", trig:C+"place", menu:C+"citymenu", sections:[
        {name:"city", title:t("js.pins.launch.scenery.city.heading"), ids:weather.CITY_IDS, text:id => t(weather.LABELS.city[id])},
        {name:"weather", title:t("js.pins.launch.scenery.weather.heading"), ids:weather.PRESET_IDS, text:id => t(weather.LABELS.weather[id])},
        {name:"season", title:t("js.pins.launch.scenery.season.heading"), ids:weather.SEASON_IDS, text:id => t(weather.LABELS.season[id])}]});
      box.insertBefore(p.el, box.firstChild); showPlace(p, c);
      return p;
    }
    function showPlace(p, c) { ["city","weather","season"].forEach(function (k) { p.setValue(c[k], k); }); p.setLabel(placeLabel()); }
    // The shell shares one renderer between session frames, so a frame that kept an older ground
    // would rebuild the scene on every session switch. Unreadable storage keeps the choice in memory.
    function reread() {
      try { if (typeof localStorage === "undefined" || !localStorage) return; } catch (_) { return; }
      groundChoice = placeChoice = null; ground.setValue(currentGround());
      if (place) { showPlace(place, currentPlace(weather)); weatherBridge.refresh(); }
    }
    function stored(e) { if (!dead && (e.key == null || /^ws\.gallery\.scenery(Ground|City|Weather|Season)\./.test(e.key))) { reread(); schedule(); } }
    function pickPlace(v, kind) {
      if (dead || !place || ["city","weather","season"].indexOf(kind) < 0 || weather.placeIds(kind).indexOf(v) < 0) return;
      currentPlace(weather)[kind] = weather.placePreference(kind, v); place.setValue(v, kind); place.setLabel(placeLabel()); place.setOpen(false);
      weatherBridge.refresh(); schedule();
    }
    function ensureManager() {
      if (remote || manager) return;
      if (!o.loadScenery && has(root(),"data-frame") && W.parent && W.parent !== W && W.WsShellBridgeScenery) {
        remote = W.WsShellBridgeScenery.attach(slotId, receive, function (m) {
          if (m.action === "toggle") set(!on,true);
          else if (m.action === "reseed") remote.send("reseed");
          else if (m.action === "weather-hint") { var a = bar.querySelector(".gl-weather-hint"); if (a) a.click(); }
          else if (m.action === "ground-menu") {
            var pk = m.menu === "city" && place ? place : ground, other = pk === ground ? place : ground;
            if (m.open === false && m.menu == null) { ground.setOpen(false); if (place) place.setOpen(false); }
            else { var want = m.open == null ? !pk.isOpen() : !!m.open; if (other && want) other.setOpen(false); pk.setOpen(want); } // close first: the opened menu keeps the focus mark
          } else if (m.action === "ground") { if (m.menu === "city" || m.menu === "weather" || m.menu === "season") pickPlace(m.ground, m.menu); else pickGround(m.ground); }
          else runAction(m);
          schedule();
        }, function () {lastSnapshot = ""; resend = true; schedule();});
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
      lastState = state; ground.setValue(state.groundId);
      var key = JSON.stringify(state);
      if (manager || remote) {
        if (activate || key !== lastSnapshot) {
          lastSnapshot = key; state.activate = activate === true;
          if (remote) remote.send("presentation", state);
          else manager.setPresentation(state, {host:host, notify:receive, fallback:function () {set(false,false);},
            options:{url:root().getAttribute("data-gallery-scenery-module") || "", loadScenery:o.loadScenery, t:t, groundId:state.groundId}});
        }
      }
      syncWeather();
      // Restore live weather after the shell asks for a new presentation.
      if (resend) { resend = false; if (weatherBridge) weatherBridge.refresh(); }
    }
    function measure() {
      if (dead || !awake()) return;
      var g = geometry(), dock = wrap.querySelector && wrap.querySelector(".gl-dock"), drop = wrap.querySelector && wrap.querySelector(".gl-drop");
      var web = wrap.querySelector && wrap.querySelector(".gl-form:not(.gl-files-form) .gl-in"), files = wrap.querySelector && wrap.querySelector(".gl-files-form .gl-in");
      var state = {slotId:slotId, rid:remote ? root().getAttribute("data-rid") || "" : "", on:on, visible: g.clip.width > 0 && g.clip.height > 0,
          rect:g.rect, clip:g.clip, theme:root().getAttribute("data-theme") || "dark",
          dragging:has(root(),"data-bdrag"), dropOver:!!(host.classList && host.classList.contains("drop")),
          chipAbove:has(host,"data-chip-above"), launch:has(host,"data-launch"), dockHtml:dock && dock.outerHTML || "",
          barHtml:bar.outerHTML || "", dropHtml:drop && drop.outerHTML || "", webValue:web && web.value || "", filesValue:files && files.value || "", groundId:currentGround()};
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
        apply(Object.assign({}, lastState, {slotId:slotId, rid:lastState ? lastState.rid : "", on:on, visible:false, groundId:currentGround()}), false, false);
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
      event(doc,"ws-page-visibility",sync); event(doc,"visibilitychange",sync); event(W,"pagehide",onEnd); event(W,"storage",stored);
      if (value) reread();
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
        ground.dispose(); if (place) place.dispose();
        ["data-scenery","data-scenery-paused","data-scenery-portal","data-chip-above"].forEach(a => host.removeAttribute(a));
      }};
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
    return helpers.attachLauncher({
      doc: doc, W: W, win: win, attachSc: attachSc,
      BUILTIN_TOOLS: BUILTIN_TOOLS, snapshotTools: snapshotTools,
      isGlobalEnabled: isGlobalEnabled, instances: instances
    }, o);
  }

  var api = { attach: attach, register: register, unregister: unregister, tools: tools, TOOLS: TOOLS };
  if (typeof module !== "undefined" && module.exports) module.exports = api;
  if (W) W.WsGalLaunch = api;
})();
