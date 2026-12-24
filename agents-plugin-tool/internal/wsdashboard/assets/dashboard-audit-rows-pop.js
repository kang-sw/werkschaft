    function auBuildPopOpts(det, sum) {
      var kind = auPopKindForDetails(det);
      if (!kind) return null;
      var summary = sum || det.querySelector("summary");
      var timeEl = summary ? summary.querySelector("time") : null;
      var timeText = auPopText(timeEl);

      if (kind === "turn") {
        var turnItems = auDirectItems(det);
        if (!turnItems || !turnItems.firstElementChild) return null;
        var turnContent = summary ? summary.querySelector(".row-content") : null;
        var turnSig = "turn\u0000" + auAuditListSignature(turnItems);
        return {
          kind: "turn",
          ownerEl: det,
          ariaLabel: [auPopText(turnContent || summary), timeText].filter(Boolean).join(" "),
          failed: det.hasAttribute("data-turn-failed") || !!(det.parentElement && det.parentElement.hasAttribute && det.parentElement.hasAttribute("data-turn-failed")),
          signature: turnSig,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) { auAppendAuditList(bodyEl, turnItems); },
          syncBody: function (bodyEl) { return auReconcileAuditList(bodyEl, turnItems); }
        };
      }

      if (kind === "subagent") {
        var rowDet = det.querySelector(".row-details");
        var hasText = !!(rowDet && rowDet.textContent && rowDet.textContent.trim());
        var subItems = auDirectItems(det);
        var hasItems = !!(subItems && subItems.firstElementChild);
        if (!hasText && !hasItems) return null;
        var peer = summary ? summary.querySelector(".mpeer") : null;
        var badge = summary ? summary.querySelector(".src") : null;
        var first = summary ? summary.querySelector(".mfirst") : null;
        var titleParts = [auPopText(peer), auPopText(badge), auPopText(first)].filter(Boolean);
        var mbody = hasText ? rowDet.querySelector(".mbody") : null;
        var srcNode = hasText ? (mbody || rowDet) : null;
        var secSig = hasText && srcNode ? (srcNode.children.length + "\u001f" + srcNode.textContent) : "";
        var subListSig = hasItems ? auAuditListSignature(subItems) : "";
        var buildSubSection = function () {
          var sec = doc.createElement("div");
          sec.className = "d-conv-pop-section";
          sec.setAttribute("data-pop-sec-sig", secSig);
          for (var i = 0; i < srcNode.children.length; i++) {
            var c = auCloneForPop(srcNode.children[i]);
            if (c) sec.appendChild(c);
          }
          if (!sec.children.length && srcNode.textContent) {
            var pre = doc.createElement("pre");
            pre.className = "wake-body";
            pre.textContent = srcNode.textContent;
            sec.appendChild(pre);
          }
          return sec;
        };
        return {
          kind: "subagent",
          ownerEl: det,
          ariaLabel: titleParts.join(" \u00b7 ") || auPopText(summary),
          failed: det.classList.contains("fail"),
          signature: "subagent\u0000" + secSig + "\u0000" + subListSig,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) {
            if (hasText) bodyEl.appendChild(buildSubSection());
            if (hasItems) auAppendAuditList(bodyEl, subItems);
          },
          syncBody: function (bodyEl) {
            var changed = false;
            var curSec = bodyEl.querySelector ? bodyEl.querySelector(".d-conv-pop-section") : null;
            if (hasText) {
              if (!curSec || curSec.getAttribute("data-pop-sec-sig") !== secSig) {
                var nextSec = buildSubSection();
                var curList = bodyEl.querySelector ? bodyEl.querySelector(".d-conv-pop-list") : null;
                if (curSec && curSec.parentNode === bodyEl) bodyEl.removeChild(curSec);
                bodyEl.insertBefore(nextSec, curList || null);
                changed = true;
              }
            } else if (curSec && curSec.parentNode === bodyEl) {
              bodyEl.removeChild(curSec);
              changed = true;
            }
            if (auReconcileAuditList(bodyEl, hasItems ? subItems : null)) changed = true;
            return changed;
          }
        };
      }

      if (kind === "reasoning") {
        var rBody = det.querySelector(".d-body");
        if (!rBody || !rBody.textContent || !rBody.textContent.trim()) return null;
        var rLabel = summary ? summary.querySelector(".d-label") : null;
        return {
          kind: "reasoning",
          ownerEl: det,
          ariaLabel: auPopText(rLabel) || auPopText(summary),
          signature: "reasoning\u0000" + rBody.children.length + "\u001f" + rBody.textContent,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) {
            var wrap = doc.createElement("div");
            wrap.className = "d-conv-pop-reasoning";
            for (var i = 0; i < rBody.children.length; i++) {
              var c = auCloneForPop(rBody.children[i]);
              if (c) wrap.appendChild(c);
            }
            bodyEl.appendChild(wrap);
          }
        };
      }

      if (kind === "exec") {
        var eDet = det.querySelector(".row-details");
        if (!eDet) return null;
        var cmdEl = summary ? summary.querySelector(".exec-cmd") : null;
        var jumpBtn = eDet.querySelector ? eDet.querySelector("[data-bg-exec-jump]") : null;
        var jumpSig = jumpBtn ? (jumpBtn.getAttribute("data-bg-exec-jump") || "") + ":" + (jumpBtn.hidden ? "1" : "0") : "";
        return {
          kind: "exec",
          ownerEl: det,
          ariaLabel: auPopText(cmdEl) || det.getAttribute("data-exec-id") || auPopText(summary),
          failed: det.classList.contains("fail"),
          signature: "exec\u0000" + eDet.children.length + "\u001f" + eDet.textContent + "\u001f" + jumpSig,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) {
            var wrap = doc.createElement("div");
            wrap.className = "d-conv-pop-exec";
            for (var i = 0; i < eDet.children.length; i++) {
              var c = auCloneForPop(eDet.children[i]);
              if (c) wrap.appendChild(c);
            }
            bodyEl.appendChild(wrap);
          }
        };
      }

      if (kind === "boundary") {
        var bItems = auDirectItems(det);
        if (!bItems || !bItems.firstElementChild) return null;
        var ntEl = summary ? summary.querySelector(".nt, .au-sysrow-lbl") : null;
        return {
          kind: "boundary",
          ownerEl: det,
          ariaLabel: [auPopText(ntEl || summary), timeText].filter(Boolean).join(" "),
          failed: det.classList.contains("fail"),
          signature: "boundary\u0000" + auAuditListSignature(bItems),
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) { auAppendAuditList(bodyEl, bItems); },
          syncBody: function (bodyEl) { return auReconcileAuditList(bodyEl, bItems); }
        };
      }

      if (kind === "restore") {
        var restBody = det.querySelector(".ws-restore-body");
        if (!restBody || !restBody.textContent || !restBody.textContent.trim()) return null;
        var lblEl = summary ? summary.querySelector(".ws-restore-lbl") : null;
        return {
          kind: "restore",
          ownerEl: det,
          ariaLabel: auPopText(lblEl || summary),
          signature: "restore\u0000" + restBody.children.length + "\u001f" + restBody.textContent,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) {
            var clone = auCloneForPop(restBody);
            if (clone) bodyEl.appendChild(clone);
          }
        };
      }

      if (kind === "tool") {
        var inputEl = det.querySelector(".au-call-input");
        var hasInput = !!(inputEl && inputEl.textContent && inputEl.textContent.trim());
        var callItems = auDirectItems(det);
        var hasCallItems = !!(callItems && callItems.firstElementChild);
        if (!hasInput && !hasCallItems) return null;
        var toolEl = summary ? summary.querySelector(".au-tool") : null;
        var argsEl = summary ? summary.querySelector(".au-args") : null;
        var inSig = hasInput ? inputEl.textContent : "";
        var callListSig = hasCallItems ? auAuditListSignature(callItems) : "";
        return {
          kind: "tool",
          ownerEl: det,
          ariaLabel: [auPopText(toolEl), auPopText(argsEl)].filter(Boolean).join(" \u00b7 ") || auPopText(summary),
          failed: !!(summary && summary.classList && summary.classList.contains("au-fail")),
          signature: "tool\u0000" + inSig + "\u0000" + callListSig,
          onClose: function () { if (auOpenPopOwner === det) auOpenPopOwner = null; },
          buildBody: function (bodyEl) {
            if (hasInput) {
              var inClone = auCloneForPop(inputEl);
              if (inClone) {
                inClone.setAttribute("data-pop-in-sig", inSig);
                bodyEl.appendChild(inClone);
              }
            }
            if (hasCallItems) auAppendAuditList(bodyEl, callItems);
          },
          syncBody: function (bodyEl) {
            var changed = false;
            var curIn = bodyEl.querySelector ? bodyEl.querySelector(".au-call-input") : null;
            if (hasInput) {
              if (!curIn || curIn.getAttribute("data-pop-in-sig") !== inSig) {
                var nextIn = auCloneForPop(inputEl);
                var curList = bodyEl.querySelector ? bodyEl.querySelector(".d-conv-pop-list") : null;
                if (curIn && curIn.parentNode === bodyEl) bodyEl.removeChild(curIn);
                if (nextIn) {
                  nextIn.setAttribute("data-pop-in-sig", inSig);
                  bodyEl.insertBefore(nextIn, curList || null);
                  changed = true;
                }
              }
            } else if (curIn && curIn.parentNode === bodyEl) {
              bodyEl.removeChild(curIn);
              changed = true;
            }
            if (auReconcileAuditList(bodyEl, hasCallItems ? callItems : null)) changed = true;
            return changed;
          }
        };
      }

      return null;
    }

    function auSyncOpenConvPop() {
      if (!auOpenPopOwner || !window.WsConvPop || typeof window.WsConvPop.syncIfOpen !== "function") return;
      if (!auOpenPopOwner.isConnected) {
        if (typeof window.WsConvPop.close === "function") window.WsConvPop.close(false);
        auOpenPopOwner = null;
        return;
      }
      window.WsConvPop.syncIfOpen(auOpenPopOwner, function (owner) {
        return auBuildPopOpts(owner, owner.querySelector("summary"));
      });
    }

    function auActivatePopDetails(det, sum) {
      var kind = auPopKindForDetails(det);
      if (!kind) return false;
      if (kind === "boundary") {
        var bItems = auDirectItems(det);
        var bRows = bItems ? Array.from(bItems.querySelectorAll(".au-hid[data-event-id]")) : [];
        if (bRows.length === 0) return false;
        if (bRows.length === 1) {
          auOpenAuditRow(bRows[0]);
          return true;
        }
      }
      if (!window.WsConvPop || typeof window.WsConvPop.toggle !== "function") return false;
      var opts = auBuildPopOpts(det, sum);
      if (!opts) return false;
      var opened = window.WsConvPop.toggle(sum, opts);
      auOpenPopOwner = opened ? det : null;
      return true;
    }

    function auPopSummaryTarget(target) {
      var convo = auConvo();
      if (!target || !target.closest || !convo) return null;
      var sum = target.closest("summary");
      if (!sum || !convo.contains(sum)) return null;
      var det = sum.parentElement || sum.parentNode;
      if (!auPopKindForDetails(det)) return null;
      return { details: det, summary: sum, kind: auPopKindForDetails(det) };
    }

    function auCompactionSummaryOwner(target) {
      if (!target || !target.closest) return null;
      var sum = target.closest("summary");
      if (!sum || !sum.parentNode || !sum.parentNode.matches) return null;
      var owner = sum.parentNode;
      return owner.matches('details[data-audit-owner="compaction"]') ? owner : null;
    }

    function auCompactionOpenPayload(owner) {
      if (!owner || !owner.matches || !owner.matches('details[data-audit-owner="compaction"]')) return null;
      var body = auDirectItems(owner);
      var rows = body ? Array.from(body.querySelectorAll(".au-hid[data-event-id]")) : [];
      var events = [];
      var rowById = Object.create(null);
      for (var i = 0; i < rows.length; i++) {
        var id = rows[i].getAttribute("data-event-id");
        if (!id) continue;
        rowById[id] = rows[i];
        events.push(auEventsById[id] || {
          id: id,
          kind: rows[i].getAttribute("data-kind") || "compaction",
          estimated: rows[i].classList.contains("au-estimated")
        });
      }
      var primary = auSelectCompactionPrimaryEvent(events);
      if (!primary) return null;
      var ev = auEventsById[primary.id] || primary;
      var rowEl = rowById[primary.id] || null;
      var sumEl = owner.querySelector("summary");
      var opts = {
        rowEl: rowEl || sumEl || owner,
        summary: ev,
        callId: (rowEl && rowEl.getAttribute("data-call-ref")) || (ev && ev.call_id) || "",
        tab: auEventHasOut(ev) ? "out" : undefined,
        label: sumEl ? sumEl.textContent.trim() : undefined
      };
      if (events.length > 1) {
        opts.primaryEventId = primary.id;
        opts.linkedEvents = events;
      }
      return { eventId: primary.id, opts: opts, sumEl: sumEl || owner };
    }

    function auOpenCompactionOwner(owner) {
      var payload = auCompactionOpenPayload(owner);
      if (!payload || !window.WsAudit) return false;
      auSetCurrentRow(payload.sumEl);
      window.WsAudit.openEvent(payload.eventId, payload.opts);
      return true;
    }

    doc.addEventListener("click", function (e) {
      var target = e.target;
      if (!target || !target.closest) return;
      var compOwner = auCompactionSummaryOwner(target);
      if (compOwner) {
        e.preventDefault();
        var compSel = window.getSelection && window.getSelection();
        if (compSel && !compSel.isCollapsed) return;
        var compSum = target.closest("summary");
        if (e.detail > 0 && compSum && typeof compSum.blur === "function") compSum.blur();
        auOpenCompactionOwner(compOwner);
        return;
      }
      var popTarget = auPopSummaryTarget(target);
      if (popTarget) {
        if (popTarget.kind === "subagent" && target.closest("a[href]")) return;
        e.preventDefault();
        var popSel = window.getSelection && window.getSelection();
        if (popSel && !popSel.isCollapsed) return;
        if (e.detail > 0 && popTarget.summary && typeof popTarget.summary.blur === "function") popTarget.summary.blur();
        auActivatePopDetails(popTarget.details, popTarget.summary);
        return;
      }
      var row = target.closest(".au-hid[data-event-id]");
      if (!row) return;
      var sel = window.getSelection && window.getSelection();
      if (sel && !sel.isCollapsed) return;
      auOpenAuditRow(row);
    });

    doc.addEventListener("keydown", function (e) {
      if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey) return;
      var t = e.target;
      if (!t || !t.closest) return;
      var tag = t.tagName || "";
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || t.isContentEditable) return;
      if ((e.key === "Enter" || e.key === " ") && t.closest("#d-conv-pop")) {
        var popHid = t.closest(".au-hid[data-event-id]");
        if (popHid) {
          e.preventDefault();
          if (!e.repeat) auOpenAuditRow(popHid);
        }
        return;
      }
      // Scope Decision (605): ONLY inside conversation pane (#convo),
      // never inside .au-win, #composer, #bcol, #files, #rail, drawers, or dialogs.
      if (t.closest(".au-win, #composer, .composer, #bcol, .bcol, #files, .fpane, #rail, .rail, .rpop, .drawer, .modal, [role='dialog']")) return;
      if (!t.closest("#convo")) return;

      if (e.key === "j" || e.key === "J" || e.key === "k" || e.key === "K") {
        var rows = window.WsAudit.visibleRows ? window.WsAudit.visibleRows() : [];
        if (!rows.length) return;
        e.preventDefault();
        var dir = (e.key === "j" || e.key === "J") ? 1 : -1;
        var cur = auCompactionSummaryOwner(t) ? t.closest("summary") : (t.closest(".au-row[data-call], .au-hid[data-event-id], .au-sysrow[data-event-id]") || auFocusedAuditEl);
        var idx = cur ? rows.indexOf(cur) : -1;
        var nextIdx = idx < 0 ? (dir > 0 ? 0 : rows.length - 1) : Math.max(0, Math.min(rows.length - 1, idx + dir));
        var next = rows[nextIdx];
        auSetCurrentRow(next);
        if (typeof next.focus === "function") next.focus();
        if (typeof next.scrollIntoView === "function") {
          try { next.scrollIntoView({ block: "nearest" }); } catch (err) {}
        }
        return;
      }

      if (e.key === "Enter" || e.key === " ") {
        var compOwner = auCompactionSummaryOwner(t);
        if (compOwner) {
          e.preventDefault();
          if (!e.repeat) auOpenCompactionOwner(compOwner);
          return;
        }
        var popKeyTarget = auPopSummaryTarget(t);
        if (popKeyTarget) {
          if (popKeyTarget.kind === "subagent" && t.closest("a[href]")) return;
          e.preventDefault();
          if (!e.repeat) auActivatePopDetails(popKeyTarget.details, popKeyTarget.summary);
          return;
        }
        var hidRow = t.matches && t.matches(".au-hid[data-event-id], .au-sysrow[data-event-id]") ? t : null;
        if (hidRow) {
          e.preventDefault();
          auOpenAuditRow(hidRow);
          return;
        }
        if (e.key === "Enter" && !t.closest("a, button, summary, details > summary, .d-act")) {
          var targetRow = auFocusedAuditEl && auFocusedAuditEl.isConnected
            ? auFocusedAuditEl
            : null;
          if (targetRow) {
            e.preventDefault();
            var focusedComp = auCompactionSummaryOwner(targetRow);
            if (focusedComp) auOpenCompactionOwner(focusedComp);
            else auOpenAuditRow(targetRow);
          }
        }
      }
    });

    auBootRows();
    window.WsAuditRows = {
      parseRFC3339Ns: auParseRFC3339Ns,
      cmpNs: auCmpNs,
      cmpAuditEvent: auCmpAuditEvent,
      isHiddenKind: auIsHiddenAuditKind,
      isSessionStartEvent: auIsSessionStartEvent,
      isProtocolNoiseEvent: auIsProtocolNoiseEvent,
      interleavePlan: auInterleavePlan,
      selectCompactionPrimaryEvent: auSelectCompactionPrimaryEvent,
      compactionEvent: auCompactionOpenPayload,
      openCallFallback: auActivatePopDetails,
      reconcile: auReconcileRows
    };
  }
