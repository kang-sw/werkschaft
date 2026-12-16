  function hydrateWbUpdateChip(chip, id, state) {
    if (!state) {
      if (chip.classList.contains("wbupdate-cap")) {
        var wrap = chip.parentNode;
        chip.className = "wbupdate-item-id";
        chip.removeAttribute("title");
        chip.textContent = "(" + id + ")";
        if (wrap && wrap.classList && wrap.classList.contains("wbupdate-qitem") && wrap.parentNode) {
          wrap.parentNode.insertBefore(chip, wrap);
          wrap.parentNode.removeChild(wrap);
        }
      }
      return false;
    }
    chip.setAttribute("data-wb-item-id", id);
    var wrap = chip.parentNode;
    if (!wrap || !wrap.classList || !wrap.classList.contains("wbupdate-qitem")) {
      wrap = doc.createElement("div");
      wrap.className = "wbupdate-qitem";
      wrap.setAttribute("data-wb-qitem", id);
      if (chip.parentNode) chip.parentNode.insertBefore(wrap, chip);
      wrap.appendChild(chip);
    }
    if (wrap.getAttribute("data-wb-state") !== state.state) wrap.setAttribute("data-wb-state", state.state);
    var pickText = state.state === "staged" && state.pick ? String(state.pick) : "";
    if (pickText) {
      if (wrap.getAttribute("data-wb-empty") !== "1") wrap.setAttribute("data-wb-empty", "1");
    } else if (wrap.hasAttribute("data-wb-empty")) {
      wrap.removeAttribute("data-wb-empty");
    }

    var wantClass = "wbupdate-item-id wbupdate-cap wbupdate-cls-" + state.cls;
    if (chip.className !== wantClass) chip.className = wantClass;
    var tip = "(" + id + ")" + (state.title ? " " + state.title : "") + (state.text ? "\n" + state.text : "");
    if (chip.getAttribute("title") !== tip) chip.setAttribute("title", tip);

    var idEl = chip.querySelector(".wbupdate-cap-id");
    var clsEl = chip.querySelector(".wbupdate-cap-cls");
    var ttlEl = chip.querySelector(".wbupdate-cap-ttl");
    var valEl = chip.querySelector(".wbupdate-cap-val");
    var arrEl = chip.querySelector(".wbupdate-cap-arr");
    var markEl = chip.querySelector(".wbupdate-cap-mark");
    if (!idEl || !clsEl || !ttlEl) {
      chip.textContent = "";
      idEl = doc.createElement("span"); idEl.className = "wbupdate-cap-id";
      clsEl = doc.createElement("span"); clsEl.className = "wbupdate-cap-cls";
      ttlEl = doc.createElement("span"); ttlEl.className = "wbupdate-cap-ttl";
      chip.appendChild(idEl);
      chip.appendChild(clsEl);
      chip.appendChild(ttlEl);
      valEl = null;
      markEl = null;
      if (chip.tagName === "A") {
        arrEl = doc.createElement("span");
        arrEl.className = "wbupdate-cap-arr";
        arrEl.setAttribute("aria-hidden", "true");
        arrEl.textContent = "↗";
        chip.appendChild(arrEl);
      }
    }
    if (!markEl) {
      markEl = doc.createElement("span");
      markEl.className = "wbupdate-cap-mark";
      markEl.setAttribute("aria-hidden", "true");
      markEl.innerHTML = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 8.5l3 3 6-7"/></svg>';
      chip.insertBefore(markEl, arrEl || null);
    }
    if (!valEl) {
      valEl = doc.createElement("span");
      valEl.className = "wbupdate-cap-val";
      chip.insertBefore(valEl, markEl);
    }
    var idText = "(" + id + ")";
    if (idEl.textContent !== idText) idEl.textContent = idText;
    var clsLabel = wsT(WB_QCAP_CLASSES[state.cls] || "js.wbupdate.cls.check");
    if (clsEl.textContent !== clsLabel) clsEl.textContent = clsLabel;
    if (ttlEl.textContent !== state.title) ttlEl.textContent = state.title;
    if (valEl.textContent !== pickText) valEl.textContent = pickText;
    if (pickText) {
      if (valEl.getAttribute("data-wb-pick") !== pickText) valEl.setAttribute("data-wb-pick", pickText);
    } else if (valEl.hasAttribute("data-wb-pick")) {
      valEl.removeAttribute("data-wb-pick");
    }

    var ans = wrap.querySelector(".wbupdate-ans");
    if (!ans) {
      ans = doc.createElement("span");
      ans.className = "wbupdate-ans";
      wrap.appendChild(ans);
    }
    var ansClass = "wbupdate-ans " + state.clsName;
    if (ans.className !== ansClass) ans.className = ansClass;
    if (ans.textContent !== state.text) ans.textContent = state.text;
    return true;
  }

  // wbUpdateHeld leaves a chip patch for a frozen docked or gallery panel
  // (dashboard-panel-freeze.js) to the panel's thaw, one per item id: the
  // thaw syncs that id again from the store as it stands then, without the
  // transient hints of the call that was held. wbUpdateGroupHeld does the
  // same for a full pass over a group (one hydrate of the whole panel).
  function wbUpdateHeld(el, id) {
    return typeof WsPanelFreeze !== "undefined" && WsPanelFreeze.defer(el, "wbupdate:" + id, function () { syncWbUpdateItems([id]); });
  }
  function wbUpdateGroupHeld(group) {
    var host = typeof WsPanelFreeze !== "undefined" ? WsPanelFreeze.panelOf(group) : null;
    return !!host && WsPanelFreeze.defer(host, "wbupdate:*", function () { hydrateWbUpdateItems(host); });
  }

  function hydrateWbUpdateGroup(group) {
    if (!group || wbUpdateGroupHeld(group)) return;
    var chips = q(".wbupdate-item-id", group), any = false;
    for (var i = 0; i < chips.length; i++) {
      var chip = chips[i], id = wbUpdateItemID(chip);
      if (!id) continue;
      if (hydrateWbUpdateChip(chip, id, readBoardQuestionState(id))) any = true;
    }
    group.classList.toggle("wbupdate-hydrated", any);
  }

  function hydrateWbUpdateItems(scope) {
    var rootEl = scope || entriesBox() || doc;
    if (!rootEl || !rootEl.querySelectorAll) return;
    var qApi = wbUpdateQueryBoard();
    if (qApi && qApi.beginPass) qApi.beginPass(region("board"));
    try {
      if (rootEl.matches && rootEl.matches(".wbupdate-items")) {
        hydrateWbUpdateGroup(rootEl);
        return;
      }
      q(".wbupdate-items", rootEl).forEach(hydrateWbUpdateGroup);
      q("template[data-history-gap]", rootEl).forEach(function (tpl) { hydrateWbUpdateItems(tpl.content); });
    } finally {
      if (qApi && qApi.endPass) qApi.endPass();
    }
  }

  // wbUpdateSyncSteps hydrates every chip under scope. hasTime, when given,
  // tells whether the caller's current slice may go on: the steps yield only
  // once it may not, and every resume advances past the group or chip it
  // stopped at. Without hasTime the whole scope is one slice. A slice shares
  // one query pass across groups and detached history, opened at its first
  // lookup and never retained across a yield.
  function* wbUpdateSyncSteps(scope, hasTime) {
    var pass = null;
    function index() {
      var api = pass ? null : wbUpdateQueryBoard();
      if (!api || !api.beginPass) return;
      api.beginPass(region("board"));
      pass = api;
    }
    function release() {
      var api = pass;
      pass = null;
      if (api && api.endPass) api.endPass();
    }
    function spent() {
      if (!hasTime || hasTime()) return false;
      release();
      return true;
    }
    function* walk(root) {
      if (!root || !root.querySelectorAll) return;
      var groups = root.matches && root.matches(".wbupdate-items") ? [root] : q(".wbupdate-items", root);
      for (var group of groups) {
        if (spent()) yield;
        if (wbUpdateGroupHeld(group)) continue;
        var any = false;
        for (var chip of q(".wbupdate-item-id", group)) {
          if (spent()) yield;
          var id = wbUpdateItemID(chip);
          if (!id) continue;
          index();
          if (hydrateWbUpdateChip(chip, id, readBoardQuestionState(id))) any = true;
        }
        group.classList.toggle("wbupdate-hydrated", any);
      }
      for (var tpl of q("template[data-history-gap]", root)) yield* walk(tpl.content);
    }
    try { yield* walk(scope || entriesBox() || doc); }
    finally { release(); }
  }

  function syncWbUpdateItems(ids, hints) {
    var batch = syncWbUpdateItems._batch;
    if (batch && batch.depth > 0) {
      if (!ids || !ids.length) {
        batch.all = true;
      } else if (!batch.all) {
        for (var bi = 0; bi < ids.length; bi++) {
          var bid = wbUpdateNormID(ids[bi]);
          if (!bid) continue;
          batch.ids[bid] = true;
          var bpad = bid.length < 2 ? "0" + bid : bid;
          var bhint = hints && (hints[bid] || hints[bpad] || hints[ids[bi]]);
          if (bhint) {
            if (!batch.hints) batch.hints = Object.create(null);
            var prevHint = batch.hints[bid];
            if (!prevHint) batch.hints[bid] = Object.assign({}, bhint);
            else {
              if (Object.prototype.hasOwnProperty.call(bhint, "openEl")) prevHint.openEl = bhint.openEl;
              if (Object.prototype.hasOwnProperty.call(bhint, "staged")) prevHint.staged = bhint.staged;
              if (!bhint.skipVirtual) prevHint.skipVirtual = false;
            }
          }
        }
      }
      return;
    }
    var box = entriesBox() || doc;
    if (!box || !box.querySelectorAll) return;
    var needPass = !ids || !ids.length;
    if (!needPass) {
      for (var pi = 0; pi < ids.length; pi++) {
        var pid = wbUpdateNormID(ids[pi]);
        if (!pid) continue;
        var ppad = pid.length < 2 ? "0" + pid : pid;
        var ph = hints && (hints[pid] || hints[ppad] || hints[ids[pi]]);
        var known = typeof wbUpdateItemStates !== "undefined" && wbUpdateItemStates && wbUpdateItemStates[pid];
        if (known && known.state === "settled") continue;
        if (!ph || !ph.skipVirtual) { needPass = true; break; }
      }
    }
    var qApi = needPass ? wbUpdateQueryBoard() : null;
    if (qApi && qApi.beginPass) qApi.beginPass(region("board"));
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convo", "syncWbUpdateItems") : null;
    try {
      if (!ids || !ids.length) {
        hydrateWbUpdateItems(box);
        return;
      }
      var seen = Object.create(null);
      for (var i = 0; i < ids.length; i++) {
        var id = wbUpdateNormID(ids[i]);
        if (!id || seen[id]) continue;
        seen[id] = true;
        var pad = id.length < 2 ? "0" + id : id;
        var sel = '.wbupdate-item-id[data-wb-item-id="' + id + '"], .wbupdate-item-id[data-wb-jump="item-' + id + '"]';
        if (pad !== id) sel += ', .wbupdate-item-id[data-wb-jump="item-' + pad + '"]';
        var targets = Array.prototype.slice.call(q(sel, box));
        q("template[data-history-gap]", box).forEach(function (tpl) {
          targets = targets.concat(Array.prototype.slice.call(q(sel, tpl.content)));
        });
        if (!targets.length) continue;
        var hint = hints && (hints[id] || hints[pad]), state, read = false;
        for (var j = 0; j < targets.length; j++) {
          if (wbUpdateHeld(targets[j], id)) continue;
          if (!read) {
            read = true;
            var meta = (!hint || !hint.fallbackMeta) ? (typeof wbUpdateChipMeta === "function" ? wbUpdateChipMeta(targets[j]) : null) : hint.fallbackMeta;
            var opts = hint ? Object.assign({}, hint, { fallbackMeta: meta }) : null;
            state = readBoardQuestionState(id, opts);
          }
          hydrateWbUpdateChip(targets[j], id, state);
          var grp = targets[j].closest(".wbupdate-items");
          if (grp) grp.classList.toggle("wbupdate-hydrated", !!grp.querySelector(".wbupdate-cap"));
        }
      }
    } finally {
      if (qApi && qApi.endPass) qApi.endPass();
      if (jTok) WsJank.end(jTok);
    }
  }

  function wbUpdateInvalidateVirtual(key) {
    var api = wbUpdateQueryBoard();
    if (api && api.invalidateVirtual) api.invalidateVirtual(key);
  }

  function wbUpdateBeginBatch() {
    var b = syncWbUpdateItems._batch;
    if (!b) b = syncWbUpdateItems._batch = { depth: 0, all: false, ids: Object.create(null), hints: null };
    b.depth++;
  }

  function wbUpdateEndBatch() {
    var b = syncWbUpdateItems._batch;
    if (!b || b.depth <= 0) return;
    b.depth--;
    if (b.depth > 0) return;
    var all = b.all, idMap = b.ids, batchHints = b.hints;
    b.all = false;
    b.ids = Object.create(null);
    b.hints = null;
    if (all) syncWbUpdateItems();
    else {
      var keys = Object.keys(idMap);
      if (keys.length) syncWbUpdateItems(keys, batchHints);
    }
  }

  function wbUpdateQueueSync(id, hint) {
    if (!id || id === "*") wbUpdatePendingAll = true;
    else {
      var norm = wbUpdateNormID(id);
      if (!norm) return;
      if (!wbUpdatePendingIds) wbUpdatePendingIds = Object.create(null);
      wbUpdatePendingIds[norm] = true;
      if (hint) {
        if (!wbUpdatePendingHints) wbUpdatePendingHints = Object.create(null);
        var prev = wbUpdatePendingHints[norm];
        if (!prev) wbUpdatePendingHints[norm] = hint;
        else if (!hint.skipVirtual) prev.skipVirtual = false;
      }
    }
    if (wbUpdateQueued) return;
    wbUpdateQueued = true;
    var epoch = wbUpdateEpoch;
    Promise.resolve().then(function () {
      if (epoch !== wbUpdateEpoch) return;
      wbUpdateQueued = false;
      var all = wbUpdatePendingAll, ids = wbUpdatePendingIds, hints = wbUpdatePendingHints;
      wbUpdatePendingAll = false;
      wbUpdatePendingIds = null;
      wbUpdatePendingHints = null;
      if (all) syncWbUpdateItems();
      else if (ids) syncWbUpdateItems(Object.keys(ids), hints);
    });
  }

  function wbUpdateNodeItemID(node) {
    if (!node || node.nodeType !== 1) return "";
    var host = node.closest ? node.closest("[data-id], [data-item]") : null;
    if (!host) return "";
    return wbUpdateNormID(host.getAttribute("data-id") || host.getAttribute("data-item") || "");
  }

  function watchWbUpdateBoard() {
    var b = region("board");
    if (!b || typeof MutationObserver !== "function") return;
    if (wbUpdateObserver && wbUpdateObservedBoard === b) return;
    if (wbUpdateObserver) wbUpdateObserver.disconnect();
    wbUpdateObservedBoard = b;
    wbUpdateObserver = new MutationObserver(function (list) {
      for (var i = 0; i < list.length; i++) {
        var m = list[i];
        if (m.type === "attributes") {
          var host = m.target.closest ? m.target.closest(".card[data-id], .arow[data-id], .ckrow[data-id]") : null;
          if (host) {
            var hid = wbUpdateNormID(host.getAttribute("data-id"));
            if (hid) wbUpdateQueueSync(hid);
            continue;
          }
          var aid = wbUpdateNodeItemID(m.target);
          if (aid) wbUpdateQueueSync(aid);
          continue;
        }
        if (m.type === "childList") {
          var chost = m.target.closest ? m.target.closest(".card[data-id], .arow[data-id], .ckrow[data-id]") : null;
          if (chost) {
            var cid = wbUpdateNormID(chost.getAttribute("data-id"));
            if (cid) wbUpdateQueueSync(cid);
            continue;
          }
          var tid = wbUpdateNodeItemID(m.target);
          if (tid) { wbUpdateQueueSync(tid); continue; }
          var scan = function (nodes) {
            for (var k = 0; k < nodes.length; k++) {
              var n = nodes[k];
              if (!n || n.nodeType !== 1) continue;
              if (n.matches && n.matches(".card[data-id], .arow[data-id], .ckrow[data-id], .ckrow[data-item], .wb-hitem[data-item], .sentmark")) {
                var nid = n.getAttribute("data-id") || n.getAttribute("data-item") || wbUpdateNodeItemID(n);
                wbUpdateQueueSync(nid || "*");
              } else if (n.querySelector && n.querySelector(".card[data-id], .arow[data-id], .ckrow[data-id], .ckrow[data-item], .wb-hitem[data-item], .sentmark")) {
                wbUpdateQueueSync("*");
                return true;
              }
            }
            return false;
          };
          if (scan(m.addedNodes) || scan(m.removedNodes)) return;
        }
      }
    });
    wbUpdateObserver.observe(b, {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: ["class", "aria-pressed", "data-no", "data-state", "data-item"]
    });
  }

  ["input", "change"].forEach(function (type) {
    doc.addEventListener(type, function (e) {
      var t = e.target;
      if (!t || !inBoard(t)) return;
      if (t.id === "ack-all") {
        var acks = boardQ(".arow[data-id]");
        for (var i = 0; i < acks.length; i++) {
          var aid = wbUpdateNormID(acks[i].getAttribute("data-id"));
          if (aid) wbUpdateQueueSync(aid);
        }
        return;
      }
      var host = t.closest ? t.closest(".card[data-id], .arow[data-id], .ckrow[data-id]") : null;
      if (host) {
        var hid = wbUpdateNormID(host.getAttribute("data-id"));
        if (hid) wbUpdateQueueSync(hid);
        return;
      }
      var id = wbUpdateNodeItemID(t);
      if (id) wbUpdateQueueSync(id);
    });
  });

  function initWbUpdateCards() {
    var initial = doc.getElementById("wb-item-states");
    if (initial && !wbUpdateItemStates) {
      try {
        var states = JSON.parse(initial.textContent || "{}");
        if (states) wbUpdateApplyItemStates({ reset: true, items: states });
      } catch (e) {}
    }
    watchWbUpdateBoard();
    hydrateWbUpdateItems(entriesBox() || doc);
  }
  window.WsWbUpdateCards = {
    hydrate: hydrateWbUpdateItems,
    sync: syncWbUpdateItems,
    init: initWbUpdateCards,
    invalidateVirtual: wbUpdateInvalidateVirtual,
    beginBatch: wbUpdateBeginBatch,
    endBatch: wbUpdateEndBatch
  };

