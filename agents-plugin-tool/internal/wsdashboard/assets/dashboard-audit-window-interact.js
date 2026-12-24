    // --- interactions: blob popover, copy, card toggles, rail sync, lifecycle ---
    var winStates = typeof WeakMap === "function" ? new WeakMap() : null;

    function createWinState(win) {
      return {
        win: win || null,
        winId: win && win.id != null ? String(win.id) : "0",
        copyTimers: new Map(),
        copyGen: 0,
        focusAnims: new Set(),
        clearBindTimers: null,
        hidePop: null,
        extraCleanups: [],
        disposed: false
      };
    }

    function ensureWinState(win) {
      if (!win || typeof win !== "object") return createWinState(null);
      var st = winStates ? winStates.get(win) : win._auWdState;
      if (!st) {
        st = createWinState(win);
        if (winStates) winStates.set(win, st);
        else win._auWdState = st;
      } else if (win.id != null) {
        st.winId = String(win.id);
      }
      return st;
    }

    function getWinState(win) {
      if (!win || typeof win !== "object") return null;
      return winStates ? winStates.get(win) : (win._auWdState || null);
    }

    function popOwnerFor(winId) {
      return "au-wd-pop-" + (winId != null ? String(winId) : "0");
    }

    function cancelPopScheduler(winId) {
      var w = typeof window !== "undefined" ? window : null;
      if (w && w.wsLayoutScheduler && typeof w.wsLayoutScheduler.cancelOwner === "function") {
        w.wsLayoutScheduler.cancelOwner(popOwnerFor(winId));
      }
    }

    function isMotionReduced() {
      var d = typeof doc !== "undefined" ? doc : (typeof document !== "undefined" ? document : null);
      var rt = d && d.documentElement;
      if (rt && rt.hasAttribute && rt.hasAttribute("data-animation-paused")) return true;
      var w = typeof window !== "undefined" ? window : null;
      var mm = w && typeof w.matchMedia === "function"
        ? function (q) { return w.matchMedia(q); }
        : (typeof matchMedia === "function" ? matchMedia : null);
      if (mm) {
        try {
          var mql = mm("(prefers-reduced-motion: reduce)");
          if (mql && mql.matches) return true;
        } catch (e) {}
      }
      return false;
    }

    function trackFocusAnim(state, anim) {
      if (!anim || !state || !state.focusAnims) return;
      state.focusAnims.add(anim);
      var drop = function () { state.focusAnims.delete(anim); };
      anim.onfinish = drop;
      anim.oncancel = drop;
    }

    function disposeState(state) {
      if (!state || state.disposed) return;
      state.disposed = true;
      state.copyGen++;
      if (state.copyTimers && state.copyTimers.size) {
        state.copyTimers.forEach(function (tid, btnEl) {
          clearTimeout(tid);
          if (btnEl && typeof btnEl.getAttribute === "function") {
            var lbl = btnEl.getAttribute("data-au-wd-label");
            if (lbl) btnEl.textContent = lbl;
          }
        });
        state.copyTimers.clear();
      }
      if (typeof state.clearBindTimers === "function") state.clearBindTimers();
      if (typeof state.hidePop === "function") state.hidePop();
      if (state.focusAnims && state.focusAnims.size) {
        var anims = Array.from(state.focusAnims);
        state.focusAnims.clear();
        anims.forEach(function (anim) {
          try { if (anim && typeof anim.cancel === "function") anim.cancel(); } catch (e) {}
        });
      }
      cancelPopScheduler(state.winId);
      if (state.extraCleanups && state.extraCleanups.length) {
        var fns = state.extraCleanups.slice();
        state.extraCleanups.length = 0;
        for (var i = 0; i < fns.length; i++) {
          try { fns[i](); } catch (e) {}
        }
      }
    }

    // Idempotent per-window cleanup: clears copy/hover timers, cancels
    // focusCard animations, cancels per-window layout scheduler jobs, and runs
    // any extra cleanups registered via onDispose(win, fn).
    function dispose(win) {
      var st = getWinState(win);
      if (st) {
        disposeState(st);
        return;
      }
      if (win && typeof win === "object" && win.id != null) {
        cancelPopScheduler(win.id);
      }
    }

    function onDispose(win, fn) {
      if (typeof fn !== "function") return;
      var st = ensureWinState(win);
      st.disposed = false;
      st.extraCleanups.push(fn);
    }

    function copy(text, btnEl, state) {
      var gen = state ? state.copyGen : 0;
      var done = function (ok) {
        if (!btnEl) return;
        if (state && gen !== state.copyGen) return;
        if (state) state.disposed = false;
        var was = btnEl.getAttribute("data-au-wd-label") || btnEl.textContent;
        btnEl.setAttribute("data-au-wd-label", was);
        btnEl.textContent = ok ? "Copied" : "Copy failed";
        if (state && state.copyTimers) {
          var prev = state.copyTimers.get(btnEl);
          if (prev) clearTimeout(prev);
        }
        var timer = setTimeout(function () {
          if (state && state.copyTimers && state.copyTimers.get(btnEl) === timer) {
            state.copyTimers.delete(btnEl);
          }
          if (!state || gen === state.copyGen) btnEl.textContent = was;
        }, 1200);
        if (state && state.copyTimers) state.copyTimers.set(btnEl, timer);
      };
      var w = typeof window !== "undefined" ? window : null;
      if (typeof navigator !== "undefined" && navigator.clipboard && w && w.isSecureContext) {
        navigator.clipboard.writeText(text).then(function () { done(true); }, function () { done(false); });
      } else if (typeof copyText === "function") {
        copyText(text, true); done(true);
      } else done(false);
    }
    function cardFor(root, key) {
      var cards = root.querySelectorAll(".au-wd-blob[data-au-wd-card]");
      for (var i = 0; i < cards.length; i++) if (cards[i].getAttribute("data-au-wd-card") === key) return cards[i];
      return null;
    }
    function markRefs(root, key, on) {
      root.querySelectorAll(".au-wd-ref").forEach(function (r) {
        r.classList.toggle("au-wd-hot", !!on && r.getAttribute("data-au-wd-blob") === key);
      });
      root.querySelectorAll(".au-wd-blob").forEach(function (c) {
        c.classList.toggle("au-wd-hot", !!on && c.getAttribute("data-au-wd-card") === key);
      });
    }
    function focusCard(root, key, state) {
      var card = cardFor(root, key);
      if (!card) return false;
      card.setAttribute("data-au-wd-open", "1");
      var t = card.querySelector("[data-au-wd-toggle]");
      if (t) t.setAttribute("aria-expanded", "true");
      var reduced = isMotionReduced();
      if (typeof card.scrollIntoView === "function") {
        try { card.scrollIntoView({ block: "nearest", behavior: reduced ? "auto" : "smooth" }); } catch (e) {}
      }
      if (!reduced && typeof card.animate === "function") {
        if (state) state.disposed = false;
        var anim = null;
        try {
          anim = card.animate(
            [
              { transform: "scale(1)", opacity: 1 },
              { transform: "scale(1.015)", opacity: 0.72, offset: 0.28 },
              { transform: "scale(1)", opacity: 1 }
            ],
            { duration: 900, easing: "ease-out" }
          );
        } catch (e) { anim = null; }
        trackFocusAnim(state, anim);
      }
      if (t && t.focus) t.focus({ preventScroll: true });
      return true;
    }
    function popHtml(key, text) {
      var has = text != null, f = has ? formatBlob(text, POP_LINES) : null;
      return '<div class="au-wd-pophd"><code class="au-wd-popkey">' + auEsc(key) + "</code>" +
        (has ? '<span class="au-wd-blobmeta">' + auEsc(fmtBytes(utf8Len(text)) + " · " + plural(lineCount(text), "line") + kindLabel(f)) + "</span>" : chip("missing from blobs", "warn")) + "</div>" +
        (has ? (f.md ? '<div class="au-wd-popbody" data-au-wd-mode="md"><div class="au-wd-md au-wd-popmd" data-au-wd-md-pop="' + auEsc(key) + '"></div>' : "") +
          codeBlock(f.lines, "au-wd-popsrc" + (f.md ? " au-wd-rawsrc" : ""), true) + (f.md ? "</div>" : "") +
          (f.more ? '<div class="au-wd-more">… ' + auEsc(plural(f.more, "more line")) + "</div>" : "") : "") +
        '<div class="au-wd-popacts">' + (has ? btn("Copy", 'data-au-wd-copy="blob" data-au-wd-key="' + auEsc(key) + '"') + btn("Focus blob", 'data-au-wd-focus="' + auEsc(key) + '"') : "") + "</div>";
    }
    function bind(panel, win, res) {
      var data = res && res.wsdo;
      if (!panel || !data) return function () {};
      var root = panel.querySelector(".au-wd");
      if (!root) return function () {};
      var prevState = getWinState(win);
      if (prevState && !prevState.disposed) disposeState(prevState);
      var state = win && typeof win === "object" ? ensureWinState(win) : createWinState(null);
      state.disposed = false;
      var popOwner = popOwnerFor(state.winId);
      var pop = root.querySelector(".au-wd-pop");
      var st = { ref: null, pinned: false, showTimer: 0, hideTimer: 0, placeTimer: 0, gen: 0 };
      function clearTimers() {
        if (st.showTimer) { clearTimeout(st.showTimer); st.showTimer = 0; }
        if (st.hideTimer) { clearTimeout(st.hideTimer); st.hideTimer = 0; }
        if (st.placeTimer) { clearTimeout(st.placeTimer); st.placeTimer = 0; }
      }
      function hide() {
        clearTimers();
        st.gen++;
        if (st.ref) { st.ref.removeAttribute("aria-expanded"); markRefs(root, st.ref.getAttribute("data-au-wd-blob"), false); }
        st.ref = null; st.pinned = false;
        if (!pop || pop.hidden) return;
        pop.hidden = true;
      }
      state.clearBindTimers = clearTimers;
      state.hidePop = hide;
      function place(ref) {
        var gen = ++st.gen;
        var apply = function (left, top) {
          if (gen !== st.gen || !pop) return;
          pop.style.left = left + "px";
          pop.style.top = top + "px";
          pop.hidden = false;
        };
        var w = typeof window !== "undefined" ? window : null;
        // Measure in the shared read phase; position in the write phase.
        // The timer fallback stays outside the read callback so the
        // frontendcontract read-phase analysis sees only geometry reads.
        var compute = function () {
          if (gen !== st.gen || !pop) return null;
          var rr = ref.getBoundingClientRect(), br = root.getBoundingClientRect();
          var wPx = Math.min(440, Math.max(220, br.width * .92));
          return {
            left: Math.max(4, Math.min(rr.left - br.left, br.width - wPx - 4)),
            top: rr.bottom - br.top + 6
          };
        };
        if (w && typeof w.wsReadPhase === "function" && typeof w.wsWritePhase === "function") {
          w.wsReadPhase(function () {
            var p = compute();
            if (p) w.wsWritePhase(function () { apply(p.left, p.top); }, { owner: popOwner, key: "place" });
          }, { owner: popOwner, key: "measure" });
        } else {
          if (st.placeTimer) clearTimeout(st.placeTimer);
          st.placeTimer = setTimeout(function () {
            st.placeTimer = 0;
            var p = compute();
            if (p) apply(p.left, p.top);
          }, 0);
        }
      }
      function show(ref, pinned) {
        if (!pop || !ref) return;
        state.disposed = false;
        clearTimers();
        var key = ref.getAttribute("data-au-wd-blob");
        if (st.ref && st.ref !== ref) { st.ref.removeAttribute("aria-expanded"); markRefs(root, st.ref.getAttribute("data-au-wd-blob"), false); }
        st.ref = ref; st.pinned = !!pinned;
        ref.setAttribute("aria-expanded", "true");
        var ptext = Object.prototype.hasOwnProperty.call(data.blobs || {}, key) ? data.blobs[key] : null;
        pop.innerHTML = popHtml(key, ptext);
        var pmd = ptext != null && pop.querySelector ? pop.querySelector("[data-au-wd-md-pop]") : null;
        if (pmd) mountInto(pmd, headLines(String(ptext), POP_LINES));
        markRefs(root, key, true);
        place(ref);
      }
      function softHide() {
        if (st.pinned) return;
        state.disposed = false;
        if (st.hideTimer) clearTimeout(st.hideTimer);
        st.hideTimer = setTimeout(function () { st.hideTimer = 0; hide(); }, 180);
      }
      root.addEventListener("pointerover", function (e) {
        var ref = e.target.closest && e.target.closest(".au-wd-ref");
        if (ref && ref !== st.ref) {
          if (st.pinned) return;
          state.disposed = false;
          if (st.showTimer) clearTimeout(st.showTimer);
          st.showTimer = setTimeout(function () { st.showTimer = 0; show(ref, false); }, 90);
        } else if (ref || (e.target.closest && e.target.closest(".au-wd-pop"))) {
          if (st.hideTimer) { clearTimeout(st.hideTimer); st.hideTimer = 0; }
        }
        var card = e.target.closest && e.target.closest(".au-wd-blob");
        if (card && !st.ref) markRefs(root, card.getAttribute("data-au-wd-card"), true);
      });
      root.addEventListener("pointerout", function (e) {
        var to = e.relatedTarget;
        var from = e.target.closest && (e.target.closest(".au-wd-ref") || e.target.closest(".au-wd-pop"));
        if (from && !(to && to.closest && (to.closest(".au-wd-ref") === st.ref || to.closest(".au-wd-pop")))) {
          if (st.showTimer) { clearTimeout(st.showTimer); st.showTimer = 0; }
          softHide();
        }
        var card = e.target.closest && e.target.closest(".au-wd-blob");
        if (card && !st.ref && !(to && to.closest && to.closest(".au-wd-blob") === card)) markRefs(root, card.getAttribute("data-au-wd-card"), false);
      });
      root.addEventListener("focusin", function (e) {
        var ref = e.target.closest && e.target.closest(".au-wd-ref");
        if (ref && ref !== st.ref) show(ref, false);
      });
      root.addEventListener("focusout", function (e) {
        var to = e.relatedTarget;
        if (st.ref && !st.pinned && !(to && to.closest && (to.closest(".au-wd-pop") || to.closest(".au-wd-ref")))) softHide();
      });
      root.addEventListener("keydown", function (e) {
        var ref = e.target.closest && e.target.closest(".au-wd-ref");
        if (e.key === "Escape" && pop && !pop.hidden) {
          var back = st.ref;
          hide();
          if (back && back.focus) back.focus();
          e.stopPropagation(); e.preventDefault();
        } else if (ref && (e.key === "Enter" || e.key === " ")) {
          e.preventDefault();
          activate(ref);
        }
      });
      function activate(ref) {
        if (st.ref === ref && st.pinned) { hide(); return; }
        show(ref, true);
      }
      root.addEventListener("click", function (e) {
        var t = e.target;
        var ref = t.closest && t.closest(".au-wd-ref");
        if (ref) { e.stopPropagation(); activate(ref); return; }
        var vw = t.closest && t.closest("[data-au-wd-view]");
        if (vw) {
          e.stopPropagation();
          var host = vw.closest("[data-au-wd-mode]");
          if (host) {
            var toRaw = host.getAttribute("data-au-wd-mode") !== "raw";
            host.setAttribute("data-au-wd-mode", toRaw ? "raw" : "md");
            vw.setAttribute("aria-pressed", toRaw ? "true" : "false");
            vw.textContent = toRaw ? "Rendered" : "Raw";
          }
          return;
        }
        var cp = t.closest && t.closest("[data-au-wd-copy]");
        if (cp) {
          e.stopPropagation();
          var what = cp.getAttribute("data-au-wd-copy");
          var text = what === "code" ? data.code : what === "ret" ? data.ret : (data.blobs || {})[cp.getAttribute("data-au-wd-key")];
          copy(String(text == null ? "" : text), cp, state);
          return;
        }
        var fo = t.closest && t.closest("[data-au-wd-focus]");
        if (fo) { e.stopPropagation(); var k = fo.getAttribute("data-au-wd-focus"); hide(); focusCard(root, k, state); return; }
        var tg = t.closest && t.closest("[data-au-wd-toggle]");
        if (tg) {
          e.stopPropagation();
          var card = tg.closest(".au-wd-blob");
          var cur = card.getAttribute("data-au-wd-open");
          // Blobs start collapsed (no data-au-wd-open yet).
          var open = cur !== "1";
          card.setAttribute("data-au-wd-open", open ? "1" : "0");
          tg.setAttribute("aria-expanded", open ? "true" : "false");
          return;
        }
        var all = t.closest && t.closest("[data-au-wd-all]");
        if (all) {
          e.stopPropagation();
          var openAll = all.getAttribute("data-au-wd-all") === "1";
          root.querySelectorAll(".au-wd-blob").forEach(function (c) {
            c.setAttribute("data-au-wd-open", openAll ? "1" : "0");
            var b = c.querySelector("[data-au-wd-toggle]");
            if (b) b.setAttribute("aria-expanded", openAll ? "true" : "false");
          });
          all.setAttribute("data-au-wd-all", openAll ? "0" : "1");
          all.textContent = openAll ? "Collapse all" : "Expand all";
          return;
        }
        if (st.pinned && !(t.closest && t.closest(".au-wd-pop"))) hide();
      });
      // Mount prose blobs as Markdown. Without a parser the placeholder's
      // host falls back to the raw numbered lines and drops the toggle.
      function mountInto(box, text) {
        if (box.getAttribute("data-au-wd-mounted")) return;
        if (mountMarkdown(box, text)) { box.setAttribute("data-au-wd-mounted", "1"); return; }
        var host = box.closest && box.closest("[data-au-wd-mode]");
        if (!host) return;
        host.setAttribute("data-au-wd-mode", "raw");
        var vb = host.querySelector("[data-au-wd-view]");
        if (vb) vb.hidden = true;
      }
      root.querySelectorAll("[data-au-wd-md]").forEach(function (box) {
        var key = box.getAttribute("data-au-wd-md"), blobs = data.blobs || {};
        if (Object.prototype.hasOwnProperty.call(blobs, key)) mountInto(box, headLines(String(blobs[key]), BLOB_LINES));
      });
      var disposeWin = function () { disposeState(state); };
      if (win && typeof win === "object") win.wsDoDispose = disposeWin;
      return disposeWin;
    }

    return { isDoName: isDoName, isDoEvent: isDoEvent, highlight: highlight, splitTrace: splitTrace, parseInput: parseInput, render: render, bind: bind, dispose: dispose, onDispose: onDispose,
      classifyBlob: classifyBlob, mountMarkdown: mountMarkdown, formatCode: formatJs, shouldFormat: shouldFormat, lexCode: jsLex };
  })();
