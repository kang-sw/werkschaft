(function () {
  // Canonical server inputs are independent of the live DOM (client marks,
  // optimistic layout and time formatting never become the delta baseline).
  // The server sends a full region whenever these inter-row slots change.
  var ROW_SLOT = "<!--ws-rail-row-->";
  // Weak owners retain strings only. Fold slots let keyed updates patch cold
  // history without creating nodes or traversing detached/template content.
  var hoverSources = new WeakMap();
  function sourceHTML(src) {
    if (src.html !== undefined) return src.html;
    return src.rows.map(function (html, i) { return src.shell[i] + html; }).join("") + src.shell[src.rows.length];
  }
  // Keep direct fold labels separate from companion signals and hover HTML.
  // A popup will materialize these rows only on demand.
  function storedLabel(row) {
    return row.querySelector(".drren")?.getAttribute("data-label") || "";
  }
  function* foldedLabels(owner) {
    for (var src of hoverSources.get(owner) || []) {
      if (src.cls !== "rended" || (src.kind !== "arch" && src.kind !== "del")) continue;
      for (var label of src.labels) if (label) yield label;
    }
  }
  // Rows held by cold folds, for readers that only need to know which session
  // sits where: ids come from the stored keys and no row is materialized.
  function foldedSessions(root) {
    var out = [];
    Array.prototype.forEach.call(root.querySelectorAll(".rsessions"), function (box) {
      (hoverSources.get(box) || []).forEach(function (src) {
        if (src.cls === "rended") src.keys.forEach(function (id) { out.push({ rid: id, box: box }); });
      });
    });
    return out;
  }
  function hoverStrip(root) {
    Array.prototype.forEach.call(root.querySelectorAll(".rended"), function (src) {
      // An outer fold owns its entire cold subtree.
      if (!root.contains(src)) return;
      var owner = src.parentNode, saved = hoverSources.get(owner) || [], keys = [], rows = [], hovers = [], labels = [];
      Array.prototype.forEach.call(src.querySelectorAll(".rs[data-rid]"), function (row) {
        keys.push(row.getAttribute("data-rid")); rows.push(row.outerHTML);
        var list = row.parentElement;
        labels.push(list.parentElement === src && list.classList.contains("rsessions") ? storedLabel(row) : null);
        var hover = row.querySelector(":scope > template.shp-source"); hovers.push(hover ? hover.outerHTML : null);
        row.replaceWith(root.ownerDocument.createComment("ws-rail-row"));
      });
      saved.push({ cls: "rended", kind: src.getAttribute("data-k"), keys: keys, rows: rows, hovers: hovers, labels: labels, shell: src.outerHTML.split(ROW_SLOT) });
      hoverSources.set(owner, saved); src.remove();
    });
    Array.prototype.forEach.call(root.querySelectorAll(".shp-source"), function (src) {
      var owner = src.parentNode, saved = hoverSources.get(owner) || [];
      saved.push({ cls: "shp-source", html: src.outerHTML });
      hoverSources.set(owner, saved); src.remove();
    });
  }
  function hoverRestore(owner, cls, kind) {
    var saved = hoverSources.get(owner) || [], kept = [];
    saved.forEach(function (src) {
      if (src.cls !== cls || kind && src.kind !== kind) { kept.push(src); return; }
      var box = owner.ownerDocument.createElement("div");
      box.innerHTML = sourceHTML(src);
      var node = box.firstElementChild;
      if (cls === "rended") hoverStrip(node);
      owner.appendChild(node);
    });
    if (kept.length) hoverSources.set(owner, kept); else hoverSources.delete(owner);
  }
  function hoverRows(root) {
    var rows = Object.create(null);
    Array.prototype.forEach.call(root.querySelectorAll(".rs[data-rid]"), function (n) { rows[n.getAttribute("data-rid")] = n; });
    Array.prototype.forEach.call(root.querySelectorAll(".rsessions"), function (box) {
      (hoverSources.get(box) || []).forEach(function (src) {
        if (src.cls === "rended") src.keys.forEach(function (id, i) { rows[id] = { cold: src, index: i }; });
      });
    });
    return rows;
  }
  function hoverSource(row) {
    return row.querySelector(":scope > template.shp-source") || (hoverSources.get(row) || [])[0];
  }
  function hoverReplace(row, html, node) {
    var old = hoverSource(row);
    if (old && (old.outerHTML || old.html) === html) return;
    if (old && old.parentNode) {
      if (!node) { var box = row.ownerDocument.createElement("div"); box.innerHTML = html; node = box.firstElementChild; }
      hoverSources.delete(row); old.replaceWith(node);
    } else hoverSources.set(row, [{ cls: "shp-source", html: html }]);
  }
  function withoutHover(n) {
    n = n.cloneNode(true);
    var src = n.querySelector(":scope > template.shp-source");
    if (src) src.remove();
    var ract = n.querySelector(".s1 > .drtail > .ract");
    if (ract && ract.children.length === 0) {
      ract.textContent = "";
      ract.removeAttribute("data-act");
    }
    return n.outerHTML;
  }
  function rowRecord(n) {
    var title = n.querySelector(".rl .rid") || n.querySelector(".rid"), hover = n.querySelector(":scope > template.shp-source");
    // Derived caches only: html remains authoritative for hashes/order/HTML.
    // node is pristine and single-use; bare never reads client-mutated DOM.
    return { html: n.outerHTML, label: storedLabel(n), asks: n.getAttribute("data-asks"), unheldAsks: n.getAttribute("data-unheld-asks"), node: n, hover: hover ? hover.outerHTML : null, bare: withoutHover(n), meta: {
      rid: n.getAttribute("data-rid"), inactive: n.matches(".ended, .stopped, .archived"),
      ended: n.matches(".ended, .stopped"), ap: n.hasAttribute("data-ap"),
      busy: n.getAttribute("data-busy") === "1", top: !n.hasAttribute("data-g"),
      active: n.getAttribute("data-active") === "1", kap: !!n.querySelector(".kap"),
      err: !!n.querySelector(".hb.err"), title: title ? title.textContent : ""
    } };
  }
  function rowInputFull(html, doc) {
    if (typeof html !== "string" || html.indexOf(ROW_SLOT) >= 0) return null;
    var box = doc.createElement("div"), rows = Object.create(null), order = [], slots = [];
    box.innerHTML = html;
    var nodes = Array.prototype.slice.call(box.querySelectorAll(".rs[data-rid]"));
    if (nodes.some(function (n) {
      var id = n.getAttribute("data-rid");
      if (!id || rows[id] || n.parentElement.closest(".rs")) return true;
      rows[id] = rowRecord(n); order.push(id);
      var parent = n.closest(".rkids");
      slots.push({ parent: parent ? parent.getAttribute("data-parent") : null });
      return false;
    })) return null;
    var parsed = box.cloneNode(true);
    nodes.forEach(function (n) { n.replaceWith(doc.createComment("ws-rail-row")); });
    return { shell: box.innerHTML.split(ROW_SLOT), slots: slots, order: order, rows: rows, parsed: parsed };
  }
  function rowNode(html, id, doc) {
    if (typeof html !== "string") return null;
    var box = doc.createElement("div"); box.innerHTML = html;
    var n = box.firstElementChild;
    return box.childNodes.length === 1 && n && n.matches("div.rs[data-rid]") && n.getAttribute("data-rid") === id && !n.querySelector(".rs") ? n : null;
  }
  function rowInputPatch(base, ev, doc) {
    if (!base || !ev || typeof ev.hash !== "string" || !Array.isArray(ev.order) || !Array.isArray(ev.rows) || ev.order.length + 1 !== base.shell.length) return null;
    var rows = Object.create(null), changed = Object.create(null), seen = Object.create(null);
    Object.keys(base.rows).forEach(function (id) { rows[id] = base.rows[id]; });
    if (ev.rows.some(function (r) {
      if (!r || typeof r.key !== "string" || !r.key || typeof r.hash !== "string" || changed[r.key]) return true;
      var n = rowNode(r.html, r.key, doc);
      if (!n) return true;
      changed[r.key] = true; rows[r.key] = rowRecord(n);
      return false;
    })) return null;
    if (ev.order.some(function (id) {
      if (typeof id !== "string" || !id || seen[id] || !rows[id]) return true;
      seen[id] = true; return false;
    }) || Object.keys(changed).some(function (id) { return !seen[id]; })) return null;
    var kept = Object.create(null);
    ev.order.forEach(function (id) { kept[id] = rows[id]; });
    return { shell: base.shell, slots: base.slots, order: ev.order.slice(), rows: kept };
  }
  // Snapshot for companion observation: row facts in rail order, raw title
  // text, raw and unheld asks, with parent resolved by shell slot (not by row identity).
  // ended includes stopped; inactive also includes archived.
  function rowInputSignals(input) {
    if (!input || typeof input === "string") return null;
    return { rows: input.order.map(function (id, i) {
      return Object.assign({}, input.rows[id].meta, { asks: input.rows[id].asks, unheldAsks: input.rows[id].unheldAsks, parent: input.slots[i].parent });
    }) };
  }
  function rowInputAttentionRows(input) {
    if (!input || typeof input === "string" || !Array.isArray(input.order) || !input.rows) return null;
    return input.order.map(function (id) {
      var row = input.rows[id];
      var asks = row && Object.prototype.hasOwnProperty.call(row, "asks") ? row.asks : null;
      var unheld = row && row.unheldAsks != null ? row.unheldAsks : null;
      return {
        getAttribute: function (name) {
          if (name === "data-rid") return id;
          if (name === "data-asks") return asks;
          if (name === "data-unheld-asks") return unheld;
          return null;
        }
      };
    });
  }
  function rowInputHTML(input) {
    if (typeof input === "string") return input;
    return input.order.map(function (id, i) { return input.shell[i] + input.rows[id].html; }).join("") + input.shell[input.order.length];
  }
  // Validate everything before mutating. Changed rows reuse pristine nodes; an
  // unchanged row and a hover-only or .ract-stage-only row keep their nodes
  // and running spinners. Return null for the existing full swap, false for
  // in-place-only/no-op, true when visible markup changed and client marks
  // must run again.
  function mergeRows(root, previous, next) {
    if (!previous || !next || previous.shell.length !== next.shell.length || previous.shell.some(function (s, i) { return s !== next.shell[i]; })) return null;
    var live = hoverRows(root), updates = [], doc = root.ownerDocument;
    if (Object.keys(live).length !== previous.order.length || previous.order.some(function (id) { return !live[id]; })) return null;
    var reordered = previous.order.some(function (id, i) { return id !== next.order[i]; }), visible = reordered;
    function ractAttrsOk(el) {
      for (var i = 0; i < el.attributes.length; i++) {
        var name = el.attributes[i].name;
        if (name !== "class" && name !== "data-act") return false;
      }
      return true;
    }
    if (next.order.some(function (id) {
      var old = previous.rows[id], value = next.rows[id];
      if (!old || !live[id]) return true;
      if (live[id].cold) { if (old.bare !== value.bare) visible = true; return false; }
      if (old.html === value.html) return false;
      var b = value.node || rowNode(value.html, id, doc);
      if (!b) return true;
      hoverRestore(b, "shp-source");
      var source = b.querySelector(":scope > template.shp-source"), oldSource = live[id].querySelector(":scope > template.shp-source");
      var bRact = b.querySelector(".s1 > .drtail > .ract"), oldRact = live[id].querySelector(".s1 > .drtail > .ract");
      var ractOk = !bRact || (oldRact && oldRact.className === bRact.className && bRact.children.length === 0 && oldRact.children.length === 0 && ractAttrsOk(oldRact) && ractAttrsOk(bRact));
      if (source && ractOk && old.bare === value.bare) {
        if (!oldSource || oldSource.outerHTML !== source.outerHTML) updates.push({ hover: live[id], old: oldSource, node: source, record: value });
        if (bRact) updates.push({ ract: oldRact, act: bRact.getAttribute("data-act"), text: bRact.textContent });
      } else {
        updates.push({ old: live[id], node: b, id: id, record: value });
        visible = true;
      }
      return false;
    })) return null;
    updates.forEach(function (u) {
      if (u.ract) {
        if (u.ract.getAttribute("data-act") !== u.act) {
          if (u.act === null) u.ract.removeAttribute("data-act");
          else u.ract.setAttribute("data-act", u.act);
        }
        if (u.ract.textContent !== u.text) u.ract.textContent = u.text;
        return;
      }
      u.record.node = null;
      if (u.hover) {
        if (u.old) { hoverSources.delete(u.hover); u.old.replaceWith(u.node); }
        else { hoverReplace(u.hover, u.node.outerHTML); u.node.remove(); }
        return;
      }
      hoverStrip(u.node);
      u.old.replaceWith(u.node);
      if (u.id) live[u.id] = u.node;
    });
    var slots = previous.order.map(function (id, i) {
      var target = live[id];
      if (target.cold) {
        var value = next.rows[next.order[i]];
        target.cold.keys[target.index] = next.order[i];
        target.cold.rows[target.index] = value.html;
        target.cold.hovers[target.index] = value.hover;
        if (target.cold.labels[target.index] !== null) target.cold.labels[target.index] = value.label;
        value.node = null;
        return null;
      }
      if (!reordered || id === next.order[i]) return null;
      var slot = doc.createComment("row"); target.replaceWith(slot); return slot;
    });
    slots.forEach(function (slot, i) {
      if (!slot) return;
      var id = next.order[i], node = live[id];
      if (node.cold) { node = next.rows[id].node || rowNode(next.rows[id].html, id, doc); hoverStrip(node); next.rows[id].node = null; }
      node.wsAttnResync = true;
      slot.replaceWith(node);
    });
    if (reordered) window.WsLabelFolders?.reconcile(root, next.order);
    // A full snapshot may also take this incremental path. Its unused parse
    // and unchanged row scratch must not keep cold history resident.
    next.parsed = null;
    next.order.forEach(function (id) { next.rows[id].node = null; });
    return visible;
  }

  // Remember server markup before client marks/time formatting touch it.
  // A hover-only render replaces inert sources, not rows or their running
  // animations. Any other change uses the existing full rail swap.
  function hoverUpdates(root) {
    function read(box) {
      var sources = [];
      Array.prototype.forEach.call(box.querySelectorAll(".rs > template.shp-source"), function (src) {
        sources.push({ rid: src.parentNode.getAttribute("data-rid"), html: src.outerHTML, row: src.parentNode.outerHTML, node: src });
        src.parentNode.removeChild(src);
      });
      return { markup: box.innerHTML, sources: sources };
    }
    var seen = read(root.cloneNode(true)).markup;
    hoverStrip(root);
    return function (html) {
      var box = root.ownerDocument.createElement("div");
      box.innerHTML = html;
      var next = read(box), same = next.markup === seen;
      seen = next.markup;
      if (!same) return false;
      var rows = hoverRows(root), sources = Object.create(null);
      Object.keys(rows).forEach(function (id) {
        var row = rows[id], src = row.cold ? row.cold.hovers[row.index] : hoverSource(row);
        if (src) sources[id] = row;
      });
      // A locally removed materialized source must still force a full swap.
      if (Object.keys(sources).length !== next.sources.length || next.sources.some(function (s) { return !sources[s.rid]; })) return false;
      next.sources.forEach(function (s) {
        var row = sources[s.rid];
        if (row.cold) { row.cold.rows[row.index] = s.row; row.cold.hovers[row.index] = s.html; }
        else hoverReplace(row, s.html, s.node);
      });
      return true;
    };
  }

  Object.assign(window.WsRail, {
    hoverUpdates: hoverUpdates,
    foldedLabels: foldedLabels,
    foldedSessions: foldedSessions,
    rowInputFull: rowInputFull,
    rowInputPatch: rowInputPatch,
    rowInputHTML: rowInputHTML,
    rowInputAttentionRows: rowInputAttentionRows,
    rowInputSignals: rowInputSignals,
    mergeRows: mergeRows,
    restoreSources: hoverRestore
  });
})();
