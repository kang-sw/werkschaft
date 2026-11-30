// Quick-launch cards on the empty pinned page (.gal-plus, window.WsGalLaunch).
// Each card runs the canonical creation flow of its kind (WsTerm.create,
// WsFiles.open, WsWeb.open: the very calls behind the toolbar buttons) and
// pins the card that results, so no creation logic lives here. A card shows
// only while its kind reports ready(); the drop hint stays whatever is ready,
// and dropping a card or panel on the page is untouched (the page is still
// hit-tested by its rect, never by these children).
(function () {
  var doc = typeof document !== "undefined" ? document : null;

  function win(name) { return typeof window !== "undefined" ? window[name] : null; }
  function mk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }

  // TOOLS lists the kinds in display order. ready tells whether the page has
  // mounted the kind (a worktree or session context it needs included); run
  // gets ctx {done(err, card), form()} and starts the canonical flow.
  var TOOLS = [
    {
      // WsTerm hands its create's callback no card, but opens the new one
      // (WsCards.open) in the very run that calls back: the card opened in
      // that run is the one. A card another path opened since the click (a
      // reconcile of restored terminals) is never taken for it; when the
      // create reused such a card, the newest opened since the click is it.
      id: "term", icon: "square-terminal", title: "js.pins.launch.term", desc: "js.pins.launch.term.desc",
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
      id: "files", icon: "folder-open", title: "js.pins.launch.files", desc: "js.pins.launch.files.desc",
      ready: function () { var F = win("WsFiles"); return !!(F && F.open && F.ready && F.ready()); },
      run: function (ctx) { var F = win("WsFiles"); ctx.done(null, F.open(F.defaultLocation())); }
    },
    {
      id: "web", icon: "globe", title: "js.pins.launch.web", desc: "js.pins.launch.web.desc",
      ready: function () { var W = win("WsWeb"); return !!(W && W.open && W.target && W.ready && W.ready()); },
      run: function (ctx) { ctx.form(); }
    }
  ];

  // attach fills host (the empty page) with the drop hint and the cards.
  // o: t (translate), icon (name -> svg markup), pin(card), toast(text), and
  // tools (the list above; tests pass their own). It returns {refresh,
  // cards}: refresh re-reads every kind's ready() and hides the cards of
  // unavailable kinds; the page calls it where a kind's mount can have
  // changed the answer (gallery paint, after the toolbar mounts).
  function attach(o) {
    var epoch = 0;
    var host = o.host, tools = o.tools || TOOLS, t = o.t;
    host.textContent = "";
    var wrap = mk("div", "gl-wrap");
    var drop = mk("div", "gl-drop", t("js.pins.drop"));
    var group = mk("div", "gl-cards");
    group.setAttribute("role", "group");
    group.setAttribute("aria-label", t("js.pins.launch.label"));
    var hint = mk("div", "gl-hint", t("js.pins.launch.hint"));
    var form = mk("div", "gl-form"), input = mk("input", "gl-in"), go = mk("button", "gl-go", t("js.web.pop.open"));
    var webBtn = null;
    form.id = "gal-launch-form";
    form.hidden = true;
    input.type = "text";
    input.spellcheck = false;
    input.setAttribute("autocomplete", "off");
    input.placeholder = t("js.web.pop.placeholder");
    input.setAttribute("aria-label", t("js.web.pop.placeholder"));
    go.type = "button";
    form.appendChild(input);
    form.appendChild(go);
    wrap.appendChild(drop);
    wrap.appendChild(group);
    wrap.appendChild(form);
    wrap.appendChild(hint);
    host.appendChild(wrap);

    // setForm shows or hides the web card's inline form and tells its button.
    function setForm(open) {
      form.hidden = !open;
      if (webBtn) webBtn.setAttribute("aria-expanded", open ? "true" : "false");
    }
    function fail(text) { if (o.toast) o.toast(text); }
    // finish ends a launch: the card pins, or a toast says why nothing did.
    function finish(err, card, btn) {
      if (btn) { btn.disabled = false; btn.removeAttribute("data-busy"); }
      if (err) { fail(err); return; }
      if (!card) { fail(t("js.pins.launch.failed")); return; }
      if (o.pin) o.pin(card);
    }
    var els = tools.map(function (tool) {
      var b = mk("button", "gl-card");
      b.type = "button";
      b.setAttribute("data-launch", tool.id);
      var ic = mk("span", "gl-ic");
      ic.setAttribute("aria-hidden", "true");
      ic.innerHTML = o.icon(tool.icon);
      b.appendChild(ic);
      b.appendChild(mk("span", "gl-t", t(tool.title)));
      b.appendChild(mk("span", "gl-d", t(tool.desc)));
      b.hidden = true;
      if (tool.id === "web") {
        webBtn = b;
        b.setAttribute("aria-controls", form.id);
        b.setAttribute("aria-expanded", "false");
      }
      b.addEventListener("click", function () {
        if (b.disabled || !tool.ready()) return;
        if (tool.id !== "web") setForm(false);
        b.disabled = true;
        b.setAttribute("data-busy", "");
        var current = epoch, settled = false;
        try {
          tool.run({
            done: function (err, card) { if (settled || current !== epoch) return; settled = true; finish(err, card, b); },
            form: function () {
              if (current !== epoch) return;
              settled = true;
              b.disabled = false;
              b.removeAttribute("data-busy");
              setForm(form.hidden);
              if (!form.hidden) input.focus();
            }
          });
        } catch (e) {
          // a flow that threw never leaves the card disabled
          if (!settled) { settled = true; finish(t("js.pins.launch.failed"), null, b); }
        }
      });
      group.appendChild(b);
      return { tool: tool, el: b };
    });

    function submit() {
      var W = win("WsWeb"), target = W && W.target ? W.target(input.value) : null;
      if (!target) { input.focus(); return; }
      var card = W.open(target);
      if (!card) { fail(t("js.pins.launch.failed")); input.focus(); return; }
      input.value = "";
      setForm(false);
      if (o.pin) o.pin(card);
    }
    go.addEventListener("click", submit);
    input.addEventListener("keydown", function (e) {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") { e.preventDefault(); submit(); }
      else if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setForm(false);
        if (webBtn && !webBtn.hidden) webBtn.focus();
      }
    });

    function refresh() {
      var any = false, web = false;
      els.forEach(function (x) {
        var ok = !!x.tool.ready();
        if (x.el.hidden === ok) x.el.hidden = !ok;
        if (ok) any = true;
        if (ok && x.tool.id === "web") web = true;
      });
      if (group.hidden === any) group.hidden = !any;
      if (!web && !form.hidden) setForm(false);
      if (any) host.setAttribute("data-launch", ""); else host.removeAttribute("data-launch");
    }
    group.hidden = true;
    refresh();
    return { reset: function () {
      epoch++; input.value = ""; setForm(false);
      els.forEach(function (x) { x.el.disabled = false; x.el.removeAttribute("data-busy"); });
    }, refresh: refresh, cards: els.map(function (x) { return x.el; }), form: form, input: input };
  }

  var api = { attach: attach, TOOLS: TOOLS };
  if (typeof module !== "undefined" && module.exports) module.exports = api;
  if (typeof window !== "undefined") window.WsGalLaunch = api;
})();
