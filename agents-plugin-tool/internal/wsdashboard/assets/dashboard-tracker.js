  // --- tracker: the store drawers over the daemon's /tracker routes ---------
  // The tracker renderer (tracker.js, window.WsTracker) draws one drawer
  // handle per tracker store, the #/<store> page, the item window, and the
  // quick switcher; this section is its data adapter, on both pages (the
  // adapter contract is tracker.js's header comment). The first store-list
  // read decides whether there is a tracker at all: 404 (the daemon serves
  // none) mounts nothing, 503 (its host is unavailable) mounts with no
  // stores and keeps the reason for hostError, 200 mounts and then reads
  // every store's view. The adapter's reads are synchronous over the cache
  // below; the stream's "tracker" event reloads it, one reload in flight
  // and at most one queued, each read revalidating the answer held (ETag,
  // see tkAnswers). Seen marks are only ever added, so a read unites
  // the daemon's marks with the local copy, which may hold marks still being
  // posted. A store hidden on this machine is left out of tkOrder (the
  // handles) and its view is not read; tkHidden lists it for the "+ store"
  // dialog, and tkInfo holds every listed store's registry entry.
  var tkApi = null, tkOrder = [], tkHidden = [], tkInfo = {}, tkViews = {}, tkErrs = {}, tkSeen = {}, tkHostErr = null, tkSubs = [];
  var tkSupport = false, tkBusy = false, tkQueued = false, tkNext = [], tkLastRev = null, tkNudgedRev = null;
  function tkUrl(id, op) { return "/tracker/stores/" + encodeURIComponent(id) + "/" + op; }
  // tkFetch calls a tracker route, a POST when body is given; done(status,
  // answer, etag, text) gets the HTTP status (0: the daemon was not
  // reached), the parsed JSON answer ({} when there is none), the answer's
  // ETag ("" when none), and its raw text.
  // signal, when given, aborts the request (done then gets status 0).
  // tag, when given, is the ETag of the answer the page holds: a GET sends
  // it as If-None-Match, and the daemon answers 304 while it still stands.
  function tkFetch(path, body, done, keepalive, signal, tag) {
    var o = { method: body === undefined ? "GET" : "POST", credentials: "same-origin", cache: "no-store" };
    if (body !== undefined) { o.headers = { "Content-Type": "application/json" }; o.body = JSON.stringify(body); }
    else if (tag) o.headers = { "If-None-Match": tag };
    if (keepalive) o.keepalive = true;
    if (signal) o.signal = signal;
    fetch(path, o).then(function (r) {
      return r.text().then(function (s) {
        var v = null;
        try { v = s ? JSON.parse(s) : null; } catch (e) { v = null; }
        done(r.status, v && typeof v === "object" ? v : {}, r.headers.get("ETag") || "", s);
      }, function () { done(0, {}); }); // a connection lost mid-body answers as an unreachable daemon
    }, function () { done(0, {}); });
  }
  function tkErrText(status, v) { return v.error ? String(v.error) : status ? "HTTP " + status : wsT("js.post.unreachable"); }
  function tkMarks(s) { return s || { badge: {}, read: {} }; }
  function tkAddMarks(id, badge, read) {
    var s = tkSeen[id] || (tkSeen[id] = { badge: {}, read: {} });
    (badge || []).forEach(function (k) { s.badge[k] = true; });
    (read || []).forEach(function (k) { s.read[k] = true; });
  }
  // tkNotify tells the renderer that the cache changed; more marks a change
  // more of which lands shortly (see tkReadAll), which the renderer may hold
  // back briefly to draw together with the rest.
  function tkNotify(more) { tkSubs.forEach(function (fn) { fn(!!more); }); }
  // The page revalidates what it holds: tkAnswers keeps each store's last
  // view answer ({tag, text}: its ETag and raw text) and tkList the store
  // list's ({tag, v}: its ETag and parsed answer), so a reload of an
  // unchanged store is a 304 with no body. tkDirty records that a reload
  // changed the cache (tkReload tells the renderer only then).
  var tkAnswers = {}, tkList = null, tkDirty = false;
  var tkJobs = [], tkJobEpoch = 0;
  // tkHeld: the stores whose views the first show still has to read (shStage).
  var tkHeld = null;
  // tkLent is another session frame's answer for store id, so a frame the
  // shell just opened revalidates it rather than reading the whole view
  // again; null when there is none (or no shell).
  function tkLent(id) {
    try {
      if (window.parent === window) return null;
      var fr = window.parent.frames;
      for (var i = 0; i < fr.length; i++) {
        try {
          var f = fr[i] !== window && fr[i].wsTrackerAnswer, a = typeof f === "function" ? f(id) : null;
          if (a && typeof a.tag === "string" && a.tag && typeof a.text === "string") return { tag: a.tag, text: a.text };
        } catch (e) { /* another origin's frame */ }
      }
    } catch (e) { /* no window */ }
    return null;
  }
  // tkLoadView reads store id's view and seen marks into the cache; done
  // gets whether the cache changed (a 304 for the view held changes nothing).
  // noLend reads without a sibling frame's answer.
  function tkLoadLegacyView(id, done, noLend) {
    var read = tkReads[id] = ++tkReadSeq;
    var own = tkViews[id] && tkAnswers[id] ? tkAnswers[id] : null, held = own || (noLend ? null : tkLent(id));
    function take(v, answer) {
      tkViews[id] = v.view;
      tkErrs[id] = null;
      tkAddMarks(id, v.seen && v.seen.badge, v.seen && v.seen.read);
      if (answer) tkAnswers[id] = answer; else delete tkAnswers[id];
      // Only the installed full view can retire the projection's detail gate.
      // Waiters added while /view was in flight must also see that full view.
      var p = tkProjections[id];
      delete tkProjections[id];
      if (p) Object.keys(p.waiters).forEach(function (iid) { p.waiters[iid].forEach(function (fn) { fn(); }); });
    }
    tkFetch(tkUrl(id, "view"), undefined, function (status, v, tag, text) {
      if (tkReads[id] !== read) { done(false); return; }
      if (status === 304 && own) { done(false); return; }
      if (status === 304 && held) {
        var lent = null;
        try { lent = JSON.parse(held.text); } catch (e) { lent = null; }
        if (lent && lent.view) { take(lent, held); done(true); return; }
        tkLoadLegacyView(id, done, true); // an unreadable lent answer: read the view itself
        return;
      }
      if (status === 200 && v.view) take(v, tag ? { tag: tag, text: text } : null);
      else {
        tkErrs[id] = tkErrText(status, v);
        if (tkProjections[id]) tkProjections[id].detailError = tkErrs[id];
        else tkViews[id] = null;
        delete tkAnswers[id];
      }
      done(true);
    }, false, null, held ? held.tag : "");
  }
  // Projection models live only in memory. Rows own their flattened records;
  // replacing one never copies/reparses the rest of the store. A detail can be
  // ahead of OR behind its row, so equality (not arrival order) is the gate.
  var tkProjections = {}, tkLegacy = {}, tkReads = {}, tkReadSeq = 0;
  function tkProjection(id) {
    return { cursor: '', rows: {}, bundles: {}, held: {}, busy: {}, tried: {}, waiters: {},
      view: { projection: true, items: {}, assignments: {}, requests: {}, rules: {},
        comments: {}, events: [], notices: [], itemTime: {}, itemFlags: {}, html: { items: {}, comments: {} }, feed: [] } };
  }
  function tkDetailReady(id, iid) {
    var p = tkProjections[id], row = p && p.rows[iid], b = p && p.bundles[iid];
    return !p || !!(row && b && row.detailVersion === b.detailVersion);
  }
  function tkDetailOverlay(p, iid) {
    var row = p.rows[iid], b = p.bundles[iid];
    if (!row) return;
    var it = Object.assign({}, row.data.item);
    if (b && b.detailVersion === row.detailVersion) {
      it.body = b.data.body; it.bodyRev = b.data.bodyRev || []; it.attachments = b.data.attachments || [];
    }
    p.view.items[iid] = it;
  }
  function tkDetailIndexes(p) {
    var v = p.view;
    v.comments = {}; v.events = []; v.html = { items: {}, comments: {} };
    var events = {};
    Object.keys(p.bundles).forEach(function (iid) {
      var b = p.bundles[iid], row = p.rows[iid];
      if (!row || row.detailVersion !== b.detailVersion) return;
      var d = b.data;
      Object.assign(v.comments, d.comments || {});
      (d.events || []).forEach(function (e) { if (!events[e.id]) { events[e.id] = true; v.events.push(e); } });
      Object.assign(v.html.items, d.html && d.html.items || {});
      Object.assign(v.html.comments, d.html && d.html.comments || {});
    });
    v.notices = [];
    Object.keys(p.rows).forEach(function (iid) { v.notices.push.apply(v.notices, p.rows[iid].data.notices || []); });
  }
  function tkDetailWaiters(id, p) {
    Object.keys(p.waiters).forEach(function (iid) {
      if (!tkDetailReady(id, iid)) return;
      var fns = p.waiters[iid]; delete p.waiters[iid];
      fns.forEach(function (fn) { fn(); });
    });
  }
  function tkTakeProjection(id, answer) {
    var p = tkProjections[id];
    if (!p || answer.reset) {
      var old = p;
      p = tkProjections[id] = tkProjection(id);
      // Waiters belong to the user's open editor, not the daemon epoch.
      if (old) { p.waiters = old.waiters; p.held = old.held; }
    }
    var v = p.view;
    function drop(iid) {
      var old = p.rows[iid];
      if (old) ['assignments', 'requests', 'rules'].forEach(function (k) {
        Object.keys(old.data[k] || {}).forEach(function (key) { delete v[k][key]; });
      });
      delete p.rows[iid]; delete p.bundles[iid]; delete p.held[iid]; delete p.tried[iid];
      delete v.items[iid]; delete v.itemTime[iid]; delete v.itemFlags[iid];
    }
    (answer.removed || []).forEach(drop);
    Object.keys(answer.items || {}).forEach(function (iid) {
      var row = answer.items[iid], b = p.bundles[iid], held = p.held[iid];
      drop(iid); p.rows[iid] = row;
      ['assignments', 'requests', 'rules'].forEach(function (k) { Object.assign(v[k], row.data[k] || {}); });
      v.itemTime[iid] = row.data.time; v.itemFlags[iid] = row.data.flagged || 0;
      if (held && held.detailVersion === row.detailVersion) p.bundles[iid] = held;
      else if (b && b.detailVersion === row.detailVersion) p.bundles[iid] = b;
      tkDetailOverlay(p, iid);
      tkAddMarks(id, row.seen && row.seen.badge, row.seen && row.seen.read);
    });
    Object.keys(answer.globals || {}).forEach(function (k) {
      if (answer.globals[k] === null) delete v[k]; else v[k] = answer.globals[k];
    });
    if (Object.prototype.hasOwnProperty.call(answer, 'feed')) v.feed = answer.feed || [];
    p.cursor = answer.cursor; v.projectionCursor = answer.cursor;
    delete p.history; delete v.historyEvents;
    tkDetailIndexes(p);
    tkViews[id] = v; tkErrs[id] = null; delete tkAnswers[id];
    tkDetailWaiters(id, p);
  }
  function tkUseLegacy(id, done) {
    tkLegacy[id] = true; delete tkAnswers[id];
    tkLoadLegacyView(id, function (changed) {
      tkNotify(); if (done) done(changed);
    });
  }
  function tkLoadView(id, done) {
    if (tkLegacy[id]) { tkLoadLegacyView(id, done); return; }
    var p = tkProjections[id], cursor = p && p.cursor, read = tkReads[id] = ++tkReadSeq;
    tkFetch(tkUrl(id, cursor ? 'delta?since=' + encodeURIComponent(cursor) : 'summary'), undefined, function (status, v) {
      if (tkReads[id] !== read) { done(false); return; }
      if (tkLegacy[id] || (p ? tkProjections[id] !== p || p.cursor !== cursor : !!tkProjections[id])) {
        // Another check/dispatch/read already advanced this keyed model. An
        // older request may finish last; never regress its opaque cursor.
        done(false); tkReload(); return;
      }
      if (status === 404 || status === 405 || status === 501) { tkUseLegacy(id, done); return; }
      if (status === 304 && p) { done(false); return; }
      if (status === 200 && v.cursor && v.items && v.globals) {
        tkTakeProjection(id, v); done(true); return;
      }
      // Keep a good model on transient failure, just as a busy store keeps
      // its last published server snapshot. A first failure shows an error.
      tkErrs[id] = tkErrText(status, v);
      done(!tkViews[id]);
    });
  }
  // Visible/expanded ids arrive together on the next tick, at most 100 per
  // request. One request per row version; an unmatched future bundle waits
  // for the delta (a nudge also covers a detail overtaking the stream).
  var tkDetailQueue = {}, tkDetailTimer = 0;
  function tkNeedDetails(id, ids, done) {
    var p = tkProjections[id];
    if (!p) { if (done) done(); return true; }
    var ready = true, called = false;
    function settled() {
      if (!called && (ids || []).every(function (iid) { return tkDetailReady(id, iid); })) { called = true; done(); }
    }
    (ids || []).forEach(function (iid) {
      if (!p.rows[iid] || tkDetailReady(id, iid)) return;
      ready = false;
      if (done) (p.waiters[iid] || (p.waiters[iid] = [])).push(settled);
      if (!tkLegacy[id] && !p.busy[iid] && p.tried[iid] !== p.rows[iid].detailVersion) {
        (tkDetailQueue[id] || (tkDetailQueue[id] = {}))[iid] = true;
      }
    });
    if (ready && done) settled();
    if (!tkDetailTimer && Object.keys(tkDetailQueue).length) tkDetailTimer = setTimeout(tkFlushDetails, 0);
    return ready;
  }
  // Suspend only unsent row requests. An item window and explicit
  // callers awaiting a bundle own their requests independently.
  function tkReleaseDetails(id, item) {
    var queue = tkDetailQueue[id], p = tkProjections[id];
    if (!queue) return;
    Object.keys(queue).forEach(function (iid) {
      if (iid !== item && !(p && p.waiters[iid] && p.waiters[iid].length)) delete queue[iid];
    });
    if (!Object.keys(queue).length) delete tkDetailQueue[id];
    if (!Object.keys(tkDetailQueue).length) { clearTimeout(tkDetailTimer); tkDetailTimer = 0; }
  }
  function tkFlushDetails() {
    tkDetailTimer = 0;
    var queue = tkDetailQueue; tkDetailQueue = {};
    Object.keys(queue).forEach(function (id) {
      var p = tkProjections[id]; if (!p || tkLegacy[id]) return;
      var ids = Object.keys(queue[id]).filter(function (iid) { return p.rows[iid] && !p.busy[iid] && !tkDetailReady(id, iid); });
      while (ids.length) {
        (function (batch) {
          batch.forEach(function (iid) { p.busy[iid] = true; p.tried[iid] = p.rows[iid].detailVersion; });
          tkFetch(tkUrl(id, 'detail?' + batch.map(function (iid) { return 'id=' + encodeURIComponent(iid); }).join('&')), undefined, function (status, answer) {
            if (tkProjections[id] !== p || tkLegacy[id]) return; // retired or downgrading while in flight
            batch.forEach(function (iid) { delete p.busy[iid]; });
            if (status === 404 || status === 405 || status === 501) { tkUseLegacy(id); return; }
            var mismatch = false;
            if (status === 200) {
              p.detailError = '';
              Object.keys(answer.items || {}).forEach(function (iid) {
                var b = answer.items[iid], row = p.rows[iid]; if (!row || !b.data) return;
                if (b.detailVersion === row.detailVersion) { p.bundles[iid] = b; tkDetailOverlay(p, iid); }
                else { p.held[iid] = b; mismatch = true; }
              });
              if ((answer.missing || []).length) mismatch = true;
              tkDetailIndexes(p); tkDetailWaiters(id, p);
            } else p.detailError = tkErrText(status, answer);
            tkNotify();
            if (mismatch) tkReload();
          });
        })(ids.splice(0, 100));
      }
    });
  }
  // Activity and sync inspect global ledger events, which the per-item detail
  // contract deliberately omits. Keep the legacy read only for those explicit
  // history surfaces; its events NEVER satisfy an item's detail-version gate.
  function tkHistory(id) {
    var p = tkProjections[id];
    if (!p || p.history === p.cursor) return true;
    if (p.historyBusy || p.historyAttempt === p.cursor) return false;
    p.historyBusy = true; var cursor = p.cursor; p.historyAttempt = cursor; p.historyError = '';
    tkFetch(tkUrl(id, 'view'), undefined, function (status, answer) {
      if (tkProjections[id] !== p) return;
      p.historyBusy = false;
      if (cursor !== p.cursor) { tkNotify(); return; }
      if (status === 200 && answer.view) { p.view.historyEvents = answer.view.events || []; p.history = cursor; }
      else p.historyError = tkErrText(status, answer);
      tkNotify();
    });
    return false;
  }
  // tkReadAll reads the store list, calls listed(status), and with a list
  // reads every store's view in parallel before done(). The renderer, once
  // mounted, is told as each view but the last lands (as a change with more
  // to come), so a slow store holds back only its own rows (it keeps its
  // previous view, or the loading state, meanwhile); the last view is left to
  // done's caller to announce.
  // A 304 for the list held reads as that list's 200.
  function tkReadAll(listed, done) {
    var held = tkList, jobEpoch = tkJobEpoch;
    function sig(v) { return JSON.stringify([v.stores, !!v.support, v.jobs || []]); }
    tkFetch("/tracker/stores", undefined, function (status, v, tag) {
      if (status === 304 && held) { status = 200; v = held.v; }
      else {
        // The list's ETag moves with every revision (the answer carries
        // it); only another list, or none, changes what the renderer shows.
        if (status !== 200 || !held || sig(v) !== sig(held.v)) tkDirty = true;
        tkList = status === 200 && tag ? { tag: tag, v: v } : null;
      }
      if (status === 503) { tkHostErr = tkErrText(status, v); tkOrder = []; tkHidden = []; tkInfo = {}; }
      if (status === 200) {
        tkHostErr = null;
        tkSupport = !!v.support;
        if (typeof v.rev === "number") tkLastRev = v.rev;
        tkOrder = []; tkHidden = []; tkInfo = {};
        // An older in-flight snapshot must not erase an accepted local job.
        if (jobEpoch === tkJobEpoch) {
          var jobs = Array.isArray(v.jobs) ? v.jobs : [];
          var jobsChanged = JSON.stringify(jobs) !== JSON.stringify(tkJobs);
          tkJobs = jobs;
          if (jobsChanged && tkApi) tkNotify();
        } else tkQueued = true;
        (Array.isArray(v.stores) ? v.stores : []).forEach(function (s) {
          var id = String(s.id);
          tkInfo[id] = { id: id, label: String(s.label || ""), remote: String(s.remote || ""), hidden: !!s.hidden };
          (s.hidden ? tkHidden : tkOrder).push(id);
        });
        var keep = {};
        tkOrder.forEach(function (id) { keep[id] = true; });
        [tkViews, tkErrs, tkSeen, tkAnswers, tkProjections, tkLegacy, tkReads].forEach(function (m) { Object.keys(m).forEach(function (id) { if (!keep[id]) delete m[id]; }); });
      }
      // The list is what the header's search button and the drawer's tabs
      // mount from; the views behind them (the heavy reads) wait for the
      // page's first show when a hidden frame loaded it (shStage). A store
      // the page's route enters meanwhile (check) reads its own view; the
      // held pass leaves it and waits for it, so one summary is in flight and
      // the entry's seen-marking lands on the data it asked for.
      var ids = status === 200 ? tkOrder.slice() : [], left = ids.length, open = {};
      ids.forEach(function (id) { open[id] = true; });
      tkHeld = shHolding() ? open : null;
      listed(status);
      if (!left) { tkHeld = null; done(); return; }
      shStage(function () {
        tkHeld = null;
        ids.forEach(function (id) {
          var claim = open[id];
          if (claim !== true) {
            // The entry's read may still be out: the reload stays busy until
            // it lands, so no second read of the store (a nudge from the
            // check's own revision bump included) supersedes it.
            if (claim.n) claim.waiters.push(function () { if (--left === 0) done(); });
            else if (--left === 0) done();
            return;
          }
          tkLoadView(id, function (changed) {
            if (changed) tkDirty = true;
            if (--left === 0) done();
            else if (tkApi && changed) tkNotify(true);
          });
        });
      });
    }, false, null, held ? held.tag : "");
  }
  // tkReload re-reads everything, then tells the renderer and runs then;
  // a call while a reload runs queues one more, which runs the thens given
  // meanwhile. Until a first list read mounts the renderer, a reload is
  // that first read.
  function tkReload(then) {
    if (then) tkNext.push(then);
    if (tkBusy) { tkQueued = true; return; }
    tkBusy = true;
    tkQueued = false;
    var thens = tkNext, first = !tkApi;
    tkNext = [];
    tkDirty = false;
    tkReadAll(function (status) {
      if (!tkApi) tkMount(); // the palette still works when no tracker route is available
    }, function () {
      tkBusy = false;
      if (tkNudgedRev !== null) {
        if (tkNudgedRev !== tkLastRev) tkQueued = true;
        tkNudgedRev = null;
      }
      // A reload that read nothing new (every answer a 304) redraws nothing.
      if (tkApi && (tkDirty || first)) tkNotify();
      thens.forEach(function (fn) { fn(); });
      if (tkQueued) tkReload();
    });
  }
  // tkRegistryWrite posts one of a store's registry writes (label, hidden,
  // unregister) and answers done after the reload that shows it; a refusal
  // passes on its message and kind.
  function tkRegistryWrite(id, op, body, done) {
    tkFetch(tkUrl(id, op), body, function (status, v) {
      if (status === 200 || status === 204) tkReload(function () { done({ ok: true }); });
      else done({ ok: false, error: tkErrText(status, v), kind: String(v.kind || "") });
    });
  }
  var tkAdapter = {
    stores: function () { return tkOrder.slice(); },
    // Registration jobs are transient handles, never store ids or projections.
    jobs: function () { return tkJobs.slice(); },
    jobAction: function (id, action, done) {
      tkFetch("/tracker/register/jobs/" + encodeURIComponent(id) + "/" + action, {}, function (status, v) {
        if (status === 204 && action === "dismiss") {
          tkJobs = tkJobs.filter(function (j) { return j.job_id !== id; });
        } else if ((status === 200 || status === 202) && v.job_id) {
          tkJobs = tkJobs.filter(function (j) { return j.job_id !== id && j.job_id !== v.job_id; });
          tkJobs.push(v);
        } else {
          done({ ok: false, error: tkErrText(status, v) });
          tkReload(); return;
        }
        tkJobEpoch++;
        tkList = null; // a local job write invalidates the conditional snapshot
        done({ ok: true });
        tkNotify();
        tkReload();
      });
    },
    view: function (id) { return tkViews[id] || null; },
    detail: tkNeedDetails,
    releaseDetails: tkReleaseDetails,
    detailReady: tkDetailReady,
    detailError: function (id) { var p = tkProjections[id]; return p && p.detailError || ''; },
    retryDetail: function (id, iid) {
      if (tkLegacy[id]) { tkUseLegacy(id); return; }
      var p = tkProjections[id]; if (p) delete p.tried[iid]; tkNeedDetails(id, [iid]);
    },
    history: tkHistory,
    retryHistory: function (id) { var p = tkProjections[id]; if (p) delete p.historyAttempt; tkHistory(id); },
    historyError: function (id) { var p = tkProjections[id]; return p && p.historyError || ''; },
    error: function (id) { return tkViews[id] ? null : tkErrs[id] || null; },
    hostError: function () { return tkHostErr; },
    hidden: function () { return tkHidden.slice(); },
    info: function (id) { return tkInfo[id] || null; },
    relabel: function (id, label, done) { tkRegistryWrite(id, "label", { label: label }, done); },
    setHidden: function (id, hidden, done) { tkRegistryWrite(id, "hidden", { hidden: !!hidden }, done); },
    unregister: function (id, confirm, done) { tkRegistryWrite(id, "unregister", { confirm: confirm || "" }, done); },
    seen: function (id) { return tkMarks(tkSeen[id]); },
    markSeen: function (id, add) {
      var badge = (add && add.badge) || [], read = (add && add.read) || [];
      tkAddMarks(id, badge, read);
      if (badge.length || read.length) tkFetch(tkUrl(id, "seen"), { badge: badge, read: read }, function () {});
    },
    // A written batch's results come from the store's view read again: each
    // event's alias and its applied or flagged status as the store derived it.
    dispatch: function (id, events, done) {
      tkFetch(tkUrl(id, "dispatch"), { events: events }, function (status, v) {
        if (status === 409) { done({ ok: false, error: tkErrText(status, v), refusal: v.refusal || null }); return; }
        if (status !== 200) { done({ ok: false, error: tkErrText(status, v), refusal: null }); return; }
        var ids = Array.isArray(v.ids) ? v.ids : [];
        tkLoadView(id, function () {
          function finish() {
            var byId = {};
            ((tkViews[id] && tkViews[id].events) || []).forEach(function (e) { byId[e.id] = e; });
            // Global/role writes have no item bundle; read their verdicts from
            // the explicit history view, never invent an applied verdict.
            if (ids.some(function (eid) { return !byId[eid]; })) {
              tkFetch(tkUrl(id, 'view'), undefined, function (code, full) {
                if (code === 200 && full.view) (full.view.events || []).forEach(function (e) { byId[e.id] = e; });
                report(byId);
              });
            } else report(byId);
          }
          function report(byId) {
            done({ ok: true, results: ids.map(function (eid, i) {
              var e = byId[eid];
              return e ? { id: e.id, alias: e.alias, type: e.type, status: e.status, reason: e.reason || '' } :
                { id: eid, alias: String(eid).replace('#', '-'), type: events[i] ? events[i].type : '', status: 'unknown', reason: 'Verdict unavailable' };
            }) });
          }
          var p = tkProjections[id], wanted = [];
          if (p) Object.keys(p.rows).some(function (iid) {
            if ((p.rows[iid].data.item.thread || []).some(function (eid) { return ids.indexOf(eid) >= 0; })) wanted.push(iid);
            return wanted.length === 100;
          });
          if (!wanted.length) finish();
          else tkFetch(tkUrl(id, 'detail?' + wanted.map(function (iid) { return 'id=' + encodeURIComponent(iid); }).join('&')), undefined, function (code, answer) {
            var byId = {};
            if (code === 200) Object.keys(answer.items || {}).forEach(function (iid) {
              (answer.items[iid].data.events || []).forEach(function (e) { byId[e.id] = e; });
            });
            // Verdict reporting is not rendering: read returned event ids even
            // when the bundle overtook the summary. Never install it as detail.
            if (ids.every(function (eid) { return !!byId[eid]; })) report(byId);
            else finish();
          });
        });
      });
    },
    check: function (id, done) {
      var claim = null;
      if (tkHeld && tkHeld[id]) {
        claim = tkHeld[id] === true ? (tkHeld[id] = { n: 0, waiters: [] }) : tkHeld[id];
        claim.n++;
      }
      tkFetch(tkUrl(id, "check"), {}, function () {
        tkLoadView(id, function () {
          // The claim's bookkeeping runs whatever the renderer's callbacks do:
          // the held reload waits on it.
          try { tkNotify(); if (done) done(); }
          finally { if (claim && --claim.n === 0) claim.waiters.splice(0).forEach(function (fn) { fn(); }); }
        });
      });
    },
    // The route's pushed is a yes/no; the renderer counts commits, so a push
    // counts what the view listed as unpushed (the open batch as one).
    // keepalive: a collapse can be the last thing the page does.
    sync: function (id, done) {
      var vw = tkViews[id], n = vw && vw.sync && Array.isArray(vw.sync.unpushed) ? vw.sync.unpushed.length : 0;
      tkFetch(tkUrl(id, "sync"), {}, function (status, v) {
        if (status !== 200) { done({ error: tkErrText(status, v) }); return; }
        var rep = {};
        Object.keys(v).forEach(function (k) { rep[k] = v[k]; });
        rep.pushed = v.pushed ? n : 0;
        done(rep);
      }, true);
    },
    profiles: function (done) {
      tkFetch("/tracker/profiles", undefined, function (status, v) {
        if (status === 200 && Array.isArray(v.profiles)) done({ last: typeof v.last === "number" ? v.last : -1, profiles: v.profiles });
        else done({ last: -1, profiles: [] });
      });
    },
    saveProfile: function (p) { tkFetch("/tracker/profiles", p, function () {}); },
    // An editor's preview: the daemon renders the text as the view renders a saved one,
    // with the editor's pending attachments as the text's own.
    render: function (id, req, done) {
      var body = { text: req.text, attachments: req.attachments || [] };
      if (req.wiki) body.wiki = req.wiki;
      tkFetch(tkUrl(id, "render"), body, function (status, v) {
        if (status === 200 && typeof v.html === "string") done({ ok: true, html: v.html });
        else done({ ok: false, error: tkErrText(status, v) });
      });
    },
    // The Items search box: the daemon parses the query by the tracker's search grammar
    // (tracker_routes.go: the search route); a malformed query answers 400 with its message.
    // The search palette asks for excerpts (o.excerpts) and aborts through o.signal.
    search: function (id, q, done, o) {
      o = o || {};
      tkFetch(tkUrl(id, "search?q=" + encodeURIComponent(q) + (o.excerpts ? "&excerpts=1" : "")), undefined, function (status, v) {
        if (status === 200 && Array.isArray(v.ids)) done({ ok: true, ids: v.ids, hits: Array.isArray(v.hits) ? v.hits : [] });
        else done({ ok: false, error: tkErrText(status, v), status: status });
      }, false, o.signal);
    },
    // The store's wiki branches (tracker_routes.go: the wiki routes). A save that
    // cannot merge answers 409 with both texts, passed on as res.conflict.
    wiki: {
      list: function (id, done) {
        tkFetch(tkUrl(id, "wiki"), undefined, function (status, v) {
          if (status === 200 && Array.isArray(v.wikis)) done({ ok: true, wikis: v.wikis });
          else done({ ok: false, error: tkErrText(status, v), status: status });
        });
      },
      pages: function (id, wiki, done) {
        tkFetch(tkUrl(id, "wiki/" + encodeURIComponent(wiki) + "/pages"), undefined, function (status, v) {
          if (status === 200 && Array.isArray(v.pages)) done({ ok: true, pages: v.pages, commit: String(v.commit || "") });
          else done({ ok: false, error: tkErrText(status, v), status: status });
        });
      },
      read: function (id, wiki, path, done) {
        tkFetch(tkUrl(id, "wiki/" + encodeURIComponent(wiki) + "/page?path=" + encodeURIComponent(path)), undefined, function (status, v) {
          if (status === 200 && typeof v.content === "string") done({ ok: true, path: String(v.path || path), kind: v.kind === "html" ? "html" : "markdown",
            content: v.content, commit: String(v.commit || ""), html: String(v.html || "") });
          else done({ ok: false, error: tkErrText(status, v), status: status });
        });
      },
      save: function (id, wiki, req, done) {
        tkFetch(tkUrl(id, "wiki/" + encodeURIComponent(wiki) + "/save"), req, function (status, v) {
          if (status === 200 && typeof v.commit === "string") done({ ok: true, commit: v.commit, merged: !!v.merged, created: !!v.created, warnings: v.warnings || [] });
          else done({ ok: false, error: tkErrText(status, v), status: status, conflict: status === 409 && v.conflict && typeof v.conflict === "object" ? v.conflict : null });
        });
      }
    },
    // An image pasted or dropped into an editor: the raw bytes, which the daemon
    // stages until a write names them; a paste sends no name (the daemon's default).
    upload: function (id, file, name, done) {
      var o = { method: "POST", credentials: "same-origin", cache: "no-store", body: file };
      fetch(tkUrl(id, "attachments") + (name ? "?name=" + encodeURIComponent(name) : ""), o).then(function (r) {
        return r.text().then(function (s) {
          var v = null;
          try { v = s ? JSON.parse(s) : null; } catch (e) { v = null; }
          v = v && typeof v === "object" ? v : {};
          if (r.status === 200 && typeof v.oid === "string") done({ ok: true, attachment: { oid: v.oid, name: v.name, size: v.size, mime: v.mime } });
          else done({ ok: false, error: tkErrText(r.status, v) });
        });
      }, function () { done({ ok: false, error: tkErrText(0, {}) }); });
    },
    // Accept locally before any all-store reload: the modal closes on admission.
    register: function (req, done) {
      tkFetch("/tracker/register", req, function (status, v) {
        if (status === 202 && v.job_id) {
          tkJobs = tkJobs.filter(function (j) { return j.job_id !== v.job_id; });
          tkJobs.push(v); tkJobEpoch++;
          tkList = null;
          done({ ok: true, job: v });
          tkNotify();
          tkReload();
        }
        else done({ ok: false, error: tkErrText(status, v) });
      });
    },
    onChange: function (fn) { tkSubs.push(fn); },
    caps: { origin: false, attach: false, addMember: false }
  };
  // The drawer hangs from the header and its handle row sits left of the
  // session drawer's handle; the store page takes the page's place. On a
  // session page it goes into the body beside the rail, where it takes the
  // hidden grid's column; appended to the wrap instead, it would stack below
  // the rail's column on a wide screen. Store drawers use the host's maximum
  // height, including its composer clearance, without storing a height.
