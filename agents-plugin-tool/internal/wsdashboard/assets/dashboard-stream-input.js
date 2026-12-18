  // Immutable canonical transport inputs, never live/formatted DOM. A full's
  // holder resolves once; its hash identifies exactly the bytes it represents.
  // Parsed shell/row caches are consumable scratch, separate from those bytes.
  var streamBaselines = Object.create(null), streamConnected = false;
  // A swap fragment retains canonical hashes even where its HTML is windowed.
  // Only complete transport inputs can resume keyed deltas; never seed those
  // hashes from mounted DOM or from a lazy tree / trimmed conversation.
  function streamInputSeedFragment(regions) {
    ["tree", "entries", "panels"].forEach(function (name) {
      var r = regions && regions[name];
      if (!r || typeof r.html !== "string" || /data-lazy-tree|data-trimmed/.test(r.html)) return;
      streamInputRecord(name, r.h, r.html, false);
      streamConnected = true;
    });
  }
  function streamInputBuild(name, html) {
    if (typeof html !== "string") return html;
    if (name === "board") return boardInputFull(html);
    if (name === "tree") return treeInputFull(html);
    if (name === "entries") return entryInputFull(html);
    if (name === "panels") return panelInputFull(html);
    return null;
  }
  function streamInputRecord(name, hash, html, built) {
    streamBaselines[name] = { hash: hash, html: html, built: !!built, input: built ? html : null };
  }
  function streamInputGet(name, base) {
    base = base || streamBaselines[name];
    if (!base) return null;
    if (!base.built) { base.built = true; base.input = streamInputBuild(name, base.html); }
    return base.input;
  }
  function streamInputResolve(name, hash, html) {
    if (typeof html !== "string") return html;
    var base = streamBaselines[name];
    return (base && base.hash === hash && base.html === html ? streamInputGet(name) : streamInputBuild(name, html)) || html;
  }
  // Notification readers may inspect a hidden snapshot before installation.
  // Clone scratch nodes for that reader; consuming them must not consume the
  // pending apply's single-use nodes or turn formatted DOM into a baseline.
  function streamInputPreview(name, hash, html) {
    var input = streamInputResolve(name, hash, html);
    // A reconnect resets the transport store, but the hidden apply still owns
    // this snapshot. Preserve its resolved input independently of that reset.
    var held = hiddenRegions[name];
    if (held && held.hash === hash && held.html === html) held.html = input;
    if (typeof input === "string") return frag(input);
    if (name === "board") return boardInputFragment(input);
    var rows = Object.create(null);
    Object.keys(input.rows).forEach(function (key) {
      var row = input.rows[key]; rows[key] = { html: row.html, node: row.node && row.node.cloneNode(true) };
    });
    var copy = { shell: input.shell, order: input.order, rows: rows, shellNode: { node: input.shellNode && input.shellNode.node && input.shellNode.node.cloneNode(true) } };
    return keyedInputNodes(copy, "ws-tree-row-", treeRowNode);
  }
  // A shared cache cell lets deferred snapshots share immutable bytes without
  // ever sharing a node that has already been handed to the live DOM.
  function keyedRowTake(row, key, parse) {
    var n = row.node;
    row.node = null;
    return n || parse(row.html, key);
  }
  function keyedInputDropNodes(input) {
    if (!input || typeof input === "string") return;
    if (input.shellNode) input.shellNode.node = null;
    Object.keys(input.rows).forEach(function (key) { input.rows[key].node = null; });
  }
  function keyedInputNodes(input, prefix, parse) {
    var box = input.shellNode && input.shellNode.node;
    if (input.shellNode) input.shellNode.node = null;
    if (!box) { box = doc.createElement("div"); box.innerHTML = input.shell; }
    function fill(root) {
      var walk = doc.createTreeWalker(root, 128), slots = [], slot;
      while ((slot = walk.nextNode())) if (slot.data.indexOf(prefix) === 0 && /^\d+$/.test(slot.data.slice(prefix.length))) slots.push(slot);
      slots.forEach(function (s) {
        var key = input.order[+s.data.slice(prefix.length)], n = keyedRowTake(input.rows[key], key, parse);
        fill(n); s.replaceWith(n);
      });
    }
    fill(box);
    return box;
  }

  // Resume only canonical inputs for the exact hashes this request advertises.
  // A failed patch deletes its holder so recovery always asks for a fresh full.
  function streamInputReconnect(held, enabled) {
    var hashes = Object.create(null), kept = Object.create(null), names = [];
    held.split(",").forEach(function (v) { var i = v.indexOf("."); if (i > 0) hashes[v.slice(0, i)] = v.slice(i + 1); });
    if (streamConnected) enabled.forEach(function (name) {
      var base = streamBaselines[name], pending = hiddenRegions[name];
      if (pending && base && pending.html !== base.html && pending.html !== base.input) return;
      if (base && base.hash === hashes[name] && streamInputGet(name)) { kept[name] = base; names.push(name); }
    });
    streamBaselines = kept;
    streamConnected = true;
    return names;
  }
  // Membership deltas carry only new/changed rows. Removed window keys leave
  // the transport input, while the conversation merger owns its longer history.
  function keyedMembershipPatch(base, ev, rowNode) {
    if (!base || !ev || typeof ev.hash !== "string" || !Array.isArray(ev.order) || !Array.isArray(ev.rows)) return null;
    var rows = Object.create(null), seen = Object.create(null), changed = Object.create(null);
    if (ev.order.some(function (key) {
      if (typeof key !== "string" || !key || seen[key]) return true;
      seen[key] = true; rows[key] = base.rows[key]; return false;
    })) return null;
    if (ev.rows.some(function (r) {
      if (!r || typeof r.key !== "string" || !seen[r.key] || changed[r.key] || typeof r.hash !== "string") return true;
      var n = rowNode(r.html, r.key);
      if (!n) return true;
      changed[r.key] = true; rows[r.key] = { html: n.outerHTML, node: n }; return false;
    }) || ev.order.some(function (key) { return !rows[key]; })) return null;
    return { shell: base.shell, shellNode: base.shellNode, order: ev.order.slice(), rows: rows };
  }
  function keyedDeltaShell(ev, prefix, count) {
    if (!Array.isArray(ev.shell) || ev.shell.length !== count || ev.shell.some(function (s) { return typeof s !== "string" || s.indexOf("<!--" + prefix) >= 0; })) return null;
    return ev.shell.map(function (s, i) { return s + (i + 1 < count ? "<!--" + prefix + i + "-->" : ""); }).join("");
  }
  function treeInputDelta(base, ev) {
    var next = keyedMembershipPatch(base, ev, treeRowNode);
    if (!next) return null;
    if (ev.shell !== undefined) {
      if (!Array.isArray(ev.shell) || ev.shell.length !== 1 || typeof ev.shell[0] !== "string") return null;
      next.shell = ev.shell[0];
      next.shellNode = { node: null };
    }
    if (ev.parents === undefined && (!keyedSame(base.order, next.order) || next.shell !== base.shell)) return null;
    next.parents = ev.parents === undefined ? base.parents : ev.parents;
    if (!Array.isArray(next.parents) || next.parents.length !== next.order.length) return null;
    var children = next.order.map(function () { return []; }), roots = [];
    if (next.parents.some(function (p, i) {
      if (!Number.isInteger(p) || p < -1 || p >= i) return true;
      (p === -1 ? roots : children[p]).push(i); return false;
    })) return null;
    if (!keyedSame(treeSlots(next.shell), roots) || next.order.some(function (key, i) { return !keyedSame(treeSlots(next.rows[key].html), children[i]); })) return null;
    return next;
  }
  function entryInputDelta(base, ev) {
    var next = keyedMembershipPatch(base, ev, entryRowNode);
    if (!next) return null;
    if (ev.shell !== undefined) {
      next.shell = keyedDeltaShell(ev, "ws-entry-row-", next.order.length + 1);
      if (next.shell === null) return null;
      next.shellNode = { node: null };
    }
    var slots = Array.from(next.shell.matchAll(/<!--ws-entry-row-(\d+)-->/g), function (m) { return +m[1]; });
    if (!keyedSame(slots, next.order.map(function (_, i) { return i; }))) return null;
    next.delta = true;
    next.entrySource = base.entrySource;
    return next;
  }
  // Classic delivery has no projections. Only inspect changed canonical
  // sections, never hydrated history, placeholders or formatted live DOM.
  function boardLegacyArrivals(previous, next, change) {
    var count = 0, latest = null, card = null, cards = 0;
    var selector = ".wb-entry[data-entry]";
    if (change) selector += ", .card.policy[id], .arow[id], .ckrow[id]";
    function entries(section, visit) {
      if (!section) return;
      q(selector, section).forEach(function (row) {
        if (row.getAttribute("data-kind") === "system" || row.classList.contains("historical")) return;
        var id = row.getAttribute("data-entry");
        if (id === null) { visit(row.id, row, true); return; }
        visit(id, row);
        var reply = row.getAttribute("data-reply-entry");
        if (reply) visit(reply, row);
      });
    }
    next.order.forEach(function (name) {
      var before = previous.topics[name], after = next.topics[name];
      if (before === after || (before && topicSeen(before) === topicSeen(after))) return;
      var known = new Map();
      entries(before, function (id, row) { known.set(id, row); });
      entries(after, function (id, row, item) {
        var prior = known.get(id);
        if (!item && !prior) {
          known.set(id, row);
          if (++count === 1 && change) boardMotionOffer(change, name, id, id, "entry");
        } else if (change && !count && prior && prior.id === row.id && id === row.id) {
          if (item) {
            cards++;
            if (cards === 1) card = { name: name, before: prior, after: row };
          } else if (row.classList.contains("current") && prior.classList.contains("current")) {
            latest = { name: name, before: prior, after: row };
          }
        }
      });
    });
    // Classic HTML has no per-leaf refs. At most compare the current log
    // and a single unambiguous item, never deep-compare every history row.
    function edit(pair) {
      if (pair && !pair.before.isEqualNode(pair.after)) {
        boardMotionOffer(change, pair.name, pair.after.id, pair.after.id, "modified");
      }
    }
    if (!count && change) {
      edit(latest);
      if (cards === 1) edit(card);
    }
    return count;
  }
  function boardInputPatch(prev, ev) {
    if (!prev || !ev || typeof ev.hash !== "string" || !Array.isArray(ev.order) || !Array.isArray(ev.topics)) return null;
    var topics = Object.create(null), changes = Object.create(null);
    for (var i = 0; i < ev.topics.length; i++) {
      var t = ev.topics[i];
      if (!t || typeof t.key !== "string" || typeof t.hash !== "string" || typeof t.html !== "string" || Object.prototype.hasOwnProperty.call(changes, t.key)) return null;
      var parsed = frag(t.html), n = parsed.firstElementChild;
      if (!n || parsed.childNodes.length !== 1 || topicKey(n) !== t.key || n.getAttribute("data-th") !== t.hash) return null;
      changes[t.key] = n;
    }
    for (var j = 0; j < ev.order.length; j++) {
      var key = ev.order[j];
      if (typeof key !== "string" || Object.prototype.hasOwnProperty.call(topics, key)) return null;
      var node = changes[key] || prev.topics[key];
      if (!node) return null;
      topics[key] = node;
    }
    if (Object.keys(changes).some(function (key) { return !Object.prototype.hasOwnProperty.call(topics, key); })) return null;
    return { topics: topics, order: ev.order.slice(), before: prev.before, after: prev.after };
  }
  function boardInputFragment(input) {
    var f = doc.createDocumentFragment();
    boardNodes(input).forEach(function (n) { f.appendChild(n); });
    return f;
  }
