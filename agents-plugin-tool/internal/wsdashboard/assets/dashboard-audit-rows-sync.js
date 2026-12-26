    function auInitialSync() {
      var box = auEntriesContainer();
      if (!box) return;
      var oldest = auFirstDataEntryAt(box);
      if (oldest) {
        auEnqueue(function () {
          return auFetchInterval(oldest, "", true).then(function (res) {
            if (res && res.ok && res.epoch === auEpoch) {
              var cov = auCoveredFrom(res, oldest);
              if (cov && (!auCoveredSince || auCmpStrNs(cov, auCoveredSince) < 0)) auCoveredSince = cov;
            }
          });
        });
      } else {
        auEnqueue(function () {
          if (auUnboundedDone) return Promise.resolve();
          return auFetchInterval("", "", true).then(function (res) {
            if (res && res.ok && !res.unknown && res.epoch === auEpoch) auUnboundedDone = true;
          });
        });
      }
    }

    doc.addEventListener("ws-history-page", function (e) {
      var pageEpoch = auEpoch;
      var d = (e && e.detail) || {};
      var box = auEntriesContainer();
      var oldest = d.oldestAt || auFirstDataEntryAt(box);
      auScheduleReconcile();
      auEnqueue(function () {
        var p = Promise.resolve({ ok: true, epoch: pageEpoch });
        if (d.empty && d.end && !oldest) {
          if (!auUnboundedDone) {
            p = auFetchInterval("", "", true).then(function (res) {
              if (res && res.ok && !res.unknown && res.epoch === auEpoch) auUnboundedDone = true;
            });
          }
          return p;
        }
        if (oldest && auCoveredSince && auCmpStrNs(oldest, auCoveredSince) < 0) {
          var prevUpper = auCoveredSince;
          p = auFetchInterval(oldest, prevUpper, false).then(function (res) {
            if (res && res.ok && res.epoch === auEpoch) auCoveredSince = auCoveredFrom(res, oldest) || auCoveredSince;
            return res;
          });
        } else if (oldest && !auCoveredSince) {
          p = auFetchInterval(oldest, "", true).then(function (res) {
            if (res && res.ok && res.epoch === auEpoch) auCoveredSince = auCoveredFrom(res, oldest) || auCoveredSince;
            return res;
          });
        }
        if (d.end && oldest && !auOpenBelowDone) {
          p = p.then(function (res) {
            // A capped span leaves a gap above `oldest`; rows below it wait.
            if (pageEpoch !== auEpoch || !res || !res.ok || res.capped) return;
            return auFetchInterval("", oldest, false).then(function (res) {
              if (res && res.ok && !res.unknown && res.epoch === auEpoch) auOpenBelowDone = true;
            });
          });
        }
        return p;
      });
    });

    doc.addEventListener("ws-entries-merged", function (e) {
      var d = (e && e.detail) || {};
      var box = auEntriesContainer();
      var oldest = d.oldestAt || auFirstDataEntryAt(box);
      if (oldest && auCoveredSince && auCmpStrNs(oldest, auCoveredSince) > 0) {
        auPruneBeforeFloor(oldest);
        auCoveredSince = oldest;
      }
      auScheduleReconcile();
      auEnqueue(function () {
        if (auLatestAfter) return auRefreshLatestAfter();
        if (!d.empty && oldest) {
          return auFetchInterval(auCoveredSince || oldest, "", true).then(function (res) {
            if (res && res.ok && res.epoch === auEpoch) {
              var cov = auCoveredFrom(res, oldest);
              if (cov && (!auCoveredSince || auCmpStrNs(cov, auCoveredSince) < 0)) auCoveredSince = cov;
            }
          });
        }
        if (d.empty && !oldest) {
          return auFetchInterval("", "", true).then(function (res) {
            if (res && res.ok && !res.unknown && res.epoch === auEpoch) auUnboundedDone = true;
          });
        }
        return Promise.resolve();
      });
    });

    doc.addEventListener("ws-history-reset", function () {
      var box = auEntriesContainer();
      var oldest = auFirstDataEntryAt(box);
      auResetRows();
      auRowsRid = root.getAttribute("data-rid") || rid || "";
      auScheduleReconcile();
      if (oldest) auInitialSync();
    });

    function auResetRows() {
      auEpoch++;
      auLatestAfter = auLatestPosition = "";
      auCoveredSince = "";
      auOpenBelowDone = false;
      auUnboundedDone = false;
      auReset410Done = false;
      auFailedJobs = [];
      auFetchQueue = Promise.resolve();
      auEventsById = Object.create(null);
      auPreviewCache.clear();
      auRowsRid = "";
      auCancelScheduledReconcile();
      auSetCurrentRow(null);
      auInlinePending = new WeakSet();
      Array.from(auConvo().querySelectorAll(".au-call-details")).forEach(function (detail) {
        ["data-au-out-inflight", "data-au-refresh-queued", "data-au-out-pending", "data-au-tok-snap", "data-au-preview"].forEach(function (attr) { detail.removeAttribute(attr); });
      });
      hadOwners = false; lastAttempt = null;
    }
    var auBootReady = false;
    function auBootRows() {
      auBootReady = false;
      sessionAfterPaint(function () {
        auBootReady = true;
        auRowsRid = root.getAttribute("data-rid") || rid || "";
        auReconcileRows();
        auInitialSync();
      });
    }
    if (typeof onSessionReset === "function") onSessionReset(function () { auBootReady = false; auResetRows(); });
    if (typeof onSessionBoot === "function") onSessionBoot(auBootRows);

    function auInlineJSON(url) {
      return fetch(url, { credentials: "same-origin", cache: "no-store" }).then(function (response) {
        if (!response.ok) throw new Error("Audit preview HTTP " + response.status);
        return response.json();
      });
    }

    function auInlineCallBody(base, event, part) {
      if (!event || !event.id || !event[part + "_bytes"]) return Promise.resolve(null);
      return auInlineJSON(base + "/event/" + encodeURIComponent(event.id) + "?part=" + part + "&len=4096").then(function (range) {
        return range && range.data ? range.data + (range.end ? "" : "\n…") : null;
      });
    }

    // Completed calls are immutable, so their fetched input/output preview is
    // kept by call id (bounded, least recently used first out). A details that
    // is rendered anew, or opened again, applies it synchronously: no fetch and
    // no frame in which the preview is missing.
    var AU_PREVIEW_CAP = 48, auPreviewCache = new Map();
    function auPreviewGet(call) {
      var v = auPreviewCache.get(call);
      if (v) { auPreviewCache.delete(call); auPreviewCache.set(call, v); }
      return v || null;
    }
    function auPreviewPut(call, v) {
      auPreviewCache.delete(call);
      auPreviewCache.set(call, v);
      while (auPreviewCache.size > AU_PREVIEW_CAP) auPreviewCache.delete(auPreviewCache.keys().next().value);
    }

    // auApplyPreview writes parts ([input, output]) into detail, touching only
    // what differs so an update of an open preview never changes its height
    // twice. It reports whether the DOM changed.
    function auApplyPreview(detail, summary, parts) {
      var input = detail.querySelector(".au-call-input"), changed = false;
      if (parts[0]) {
        if (!input) {
          input = doc.createElement("pre");
          input.className = "au-call-input";
          detail.insertBefore(input, summary.nextSibling);
          changed = true;
        }
        if (input.textContent !== parts[0]) { input.textContent = parts[0]; changed = true; }
      }
      if (parts[1]) {
        var text = wsT("js.audit.tab.out") + "\n" + parts[1];
        var output = detail.querySelector(".au-call-output");
        if (!output) {
          output = doc.createElement("pre");
          output.className = "au-call-output";
          detail.insertBefore(output, auDirectItems(detail));
          changed = true;
        }
        if (output.textContent !== text) { output.textContent = text; changed = true; }
      }
      // parts.cut: the server left the call's oldest events out for size.
      if (parts.cut && !detail.querySelector(".au-call-cut")) {
        var note = doc.createElement("div");
        note.className = "au-call-cut";
        note.textContent = wsT("js.audit.call.truncated");
        detail.insertBefore(note, summary.nextSibling);
        changed = true;
      }
      detail.setAttribute("data-au-preview", "");
      if (changed && detail.open && typeof queuePinConvo === "function") queuePinConvo();
      return changed;
    }

    var auInlinePending = new WeakSet();
    function auLoadPreview(detail) {
      if (!detail.matches || !detail.matches(".au-call-details[open]") ||
          detail.hasAttribute("data-au-preview") || auInlinePending.has(detail)) return;
      var summary = detail.querySelector(".au-row[data-call]");
      if (!summary) return;
      var call = summary.getAttribute("data-call"), cached = auPreviewGet(call);
      if (cached) {
        detail.removeAttribute("data-au-out-pending");
        detail.removeAttribute("data-au-refresh-queued");
        auApplyPreview(detail, summary, cached);
        return;
      }
      if (!auRowsRid) return;
      auInlinePending.add(detail);
      var epoch = typeof auEpoch === "number" ? auEpoch : 0;
      var tokEl = detail.querySelector(".au-tok");
      detail.setAttribute("data-au-tok-snap", tokEl ? tokEl.textContent.trim() : "");
      detail.setAttribute("data-au-out-inflight", "");
      var base = "/s/" + encodeURIComponent(auRowsRid) + "/audit", settled = false, failed = false, applied = false, cut = false;
      function current() { return epoch === (typeof auEpoch === "number" ? auEpoch : 0) && detail.isConnected; }
      auLookupCall(base + "/events?call=" + encodeURIComponent(call), auInlineJSON, current).then(function (found) {
        var bundle = found && found.answer;
        if (!bundle || !current()) return;
        // Applying a partial answer would set data-au-preview and block the
        // retry on the next open. A cut answer is final, so it is applied.
        if (found.error || (bundle.incomplete && !bundle.truncated && !bundle.call)) throw found.error || new Error("Audit preview incomplete");
        cut = !!bundle.truncated;
        var result = (bundle.events || []).find(function (ev) { return auIsResultSummary(ev, call); });
        settled = !!result;
        return Promise.all([auInlineCallBody(base, bundle.call, "in"), auInlineCallBody(base, result, "out")]);
      }).then(function (parts) {
        if (!parts || epoch !== (typeof auEpoch === "number" ? auEpoch : 0) || !detail.isConnected) return;
        parts.cut = cut;
        auApplyPreview(detail, summary, parts);
        applied = true;
        // A call without a result is still running: remember to read its
        // output once the live turn row reports it complete.
        if (settled) {
          detail.removeAttribute("data-au-out-pending");
          detail.removeAttribute("data-au-refresh-queued");
          detail.removeAttribute("data-au-tok-snap");
          auPreviewPut(call, parts);
        } else {
          var curTok = detail.querySelector(".au-tok");
          detail.setAttribute("data-au-tok-snap", curTok ? curTok.textContent.trim() : "");
          detail.setAttribute("data-au-out-pending", "");
        }
      }).catch(function () {
        failed = true;
        // A later open or update retries a failed bundle or body. Keep
        // data-au-out-pending intact so transient errors are retried.
      }).finally(function () {
        if (epoch !== auEpoch) return;
        auInlinePending.delete(detail);
        detail.removeAttribute("data-au-out-inflight");
        var curEpoch = typeof auEpoch === "number" ? auEpoch : 0;
        var canRetry = !failed && epoch === curEpoch && detail.isConnected && !settled && detail.hasAttribute("data-au-refresh-queued");
        if (failed || !detail.isConnected || epoch !== curEpoch) {
          detail.removeAttribute("data-au-refresh-queued");
        }
        if ((!settled || !applied) && !detail.hasAttribute("data-au-preview") && epoch === curEpoch) {
          detail.setAttribute("data-au-out-pending", "");
        }
        if (canRetry) {
          detail.removeAttribute("data-au-refresh-queued");
          detail.removeAttribute("data-au-preview");
          auLoadPreview(detail);
        }
      });
    }
    doc.addEventListener("toggle", function (e) { auLoadPreview(e.target); }, true);
    function auHasCompletionSignal(detail, evDetail) {
      var row = detail.querySelector(".au-row");
      // Running rows also carry elapsed duration and may gain token counts.
      // Only the completed summary can authorize a completion refetch.
      if (row && row.classList.contains("au-run")) return false;
      if (evDetail && evDetail.completed) return true;
      var dur = detail.querySelector(".au-dur");
      if (dur && dur.textContent.trim()) return true;
      if (row && row.classList && row.classList.contains("au-fail")) return true;
      var tok = detail.querySelector(".au-tok");
      var tokTxt = tok ? tok.textContent.trim() : "";
      if (tokTxt) {
        var snap = detail.getAttribute("data-au-tok-snap");
        if (snap === null || tokTxt !== snap) return true;
      }
      var turn = detail.closest ? detail.closest(".d-turn") : null;
      return !!(turn && turn.classList && !turn.classList.contains("d-turn-live"));
    }
    // The conversation merge keeps an open call's details alive and syncs its
    // summary in place. A call that was running when its preview loaded has no
    // output yet; once its summary or turn signals completion, the output is
    // read in place beside the input already shown.
    doc.addEventListener("ws-call-details-updated", function (e) {
      var evDetail = (e && e.detail) || {};
      var detail = evDetail.el;
      if (!detail || !detail.hasAttribute) return;
      var inflight = detail.hasAttribute("data-au-out-inflight") || auInlinePending.has(detail);
      var pending = detail.hasAttribute("data-au-out-pending");
      if (!inflight && !pending) return;
      if (!auHasCompletionSignal(detail, evDetail)) return;
      if (inflight) {
        detail.setAttribute("data-au-refresh-queued", "");
        return;
      }
      detail.removeAttribute("data-au-preview");
      auLoadPreview(detail);
    });

    doc.addEventListener("ws-approval-rows-changed", auScheduleReconcile);
    var liveRegion = doc.getElementById("r-convlive");
    if (liveRegion && typeof MutationObserver !== "undefined") {
      // Only the region's root replacement matters. Audit writes inside it
      // should not themselves schedule a reconcile.
      var liveSelector = "[data-audit-owner], .au-row[data-call]";
      var hadOwners = !!liveRegion.querySelector(liveSelector);
      function retryAttempt() {
        var retry = liveRegion.querySelector("[data-retry-attempt]");
        return retry && retry.getAttribute("data-retry-attempt");
      }
      var lastAttempt = retryAttempt();
      new MutationObserver(function () {
        var hasOwners = !!liveRegion.querySelector(liveSelector), attempt = retryAttempt();
        if (hadOwners || hasOwners) auScheduleReconcile();
        if (attempt && attempt !== lastAttempt) {
          auEnqueue(function () { if (auLatestAfter) return auRefreshLatestAfter(); });
        }
        hadOwners = hasOwners;
        lastAttempt = attempt;
      }).observe(liveRegion, { childList: true });
    }

    // Click and keyboard handling inside conversation pane.
    function auSetCurrentRow(row) {
      if (auFocusedAuditEl && auFocusedAuditEl !== row) auFocusedAuditEl.classList.remove("au-cur");
      auFocusedAuditEl = row || null;
      if (row) row.classList.add("au-cur");
    }

    function auOpenAuditRow(row) {
      if (!row || !window.WsAudit) return;
      var evId = row.getAttribute("data-event-id");
      var callRef = row.getAttribute("data-call-ref") || "";
      var kind = row.getAttribute("data-kind") || "";
      var callId = row.getAttribute("data-call") || "";
      var targetRow = row;
      if (row.closest && row.closest("#d-conv-pop") && evId) {
        var convo = auConvo();
        if (convo) {
          var liveRow = convo.querySelector('.au-hid[data-event-id="' + evId.replace(/["\\]/g, "\\$&") + '"]');
          if (liveRow) targetRow = liveRow;
        }
      }
      if (window.WsConvPop && typeof window.WsConvPop.close === "function") {
        window.WsConvPop.close(false);
      }
      auSetCurrentRow(targetRow);
      if (evId) {
        var ev = auEventsById[evId] || null;
        window.WsAudit.openEvent(evId, {
          rowEl: targetRow,
          summary: ev,
          callId: callRef || (ev && ev.call_id) || "",
          tab: kind === "other" ? "raw" : undefined
        });
        return;
      }
      if (callId) window.WsAudit.openCall(callId, targetRow);
    }

    var auOpenPopOwner = null;

    function auCloneForPop(node) {
      if (!node || typeof node.cloneNode !== "function") return null;
      var clone = node.cloneNode(true);
      if (clone.removeAttribute) {
        clone.removeAttribute("data-au-row-key");
        clone.removeAttribute("id");
      }
      if (clone.querySelectorAll) {
        Array.from(clone.querySelectorAll("[data-au-row-key], [id]")).forEach(function (el) {
          el.removeAttribute("data-au-row-key");
          el.removeAttribute("id");
        });
      }
      return clone;
    }

    function auPopText(el) {
      if (!el) return "";
      var parts = [];
      (function walk(node) {
        if (!node) return;
        if (node.nodeType === 3) {
          var s = String(node.nodeValue || "").replace(/\s+/g, " ").trim();
          if (s) parts.push(s);
          return;
        }
        if (node.childNodes && node.childNodes.length) {
          for (var i = 0; i < node.childNodes.length; i++) walk(node.childNodes[i]);
          return;
        }
        if (node.textContent) {
          var t = String(node.textContent).replace(/\s+/g, " ").trim();
          if (t) parts.push(t);
        }
      })(el);
      return parts.join(" ").replace(/\s+/g, " ").trim();
    }

    function auPopRowSignature(el) {
      if (!el) return "";
      var id = el.getAttribute ? (el.getAttribute("data-event-id") || "") : "";
      var kind = el.getAttribute ? (el.getAttribute("data-kind") || "") : "";
      var callRef = el.getAttribute ? (el.getAttribute("data-call-ref") || "") : "";
      return id + "\u001f" + kind + "\u001f" + callRef + "\u001f" + (el.className || "") + "\u001f" + (el.textContent || "");
    }

    function auAuditListSignature(itemsBox) {
      if (!itemsBox || !itemsBox.children || !itemsBox.children.length) return "";
      var parts = [];
      for (var i = 0; i < itemsBox.children.length; i++) {
        parts.push(auPopRowSignature(itemsBox.children[i]));
      }
      return parts.join("\u001e");
    }

    function auReconcileAuditList(bodyEl, itemsBox) {
      var list = bodyEl && bodyEl.querySelector ? bodyEl.querySelector(".d-conv-pop-list") : null;
      if (!itemsBox || !itemsBox.children || !itemsBox.children.length) {
        if (list && list.parentNode) {
          list.parentNode.removeChild(list);
          return true;
        }
        return false;
      }
      var changed = false;
      if (!list) {
        list = doc.createElement("div");
        list.className = "d-conv-pop-list";
        bodyEl.appendChild(list);
        changed = true;
      }
      var existingById = Object.create(null);
      var unkeyed = [];
      for (var i = 0; i < list.children.length; i++) {
        var child = list.children[i];
        var cid = child.getAttribute ? child.getAttribute("data-event-id") : "";
        if (cid && !existingById[cid]) existingById[cid] = child;
        else unkeyed.push(child);
      }
      var desired = [];
      for (var j = 0; j < itemsBox.children.length; j++) {
        var src = itemsBox.children[j];
        var sid = src.getAttribute ? src.getAttribute("data-event-id") : "";
        var srcSig = auPopRowSignature(src);
        var reused = sid ? existingById[sid] : null;
        if (reused && reused.getAttribute("data-pop-row-sig") === srcSig) {
          delete existingById[sid];
          desired.push(reused);
          continue;
        }
        var clone = auCloneForPop(src);
        if (clone) {
          clone.setAttribute("data-pop-row-sig", srcSig);
          desired.push(clone);
          changed = true;
        }
      }
      for (var k = 0; k < unkeyed.length; k++) {
        if (unkeyed[k].parentNode === list) { list.removeChild(unkeyed[k]); changed = true; }
      }
      for (var staleId in existingById) {
        var stale = existingById[staleId];
        if (stale && stale.parentNode === list) { list.removeChild(stale); changed = true; }
      }
      var next = null;
      for (var m = desired.length - 1; m >= 0; m--) {
        var node = desired[m];
        if (node.parentNode !== list || node.nextElementSibling !== next) {
          list.insertBefore(node, next);
          changed = true;
        }
        next = node;
      }
      return changed;
    }

    function auAppendAuditList(bodyEl, itemsBox) {
      return auReconcileAuditList(bodyEl, itemsBox);
    }

    function auPopKindForDetails(det) {
      if (!det || det.tagName !== "DETAILS" || !det.classList) return "";
      if (det.classList.contains("wbupdate-pair")) return "";
      if (det.classList.contains("turnline")) return "turn";
      if (det.classList.contains("child-report") || det.classList.contains("agent-note") || det.classList.contains("agent-card")) return "subagent";
      if (det.classList.contains("d-summary")) return det.classList.contains("saved") ? "reasoning" : "";
      if (det.classList.contains("exec-notice")) return "exec";
      if (det.classList.contains("boundary-badge") && det.getAttribute("data-audit-owner") !== "compaction") return "boundary";
      if (det.classList.contains("ws-restore-fold")) return "restore";
      if (det.classList.contains("au-call-details")) {
        var sum = det.querySelector("summary");
        return (sum && !sum.getAttribute("data-call")) ? "tool" : "";
      }
      return "";
    }

