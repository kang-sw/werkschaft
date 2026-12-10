  // Immutable canonical transport inputs, never live/formatted DOM. A full's
  // holder resolves once; its hash identifies exactly the bytes it represents.
  // Parsed shell/row caches are consumable scratch, separate from those bytes.
  var streamBaselines = Object.create(null);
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
