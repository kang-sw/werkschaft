  function lkSeriesLower(points, ts, after) {
    var lo = 0, hi = points.length;
    while (lo < hi) {
      var mid = (lo + hi) >>> 1;
      if (points[mid].ts < ts || after && points[mid].ts === ts) lo = mid + 1;
      else hi = mid;
    }
    return lo;
  }
  // O(log(samples) + pixels + visible segment boundaries), with one outside
  // point at each viewport edge. Neither index scans history during gestures.
  function lkSeriesWindow(series, b, pixels) {
    var index = lkSeriesIndexed(series), points = index.points, n = points.length;
    var lo = lkSeriesLower(points, b.viewStart, false), hi = lkSeriesLower(points, b.viewEnd, true);
    var out = [], size = 1, level = 0, budget = Math.max(1, Math.ceil(pixels));
    while (size * 2 <= (hi - lo) / budget) { size *= 2; level++; }
    if (lo) out.push(points[lo - 1]);
    for (var i = lo; i < hi;) {
      var step = size, lev = level;
      while ((i + index.offset) % step || i + step > hi) { step /= 2; lev--; }
      Array.prototype.push.apply(out, index.levels[lev][(i + index.offset) / step - index.bases[lev]]);
      i += step;
    }
    if (hi < n) out.push(points[hi]);
    // Extrema alone can omit an entire constant-valued interval between gaps.
    // Merge its exact endpoints from the edge index without sorting or scanning
    // off-screen boundaries. Rendering every interval costs its own endpoints.
    var edges = index.edges, from = lkSeriesLower(edges, b.viewStart, false), end = lkSeriesLower(edges, b.viewEnd, true);
    if (from === end) return out;
    var merged = [], at = 0;
    while (at < out.length || from < end) {
      var left = out[at], right = from < end ? edges[from] : null;
      if (!right || left && left._lkIndex < right._lkIndex) merged.push(out[at++]);
      else { merged.push(edges[from++]); if (left === right) at++; }
    }
    return merged;
  }
  function lkSeriesNearest(series, ts) {
    var points = lkSeriesIndexed(series).points, i = lkSeriesLower(points, ts, false);
    return i === 0 ? points[0] : i === points.length || ts - points[i - 1].ts <= points[i].ts - ts ? points[i - 1] : points[i];
  }
  function lkSeriesPath(series, key, b, ceiling, area, edges) {
    var out = "", prev = null, open = false, lastX = 0, lastY = 0, count = 0;
    function close() { if (open && !area && count === 1) out += " L" + (Number(lastX) + 0.5).toFixed(2) + "," + lastY; if (open && area) out += " L" + lastX + ",100 Z"; open = false; count = 0; }
    series.forEach(function (p) {
      if (!p || !edges && (p.ts < b.viewStart || p.ts > b.viewEnd) || lkNum(p[key]) == null) { close(); prev = null; return; }
      if (prev && (p.gap_before || (p._lkSegments && prev._lkSegments ? p._lkSegments[key] !== prev._lkSegments[key] : p.ts - prev.ts > lkSeriesGap(series._lkStep || 5000)))) close();
      var x = ((p.ts - b.viewStart) / b.total * 1000).toFixed(2), y = (96 - Math.max(0, Math.min(1, p[key] / ceiling)) * 90).toFixed(2);
      out += open ? " L" + x + "," + y : (area ? " M" + x + ",100 L" : " M") + x + "," + y;
      open = true; count++; lastX = x; lastY = y; prev = p;
    });
    close(); return out;
  }
  // --- end lk telemetry pure helpers

  var lkTrig = botBarEl ? botBarEl.querySelector(".lk-trigger") : null;
  // view: the last full read (modal); pill: the last history-free read (pill);
  // live: whichever landed last. folds: host id -> true while its retired
  // slot fold is expanded (collapsed by default).
  var lk = { view: null, pill: null, live: null, folds: Object.create(null), elasticFolds: Object.create(null), elasticKeys: Object.create(null), rev: -1, busy: false, again: false, open: false, E: null, span: 1 * 3600000, follow: true, start: 0, tw: 0, raf: 0, drag: null, fling: null, noClick: false, filter: "all", q: "", sel: "", det: false, origin: "", qHost: "", timer: 0, ticks: 0, hold: null, holdSel: "",
    metrics: null, mBusy: false, mHold: 0, mP: 0, mM: 0, mWindow: "", mAgain: false,
    analyzeBusy: false, traceModUrl: "", traceModPromise: null };

  function lkT(key) { return typeof wsT === "function" ? wsT.apply(null, arguments) : key; }
  function lkEl(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function lkSvg(html) {
    var t = document.createElement("template");
    t.innerHTML = '<svg class="i" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + html + "</svg>";
    return t.content.firstChild;
  }
  function lkAttr(el, name, val) { if (el.getAttribute(name) !== val) el.setAttribute(name, val); }

  function lkSumText(s) {
    s = s || {};
    return lkT("js.lk.sum", s.active || 0, s.remote_active || 0, s.queued || 0);
  }
  // One tonal chip of the capsule: its holder count, its host's queued pill,
  // and (remote chip) the attention flag shown when nothing is queued.
  function lkChipSync(chip, n, queued, flag) {
    if (!chip) return;
    var num = chip.querySelector(".lk-n"), qp = chip.querySelector('[data-k="q"]'), fp = chip.querySelector('[data-k="flag"]');
    lkAttr(chip, "data-busy", String(n > 0));
    if (num) lkSetText(num, String(n));
    if (qp) {
      if (qp.hidden !== !(queued > 0)) qp.hidden = !(queued > 0);
      var qn = qp.querySelector(".lk-qn");
      if (qn) lkSetText(qn, String(queued));
      if (queued > 0) qp.title = lkT("js.lk.pill.queued", queued);
    }
    if (fp && fp.hidden !== !flag) fp.hidden = !flag;
  }
  // The capsule's tooltip and accessible name: local / remote split first,
  // then only the conditions that are true.
  function lkPillTip(v, L) {
    var tip = lkT("js.lk.title") + " (`) — ";
    if (!v) return tip + lkT("js.lk.loading");
    if (v.error) return tip + lkT("js.lk.fail", v.error);
    var p = lkPillSplit(v), parts = [lkT("js.lk.pill.split", p.local, p.remote)];
    if (p.queued) parts.push(lkT("js.lk.pill.queued", p.queued));
    if (p.suspect) parts.push(lkT("js.lk.pill.suspect"));
    if (p.fencing) parts.push(lkT("js.lk.pill.fencing"));
    tip += parts.join(" · ");
    if (L) tip += "\n" + lkMemTip(L);
    return tip;
  }
  function lkTrigSync() {
    if (!lkTrig) return;
    var v = lk.live, p = lkPillSplit(v && !v.error ? v : null), L = lkPillMetrics();
    lkAttr(lkTrig, "data-state", lkPillState(v));
    lkChipSync(lkTrig.querySelector('[data-side="local"]'), p.local, p.ql, false);
    lkChipSync(lkTrig.querySelector('[data-side="remote"]'), p.remote, p.qr, !p.queued && (p.suspect || p.fencing));
    var tip = lkPillTip(v, L);
    if (lkTrig.title !== tip) { lkTrig.title = tip; lkTrig.setAttribute("aria-label", tip); }
    lkTelePill(L);
  }

  // The local readout of the pill, or null (collector 404/503, unavailable
  // host): the pill then shows no telemetry at all.
  function lkPillMetrics() {
    var m = lk.metrics, L = m && (m.local || m.hosts && m.hosts.local);
    return L && (L.status || "ok") === "ok" && lkNum(L.cpu_pct) != null ? L : null;
  }
  // Built once inside the local chip, hidden until the first good sample:
  // `[cpu icon] 42%  [memory icon] 18.2G`. The two items are separated by
  // spacing alone, never a divider element.
  function lkTeleInit() {
    if (!lkTrig || lkTrig.querySelector(".lk-tele")) return;
    var t = lkEl("span", "lk-tele"), host = lkTrig.querySelector('[data-side="local"]') || lkTrig;
    t.hidden = true;
    t.setAttribute("aria-hidden", "true");
    ["cpu", "mem"].forEach(function (k) {
      var it = t.appendChild(lkEl("span", "lk-tele-it"));
      it.setAttribute("data-k", k);
      it.appendChild(lkEl("span", "lk-tele-v"));
    });
    host.appendChild(t);
  }
  function lkTelePill(L) {
    var t = lkTrig && lkTrig.querySelector(".lk-tele");
    if (!t) return;
    if (t.hidden !== !L) t.hidden = !L;
    if (!L) {
      ["cpu", "mem"].forEach(function (k) {
        var it = t.querySelector('[data-k="' + k + '"]');
        lkSetText(it.lastChild, ""); lkAttr(it, "data-tone", "");
      });
      return;
    }
    var vals = { cpu: lkNum(L.cpu_pct), mem: lkMemPct(L) }, txt = { cpu: lkPctTxt(L.cpu_pct), mem: lkNum(L.mem_used_bytes) == null ? "—" : lkMemG(L.mem_used_bytes) };
    ["cpu", "mem"].forEach(function (k) {
      var it = t.querySelector('[data-k="' + k + '"]'), p = vals[k];
      // The icons come from the view module, which loads after this one, so the
      // first sample (never the init pass) is the earliest they can be drawn.
      if (!it.querySelector("[data-ico]")) {
        var ico = lkSvg(LK_ICO[k]);
        ico.setAttribute("data-ico", "1");
        it.insertBefore(ico, it.firstChild);
      }
      lkSetText(it.lastChild, txt[k]);
      lkAttr(it, "data-tone", p == null ? "" : lkTone(p));
    });
  }

  // Applies a fresh (or cleared) lk.metrics to the pill and, while open, the modal.
  function lkMetricsApply() {
    lkTrigSync();
    var E = lk.E;
    if (!lk.open || !E) return;
    lkMetricsPatch();
  }
  function lkPlainObject(v) {
    if (!v || Object.prototype.toString.call(v) !== "[object Object]") return false;
    var proto = Object.getPrototypeOf(v);
    return proto === null || Object.getPrototypeOf(proto) === null;
  }
  function lkMetricsValid(m) {
    function numbers(o, keys) { return keys.every(function (k) { return o[k] == null || lkNum(o[k]) != null; }); }
    function host(h) {
      if (!lkPlainObject(h) || !numbers(h, ["cpu_pct", "mem_pct", "mem_used_bytes", "mem_total_bytes", "disk_read_bps", "disk_write_bps"])) return false;
      if (h.slots !== undefined && (!lkPlainObject(h.slots) || !Object.keys(h.slots).every(function (k) {
        return lkPlainObject(h.slots[k]) && numbers(h.slots[k], ["cpu_pct", "mem_bytes", "io_read_bps", "io_write_bps", "procs"]);
      }))) return false;
      if (h.external_active !== undefined && (!Array.isArray(h.external_active) || !h.external_active.every(function (x) { return typeof x === "string" || lkPlainObject(x); }))) return false;
      var prev = -Infinity;
      if (h.series !== undefined && (!Array.isArray(h.series) || !h.series.every(function (p) {
        if (!lkPlainObject(p) || !["ts", "cpu_pct", "mem_pct", "disk_read_bps", "disk_write_bps"].every(function (k) { return lkNum(p[k]) != null; }) || p.ts < prev) return false;
        prev = p.ts; return true;
      }))) return false;
      return true;
    }
    return lkPlainObject(m) && (m.local !== undefined || m.hosts !== undefined) &&
      (m.local === undefined || host(m.local)) &&
      (m.hosts === undefined || lkPlainObject(m.hosts) && Object.keys(m.hosts).every(function (id) { return host(m.hosts[id]); }));
  }
  function lkMetricsWindow(span) {
    return span <= 900000 ? "15m" : span <= 3600000 ? "1h" : span <= 21600000 ? "6h" : "24h";
  }
  // One request at a time; a changed preset queues the latest window behind it.
  // 404 backs off for 5 min; other failures back off for 15 s, without logging.
  function lkMetricsLoad(scope) {
    var win = scope === "modal" ? lkMetricsWindow(lk.span) : "";
    if (lk.mBusy) { if (scope === "modal" && win !== lk.mWindow) lk.mAgain = true; return; }
    if (Date.now() < lk.mHold) return;
    lk.mBusy = true; lk.mWindow = win; lk.mAgain = false;
    var url = "/api/locks/metrics?scope=" + scope + (win ? "&window=" + win : "");
    return Promise.resolve().then(function () {
      return fetch(url, { credentials: "same-origin", cache: "no-store" });
    }).then(function (r) {
      if (!r.ok) { var e = new Error(String(r.status)); e.status = r.status; throw e; }
      return r.json();
    }).then(function (m) {
      if (!lkMetricsValid(m)) throw new Error("bad metrics");
      lk.metrics = m;
      lkMetricsApply();
      lk.mHold = 0;
    }).catch(function (e) {
      lk.metrics = null;
      // An obsolete response must not delay the newer preset queued behind it.
      var superseded = lk.mAgain && lk.open && !document.hidden && lkMetricsWindow(lk.span) !== win;
      lk.mHold = superseded ? 0 : Date.now() + (e && e.status === 404 ? 300000 : 15000);
      // Clearing telemetry must also survive a failed DOM application.
      try { lkMetricsApply(); } catch (x) {}
    }).then(function () {
      lk.mBusy = false;
      var again = lk.mAgain; lk.mAgain = false;
      if (again && lk.open && !document.hidden) return lkMetricsLoad("modal");
    });
  }
  // Polls only while the page is shown: the pill at 2 s with the modal closed,
  // the modal scope at 1.5 s with it open. Either stops the moment it is hidden.
  function lkMetricsSync() {
    var vis = !document.hidden;
    var wantP = vis && !!lkTrig && !lk.open, wantM = vis && !!lkTrig && lk.open;
    if (wantP && !lk.mP) { lk.mP = setInterval(function () { lkMetricsLoad("pill"); }, 2000); lkMetricsLoad("pill"); }
    else if (!wantP && lk.mP) { clearInterval(lk.mP); lk.mP = 0; }
    if (wantM && !lk.mM) { lk.mM = setInterval(function () { lkMetricsLoad("modal"); }, 1500); lkMetricsLoad("modal"); }
    else if (!wantM && lk.mM) { clearInterval(lk.mM); lk.mM = 0; }
  }

  function lkOnRailEvent(ev) {
    if (!lkTrig || !ev || typeof ev !== "object" || typeof ev.rev !== "number") return;
    if (ev.rev === lk.rev && (lk.open ? lk.view : lk.live)) return;
    lk.rev = ev.rev;
    lkLoad();
  }
  // The URL of the next read: the full view while the modal is open, the
  // history-free pill view while it is closed.
  function lkLoadUrl(open) { return open ? "/api/locks" : "/api/locks?history=0"; }
  // A pill read never becomes lk.view, and a failed one errors only the pill.
  // A pill read that lands with the modal open (it opened mid-flight) is
  // followed by a full read, as is any read asked for while one was in flight.
  function lkLoad() {
    if (lk.busy) { lk.again = true; return; }
    lk.busy = true;
    lk.again = false;
    var full = lk.open;
    fetch(lkLoadUrl(full), { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error(r.status === 404 ? "404" : String(r.status));
      return r.json();
    }).then(function (v) {
      if (!v || !Array.isArray(v.hosts)) throw new Error("bad view");
      ["active", "queued", "history"].forEach(function (k) { if (!Array.isArray(v[k])) v[k] = []; });
      return window.WsLockPool ? window.WsLockPool.groupLockView(v) : v;
    }).then(null, function (e) {
      return { error: (e && e.message) || "error", summary: {}, hosts: [], active: [], queued: [], history: [] };
    }).then(function (v) {
      if (full) lk.view = v; else lk.pill = v;
      lk.live = v;
      lk.busy = false;
      lkTrigSync();
      if (lk.open) lkRender();
      if (lk.again || (lk.open && !full)) lkLoad();
    });
  }

  // Actions answer 204 or {code, message}; the stream wake and a re-read
  // reflect the result.
  function lkPost(path, body) {
    return fetch(path, { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }).then(function (r) {
      if (r.status === 204 || r.ok) return { ok: true };
      return r.json().catch(function () { return {}; }).then(function (j) { return { ok: false, code: j.code || String(r.status), message: j.message || "" }; });
    }, function () { return { ok: false, code: "unreachable" }; });
  }
  function lkAction(it) {
    var b = { domain: it.attempt_id, lane: it.lane || it.slot };
    if (it.profile) b.profile = it.profile;
    return b;
  }
  function lkDone(res, okKey) {
    if (res.ok) lkBanner(okKey ? lkT(okKey) : "", "ok");
    else if (res.code === "uac_elevation_required") lkBanner(lkT("js.lk.uac"), "warn");
    else lkBanner(lkT("js.lk.fail", res.code + (res.message ? " — " + res.message : "")), "fail");
    lkLoad();
  }
  function lkFence(it) { lkPost("/api/locks/fence", lkAction(it)).then(function (r) { lkDone(r, "js.lk.fence.done"); }); }
  function lkDequeue(it) { lkPost("/api/locks/cancel", lkAction(it)).then(function (r) { lkDone(r, "js.lk.dequeue.done"); }); }
  function lkBanner(text, tone) {
    var b = lk.E && lk.E.banner;
    if (!b) return;
    b.hidden = !text;
    b.textContent = text || "";
    lkAttr(b, "data-tone", tone || "warn");
  }
  function lkAnalyzeStatus(text, tone) {
    var s = lk.E && lk.E.analyzeStatus;
    if (!s) return;
    s.hidden = !text;
    s.textContent = text || "";
    lkAttr(s, "data-tone", tone || "");
  }
  function lkAnalyzeSync() {
    var E = lk.E;
    if (!E || !E.analyzeBtn) return;
    E.analyzeBtn.disabled = !!lk.analyzeBusy;
    lkAttr(E.analyzeBtn, "aria-busy", String(!!lk.analyzeBusy));
    lkSetText(E.analyzeBtn, lkT(lk.analyzeBusy ? "js.lk.analyze.sending" : "js.lk.analyze.btn"));
  }
  function lkLoadTraceModule(modUrl) {
    if (lk.traceModPromise && lk.traceModUrl === modUrl) return lk.traceModPromise;
    lk.traceModUrl = modUrl;
    lk.traceModPromise = import(modUrl).catch(function (err) {
      if (lk.traceModUrl === modUrl) { lk.traceModPromise = null; lk.traceModUrl = ""; }
      throw err;
    });
    return lk.traceModPromise;
  }
  function lkAnalyzeSubmit() {
    var E = lk.E;
    if (!E || lk.analyzeBusy) return;
    if (typeof assetsSkewed !== "undefined" && assetsSkewed) {
      lkAnalyzeStatus(lkT("js.textfile.skew.reload"), "warn");
      return;
    }
    var rid = (document.documentElement.getAttribute("data-rid") || "").trim();
    if (!rid) {
      lkAnalyzeStatus(lkT("js.lk.analyze.nosession"), "fail");
      return;
    }
    var view = lk.view;
    if (!view || view.error) {
      lkAnalyzeStatus(lkT("js.lk.analyze.empty"), "warn");
      return;
    }
    var modUrl = (document.documentElement.getAttribute("data-lock-trace-module") || "").trim();
    if (!modUrl) {
      lkAnalyzeStatus(lkT("js.lk.analyze.modfail"), "fail");
      return;
    }
    lk.analyzeBusy = true;
    lkAnalyzeSync();
    lkAnalyzeStatus(lkT("js.lk.analyze.sending"), "info");
    lkLoadTraceModule(modUrl).then(function (mod) {
      if (!mod || typeof mod.buildLockTraceDump !== "function") {
        lkAnalyzeStatus(lkT("js.lk.analyze.modfail"), "fail");
        return;
      }
      var curView = lk.view;
      if (!curView || curView.error) {
        lkAnalyzeStatus(lkT("js.lk.analyze.empty"), "warn");
        return;
      }
      var b = lkCurView();
      var dump = mod.buildLockTraceDump({
        view: curView,
        filter: lk.filter,
        q: lk.q,
        from: b.viewStart,
        to: b.viewEnd,
        follow: b.follow,
        sel: lk.sel,
        now: b.now,
        match: function (kind, item, hostName) { return lkMatch(lk.filter, lk.q, kind, item, hostName); },
        hidden: function (hostId, slotKey) { return lkIsSlotHidden(curView, lk.folds, hostId, slotKey, lk.elasticFolds, lk.elasticKeys); }
      });
      if (!dump || !dump.rows) {
        lkAnalyzeStatus(lkT("js.lk.analyze.empty"), "warn");
        return;
      }
      var raw = E.analyzeInput ? E.analyzeInput.value : "";
      var prompt = raw.trim() || lkT("js.lk.analyze.placeholder");
      var body = {
        utcOffsetMinutes: -new Date().getTimezoneOffset(),
        text: prompt + "\n\n[Text #1]",
        chips: [],
        topics: [],
        mentions: [],
        textFiles: [{ name: dump.name || "lock-monitor-trace.md", data: lkEncodeUtf8Base64(dump.text), n: 1 }]
      };
      return fetch("/s/" + encodeURIComponent(rid) + "/message", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body)
      }).then(function (r) {
        if (!r.ok) {
          return r.text().catch(function () { return ""; }).then(function (txt) {
            return { ok: false, error: (txt || "").trim() || ("HTTP " + r.status) };
          });
        }
        return r.json().catch(function () { return null; }).then(function (res) {
          if (lkAnalyzeValidReply(res)) return { ok: true };
          return { ok: false, error: "unexpected response" };
        });
      }, function (err) {
        return { ok: false, error: (err && err.message) || "network error" };
      }).then(function (outcome) {
        if (outcome.ok) {
          if (E.analyzeInput) E.analyzeInput.value = "";
          lkAnalyzeStatus(lkT("js.lk.analyze.sent"), "ok");
        } else {
          lkAnalyzeStatus(lkT("js.lk.analyze.fail", outcome.error), "fail");
        }
      });
    }, function () {
      lkAnalyzeStatus(lkT("js.lk.analyze.modfail"), "fail");
    }).catch(function (err) {
      lkAnalyzeStatus(lkT("js.lk.analyze.fail", (err && err.message) || "error"), "fail");
    }).then(function () {
      lk.analyzeBusy = false;
      lkAnalyzeSync();
    });
  }
  // Open the holder's session page. The modal closes first: an in-page route
  // change would otherwise leave it covering the new view.
  function lkJump(it) {
    if (!lkCanJump(it)) return;
    var href = "/s/" + encodeURIComponent(it.owner);
    lkClose(false);
    if (typeof go === "function") go(href); else window.location.href = href;
  }
  function lkCopyFallback(text) {
    try {
      var ta = document.createElement("textarea");
      ta.value = text;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      document.execCommand("copy");
      document.body.removeChild(ta);
    } catch (x) { /* a sandboxed page may block copying */ }
  }
  // Copy text; a labelled button (.t child) reads "Copied" for the length of
  // its .is-done CSS animation, whose end restores the label (no JS timer).
  function lkCopy(text, btn) {
    var t = btn && btn.querySelector && btn.querySelector(".t");
    function done() {
      if (!t) return;
      if (!btn.classList.contains("is-done")) {
        var old = t.textContent;
        btn.classList.add("is-done");
        btn.addEventListener("animationend", function back(e) {
          if (e.target !== btn) return;
          btn.removeEventListener("animationend", back);
          btn.classList.remove("is-done");
          t.textContent = old;
        });
      }
      t.textContent = lkT("js.lk.d.copied");
    }
    try { navigator.clipboard.writeText(text).then(done, function () { lkCopyFallback(text); done(); }); }
    catch (x) { lkCopyFallback(text); done(); }
  }

  function lkOpen() {
    if (!lkTrig || lk.open) return;
    if (typeof rp !== "undefined" && rp.P && typeof railPopClose === "function") railPopClose(false);
    if (!lk.E) lkBuild();
    lk.open = true;
    lk.E.backdrop.hidden = false;
    lkAttr(lkTrig, "aria-expanded", "true");
    lkBanner("");
    if (!lk.analyzeBusy) lkAnalyzeStatus("");
    lkAnalyzeSync();
    lkRender();
    lkLoad();
    lkTimerSync();
    lkMetricsSync();
    try { lk.E.modal.focus({ preventScroll: true }); } catch (x) {}
  }
  function lkClose(refocus) {
    if (!lk.open) return;
    lk.open = false;
    lkQClose();
    lkTipHide();
    lkGestureEnd(true);
    if (lk.hold) { lk.hold.destroy(); lk.hold = null; }
    if (lk.det) { lk.det = false; lk.sel = ""; lk.origin = ""; lkDetailSync(); }
    lk.elasticFolds = Object.create(null);
    lk.elasticKeys = Object.create(null);
    lk.E.hosts.textContent = "";
    lk.E.backdrop.hidden = true;
    lkAttr(lkTrig, "aria-expanded", "false");
    lkTimerSync();
    lkMetricsSync();
    if (refocus) lkTrig.focus();
  }

  // The modal text timer patches at 1 s while open and shown. Geometry
  // (NOW, bars) is re-laid every 30 ticks unless a hold, a drag or a coast is in progress.
  // A paused view (lk.follow false) keeps its own lk.start through every tick
  // and re-read; only the NOW button or panning back to the live edge resumes.
  function lkTimerSync() {
    var want = lk.open && !document.hidden;
    if (want && !lk.timer) lk.timer = setInterval(lkTick, 1000);
    else if (!want && lk.timer) { clearInterval(lk.timer); lk.timer = 0; }
  }
  function lkTick() {
    if (!lk.open || document.hidden) { lkTimerSync(); return; }
    if (++lk.ticks % 30 === 0 && !lk.drag && !lk.fling && !(window.WsHoldConfirm && window.WsHoldConfirm.isHolding())) { lkRenderTimeline(); return; }
    lkPatch();
  }
  function lkPatch() {
    if (!lk.E) return;
    var now = Date.now(), m = lk.E.modal;
    m.querySelectorAll("[data-lk-wait]").forEach(function (e) {
      var t = +e.getAttribute("data-lk-wait"), s = (e.getAttribute("data-lk-pre") || "") + lkHMS(t ? lkSec(now - t) : 0);
      if (e.textContent !== s) e.textContent = s;
    });
    m.querySelectorAll("[data-lk-run]").forEach(function (e) { lkPatchRun(e, now); });
  }
  function lkPatchRun(e, now) {
    var el = lkSec(now - +e.getAttribute("data-lk-run")), cap = +e.getAttribute("data-lk-cap") || 0, kind = e.getAttribute("data-lk-kind"), s;
    if (kind === "prog") {
      var r = cap ? Math.min(1, el / cap) : 0, w = Math.round(r * 100) + "%", c = "lk-run-prog-fill" + (r >= 0.85 ? " crit" : r >= 0.65 ? " near" : "");
      if (e.style.width !== w) e.style.width = w;
      if (e.className !== c) e.className = c;
      return;
    }
    if (kind === "meter") {
      var mw = (cap ? Math.round(Math.min(1, el / cap) * 100) : 0) + "%";
      if (e.style.width !== mw) e.style.width = mw;
      return;
    }
    if (kind === "el") s = lkMMSS(el);
    else if (kind === "left") s = lkT("js.lk.d.left", lkMMSS(Math.max(0, cap - el)));
    else s = lkMMSS(el) + (cap ? " / " + lkMMSS(cap) : "");
    if (e.textContent !== s) e.textContent = s;
  }

  if (lkTrig) {
    lkTeleInit();
    lkTrigSync();
    lkLoad();
    lkMetricsSync();
    document.addEventListener("visibilitychange", lkMetricsSync);
    lkTrig.addEventListener("click", function (e) {
      e.preventDefault();
      if (lk.open) lkClose(false); else lkOpen();
    });
    document.addEventListener("visibilitychange", lkTimerSync);
  }

  // Match physical backtick across keyboard layouts; text and terminals own it.
  function lkKey(e) {
    if (e.code !== "Backquote" || e.ctrlKey || e.altKey || e.metaKey || e.shiftKey ||
        e.defaultPrevented || e.repeat || e.isComposing || e.keyCode === 229) return false;
    var el = e.target instanceof Element ? e.target : document.activeElement;
    return !(el && (el.isContentEditable || (el.closest && el.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), .xterm, .tm-host'))));
  }
  function lkToggle() {
    if (framed) { shPost("key", { key: "locks" }); return true; }
    if (!lkTrig) return false;
    // These shell modals own shortcuts and share the modal stacking layer.
    if (document.querySelector('#sh-modal:not([hidden]), .cq-back:not([hidden]), dialog[open]')) return false;
    if (lk.open) lkClose(true); else lkOpen();
    return true;
  }
  window.addEventListener("keydown", function (e) {
    if (lkKey(e) && lkToggle()) { e.preventDefault(); e.stopImmediatePropagation(); }
  }, true);
