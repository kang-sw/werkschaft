// User command & search rows: window.WsUcmdCard provides the pure, injected
// row/list renderer (.ucmd-list, .uc-item.ucmd-card, .uc-row, .uc-body,
// .ucmd-acts) decoupled from #composer, rid, command registry state, and
// dispatch globals. The popover's ucmdBuildCard/ucmdUpdateCard delegate row
// construction and in-place patching to WsUcmdCard while retaining the single
// shared accordion drawer: Instance Mode (row-body click; one-off edit of the
// bash command and prompt, following template updates via ucmdInstFollow) and
// Permanent Edit / Delete ([⋯]; template fields with a draft that survives
// closing). Drawers are built when opened and removed when closed.
  var WsUcmdCard = (function () {
    var SVG_NS = "http://www.w3.org/2000/svg";

    function resolveDoc(opts) {
      if (opts && opts.doc) return opts.doc;
      if (opts && opts.document) return opts.document;
      if (typeof document !== "undefined") return document;
      if (typeof doc !== "undefined") return doc;
      return null;
    }

    function mk(d, tag, cls, text) {
      var e = d.createElement(tag);
      if (cls) e.className = cls;
      if (text !== undefined) e.textContent = text;
      return e;
    }

    function mkText(d, s) {
      if (typeof d.createTextNode === "function") return d.createTextNode(s);
      var sp = d.createElement("span");
      sp.textContent = s;
      return sp;
    }

    function clearEl(el) {
      if (typeof el.replaceChildren === "function") { el.replaceChildren(); return; }
      while (el.children && el.children.length) el.removeChild(el.children[el.children.length - 1]);
      if (el.textContent) el.textContent = "";
    }

    function setText(el, text) {
      var s = text === undefined || text === null ? "" : String(text);
      if (el.children && el.children.length) clearEl(el);
      if (el.textContent !== s) el.textContent = s;
    }

    function escapeRegExp(s) {
      return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    }

    function setHighlightedText(d, el, text, query) {
      var s = text === undefined || text === null ? "" : String(text);
      var q = typeof query === "string" ? query.trim() : "";
      if (!q || !s) {
        setText(el, s);
        return;
      }
      var seen = Object.create(null);
      var terms = [];
      q.split(/\s+/).forEach(function (t) {
        var low = t.toLowerCase();
        if (t && !seen[low]) { seen[low] = true; terms.push(t); }
      });
      if (!terms.length) {
        setText(el, s);
        return;
      }
      terms.sort(function (a, b) { return b.length - a.length; });
      var re = new RegExp("(" + terms.map(escapeRegExp).join("|") + ")", "ig");
      var parts = s.split(re);
      if (parts.length <= 1) {
        setText(el, s);
        return;
      }
      clearEl(el);
      for (var i = 0; i < parts.length; i++) {
        var part = parts[i];
        if (!part) continue;
        if (i % 2 === 1) el.appendChild(mk(d, "mark", "", part));
        else el.appendChild(mkText(d, part));
      }
    }

    function mkSvg(d, sz, parts, fill) {
      var s = d.createElementNS(SVG_NS, "svg");
      s.setAttribute("width", String(sz));
      s.setAttribute("height", String(sz));
      s.setAttribute("viewBox", "0 0 24 24");
      s.setAttribute("fill", "none");
      s.setAttribute("aria-hidden", "true");
      for (var i = 0; i < parts.length; i++) {
        var p = parts[i];
        var el = d.createElementNS(SVG_NS, p.t);
        var attrs = Object.assign({}, p.a);
        if (fill) attrs.fill = "currentColor";
        else if (!attrs.fill) {
          attrs.stroke = "currentColor";
          attrs["stroke-width"] = attrs["stroke-width"] || "2";
          attrs["stroke-linecap"] = "round";
          attrs["stroke-linejoin"] = "round";
        }
        Object.keys(attrs).forEach(function (k) { el.setAttribute(k, attrs[k]); });
        s.appendChild(el);
      }
      return s;
    }

    var ICONS = {
      play: function (d) {
        return mkSvg(d, 13, [{ t: "path", a: { d: "M7 4.5v15a1 1 0 0 0 1.5.86l12-7.5a1 1 0 0 0 0-1.72l-12-7.5A1 1 0 0 0 7 4.5z" } }], true);
      },
      ask: function (d) {
        return mkSvg(d, 14, [{ t: "path", a: { d: "M7 17 17 7" } }, { t: "path", a: { d: "M8 7h9v9" } }], false);
      },
      more: function (d) {
        return mkSvg(d, 14, [
          { t: "circle", a: { cx: "5", cy: "12", r: "1.6", fill: "currentColor", stroke: "currentColor", "stroke-width": "2" } },
          { t: "circle", a: { cx: "12", cy: "12", r: "1.6", fill: "currentColor", stroke: "currentColor", "stroke-width": "2" } },
          { t: "circle", a: { cx: "19", cy: "12", r: "1.6", fill: "currentColor", stroke: "currentColor", "stroke-width": "2" } }
        ], false);
      },
      go: function (d) {
        return mkSvg(d, 14, [{ t: "path", a: { d: "M5 12h12" } }, { t: "path", a: { d: "M13 6l6 6-6 6" } }], false);
      },
      chat: function (d) {
        return mkSvg(d, 12, [{ t: "path", a: { d: "M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" } }], false);
      },
      chev: function (d) {
        return mkSvg(d, 13, [{ t: "path", a: { d: "m9 6 6 6-6 6" } }], false);
      }
    };

    function resolveIcon(d, icon, customIcons) {
      if (!icon) return null;
      if (typeof icon === "function") return icon(d);
      if (typeof icon === "string") {
        if (customIcons && typeof customIcons[icon] === "function") return customIcons[icon](d);
        if (ICONS[icon]) return ICONS[icon](d);
        return mkText(d, icon);
      }
      return icon;
    }

    function syncAttrs(el, prevAttrs, nextAttrs) {
      if (prevAttrs) {
        Object.keys(prevAttrs).forEach(function (k) {
          if (!nextAttrs || nextAttrs[k] === undefined || nextAttrs[k] === null) el.removeAttribute(k);
        });
      }
      if (nextAttrs) {
        Object.keys(nextAttrs).forEach(function (k) {
          var v = nextAttrs[k];
          if (v === undefined || v === null) el.removeAttribute(k);
          else el.setAttribute(k, String(v));
        });
      }
      return nextAttrs ? Object.assign({}, nextAttrs) : null;
    }

    function syncExtraClasses(el, prevCls, nextCls) {
      if (prevCls) {
        String(prevCls).split(/\s+/).forEach(function (c) { if (c) el.classList.remove(c); });
      }
      if (nextCls) {
        String(nextCls).split(/\s+/).forEach(function (c) { if (c) el.classList.add(c); });
      }
      return nextCls || "";
    }

    function resolveActions(item, card) {
      if (item && Array.isArray(item.actions)) return item.actions;
      if (typeof card._actions === "function") return card._actions(item) || [];
      if (Array.isArray(card._actions)) return card._actions;
      return [];
    }

    function actionKey(act, idx) {
      return act && act.id !== undefined && act.id !== null && act.id !== "" ? String(act.id) : "#" + idx;
    }

    function ensureActionClick(card, entry) {
      if (entry.hasClick) return;
      var act = entry.action;
      var hasExplicit = act && typeof act.onClick === "function";
      var hasFallback = !act.hold && typeof card._onAction === "function";
      if (!hasExplicit && !hasFallback) return;
      entry.hasClick = true;
      entry.btn.addEventListener("click", function (ev) {
        if (entry.btn.disabled) return;
        var cur = entry.action || {};
        var fn = typeof cur.onClick === "function" ? cur.onClick : null;
        var fb = !cur.hold && typeof card._onAction === "function" ? card._onAction : null;
        if (!fn && !fb) return;
        if (cur.stopPropagation !== false) ev.stopPropagation();
        if (fn) fn(card.item, cur, ev, entry.btn, card);
        else fb(cur.id !== undefined ? cur.id : "", card.item, ev, entry.btn, card);
      });
    }

    function applyActionButton(card, entry, act) {
      entry.action = act;
      var btn = entry.btn;
      if (act.id !== undefined && act.id !== null && act.id !== "") btn.setAttribute("data-act", String(act.id));
      if (act.disabled !== undefined) btn.disabled = !!act.disabled;
      if (act.activeInst !== undefined) btn.classList.toggle("is-inst", !!act.activeInst);
      if (act.dirty !== undefined) btn.classList.toggle("has-dirty", !!act.dirty);
      if (act.title !== undefined) btn.title = act.title || "";
      if (act.ariaLabel !== undefined) btn.setAttribute("aria-label", act.ariaLabel || "");
      if (act.ariaExpanded !== undefined) btn.setAttribute("aria-expanded", String(act.ariaExpanded));
      if (act.tabIndex !== undefined) {
        btn.tabIndex = act.tabIndex;
        btn.setAttribute("tabindex", String(act.tabIndex));
      }
      entry.attrs = syncAttrs(btn, entry.attrs, act.attrs);
      ensureActionClick(card, entry);
    }

    function buildActionEntry(d, card, act, idx) {
      var cls = "ucmd-ibtn";
      if (act.className) cls += " " + act.className;
      if (act.hold) cls += " is-hold";
      var btn = mk(d, "button", cls);
      btn.type = "button";
      var iconNode = resolveIcon(d, act.icon, card._icons);
      if (iconNode) btn.appendChild(iconNode);
      var entry = {
        key: actionKey(act, idx),
        hold: !!act.hold,
        className: act.className || "",
        btn: btn,
        action: act,
        attrs: null,
        hasClick: false
      };
      applyActionButton(card, entry, act);
      return entry;
    }

    function syncActions(d, card, actions) {
      var prev = card._actionEntries;
      var same = prev.length === actions.length;
      if (same) {
        for (var i = 0; i < actions.length; i++) {
          var a = actions[i], p = prev[i];
          if (actionKey(a, i) !== p.key || !!a.hold !== p.hold || (a.className || "") !== p.className) {
            same = false;
            break;
          }
        }
      }
      if (same) {
        for (var j = 0; j < actions.length; j++) applyActionButton(card, prev[j], actions[j]);
        return;
      }
      clearEl(card.acts);
      var entries = [];
      var buttons = Object.create(null);
      for (var k = 0; k < actions.length; k++) {
        var entry = buildActionEntry(d, card, actions[k], k);
        entries.push(entry);
        buttons[entry.key] = entry.btn;
        card.acts.appendChild(entry.btn);
      }
      card._actionEntries = entries;
      card.buttons = buttons;
    }

    function applyOptions(card, opts) {
      if (!opts) return;
      if ("onActivate" in opts || "onBodyClick" in opts) {
        card._onActivate = typeof opts.onActivate === "function" ? opts.onActivate : (typeof opts.onBodyClick === "function" ? opts.onBodyClick : null);
      }
      if ("onAction" in opts) card._onAction = typeof opts.onAction === "function" ? opts.onAction : null;
      if ("onHover" in opts) {
        card._onHover = typeof opts.onHover === "function" ? opts.onHover : null;
        if (card._onHover && !card._hoverBound) {
          card._hoverBound = true;
          card.el.addEventListener("mousemove", function (ev) {
            if (typeof card._onHover === "function") card._onHover(card.item, ev, card);
          });
        }
      }
      if ("query" in opts) card._query = opts.query || "";
      if ("actions" in opts) card._actions = opts.actions;
      if ("icons" in opts) card._icons = opts.icons || null;
      if ("includeCwd" in opts) card._includeCwd = !!opts.includeCwd;
      if ("bodyTabIndex" in opts) card._bodyTabIndex = opts.bodyTabIndex;
      if ("chevronIcon" in opts) card._chevronIcon = opts.chevronIcon || null;
      if ("promptIcon" in opts) card._promptIcon = opts.promptIcon || null;
    }

    function setOptAttr(el, name, val) {
      if (val !== undefined && val !== null && val !== "") el.setAttribute(name, String(val));
      else el.removeAttribute(name);
    }

    function updateCard(card, nextItem, nextOpts) {
      var d = card._doc;
      if (nextOpts) applyOptions(card, nextOpts);
      var item = nextItem || {};
      card.item = item;

      setOptAttr(card.el, "data-ucmd-key", item.key);
      setOptAttr(card.el, "data-ucmd", item.id);
      setOptAttr(card.el, "data-source", item.source);
      setOptAttr(card.el, "data-i", typeof item.index === "number" ? item.index : null);
      card._attrs = syncAttrs(card.el, card._attrs, item.attrs);
      if (item.className !== undefined || card._extraClass) {
        card._extraClass = syncExtraClasses(card.el, card._extraClass, item.className);
      }
      if (item.open !== undefined) card.el.classList.toggle("is-open", !!item.open);
      if (item.dirty !== undefined) card.el.classList.toggle("is-dirty", !!item.dirty);
      if (item.selected !== undefined) card.el.classList.toggle("is-sel", !!item.selected);

      var ti = item.bodyTabIndex !== undefined ? item.bodyTabIndex : card._bodyTabIndex;
      if (ti !== undefined && ti !== card._lastTabIndex) {
        card.body.tabIndex = ti;
        card.body.setAttribute("tabindex", String(ti));
        card._lastTabIndex = ti;
      }
      if (item.ariaExpanded !== undefined) card.body.setAttribute("aria-expanded", String(item.ariaExpanded));
      if (item.bodyTitle !== undefined) card.body.title = item.bodyTitle || "";

      var tone = item.badgeTone !== undefined ? item.badgeTone : (item.source === "user" ? "user" : "agent");
      var srcCls = "ucmd-src" + (tone ? " " + tone : "");
      if (card.srcEl.className !== srcCls) card.srcEl.className = srcCls;
      var badgeText = item.badge !== undefined && item.badge !== null ? String(item.badge) : "";
      setText(card.srcEl, badgeText);
      card.srcEl.title = item.badgeTitle !== undefined ? (item.badgeTitle || "") : badgeText;
      card.srcEl.hidden = item.hideBadge === true;

      var query = item.highlight !== undefined ? item.highlight : (item.query !== undefined ? item.query : card._query);
      var qStr = typeof query === "string" ? query : "";
      var titleText = item.title !== undefined && item.title !== null ? String(item.title) : String(item.label || item.id || "");
      if (card._titleText !== titleText || card._titleQuery !== qStr) {
        setHighlightedText(d, card.titleEl, titleText, qStr);
        card._titleText = titleText; card._titleQuery = qStr;
      }
      card.titleEl.title = (item.titleTooltip !== undefined ? item.titleTooltip : (item.description || titleText)) || "";

      var subVal = item.sub !== undefined ? item.sub : item.subtitle;
      if (subVal !== undefined && subVal !== null && subVal !== "") {
        var subStr = String(subVal);
        if (!card.subEl) {
          card.subEl = mk(d, "span", "uc-sub");
          card.main.insertBefore(card.subEl, card.titleEl.nextSibling || null);
        }
        card.subEl.hidden = false;
        if (card._subText !== subStr || card._subQuery !== qStr) {
          setHighlightedText(d, card.subEl, subStr, qStr);
          card._subText = subStr; card._subQuery = qStr;
        }
      } else if (card.subEl) {
        card.subEl.hidden = true; setText(card.subEl, "");
        card._subText = ""; card._subQuery = "";
      }

      var hasMeta = card._includeCwd || item.cwd !== undefined || item.meta !== undefined || item.status !== undefined;
      var metaVal = item.meta !== undefined ? item.meta : (item.status !== undefined ? item.status : (item.cwd !== undefined ? item.cwd : ""));
      var metaTone = item.metaTone !== undefined ? item.metaTone : item.tone;
      if (hasMeta && !card.cwdEl) {
        card.cwdEl = mk(d, "span", "ucmd-cwd");
        card.main.insertBefore(card.cwdEl, card.pmark || card.keysEl || null);
      }
      if (card.cwdEl) {
        var cwdCls = "ucmd-cwd" + (metaTone && metaTone !== "muted" ? " " + metaTone : "");
        if (card.cwdEl.className !== cwdCls) card.cwdEl.className = cwdCls;
        setText(card.cwdEl, metaVal ? String(metaVal) : "");
        card.cwdEl.title = metaVal ? (item.metaTitle !== undefined ? (item.metaTitle || "") : (item.cwd ? "cwd: " + item.cwd : "")) : "";
        card.cwdEl.hidden = !metaVal;
      }

      if (item.promptMarker !== undefined) {
        if (!card.pmark) {
          card.pmark = mk(d, "span", "uc-pmark");
          var pmIcon = resolveIcon(d, (item.promptMarker && item.promptMarker.icon) || card._promptIcon || "chat", card._icons);
          if (pmIcon) card.pmark.appendChild(pmIcon);
          card.main.insertBefore(card.pmark, card.keysEl || null);
        }
        var pmObj = typeof item.promptMarker === "object" && item.promptMarker !== null;
        card.pmark.hidden = pmObj ? !!item.promptMarker.hidden : !item.promptMarker;
        card.pmark.title = pmObj ? (item.promptMarker.title || "") : "";
      } else if (card.pmark) {
        card.pmark.hidden = true;
      }

      if (item.keys) {
        if (!card.keysEl) { card.keysEl = mk(d, "kbd", ""); card.main.appendChild(card.keysEl); }
        setText(card.keysEl, String(item.keys));
        card.keysEl.hidden = false;
      } else if (card.keysEl) {
        setText(card.keysEl, ""); card.keysEl.hidden = true;
      }

      if (card.chev) card.chev.hidden = item.chevron === false;
      syncActions(d, card, resolveActions(item, card));
      return card;
    }

    function renderCard(item, opts) {
      var o = opts || {}, d = resolveDoc(o);
      if (!d) throw new Error("WsUcmdCard requires a document");
      var el = mk(d, "div", "uc-item ucmd-card");
      el.setAttribute("role", "listitem");
      var row = mk(d, "div", "uc-row");
      var body = mk(d, "div", "uc-body");
      body.setAttribute("role", "button");
      var srcEl = mk(d, "span", "ucmd-src");
      var main = mk(d, "div", "uc-main");
      var titleEl = mk(d, "span", "uc-title");
      main.appendChild(titleEl);
      var chev = null;
      if (o.chevron !== false && !(item && item.chevron === false)) {
        chev = mk(d, "span", "uc-chev");
        chev.setAttribute("aria-hidden", "true");
        var chevSvg = resolveIcon(d, o.chevronIcon || "chev", o.icons);
        if (chevSvg) chev.appendChild(chevSvg);
      }
      body.appendChild(srcEl); body.appendChild(main);
      if (chev) body.appendChild(chev);
      var acts = mk(d, "div", "ucmd-acts");
      row.appendChild(body); row.appendChild(acts); el.appendChild(row);

      var card = {
        el: el, row: row, body: body, srcEl: srcEl, main: main, titleEl: titleEl,
        subEl: null, cwdEl: null, pmark: null, keysEl: null, chev: chev, acts: acts,
        buttons: Object.create(null), item: item || {}, _doc: d,
        _onActivate: null, _onAction: null, _onHover: null, _hoverBound: false,
        _query: "", _actions: null, _icons: null, _includeCwd: false,
        _bodyTabIndex: 0, _lastTabIndex: undefined, _chevronIcon: null, _promptIcon: null,
        _actionEntries: [], _attrs: null, _extraClass: "",
        _titleText: null, _titleQuery: null, _subText: null, _subQuery: null,
        update: function (nextItem, nextOpts) { return updateCard(card, nextItem, nextOpts); }
      };
      applyOptions(card, o);
      function activate(ev) {
        var fn = (card.item && typeof card.item.onActivate === "function") ? card.item.onActivate : card._onActivate;
        if (typeof fn === "function") fn(card.item, ev, card);
      }
      body.addEventListener("click", activate);
      body.addEventListener("keydown", function (ev) {
        if (ev.isComposing || ev.target !== body || (ev.key !== "Enter" && ev.key !== " ")) return;
        ev.preventDefault();
        activate(ev);
      });
      updateCard(card, item);
      return card;
    }

    function renderList(first, second, third) {
      var container = null, items, opts;
      if (Array.isArray(first)) {
        items = first;
        opts = second || {};
        container = opts.container || null;
      } else {
        container = first || null;
        items = Array.isArray(second) ? second : [];
        opts = third || {};
      }
      var d = resolveDoc(opts);
      if (!d) throw new Error("WsUcmdCard requires a document");
      if (!container) {
        container = mk(d, "div", "ucmd-list");
      } else if (!container.classList.contains("ucmd-list")) {
        container.classList.add("ucmd-list");
      }
      if (!container.getAttribute("role")) container.setAttribute("role", "list");
      if (opts.ariaLabel !== undefined) container.setAttribute("aria-label", opts.ariaLabel || "");

      var patchByKey = !!opts.patchByKey;
      var prevByKey = (patchByKey && container._ucmdCards) ? container._ucmdCards : Object.create(null);
      var nextByKey = Object.create(null);
      var cards = [];

      if (!patchByKey) {
        clearEl(container);
      }

      for (var i = 0; i < items.length; i++) {
        var raw = items[i] || {};
        var item = (opts.setIndex !== false && raw.index === undefined) ? Object.assign({ index: i }, raw) : raw;
        var rowOpts = typeof opts.itemOptions === "function" ? Object.assign({}, opts, opts.itemOptions(item, i)) : opts;
        var key = item.key !== undefined && item.key !== null && item.key !== "" ? String(item.key) : "";
        var card = (patchByKey && key && prevByKey[key]) ? updateCard(prevByKey[key], item, rowOpts) : renderCard(item, rowOpts);
        cards.push(card);
        if (key) nextByKey[key] = card;
        if (patchByKey) {
          var at = container.children[i];
          if (at !== card.el) {
            if (at) container.insertBefore(card.el, at);
            else container.appendChild(card.el);
          }
        } else {
          container.appendChild(card.el);
        }
      }

      if (patchByKey) {
        Object.keys(prevByKey).forEach(function (k) {
          if (!nextByKey[k] && prevByKey[k].el.parentNode === container) {
            container.removeChild(prevByKey[k].el);
          }
        });
        container._ucmdCards = nextByKey;
      } else {
        delete container._ucmdCards;
      }

      if (opts.hideWhenEmpty) container.hidden = items.length === 0;

      function setSelected(target) {
        var selected = null;
        for (var j = 0; j < cards.length; j++) {
          var c = cards[j];
          var match = typeof target === "number" ? j === target : (typeof target === "string" && target !== "" && String(c.item.key || "") === target);
          c.el.classList.toggle("is-sel", match);
          if (match) selected = c;
        }
        return selected;
      }

      if (typeof opts.selectedIndex === "number") setSelected(opts.selectedIndex);
      else if (typeof opts.selectedKey === "string") setSelected(opts.selectedKey);

      return {
        el: container,
        cards: cards,
        byKey: nextByKey,
        setSelected: setSelected
      };
    }

    return {
      renderCard: renderCard,
      updateCard: updateCard,
      renderList: renderList,
      icons: ICONS
    };
  })();

  if (typeof window !== "undefined") window.WsUcmdCard = WsUcmdCard;

  function ucmdMk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }
  // ucmdFlash tints a row once (is-new for a created command, is-sent for a
  // dispatch or save); the class is dropped after the animation.
  function ucmdFlash(key, cls) {
    var node = ucmdNodes[key];
    if (!node) return;
    node.el.classList.remove("is-sent", "is-new");
    node.el.classList.add(cls);
    if (node.flashTimer) window.clearTimeout(node.flashTimer);
    node.flashTimer = window.setTimeout(function () {
      node.flashTimer = 0;
      node.el.classList.remove(cls);
    }, 1700);
  }
  function ucmdDrawerError(key, text) {
    var node = ucmdNodes[key], err = node && node.dw && node.dw.err;
    if (!err) return;
    err.textContent = text || "";
    err.hidden = !text;
  }
  function ucmdLabel(text, opt, tag) {
    var l = ucmdMk(tag || "span", "uc-lbl", text);
    if (opt) l.appendChild(ucmdMk("i", "", opt));
    return l;
  }

  // ---- row -----------------------------------------------------------------
  function ucmdCardSpec(c, key) {
    var src = c.source === "user" ? "user" : "agent";
    var open = ucmdDrawer && ucmdDrawer.key === key ? ucmdDrawer.kind : "";
    var inst = open === "inst", name = c.label || c.id, busy = !!ucmdBusy[key];
    var rt = wsT(inst ? "js.ucmd.run.inst.title" : "js.ucmd.run.title", name);
    var at = wsT(inst ? "js.ucmd.ask.inst.title" : "js.ucmd.ask.title", name);
    var kAttr = { "data-ucmd-key": key };
    return {
      key: key, id: c.id, source: src, badgeTone: src,
      badge: wsT(src === "user" ? "js.ucmd.source.user" : "js.ucmd.source.agent"),
      title: name, titleTooltip: c.description || name,
      cwd: c.cwd || "", metaTitle: c.cwd ? "cwd: " + c.cwd : "",
      promptMarker: { hidden: !c.prompt, title: c.prompt ? wsT("js.ucmd.prompt.saved", c.prompt) : "" },
      bodyTitle: wsT("js.ucmd.row.title"), bodyTabIndex: 0,
      ariaExpanded: inst ? "true" : "false", open: !!open,
      actions: [
        { id: "run", className: "ucmd-ibtn-run", hold: true, icon: "play", attrs: kAttr, disabled: busy, activeInst: inst, title: rt, ariaLabel: rt },
        { id: "ask", className: "ucmd-ibtn-ask", hold: true, icon: "ask", attrs: kAttr, disabled: busy, activeInst: inst, title: at, ariaLabel: at },
        { id: "more", className: "ucmd-ibtn-more", hold: false, icon: "more", attrs: kAttr, disabled: busy && ucmdBusy[key] === "save", ariaExpanded: open === "edit" ? "true" : "false", onClick: function () { ucmdOpenDrawer(key, "edit"); } }
      ]
    };
  }

  function ucmdBuildCard(c) {
    var key = ucmdKey(c);
    var card = WsUcmdCard.renderCard(ucmdCardSpec(c, key), {
      doc: doc, includeCwd: true,
      chevronIcon: typeof ucmdChevIcon === "function" ? ucmdChevIcon : null,
      promptIcon: typeof ucmdChatIcon === "function" ? ucmdChatIcon : null,
      icons: {
        play: typeof ucmdPlayIcon === "function" ? ucmdPlayIcon : null,
        ask: typeof ucmdAskIcon === "function" ? ucmdAskIcon : null,
        more: typeof ucmdMoreIcon === "function" ? ucmdMoreIcon : null
      },
      // The whole row body is the Instance Mode toggle (click, Enter, Space).
      onActivate: function () { ucmdOpenDrawer(key, "inst"); }
    });
    return {
      key: key, card: card, el: card.el, dw: null, flashTimer: 0,
      body: card.body, srcEl: card.srcEl, titleEl: card.titleEl, cwdEl: card.cwdEl, pmark: card.pmark,
      runBtn: card.buttons.run, askBtn: card.buttons.ask, moreBtn: card.buttons.more
    };
  }

  function ucmdSetText(el, text) {
    if (el.textContent !== text) el.textContent = text;
  }

  function ucmdUpdateCard(node, c) {
    var key = node.key;
    WsUcmdCard.updateCard(node.card, ucmdCardSpec(c, key));
    if (node.dw && node.dw.kind === "inst") ucmdSyncInst(node, c);
    ucmdSyncDirty(key);
  }

  // ucmdSyncDirty marks the [⋯] button (and an open Permanent Edit drawer's
  // footer) with the command's unsaved Permanent Edit draft.
  function ucmdSyncDirty(key) {
    var c = ucmdByKey[key], node = ucmdNodes[key];
    if (!c || !node) return;
    var dirty = ucmdEffective(c).saveDirty;
    node.el.classList.toggle("is-dirty", dirty);
    node.moreBtn.classList.toggle("has-dirty", dirty);
    var t = wsT(dirty ? "js.ucmd.more.dirty" : "js.ucmd.more.title");
    node.moreBtn.title = t;
    node.moreBtn.setAttribute("aria-label", t);
    if (node.dw && node.dw.kind === "edit") ucmdSyncEdit(node, c);
  }

  // ---- drawer open / close ---------------------------------------------------
  function ucmdOpenDrawer(key, kind) {
    var node = ucmdNodes[key], c = ucmdByKey[key];
    if (!node || !c) return;
    if (ucmdDrawer && ucmdDrawer.key === key && ucmdDrawer.kind === kind) {
      ucmdCloseDrawer(true);
      return;
    }
    ucmdCloseDrawer(false);
    ucmdDrawer = { key: key, kind: kind };
    if (kind === "inst") {
      var bl = ucmdEditorValue(c.line || "", true), bp = ucmdEditorValue(c.prompt || "", true);
      ucmdInst = { key: key, line: bl, prompt: bp, persist: false, baseLine: bl, basePrompt: bp };
    }
    node.dw = kind === "inst" ? ucmdBuildInst(node) : ucmdBuildEdit(node);
    node.dw.kind = kind;
    node.el.appendChild(node.dw.el);
    ucmdUpdateCard(node, c);
    node.dw.first.focus();
    if (typeof node.el.scrollIntoView === "function") node.el.scrollIntoView({ block: "nearest" });
    ucmdCheckHold();
    ucmdSyncHud();
  }
  // ucmdCloseDrawer folds the open drawer: an Instance Mode draft is dropped, a
  // Permanent Edit draft stays in ucmdDrafts (the [⋯] warning dot marks it).
  function ucmdCloseDrawer(refocus) {
    if (!ucmdDrawer) return;
    var key = ucmdDrawer.key, node = ucmdNodes[key];
    ucmdDrawer = null;
    ucmdInst = null;
    if (node) {
      if (node.dw && node.dw.el.parentNode) node.dw.el.parentNode.removeChild(node.dw.el);
      node.dw = null;
      if (ucmdByKey[key]) ucmdUpdateCard(node, ucmdByKey[key]);
      if (refocus) node.body.focus();
    }
    ucmdCheckHold();
    ucmdSyncHud();
  }

  // ---- Instance Mode drawer ----------------------------------------------------
  function ucmdBuildInst(node) {
    var key = node.key;
    var d = ucmdMk("div", "uc-drawer");
    d.setAttribute("data-kind", "inst");
    var dh = ucmdMk("div", "uc-dh");
    var pill = ucmdMk("span", "uc-pill inst");
    pill.setAttribute("data-pill", "");
    dh.appendChild(pill);
    dh.appendChild(ucmdMk("span", "", wsT("js.ucmd.inst.note")));
    d.appendChild(dh);

    var lf = ucmdMk("div", "uc-field");
    var lines = ucmdMk("span", "uc-lines");
    var ll = ucmdLabel(wsT("js.ucmd.form.line"));
    ll.appendChild(lines);
    lf.appendChild(ll);
    var codeIn = ucmdMk("textarea", "ucmd-inline-input is-cmd");
    codeIn.placeholder = wsT("js.ucmd.placeholder.cmd");
    codeIn.setAttribute("data-f", "line");
    var code = ucmdCodeEditor(codeIn);
    lf.appendChild(code.wrap);
    d.appendChild(lf);

    var pf = ucmdMk("label", "uc-field");
    pf.appendChild(ucmdLabel(wsT("js.ucmd.form.prompt"), wsT("js.ucmd.form.opt")));
    var prIn = ucmdMk("textarea", "ucmd-ta");
    prIn.rows = 2;
    prIn.placeholder = wsT("js.ucmd.placeholder.prompt");
    prIn.setAttribute("data-f", "prompt");
    pf.appendChild(prIn);
    d.appendChild(pf);

    // Shown only once the instance differs from the template.
    var meta = ucmdMk("div", "uc-meta");
    meta.hidden = true;
    var chkWrap = ucmdMk("label", "uc-chk");
    var chk = ucmdMk("input");
    chk.type = "checkbox";
    chk.setAttribute("data-f", "persist");
    chkWrap.appendChild(chk);
    chkWrap.appendChild(ucmdMk("span", "", wsT("js.ucmd.inst.persist")));
    var reset = ucmdMk("button", "uc-link", wsT("js.ucmd.inst.reset"));
    reset.type = "button";
    reset.setAttribute("data-act", "inst-reset");
    meta.appendChild(chkWrap);
    meta.appendChild(reset);
    d.appendChild(meta);

    var err = ucmdMk("div", "uc-err");
    err.setAttribute("role", "alert");
    err.hidden = true;
    d.appendChild(err);

    function sync() {
      var cur = ucmdByKey[key];
      if (cur) ucmdSyncDrawer(node, cur);
      ucmdCheckHold();
    }
    codeIn.addEventListener("input", function () {
      if (ucmdInst && ucmdInst.key === key) { ucmdInst.line = codeIn.value; sync(); }
    });
    prIn.addEventListener("input", function () {
      if (ucmdInst && ucmdInst.key === key) { ucmdInst.prompt = prIn.value; sync(); }
    });
    chk.addEventListener("change", function () {
      if (ucmdInst && ucmdInst.key === key) { ucmdInst.persist = !!chk.checked; sync(); }
    });
    reset.addEventListener("click", function () {
      var cur = ucmdByKey[key];
      if (!cur || !ucmdInst || ucmdInst.key !== key) return;
      ucmdInst.line = ucmdEditorValue(cur.line || "", true);
      ucmdInst.prompt = ucmdEditorValue(cur.prompt || "", true);
      ucmdInst.persist = false;
      sync();
    });
    return { el: d, first: codeIn, pill: pill, lines: lines, codeIn: codeIn, code: code, prIn: prIn, meta: meta, chk: chk, err: err };
  }

  // ucmdInstFollow keeps an untouched instance field in step with its template:
  // when the stored line or prompt changes under an open drawer (the agent
  // re-registered it, or a persisted run saved it) a field the user has not
  // edited adopts the new value instead of showing up as a phantom edit.
  function ucmdInstFollow(c) {
    var a = ucmdInst;
    if (!a || a.key !== ucmdKey(c)) return;
    var sl = ucmdEditorValue(c.line || "", true), sp = ucmdEditorValue(c.prompt || "", true);
    if (a.baseLine !== sl) {
      if (a.line === a.baseLine) a.line = sl;
      a.baseLine = sl;
    }
    if (a.basePrompt !== sp) {
      if (a.prompt === a.basePrompt) a.prompt = sp;
      a.basePrompt = sp;
    }
  }

  function ucmdSyncInst(node, c) {
    ucmdInstFollow(c);
    var dw = node.dw, ie = ucmdInstEff(c);
    if (ucmdInst && !ie.dirty) ucmdInst.persist = false;
    var persist = !!(ucmdInst && ucmdInst.persist);
    if (dw.codeIn.value !== ie.line) dw.codeIn.value = ie.line;
    ucmdCodePaint(dw.code);
    if (dw.prIn.value !== ie.prompt) dw.prIn.value = ie.prompt;
    ucmdSetText(dw.lines, wsTn("js.ucmd.ed.meta", ucmdLineCount(ie.line)));
    dw.code.wrap.classList.toggle("is-changed", ie.lineDirty);
    dw.prIn.classList.toggle("is-changed", ie.prDirty);
    dw.meta.hidden = !ie.dirty;
    if (dw.chk.checked !== persist) dw.chk.checked = persist;
    ucmdSetText(dw.pill, wsT(persist ? "js.ucmd.inst.badge.persist" : "js.ucmd.inst.badge"));
    dw.pill.classList.toggle("is-persist", persist);
  }

  // ---- Permanent Edit / Delete drawer -------------------------------------------
  function ucmdBuildEdit(node) {
    var key = node.key;
    var d = ucmdMk("div", "uc-drawer");
    d.setAttribute("data-kind", "edit");
    var dh = ucmdMk("div", "uc-dh");
    dh.appendChild(ucmdMk("span", "uc-pill edit", wsT("js.ucmd.edit.badge")));
    dh.appendChild(ucmdMk("span", "", wsT("js.ucmd.edit.note")));
    d.appendChild(dh);

    var opt = wsT("js.ucmd.form.opt");
    function input(field, mono, ph, max) {
      var i = ucmdMk("input", "ucmd-input" + (mono ? " mono" : ""));
      i.type = "text";
      i.maxLength = max;
      i.autocomplete = "off";
      i.spellcheck = false;
      i.placeholder = ph || "";
      i.setAttribute("data-f", field);
      i.addEventListener("input", function () { ucmdEdit(key, field, i.value, false); });
      i.addEventListener("keydown", function (ev) {
        if (ev.key !== "Enter" || ev.isComposing) return;
        ev.preventDefault();
        var cur = ucmdByKey[key];
        if (cur && ucmdEffective(cur).saveDirty) saveBtn.focus();
        else i.blur();
      });
      return i;
    }
    var grid = ucmdMk("div", "uc-grid2");
    var labelF = ucmdMk("label", "uc-field");
    labelF.appendChild(ucmdLabel(wsT("js.ucmd.form.label")));
    var labelIn = input("label", false, "", 80);
    labelF.appendChild(labelIn);
    var cwdF = ucmdMk("label", "uc-field");
    cwdF.appendChild(ucmdLabel(wsT("js.ucmd.form.cwd"), opt));
    var cwdIn = input("cwd", true, wsT("js.ucmd.form.cwd.ph"), 512);
    cwdF.appendChild(cwdIn);
    grid.appendChild(labelF);
    grid.appendChild(cwdF);
    d.appendChild(grid);

    var descF = ucmdMk("label", "uc-field");
    descF.appendChild(ucmdLabel(wsT("js.ucmd.edit.desc"), opt + " · " + wsT("js.ucmd.edit.desc.hint")));
    var descIn = input("description", false, wsT("js.ucmd.edit.desc.ph"), 256);
    descF.appendChild(descIn);
    d.appendChild(descF);

    var lf = ucmdMk("div", "uc-field");
    var lines = ucmdMk("span", "uc-lines");
    var ll = ucmdLabel(wsT("js.ucmd.form.line"));
    ll.appendChild(lines);
    lf.appendChild(ll);
    var codeIn = ucmdMk("textarea", "ucmd-inline-input is-cmd");
    codeIn.placeholder = wsT("js.ucmd.placeholder.cmd");
    codeIn.setAttribute("data-f", "line");
    var code = ucmdCodeEditor(codeIn);
    codeIn.addEventListener("input", function () { ucmdEdit(key, "line", codeIn.value, true); });
    lf.appendChild(code.wrap);
    d.appendChild(lf);

    var pf = ucmdMk("label", "uc-field");
    pf.appendChild(ucmdLabel(wsT("js.ucmd.form.prompt"), opt + " · " + wsT("js.ucmd.edit.prompt.hint")));
    var prIn = ucmdMk("textarea", "ucmd-ta");
    prIn.rows = 2;
    prIn.placeholder = wsT("js.ucmd.placeholder.prompt");
    prIn.setAttribute("data-f", "prompt");
    prIn.addEventListener("input", function () { ucmdEdit(key, "prompt", prIn.value, true); });
    pf.appendChild(prIn);
    d.appendChild(pf);

    var err = ucmdMk("div", "uc-err");
    err.setAttribute("role", "alert");
    err.hidden = true;
    d.appendChild(err);

    var foot = ucmdMk("div", "uc-foot");
    var delBtn = ucmdMk("button", "uc-tbtn del is-hold");
    delBtn.type = "button";
    delBtn.setAttribute("data-act", "del");
    delBtn.setAttribute("data-ucmd-key", key);
    var delIco = ucmdMk("span");
    delIco.appendChild(ucmdDelIcon());
    var delLab = ucmdMk("span", "uc-lab");
    delLab.appendChild(ucmdMk("span", "when-idle", wsT("js.ucmd.edit.delete")));
    delLab.appendChild(ucmdMk("span", "when-ready", wsT("js.ucmd.edit.delete.ready")));
    delBtn.appendChild(delIco);
    delBtn.appendChild(delLab);
    var tag = ucmdMk("span", "uc-dirtytag", "● " + wsT("js.ucmd.edit.dirty"));
    tag.hidden = true;
    var grow = ucmdMk("span", "uc-grow");
    var closeBtn = ucmdMk("button", "uc-btn uc-btn-quiet", wsT("js.ucmd.close"));
    closeBtn.type = "button";
    closeBtn.setAttribute("data-act", "close-drawer");
    closeBtn.addEventListener("click", function () { ucmdCloseDrawer(true); });
    var revBtn = ucmdMk("button", "uc-btn warn");
    revBtn.type = "button";
    revBtn.setAttribute("data-act", "revert");
    revBtn.disabled = true;
    revBtn.appendChild(ucmdUndoIcon());
    revBtn.appendChild(ucmdText(wsT("js.ucmd.edit.revert")));
    revBtn.addEventListener("click", function () {
      var cur = ucmdByKey[key];
      if (!cur) return;
      delete ucmdDrafts[key];
      ucmdDrawerError(key, "");
      ucmdUpdateCard(node, cur);
      ucmdCheckHold();
    });
    var saveBtn = ucmdMk("button", "uc-btn green");
    saveBtn.type = "button";
    saveBtn.setAttribute("data-act", "save");
    saveBtn.disabled = true;
    saveBtn.appendChild(ucmdSaveIcon());
    saveBtn.appendChild(ucmdText(wsT("js.ucmd.form.save")));
    saveBtn.addEventListener("click", function () {
      var cur = ucmdByKey[key];
      if (cur) ucmdSave(cur);
    });
    foot.appendChild(delBtn);
    foot.appendChild(tag);
    foot.appendChild(grow);
    foot.appendChild(closeBtn);
    foot.appendChild(revBtn);
    foot.appendChild(saveBtn);
    d.appendChild(foot);
    return {
      el: d, first: labelIn, err: err, lines: lines, code: code, codeIn: codeIn, prIn: prIn, tag: tag,
      inputs: { label: labelIn, cwd: cwdIn, description: descIn, line: codeIn, prompt: prIn },
      delBtn: delBtn, revBtn: revBtn, saveBtn: saveBtn
    };
  }

  function ucmdSyncEdit(node, c) {
    var dw = node.dw, eff = ucmdEffective(c), key = node.key;
    var saving = ucmdBusy[key] === "save", busy = !!ucmdBusy[key];
    UCMD_FIELDS.forEach(function (f) {
      var inp = dw.inputs[f], multi = f === "line" || f === "prompt";
      // A draft is shown verbatim (it came from the editor); an untouched field
      // shows its normalized stored value.
      var target = eff[f + "Dirty"] ? eff[f] : ucmdEditorValue(eff[f], multi);
      if (inp.value !== target) inp.value = target;
      inp.readOnly = saving;
      (f === "line" ? dw.code.wrap : inp).classList.toggle("is-changed", eff[f + "Dirty"]);
    });
    ucmdCodePaint(dw.code);
    ucmdSetText(dw.lines, wsTn("js.ucmd.ed.meta", ucmdLineCount(dw.codeIn.value)));
    dw.saveBtn.disabled = busy || !eff.saveDirty;
    dw.revBtn.disabled = saving || !eff.saveDirty;
    dw.delBtn.disabled = busy;
    var dt = wsT("js.ucmd.remove", c.label || c.id);
    dw.delBtn.title = dt;
    dw.delBtn.setAttribute("aria-label", dt);
    dw.tag.hidden = !eff.saveDirty;
  }

  function ucmdSyncDrawer(node, c) {
    if (node.dw.kind === "inst") ucmdSyncInst(node, c);
    else ucmdSyncEdit(node, c);
  }
