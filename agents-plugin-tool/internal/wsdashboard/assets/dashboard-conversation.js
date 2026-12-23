  // --- conversation entries: merged by key ----------------------------------
  // Each entry element carries data-entry, its ring entry name; names sort in
  // time order. Only the entries container is searched: held bubbles in the
  // convlive region carry data-entry too (their inbox id) and are not
  // entries. A box keeps the names it holds (entryKeys) across merges, so a
  // merge reads only the incoming entries.
  function entriesBox() { var r = region("entries"); return r && r.querySelector(".centries"); }
  function frag(html) { var t = doc.createElement("template"); t.innerHTML = html; return t.content; }
  function entryKeys(box) {
    if (!box.wsKeys) {
      box.wsKeys = Object.create(null);
      Array.prototype.forEach.call(box.children, function (c) { var k = c.getAttribute("data-entry"); if (k) box.wsKeys[k] = c; });
    }
    return box.wsKeys;
  }
  // Visible-only neighbor state. Membership uses a bounded ordered index;
  // reconciliation reads at most the changed row and its two linked neighbors.
  function convoWBIndex(box) {
    if (box.wsWBNeighbors) return box.wsWBNeighbors;
    var api = typeof WsConvDateSeparator !== "undefined" ? WsConvDateSeparator : null;
    if (!api || !api.VisibleNeighbors) return null;
    var index = box.wsWBNeighbors = new api.VisibleNeighbors();
    Array.prototype.forEach.call(box.children, function (row) { convoWBStore(index, row); });
    return index;
  }
  function convoWBStore(index, row, hidden) {
    var key = row.getAttribute("data-entry");
    if (!key) return;
    var spacer = !!row.wsRange || row.hasAttribute("data-convo-spacer");
    hidden = hidden === undefined ? row.hidden || row.hasAttribute("hidden") || row.style.display === "none" : hidden;
    if (hidden && !spacer) { index.delete(key); return; }
    var topics = row.classList.contains("wbupdate") && !spacer
      ? Array.prototype.filter.call(row.children, function (c) { return c.classList.contains("wbupdate-topic"); }) : [];
    index.set(key, { node: row, key: key,
      first: topics.length ? topics[0].getAttribute("data-wb-topic") || "" : "",
      last: topics.length ? topics[topics.length - 1].getAttribute("data-wb-topic") || "" : "" });
  }
  function convoWBFlag(row, attr, yes) {
    if (yes) { if (row.getAttribute(attr) !== "1") row.setAttribute(attr, "1"); }
    else if (row.hasAttribute(attr)) row.removeAttribute(attr);
  }
  function convoWBJoined(a, b) {
    if (!(a && b && a.last && a.last === b.first) || b.node.hasAttribute("data-date-sep")) return false;
    // Dates belong to the viewer. Prevent a provisional cross-midnight seam
    // even on a live insertion before the scheduled date-header write.
    var api = typeof WsConvDateSeparator !== "undefined" ? WsConvDateSeparator : null;
    if (api && api.localDayKey) {
      var at = api.parseTimestamp(a.node.getAttribute("data-at"));
      var bt = api.parseTimestamp(b.node.getAttribute("data-at"));
      if (at !== null && bt !== null && api.localDayKey(at) !== api.localDayKey(bt)) return false;
    }
    return true;
  }
  function convoWBReconcile(index, value) {
    if (!value) return;
    var links = index.neighbors(value.key);
    // A prepend can demote the old first card's date header. Resolve the
    // immediate dated boundary before history restores its reading anchor.
    // An undated predecessor or spacer leaves ownership to the full date plan.
    if (value.first && typeof WsDateSep !== "undefined" && WsDateSep) {
      var ts = convoDateRowTime(value.node);
      var previousRow = links.previous && links.previous.node;
      var previousTS = previousRow && !previousRow.wsRange && !previousRow.hasAttribute("data-convo-spacer")
        ? convoDateRowTime(previousRow) : null;
      if (ts !== null && (!links.previous || previousTS !== null)) {
        var day = WsDateSep.localDayKey(ts);
        var plan = !links.previous || WsDateSep.localDayKey(previousTS) !== day
          ? { day: day, label: convoDateFormat(ts) } : null;
        if (convoDateApply(value.node, plan) && convoResidencyLedger) {
          var resident = convoResidencyRows.get(value.key);
          if (resident && resident.node === value.node) {
            resident.count = convoResidencyLedger.countDomNodes(value.node);
            convoResidencyLedger.setSurfaceItemNodes("conversation", value.key, resident.count);
          }
        }
      }
    }
    var joined = convoWBJoined(links.previous, value);
    // Date ownership can change above. Update both sides of that seam before
    // anchor restoration, including a predecessor already reconciled this pass.
    if (links.previous) convoWBFlag(links.previous.node, "data-wb-cont-next", joined);
    convoWBFlag(value.node, "data-wb-cont", joined);
    convoWBFlag(value.node, "data-wb-cont-next", convoWBJoined(value, links.next));
  }
  function convoWBPut(box, row, hidden) {
    var index = convoWBIndex(box);
    if (!index) return;
    var key = row.getAttribute("data-entry"), before = index.neighbors(key);
    convoWBStore(index, row, hidden);
    var value = index.get(key), after = index.neighbors(key);
    convoWBReconcile(index, before.previous); convoWBReconcile(index, before.next);
    convoWBReconcile(index, value);
    convoWBReconcile(index, after.previous); convoWBReconcile(index, after.next);
    if (!value) { convoWBFlag(row, "data-wb-cont", false); convoWBFlag(row, "data-wb-cont-next", false); }
  }
  function convoWBRemove(box, row) {
    var index = box.wsWBNeighbors;
    if (!index) return;
    var key = row.getAttribute("data-entry"), current = index.get(key);
    if (!current || current.node !== row) return;
    var links = index.delete(key);
    convoWBReconcile(index, links.previous); convoWBReconcile(index, links.next);
  }
  function firstEntryEl(box) {
    var c = box && box.firstElementChild;
    while (c && (!c.getAttribute || !c.getAttribute("data-entry"))) c = c.nextSibling;
    return c || null;
  }
  function lastEntryEl(box) {
    var c = box && box.lastElementChild;
    while (c && (!c.getAttribute || !c.getAttribute("data-entry"))) c = c.previousElementSibling;
    return c || null;
  }
  function emitAuditEvent(name, detail) {
    if (typeof CustomEvent === "function" && doc && typeof doc.dispatchEvent === "function") {
      doc.dispatchEvent(new CustomEvent(name, { detail: detail || {} }));
    }
  }
  // Collapse post-compaction <ws-restore> (and adjacent/standalone
  // <compaction-checkpoint>) carryover bundles inside user/wake bubbles into a
  // borderless Material tonal <details> strip, collapsed by default. Pure DOM
  // node manipulation (no innerHTML of user content, no layout reads).
  function restoreBundleLabel(key, ko, en) {
    var v = typeof wsT === "function" ? wsT(key) : "";
    if (v && v !== key) return v;
    var lang = (doc && doc.documentElement && (doc.documentElement.getAttribute("data-lang") || doc.documentElement.lang)) || "";
    return /^ko\b/i.test(lang) ? ko : en;
  }
  function formatRestoreBytes(n) {
    if (typeof window !== "undefined" && window.WsAudit && typeof window.WsAudit.fmtBytes === "function") {
      return window.WsAudit.fmtBytes(n);
    }
    if (n >= 1048576) return (n / 1048576).toFixed(1) + " MB";
    if (n >= 1024) return (n / 1024).toFixed(1) + " KB";
    return n + " B";
  }
  function buildRestoreFold(nodes, cause, bytes) {
    var details = doc.createElement("details");
    details.className = "ws-restore-fold";
    if (cause) details.setAttribute("data-restore-cause", cause);
    var sum = doc.createElement("summary");
    sum.className = "ws-restore-sum";
    var chev = doc.createElement("span");
    chev.className = "ws-restore-chev";
    chev.setAttribute("aria-hidden", "true");
    chev.textContent = "›";
    var ico = doc.createElement("span");
    ico.className = "ws-restore-ico";
    ico.setAttribute("aria-hidden", "true");
    ico.innerHTML = '<svg class="i"><use href="#i-archive"></use></svg>';
    var lbl = doc.createElement("span");
    lbl.className = "ws-restore-lbl";
    var isCheckpointOnly = cause === "checkpoint";
    lbl.textContent = isCheckpointOnly
      ? restoreBundleLabel("js.restore.checkpoint", "압축 체크포인트", "Compaction checkpoint")
      : restoreBundleLabel("js.restore.bundle", "컨텍스트 복구 묶음", "Context restore bundle");
    var meta = doc.createElement("span");
    meta.className = "ws-restore-meta";
    var sizePart = bytes > 0 ? formatRestoreBytes(bytes) + " · " : "";
    var closedHint = doc.createElement("span");
    closedHint.className = "ws-restore-hint-closed";
    closedHint.textContent = sizePart + restoreBundleLabel("js.restore.expand", "펼쳐서 보기", "Expand");
    var openHint = doc.createElement("span");
    openHint.className = "ws-restore-hint-open";
    openHint.textContent = sizePart + restoreBundleLabel("js.restore.collapse", "접기", "Collapse");
    meta.appendChild(closedHint);
    meta.appendChild(openHint);
    sum.appendChild(chev);
    sum.appendChild(ico);
    sum.appendChild(lbl);
    sum.appendChild(meta);
    details.appendChild(sum);
    var body = doc.createElement("div");
    body.className = "ws-restore-body";
    for (var i = 0; i < nodes.length; i++) body.appendChild(nodes[i]);
    details.appendChild(body);
    return details;
  }
  function hydrateRestoreTarget(el) {
    if (!el || !el.childNodes || (el.hasAttribute && el.hasAttribute("data-ws-restore-done"))) return false;
    var full = el.textContent || "";
    if (full.indexOf("<ws-restore") < 0 && full.indexOf("<compaction-checkpoint") < 0) return false;
    var openRe = /<(ws-restore|compaction-checkpoint)(?:\s[^>]*)?>/;
    var causeRe = /\bcause="([^"]*)"/;
    var rawNodes = Array.prototype.slice.call(el.childNodes);
    var out = [];
    var active = null; // { tag, closeTag, cause, nodes, bytes }
    var changed = false;

    function flushActive() {
      if (!active) return;
      out.push(buildRestoreFold(active.nodes, active.cause, active.bytes));
      active = null;
      changed = true;
    }

    function pushOutsideText(text) {
      if (!text) return;
      if (out.length && out[out.length - 1].classList && out[out.length - 1].classList.contains("ws-restore-fold")) {
        text = text.replace(/^(?:\r?\n){1,2}/, "");
        if (!text) return;
      }
      out.push(doc.createTextNode(text));
    }

    function processText(text) {
      var pos = 0;
      while (pos < text.length) {
        if (!active) {
          var slice = text.slice(pos);
          var m = openRe.exec(slice);
          if (!m) {
            pushOutsideText(slice);
            break;
          }
          if (m.index > 0) {
            var before = slice.slice(0, m.index).replace(/(?:\r?\n){1,2}$/, "");
            pushOutsideText(before);
          }
          var tag = m[1];
          var cm = causeRe.exec(m[0]);
          active = {
            tag: tag,
            closeTag: "</" + tag + ">",
            cause: cm ? cm[1] : (tag === "compaction-checkpoint" ? "checkpoint" : "compaction"),
            nodes: [],
            bytes: 0
          };
          pos += m.index;
        }
        var endIdx = text.indexOf(active.closeTag, pos);
        if (endIdx < 0) {
          var chunk = text.slice(pos);
          active.nodes.push(doc.createTextNode(chunk));
          active.bytes += chunk.length;
          break;
        }
        var closedChunk = text.slice(pos, endIdx + active.closeTag.length);
        active.nodes.push(doc.createTextNode(closedChunk));
        active.bytes += closedChunk.length;
        pos = endIdx + active.closeTag.length;
        // Merge an immediately following <compaction-checkpoint> into the same fold.
        if (active.tag === "ws-restore") {
          var after = text.slice(pos);
          var adj = /^(\s*)(<compaction-checkpoint(?:\s[^>]*)?>)/.exec(after);
          if (adj) {
            if (adj[1]) {
              active.nodes.push(doc.createTextNode(adj[1]));
              active.bytes += adj[1].length;
            }
            active.tag = "compaction-checkpoint";
            active.closeTag = "</compaction-checkpoint>";
            pos += adj[1].length;
            continue;
          }
        }
        flushActive();
      }
    }

    for (var i = 0; i < rawNodes.length; i++) {
      var node = rawNodes[i];
      if (node.nodeType === 3) {
        processText(node.nodeValue || "");
      } else if (active) {
        // Non-text bubble chrome (.thumbs, .hchips) ends a truncated restore block.
        if (node.classList && (node.classList.contains("thumbs") || node.classList.contains("hchips"))) {
          flushActive();
          out.push(node);
        } else {
          active.nodes.push(node);
          active.bytes += (node.textContent || "").length;
        }
      } else {
        out.push(node);
      }
    }
    if (active) flushActive();
    if (!changed) return false;
    el.textContent = "";
    for (var k = 0; k < out.length; k++) el.appendChild(out[k]);
    if (el.setAttribute) el.setAttribute("data-ws-restore-done", "1");
    return true;
  }
  function isRestoreCandidate(el) {
    if (!el || !el.classList) return false;
    if (el.classList.contains("wake-body")) return true;
    if ((el.classList.contains("bub") || el.classList.contains("hpart")) && el.closest && el.closest(".msg.user")) return true;
    return false;
  }
  function hydrateRestoreBundles(scope) {
    var rootEl = scope || entriesBox() || doc;
    if (!rootEl) return;
    if (isRestoreCandidate(rootEl)) {
      hydrateRestoreTarget(rootEl);
      return;
    }
    if (!rootEl.querySelectorAll) return;
    var targets = rootEl.querySelectorAll(".bub, .hpart, .wake-body");
    for (var i = 0; i < targets.length; i++) {
      if (isRestoreCandidate(targets[i])) hydrateRestoreTarget(targets[i]);
    }
  }

  // Resolve pairing role from data-sumi or tool display name so adapters whose
  // MCP prefix uses single underscores (e.g. agy's mcp_ws_whiteboard_update)
  // still pair cleanly without requiring a backend reload.
  function pairedToolKind(row) {
    var sumi = row.getAttribute ? (row.getAttribute("data-sumi") || "") : "";
    if (sumi === "wb" || sumi === "send" || sumi === "recv") return sumi;
    var tn = row.querySelector ? row.querySelector(".au-tool") : null;
    var raw = tn ? String((tn.getAttribute && tn.getAttribute("title")) || tn.textContent || "") : "";
    // Validate the hashed alias on the original spelling before case folding.
    var original = raw.trim();
    var unaliased = original.replace(/^mcp_ws(?:flow)?(?:_[0-9a-f]{8})?_/, "");
    var norm = unaliased.toLowerCase();
    if (unaliased === original) {
      norm = norm.replace(/^mcp__[^_]+__/, "")
        .replace(/^mcp_ws(?:flow)?_/, "")
        .replace(/^ws(?:flow)?[./]/, "");
    }
    norm = norm.replace(/[./]/g, "_");
    if (norm === "whiteboard_update" || norm.indexOf("wb:") === 0) return "wb";
    if (norm === "mailbox_send" || norm === "mail_send") return "send";
    if (norm === "mailbox_recv" || norm === "mailbox_receive" || norm === "mailbox_read" ||
        norm === "mail_recv" || norm === "mail_receive" || norm === "mail_read") return "recv";
    return "";
  }

  // Demote redundant whiteboard_update / mailbox_* tool-call wrappers within
  // the same turn segment when a rich whiteboard or mail card already renders
  // the payload, keeping click-to-inspect and [+N] attached audit access intact.
  function syncPairedToolRows(box) {
    if (!box || !box.children) return;
    var seg = [];
    function flushSegment() {
      if (!seg.length) return;
      var hasWb = false, hasMailSent = false, hasMailRecv = false;
      for (var i = 0; i < seg.length; i++) {
        var el = seg[i];
        if (!el || !el.matches) continue;
        if (el.matches("article.wbeffects.wbupdate, .wbeffects.wbupdate")) hasWb = true;
        if (el.matches(".mailline.sent") || (el.matches(".mail-block") && el.querySelector && el.querySelector(".mailline.sent"))) hasMailSent = true;
        if ((el.matches(".mailline.recv") && !el.matches(".agent-note, .child-report, .agent-card")) ||
            el.matches(".mail-notification") ||
            (el.matches(".mail-block") && el.querySelector && el.querySelector(".mailline.recv"))) hasMailRecv = true;
      }
      for (var j = 0; j < seg.length; j++) {
        var entry = seg[j];
        if (!entry || !entry.matches || !entry.matches(".au-tools")) continue;
        var rows = entry.querySelectorAll ? entry.querySelectorAll("summary.au-row") : [];
        for (var r = 0; r < rows.length; r++) {
          var row = rows[r], kind = pairedToolKind(row);
          if (!kind) continue;
          var activeOrFail = row.classList.contains("au-run") || row.classList.contains("au-fail");
          var want = !activeOrFail && ((kind === "wb" && hasWb) || (kind === "send" && hasMailSent) || (kind === "recv" && hasMailRecv));
          if (row.classList.contains("au-paired") !== want) {
            if (want) row.classList.add("au-paired");
            else row.classList.remove("au-paired");
          }
        }
      }
      seg = [];
    }
    var children = box.children;
    for (var c = 0; c < children.length; c++) {
      var child = children[c];
      if (!child || !child.matches) continue;
      if (child.matches(".msg.user, .user-batch, .boundary-badge.compaction")) {
        flushSegment();
        continue;
      }
      if (child.matches(".turnline, .turn-with-summary")) {
        flushSegment();
        continue;
      }
      seg.push(child);
    }
    flushSegment();
  }
  function resetEntries(box) { convoResidencyClear(box); box.textContent = ""; box.wsKeys = Object.create(null); }
  // A framed page draws only its newest rows (data-trimmed, frame_window.go):
  // a stream window's rows older than the box's oldest are left to the
  // history route, which pages from that row, so they never land above it.
  function entryFloor(box) {
    var o = box && box.hasAttribute && box.hasAttribute("data-trimmed") ? firstEntryEl(box) : null;
    return o ? o.getAttribute("data-entry") || "" : "";
  }
  // History owns rows older than the rendered window.
  function underFloor(key, row, floor) { return !!floor && key < floor; }
