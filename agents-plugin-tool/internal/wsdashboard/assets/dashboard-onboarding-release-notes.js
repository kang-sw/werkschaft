// --- Home tutorial hub: responsive multilingual Release Notes ----------------
// Mounts into the Home Tutorial Hub's [data-wob-slot="release-notes"] (wide
// docked side card) and [data-wob-slot="release-notes-badge"] (compact TOC
// badge opening a floating popover drawer on collapsed-wide or narrow views).
// Data comes read-only from GET /api/release-notes (embedded in the Go binary)
// and follows the active dashboard UI language (ws_dashboard_lang / data-lang),
// staying completely independent of Ch. 2 workflow.lang.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var READ_KEY = "ws.onboarding.releaseNotes.readVersion";
  var NARROW_PX = 960;
  var SVG_NS = "http://www.w3.org/2000/svg";
  var CAT_KEYS = {
    "new": "js.onboarding.rn.cat.new",
    improved: "js.onboarding.rn.cat.improved",
    fixed: "js.onboarding.rn.cat.fixed"
  };

  function readStore(key) {
    try { return window.localStorage.getItem(key); } catch (_) { return null; }
  }
  function writeStore(key, val) {
    try {
      if (val == null) window.localStorage.removeItem(key);
      else window.localStorage.setItem(key, String(val));
    } catch (_) {}
  }
  function isNarrow(stage) {
    var w = stage && stage.clientWidth > 0 ? stage.clientWidth : (window.innerWidth > 0 ? window.innerWidth : 0);
    return w > 0 && w < NARROW_PX;
  }
  function makeSvg(size, paths) {
    var svg = document.createElementNS(SVG_NS, "svg");
    svg.setAttribute("viewBox", "0 0 16 16");
    svg.setAttribute("width", String(size));
    svg.setAttribute("height", String(size));
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "1.6");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    svg.setAttribute("aria-hidden", "true");
    paths.forEach(function (d) {
      var p = document.createElementNS(SVG_NS, "path");
      p.setAttribute("d", d);
      svg.appendChild(p);
    });
    return svg;
  }
  function sparkleIcon(size) {
    return makeSvg(size, ["M8 2l1.45 4.05L13.5 7.5l-4.05 1.45L8 13l-1.45-4.05L2.5 7.5l4.05-1.45z"]);
  }
  function collapseIcon() {
    return makeSvg(14, ["M3 3h10v10H3z", "M9.5 3v10", "M6 6.2L7.8 8 6 9.8"]);
  }
  function closeIcon() {
    return makeSvg(14, ["M4 4l8 8", "M12 4l-8 8"]);
  }
  function findVersion(versions, ver) {
    for (var i = 0; i < versions.length; i++) {
      if (versions[i] && versions[i].version === ver) return versions[i];
    }
    return versions[0] || null;
  }

  function mount(ctx, slots) {
    var stage = slots && slots.stage;
    var sideSlot = slots && slots.sideSlot;
    var badgeSlot = slots && slots.badgeSlot;
    if (!stage || !sideSlot || !badgeSlot) {
      return { dispose: function () {}, setIntroSuppressed: function () {}, reload: function () { return Promise.resolve(); }, state: {} };
    }

    var state = {
      loaded: false,
      disposed: false,
      lang: document.documentElement.getAttribute("data-lang") || "",
      payload: null,
      selectedVersion: "",
      collapsed: true,
      introSuppressed: false,
      popoverOpen: false,
      narrow: isNarrow(stage)
    };
    var reqToken = 0;
    var badgeBtn = null;
    var unreadDot = null;
    var pinBtn = null;
    var popover = ctx.el("section", "wob-rn-popover");
    popover.setAttribute("data-wob-rn", "popover");
    popover.setAttribute("role", "dialog");
    popover.setAttribute("aria-label", ctx.t("js.onboarding.rn.title"));
    popover.hidden = true;
    stage.appendChild(popover);

    function unread() {
      if (!state.payload || !state.payload.default_version) return false;
      return readStore(READ_KEY) !== state.payload.default_version;
    }
    function syncUnreadDot() {
      if (!unreadDot) return;
      unreadDot.hidden = !unread();
    }
    function positionPopover() {
      if (!state.popoverOpen || !badgeBtn) return;
      var rect = badgeBtn.getBoundingClientRect();
      var vw = window.innerWidth > 0 ? window.innerWidth : 1024;
      var vh = window.innerHeight > 0 ? window.innerHeight : 800;
      var popW = Math.min(340, Math.max(220, vw - 24));
      var left = Math.min(Math.max(12, rect.left), Math.max(12, vw - popW - 12));
      var top = Math.min(Math.max(12, rect.bottom + 8), Math.max(12, vh - 220));
      var maxH = Math.min(480, Math.max(180, vh - top - 16));
      popover.style.left = Math.round(left) + "px";
      popover.style.top = Math.round(top) + "px";
      popover.style.maxHeight = Math.round(maxH) + "px";
    }
    function setPopoverOpen(open, restoreFocus) {
      state.popoverOpen = !!open;
      popover.hidden = !state.popoverOpen;
      if (badgeBtn) badgeBtn.setAttribute("aria-expanded", state.popoverOpen ? "true" : "false");
      if (state.popoverOpen) {
        if (state.payload && state.payload.default_version) {
          writeStore(READ_KEY, state.payload.default_version);
        }
        syncUnreadDot();
        positionPopover();
      } else if (restoreFocus && badgeBtn && badgeBtn.focus) {
        badgeBtn.focus();
      }
    }
    function syncMode() {
      if (!state.loaded || state.disposed) {
        sideSlot.hidden = true;
        badgeSlot.hidden = true;
        setPopoverOpen(false, false);
        return;
      }
      var badgeOnly = state.narrow || state.introSuppressed;
      if (pinBtn) pinBtn.hidden = badgeOnly;
      if (!badgeOnly && !state.collapsed) {
        sideSlot.hidden = false;
        badgeSlot.hidden = true;
        setPopoverOpen(false, false);
      } else {
        sideSlot.hidden = true;
        badgeSlot.hidden = false;
        if (state.popoverOpen) positionPopover();
      }
    }
    function setIntroSuppressed(on) {
      state.introSuppressed = on;
      setPopoverOpen(false, false);
      syncMode();
    }
    function setCollapsed(next) {
      if (state.introSuppressed) return;
      state.collapsed = !!next;
      if (!state.collapsed) setPopoverOpen(false, false);
      syncMode();
    }
    function selectVersion(ver) {
      if (!state.payload || !Array.isArray(state.payload.versions)) return;
      var entry = findVersion(state.payload.versions, ver);
      if (!entry) return;
      state.selectedVersion = entry.version;
      renderContent();
    }

    function buildPanelContent(isPop) {
      var payload = state.payload;
      var versions = payload.versions;
      var entry = findVersion(versions, state.selectedVersion);
      var frag = ctx.el("div", isPop ? "wob-rn-pop-inner" : "wob-rn-card");

      var head = ctx.el("div", "wob-rn-head");
      var topRow = ctx.el("div", "wob-rn-head-top");
      var titleWrap = ctx.el("div", "wob-rn-title-wrap");
      var sp = ctx.el("span", "wob-rn-sparkle");
      sp.appendChild(sparkleIcon(14));
      titleWrap.appendChild(sp);
      titleWrap.appendChild(ctx.el("h3", "wob-rn-title", ctx.t("js.onboarding.rn.title")));
      topRow.appendChild(titleWrap);

      if (isPop) {
        var acts = ctx.el("div", "wob-rn-pop-acts");
        var pin = ctx.button("wob-rn-pin-btn", ctx.t("js.onboarding.rn.pin"), function () {
          setCollapsed(false);
        });
        pin.setAttribute("data-wob-rn", "pin");
        pinBtn = pin;
        acts.appendChild(pin);

        var closeBtn = ctx.button("wob-rn-icon-btn", "", function () {
          setPopoverOpen(false, true);
        });
        closeBtn.setAttribute("data-wob-rn", "close");
        closeBtn.setAttribute("aria-label", ctx.t("js.onboarding.rn.close"));
        closeBtn.setAttribute("title", ctx.t("js.onboarding.rn.close"));
        closeBtn.appendChild(closeIcon());
        acts.appendChild(closeBtn);
        topRow.appendChild(acts);
      } else {
        var collapseBtn = ctx.button("wob-rn-icon-btn", "", function () {
          setCollapsed(true);
        });
        collapseBtn.setAttribute("data-wob-rn", "collapse");
        collapseBtn.setAttribute("aria-label", ctx.t("js.onboarding.rn.collapse"));
        collapseBtn.setAttribute("title", ctx.t("js.onboarding.rn.collapse"));
        collapseBtn.appendChild(collapseIcon());
        topRow.appendChild(collapseBtn);
      }
      head.appendChild(topRow);

      var meta = ctx.el("div", "wob-rn-meta");
      if (versions.length > 1) {
        var sel = ctx.el("select", "wob-rn-ver-select");
        sel.setAttribute("data-wob-rn", "version");
        sel.setAttribute("aria-label", ctx.t("js.onboarding.rn.version"));
        versions.forEach(function (v) {
          var opt = ctx.el("option", "", v.version);
          opt.value = v.version;
          if (v.version === entry.version) opt.selected = true;
          sel.appendChild(opt);
        });
        sel.value = entry.version;
        sel.addEventListener("change", function () {
          selectVersion(sel.value);
        });
        meta.appendChild(sel);
      } else {
        meta.appendChild(ctx.el("span", "wob-rn-ver-pill", entry.version));
      }
      if (entry.date) meta.appendChild(ctx.el("span", "wob-rn-date", entry.date));
      head.appendChild(meta);

      if (entry.subtitle) {
        head.appendChild(ctx.el("p", "wob-rn-subtitle", entry.subtitle));
      }
      frag.appendChild(head);

      var list = ctx.el("div", "wob-rn-list");
      var items = Array.isArray(entry.items) ? entry.items : [];
      items.forEach(function (it) {
        var card = ctx.el("article", "wob-rn-item");
        var iHead = ctx.el("div", "wob-rn-item-head");
        var cat = it.category || "new";
        var catKey = CAT_KEYS[cat] || CAT_KEYS["new"];
        var pill = ctx.el("span", "wob-rn-cat", ctx.t(catKey));
        pill.setAttribute("data-cat", cat);
        iHead.appendChild(pill);
        iHead.appendChild(ctx.el("strong", "wob-rn-item-title", it.title || ""));
        card.appendChild(iHead);
        if (it.body) card.appendChild(ctx.el("p", "wob-rn-item-body", it.body));
        list.appendChild(card);
      });
      frag.appendChild(list);
      return frag;
    }

    function renderBadge() {
      var defVer = state.payload.default_version || state.payload.versions[0].version;
      var label = ctx.t("js.onboarding.rn.badge") + " " + defVer;
      badgeSlot.textContent = "";
      var btn = ctx.button("wob-rn-badge-btn", "", function (e) {
        if (e && e.stopPropagation) e.stopPropagation();
        setPopoverOpen(!state.popoverOpen, false);
      });
      btn.setAttribute("data-wob-rn", "badge");
      btn.setAttribute("aria-haspopup", "dialog");
      btn.setAttribute("aria-expanded", state.popoverOpen ? "true" : "false");
      btn.setAttribute("aria-label", label);
      btn.setAttribute("title", label);
      var sp = ctx.el("span", "wob-rn-sparkle");
      sp.appendChild(sparkleIcon(11));
      btn.appendChild(sp);
      btn.appendChild(ctx.el("span", "wob-rn-badge-ver", defVer));
      var dot = ctx.el("span", "wob-rn-dot");
      dot.setAttribute("data-wob-rn", "unread");
      dot.appendChild(ctx.el("span", "wob-sr", ctx.t("js.onboarding.rn.unread")));
      btn.appendChild(dot);
      badgeBtn = btn;
      unreadDot = dot;
      badgeSlot.appendChild(btn);
      syncUnreadDot();
    }

    function renderContent() {
      if (!state.payload || !Array.isArray(state.payload.versions) || !state.payload.versions.length) return;
      sideSlot.setAttribute("aria-label", ctx.t("js.onboarding.rn.title"));
      popover.setAttribute("aria-label", ctx.t("js.onboarding.rn.title"));
      sideSlot.textContent = "";
      sideSlot.appendChild(buildPanelContent(false));
      popover.textContent = "";
      popover.appendChild(buildPanelContent(true));
      renderBadge();
      state.narrow = isNarrow(stage);
      syncMode();
    }

    function reload(lang) {
      var tok = ++reqToken;
      var q = lang ? "?lang=" + encodeURIComponent(lang) : "";
      return ctx.api("/api/release-notes" + q).then(function (res) {
        if (state.disposed || tok !== reqToken) return null;
        var data = res && res.ok ? res.data : null;
        if (!data || !Array.isArray(data.versions) || !data.versions.length) {
          state.loaded = false;
          state.payload = null;
          syncMode();
          return null;
        }
        state.payload = data;
        state.loaded = true;
        var keep = state.selectedVersion && findVersion(data.versions, state.selectedVersion);
        state.selectedVersion = keep && keep.version === state.selectedVersion
          ? state.selectedVersion
          : (data.default_version || data.versions[0].version);
        renderContent();
        return data;
      });
    }

    function onResize() {
      if (state.disposed) return;
      state.narrow = isNarrow(stage);
      syncMode();
    }
    function onDocClick(e) {
      if (state.disposed || !state.popoverOpen) return;
      var target = e && e.target;
      if (target && (popover.contains(target) || badgeSlot.contains(target))) return;
      setPopoverOpen(false, false);
    }
    function onDocKey(e) {
      if (state.disposed || !state.popoverOpen) return;
      if (e && e.key === "Escape") {
        if (e.preventDefault) e.preventDefault();
        setPopoverOpen(false, true);
      }
    }

    window.addEventListener("resize", onResize);
    document.addEventListener("click", onDocClick);
    document.addEventListener("keydown", onDocKey);

    var resizeObserver = null;
    if (window.ResizeObserver) {
      resizeObserver = new window.ResizeObserver(onResize);
      resizeObserver.observe(stage);
    }

    var langObserver = null;
    if (window.MutationObserver) {
      langObserver = new window.MutationObserver(function () {
        if (state.disposed) return;
        var nextLang = document.documentElement.getAttribute("data-lang") || "";
        if (nextLang === state.lang) return;
        state.lang = nextLang;
        reload(nextLang);
      });
      langObserver.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ["data-lang", "data-langpref"]
      });
    }

    reload("");

    return {
      state: state,
      reload: reload,
      setIntroSuppressed: setIntroSuppressed,
      dispose: function () {
        state.disposed = true;
        reqToken++;
        window.removeEventListener("resize", onResize);
        document.removeEventListener("click", onDocClick);
        document.removeEventListener("keydown", onDocKey);
        if (resizeObserver) {
          resizeObserver.disconnect();
          resizeObserver = null;
        }
        if (langObserver) {
          langObserver.disconnect();
          langObserver = null;
        }
        popover.remove();
        sideSlot.textContent = "";
        sideSlot.hidden = true;
        badgeSlot.textContent = "";
        badgeSlot.hidden = true;
      }
    };
  }

  NS.releaseNotes = {
    mount: mount,
    READ_KEY: READ_KEY,
    NARROW_PX: NARROW_PX
  };
})();
