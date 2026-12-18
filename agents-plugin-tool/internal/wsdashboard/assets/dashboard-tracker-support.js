  // --- tracker: the store support chat (a drawer tab) ------------------------
  // When the daemon serves the support conversations (the store list's
  // support flag), every store's drawer gets a Chat tab over the store's one
  // ongoing runner conversation (/support/stores/<store>). The slot owns
  // a live chat across redraws and transfers. Final removal keeps the draft
  // and scroll position and releases the editor and log. The log is
  // the conversation's own session regions over its event stream (entries
  // merged by key, convlive replaced), open only while the chat shows. A
  // card line (the agent called tracker.show) becomes the item's mini card
  // from the store's view, which opens the item window as any card
  // reference does. A ui line (the agent called tracker.ui) moves the
  // store's view once, when it arrives live (supActUI). The chip opens the
  // shared selector: the harness (a switch starts a new conversation,
  // after a warning), the model (fuzzy searched), and the stepped effort; the runner lists the choices and remembers the
  // last one as the next default.
  var supChats = {}, supChoices = null, supChoicesBusy = false, supH = null, supStore = null, supView = null;
  var supChoicesGen = 0, supTrackerChoicesGen = 0;
  function supAccountChanged() {
    supChoicesGen++;
    supChoicesBusy = false;
    if (supChoices) supChoices.wsStale = true;
    var openChat = null;
    Object.keys(supChats).forEach(function (id) {
      if (supChats[id] && supChats[id].pop) openChat = supChats[id];
    });
    if (openChat) {
      trackerHarnessAdapter(openChat).load(function () { supDraw(openChat); });
    }
  }
  function supHarness(name) {
    var hs = (supChoices && supChoices.harnesses) || [];
    for (var i = 0; i < hs.length; i++) if (hs[i].harness === name) return hs[i];
    return null;
  }
  // Tracker support runs only the restricted support profile. Current daemons
  // mark support-profile harnesses with a non-empty profile; older responses
  // that omit the field stay selectable.
  function supSupportProfile(h) {
    if (!h) return false;
    if (typeof h.support === "boolean") return h.support;
    if (typeof h.restricted === "boolean") return h.restricted;
    if (h.profile === undefined || h.profile === null) return true;
    return !!String(h.profile).trim();
  }
  function supChoiceDisabled(name) {
    if (typeof wsDisabledHarness === "function") return wsDisabledHarness(name);
    var key = String(name == null ? "" : name).trim().toLowerCase();
    if (key === "pi") key = "werk";
    var list = supChoices && Array.isArray(supChoices.disabled_harnesses) ? supChoices.disabled_harnesses : [];
    return list.some(function (item) { return String(item == null ? "" : item).trim().toLowerCase() === key; });
  }
  function supTargetEligible(h) {
    return !!h && !!h.harness && supSupportProfile(h) && !supChoiceDisabled(h.harness);
  }
  // The shared hero owns staging; Tracker keeps its select wire contract.
  function trackerHarnessAdapter(c) {
    function gates() { return { canControl: c.loaded, isChild: false, inFlight: !!c.selecting, turnBusy: false }; }
    function allowed() { return c.loaded && !c.selecting; }
    // /select cannot change provider. Resolve both IDs and effort levels
    // within the current conversation's route, or the target's default.
    function models(key, provider) {
      var h = supHarness(key);
      if (!supTargetEligible(h) || h.available === false) return [];
      return Array.isArray(h.model_providers) ? leadModelEntries(key, provider, false) : h.models || [];
    }
    return {
      selection: function () { return supCur(c); },
      gates: gates,
      targets: function () {
        return ((supChoices && supChoices.harnesses) || []).filter(supTargetEligible).map(function (h) {
          return { harness: h.harness, available: h.available !== false,
            tooltip: h.available === false ? wsT("js.sup.unavail", h.harness, h.error || "") : "" };
        });
      },
      models: models,
      efforts: function (key, model, provider) {
        var h = supHarness(key), levels = (supTargetEligible(h) && h.available !== false && h.efforts) || [];
        var m = models(key, provider).find(function (m) { return m.id === model; });
        if (!levels.length || (m && m.thinking === false)) return [];
        return m && Array.isArray(m.efforts) ? m.efforts.map(String) : levels;
      },
      pickTarget: function () { return c.conv ? "stage" : "commit"; },
      apply: function (body) {
        if (!allowed()) return;
        var target = body && body.harness ? body.harness : supCur(c).harness;
        if (supChoiceDisabled(target)) return;
        supSelect(c, body);
      },
      commit: function (target, model, effort, done) {
        var h = supHarness(target);
        if (!allowed() || !supTargetEligible(h) || h.available === false || supChoiceDisabled(target) || target === supCur(c).harness) return;
        var body = { harness: target };
        if (c.conv && model) body.model = model;
        if (c.conv && effort) body.effort = effort;
        supSelect(c, body, done);
      },
      load: function (refresh) {
        if (supChoicesBusy) return;
        supChoicesBusy = true;
        var accountGen = supChoicesGen, requestGen = ++supTrackerChoicesGen;
        var policyGen = typeof wsHarnessPolicyGen === "function" ? wsHarnessPolicyGen() : undefined;
        tkFetch("/support/choices", undefined, function (status, v) {
          if (accountGen !== supChoicesGen || requestGen !== supTrackerChoicesGen) return;
          supChoicesBusy = false;
          if (policyGen !== undefined && typeof wsHarnessPolicyGen === "function" && policyGen !== wsHarnessPolicyGen()) return;
          if (status === 200 && v && Array.isArray(v.harnesses)) {
            if (typeof wsAdoptChoicesDisabled === "function") wsAdoptChoicesDisabled(v, policyGen);
            supChoices = v;
          } else if (!supChoices) supChoices = { harnesses: [], error: tkErrText(status, v) };
          if (!c.pop) return;
          if (supChoices.error) { c.err = supChoices.error; supDraw(c); }
          refresh();
          harnessPopoverDraw();
        });
      },
      strings: { title: wsT("js.hswitch.title"), confirm: wsT("js.sup.switch.ok"),
        cue: wsT("js.sup.next"), warning: function (h) { return wsT("js.sup.switch.warn", h); } },
      onResize: harnessPopoverPlace
    };
  }
  function supPicker(c, trigger) {
    harnessPopoverOpen(trigger, trackerHarnessAdapter(c), function () {
      c.pop = false;
      c.cc.setPickerOpen(false);
    });
    c.pop = !!(harnessPopover && !harnessPopover.el.hidden && harnessPopover.trigger === trigger);
    c.cc.setPickerOpen(c.pop);
  }
  function supPickerClose(c, focus) { if (c.pop) harnessPopoverClose(focus); }
  function supUrl(id, op) { return "/support/stores/" + encodeURIComponent(id) + (op ? "/" + op : ""); }
  function supEsc(s) { return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]; }); }
  function supIcon(href) { return '<svg class="i"><use href="' + href + '"/></svg>'; }
  function supExt() {
    return {
      tabs: [{ key: "chat", icon: "#tki-chat", title: wsT("js.sup.title"), tip: wsT("js.sup.tip"), after: "notify", make: function (id, view, h) {
        return h.card(wsT("js.sup.title"), "", '<div class="supslot" data-tk-owned-subtree' + h.attr("store", id) + "></div>",
          h.btn("sup-new", supIcon("#tki-plus") + wsT("js.sup.new"), { store: id }, "supnew"), "tk-chat", "", "chat");
      } }],
      rendered: supRendered,
      releaseTabs: supReleaseTabs,
      action: function (k, el) {
        if (k !== "sup-new" || !el) return false;
        supNew(el.getAttribute("data-store"));
        return true;
      }
    };
  }
  // supChat returns store id's chat, building its root on first use.
  function supChat(id) {
    var c = supChats[id];
    if (c && c.root) return c;
    if (!c) c = supChats[id] = { id: id, conv: null, sel: null, loaded: false, loading: false, st: null, stFor: null, retry: null,
      stick: true, top: 0, focus: null, sending: false, pop: false, selecting: false, err: "" };
    var r = c.root = doc.createElement("div");
    r.className = "supchat";
    r.innerHTML = '<div class="suplog"><p class="supempty"></p><div class="conv centries"></div><div class="suplive"></div></div>' +
      '<p class="superr" hidden></p>';
    // the composer is the shared compact card (WsCompactComposer): the badge
    // rail and toolbar; its harness and model buttons open the shared body portal
    var cc = c.cc = window.WsCompactComposer.create(doc, {
      rootClass: "supcomp", label: wsT("js.sup.title"), sendLabel: wsT("js.sup.send"),
      toolbar: { mic: true, harness: true, model: true, effort: true, ctx: false, stop: false, agents: false },
      onSend: function () { supSend(c); c.ta.focus(); },
      onPick: function (kind) { supPicker(c, kind === "harness" ? c.cc.harnessBtn : c.cc.modelBtn); },
      onMic: function () { if (c.input && c.input.voice) c.input.voice.toggle(); }
    });
    r.appendChild(cc.el);
    c.log = r.querySelector(".suplog"); c.box = r.querySelector(".centries"); c.live = r.querySelector(".suplive");
    c.ta = cc.ta; c.chip = cc.modelBtn; c.sbadge = cc.subBtn;
    c.log.addEventListener("scroll", function () {
      window.wsReadPhase(function () {
        if (c.root !== r || !supShown(r.parentNode)) return;
        c.top = c.log.scrollTop;
        c.stick = c.top + c.log.clientHeight >= c.log.scrollHeight - 24;
      }, { owner: "tracker", key: "support-scroll" });
    });
    // The redraw detaches the root, which may or may not fire focusout; the
    // focus counts as lost only when, after the event, it sits elsewhere
    // with the root on the page.
    r.addEventListener("focusin", function (e) { c.focus = e.target; });
    r.addEventListener("focusout", function (e) {
      if (e.relatedTarget && !r.contains(e.relatedTarget)) { c.focus = null; return; }
      setTimeout(function () { if (c.root === r && r.isConnected && !r.contains(doc.activeElement)) c.focus = null; }, 0);
    });
    if (window.WsInput) {
      c.input = window.WsInput.attach(c.ta, {
        keymap: function () { return inputMode === "mod" ? "mod-send" : "enter-send"; },
        voice: true,
        features: {
          markdown: true,
          capsules: true,
          mentions: true,
          topics: true,
          slash: true,
          imagePaste: false,
          longPaste: false,
          listContinuation: true,
          bangMode: false,
          autoGrow: true
        },
        providers: {
          files: typeof fileCandidates === "function" && rid ? fileCandidates : null,
          topics: typeof capsuleTopics === "function" ? capsuleTopics : null,
          commands: typeof commandCandidates === "function" && rid ? commandCandidates : null
        },
        preformattedCommands: true,
        renderCommand: typeof commandRow === "function" ? commandRow : undefined,
        slashMax: 500,
        mentionLabel: wsT("js.mention.label"),
        slashLabel: wsT("js.cmd.label"),
        onSubmit: function () { supSend(c); },
        // voice may bind after mount (script order): reveal the mic then
        onVoiceReady: function (voice) {
          cc.setMicAvailable(true);
          if (voice && voice.onLive) voice.onLive(function (on) { cc.setMicLive(on); });
        },
        onCancel: function () { if (c.pop) supPickerClose(c, true); else c.ta.blur(); }
      });
    } else {
      c.ta.addEventListener("input", function () { supGrow(c); });
      c.ta.addEventListener("keydown", function (e) {
        if (e.isComposing || e.keyCode === 229) return;
        // Escape leaves the box (the next one, outside it, collapses the drawer)
        if (e.key === "Escape") { e.preventDefault(); if (c.pop) supPickerClose(c, true); else c.ta.blur(); return; }
        if (e.key !== "Enter") return;
        var mod = e.ctrlKey || e.metaKey;
        if (inputMode === "enter" ? !e.shiftKey && !e.altKey : mod) { e.preventDefault(); supSend(c); }
      });
    }
    // the mic follows the field's voice (absent or queued when unavailable)
    cc.setMicAvailable(!!(c.input && c.input.voice));
    if (c.draft) {
      var d = c.draft;
      c.draft = null;
      if (c.input) {
        c.input.setValue(d.text);
        if (c.input.wsc) c.input.wsc.restore(d.capsules);
        c.input.setMentions(d.mentions);
      } else c.ta.value = d.text;
      c.ta.setSelectionRange(d.start, d.end, d.direction);
    }
    supDraw(c);
    return c;
  }
  // Keep the same state object for pending user writes, without retaining
  // their old DOM. A new root gets the current conversation on demand.
  function supReleaseTabs() {
    supStore = supView = null;
    Object.keys(supChats).forEach(function (id) {
      var c = supChats[id];
      if (!c.root) return;
      if (c.ta.value) c.draft = { text: c.ta.value, start: c.ta.selectionStart, end: c.ta.selectionEnd,
        direction: c.ta.selectionDirection, mentions: c.input && c.input.getMentions(),
        capsules: c.input && c.input.wsc && c.input.wsc.snapshot() };
      supDisposeChat(c);
    });
  }
  function supGrow(c) {
    var root = c.root;
    if (c.ta.classList && c.ta.classList.contains("wsc-backing")) return;
    if (!supShown(c.root.parentNode)) return;
    c.ta.style.height = "auto";
    window.wsReadPhase(function () {
      if (c.root !== root || !supShown(root.parentNode)) return;
      var height = Math.min(c.ta.scrollHeight, 160) + "px";
      window.wsWritePhase(function () {
        if (c.root === root && supShown(root.parentNode)) c.ta.style.height = height;
      }, { owner: "tracker", key: "support-grow" });
    }, { owner: "tracker", key: "support-grow" });
  }
  // Only the renderer can distinguish a parked sheet from the active view.
  function supShown(slot) {
    return !!(slot && slot.isConnected && supH && supH.viewingTabs() && slot.getAttribute("data-store") === supStore);
  }
  function supRestoreScroll(c) {
    var root = c.root;
    window.wsReadPhase(function () {
      if (c.root !== root || !supShown(root.parentNode)) return;
      var top = c.stick ? c.log.scrollHeight : c.top;
      window.wsWritePhase(function () {
        if (c.root === root && supShown(root.parentNode)) c.log.scrollTop = top;
      }, { owner: "tracker", key: "support-restore" });
    }, { owner: "tracker", key: "support-restore" });
  }
  function supRendered(name, view, h) {
    var visible = name && view && h.viewingTabs();
    supH = h; supStore = visible ? name : null; supView = visible ? view : null;
    var slot = visible && doc.querySelector('.supslot[data-store="' + CSS.escape(name) + '"]');
    Object.keys(supChats).forEach(function (id) {
      var c = supChats[id];
      // A hidden or unregistered store drops its chat with its draft and log.
      if (tkOrder.indexOf(id) < 0) {
        supDisposeChat(c);
        delete supChats[id];
        return;
      }
      if (!c.root) return;
      if (id !== name || !supShown(slot)) supSuspendChat(c);
      // A suspended root can still be in a slot reused by another store.
      if (c.root.parentNode && (id !== name || !c.root.isConnected)) c.root.remove();
    });
    if (!supShown(slot)) return;
    var c = supChat(name);
    c.suspended = false;
    if (c.root.parentNode !== slot) slot.appendChild(c.root);
    c.ta.placeholder = wsT(inputMode === "mod" ? "js.sup.hint.mod" : "js.sup.hint.enter");
    if (c.input) c.input.syncMarkdown();
    supCards(c);
    supRestoreScroll(c);
    if (c.drawPending) supDraw(c);
    if (c.focus && c.root.contains(c.focus) && !c.root.contains(doc.activeElement)) {
      var f = (window.WsCapsules && window.WsCapsules.fieldFor && window.WsCapsules.fieldFor(c.focus)) || c.focus;
      var s0 = f.selectionStart, s1 = f.selectionEnd;
      f.focus({ preventScroll: true });
      try { if (s0 != null) f.setSelectionRange(s0, s1); } catch (x) { /* not a text field */ }
    }
    if (!c.loaded && !c.loading) supLoad(c); else supOpen(c);
  }
  function supSuspendChat(c) {
    if (c.suspended) return;
    c.suspended = true;
    supClose(c);
    if (c.loading) { c.loading.abort(); c.loading = null; }
    if (c.pop) supPickerClose(c, false);
    if (c.input) { c.input.closePopups(); c.input.clearMarkdown(); }
  }
  function supDisposeChat(c) {
    if (!c.root) return;
    supSuspendChat(c);
    if (c.input) {
      // WsInput leaves capsules attached for reuse. This chat owns the field
      // and must release its document selection listener and observers too.
      var wsc = c.input.wsc;
      c.input.destroy();
      if (wsc) wsc.detach();
    }
    c.cc.destroy();
    c.root.remove();
    c.root = c.log = c.box = c.live = c.input = c.cc = c.ta = c.chip = c.sbadge = c.focus = null;
    c.loaded = false;
  }
  // supLoad reads the store's conversation and selection.
  function supLoad(c) {
    var request = c.loading = new AbortController();
    tkFetch(supUrl(c.id), undefined, function (status, v) {
      if (c.loading !== request) return;
      c.loading = null;
      if (status !== 200) { c.err = tkErrText(status, v); supDraw(c); return; }
      c.loaded = true; c.err = "";
      c.sel = v.selection || null;
      c.retiredPi = v.retired_pi === true;
      supSetConv(c, v.conversation || null);
      supDraw(c);
    }, false, request.signal);
  }
  // supSetConv takes the store's conversation as the routes answered it; a
  // different conversation starts an empty log and its own stream.
  function supSetConv(c, conv) {
    var was = c.conv && c.conv.id, now = conv && conv.status !== "closed" ? conv : null;
    c.conv = now;
    if (!c.root) return;
    if ((now && now.id) !== was) {
      supClose(c);
      resetEntries(c.box); c.live.innerHTML = ""; c.stick = true;
    }
    supOpen(c);
  }
  // supOpen opens the conversation's region stream while the chat shows.
  function supOpen(c) {
    var slot = c.root.parentNode;
    if (!c.conv || !window.WebSocket || !supShown(slot) || (c.st && c.stFor === c.conv.id)) return;
    supClose(c);
    var primed = false, st;
    // The stream's first entries region is the conversation's history (on a
    // first open, a reload, or a reconnect alike); only the entries regions
    // after it are live, so only they act on the ui lines they bring.
    function onRegion(ev) {
      if (c.st !== st || !ev || !supShown(c.root.parentNode)) return;
      var live = primed;
      if (ev.name === "entries") primed = true;
      supRegion(c, ev.name, ev.html || "", live ? st : null);
    }
    st = c.st = openStream(c.conv.page + "/events?regions=entries,convlive", {
      // A conversation the index does not list yet (just opened) or a
      // dropped stream: try again shortly while the chat still shows.
      drop: function () {
        if (c.st !== st) return;
        supClose(c);
        if (!supShown(c.root.parentNode)) return;
        c.retry = setTimeout(function () { c.retry = null; supOpen(c); }, 2000);
      },
      events: { region: onRegion, gone: function () { if (c.st === st) supClose(c); } }
    });
    c.stFor = c.conv.id;
  }
  function supClose(c) {
    if (c.retry) { clearTimeout(c.retry); c.retry = null; }
    if (c.st) { var stream = c.st; c.st = null; c.stFor = null; stream.close(); }
  }
  // supRegion applies a region of the chat's stream; st is that stream when
  // the region arrived live (see supOpen), else null. The entries merge as
  // the session conversation's do (mergeEntriesRegion), with no history to
  // page back to: what a chat at the bottom sheds past the cap is gone until
  // the chat opens again, as a reopen shows only the newest window. A window
  // past a gap starts the log over, and what that puts back is replayed
  // history, never a live arrival: its ui lines do not act.
  function supRegion(c, name, html, st) {
    var stick = c.stick, added = null, reset = false;
    if (name === "entries") {
      var nbox = frag(html).querySelector(".centries");
      if (nbox) {
        if (gapped(c.box, nbox)) { resetEntries(c.box); reset = true; }
        added = mergeEntries(c.box, nbox);
        added.forEach(sweepOutImgs);
        if (stick) evictEntries(c.box);
      }
      supCards(c);
    } else if (name === "convlive") {
      c.live.innerHTML = html;
      // held messages are answered from the session page, not from here
      q(".hsteer, .hcancel, .sentdata", c.live).forEach(function (n) { n.remove(); });
      restoreOpen(c.live);
      fmtTimes(c.live);
    } else return;
    syncSpinnerPhases(name === "entries" ? c.box : c.live);
    supDraw(c);
    if (stick && c.root.isConnected) supRestoreScroll(c);
    if (st && added && !reset) supActUI(c, added, st);
  }
  // supActUI performs, in order, the ui lines (a tracker.ui call: the agent
  // moving this store's view) that a live entries region added; every line,
  // acted on or not, stays the same inert line in the log, so a reload or a
  // reconnect, whose first region is history, never acts again. A command
  // that hides the chat (a search, scope, or view switch in the narrow
  // layout, where Items and the chat share one pane) closes its stream, and
  // the lines after it are left for the next open to meet as history.
  function supActUI(c, added, st) {
    if (!supH || !supH.uiCommand) return;
    added.forEach(function (el) {
      if (c.st !== st || !el.matches(".uiline[data-entry]")) return;
      supH.uiCommand(c.id, { op: el.getAttribute("data-ui-op"), arg: el.getAttribute("data-ui-arg") || "", comment: el.getAttribute("data-ui-comment") || "" });
    });
  }
  // supCards draws each card line as the item's mini card while the store's
  // view holds the item, else as the server drew it. The view is the one
  // the renderer last drew (crefHtml reads it), not the adapter's cache,
  // which can be ahead of it between a store's reload and the redraw.
  function supCards(c) {
    if (!supH || supStore !== c.id || !supView || !supView.items) return;
    var vs = supView, byAlias = null;
    q(".cardref[data-tk-alias]", c.box).forEach(function (el) {
      if (el.getAttribute("data-tk-store") !== c.id) return;
      if (!byAlias) {
        byAlias = {};
        Object.keys(vs.items).forEach(function (iid) { byAlias[vs.items[iid].alias] = iid; });
      }
      var iid = byAlias[el.getAttribute("data-tk-alias")];
      if (!iid) {
        // the item left the view: back to the server's line
        if (el.hasAttribute("data-fb")) { el.innerHTML = el.getAttribute("data-fb"); el.removeAttribute("data-fb"); el.removeAttribute("data-up"); el.classList.remove("up"); }
        return;
      }
      var html = supH.crefHtml(iid);
      if (el.getAttribute("data-up") === html) return;
      if (!el.hasAttribute("data-fb")) el.setAttribute("data-fb", el.innerHTML);
      el.innerHTML = html;
      el.setAttribute("data-up", html);
      el.classList.add("up");
    });
  }
  function supSelText(sel) {
    if (!sel || !sel.harness) return wsT("js.sup.none.short");
    return sel.harness + " · " + (sel.model || wsT("js.sup.default")) + " · " + (sel.effort || wsT("js.sup.default"));
  }
  // supCur is the selection the next message goes with: the open
  // conversation's own settings, else the remembered choice.
  function supCur(c) {
    if (c.conv) return { harness: c.conv.backend, provider: c.conv.provider || "", model: c.conv.model || "", effort: c.conv.effort || "" };
    return c.sel || { harness: "", model: "", effort: "" };
  }
  function supDraw(c) {
    c.drawPending = !c.root || !supShown(c.root.parentNode);
    if (c.drawPending) return;
    var empty = !c.box.firstElementChild && !c.live.textContent.trim();
    var e = c.root.querySelector(".supempty");
    e.hidden = !empty;
    e.textContent = !c.loaded ? (c.err ? "" : wsT("js.sup.loading")) : wsT("js.sup.empty");
    var er = c.root.querySelector(".superr");
    er.hidden = !c.err && !c.retiredPi;
    er.textContent = c.err || (c.retiredPi ? wsT("js.sup.pi.retired") : "");
    var cur = supCur(c), none = c.loaded && !cur.harness;
    // Harness > Model > Effort: with no harness yet the model slot says so
    // (it still opens the popover); an unset effort is left out
    c.cc.setSelection(cur.harness
      ? { harness: cur.harness, model: cur.model || wsT("js.sup.default"), effort: cur.effort }
      : { harness: "", model: wsT("js.sup.none.short"), effort: "" });
    c.cc.setPickerOpen(!!c.pop);
    c.cc.harnessBtn.disabled = c.cc.modelBtn.disabled = !c.loaded || !!c.selecting;
    if (c.pop) harnessPopoverDraw();
    // the session composer's subagent badge, over the convlive region the
    // log streams; the card has no interrupt badge
    var clive = c.live.querySelector(".clive");
    subBadge(c.sbadge, clive, !!c.conv);
    c.cc.syncBadges();
    c.cc.setSendDisabled(c.sending || !c.loaded || none);
    c.ta.disabled = !c.loaded || none;
  }
  function supSend(c) {
    var raw = c.ta.value, text = c.input ? c.input.sendText() : raw;
    if (c.sending || !text.trim()) return;
    c.sending = true; c.err = ""; supDraw(c);
    tkFetch(supUrl(c.id, "send"), { text: text }, function (status, v) {
      c.sending = false;
      if (status !== 200) { c.err = tkErrText(status, v); supDraw(c); return; }
      if (c.draft && c.draft.text === raw) c.draft = null;
      if (c.ta && c.ta.value === raw) {
        if (c.input) c.input.setValue("");
        else { c.ta.value = ""; supGrow(c); }
      }
      c.stick = true;
      supSetConv(c, v);
      supDraw(c);
    });
  }
  function supNew(id) {
    var c = supChat(id);
    c.err = ""; supDraw(c);
    tkFetch(supUrl(id, "new"), {}, function (status, v) {
      if (status !== 200) { c.err = tkErrText(status, v); supDraw(c); return; }
      supSetConv(c, v);
      supDraw(c);
      if (c.root && supShown(c.root.parentNode)) c.ta.focus();
    });
  }
  // supSelect saves a choice; a harness switch answers with a new
  // conversation, a model or effort change with the same one.
  function supSelect(c, req, done) {
    if (!c.loaded || c.selecting) return;
    var target = req && req.harness ? req.harness : supCur(c).harness;
    if (supChoiceDisabled(target)) return;
    c.selecting = true;
    c.err = "";
    supDraw(c);
    tkFetch(supUrl(c.id, "select"), req, function (status, v) {
      c.selecting = false;
      var live = supChats[c.id] === c;
      if (status !== 200) {
        c.err = tkErrText(status, v);
        supDraw(c);
        if (done) done(c.err, live);
        return;
      }
      c.sel = v.selection || c.sel;
      c.retiredPi = false;
      supSetConv(c, v.conversation || null);
      supDraw(c);
      if (done) done("", live);
    });
  }
