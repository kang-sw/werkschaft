  // Immutable tree inputs keep each nested row independent of its children.
  // Slots are private transport comments; materialization removes every slot
  // before inserting server markup. Live, formatted DOM is never a baseline.
  var TREE_SLOT = /<!--ws-tree-row-(\d+)-->/g;
  function treeRowKey(n) {
    if (n.matches("div.agent")) {
      var d = n.querySelector(":scope > details[data-key]");
      var k = d && d.getAttribute("data-key");
      return k && k.indexOf("agent-") === 0 && k.length > 6 ? k : null;
    }
    return n.matches("details.peer[data-peer]") && n.getAttribute("data-peer") ? "peer-" + n.getAttribute("data-peer") : null;
  }
  function treeSlot(i) { return "<!--ws-tree-row-" + i + "-->"; }
  function treeSlots(html) { return Array.from(html.matchAll(TREE_SLOT), function (m) { return +m[1]; }); }
  function treeInputFull(html) {
    if (typeof html !== "string" || html.indexOf("<!--ws-tree-row-") >= 0) return null;
    var box = doc.createElement("div"), rows = Object.create(null), order = [], parents = [];
    box.innerHTML = html;
    var nodes = q("div.agent, details.peer[data-peer]", box);
    if (nodes.some(function (n, i) {
      var key = treeRowKey(n), p = n.parentElement && n.parentElement.closest("div.agent, details.peer[data-peer]");
      if (!key || rows[key]) return true;
      order.push(key); parents.push(p ? nodes.indexOf(p) : -1); rows[key] = {};
      return false;
    })) return null;
    nodes.slice().reverse().forEach(function (n) {
      var i = nodes.indexOf(n);
      rows[order[i]] = { html: n.outerHTML, node: n };
      n.replaceWith(doc.createComment("ws-tree-row-" + i));
    });
    return { shell: box.innerHTML, order: order, parents: parents, rows: rows, shellNode: { node: box } };
  }
  function treeRowNode(html, key) {
    if (typeof html !== "string") return null;
    var box = doc.createElement("div"); box.innerHTML = html;
    var n = box.firstElementChild;
    return box.childNodes.length === 1 && n && treeRowKey(n) === key && !n.querySelector("div.agent, details.peer[data-peer]") ? n : null;
  }
  function keyedSame(a, b) { return a.length === b.length && a.every(function (v, i) { return v === b[i]; }); }
  function keyedInputPatch(base, ev, rowNode, validate) {
    if (!base || !ev || typeof ev.hash !== "string" || !Array.isArray(ev.order) || !keyedSame(base.order, ev.order) || !Array.isArray(ev.rows)) return null;
    var rows = Object.create(null), changed = Object.create(null);
    Object.keys(base.rows).forEach(function (key) { rows[key] = base.rows[key]; });
    if (ev.rows.some(function (r) {
      if (!r || typeof r.key !== "string" || !rows[r.key] || changed[r.key] || typeof r.hash !== "string") return true;
      var n = rowNode(r.html, r.key);
      if (!n || (validate && !validate(n, r.key))) return true;
      changed[r.key] = true; rows[r.key] = { html: n.outerHTML, node: n };
      return false;
    })) return null;
    var next = { shell: base.shell, order: base.order, rows: rows, shellNode: base.shellNode };
    if (base.parents) next.parents = base.parents;
    return next;
  }
  function keyedInputHTML(input, slot, recursive) {
    if (typeof input === "string") return input;
    function fill(html) {
      return html.replace(slot, function (_, i) {
        var row = input.rows[input.order[+i]].html;
        return recursive ? fill(row) : row;
      });
    }
    return fill(input.shell);
  }
  function treeInputPatch(base, ev) { return treeInputDelta(base, ev); }
  function treeInputHTML(input) { return keyedInputHTML(input, TREE_SLOT, true); }
  // Validate every replacement before touching the live tree. Moving retained
  // children into a changed parent's slots preserves their node identities,
  // disclosure state, spinner and focus, even across simultaneous row changes.
  function mergeTreeRows(root, previous, next) {
    if (!previous || !next || previous.shell !== next.shell || !keyedSame(previous.order, next.order) || !keyedSame(previous.parents, next.parents)) return null;
    var nodes = q("div.agent, details.peer[data-peer]", root), live = Object.create(null), updates = Object.create(null), inserted = [];
    if (nodes.length !== previous.order.length || nodes.some(function (n, i) {
      var key = treeRowKey(n), p = n.parentElement && n.parentElement.closest("div.agent, details.peer[data-peer]");
      if (key !== previous.order[i] || (p ? nodes.indexOf(p) : -1) !== previous.parents[i]) return true;
      live[key] = n; return false;
    })) return null;
    if (next.order.some(function (key) {
      if (previous.rows[key].html === next.rows[key].html) return false;
      var n = keyedRowTake(next.rows[key], key, treeRowNode);
      if (!n || !keyedSame(treeSlots(n.outerHTML), treeSlots(previous.rows[key].html))) return true;
      updates[key] = n; return false;
    })) return null;
    next.order.slice().reverse().forEach(function (key) {
      var n = updates[key];
      if (!n) return;
      var walk = doc.createTreeWalker(n, 128), slots = [], slot;
      while ((slot = walk.nextNode())) if (/^ws-tree-row-\d+$/.test(slot.data)) slots.push(slot);
      slots.forEach(function (s) { s.replaceWith(live[next.order[+s.data.slice(12)]]); });
      live[key].replaceWith(n); live[key] = n; inserted.push(n);
    });
    return inserted;
  }

  // Panel transport rows are the existing top-level cards, not the nested
  // agenda disclosures. Canonical inputs never include reader folds, formatted
  // times, drawer styles or scroll offsets from the live DOM.
  var PANEL_SLOT = /<!--ws-panel-row-(\d+)-->/g;
  function panelRowKey(n) { return n.matches("details.panel") && /^p-.+/.test(n.id) ? n.id : null; }
  function panelInputFull(html) {
    if (typeof html !== "string" || html.indexOf("<!--ws-panel-row-") >= 0) return null;
    var box = doc.createElement("div"), rows = Object.create(null), order = [];
    box.innerHTML = html;
    if (Array.from(box.childNodes).some(function (n) { return n.nodeType !== 1 && n.nodeType !== 8 && (n.nodeType !== 3 || n.textContent.trim()); })) return null;
    if (Array.from(box.children).some(function (n) {
      var key = panelRowKey(n);
      if (!key || rows[key] || n.querySelector(".panel")) return true;
      rows[key] = { html: n.outerHTML, node: n }; order.push(key);
      n.replaceWith(doc.createComment("ws-panel-row-" + (order.length - 1)));
      return false;
    })) return null;
    return { shell: box.innerHTML, order: order, rows: rows, shellNode: { node: box } };
  }
  function panelRowNode(html, key) {
    if (typeof html !== "string" || html.indexOf("<!--ws-panel-row-") >= 0) return null;
    var box = doc.createElement("div"); box.innerHTML = html;
    var n = box.firstElementChild;
    return box.childNodes.length === 1 && n && panelRowKey(n) === key && !n.querySelector(".panel") ? n : null;
  }
  function panelInputPatch(base, ev) { return keyedInputPatch(base, ev, panelRowNode); }
  function panelInputHTML(input) { return keyedInputHTML(input, PANEL_SLOT); }
  function mergePanelRows(root, previous, next) {
    if (!previous || !next || previous.shell !== next.shell || !keyedSame(previous.order, next.order)) return null;
    var live = Object.create(null), updates = [], nodes = Array.from(root.children);
    if (nodes.length !== previous.order.length || nodes.some(function (n, i) {
      var key = panelRowKey(n);
      if (key !== previous.order[i]) return true;
      live[key] = n; return false;
    })) return null;
    if (next.order.some(function (key) {
      if (previous.rows[key].html === next.rows[key].html) return false;
      var n = keyedRowTake(next.rows[key], key, panelRowNode);
      if (!n) return true;
      updates.push(n); return false;
    })) return null;
    updates.forEach(function (n) { live[n.id].replaceWith(n); });
    return updates;
  }
  // Cards are themselves scrollers on wide screens. Preserve their offsets
  // after a panels swap lays out replacements, and remap a changed card's focused
  // keyed disclosure without touching an unchanged card's content/frame nodes.
  function panelReaderState(root) {
    var active = doc.activeElement, focus = null;
    if (active && root.contains(active)) {
      var card = active.closest("details.panel"), anchor = active.closest("[data-key]") || card, path = [], n = active;
      if (card && anchor) {
        while (n !== anchor) { path.unshift(Array.prototype.indexOf.call(n.parentElement.children, n)); n = n.parentElement; }
        focus = { old: active, card: card.id, key: anchor.getAttribute("data-key"), path: path, tag: active.tagName, href: active.getAttribute("href") };
      }
    }
    return { cards: Array.from(root.children).map(function (n) { return { key: n.id, top: n.scrollTop, left: n.scrollLeft }; }), focus: focus };
  }
  function restorePanelReader(root, state) {
    var cards = Array.from(root.children);
    state.cards.forEach(function (s) { var n = cards.find(function (c) { return c.id === s.key; }); if (n) { n.scrollTop = s.top; n.scrollLeft = s.left; } });
    var f = state.focus;
    if (!f || f.old.isConnected) return;
    var card = cards.find(function (c) { return c.id === f.card; }), n = card;
    if (card && f.key) n = q("[data-key]", card).find(function (d) { return d.getAttribute("data-key") === f.key; });
    f.path.forEach(function (i) { n = n && n.children[i]; });
    if (n && n.tagName === f.tag && n.getAttribute("href") === f.href) n.focus({ preventScroll: true });
  }

  // Baselines advance per message; only installation in the live regions waits.
  var pendingRegions = new Map(), pendingRegionFrame = 0, pendingRegionScheduled = false;
  function holdPendingRegions() {
    var pending = pendingRegions;
    pendingRegions = new Map();
    pendingRegionFrame++;
    pendingRegionScheduled = false;
    var held = hiddenRegions;
    hiddenRegions = {};
    pending.forEach(function (ev, name) {
      if (name === "board" && ev.forced && held.board) held.board.forced = true;
      if (!Object.prototype.hasOwnProperty.call(held, name)) {
        hiddenRegions[name] = { hash: ev.hash, html: ev.html };
        if (name === "board" && ev.forced) hiddenRegions[name].forced = true;
        tlHold(name, ev.hash, ev.html);
      }
    });
    Object.keys(held).forEach(function (name) { hiddenRegions[name] = held[name]; });
  }
  // --- disabled harness warnings on session badges ---------------------------
  // wsApplyDisabledHarnessBadges is the hook dashboard-lead-permissions.js
  // calls after a policy change. It decorates existing .hb[data-h] badges
  // (the current composer emblem and historic rail, hover, tree and HUD
  // rows) in place and restores their original attributes on re-enable.
  // Passing a root scopes the scan to one badge or one changed region;
  // stream applies only rescan the badge-bearing regions they replaced.
  function wsDisabledHarnessBadgeName(name) {
    var key = String(name == null ? "" : name).trim().toLowerCase();
    if (key === "pi") key = "werk";
    return key;
  }
  function wsRestoreDisabledHarnessBadge(el) {
    if (!el) return false;
    var was = el.getAttribute("data-harness-disabled") === "1";
    if (!was && el.getAttribute("data-ws-badge-orig") !== "1") return false;
    el.removeAttribute("data-harness-disabled");
    el.classList.remove("hb-disabled");
    el.classList.remove("is-disabled");
    if (el.hasAttribute("data-ws-orig-title")) el.setAttribute("title", el.getAttribute("data-ws-orig-title"));
    else el.removeAttribute("title");
    if (el.hasAttribute("data-ws-orig-aria")) el.setAttribute("aria-label", el.getAttribute("data-ws-orig-aria"));
    else el.removeAttribute("aria-label");
    el.removeAttribute("data-ws-orig-title");
    el.removeAttribute("data-ws-orig-aria");
    el.removeAttribute("data-ws-badge-orig");
    return true;
  }
  function wsApplyDisabledHarnessBadges(root) {
    if (typeof wsDisabledHarness !== "function") return 0;
    var scope = root && typeof root.querySelectorAll === "function" ? root : null;
    var host = scope || (typeof doc !== "undefined" && doc && doc.querySelectorAll ? doc :
      (typeof document !== "undefined" && document && document.querySelectorAll ? document : null));
    if (!host) return 0;
    var badges = [];
    if (scope && typeof scope.hasAttribute === "function" && scope.hasAttribute("data-h") &&
        (!scope.classList || !scope.classList.contains("region"))) badges.push(scope);
    var found = host.querySelectorAll(".hb[data-h]");
    for (var j = 0; j < found.length; j++) if (found[j] !== scope) badges.push(found[j]);
    var marked = 0;
    for (var i = 0; i < badges.length; i++) {
      var el = badges[i];
      var disabled = !!wsDisabledHarness(el.getAttribute("data-h"));
      var was = el.getAttribute("data-harness-disabled") === "1";
      if (disabled) {
        marked++;
        if (!was && el.getAttribute("data-ws-badge-orig") !== "1") {
          el.setAttribute("data-ws-badge-orig", "1");
          if (el.hasAttribute("title")) el.setAttribute("data-ws-orig-title", el.getAttribute("title"));
          if (el.hasAttribute("aria-label")) el.setAttribute("data-ws-orig-aria", el.getAttribute("aria-label"));
        }
        if (el.getAttribute("data-harness-disabled") !== "1") el.setAttribute("data-harness-disabled", "1");
        if (!el.classList.contains("hb-disabled")) el.classList.add("hb-disabled");
        if (!el.classList.contains("is-disabled")) el.classList.add("is-disabled");
        var label = wsDisabledHarnessBadgeName(el.getAttribute("data-h"));
        var warning = typeof wsT === "function" ? wsT("js.hb.disabled.title", label) : label + " disabled";
        if (el.getAttribute("title") !== warning) el.setAttribute("title", warning);
        if (el.getAttribute("aria-hidden") !== "true" && el.getAttribute("aria-label") !== warning) {
          el.setAttribute("aria-label", warning);
        }
      } else if (was || el.getAttribute("data-ws-badge-orig") === "1") {
        wsRestoreDisabledHarnessBadge(el);
      }
    }
    return marked;
  }
  var WS_BADGE_REGIONS = { tree: 1, rail: 1 };
  function wsApplyDisabledHarnessBadgesInUpdates(updates) {
    if (typeof wsDisabledHarness !== "function") return;
    if (typeof wsDisabledHarnessNames === "function" && !wsDisabledHarnessNames().length) return;
    var get = typeof region === "function" ? region :
      (typeof doc !== "undefined" && doc && typeof doc.getElementById === "function" ? function (name) { return doc.getElementById("r-" + name); } : null);
    if (!get) return;
    (updates || []).forEach(function (ev) {
      if (!ev || !WS_BADGE_REGIONS[ev.name]) return;
      var el = get(ev.name);
      if (el) wsApplyDisabledHarnessBadges(el);
    });
  }
  function wsSnapshotDisabledHarnessNames(v) {
    var entries = v && Array.isArray(v.entries) ? v.entries : null;
    var entry = null;
    if (entries) {
      for (var i = 0; i < entries.length; i++) {
        if (entries[i] && entries[i].key === "agent.disabled_harnesses") { entry = entries[i]; break; }
      }
    }
    var raw;
    if (entry) raw = entry.value;
    else if (v && Array.isArray(v.disabled_harnesses)) raw = v.disabled_harnesses;
    else return null;
    if (raw && typeof raw === "object" && !Array.isArray(raw)) raw = raw.value;
    var parts = Array.isArray(raw) ? raw : String(raw == null ? "" : raw).split(",");
    var out = [];
    for (var j = 0; j < parts.length; j++) {
      var name = String(parts[j] == null ? "" : parts[j]).trim().toLowerCase();
      if (name && out.indexOf(name) < 0) out.push(name);
    }
    return out;
  }
  // A cold page has server-rendered badges but no account event yet. Read
  // the global config snapshot once (the low-cost config route, no model or
  // provider listing and no refresh/poll loop) so existing sessions warn
  // immediately; later account changes arrive through ws-account-changed.
  // The bootstrap never advances the lead-choices generation: an in-flight
  // leadChoices request stays live, while a newer one makes this reply stale.
  var wsBadgeBootstrapStarted = false;
  function wsBootstrapDisabledHarnessBadges() {
    if (typeof wsDisabledHarnessNames !== "function" || wsDisabledHarnessNames().length) wsApplyDisabledHarnessBadges();
    if (wsBadgeBootstrapStarted) return;
    if (typeof window.wsIsLocalViewer !== "function" || !window.wsIsLocalViewer(doc)) return;
    wsBadgeBootstrapStarted = true;
    if (typeof tkFetch !== "function") return;
    var accountGen = typeof supChoicesGen === "number" ? supChoicesGen : 0;
    var policyGen = typeof wsHarnessPolicyGen === "function" ? wsHarnessPolicyGen() : undefined;
    var hasChoicesGen = typeof supLeadChoicesGen === "number";
    var requestGen = hasChoicesGen ? supLeadChoicesGen : 0;
    tkFetch("/api/config/snapshot?scope=global", undefined, function (status, v) {
      if (!wsChoiceFresh(accountGen, policyGen) || (hasChoicesGen && requestGen !== supLeadChoicesGen)) return;
      if (status === 200 && v) {
        var names = wsSnapshotDisabledHarnessNames(v);
        if (names && typeof wsAdoptChoicesDisabled === "function") wsAdoptChoicesDisabled({ disabled_harnesses: names }, policyGen);
      }
      wsApplyDisabledHarnessBadges();
    });
  }
  function flushRegionApplies(paced) {
    // Invalidates an already queued callback, including across hide/show.
    pendingRegionFrame++;
    pendingRegionScheduled = false;
    if (typeof assetsSkewed !== "undefined" && assetsSkewed) {
      pendingRegions.clear();
      return;
    }
    if (pageHidden()) { holdPendingRegions(); return; }
    // Explicit flushes are synchronous barriers (mode, reconnect and DOM
    // consumers). Reveal and stream bursts take just the oldest region per
    // frame. Leave the rest unprepared for coalescing, hide and reset.
    if (!pendingRegions.size) return;
    var updates = paced ? [pendingRegions.values().next().value] : Array.from(pendingRegions.values());
    updates.forEach(function (ev) { pendingRegions.delete(ev.name); });
    applyRegions(updates);
    wsApplyDisabledHarnessBadgesInUpdates(updates);
    if (pendingRegions.size) scheduleRegionApply();
  }
  function queueRegionApply(ev, immediate) {
    if (typeof assetsSkewed !== "undefined" && assetsSkewed) return;
    // Manual board refresh belongs to the newest queued input until staging,
    // even when a delta or another full replaces the first response.
    if (ev.name === "board") {
      var previous = pendingRegions.get("board");
      if (ev.forced || ev.html?.forced || previous?.forced) {
        ev.forced = true;
        if (ev.html && typeof ev.html === "object") ev.html.forced = true;
      }
    }
    pendingRegions.delete(ev.name);
    pendingRegions.set(ev.name, ev);
    if (immediate && pendingRegions.size === 1) flushRegionApplies();
    else scheduleRegionApply();
  }
  function scheduleRegionApply() {
    if (pendingRegionScheduled) return;
    pendingRegionScheduled = true;
    var token = ++pendingRegionFrame;
    sessionRaf(function () {
      if (pendingRegionFrame !== token) return;
      flushRegionApplies(true);
    }, "flushRegionApplies");
  }
  function pendingVisibility() { if (pageHidden()) holdPendingRegions(); }
  doc.addEventListener("visibilitychange", pendingVisibility);
  doc.addEventListener("ws-page-visibility", pendingVisibility);
  onSessionReset(function () { streamConnected = false; streamBaselines = Object.create(null); pendingRegions.clear(); pendingRegionFrame++; pendingRegionScheduled = false; if (typeof stopPendingAssetsReload === "function") stopPendingAssetsReload(); });

