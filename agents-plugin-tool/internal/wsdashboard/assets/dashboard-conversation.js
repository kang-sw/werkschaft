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
  // Keep fetched previews and reader disclosure state when a live call flushes.
  function callSummary(d) {
    var s = d.firstElementChild;
    return s && s.tagName === "SUMMARY" ? s : null;
  }
  function childByClass(el, cls) {
    for (var c = el.firstElementChild; c; c = c.nextElementSibling) if (c.classList && c.classList.contains(cls)) return c;
    return null;
  }
  function liveCallStore() { var h = typeof doc !== "undefined" && doc ? doc : globalThis; return h._wsLiveCallStore || (h._wsLiveCallStore = { map: Object.create(null), order: [] }); }
  function liveCallStashPut(k, d) {
    if (!k || !d) return;
    var s = liveCallStore(); if (!s.map[k]) s.order.push(k); s.map[k] = d;
    // Pending output markers alone must not evict a reader's open preview.
    // One complete live snapshot names at most 5 batches * 32 calls. Keep
    // that full handoff, including a snapshot with more than 64 open calls.
    while (s.order.length > 160) {
      var victim = s.order[0], priority = liveCallPriority(s.map[victim]);
      for (var i = 1; i < s.order.length; i++) {
        var next = liveCallPriority(s.map[s.order[i]]);
        if (next < priority) { victim = s.order[i]; priority = next; }
      }
      delete s.map[victim]; s.order.splice(s.order.indexOf(victim), 1);
    }
  }
  function liveCallPriority(d) {
    var items = childByClass(d, "conv-audit-items");
    return d.open ? 3 : d.hasAttribute("data-au-preview") || (items && items.children.length) ? 2 : 1;
  }
  // Read the bounded mounted entry window, rather than retaining an unbounded
  // tombstone set. Persisted calls win even when a later live SSE is stale.
  function suppressPersistedLiveCalls(fresh) {
    var entries = typeof region === "function" ? region("entries") : null;
    var byKey = Object.create(null);
    collectCallDetails(entries, byKey);
    var calls = fresh && fresh.querySelectorAll ? fresh.querySelectorAll("details.au-call-details[data-key]") : [];
    for (var i = 0; i < calls.length; i++) {
      var d = calls[i];
      if (!byKey[d.getAttribute("data-key")]) continue;
      var row = d.parentNode;
      if (row && row.tagName === "LI") row.remove();
      else d.remove();
    }
  }
  function pruneEmptyLiveGroups(root) {
    var heads = root && root.querySelectorAll ? root.querySelectorAll(".au-do-head[data-do-group]") : [];
    for (var i = 0; i < heads.length; i++) {
      var head = heads[i], row = head.parentNode, list = row && row.parentNode;
      if (!list) continue;
      var children = list.querySelectorAll(".au-do-child[data-do-id]"), keep = false;
      for (var j = 0; j < children.length; j++) {
        if (children[j].getAttribute("data-do-id") === head.getAttribute("data-do-group")) { keep = true; break; }
      }
      if (!keep) row.remove();
    }
  }
  function liveCallStashTake(k) {
    var s = liveCallStore(), d = s.map[k] || null;
    if (d) { delete s.map[k]; var i = s.order.indexOf(k); if (i >= 0) s.order.splice(i, 1); }
    return d;
  }
  function flushCallDetailsUpdated(updated) { for (var i = 0; updated && i < updated.length; i++) emitAuditEvent("ws-call-details-updated", updated[i]); }
  function collectCallDetails(root, byKey) {
    var list = root && root.querySelectorAll ? root.querySelectorAll("details.au-call-details[data-key]") : [];
    for (var i = 0; i < list.length; i++) { var k = list[i].getAttribute("data-key"); if (!byKey[k]) byKey[k] = list[i]; }
  }
  // syncCallSummary patches the live summary to the fresh one field by
  // field: status class, icon, name, and the duration and token cells. The
  // attached-events count (+N) cell and the keyboard cursor/selection classes
  // (au-cur, au-sel) belong to the live node.
  function syncCallSummary(cur, fresh) {
    var hydrated = cur.hasAttribute("data-au-hydrated"), keepFail = hydrated && cur.classList.contains("au-fail") && !fresh.classList.contains("au-fail");
    var changed = false, cls = fresh.getAttribute("class") || "";
    if (keepFail) cls = cls.replace(/\bau-done\b/g, "").replace(/\s+/g, " ").trim() + " au-fail";
    if (cur.classList.contains("au-cur")) cls += " au-cur";
    if (cur.classList.contains("au-sel")) cls += " au-sel";
    if ((cur.getAttribute("class") || "") !== cls) { cur.setAttribute("class", cls); changed = true; }
    [".row-icon", ".row-content", ".au-dur", ".au-tok"].forEach(function (sel) {
      var o = cur.querySelector(sel), f = fresh.querySelector(sel);
      if (!o || !f || o.outerHTML === f.outerHTML) return;
      if (hydrated) {
        if (sel === ".row-icon" && keepFail) return;
        if ((sel === ".au-dur" || sel === ".au-tok") && o.textContent.trim() && !f.textContent.trim()) return;
        if (sel === ".au-tok" && o.getAttribute("title") && !f.getAttribute("title")) {
          if (o.textContent !== f.textContent) { o.textContent = f.textContent; changed = true; }
          return;
        }
      }
      o.parentNode.replaceChild(f, o); changed = true;
    });
    return changed;
  }
  function syncCallDetails(cur, fresh, updated, completed) {
    var cs = callSummary(cur), fs = callSummary(fresh);
    if (!cs || !fs) return;
    var changed = syncCallSummary(cs, fs);
    // A preview already loaded in the live node may be longer than the
    // server's argument preview; only an input it never had is added.
    var fin = childByClass(fresh, "au-call-input");
    if (fin && !childByClass(cur, "au-call-input")) { cur.insertBefore(fin, cs.nextSibling); changed = true; }
    if ((changed || completed) && (cur.hasAttribute("data-au-out-pending") || cur.hasAttribute("data-au-out-inflight")) && updated) updated.push({ el: cur, completed: !!completed });
  }
  function graftLiveCalls(old, n, updated, extra) {
    var res = { grafted: 0 };
    if (!n || !n.querySelectorAll) return res;
    if (old && old.querySelectorAll) {
      var oldItems = childByClass(old, "conv-audit-items"), newItems = childByClass(n, "conv-audit-items");
      if (oldItems && newItems && oldItems !== newItems) n.replaceChild(oldItems, newItems);
    }
    var fresh = n.querySelectorAll("details.au-call-details[data-key]");
    if (!fresh.length) return res;
    var byKey = Object.create(null);
    collectCallDetails(old, byKey); collectCallDetails(extra, byKey);
    var turnCompleted = !!(n.classList.contains("au-tools") && n.hasAttribute("data-entry") && n.getAttribute("data-key") !== "tools-live");
    for (var i = 0; i < fresh.length; i++) {
      var f = fresh[i], k = f.getAttribute("data-key"), cur = byKey[k] || liveCallStashTake(k);
      if (!cur || cur === f) continue;
      delete byKey[k]; liveCallStashTake(k);
      syncCallDetails(cur, f, updated, turnCompleted);
      var previous = cur.parentNode;
      f.parentNode.replaceChild(cur, f);
      if (previous && previous.tagName === "LI" && !previous.children.length) previous.remove();
      res.grafted++;
    }
    pruneEmptyLiveGroups(extra);
    return res;
  }
  function patchLiveBubble(cur, fresh) {
    var body = childByClass(cur, "bub"), next = childByClass(fresh, "bub");
    if (body.getAttribute("data-live-h") !== next.getAttribute("data-live-h")) {
      cur.replaceChild(next, body);
      return;
    }
    var caret = childByClass(body, "caret"), nextCaret = childByClass(next, "caret");
    if (caret && !nextCaret) caret.remove();
    else if (!caret && nextCaret) body.appendChild(nextCaret);
  }
  // Held snapshots change metadata independently of their decoded images.
  function patchHeldNode(cur, fresh) {
    if (cur.isEqualNode(fresh)) return;
    if (cur.nodeType !== fresh.nodeType || cur.nodeName !== fresh.nodeName) {
      cur.parentNode.replaceChild(fresh, cur); return;
    }
    if (cur.nodeType !== 1) { cur.textContent = fresh.textContent; return; }
    // A cached tool-call node keeps its identity even after its live turn ends.
    // Positional reconciliation must not turn it into a different keyed call.
    if (cur.hasAttribute("data-key") && fresh.hasAttribute("data-key") &&
        cur.getAttribute("data-key") !== fresh.getAttribute("data-key")) {
      cur.parentNode.replaceChild(fresh, cur); return;
    }
    Array.from(cur.attributes).forEach(function (a) {
      if (!fresh.hasAttribute(a.name)) cur.removeAttribute(a.name);
    });
    Array.from(fresh.attributes).forEach(function (a) {
      if (cur.getAttribute(a.name) !== a.value) cur.setAttribute(a.name, a.value);
    });
    var old = Array.from(cur.childNodes), next = Array.from(fresh.childNodes);
    var unused = new Set(old), cursor = old[0] || null;
    var reserved = new Set(old.filter(function (o) { return next.some(function (n) { return o.isEqualNode(n); }); }));
    next.forEach(function (n, i) {
      var match = old.find(function (o) { return unused.has(o) && o.isEqualNode(n); });
      if (!match && unused.has(old[i]) && !reserved.has(old[i])) match = old[i];
      if (!match) { cur.insertBefore(n, cursor); return; }
      unused.delete(match);
      if (match !== cursor) cur.insertBefore(match, cursor);
      patchHeldNode(match, n);
      cursor = (match.parentNode === cur ? match : n).nextSibling;
    });
    unused.forEach(function (n) { n.remove(); });
  }
  function liveReplyKey(node) {
    if (node.classList.contains("au-tools") && node.getAttribute("data-key") === "tools-live") return "tools-live";
    var seg = node.getAttribute("data-live-seg");
    if (seg !== null) return "seg:" + seg;
    if (node.classList.contains("held") && node.hasAttribute("data-entry")) return "held:" + node.getAttribute("data-entry");
    if (node.classList.contains("sentdata")) return "sent";
    return null;
  }
  // The composer owns optimistic bubbles until a snapshot includes their ID.
  function clientOutboxNode(node) {
    return typeof outbox !== "undefined" && outbox.some(function (m) { return m.el === node; });
  }
  function patchLiveReply(cur, fresh) {
    if (!cur || !fresh) return false;
    var incoming = Array.from(fresh.children), byKey = new Map(), steeredFrom = new Set();
    incoming.forEach(function (node) {
      var key = liveReplyKey(node);
      if (key !== null) byKey.set(key, node);
      var sf = node.getAttribute && node.getAttribute("data-steered-from");
      if (sf) steeredFrom.add(sf);
    });
    var sameReply = byKey.get("seg:0")?.getAttribute("data-live-start") ===
      cur.querySelector('[data-live-seg="0"]')?.getAttribute("data-live-start");
    var kept = new Map();
    Array.from(cur.children).forEach(function (node) {
      var key = liveReplyKey(node);
      var id = key && key.indexOf("held:") === 0 ? key.slice(5) : "";
      if (id && steeredFrom.has(id) && clientOutboxNode(node)) {
        var pending = outbox.find(function (m) { return m.el === node; });
        if (pending) { pending.el = null; outboxDrop(pending); }
        node.remove();
      } else if (byKey.has(key) && (sameReply || !node.hasAttribute("data-live-seg")) && (key !== "sent" || node.isEqualNode(byKey.get(key)))) kept.set(key, node);
      else if (!clientOutboxNode(node) || byKey.has(key)) node.remove();
    });
    var cursor = cur.firstElementChild;
    incoming.forEach(function (node) {
      var live = kept.get(liveReplyKey(node));
      if (!live) { cur.insertBefore(node, cursor); return; }
      if (node.hasAttribute("data-live-seg")) patchLiveBubble(live, node);
      else {
        patchHeldNode(live, node);
        if (clientOutboxNode(live)) {
          var pending = outbox.find(function (m) { return m.el === live; });
          pending.el = null;
          outboxDrop(pending);
        }
      }
      if (live !== cursor) cur.insertBefore(live, cursor);
      cursor = live.nextElementSibling;
    });
    Array.from(cur.attributes).forEach(function (attr) {
      if (!fresh.hasAttribute(attr.name)) cur.removeAttribute(attr.name);
    });
    Array.from(fresh.attributes).forEach(function (attr) {
      if (cur.getAttribute(attr.name) !== attr.value) cur.setAttribute(attr.name, attr.value);
    });
    return true;
  }
  function swapConvLive(el, html) {
    var updated = [], oldTurn = el.querySelector ? el.querySelector(".au-tools[data-key=\"tools-live\"]") : null;
    var src = typeof frag === "function" ? frag(html) : null;
    if (!src) { el.innerHTML = html; restoreOpen(el); fmtTimes(el); if (typeof sweepOutImgs === "function") sweepOutImgs(el); return; }
    var clive = src.querySelector ? src.querySelector(".clive") : null;
    var newTurn = src.querySelector ? src.querySelector(".au-tools[data-key=\"tools-live\"]") : null;
    suppressPersistedLiveCalls(newTurn);
    pruneEmptyLiveGroups(newTurn);
    if (newTurn) graftLiveCalls(el, newTurn, updated);
    if (oldTurn) {
      var leftovers = el.querySelectorAll ? el.querySelectorAll("details.au-call-details[data-key]") : [];
      for (var i = 0; i < leftovers.length; i++) {
        var d = leftovers[i], items = childByClass(d, "conv-audit-items");
        if (d.open || d.hasAttribute("data-au-preview") || d.hasAttribute("data-au-out-pending") ||
            d.hasAttribute("data-au-out-inflight") || (items && items.children && items.children.length)) liveCallStashPut(d.getAttribute("data-key"), d);
      }
    }
    if (!patchLiveReply(el.querySelector && el.querySelector(".clive"), clive)) {
      el.textContent = ""; el.appendChild(src);
    }
    restoreOpen(el); fmtTimes(el); if (typeof sweepOutImgs === "function") sweepOutImgs(el);
    flushCallDetailsUpdated(updated);
  }
  // mergeEntries inserts each node of src whose name box lacks at its sorted
  // place and returns inserted/replaced nodes, in order. Existing entries
  // stay put unless their mail-wake presentation changes: a hidden mail
  // marker must replace its row (and restore it when the association expires).
  function mergeEntries(box, src, changed) {
    var added = [], updated = [], liveReg = typeof region === "function" ? region("convlive") : null;
    var liveTurn = liveReg && liveReg.querySelector ? liveReg.querySelector(".au-tools[data-key=\"tools-live\"]") : null;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convo", "mergeEntries") : null;
    try {
      var have = entryKeys(box);
      convoWBIndex(box);
      Array.prototype.slice.call(src.children).forEach(function (n) {
        var k = n.getAttribute("data-entry");
        if (!k) return;
        var old = have[k], isLiveHandoff = n.classList.contains("au-tools") && n.hasAttribute("data-entry");
        if (old && old.wsRange) old = convoIsolate(box, old, k) || old;
        if (old) {
          // Full refreshes may cross a renderer upgrade without a keyed baseline.
          // Replace a literal reply once; preserve mounted/lazy frames thereafter.
          var missingView = n.querySelector(".doc-frame") && !old.querySelector(".doc-frame");
          if (!convoEntrySpacer(old) && !missingView && !(changed && changed[k]) &&
              old.getAttribute("data-mail-wake") === n.getAttribute("data-mail-wake")) return;
          graftLiveCalls(old, n, updated, isLiveHandoff ? liveTurn : null);
          convoWBRemove(box, old);
          box.replaceChild(n, old);
          if (old.wsRange) convoSpacers.delete(old);
          if (convoEntryHTML) convoEntryHTML.delete(k);
        } else {
          // New entries are usually the newest (live) or the oldest (history),
          // so walk back from the end strictly over [data-entry] siblings.
          var c = box.lastElementChild;
          while (c && (!c.getAttribute || !c.getAttribute("data-entry"))) c = c.previousElementSibling;
          while (c && c.getAttribute("data-entry") > k) {
            var prev = c.previousElementSibling;
            while (prev && (!prev.getAttribute || !prev.getAttribute("data-entry"))) prev = prev.previousElementSibling;
            c = prev;
          }
          // A range spacer spanning k splits so n lands between its halves.
          if (c && c.wsRange && c.getAttribute("data-last") > k) c = convoSplit(box, c, convoBound(c.wsRange.items, k))[0];
          var nextSib = c ? c.nextSibling : box.firstChild;
          if (isLiveHandoff) graftLiveCalls(null, n, updated, liveTurn);
          box.insertBefore(n, nextSib);
        }
        have[k] = n; convoWBPut(box, n); added.push(n); restoreOpen(n); fmtTimes(n);
        // Register finished reply frames at insertion, including an empty-band boot.
        if (typeof convoFramesSync === "function") convoFramesSync();
        if (typeof convoFrameScan === "function") convoFrameScan(n);
        if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(n);
        hydrateRestoreBundles(n);
      });
      syncPairedToolRows(box);
      flushCallDetailsUpdated(updated);
      if (added.length) convoDateScan = true;
      if (box === entriesBox()) queueConvoResidency(box);
      return added;
    } finally {
      if (jTok) WsJank.end(jTok, { count: added.length });
    }
  }
  // gapped reports a newest window (nbox) that does not reach what box
  // holds: its oldest entry is newer than box's newest, so entries between
  // them, missed while a stream was down, are in neither.
  function gapped(box, nbox) {
    var first = firstEntryEl(nbox);
    return gappedKey(box, first && first.getAttribute("data-entry"));
  }
  function gappedKey(box, oldest) {
    var last = lastEntryEl(box);
    return !!(last && oldest && oldest > (last.getAttribute("data-last") || last.getAttribute("data-entry")));
  }

  // --- row-owned quiet date separators ---------------------------------------
  // Pure local-calendar boundary planning lives in the generated classic
  // module conv-date-separator-classic.mjs (WsConvDateSeparator), loaded ahead
  // of this fragment. Rows stay the only direct children of .centries: the
  // header is the row's first child (never a spacer or unkeyed .centries
  // child), its text stays accessible, and its hairlines are presentational.
  // Timeline mutations set convoDateScan; the residency read/write pass plans
  // headers from resident rows and applies them in the write phase using the
  // same geometry snapshot, retaining logical timestamps and measured
  // separator height in scalar range items.
  var WsDateSep = (function () {
    var c = typeof WsConvDateSeparator !== "undefined" ? WsConvDateSeparator
      : (typeof window !== "undefined" ? window.WsConvDateSeparator : null);
    return c && typeof c.planDateHeaders === "function" && typeof c.parseTimestamp === "function" ? c : null;
  })();
  var convoDateScan = true;
  var CONVO_DATE_CLASS = "conv-date-sep";
  var CONVO_DATE_BODY_CLASS = "conv-date-body";
  function convoDateRowTime(row) {
    if (!WsDateSep || !row) return null;
    var time = row.querySelector ? row.querySelector("time[data-ms]") : null;
    return WsDateSep.parseTimestamp(row.getAttribute ? row.getAttribute("data-at") : "", time ? time.getAttribute("data-ms") : null);
  }
  function convoDateRowHidden(row) {
    if (!row) return true;
    if (row.hidden || (row.hasAttribute && row.hasAttribute("hidden"))) return true;
    var style = typeof window.getComputedStyle === "function" ? window.getComputedStyle(row) : null;
    return !!(style && style.display === "none");
  }
  function convoDateWrapsBody(row) {
    return !!(row && row.classList && (row.classList.contains("cardref") || row.classList.contains("d-pdeny")));
  }
  function convoDateHeaderOf(row) {
    for (var c = row && row.firstElementChild; c; c = c.nextElementSibling) {
      if (c.classList && c.classList.contains(CONVO_DATE_CLASS)) return c;
    }
    return null;
  }
  function convoDateHeaderMake(day, label) {
    var box = doc.createElement("div");
    box.className = CONVO_DATE_CLASS;
    box.setAttribute("data-conv-date", day);
    var left = doc.createElement("span");
    left.className = "conv-date-rule";
    left.setAttribute("aria-hidden", "true");
    var text = doc.createElement("span");
    text.className = "conv-date-label";
    text.textContent = label;
    var right = doc.createElement("span");
    right.className = "conv-date-rule";
    right.setAttribute("aria-hidden", "true");
    box.appendChild(left); box.appendChild(text); box.appendChild(right);
    return box;
  }
  // Cardref roots paint card chrome and lay children in a flex row; with a
  // header the original children move into a body wrapper that keeps the card
  // while the row root stacks header above it vertically.
  function convoDateWrapBody(row) {
    if (childByClass(row, CONVO_DATE_BODY_CLASS)) return;
    var hdr = convoDateHeaderOf(row);
    var body = doc.createElement("div");
    body.className = CONVO_DATE_BODY_CLASS;
    var nodes = [];
    for (var c = row.firstChild; c; c = c.nextSibling) if (c !== hdr) nodes.push(c);
    for (var i = 0; i < nodes.length; i++) body.appendChild(nodes[i]);
    row.appendChild(body);
  }
  function convoDateUnwrapBody(row) {
    var body = childByClass(row, CONVO_DATE_BODY_CLASS);
    if (!body) return;
    while (body.firstChild) row.insertBefore(body.firstChild, body);
    row.removeChild(body);
  }
  function convoDateApply(row, plan) {
    var hdr = convoDateHeaderOf(row), changed = false;
    var body = childByClass(row, CONVO_DATE_BODY_CLASS);
    var isWrapped = convoDateWrapsBody(row);
    if (!plan) {
      if (hdr) { row.removeChild(hdr); changed = true; }
      if (row.hasAttribute && row.hasAttribute("data-date-sep")) { row.removeAttribute("data-date-sep"); changed = true; }
      if (body) { convoDateUnwrapBody(row); changed = true; }
      return changed;
    }
    if (row.getAttribute("data-date-sep") !== plan.day) { row.setAttribute("data-date-sep", plan.day); changed = true; }
    if (!hdr) {
      if (isWrapped && !body) { convoDateWrapBody(row); body = childByClass(row, CONVO_DATE_BODY_CLASS); changed = true; }
      hdr = convoDateHeaderMake(plan.day, plan.label);
      row.insertBefore(hdr, row.firstChild);
      changed = true;
    } else {
      if (hdr.getAttribute("data-conv-date") !== plan.day) { hdr.setAttribute("data-conv-date", plan.day); changed = true; }
      var label = hdr.querySelector ? hdr.querySelector(".conv-date-label") : null;
      if (label && label.textContent !== plan.label) { label.textContent = plan.label; changed = true; }
      if (isWrapped && !body) { convoDateWrapBody(row); changed = true; }
      else if (!isWrapped && body) { convoDateUnwrapBody(row); changed = true; }
    }
    return changed;
  }
  function convoDateFormat(ms) {
    if (typeof wsDtf !== "function") return "";
    var f = wsDtf("d");
    return f && typeof f.format === "function" ? f.format(ms) : "";
  }
  // Header flow height inside row (margin + box + row gap), measured only in
  // read phases. Zero when no header is present. Gap applies only when the
  // row is actually a column flex or grid container: block rows can retain a
  // computed row-gap that creates no spacing.
  function convoDateFlowGap(style) {
    if (!style) return 0;
    var display = style.display || "";
    if (display !== "grid" && display !== "inline-grid") {
      if (display !== "flex" && display !== "inline-flex") return 0;
      var dir = style.flexDirection || "row";
      if (dir === "row" || dir === "row-reverse") return 0;
    }
    return parseFloat(style.rowGap) || 0;
  }
  function convoDateHeaderFlow(row) {
    var hdr = convoDateHeaderOf(row);
    if (!hdr) return 0;
    var hs = window.getComputedStyle(hdr), hr = hdr.getBoundingClientRect();
    var rs = window.getComputedStyle(row);
    return hr.height + (parseFloat(hs.marginTop) || 0) + (parseFloat(hs.marginBottom) || 0) + convoDateFlowGap(rs);
  }
  function convoReadingAnchorFlow(row) {
    // A continuation break exposes the topic bar as well as a possible date
    // header. Keep the reading body fixed while either leading surface changes.
    var topic = row.classList.contains("wbupdate") && childByClass(row, "wbupdate-topic");
    var body = topic && childByClass(topic, "wbupdate-rows");
    return body ? body.getBoundingClientRect().top - row.getBoundingClientRect().top : convoDateHeaderFlow(row);
  }
  function convoDateAnchor(box, view) {
    for (var c = box.firstElementChild; c; c = c.nextElementSibling) {
      if (c.wsRange || !c.getAttribute("data-entry")) continue;
      var r = c.getBoundingClientRect();
      if (!r.width && !r.height) continue;
      if (r.bottom > view.top) return { node: c, rect: r };
    }
    return null;
  }
  // Plan headers for the resident sequence after this pass's evictions and
  // restorations. Restored rows take their logical timestamp from the range
  // item scalar metadata; spacers themselves never stand in for a day.
  function convoDatePlan(box, evict, restoreKeys) {
    var want = Object.create(null), ops = [], layoutChange = false;
    if (!WsDateSep) return { want: want, ops: ops, layoutChange: false };
    var evicted = Object.create(null);
    for (var i = 0; i < evict.length; i++) evicted[evict[i].k] = true;
    // Restore keys mount from the byte cache only; a cold/missing entry stays
    // represented by its spacer and must not claim a header off resident rows.
    // Resolve each restored key with a binary search instead of walking every
    // historical spacer item on ordinary appends/prepends.
    var restoreBySpacer = new Map();
    if (restoreKeys.length) {
      var rkeys = entryKeys(box);
      for (var r = 0; r < restoreKeys.length; r++) {
        var rk = restoreKeys[r];
        if (!convoEntryHTML || typeof convoEntryHTML.get(rk) !== "string") continue;
        var rsp = rkeys[rk];
        if (!rsp || !rsp.wsRange || rsp.parentNode !== box) continue;
        var ritems = rsp.wsRange.items, ri = convoBound(ritems, rk);
        if (!ritems[ri] || ritems[ri].k !== rk) continue;
        var bucket = restoreBySpacer.get(rsp);
        if (!bucket) { bucket = []; restoreBySpacer.set(rsp, bucket); }
        bucket.push(ritems[ri]);
      }
      restoreBySpacer.forEach(function (bucket) {
        bucket.sort(function (a, b) { return a.k < b.k ? -1 : a.k > b.k ? 1 : 0; });
      });
    }
    var items = [];
    for (var c = box.firstElementChild; c; c = c.nextElementSibling) {
      if (c.wsRange) {
        var bucket = restoreBySpacer.get(c);
        if (!bucket) continue;
        for (var j = 0; j < bucket.length; j++) {
          var it = bucket[j];
          var rts = typeof it.ts === "number" && isFinite(it.ts) && it.ts > 0
            ? it.ts : WsDateSep.parseTimestamp(it.at, null);
          items.push({ key: it.k, ts: rts, hidden: it.v === 0, virtual: true });
        }
        continue;
      }
      var k = c.getAttribute("data-entry");
      if (!k || evicted[k]) continue;
      var ts = convoDateRowTime(c);
      if (ts === null) { items.push({ key: k, ts: null, hidden: false, row: c }); continue; }
      items.push({ key: k, ts: ts, hidden: convoDateRowHidden(c), row: c });
    }
    var plan = WsDateSep.planDateHeaders(items.map(function (x) {
      return { key: x.key, at: x.ts === null ? "" : x.ts, hidden: x.hidden };
    }), convoDateFormat);
    plan.forEach(function (p) { want[p.key] = p; });
    items.forEach(function (x) {
      if (x.virtual) { if (want[x.key]) layoutChange = true; return; }
      var p = want[x.key] || null;
      var hdr = convoDateHeaderOf(x.row);
      var body = childByClass(x.row, CONVO_DATE_BODY_CLASS);
      var rowDay = x.row.getAttribute("data-date-sep") || "";
      var lbl = hdr && hdr.querySelector ? hdr.querySelector(".conv-date-label") : null;
      var changed;
      if (p) {
        changed = !hdr || rowDay !== p.day || (hdr.getAttribute("data-conv-date") || "") !== p.day ||
          !lbl || lbl.textContent !== p.label ||
          (convoDateWrapsBody(x.row) && !body);
        if (changed && !hdr) layoutChange = true;
      } else {
        changed = !!hdr || !!rowDay || !!body;
        if (changed && hdr) layoutChange = true;
      }
      if (changed) ops.push({ row: x.row, key: x.key, plan: p });
    });
    return { want: want, ops: ops, layoutChange: layoutChange };
  }

  // Off-screen entries fold into scalar range spacers; no detached row survives.
  // Adjacent evicted rows share one spacer, so a pinned session's spacer count
  // stays bounded however much history it evicts.
  var ENTRY_CAP = 150, CONVO_RESTORE_MARGIN = 600;
  var convoResidencyLedger = window.wsResidencyLedger;
  // /history?n=50&before=<next key> can recover either edge of the window.
  // Cache pressure may therefore drop HTML without making history unreachable.
  var convoEntryHTML = convoResidencyLedger && convoResidencyLedger.createByteCache("conversation", { name: "conversation-entries", droppable: true });
  var convoResidencyBox = null, convoResidencyEpoch = 0, convoResidencyObserver = null;
  // Mounted rows only (its size is the mounted count): key -> { node, count, sig }.
  // A row is counted once when its node appears; leases move only when its
  // protection signature changes. Only dirty, selected and leased rows are
  // rechecked, and rows are rescanned only after membership changes.
  var convoResidencyRows = new Map(), convoColdPending = "", convoManualLoad = null;
  // Maps keyed and valued by the same item read like sets without .add, which
  // the frontend contract checker reads as a DOM write in read phases.
  var convoSpacers = new Map(), convoDirty = new Map(), convoLeased = new Set(), convoScan = true, convoSpacerNodes = 0;
  function convoEntrySpacer(node) { return node.hasAttribute("data-convo-spacer"); }
  function convoEntryOwner(key) { return "convo:" + key; }
  function convoResidencyClear(box) {
    var wbBox = box || convoResidencyBox;
    if (wbBox && wbBox.wsWBNeighbors) { wbBox.wsWBNeighbors.clear(); delete wbBox.wsWBNeighbors; }
    if (wbBox) delete wbBox.wsWBReady;
    if (box && box !== convoResidencyBox) return;
    convoResidencyEpoch++;
    window.wsLayoutScheduler.cancelOwner("conversation-residency");
    if (convoManualLoad) convoManualLoad.remove();
    convoManualLoad = null;
    if (convoResidencyObserver) convoResidencyObserver.disconnect();
    convoResidencyObserver = null; convoResidencyBox = null; convoColdPending = "";
    if (convoEntryHTML) convoEntryHTML.clear();
    if (convoResidencyLedger) {
      convoResidencyRows.forEach(function (_, key) {
        convoResidencyLedger.deleteSurfaceItemNodes("conversation", key);
        convoResidencyLedger.disposeOwner(convoEntryOwner(key));
      });
      convoResidencyLedger.deleteSurfaceItemNodes("conversation", "~spacers");
    }
    convoResidencyRows.clear(); convoSpacers.clear(); convoDirty.clear(); convoLeased.clear();
    convoScan = true; convoSpacerNodes = 0; convoDateScan = true;
  }
  // sel, when given, is the read pass's set of selected rows.
  function convoEntryProtection(row, sel) {
    var reasons = [], focus = doc.activeElement, selected = !!sel && sel.has(row);
    if (row.wsConvoComposing || focus && row.contains(focus)) reasons.push("focus-ime");
    var draft = Array.from(row.querySelectorAll("textarea, input, [contenteditable]")).some(function (input) {
      if (input.matches('input[type="checkbox"], input[type="radio"], input[type="button"], input[type="submit"], input[type="hidden"]')) return false;
      return !!String(input.value || (input.isContentEditable ? input.textContent : "") || "").trim();
    });
    if (draft && reasons.indexOf("focus-ime") < 0) reasons.push("focus-ime");
    var selection = !sel && window.getSelection && window.getSelection();
    if (selection && !selection.isCollapsed) {
      selected = row.contains(selection.anchorNode) || row.contains(selection.focusNode);
      for (var i = 0; !selected && i < selection.rangeCount; i++) {
        try { selected = selection.getRangeAt(i).intersectsNode(row); } catch (_) {}
      }
    }
    if (selected) reasons.push("selection");
    if (row.querySelector('.wb-asks, .card.ask:not(.done):not(.answered), [data-ask-open], [data-status="open"], .perm-actions, .approval-actions, .permwait, [data-approval-pending]')) reasons.push("open-ask");
    return reasons;
  }
  function convoRowOf(box, node) {
    while (node && node.parentNode !== box) node = node.parentNode;
    return node && !node.wsRange && node.getAttribute && node.getAttribute("data-entry") ? node : null;
  }
  // The first or last mounted row of box.
  function convoEndRow(box, first) {
    var c = first ? box.firstElementChild : box.lastElementChild;
    while (c && (c.wsRange || !c.getAttribute("data-entry"))) c = first ? c.nextElementSibling : c.previousElementSibling;
    return c;
  }
  // Whether a non-collapsed selection touches box, ends or ranges alike.
  function convoSelIn(box, sel) {
    if (!box || !sel || sel.isCollapsed) return false;
    if (box.contains(sel.anchorNode) || box.contains(sel.focusNode)) return true;
    for (var i = 0; i < sel.rangeCount; i++) { try { if (sel.getRangeAt(i).intersectsNode(box)) return true; } catch (_) {} }
    return false;
  }
  // Rows holding a non-collapsed selection's ends, and every row between them;
  // a range that starts before box or ends after it runs to its first or last row.
  function convoSelected(box) {
    var sel = window.getSelection && window.getSelection(), out = new Map(), ends = [];
    if (!sel || sel.isCollapsed) return out;
    [sel.anchorNode, sel.focusNode].forEach(function (n) { if ((n = convoRowOf(box, n))) ends.push(n); });
    for (var i = 0; i < sel.rangeCount; i++) {
      try {
        var r = sel.getRangeAt(i), a = convoRowOf(box, r.startContainer), b = convoRowOf(box, r.endContainer);
        if ((!a || !b) && r.intersectsNode(box)) { a = a || convoEndRow(box, true); b = b || convoEndRow(box, false); }
        [a, b].forEach(function (n) { if (n) ends.push(n); });
      } catch (_) {}
    }
    if (!ends.length) return out;
    ends.sort(function (a, b) { return a.getAttribute("data-entry") < b.getAttribute("data-entry") ? -1 : 1; });
    for (var c = ends[0]; c; c = c.nextElementSibling) {
      if (!c.wsRange) out.set(c, c);
      if (c === ends[ends.length - 1]) break;
    }
    return out;
  }
  // A range spacer stands for consecutive evicted rows. wsRange.items holds
  // { k, at, s, m, v } per row in key order: key, data-at, flow height including
  // margins, top margin, and whether it took flex space (ConvoScroll reads
  // these to place a key inside the range). In a flex column the range
  // occupies exactly sum + (vis - 1) * gap, and nothing when no row was shown.
  function convoSpacerSync(sp) {
    var r = sp.wsRange, items = r.items, h = r.vis ? r.sum + (r.vis - 1) * r.gap : 0;
    sp.setAttribute("data-entry", items[0].k);
    sp.setAttribute("data-cursor", items[0].k);
    sp.setAttribute("data-last", items[items.length - 1].k);
    sp.setAttribute("data-count", String(items.length));
    sp.setAttribute("data-height", String(h));
    if (items[0].at) sp.setAttribute("data-at", items[0].at); else sp.removeAttribute("data-at");
    sp.style.height = h + "px";
    sp.hidden = !r.vis;
  }
  function convoRangeAdd(r, items, sign) {
    items.forEach(function (it) { r.sum += sign * it.s; r.vis += sign * it.v; });
  }
  function convoSpacerMake(box, items, gap) {
    var sp = doc.createElement("div"), keys = entryKeys(box);
    sp.setAttribute("data-convo-spacer", ""); sp.setAttribute("aria-hidden", "true");
    sp.style.marginTop = "0px"; sp.style.marginBottom = "0px";
    sp.wsRange = { items: items, sum: 0, vis: 0, gap: gap };
    convoRangeAdd(sp.wsRange, items, 1);
    items.forEach(function (it) { keys[it.k] = sp; });
    convoSpacers.set(sp, sp); convoSpacerSync(sp);
    return sp;
  }
  // First item index whose key is >= key (keys sort in time order).
  function convoBound(items, key) {
    var lo = 0, hi = items.length;
    while (lo < hi) { var mid = (lo + hi) >> 1; if (items[mid].k < key) lo = mid + 1; else hi = mid; }
    return lo;
  }
  // convoSplit cuts sp before item i: the larger half keeps the node and only
  // the smaller half's keys move. Returns [before, after]; either may be null.
  function convoSplit(box, sp, i) {
    var r = sp.wsRange, n = r.items.length;
    if (i <= 0 || i >= n) return i <= 0 ? [null, sp] : [sp, null];
    convoWBRemove(box, sp);
    var tail = n - i >= i, moved = tail ? r.items.splice(0, i) : r.items.splice(i);
    convoRangeAdd(r, moved, -1); convoSpacerSync(sp);
    var other = convoSpacerMake(box, moved, r.gap);
    box.insertBefore(other, tail ? sp : sp.nextSibling);
    convoWBPut(box, sp); convoWBPut(box, other);
    return tail ? [other, sp] : [sp, other];
  }
  // convoIsolate returns a spacer holding only key, splitting sp around it.
  function convoIsolate(box, sp, key) {
    var i = convoBound(sp.wsRange.items, key);
    if (!sp.wsRange.items[i] || sp.wsRange.items[i].k !== key) return null;
    return convoSplit(box, convoSplit(box, sp, i)[1], 1)[0];
  }
  function convoJoin(box, a, b) {
    var big = a.wsRange.items.length >= b.wsRange.items.length ? a : b, small = big === a ? b : a, keys = entryKeys(box);
    convoWBRemove(box, a); convoWBRemove(box, b);
    small.wsRange.items.forEach(function (it) { keys[it.k] = big; });
    big.wsRange.items = a.wsRange.items.concat(b.wsRange.items);
    convoRangeAdd(big.wsRange, small.wsRange.items, 1);
    convoSpacers.delete(small); box.removeChild(small);
    convoSpacerSync(big);
    convoWBPut(box, big);
    return big;
  }
  function convoEvictInto(box, row, item, gap) {
    var prev = row.previousElementSibling, next = row.nextElementSibling, sp;
    prev = prev && prev.wsRange ? prev : null; next = next && next.wsRange ? next : null;
    convoWBRemove(box, row);
    if (!prev && !next) {
      sp = convoSpacerMake(box, [item], gap); box.replaceChild(sp, row);
      convoWBPut(box, sp); return;
    }
    sp = prev || next;
    convoWBRemove(box, sp);
    if (prev) sp.wsRange.items.push(item); else sp.wsRange.items.unshift(item);
    convoRangeAdd(sp.wsRange, [item], 1);
    entryKeys(box)[item.k] = sp; box.removeChild(row);
    if (prev && next) sp = convoJoin(box, prev, next);
    convoSpacerSync(sp);
    convoWBPut(box, sp);
  }
  // The key after item i of sp: where /history?before= recovers that item.
  function convoAfter(sp, key) {
    var items = sp.wsRange.items, i = convoBound(items, key) + 1, next = sp.nextElementSibling;
    return i < items.length ? items[i].k : next ? next.getAttribute("data-entry") || "" : "";
  }
  function convoResidencyWatch(box) {
    if (convoResidencyBox === box) return;
    convoResidencyClear();
    convoResidencyBox = box;
    if (window.MutationObserver) {
      // Rows are replaced whole, so row membership is the only signal; streamed
      // text inside a row must not queue a residency pass.
      convoResidencyObserver = new window.MutationObserver(function () { convoScan = true; queueConvoResidency(box); });
      convoResidencyObserver.observe(box, { childList: true });
    }
  }
  // An edge walk yields the next unprotected mounted row wholly outside the
  // viewport, from the top (down) or bottom, and stops at the first row that
  // is not; the top walk records that row as the anchor when it is visible.
  // A row with no box (display: none) reads a zero rect, not its place: it
  // leaves with the next laid-out row past it (hid), or stays by the viewport.
  function convoEdge(box, view, held, down, pass) {
    var c = down ? box.firstElementChild : box.lastElementChild, center = (view.top + view.bottom) / 2;
    return function () {
      var hid = [];
      for (; c; c = down ? c.nextElementSibling : c.previousElementSibling) {
        var k = c.getAttribute("data-entry");
        if (!k || c.wsRange || held.has(k)) continue;
        var row = c, r = row.getBoundingClientRect();
        if (!r.width && !r.height) { hid.push({ node: row, k: k, down: down, item: { k: k, at: row.getAttribute("data-at") || "", ts: convoDateRowTime(row), s: 0, m: 0, v: 0, sep: 0 } }); continue; }
        if (down ? r.bottom > view.top : r.top < view.bottom) {
          if (down && r.top < view.bottom) pass.anchor = { node: row, rect: r };
          c = null; return null;
        }
        c = down ? c.nextElementSibling : c.previousElementSibling;
        return { node: row, k: k, rect: r, down: down, d: down ? center - r.bottom : r.top - center, hid: hid };
      }
      return null;
    };
  }
  // A spacer of hidden rows has no box (a zero rect at 0, not its place): it
  // sits where a laid-out neighbour ends or starts, else it is not placed.
  function convoBesideRect(sp) {
    var p = sp.previousElementSibling, n = sp.nextElementSibling, r = p && p.getBoundingClientRect();
    if (r && (r.width || r.height)) return { top: r.bottom, bottom: r.bottom };
    r = n && n.getBoundingClientRect();
    return r && (r.width || r.height) ? { top: r.top, bottom: r.top } : null;
  }
  // Restore cursors per near spacer, split at the viewport center: items above
  // it hydrate upward, items below it downward, each nearest first.
  function convoCursors(view) {
    var center = (view.top + view.bottom) / 2, out = [];
    convoSpacers.forEach(function (sp) {
      var R = sp.wsRange, items = R.items, i = 0, r = R.vis ? sp.getBoundingClientRect() : convoBesideRect(sp), y;
      if (!r || r.bottom < view.top - CONVO_RESTORE_MARGIN || r.top > view.bottom + CONVO_RESTORE_MARGIN) return;
      y = r.top;
      if (r.bottom <= center) { i = items.length; y = r.bottom + (R.vis ? R.gap : 0); }
      else while (i < items.length && y + items[i].s <= center) { y += items[i].s + (items[i].v ? R.gap : 0); i++; }
      out.push({ sp: sp, up: i - 1, ub: y - (i > 0 && items[i - 1].v ? R.gap : 0), dn: i, dt: y });
    });
    return out;
  }
  function convoNearest(cursors, view) {
    var center = (view.top + view.bottom) / 2, best = null;
    cursors.forEach(function (c) {
      var items = c.sp.wsRange.items, u = items[c.up], w = items[c.dn];
      if (u && c.ub >= view.top - CONVO_RESTORE_MARGIN) {
        var du = Math.max(0, center - c.ub, c.ub - u.s - center);
        if (!best || du < best.d) best = { c: c, up: true, it: u, d: du };
      }
      if (w && c.dt <= view.bottom + CONVO_RESTORE_MARGIN) {
        var dw = Math.max(0, center - c.dt - w.s, c.dt - center);
        if (!best || dw < best.d) best = { c: c, up: false, it: w, d: dw };
      }
    });
    return best;
  }
  function convoResidencyRead(box) {
    if (box.isConnected === false || doc.hidden) return;
    var pane = $("convo");
    if (!pane || !pane.contains(box)) return;
    var epoch = convoResidencyEpoch, ledger = convoResidencyLedger, rows = convoResidencyRows;
    var cap = ledger ? ledger.limits().convoEntries : ENTRY_CAP;
    var dirty = convoDirty, acct = [], gone = [], leases = [], held = new Map();
    var wbMembership = [], wbRemoved = [];
    convoDirty = new Map();
    // Records pending here come from other writers: rescan membership.
    if (convoResidencyObserver && convoResidencyObserver.takeRecords().length) convoScan = true;
    if (convoScan || !convoResidencyObserver) {
      var next = new Map(), spacers = new Map();
      convoScan = false;
      for (var c = box.firstElementChild; c; c = c.nextElementSibling) {
        var k = c.getAttribute("data-entry"), prev = k && rows.get(k);
        if (!k) continue;
        if (c.wsRange) {
          spacers.set(c, c);
          if (!convoSpacers.has(c)) wbMembership.push({ row: c, hidden: false });
          continue;
        }
        if (prev && prev.node === c) { next.set(k, prev); continue; }
        next.set(k, { node: c, count: ledger ? ledger.countDomNodes(c) : 0, sig: prev ? prev.sig : "", fresh: true });
        acct.push(k); dirty.set(c, c);
        wbMembership.push({ row: c, hidden: convoDateRowHidden(c) });
      }
      rows.forEach(function (old, k) {
        if (!next.has(k)) { gone.push(k); wbRemoved.push(old.node); }
      });
      convoSpacers.forEach(function (old) { if (!spacers.has(old)) wbRemoved.push(old); });
      convoResidencyRows = rows = next; convoSpacers = spacers;
    }
    var sel = convoSelected(box), check = new Map(dirty);
    // The write pass re-checks rows through the Selection API only while a
    // selection is open: after each eviction or restore write, isCollapsed
    // forces a layout. With none open, the read pass's empty set is exact.
    var liveSel = window.getSelection && window.getSelection(), writeSel = liveSel && !liveSel.isCollapsed ? null : sel;
    sel.forEach(function (row) { check.set(row, row); });
    convoLeased.forEach(function (k) { var e = rows.get(k); if (e) check.set(e.node, e.node); });
    check.forEach(function (row) {
      var k = row.getAttribute("data-entry"), e = rows.get(k);
      if (!e || e.node !== row) return;
      var reasons = convoEntryProtection(row, sel), sig = reasons.join(",");
      if (sig) held.set(k, k);
      if (sig !== e.sig || sig && e.fresh) leases.push({ k: k, reasons: reasons, sig: sig });
      e.fresh = false;
    });
    var M = rows.size, evict = [], restore = [], pass = { anchor: null }, view = null, top = 0;
    // Within the cap and with nothing to restore, no row can move: skip geometry.
    if (M > cap || convoSpacers.size) view = pane.getBoundingClientRect();
    if (view && view.bottom > view.top) {
      var nextTop = convoEdge(box, view, held, true, pass), nextBot = convoEdge(box, view, held, false, pass);
      var t = nextTop(), b = nextBot(), cursors = convoCursors(view);
      for (;;) {
        var far = t && (!b || t.d >= b.d) ? t : b, near = convoNearest(cursors, view);
        if (far && (M > cap || near && M >= cap && near.d < far.d)) {
          var style = window.getComputedStyle(far.node), v = style.display === "none" ? 0 : 1, m = v ? parseFloat(style.marginTop) || 0 : 0;
          var item = { k: far.k, at: far.node.getAttribute("data-at") || "", ts: convoDateRowTime(far.node), v: v, m: m,
            s: v ? far.rect.height + m + (parseFloat(style.marginBottom) || 0) : 0, sep: 0 };
          if (v) {
            var eh = convoDateHeaderOf(far.node);
            if (eh) {
              var ehs = window.getComputedStyle(eh), ehr = eh.getBoundingClientRect();
              var sep = ehr.height + (parseFloat(ehs.marginTop) || 0) + (parseFloat(ehs.marginBottom) || 0) + convoDateFlowGap(style);
              if (sep > 0) { item.sep = sep; item.s = Math.max(0, item.s - sep); }
            }
          }
          far.item = item;
          Array.prototype.push.apply(evict, far.hid); evict.push(far); M -= far.hid.length + 1;
          if (far === t) t = nextTop(); else b = nextBot();
        } else if (near && M < cap) {
          var cur = near.c, step = near.it.s + (near.it.v ? cur.sp.wsRange.gap : 0);
          restore.push(near.it.k); M++;
          if (near.up) { cur.up--; cur.ub -= step; } else { cur.dn++; cur.dt += step; }
        } else break;
      }
      var gap = evict.length ? parseFloat(window.getComputedStyle(box).rowGap) || 0 : 0;
    }
    var wbInitial = box.hasAttribute("data-wb-init") || (!box.wsWBReady && !box.wsWBNeighbors);
    var wbRows = wbInitial ? Array.prototype.map.call(box.children, function (row) {
      return { row: row, hidden: convoDateRowHidden(row) };
    }) : null;
    var dateWork = null, dateLayout = false;
    if (WsDateSep && (convoDateScan || acct.length || gone.length || evict.length || restore.length)) {
      dateWork = convoDatePlan(box, evict, restore);
      convoDateScan = false;
      dateLayout = dateWork.layoutChange;
      for (var ei = 0; ei < evict.length; ei++) if (evict[ei].item && evict[ei].item.sep > 0) dateLayout = true;
    } else if (convoDateScan) {
      convoDateScan = false;
    }
    if (restore.length || dateLayout || evict.length) {
      if (restore.length) while (t) t = nextTop();
      top = pane.scrollTop;
      if ((dateLayout || evict.length) && top > 0 && !pass.anchor) {
        if (!view) view = pane.getBoundingClientRect();
        if (view && view.bottom > view.top) pass.anchor = convoDateAnchor(box, view);
      }
      if (pass.anchor) pass.anchor.offset = convoReadingAnchorFlow(pass.anchor.node);
    }
    var exhausted = !!ledger && !ledger.canAutoExpand("conversation");
    if (!acct.length && !gone.length && !leases.length && !evict.length && !restore.length &&
        !wbInitial && !(dateWork && dateWork.ops.length) &&
        exhausted === !!convoManualLoad && convoSpacers.size === convoSpacerNodes) return;
    // Evict in document order so runs append to their neighbouring spacer.
    evict = evict.filter(function (x) { return x.down; }).concat(evict.filter(function (x) { return !x.down; }).reverse());
    var anchor = pass.anchor;
    wsWritePhase(function () {
      if (epoch !== convoResidencyEpoch || box.isConnected === false) return;
      // Records pending before this write come from other writers; records
      // after it are this pass's own replacements and are discarded below.
      var external = convoResidencyObserver ? convoResidencyObserver.takeRecords().length : 0;
      // Hold planned restore HTML before eviction inserts can trim the
      // droppable cache; get() only refreshes LRU, it does not pin the entry.
      var restoreHTML = null;
      if (restore.length && convoEntryHTML) {
        restoreHTML = new Map();
        for (var ri = 0; ri < restore.length; ri++) {
          var rh = convoEntryHTML.get(restore[ri]);
          if (typeof rh === "string") restoreHTML.set(restore[ri], rh);
        }
      }
      wbRemoved.forEach(function (row) { if (row.parentNode !== box) convoWBRemove(box, row); });
      wbMembership.forEach(function (item) {
        if (item.row.parentNode === box) convoWBPut(box, item.row, item.hidden);
      });
      if (dateWork) dateWork.ops.forEach(function (op) {
        if (!convoDateApply(op.row, op.plan)) return;
        convoWBPut(box, op.row);
        if (ledger) {
          var de = rows.get(op.key);
          if (de && de.node === op.row) {
            de.count = ledger.countDomNodes(op.row);
            ledger.setSurfaceItemNodes("conversation", op.key, de.count);
          }
        }
      });
      function lease(k, reasons, sig) {
        var e = rows.get(k);
        if (!e) return;
        e.sig = sig; if (sig) convoLeased.add(k); else convoLeased.delete(k);
        ledger.syncOwnerLeases(convoEntryOwner(k), "conversation", reasons.map(function (reason) { return { reason: reason, nodes: e.count }; }));
      }
      if (ledger) {
        gone.forEach(function (k) {
          convoLeased.delete(k);
          ledger.deleteSurfaceItemNodes("conversation", k); ledger.disposeOwner(convoEntryOwner(k));
        });
        acct.forEach(function (k) { var e = rows.get(k); if (e) ledger.setSurfaceItemNodes("conversation", k, e.count); });
        leases.forEach(function (l) { lease(l.k, l.reasons, l.sig); });
      }
      evict.forEach(function (item) {
        var row = item.node;
        if (!convoEntryHTML || row.parentNode !== box || convoEntryProtection(row, writeSel).length) return;
        convoDateApply(row, null);
        var html = row.outerHTML;
        convoEntryHTML.set(item.k, html, { bytes: html.length * 2 });
        convoEvictInto(box, row, item.item, gap);
        rows.delete(item.k); convoLeased.delete(item.k);
        if (ledger) { ledger.deleteSurfaceItemNodes("conversation", item.k); ledger.disposeOwner(convoEntryOwner(item.k)); }
      });
      var cold = null, dateReconcile = false, overflowAnchor = pane.style.overflowAnchor, keys = entryKeys(box);
      var compensate = restore.length || ((dateLayout || evict.length) && pass.anchor && top > 0);
      if (compensate) pane.style.overflowAnchor = "none";
      restore.forEach(function (k) {
        var sp = keys[k], html = restoreHTML && restoreHTML.get(k);
        // Only a key that was assigned a planned header needs a follow-up
        // reconciliation pass when it cannot mount; cold entries excluded by
        // the planner must not requeue residency.
        var planned = !!(dateWork && dateWork.want[k]);
        if (!sp || !sp.wsRange || sp.parentNode !== box) { if (planned) dateReconcile = true; return; }
        if (typeof html !== "string") {
          if (planned) dateReconcile = true;
          if (!cold) cold = { k: k, cursor: convoAfter(sp, k) };
          return;
        }
        var row = entryRowNode(html, k);
        if (!row || !(sp = convoIsolate(box, sp, k))) { if (planned) dateReconcile = true; return; }
        if (dateWork) convoDateApply(row, dateWork.want[k] || null);
        convoWBRemove(box, sp);
        box.replaceChild(row, sp); convoSpacers.delete(sp); keys[k] = row;
        convoWBPut(box, row);
        convoEntryHTML.delete(k);
        rows.set(k, { node: row, count: ledger ? ledger.countDomNodes(row) : 0, sig: "" });
        if (ledger) {
          ledger.setSurfaceItemNodes("conversation", k, rows.get(k).count);
          var reasons = convoEntryProtection(row, writeSel);
          if (reasons.length) lease(k, reasons, reasons.join(","));
        }
        if (typeof convoFrameScan === "function") convoFrameScan(row);
        if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(row);
      });
      if (wbRows) {
        var wbIndex = convoWBIndex(box);
        wbRows.forEach(function (item) {
          if (item.row.parentNode === box) convoWBPut(box, item.row, item.hidden);
        });
        // Missing generated modules degrade to separate cards, never a wrong
        // cross-midnight seam, and must not leave the feed hidden.
        if (!wbIndex) Array.prototype.forEach.call(box.children, function (row) {
          convoWBFlag(row, "data-wb-cont", false); convoWBFlag(row, "data-wb-cont-next", false);
        });
        box.wsWBReady = true;
        box.removeAttribute("data-wb-init");
      }
      if (ledger && convoSpacers.size !== convoSpacerNodes) {
        convoSpacerNodes = convoSpacers.size;
        ledger.setSurfaceItemNodes("conversation", "~spacers", convoSpacerNodes);
      }
      if (compensate) {
        // Read after the restored/date-adjusted HTML lays out; never measure in the write.
        wsReadPhase(function () {
          if (epoch !== convoResidencyEpoch) return;
          var current = pane.scrollTop, delta = 0;
          if (anchor && anchor.node.parentNode === box) {
            var after = anchor.node.getBoundingClientRect();
            delta = after.top + convoReadingAnchorFlow(anchor.node) - (anchor.rect.top + (anchor.offset || 0));
          }
          wsWritePhase(function () {
            if (epoch !== convoResidencyEpoch) return;
            if (delta && current === top && (top > 0 || restore.length)) pane.scrollTop = current + delta;
            pane.style.overflowAnchor = overflowAnchor;
          });
        });
      }
      exhausted = convoResidencyLedger && !convoResidencyLedger.canAutoExpand("conversation");
      if (exhausted && !convoManualLoad) {
        convoManualLoad = doc.createElement("button");
        convoManualLoad.type = "button";
        convoManualLoad.className = "rp";
        convoManualLoad.textContent = wsT("wb.stream.older");
        convoManualLoad.addEventListener("click", function () {
          var opts = { force: true, skipNearTop: true };
          if (typeof convoManualLoad.wsCursor === "string") opts.residencyCursor = convoManualLoad.wsCursor;
          fetchHistoryPage(opts);
        });
        box.parentNode.insertBefore(convoManualLoad, box);
      } else if (!exhausted && convoManualLoad) { convoManualLoad.remove(); convoManualLoad = null; }
      if (convoManualLoad) convoManualLoad.wsCursor = cold ? cold.cursor : undefined;
      if (cold && !convoColdPending && (!convoResidencyLedger || convoResidencyLedger.canAutoExpand("conversation"))) {
        convoColdPending = cold.k;
        fetchHistoryPage({ force: true, skipNearTop: true, residencyCursor: cold.cursor }).then(function () {
          if (epoch === convoResidencyEpoch) convoColdPending = "";
        });
      }
      if (convoResidencyObserver) convoResidencyObserver.takeRecords();
      if (dateReconcile && WsDateSep) { convoDateScan = true; queueConvoResidency(box); }
      if (external) { convoScan = true; queueConvoResidency(box); }
    });
  }
  function queueConvoResidency(box) {
    box = box || entriesBox();
    if (!box) return;
    if (box !== convoResidencyBox) {
      wsWritePhase(function () { convoResidencyWatch(box); queueConvoResidency(box); }, { owner: "conversation-residency", key: "watch" });
      return;
    }
    wsReadPhase(function () { if (box === convoResidencyBox) convoResidencyRead(box); }, { owner: "conversation-residency", key: "rolling" });
  }
  // The tracker also uses merge/evict with a separate box and no history route.
  // Preserve its existing newest-only cap.
  function trimTrackerEntries(box) {
    var keys = entryKeys(box), n = Object.keys(keys).length - ENTRY_CAP;
    if (n <= 0) return false;
    for (; n > 0; n--) {
      var c = box.firstElementChild;
      while (c && (!c.getAttribute || !c.getAttribute("data-entry"))) c = c.nextSibling;
      if (!c) break;
      while (c.previousElementSibling) box.removeChild(c.previousElementSibling);
      delete keys[c.getAttribute("data-entry")];
      convoWBRemove(box, c); box.removeChild(c);
    }
    var oldest = box.firstElementChild;
    while (oldest && (!oldest.getAttribute || !oldest.getAttribute("data-entry"))) oldest = oldest.nextSibling;
    if (oldest) {
      while (oldest.previousElementSibling) box.removeChild(oldest.previousElementSibling);
    }
    return true;
  }
  function evictEntries(box) {
    if (box !== entriesBox()) return trimTrackerEntries(box);
    queueConvoResidency(box);
    return false; // Spacers preserve the history floor/cursor: no histReset.
  }
  if (typeof onSessionReset === "function") onSessionReset(function () { convoResidencyClear(); });
  if (typeof onSessionBoot === "function") onSessionBoot(function () { queueConvoResidency(); });
  if (typeof doc !== "undefined" && doc.addEventListener) {
    ["focusin", "focusout", "input", "change", "selectionchange", "compositionstart", "compositionend", "ws-entries-merged", "ws-history-page", "visibilitychange"].forEach(function (name) {
      doc.addEventListener(name, function (event) {
        // Protection only changes for rows of this box (or while one holds a
        // lease): unrelated document events queue no residency work.
        var box = convoResidencyBox, sel = name === "selectionchange" && window.getSelection && window.getSelection();
        if (/^(focus|input|change|compo)/.test(name)) {
          var row = box && convoRowOf(box, event.target);
          if (row) {
            convoDirty.set(row, row);
            if (name.indexOf("composition") === 0) row.wsConvoComposing = name === "compositionstart";
          } else if (!convoLeased.size) return;
        } else if (name === "selectionchange" && !convoLeased.size && !convoSelIn(box, sel)) return;
        queueConvoResidency();
      });
    });
    if (convoResidencyLedger) convoResidencyLedger.onExhaustionChange(function () { queueConvoResidency(); });
    queueConvoResidency();
  }
  // Canonical transport inputs never come from the formatted, history-extended
  // live DOM. A full event establishes the shell and newest window; a delta
  // replaces complete single keyed rows and may advance the server window.
  var ENTRY_SLOT = /<!--ws-entry-row-(\d+)-->/g;
  function entryInputFull(html) {
    if (typeof html !== "string" || html.indexOf("<!--ws-entry-row-") >= 0) return null;
    var src = frag(html), boxes = src.querySelectorAll(".centries");
    if (boxes.length !== 1) return null;
    var box = boxes[0], rows = Object.create(null), order = [];
    if (Array.from(box.childNodes).some(function (n) { return n.nodeType !== 1 && (n.nodeType !== 3 || n.textContent.trim()); })) return null;
    if (Array.from(box.children).some(function (n) {
      var key = n.getAttribute("data-entry");
      if (!key || rows[key]) return true;
      rows[key] = { html: n.outerHTML, node: n }; order.push(key);
      n.replaceWith(doc.createComment("ws-entry-row-" + (order.length - 1)));
      return false;
    })) return null;
    var holder = doc.createElement("div"); holder.appendChild(src);
    return { shell: holder.innerHTML, order: order, rows: rows, shellNode: { node: holder }, entrySource: {} };
  }
  function entryRowNode(html, key) {
    if (typeof html !== "string" || html.indexOf("<!--ws-entry-row-") >= 0) return null;
    var src = frag(html), n = src.firstElementChild;
    return src.childNodes.length === 1 && n && n.getAttribute("data-entry") === key && !n.matches(".centries") && !n.querySelector(".centries") ? n : null;
  }
  function entryInputPatch(base, ev) { return entryInputDelta(base, ev); }
  function entryInputHTML(input) { return keyedInputHTML(input, ENTRY_SLOT); }

  // mergeEntriesRegion applies an entries region event: the title bar (its
  // counts and model-history source) is synced, and the entries are merged.
  // A window past a gap starts the box over. Every merge rolls the mounted
  // window around the reading anchor; scalar spacers preserve its cursors.
  function mergeEntriesRegion(el, html, pin, previous) {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convo", "mergeEntriesRegion") : null;
    try {
      var next = typeof html === "string" ? null : html, box = entriesBox(), changed = Object.create(null);
      // Without a rendered baseline, the differing full's same-key rows may
      // have changed since page render (or an unparseable full). The swap owner
      // already bypasses this merge for equal hashes, preserving no-remount.
      if (next) next.order.forEach(function (key) {
        if (!previous || !previous.rows[key] || previous.rows[key].html !== next.rows[key].html) changed[key] = true;
      });
      // A full followed by a delta before this frame still owns gap detection.
      // Only deltas descended from the displayed full can extend its history.
      if (box && next && previous && ((next.delta && next.entrySource === previous.entrySource) || (next.shell === previous.shell && keyedSame(next.order, previous.order)))) {
        if (next.shell !== previous.shell) {
          var shell = next.shellNode && next.shellNode.node;
          if (next.shellNode) next.shellNode.node = null;
          if (!shell) { shell = doc.createElement("div"); shell.innerHTML = next.shell; }
          var oldHead = el.querySelector(".thead"), newHead = shell.querySelector(".thead");
          if (oldHead && newHead) { oldHead.replaceWith(newHead); fmtTimes(newHead); }
        }
        if (gappedKey(box, next.order[0])) { resetEntries(box); histReset(); }
        var incoming = doc.createElement("div"), have = entryKeys(box), floor = entryFloor(box);
        next.order.forEach(function (key) {
          if ((!have[key] || changed[key]) && !underFloor(key, next.rows[key].html, floor)) incoming.appendChild(keyedRowTake(next.rows[key], key, entryRowNode));
        });
        // entryKeys is mutable: capture only incoming fresh keys before merging.
        var fresh = Object.create(null);
        Array.prototype.forEach.call(incoming.children, function (n) {
          var k = n.getAttribute("data-entry"); if (k && !have[k]) fresh[k] = true;
        });
        var inserted = mergeEntries(box, incoming, changed);
        inserted.forEach(sweepOutImgs); mermaid(inserted); math(inserted);
        if (typeof convMotionSync === "function") convMotionSync("entries", inserted.filter(function (n) { return !!fresh[n.getAttribute("data-entry")]; }));
        if (evictEntries(box)) histReset();
        var oldestA = firstEntryEl(box);
        emitAuditEvent("ws-entries-merged", { oldestAt: oldestA ? (oldestA.getAttribute("data-at") || "") : "", empty: !oldestA });
        return;
      }
      var src = next ? keyedInputNodes(next, "ws-entry-row-", entryRowNode) : frag(html), head = el.querySelector(".thead"), nhead = src.querySelector(".thead");
      var nbox = src.querySelector(".centries");
      if (!box || !nbox) {
        el.replaceChildren.apply(el, Array.from(src.childNodes)); restoreOpen(el); fmtTimes(el); sweepOutImgs(el); mermaid(el); math(el); if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(el); hydrateRestoreBundles(el); syncPairedToolRows(entriesBox()); histReset();
        var freshBox = entriesBox(), freshOld = firstEntryEl(freshBox);
        convoDateScan = true;
        if (freshBox) queueConvoResidency(freshBox);
        if (typeof convMotionEngine !== "undefined" && convMotionEngine) convMotionEngine.syncEntries([freshBox], false);
        emitAuditEvent("ws-entries-merged", { oldestAt: freshOld ? (freshOld.getAttribute("data-at") || "") : "", empty: !freshOld });
        return;
      }
      if (head && nhead) { head.parentNode.replaceChild(nhead, head); fmtTimes(nhead); }
      if (gapped(box, nbox)) { resetEntries(box); histReset(); }
      var floor = entryFloor(box);
      if (floor) Array.prototype.slice.call(nbox.children).forEach(function (n) { var k = n.getAttribute("data-entry"); if (k && underFloor(k, n, floor)) nbox.removeChild(n); });
      var had = entryKeys(box), fresh = Object.create(null);
      Array.prototype.forEach.call(nbox.children, function (n) {
        var k = n.getAttribute("data-entry"); if (k && !had[k]) fresh[k] = true;
      });
      var added = mergeEntries(box, nbox, changed);
      added.forEach(sweepOutImgs);
      mermaid(added);
      math(added);
      if (typeof convMotionSync === "function") convMotionSync("entries", added.filter(function (n) { return !!fresh[n.getAttribute("data-entry")]; }));
      if (evictEntries(box)) histReset();
      var oldestB = firstEntryEl(box);
      emitAuditEvent("ws-entries-merged", { oldestAt: oldestB ? (oldestB.getAttribute("data-at") || "") : "", empty: !oldestB });
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }

