// Composer board selection mentions.
  // --- board mentions: selected board text added to the message ------------
  // On the live board, selecting text inside one topic card shows a floating
  // mention button by the selection's end; clicking it adds a mention
  // capsule (renderChips), which a send carries and the delivered message
  // lists after its answer block (wsinbox mentions). A topic body is a
  // sandboxed frame whose selection this page cannot read, so the frame
  // reports it ({wbDoc: "sel"}, doc-frame.js) and the button stands over it.
  // mbits collects the sync intents (selection change, scroll or resize
  // follow, direct placement) queued for the next keyed read phase of mjob;
  // mjob owns its scheduler steps, so a session reset cancels them
  // explicitly. msize caches the chip's last measured size.
  var mbtn = null, mnote = null, mimgs = null, mpend = null, mcomposing = false;
  var MSYNC = 1, MFOLLOW = 2, MPLACE = 4, mbits = 0, mjob = { owner: {}, key: "host-mention" }, msize = null;
  if (typeof onSessionReset === "function") onSessionReset(function () {
    if (window.wsLayoutScheduler) window.wsLayoutScheduler.cancelOwner(mjob.owner);
    mbits = 0;
    frameSelections.clear();
    hostSelectionHeld = false;
    hideMention();
    // End the field's voice take and popup providers with their session.
    // The next selection creates a fresh editor on demand.
    if (boardPopup) boardPopup.reset();
    if (window.WsTopicReply) window.WsTopicReply.reset();
    if (mbtn) mbtn.remove();
    mbtn = mnote = mimgs = mpend = null;
    mcomposing = false;
  });
  // mentionOf is the mention a selection makes: the topic card's key, the
  // item ID when both ends lie in one item (or trusted system-event
  // provenance), the optional immutable entry locator, and selected text.
  function mentionOf(topic, startId, endId, text, entry) {
    text = (text || "").trim();
    if (!topic || !text) return null;
    // Built without property writes: the read-phase contract treats an `id`
    // assignment as a DOM write.
    return Object.assign({ topic: topic, text: text },
      startId && startId === endId ? { id: startId } : null,
      entry && /^e[1-9][0-9]*$/.test(entry) ? { entry: entry } : null);
  }
  // Only host-owned topic and pinned-panel wrappers supply provenance.
  function selectionContainer(n) {
    var el = selEl(n);
    return el && el.closest && el.closest('section.topic[data-topic], .bcard[data-kind="panel"][data-topic]');
  }
  function entryAt(n) {
    var el = selEl(n), entry = el && el.closest && el.closest("[data-entry]");
    return entry && /^e[1-9][0-9]*$/.test(entry.getAttribute("data-entry") || "") ? entry : null;
  }
  function selEl(n) { return n && (n.nodeType === 1 ? n : n.parentNode); }
  // itemIdAt is the ID of the item card n lies in, "" outside every card; the
  // card's element id carries it on every kind (a settled row has no data-id).
  // An assumed check's history controls use check-<ID>; item-<ID> stays on
  // their summary.
  function itemIdAt(n) {
    var el = selEl(n), entry = entryAt(n), provenance = entry && entry.getAttribute("data-entry-item");
    if (entry) return /^[0-9]{1,6}$/.test(provenance || "") ? provenance : "";
    var item = el && el.closest && el.closest(".card[id], .arow[id], .ckrow[id], .srow[id]");
    var m = item && /^(?:item|check)-([0-9]{1,6})$/.exec(item.getAttribute("id") || "");
    return m ? m[1] : "";
  }
