  // --- chat-stream question link capsules -----------------------------------
  // Hydrates .wbupdate-items chips inside .wbupdate-topic cards from the live
  // daemon item-state map, keeping local draft controls synced across
  // picks, notes, holds (via pill.js), in-flight sends, and settlements.
  var wbUpdateItemStates = null, wbUpdateEpoch = 0;
  var WB_QCAP_CLASSES = { policy: "js.wbupdate.cls.policy", technical: "js.wbupdate.cls.technical", announced: "js.wbupdate.cls.announced", check: "js.wbupdate.cls.check" };
  var wbUpdateObserver = null, wbUpdateObservedBoard = null, wbUpdatePendingAll = false, wbUpdatePendingIds = null, wbUpdatePendingHints = null, wbUpdateQueued = false;

  function wbUpdateApplyItemStates(delta) {
    if (!delta) return;
    if (delta.reset || !wbUpdateItemStates) wbUpdateItemStates = Object.create(null);
    var ids = Object.keys(delta.items || {}).concat(delta.removed || []);
    (delta.removed || []).forEach(function (id) { delete wbUpdateItemStates[wbUpdateNormID(id)]; });
    Object.keys(delta.items || {}).forEach(function (id) {
      var key = wbUpdateNormID(id);
      if (key) wbUpdateItemStates[key] = delta.items[id];
    });
    if (delta.reset) syncWbUpdateItems();
    else if (ids.length) syncWbUpdateItems(ids);
  }

  function wbUpdateNormID(raw) {
    var s = String(raw || "").trim();
    if (!/^\d+$/.test(s)) return "";
    return String(parseInt(s, 10));
  }

  function wbUpdateItemID(el) {
    if (!el) return "";
    var id = wbUpdateNormID(el.getAttribute("data-wb-item-id"));
    if (id) return id;
    var jump = el.getAttribute("data-wb-jump") || "";
    var m = /^item-(\d+)$/.exec(jump);
    if (m) return wbUpdateNormID(m[1]);
    m = /^\((\d+)\)$/.exec((el.textContent || "").trim());
    return m ? wbUpdateNormID(m[1]) : "";
  }

  function wbUpdateFlattenMemo(raw) {
    if (!raw) return "";
    var s = String(raw)
      .replace(/<mailbox\b[^>]*>([\s\S]*?)<\/mailbox>/gi, " $1 ")
      .replace(/<mailbox\b[^>]*\/?>/gi, " ")
      .replace(/<textref\b[^>]*>([\s\S]*?)<\/textref>/gi, " $1 ")
      .replace(/<textref\b[^>]*\/?>/gi, " ")
      .replace(/\s+/g, " ")
      .trim();
    if (s.length > 60) s = s.slice(0, 59).trimEnd() + "…";
    return s;
  }

  function wbUpdateIsHeld(el) {
    if (!el) return false;
    if (el.__wbScalar) return el.held;
    if (window.wbPill && typeof window.wbPill.isHeld === "function") return !!window.wbPill.isHeld(el);
    return el.classList.contains("wb-held") || !!el.querySelector('.wb-hold-toggle[aria-pressed="true"]');
  }

  function wbUpdateClassFromEl(el) {
    if (!el) return "";
    if (el.__wbScalar) return el.cls;
    var attr = el.getAttribute("data-class");
    if (attr && WB_QCAP_CLASSES[attr]) return attr;
    if (el.classList.contains("policy")) return "policy";
    if (el.classList.contains("ckrow")) return "check";
    if (el.classList.contains("arow")) {
      var tag = el.querySelector(".tag");
      if (tag) {
        if (tag.classList.contains("technical")) return "technical";
        if (tag.classList.contains("announced")) return "announced";
        if (tag.classList.contains("policy")) return "policy";
      }
      return "announced";
    }
    if (el.classList.contains("technical")) return "technical";
    if (el.classList.contains("announced")) return "announced";
    if (el.classList.contains("check")) return "check";
    return "";
  }

  function wbUpdateTitleFromEl(openEl, settledCk, settledHist, askEl) {
    var scalar = [openEl, settledCk, settledHist, askEl].filter(function (el) { return el && el.__wbScalar && el.title; })[0];
    if (scalar) return scalar.title;
    var n = openEl && !openEl.__wbScalar && openEl.querySelector(".head .title");
    if (n && n.textContent.trim()) return n.textContent.trim();
    n = settledCk && !settledCk.__wbScalar && settledCk.querySelector(".head .title");
    if (n && n.textContent.trim()) return n.textContent.trim();
    n = settledHist && !settledHist.__wbScalar && settledHist.querySelector(".wb-hmain b");
    if (n && n.textContent.trim()) return n.textContent.trim();
    n = askEl && !askEl.__wbScalar && askEl.querySelector(".wb-hmain a, .wb-hmain b");
    if (n && n.textContent.trim()) return n.textContent.trim();
    return "";
  }

  function wbUpdateSettledSummary(settledHist, settledCk) {
    if (settledHist && settledHist.__wbScalar) return settledHist.summary;
    if (settledCk && settledCk.__wbScalar) return settledCk.summary;
    var text = "";
    if (settledHist) {
      var st = settledHist.querySelector(".wb-hstatus");
      if (st) {
        var pick = st.querySelector(".pick");
        if (pick) {
          var k = pick.querySelector(".k"), pt = pick.querySelector(".pt");
          var kTxt = k ? k.textContent.trim() : "", ptTxt = pt ? pt.textContent.trim() : "";
          var pickText = kTxt && ptTxt ? kTxt + " · " + ptTxt : (kTxt || ptTxt);
          var prefix = "";
          for (var c = st.firstChild; c && c !== pick; c = c.nextSibling) {
            if (c.nodeType === 3) prefix += c.nodeValue;
          }
          prefix = prefix.replace(/\s+/g, " ").trim();
          text = prefix ? prefix + " " + pickText : pickText;
        } else {
          text = (st.textContent || "").replace(/\s+/g, " ").trim();
        }
      }
      if (settledHist.classList.contains("commented")) {
        var qEl = settledHist.querySelector(".cmquote");
        var qTxt = qEl ? qEl.textContent.replace(/\s+/g, " ").trim() : "";
        if (qTxt) text = text ? text + " " + qTxt : qTxt;
      }
    } else if (settledCk) {
      var parts = [];
      [".amark", ".stamp", ".ans", ".said"].forEach(function (sel) {
        var n = settledCk.querySelector(sel);
        var v = n ? n.textContent.replace(/\s+/g, " ").trim() : "";
        if (v) parts.push(v);
      });
      text = parts.join(" · ");
    }
    text = text.replace(/\s+/g, " ").trim();
    if (!text) text = wsT("js.wbupdate.settled");
    if (text.length > 60) text = text.slice(0, 59).trimEnd() + "…";
    return text;
  }

  function wbUpdateExtractScalarMeta(roots) {
    var out = { open: Object.create(null), ask: Object.create(null), settledHist: Object.create(null), settledCk: Object.create(null) };
    function visit(el) {
      if (!el || el.nodeType !== 1) return;
      var did = el.getAttribute("data-id"), item = el.getAttribute("data-item"), cls = el.classList;
      var slots = [];
      if (did && ((cls.contains("card") && cls.contains("policy")) || cls.contains("arow") || cls.contains("ckrow") && !el.hasAttribute("data-assumed"))) slots.push(["open", did]);
      if (item && cls.contains("ckrow")) slots.push(["settledCk", item]);
      if (item && cls.contains("wb-hitem")) {
        if (cls.contains("original-question") || el.getAttribute("data-state") === "ask") slots.push(["ask", item]);
        if (el.getAttribute("data-state") === "settled") slots.push(["settledHist", item]);
      }
      slots.forEach(function (slot) {
        var id = wbUpdateNormID(slot[1]);
        if (!id || out[slot[0]][id]) return;
        var btn = el.querySelector('.opt[data-opt][aria-pressed="true"], .btn[data-v][aria-pressed="true"]');
        var box = el.querySelector("label.ack > input, label.ck > input");
        out[slot[0]][id] = { __wbScalar: true, id: id, cls: wbUpdateClassFromEl(el),
          title: wbUpdateTitleFromEl(slot[0] === "open" ? el : null, slot[0] === "settledCk" ? el : null, slot[0] === "settledHist" ? el : null, slot[0] === "ask" ? el : null),
          sentHeld: cls.contains("sent-held"), sentSent: cls.contains("sent-sent"), held: wbUpdateIsHeld(el),
          pick: btn ? btn.getAttribute("data-opt") || btn.getAttribute("data-v") || "" : "", hasNo: el.hasAttribute("data-no"), checked: !!(box && box.checked),
          summary: slot[0] === "settledHist" ? wbUpdateSettledSummary(el, null) : slot[0] === "settledCk" ? wbUpdateSettledSummary(null, el) : "" };
      });
      Array.prototype.forEach.call(el.children || [], visit);
      if (el.content) Array.prototype.forEach.call(el.content.children || [], visit);
    }
    roots.forEach(visit);
    return out;
  }

  function wbUpdateQueryBoard(b, sel) {
    var api = wbUpdateQueryBoard._api;
    if (!api) {
      var CARD_SEL = '.card.policy[data-id], .arow[data-id], .ckrow[data-id]:not([data-assumed]), .ckrow[data-item], .wb-hitem.original-question[data-item], .wb-hitem[data-item][data-state="ask"], .wb-hitem[data-item][data-state="settled"]';
      var recCache = typeof WeakMap === "function" ? new WeakMap() : null;
      var vsGen = 0, lastVs = null, lastVsGen = -1, lastVsSize = -1, virtDirty = true, virtCombined = null;
      var makeBucket = function () {
        return { open: new Map(), ask: new Map(), settledHist: new Map(), settledCk: new Map() };
      };
      var putFirst = function (map, key, el, topic, order) {
        key = wbUpdateNormID(key);
        if (!key) return;
        if (!map.has(key)) map.set(key, { el: el, topic: topic, order: order });
      };
      var indexEl = function (bucket, el, topic, orderRef) {
        if (!el || el.nodeType !== 1) return;
        var did = el.getAttribute("data-id");
        if (did) {
          var cls = el.classList;
          var isOpen = (cls && ((cls.contains("card") && cls.contains("policy")) || cls.contains("arow") || (cls.contains("ckrow") && (!el.hasAttribute || !el.hasAttribute("data-assumed")))))
            || (el.matches && el.matches('.card.policy[data-id], .arow[data-id], .ckrow[data-id]:not([data-assumed])'));
          if (isOpen) putFirst(bucket.open, did, el, topic, orderRef.n++);
        }
        var item = el.getAttribute("data-item");
        if (item) {
          var isCk = (el.classList && el.classList.contains("ckrow")) || (el.matches && el.matches(".ckrow"));
          if (isCk) {
            putFirst(bucket.settledCk, item, el, topic, orderRef.n++);
          } else {
            var isHist = (el.classList && el.classList.contains("wb-hitem")) || (el.matches && el.matches(".wb-hitem"));
            if (isHist) {
              var st = el.getAttribute("data-state");
              if ((el.classList && el.classList.contains("original-question")) || st === "ask") {
                putFirst(bucket.ask, item, el, topic, orderRef.n++);
              }
              if (st === "settled") {
                putFirst(bucket.settledHist, item, el, topic, orderRef.n++);
              }
            }
          }
        }
      };
      var indexSubtree = function (bucket, root, topic, orderRef) {
        if (!root || root.nodeType !== 1) return;
        if (root.matches && root.matches(CARD_SEL)) indexEl(bucket, root, topic, orderRef);
        if (root.querySelectorAll) {
          var hits = root.querySelectorAll(CARD_SEL);
          for (var hi = 0; hi < hits.length; hi++) indexEl(bucket, hits[hi], topic, orderRef);
        }
      };
      var getRecBucket = function (rec) {
        if (rec.wbUpdateMeta) {
          var scalarBucket = makeBucket();
          Object.keys(scalarBucket).forEach(function (slot) {
            Object.keys(rec.wbUpdateMeta[slot] || {}).forEach(function (id, i) {
              scalarBucket[slot].set(id, { el: rec.wbUpdateMeta[slot][id], topic: 0, order: i });
            });
          });
          return scalarBucket;
        }
        var stashed = rec.stashed && rec.stashed.nodeType === 1 ? rec.stashed : null;
        var children = !stashed && rec.children && rec.children.length ? rec.children : null;
        var childLen = children ? children.length : 0;
        var cached = recCache ? recCache.get(rec) : null;
        if (cached && cached.stashed === stashed && cached.children === children && cached.childLen === childLen) {
          return cached.bucket;
        }
        var bucket = makeBucket();
        var orderRef = { n: 0 };
        if (stashed) {
          indexSubtree(bucket, stashed, 0, orderRef);
        } else if (children) {
          for (var ci = 0; ci < childLen; ci++) {
            indexSubtree(bucket, children[ci], 0, orderRef);
          }
        }
        if (recCache) recCache.set(rec, { stashed: stashed, children: children, childLen: childLen, bucket: bucket });
        return bucket;
      };
      var hookStore = function (vs) {
        if (!vs || vs.__wbIdxHooked) return;
        ["set", "delete", "clear"].forEach(function (m) {
          var orig = vs[m];
          if (typeof orig === "function") {
            try {
              Object.defineProperty(vs, m, {
                configurable: true,
                writable: true,
                value: function () {
                  var res = orig.apply(this, arguments);
                  vsGen++;
                  virtDirty = true;
                  return res;
                }
              });
            } catch (e) {}
          }
        });
        try {
          Object.defineProperty(vs, "__wbIdxHooked", { configurable: true, value: true });
        } catch (e) {}
      };
      var ensureVirtIdx = function () {
        if (typeof virtualStore === "undefined" || !virtualStore || !virtualStore.size) return null;
        hookStore(virtualStore);
        if (virtCombined && lastVs === virtualStore && lastVsGen === vsGen && !virtDirty && lastVsSize === virtualStore.size) {
          return virtCombined;
        }
        var combined = makeBucket();
        var topicSeq = 0;
        virtualStore.forEach(function (rec) {
          if (!rec) return;
          var tIdx = topicSeq++;
          var tb = getRecBucket(rec);
          tb.open.forEach(function (entry, k) {
            if (!combined.open.has(k)) combined.open.set(k, { el: entry.el, topic: tIdx, order: entry.order });
          });
          tb.ask.forEach(function (entry, k) {
            if (!combined.ask.has(k)) combined.ask.set(k, { el: entry.el, topic: tIdx, order: entry.order });
          });
          tb.settledHist.forEach(function (entry, k) {
            if (!combined.settledHist.has(k)) combined.settledHist.set(k, { el: entry.el, topic: tIdx, order: entry.order });
          });
          tb.settledCk.forEach(function (entry, k) {
            if (!combined.settledCk.has(k)) combined.settledCk.set(k, { el: entry.el, topic: tIdx, order: entry.order });
          });
        });
        virtCombined = combined;
        lastVs = virtualStore;
        lastVsGen = vsGen;
        lastVsSize = virtualStore.size;
        virtDirty = false;
        return combined;
      };
      var pickOpen = function (bucket, keys) {
        if (!bucket) return null;
        var best = null;
        for (var ki = 0; ki < keys.length; ki++) {
          var cand = bucket.open.get(wbUpdateNormID(keys[ki]));
          if (cand && (!best || cand.topic < best.topic || (cand.topic === best.topic && cand.order < best.order))) {
            best = cand;
          }
        }
        return best ? best.el : null;
      };
      var pickItem = function (map, key) {
        if (!map) return null;
        var entry = map.get(wbUpdateNormID(key));
        return entry ? entry.el : null;
      };
      var parseKnownSel = function (s) {
        if (s.indexOf('.card.policy[data-id="') !== -1 && s.indexOf('.arow[data-id="') !== -1 && s.indexOf('.ckrow[data-id="') !== -1) {
          var ids = [], seenIds = Object.create(null), re = /\[data-id="([^"]+)"\]/g, m;
          while ((m = re.exec(s))) {
            if (!seenIds[m[1]]) { seenIds[m[1]] = true; ids.push(m[1]); }
          }
          if (ids.length) return { slot: "open", keys: ids };
        }
        var am = s.match(/^\.wb-hitem\.original-question\[data-item="([^"]+)"\], \.wb-hitem\[data-item="([^"]+)"\]\[data-state="ask"\]$/);
        if (am && am[1] === am[2]) return { slot: "ask", key: am[1] };
        var sm = s.match(/^\.wb-hitem\[data-item="([^"]+)"\]\[data-state="settled"\]$/);
        if (sm) return { slot: "settledHist", key: sm[1] };
        var cm = s.match(/^\.ckrow\[data-item="([^"]+)"\]$/);
        if (cm) return { slot: "settledCk", key: cm[1] };
        return null;
      };
      var pass = null;
      api = wbUpdateQueryBoard._api = {
        getPass: function () { return pass; },
        reset: function () {
          pass = null;
          recCache = typeof WeakMap === "function" ? new WeakMap() : null;
          lastVs = virtCombined = null;
          lastVsGen = lastVsSize = -1;
          virtDirty = true;
        },
        beginPass: function (board) {
          if (pass && pass.board === board) { pass.depth++; return; }
          if (pass) { pass.depth++; return; }
          var liveBucket = makeBucket();
          if (board && board.querySelectorAll) indexSubtree(liveBucket, board, 0, { n: 0 });
          if (window.WsCards && typeof window.WsCards.docked === "function") {
            window.WsCards.docked().forEach(function (node) { indexSubtree(liveBucket, node, 0, { n: 0 }); });
          }
          var virtBucket = ensureVirtIdx();
          pass = { board: board, live: liveBucket, virt: virtBucket, states: Object.create(null), depth: 1 };
        },
        endPass: function () {
          if (!pass) return;
          pass.depth--;
          if (pass.depth <= 0) pass = null;
        },
        invalidateVirtual: function (key) {
          vsGen++;
          virtDirty = true;
          virtCombined = null;
          if (key !== undefined && key !== null && recCache && typeof virtualStore !== "undefined" && virtualStore && virtualStore.get) {
            var hit = virtualStore.get(key);
            if (hit) recCache.delete(hit);
          }
        },
        lookupSlot: function (bucket, spec) {
          if (!bucket || !spec) return null;
          if (spec.slot === "open") return pickOpen(bucket, spec.keys);
          if (spec.slot === "ask") return pickItem(bucket.ask, spec.key);
          if (spec.slot === "settledHist") return pickItem(bucket.settledHist, spec.key);
          if (spec.slot === "settledCk") return pickItem(bucket.settledCk, spec.key);
          return null;
        },
        virtBucket: ensureVirtIdx,
        parseSel: parseKnownSel
      };
    }
    if (b === undefined && sel === undefined) return api;
    if (!b || !sel) return null;
    var activePass = api.getPass();
    var spec = api.parseSel(sel);
    if (spec && activePass && activePass.board === b) {
      return api.lookupSlot(activePass.live, spec) || api.lookupSlot(activePass.virt, spec);
    }
    var el = b.querySelector(sel);
    if (el) return el;
    if (spec) {
      api.beginPass(b);
      var indexed = api.getPass();
      var hit = api.lookupSlot(indexed.live, spec) || api.lookupSlot(indexed.virt, spec);
      api.endPass();
      return hit;
    }
    if (window.WsCards && typeof window.WsCards.docked === "function") {
      var docked = window.WsCards.docked();
      for (var di = 0; di < docked.length; di++) {
        if (docked[di].matches && docked[di].matches(sel)) return docked[di];
        var dockHit = docked[di].querySelector(sel);
        if (dockHit) return dockHit;
      }
    }
    if (typeof virtualStore === "undefined" || !virtualStore || !virtualStore.size) return null;
    if (spec) return api.lookupSlot(api.virtBucket(), spec);
    var found = null;
    virtualStore.forEach(function (rec) {
      if (found || !rec) return;
      if (rec.stashed && rec.stashed.nodeType === 1) {
        if (rec.stashed.matches && rec.stashed.matches(sel)) { found = rec.stashed; return; }
        if (rec.stashed.querySelector) found = rec.stashed.querySelector(sel);
        return;
      }
      if (rec.children && rec.children.length) {
        for (var i = 0; i < rec.children.length; i++) {
          var c = rec.children[i];
          if (!c || c.nodeType !== 1) continue;
          if (c.matches && c.matches(sel)) { found = c; return; }
          if (c.querySelector) {
            var hit = c.querySelector(sel);
            if (hit) { found = hit; return; }
          }
        }
      }
    });
    return found;
  }

  function wbUpdateChipMeta(chip) {
    if (!chip || !chip.classList || !chip.classList.contains("wbupdate-cap")) return null;
    var cls = "";
    var keys = Object.keys(WB_QCAP_CLASSES);
    for (var i = 0; i < keys.length; i++) {
      if (chip.classList.contains("wbupdate-cls-" + keys[i])) { cls = keys[i]; break; }
    }
    var ttlEl = chip.querySelector(".wbupdate-cap-ttl");
    var wrap = chip.parentNode;
    var isWrap = wrap && wrap.classList && wrap.classList.contains("wbupdate-qitem");
    var ansEl = isWrap && wrap.querySelector ? wrap.querySelector(".wbupdate-ans") : null;
    return {
      cls: cls,
      title: ttlEl ? ttlEl.textContent : "",
      state: isWrap ? (wrap.getAttribute("data-wb-state") || "") : "",
      text: ansEl ? ansEl.textContent : ""
    };
  }

  function wbUpdateOnBoard(b, el) {
    return !!(b && el && !el.__wbScalar && (typeof b.contains !== "function" || b.contains(el)));
  }

  function wbUpdateStagedChip(id) {
    if (typeof chips === "undefined" || !chips || typeof cchips === "undefined" || !cchips) return undefined;
    var norm = wbUpdateNormID(id);
    if (!norm) return null;
    var pad = norm.length < 2 ? "0" + norm : norm;
    return chips[pad] || chips[norm] || null;
  }

  function wbUpdateReadOpenPickMemo(openEl, id, b, opts) {
    var useStaged = opts && Object.prototype.hasOwnProperty.call(opts, "staged");
    var staged = useStaged ? opts.staged : (!wbUpdateOnBoard(b, openEl) ? wbUpdateStagedChip(id) : undefined);
    if (staged !== undefined) {
      return {
        pick: staged && staged.answer ? String(staged.answer) : "",
        memo: staged && staged.note ? wbUpdateFlattenMemo(staged.note) : ""
      };
    }
    if (openEl.__wbScalar) return { pick: openEl.pick || (openEl.hasNo ? "no" : openEl.checked ? "ok" : ""), memo: "" };
    var pickBtn = openEl.querySelector('.opt[data-opt][aria-pressed="true"], .btn[data-v][aria-pressed="true"]');
    var pick = pickBtn ? (pickBtn.getAttribute("data-opt") || pickBtn.getAttribute("data-v") || "") : "";
    var box = openEl.querySelector("label.ack > input, label.ck > input");
    if (!pick && openEl.hasAttribute("data-no")) pick = "no";
    else if (!pick && box && box.checked) pick = "ok";
    var notes = window.WsBoardNotes, norm = wbUpdateNormID(id);
    var note = notes && (notes.get("item:" + openEl.getAttribute("data-id")) || notes.get("item:" + norm) || notes.get("item:" + (norm.length < 2 ? "0" + norm : norm)));
    var memo = note ? wbUpdateFlattenMemo(note.text) : "";
    return { pick: pick, memo: memo };
  }

  function readBoardQuestionState(rawId, opts) {
    var b = region("board");
    var id = wbUpdateNormID(rawId);
    if (!id) return null;
    var server = typeof wbUpdateItemStates !== "undefined" && wbUpdateItemStates ? wbUpdateItemStates[id] : null;
    if (typeof wbUpdateItemStates !== "undefined" && wbUpdateItemStates && !server) return null;
    if (server && server.state === "settled") {
      return { cls: server.class || "check", title: server.title || "", state: "settled", clsName: "st-settled", text: "✓ " + (wbUpdateFlattenMemo(server.answer) || wsT("js.wbupdate.settled")), pick: "" };
    }
    if (!b) return null;
    var qApi = wbUpdateQueryBoard();
    var pass = qApi && qApi.getPass ? qApi.getPass() : null;
    if (!opts && pass && pass.board === b && Object.prototype.hasOwnProperty.call(pass.states, id)) {
      return pass.states[id];
    }
    var res = null;
    var pad = id.length < 2 ? "0" + id : id;
    var skipVirtual = !!(opts && opts.skipVirtual);
    var meta = server ? { cls: server.class, title: server.title, state: server.state } : opts && opts.fallbackMeta;
    var openSel = '.card.policy[data-id="' + pad + '"], .arow[data-id="' + pad + '"], .ckrow[data-id="' + pad + '"]:not([data-assumed])';
    if (pad !== id) openSel += ', .card.policy[data-id="' + id + '"], .arow[data-id="' + id + '"], .ckrow[data-id="' + id + '"]:not([data-assumed])';
    var candOpen = opts && opts.openEl;
    if (candOpen && (!candOpen.isConnected || !b.contains(candOpen) || !candOpen.classList || candOpen.hasAttribute("data-assumed") || !((candOpen.classList.contains("card") && candOpen.classList.contains("policy")) || candOpen.classList.contains("arow") || candOpen.classList.contains("ckrow")))) {
      candOpen = null;
    }
    var openEl = candOpen || (skipVirtual ? b.querySelector(openSel) : wbUpdateQueryBoard(b, openSel));
    var askSel = '.wb-hitem.original-question[data-item="' + id + '"], .wb-hitem[data-item="' + id + '"][data-state="ask"]';
    var askEl = null;

    // An actively open item on the board always takes precedence over historical
    // rows (e.g. an earlier .commented entry before the item was re-asked).
    if (openEl) {
      var openCls = (server && server.class) || wbUpdateClassFromEl(openEl) || (meta && meta.cls) || "";
      var openTitle = (server && server.title) || wbUpdateTitleFromEl(openEl, null, null, null) || (meta && meta.title) || "";
      if (!openCls || !openTitle) {
        askEl = skipVirtual ? b.querySelector(askSel) : wbUpdateQueryBoard(b, askSel);
        openCls = openCls || wbUpdateClassFromEl(askEl) || "check";
        openTitle = openTitle || wbUpdateTitleFromEl(null, null, null, askEl);
      }
      if ((openEl.__wbScalar ? openEl.sentHeld : openEl.classList.contains("sent-held"))) {
        res = { cls: openCls, title: openTitle, state: "sent", clsName: "st-sent", text: wsT("js.wbupdate.sent_held"), pick: "" };
      } else if ((openEl.__wbScalar ? openEl.sentSent : openEl.classList.contains("sent-sent"))) {
        res = { cls: openCls, title: openTitle, state: "sent", clsName: "st-sent", text: wsT("js.wbupdate.sent_waiting"), pick: "" };
      } else {
        var pm = wbUpdateReadOpenPickMemo(openEl, id, b, opts), pick = pm.pick, memo = pm.memo;
        if (pick || memo) {
          var stCls = pick === "ok" ? "st-staged-ok" : pick === "no" ? "st-staged-no" : "st-staged";
          var stText = pick && memo ? wsT("js.wbupdate.staged_pick", pick) + " · " + memo
            : pick ? wsT("js.wbupdate.staged_pick", pick)
            : wsT("js.wbupdate.staged_memo", memo);
          res = { cls: openCls, title: openTitle, state: "staged", clsName: stCls, text: stText, pick: pick };
        } else if (wbUpdateIsHeld(openEl)) {
          res = { cls: openCls, title: openTitle, state: "held", clsName: "st-held", text: wsT("js.pill.held"), pick: "" };
        } else {
          res = { cls: openCls, title: openTitle, state: "open", clsName: "st-open", text: wsT("js.wbupdate.unanswered"), pick: "" };
        }
      }
      if (!opts && pass && pass.board === b) pass.states[id] = res;
      return res;
    }

    if (server && server.state === "open") {
      var sv = (opts && Object.prototype.hasOwnProperty.call(opts, "staged")) ? opts.staged : (typeof wbUpdateStagedChip === "function" ? (wbUpdateStagedChip(id) || null) : null);
      var svPick = sv && sv.answer ? String(sv.answer) : "";
      var svMemo = sv && sv.note ? wbUpdateFlattenMemo(sv.note) : "";
      if (svPick || svMemo) {
        var svCls = svPick === "ok" ? "st-staged-ok" : svPick === "no" ? "st-staged-no" : "st-staged";
        var svText = svPick && svMemo ? wsT("js.wbupdate.staged_pick", svPick) + " · " + svMemo
          : svPick ? wsT("js.wbupdate.staged_pick", svPick)
          : wsT("js.wbupdate.staged_memo", svMemo);
        return { cls: meta.cls || "check", title: meta.title || "", state: "staged", clsName: svCls, text: svText, pick: svPick };
      }
      return { cls: meta.cls || "check", title: meta.title || "", state: "open", clsName: "st-open", text: wsT("js.wbupdate.unanswered"), pick: "" };
    }

    var settledHist = wbUpdateQueryBoard(b, '.wb-hitem[data-item="' + id + '"][data-state="settled"]');
    var settledCk = wbUpdateQueryBoard(b, '.ckrow[data-item="' + id + '"]');
    if (!settledHist && !settledCk) {
      if (!opts && pass && pass.board === b) pass.states[id] = null;
      return null;
    }
    var cls = wbUpdateClassFromEl(settledHist) || wbUpdateClassFromEl(settledCk) || "";
    var title = wbUpdateTitleFromEl(null, settledCk, settledHist, null);
    if (!cls || !title) {
      askEl = skipVirtual ? b.querySelector(askSel) : wbUpdateQueryBoard(b, askSel);
      cls = cls || wbUpdateClassFromEl(askEl) || "check";
      title = title || wbUpdateTitleFromEl(null, null, null, askEl);
    }
    res = { cls: cls, title: title, state: "settled", clsName: "st-settled", text: "✓ " + wbUpdateSettledSummary(settledHist, settledCk), pick: "" };
    if (!opts && pass && pass.board === b) pass.states[id] = res;
    return res;
  }

  if (typeof onSessionReset === "function") onSessionReset(function () {
    wbUpdateEpoch++;
    wbUpdateItemStates = null;
    wbUpdatePendingAll = false;
    wbUpdatePendingIds = wbUpdatePendingHints = null;
    wbUpdateQueued = false;
    syncWbUpdateItems._batch = null;
    // Keep the API whose closures own virtualStore's installed Map hooks.
    if (wbUpdateQueryBoard._api) wbUpdateQueryBoard._api.reset();
    if (wbUpdateObserver) wbUpdateObserver.disconnect();
    wbUpdateObserver = wbUpdateObservedBoard = null;
  });
