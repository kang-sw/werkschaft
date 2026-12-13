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
    var norm = raw.trim().toLowerCase()
      .replace(/^mcp__[^_]+__/, "")
      .replace(/^mcp_ws(?:flow)?_/, "")
      .replace(/^ws(?:flow)?[./]/, "")
      .replace(/[./]/g, "_");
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
  function resetEntries(box) { box.textContent = ""; box.wsKeys = Object.create(null); }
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
      Array.prototype.slice.call(src.children).forEach(function (n) {
        var k = n.getAttribute("data-entry");
        if (!k) return;
        var old = have[k], isLiveHandoff = n.classList.contains("au-tools") && n.hasAttribute("data-entry");
        if (old) {
          // Full refreshes may cross a renderer upgrade without a keyed baseline.
          // Replace a literal reply once; preserve mounted/lazy frames thereafter.
          var missingView = n.querySelector(".doc-frame") && !old.querySelector(".doc-frame");
          if (!missingView && !(changed && changed[k]) &&
              old.getAttribute("data-mail-wake") === n.getAttribute("data-mail-wake")) return;
          graftLiveCalls(old, n, updated, isLiveHandoff ? liveTurn : null);
          box.replaceChild(n, old);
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
          var nextSib = c ? c.nextSibling : box.firstChild;
          if (isLiveHandoff) graftLiveCalls(null, n, updated, liveTurn);
          box.insertBefore(n, nextSib);
        }
        have[k] = n; added.push(n); restoreOpen(n); fmtTimes(n);
        // Register finished reply frames at insertion, including an empty-band boot.
        if (typeof convoFramesSync === "function") convoFramesSync();
        if (typeof convoFrameScan === "function") convoFrameScan(n);
        if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(n);
        hydrateRestoreBundles(n);
      });
      syncPairedToolRows(box);
      flushCallDetailsUpdated(updated);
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
    return !!(last && oldest && oldest > last.getAttribute("data-entry"));
  }

  // ENTRY_CAP bounds a conversation box while the user keeps it at the
  // bottom: three of the server's newest windows (its ring size, 50).
  // evictEntries drops the oldest entries past it and reports whether it
  // dropped any, removing any preceding non-entry nodes before the new oldest entry.
  var ENTRY_CAP = 150;
  function evictEntries(box) {
    var keys = entryKeys(box), n = Object.keys(keys).length - ENTRY_CAP;
    if (n <= 0) return false;
    for (; n > 0; n--) {
      var c = box.firstElementChild;
      while (c && (!c.getAttribute || !c.getAttribute("data-entry"))) c = c.nextSibling;
      if (!c) break;
      while (c.previousElementSibling) box.removeChild(c.previousElementSibling);
      delete keys[c.getAttribute("data-entry")];
      box.removeChild(c);
    }
    var oldest = box.firstElementChild;
    while (oldest && (!oldest.getAttribute || !oldest.getAttribute("data-entry"))) oldest = oldest.nextSibling;
    if (oldest) {
      while (oldest.previousElementSibling) box.removeChild(oldest.previousElementSibling);
    }
    return true;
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
  // counts and model-history source) is synced, and the entries are merged. A window
  // past a gap starts the box over; a box at the bottom (pin) sheds its oldest
  // entries past the cap. Either way the older history is loaded again from
  // what the box then holds.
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
        if (pin && evictEntries(box)) histReset();
        var oldestA = firstEntryEl(box);
        emitAuditEvent("ws-entries-merged", { oldestAt: oldestA ? (oldestA.getAttribute("data-at") || "") : "", empty: !oldestA });
        return;
      }
      var src = next ? keyedInputNodes(next, "ws-entry-row-", entryRowNode) : frag(html), head = el.querySelector(".thead"), nhead = src.querySelector(".thead");
      var nbox = src.querySelector(".centries");
      if (!box || !nbox) {
        el.replaceChildren.apply(el, Array.from(src.childNodes)); restoreOpen(el); fmtTimes(el); sweepOutImgs(el); mermaid(el); math(el); if (typeof hydrateWbUpdateItems === "function") hydrateWbUpdateItems(el); hydrateRestoreBundles(el); syncPairedToolRows(entriesBox()); histReset();
        var freshBox = entriesBox(), freshOld = firstEntryEl(freshBox);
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
      if (pin && evictEntries(box)) histReset();
      var oldestB = firstEntryEl(box);
      emitAuditEvent("ws-entries-merged", { oldestAt: oldestB ? (oldestB.getAttribute("data-at") || "") : "", empty: !oldestB });
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }

  /* === TEMP STYLE PREVIEW SWITCHER START === */
  (function initTempConvStylePreviewSwitcher() {
    if (typeof document === "undefined" || !document || !document.documentElement) return;
    var rootEl = document.documentElement;
    if (rootEl.getAttribute("data-compact") === "1" || rootEl.hasAttribute("data-shell")) return;
    if (typeof document.getElementById !== "function" || typeof document.createElement !== "function") return;
    var STORAGE_KEY = "ws_temp_conv_style_preset";
    var COLLAPSE_KEY = "ws_temp_conv_style_collapsed";
    var RAIL_KEY = "ws_temp_conv_trace_rail";
    var DEFAULT_RAIL_PX = 36;
    var MIN_RAIL_PX = 0;
    var MAX_RAIL_PX = 48;
    var PRESETS = [
      {
        id: "baseline",
        pill: "0. 현재",
        title: "0. 현재 (1차 정리본)",
        swatch: "#647ba3",
        desc: "현재 적용된 Sumi 슬레이트 블루 톤과 기본 말풍선·wb 카드 스타일입니다."
      },
      {
        id: "card-tonal",
        pill: "A. 카드 톤",
        title: "A. 카드 톤 일체형",
        swatch: "#7aa2ff",
        desc: "오른쪽 화이트보드 카드와 동일한 중립 Material 표면·라디우스·헤더 톤으로 통일합니다."
      },
      {
        id: "soft-editorial",
        pill: "B. 문서·카드",
        title: "B. 부드러운 문서·카드 절충형",
        swatch: "#e0a36c",
        desc: "어시스턴트 응답을 박스 없는 부드러운 문서 흐름으로 풀어주고 사용자·wb 카드만 차분히 구분합니다."
      },
      {
        id: "quiet-dense",
        pill: "C. 고밀도",
        title: "C. 미니멀 고밀도 스트림형",
        swatch: "#6cc39a",
        desc: "여백과 장식을 줄인 고밀도 워크스페이스 스트림으로 빽빽한 화이트보드 토픽과 밀도를 맞춥니다."
      },
      {
        id: "structured-cards",
        pill: "D. 말풍선·카드",
        title: "D. 정돈된 말풍선·카드 대비형",
        swatch: "#967af7",
        desc: "사용자·리드·wb 카드를 보더리스 Material 톤 단계로 또렷하게 구분해 턴 스캔성을 높입니다."
      }
    ];
    function findPreset(id) {
      for (var i = 0; i < PRESETS.length; i++) {
        if (PRESETS[i].id === id) return PRESETS[i];
      }
      return PRESETS[0];
    }
    function readStorage(key) {
      try { return window.localStorage ? window.localStorage.getItem(key) : null; } catch (_) { return null; }
    }
    function writeStorage(key, val) {
      try { if (window.localStorage) window.localStorage.setItem(key, val); } catch (_) {}
    }
    function removeStorage(key) {
      try { if (window.localStorage) window.localStorage.removeItem(key); } catch (_) {}
    }
    function parseRailPx(raw) {
      if (raw === null || raw === undefined || raw === "") return null;
      var n = Number(raw);
      if (!isFinite(n)) return null;
      n = Math.round(n);
      if (n < MIN_RAIL_PX) n = MIN_RAIL_PX;
      if (n > MAX_RAIL_PX) n = MAX_RAIL_PX;
      return n;
    }
    function applyRailPx(px) {
      var targets = [rootEl, document.getElementById("conv-gal"), document.getElementById("convo")];
      for (var t = 0; t < targets.length; t++) {
        var el = targets[t];
        if (!el || !el.style) continue;
        if (px === null) {
          if (el.style.removeProperty) el.style.removeProperty("--conv-trace-rail");
        } else if (el.style.setProperty) {
          el.style.setProperty("--conv-trace-rail", px + "px");
        }
      }
      return px;
    }
    function applyPresetAttr(id) {
      var preset = findPreset(id);
      rootEl.setAttribute("data-conv-style-preset", preset.id);
      var shellEl = document.getElementById("convo-shell");
      if (shellEl && shellEl.setAttribute) shellEl.setAttribute("data-conv-style-preset", preset.id);
      var convoEl = document.getElementById("convo");
      if (convoEl && convoEl.setAttribute) convoEl.setAttribute("data-conv-style-preset", preset.id);
      return preset;
    }

    // Apply saved preset & rail override immediately (defaults remain untouched when unset).
    var initialPreset = applyPresetAttr(readStorage(STORAGE_KEY) || "baseline");
    var initialRail = applyRailPx(parseRailPx(readStorage(RAIL_KEY)));

    var convGal = document.getElementById("conv-gal");
    var convViewport = document.getElementById("conv-viewport");
    var convoNode = document.getElementById("convo");
    if (!convGal && !convoNode) return;
    if (document.getElementById("d-style-preview")) return;

    var panel = document.createElement("aside");
    panel.id = "d-style-preview";
    panel.className = "d-style-preview";
    panel.setAttribute("aria-label", "스타일 시안 비교 (임시)");

    var head = document.createElement("div");
    head.className = "d-sp-head";

    var dot = document.createElement("span");
    dot.className = "d-sp-dot";
    dot.setAttribute("aria-hidden", "true");

    var title = document.createElement("span");
    title.className = "d-sp-title";
    title.textContent = "스타일 시안 비교 (임시)";

    var activeLbl = document.createElement("span");
    activeLbl.className = "d-sp-active-lbl";

    var toggleBtn = document.createElement("button");
    toggleBtn.type = "button";
    toggleBtn.className = "d-sp-toggle";

    head.appendChild(dot);
    head.appendChild(title);
    head.appendChild(activeLbl);
    head.appendChild(toggleBtn);

    var pills = document.createElement("div");
    pills.className = "d-sp-pills";
    pills.setAttribute("role", "group");
    pills.setAttribute("aria-label", "대화창 스타일 시안");

    var buttons = [];
    for (var i = 0; i < PRESETS.length; i++) {
      (function (p) {
        var btn = document.createElement("button");
        btn.type = "button";
        btn.className = "d-sp-btn";
        btn.setAttribute("data-preset", p.id);
        btn.setAttribute("title", p.title + " — " + p.desc);
        var sw = document.createElement("span");
        sw.className = "d-sp-btn-swatch";
        sw.setAttribute("aria-hidden", "true");
        if (sw.style && sw.style.setProperty) sw.style.setProperty("--d-sp-swatch", p.swatch);
        var lbl = document.createElement("span");
        lbl.textContent = p.pill;
        btn.appendChild(sw);
        btn.appendChild(lbl);
        btn.addEventListener("click", function () {
          writeStorage(STORAGE_KEY, p.id);
          syncUI(p.id, isCollapsed());
        });
        pills.appendChild(btn);
        buttons.push(btn);
      })(PRESETS[i]);
    }

    var railRow = document.createElement("div");
    railRow.className = "d-sp-rail";

    var railLbl = document.createElement("label");
    railLbl.className = "d-sp-rail-lbl";
    railLbl.textContent = "들여쓰기";
    railLbl.setAttribute("for", "d-sp-rail-range");

    var railRange = document.createElement("input");
    railRange.id = "d-sp-rail-range";
    railRange.type = "range";
    railRange.className = "d-sp-rail-range";
    railRange.min = String(MIN_RAIL_PX);
    railRange.max = String(MAX_RAIL_PX);
    railRange.step = "2";
    railRange.setAttribute("aria-label", "보조 행 왼쪽 들여쓰기 (px)");

    var railVal = document.createElement("output");
    railVal.className = "d-sp-rail-val";
    railVal.setAttribute("for", "d-sp-rail-range");

    var railReset = document.createElement("button");
    railReset.type = "button";
    railReset.className = "d-sp-rail-reset";
    railReset.textContent = "기본";
    railReset.setAttribute("title", "기본값(" + DEFAULT_RAIL_PX + "px)으로 복원");

    railRow.appendChild(railLbl);
    railRow.appendChild(railRange);
    railRow.appendChild(railVal);
    railRow.appendChild(railReset);

    var desc = document.createElement("p");
    desc.className = "d-sp-desc";

    panel.appendChild(head);
    panel.appendChild(pills);
    panel.appendChild(railRow);
    panel.appendChild(desc);

    function isCollapsed() {
      return panel.getAttribute("data-collapsed") === "1";
    }
    function syncRailUI(px) {
      var applied = applyRailPx(px);
      var shown = applied === null ? DEFAULT_RAIL_PX : applied;
      railRange.value = String(shown);
      railVal.textContent = shown + "px";
      railReset.disabled = applied === null;
      return applied;
    }
    function syncUI(presetId, collapsed, railPx) {
      var active = applyPresetAttr(presetId);
      var activeRail = syncRailUI(railPx === undefined ? parseRailPx(readStorage(RAIL_KEY)) : railPx);
      if (dot.style && dot.style.setProperty) dot.style.setProperty("--d-sp-swatch", active.swatch);
      activeLbl.textContent = "시안: " + active.title + (activeRail === null ? "" : " · 들여쓰기 " + activeRail + "px");
      desc.textContent = active.title + " — " + active.desc;
      for (var j = 0; j < buttons.length; j++) {
        buttons[j].setAttribute("aria-pressed", buttons[j].getAttribute("data-preset") === active.id ? "true" : "false");
      }
      if (collapsed) {
        panel.setAttribute("data-collapsed", "1");
        toggleBtn.setAttribute("aria-expanded", "false");
        toggleBtn.textContent = "시안 선택";
      } else {
        panel.removeAttribute("data-collapsed");
        toggleBtn.setAttribute("aria-expanded", "true");
        toggleBtn.textContent = "접기";
      }
    }

    railRange.addEventListener("input", function () {
      var next = parseRailPx(railRange.value);
      if (next === null) return;
      writeStorage(RAIL_KEY, String(next));
      syncUI(readStorage(STORAGE_KEY) || "baseline", isCollapsed(), next);
    });
    railReset.addEventListener("click", function () {
      removeStorage(RAIL_KEY);
      syncUI(readStorage(STORAGE_KEY) || "baseline", isCollapsed(), null);
    });

    toggleBtn.addEventListener("click", function () {
      var next = !isCollapsed();
      writeStorage(COLLAPSE_KEY, next ? "1" : "0");
      syncUI(readStorage(STORAGE_KEY) || "baseline", next);
    });

    if (convGal && convViewport && convViewport.parentNode === convGal) {
      convGal.insertBefore(panel, convViewport);
    } else if (convoNode && convoNode.parentNode) {
      convoNode.parentNode.insertBefore(panel, convoNode);
    }

    syncUI(initialPreset.id, readStorage(COLLAPSE_KEY) === "1", initialRail);

    if (typeof window !== "undefined" && window && typeof window.addEventListener === "function") {
      window.addEventListener("storage", function (ev) {
        if (!ev || ev.key === null || ev.key === STORAGE_KEY || ev.key === COLLAPSE_KEY || ev.key === RAIL_KEY) {
          syncUI(readStorage(STORAGE_KEY) || "baseline", readStorage(COLLAPSE_KEY) === "1", parseRailPx(readStorage(RAIL_KEY)));
        }
      });
    }
  })();
  /* === TEMP STYLE PREVIEW SWITCHER END === */

