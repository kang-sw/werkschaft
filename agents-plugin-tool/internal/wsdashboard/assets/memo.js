/* Machine-global Dashboard Memos with live SSE sync. No markdown or HTML. */
(function (window) {
  "use strict";
  // Shortest column first, in list order; ties go left. keep maps a memo id to
  // the column it already holds, so saving an edit never moves other notes.
  function layout(ids, heights, count, keep) {
    var sums = [], out = {};
    for (var c = 0; c < count; c++) sums.push(0);
    ids.forEach(function (id, i) {
      var col = keep && keep[id] < count ? keep[id] : sums.indexOf(Math.min.apply(null, sums));
      out[id] = col; sums[col] += heights[i] || 0;
    });
    return out;
  }
  var KEYS_FULL = "<span><kbd>Enter</kbd> save</span><span><kbd>Shift</kbd>+<kbd>Enter</kbd> newline</span><span><kbd>Esc</kbd> cancel</span>";
  var KEYS_SHORT = "<span><kbd>↵</kbd> save</span><span><kbd>⇧↵</kbd> newline</span><span><kbd>Esc</kbd> cancel</span>";
  window.WsMemo = { layout: layout, mount: function (doc, rail, panel, close) {
    var input = doc.getElementById("memo-input"), list = doc.getElementById("memo-list");
    var title = doc.getElementById("memo-workspace"), status = doc.getElementById("memo-status");
    var counter = doc.getElementById("memo-n");
    var undo = doc.getElementById("memo-undo"), session = "", items = [];
    var shown = false, writable = false, busy = false, loaded = false, generation = 0, syncGen = 0, deleted = null, timer = 0, wide = false;
    // deferredMemos holds the latest SSE payload while an inline edit textarea
    // is open, so live updates never discard active typing.
    var deferredMemos = null;
    // slots: memo id -> column from the last placement; placed: the list width
    // it was made for; stale: the width changed while an edit was open.
    var slots = {}, placed = -1, stale = false;
    if (title) { title.textContent = ""; title.title = ""; }
    var narrow = window.matchMedia ? window.matchMedia("(max-width: 699.98px)") : null;
    function columns() { return (narrow && narrow.matches) || list.clientWidth < 390 ? 1 : 2; }
    var pickers = [], topicGeneration = 0;
    function closePickers() {
      ++topicGeneration;
      pickers.forEach(function (picker) {
        if (!picker) return;
        if (typeof picker.closePopups === "function") picker.closePopups();
        else if (typeof picker.close === "function") picker.close();
      });
    }
    function activeSourceWindow(rid) {
      if (!rid) return null;
      try {
        var frame = doc.querySelector(".sframe.on");
        var sw = frame ? frame.contentWindow : window;
        if (!sw || sw.document.documentElement.getAttribute("data-rid") !== rid) return null;
        return sw;
      } catch (_) { return null; }
    }
    function topics(done) {
      var rid = session, gen = topicGeneration, sw = activeSourceWindow(rid);
      if (!sw || !sw.wsCapsuleTopics) { done([]); return; }
      try {
        sw.wsCapsuleTopics(function (rows) {
          if (gen === topicGeneration && session === rid) done(rows);
        });
      } catch (_) { done([]); }
    }
    function files(q, done) {
      var rid = session, gen = topicGeneration, sw = activeSourceWindow(rid);
      if (!sw || !sw.wsComposerFiles) { done([]); return; }
      try {
        sw.wsComposerFiles(q, function (rows) {
          if (gen === topicGeneration && session === rid) done(rows);
        });
      } catch (_) { done([]); }
    }
    function commands(q, done) {
      var rid = session, gen = topicGeneration, sw = activeSourceWindow(rid);
      if (!sw || !sw.wsComposerCommands) { done([]); return; }
      try {
        sw.wsComposerCommands(q, function (rows) {
          if (gen === topicGeneration && session === rid) done(rows);
        });
      } catch (_) { done([]); }
    }
    function attach(area, cfg) {
      if (window.WsInput) {
        var inst = window.WsInput.attach(area, {
          keymap: "enter-save",
          voice: true,
          features: {
            markdown: true,
            capsules: true,
            mentions: true,
            topics: true,
            slash: true,
            imagePaste: false,
            longPaste: false,
            listContinuation: true,
            bangMode: false,
            autoGrow: true
          },
          providers: { topics: topics, files: files, commands: commands },
          preformattedCommands: true,
          onChange: function (val) { fits(val); },
          onSubmit: cfg && cfg.onSubmit,
          onCancel: cfg && cfg.onCancel
        });
        pickers.push(inst);
        return inst;
      }
      if (!window.WsCapsules) return null;
      window.WsCapsules.attach(area);
      pickers.push(window.WsCapsules.topicPicker(area, topics));
      return null;
    }
    function say(text) { status.textContent = text; }
    // The server refuses trimmed text over 8000 UTF-8 bytes (a lone surrogate
    // is stored as U+FFFD, 3 bytes); maxLength counts UTF-16 units and cannot.
    function byteLength(text) {
      var n = 0;
      for (var i = 0; i < text.length; i++) {
        var c = text.charCodeAt(i);
        if (c < 0x80) n += 1;
        else if (c < 0x800) n += 2;
        else if (c >= 0xd800 && c < 0xdc00 && i + 1 < text.length && (text.charCodeAt(i + 1) & 0xfc00) === 0xdc00) { n += 4; i++; }
        else n += 3;
      }
      return n;
    }
    var overMsg = "";
    function fits(text) {
      var n = byteLength(text.trim());
      if (n <= 8000) {
        if (overMsg && status.textContent === overMsg) say("");
        overMsg = ""; return true;
      }
      overMsg = wsT("js.memo.toolong", n, 8000); say(overMsg); return false;
    }
    function isEditing() {
      return !!(list && list.querySelector("textarea"));
    }
    function finishCancelledEdit() {
      fits(input.value);
      if (deferredMemos !== null) {
        items = deferredMemos;
        deferredMemos = null;
        render(false);
        return;
      }
      render(true);
    }
    function setExpanded(on) {
      var val = String(!!on);
      if (doc.querySelectorAll) {
        Array.prototype.forEach.call(doc.querySelectorAll(".memo-count"), function (el) {
          el.setAttribute("aria-expanded", val);
        });
      } else if (doc.getElementById) {
        var btn = doc.getElementById("memo-trigger");
        if (btn) btn.setAttribute("aria-expanded", val);
      }
    }
    function badge(overrideCount) {
      var val = typeof overrideCount === "number" ? overrideCount : (loaded ? items.length : null);
      if (val === null) return;
      var text = String(val);
      if (doc.querySelectorAll) {
        Array.prototype.forEach.call(doc.querySelectorAll("[data-memo-count]"), function (el) {
          el.textContent = text;
        });
      } else if (rail && rail.querySelectorAll) {
        Array.prototype.forEach.call(rail.querySelectorAll(".memo-count span"), function (el) {
          el.textContent = text;
        });
      }
      if (counter) counter.textContent = text;
    }
    function textLinks(box, text) {
      var re = /https?:\/\/[^\s<>]+/g, from = 0, match;
      while ((match = re.exec(text))) {
        box.appendChild(doc.createTextNode(text.slice(from, match.index)));
        var a = doc.createElement("a"); a.textContent = match[0]; a.href = match[0];
        a.target = "_blank"; a.rel = "noopener noreferrer"; box.appendChild(a);
        from = re.lastIndex;
      }
      box.appendChild(doc.createTextNode(text.slice(from)));
    }
    // keep: hold each memo in its previous column (edit save, edit cancel).
    // Everything else re-places, as does a keep render after a width change.
    function render(keep) {
      closePickers(); pickers = pickers.slice(0, 1);
      if (window.WsInput && window.WsInput.sweep) window.WsInput.sweep(list);
      list.textContent = "";
      if (window.WsCapsules && window.WsCapsules.sweep) window.WsCapsules.sweep();
      input.hidden = !writable; input.disabled = busy;
      if (counter) counter.textContent = loaded ? String(items.length) : "";
      if (loaded && !items.length) {
        var empty = doc.createElement("p"); empty.className = "memo-empty"; empty.textContent = "No memos yet.";
        list.appendChild(empty);
      }
      var count = items.length ? columns() : 1, cols = [], rows = [];
      for (var c = 0; items.length && c < count; c++) {
        cols.push(list.appendChild(doc.createElement("div"))); cols[c].className = "memo-col";
      }
      items.forEach(function (m) {
        var row = doc.createElement("article"), text = doc.createElement("div");
        row.className = "memo-note"; text.className = "memo-text";
        textLinks(text, m.text); row.appendChild(text);
        if (writable) {
          text.tabIndex = 0; text.setAttribute("role", "button"); text.setAttribute("aria-label", "Edit memo");
          function edit() {
            if (busy || row.querySelector("textarea")) return;
            var area = doc.createElement("textarea"); area.value = m.text; area.maxLength = 8000;
            area.setAttribute("aria-label", "Edit memo"); text.hidden = true; row.appendChild(area);
            var areaInst = attach(area, {
              onSubmit: function () {
                var val = areaInst ? areaInst.sendText() : area.value;
                if (val.trim()) change("edit", m.id, val);
              },
              onCancel: function (_inst, e) {
                if (e && e.stopPropagation) e.stopPropagation();
                finishCancelledEdit();
              }
            });
            var keys = doc.createElement("div"); keys.className = "memo-hint"; keys.setAttribute("aria-hidden", "true");
            keys.innerHTML = count > 1 ? KEYS_SHORT : KEYS_FULL;
            row.appendChild(keys); row.className = "memo-note memo-editing"; area.focus();
            if (!areaInst) {
              area.addEventListener("input", function () { fits(area.value); });
              area.addEventListener("keydown", function (e) {
                if (e.defaultPrevented || e.isComposing || e.keyCode === 229) return;
                if (e.key === "Escape") {
                  // The cancelled edit's over-limit refusal no longer applies; recheck the add draft instead.
                  e.preventDefault(); e.stopPropagation(); finishCancelledEdit();
                }
                if (e.key === "Enter" && !e.shiftKey) {
                  e.preventDefault();
                  if (area.value.trim()) change("edit", m.id, area.value);
                }
              });
            }
          }
          text.addEventListener("click", function (e) { if (!e.target.closest("a")) edit(); });
          text.addEventListener("keydown", function (e) { if (e.key === "Enter" && e.target === text) { e.preventDefault(); edit(); } });
          var del = doc.createElement("button"); del.className = "memo-delete";
          del.textContent = "✕"; del.setAttribute("aria-label", "Delete memo"); del.disabled = busy;
          del.addEventListener("click", function () {
            change("delete", m.id, "").then(function (ok) {
              if (!ok) return;
              clearTimeout(timer); deleted = { text: m.text }; undo.hidden = false;
              timer = setTimeout(function () { deleted = null; undo.hidden = true; }, 5000);
            });
          });
          row.appendChild(del);
        }
        cols[0].appendChild(row); rows.push(row);
      });
      // Every column has the same width, so heights measured in the first one
      // hold in any; one layout read, then the notes move to their columns.
      // Each note also costs the column's row gap, so a column of many short
      // notes is not mistaken for the shorter one.
      var gap = count > 1 && window.getComputedStyle ? parseFloat(window.getComputedStyle(cols[0]).rowGap) || 0 : 0;
      var ids = items.map(function (m) { return m.id; }), prior = keep && !stale ? slots : null, width = list.clientWidth;
      function place() {
        slots = layout(ids, count > 1 ? rows.map(function (row) { return row.offsetHeight + gap; }) : [], count, prior);
        rows.forEach(function (row, i) { cols[slots[items[i].id]].appendChild(row); });
      }
      place();
      // The one-column measuring stack can show a layout scrollbar the split
      // columns do not (or the reverse), so its heights were read at another
      // width; measure once more in place at the final width.
      if (count > 1 && list.clientWidth !== width) place();
      placed = list.clientWidth; stale = false;
      badge();
    }
    function refit() {
      if (!shown || !loaded || list.clientWidth === placed) return;
      if (list.querySelector("textarea")) stale = true; else render();
    }
    function request(url, options) {
      return window.fetch(url, options).then(function (r) {
        if (!r.ok) return r.text().then(function (text) { throw new Error(text || "Memo request failed"); });
        return r.json();
      });
    }
    function reload() {
      var gen = ++generation, itemGen = ++syncGen;
      loaded = false; writable = false; items = []; deferredMemos = null; render(); say("Loading…");
      request("/rail/memos", { credentials: "same-origin" }).then(function (data) {
        if (gen !== generation || !shown) return;
        writable = data.writable;
        if (itemGen === syncGen) { loaded = true; items = data.memos; deferredMemos = null; render(); }
        else if (!isEditing()) render();
        say(writable ? "" : "Read-only on LAN");
        if (writable && !isEditing()) input.focus();
      }).catch(function (e) { if (gen === generation) say(e.message); });
    }
    function receive(data) {
      if (!data || !Array.isArray(data.memos)) return;
      ++syncGen;
      var next = data.memos;
      var nextCount = typeof data.count === "number" ? data.count : next.length;
      if (isEditing()) {
        deferredMemos = next;
        badge(nextCount);
        return;
      }
      deferredMemos = null;
      items = next;
      loaded = true;
      if (shown) render();
      else badge(nextCount);
    }
    function change(action, id, text) {
      if (busy || !writable) return Promise.resolve(false);
      if (action !== "delete" && !fits(text)) return Promise.resolve(false);
      var gen = generation;
      busy = true; input.disabled = true; say("");
      return request("/rail/memos", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action: action, id: id, text: text })
      }).then(function (data) {
        if (gen !== generation) return false;
        ++syncGen;
        items = data.memos;
        deferredMemos = null;
        if (action === "add") {
          if (input.wsInput) input.wsInput.setValue("");
          else input.value = "";
        }
        return true;
      }).catch(function (e) { if (gen === generation) say(e.message); return false; }).then(function (ok) {
        busy = false; input.disabled = false;
        if (ok) render(action === "edit");
        return ok;
      });
    }
    function sync(rid) {
      if (session !== rid) {
        closePickers();
        session = rid;
      }
      if (shown) badge();
    }
    function position() {
      var rect = rail ? rail.getBoundingClientRect() : { right: 0, width: 0, top: 12 };
      var left = wide ? (rect.width > 0 ? rect.right : 12) : (rect.width > 0 ? 12 + rect.width : 12);
      panel.style.setProperty("--memo-left", left + "px");
      panel.style.setProperty("--memo-top", (wide && rect.width > 0 ? Math.max(12, rect.top) : 12) + "px");
    }
    function open(on, isWide) {
      shown = on; wide = isWide; panel.setAttribute("aria-hidden", String(!on));
      setExpanded(on);
      if ("inert" in panel) panel.inert = !on;
      position();
      if (on) reload(); else { ++generation; deferredMemos = null; closePickers(); input.blur(); }
    }
    var inputInst = attach(input, {
      onSubmit: function () {
        var val = inputInst ? inputInst.sendText() : input.value;
        if (val.trim()) change("add", "", val);
      }
    });
    if (!inputInst) {
      input.addEventListener("input", function () { fits(input.value); });
      input.addEventListener("keydown", function (e) {
        if (e.defaultPrevented || e.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter" && !e.shiftKey) {
          e.preventDefault(); if (input.value.trim()) change("add", "", input.value);
        }
      });
    }
    undo.querySelector("button").addEventListener("click", function () {
      if (!deleted) return;
      var text = deleted.text, draft = input.value;
      change("add", "", text).then(function (ok) { if (ok) { input.value = draft; deleted = null; undo.hidden = true; clearTimeout(timer); } });
    });
    doc.getElementById("memo-close").addEventListener("click", function () { close(false); });
    if (doc.addEventListener) {
      doc.addEventListener("ws-memos", function (e) { if (e && e.detail) receive(e.detail); });
    }
    rail.addEventListener("click", function (e) {
      var button = e.target.closest(".memo-count");
      if (button) { e.preventDefault(); e.stopPropagation(); close(!shown); }
    }, true);
    window.addEventListener("resize", function () { position(); refit(); });
    return { open: open, toggle: function () { close(!shown); }, sync: sync, receive: receive, remember: function () {
      try { window.sessionStorage.setItem("ws.memo.resume", shown ? "1" : ""); } catch (_) {}
    }, resume: function () {
      try { var on = window.sessionStorage.getItem("ws.memo.resume") === "1"; window.sessionStorage.removeItem("ws.memo.resume"); return on; } catch (_) { return false; }
    } };
  } };
})(window);
