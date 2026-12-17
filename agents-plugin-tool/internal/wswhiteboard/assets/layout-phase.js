// Shared classic fragment: also concatenated inside the dashboard IIFE.
var wsLayoutInstance = (function (win) {
  if (win.wsLayoutScheduler && win.wsLayoutScheduler.version === 1) return win.wsLayoutScheduler;
  var reads = [], writes = [], postReads = [], trailingWrites = [], owners = new Map(), pending = new Set(), frame = 0, holds = 0, flushing = false, trailingStage = false, phase = "";
  // 512 read jobs / 8ms reserves half a 60Hz frame for apply and paint; eight rounds
  // still bound recursive readers even with a coarse or mocked clock.
  var READ_JOB_CAP = 512, READ_BUDGET_MS = 8, ROUND_CAP = 8;
  var now = win.performance ? function () { return win.performance.now(); } : function () { return Date.now(); };
  var mode = win.wsLayoutPhaseAssert;
  var asserting = mode === "record" || mode === "throw";
  var observer = asserting && win.MutationObserver && win.document ? new win.MutationObserver(function () {}) : null;
  if (observer) observer.observe(win.document, { subtree: true, childList: true, attributes: true, characterData: true });
  var current = null, violations = [];
  function report(error) { setTimeout(function () { throw error; }, 0); }
  function violation(kind, detail) {
    var who = current && current.job;
    var entry = { phase: phase, kind: kind, detail: (who ? who.owner + "/" + who.key + ": " : "anonymous: ") + detail };
    violations.push(entry);
    if (win.console) win.console.error("Layout phase violation", entry);
    if (mode === "throw") report(new Error("Layout phase violation: " + entry.detail));
  }
  // No observer or prototype patches at all when assertions are off.
  if (asserting) {
    function patch(proto, name) {
      if (!proto) return;
      var desc = Object.getOwnPropertyDescriptor(proto, name);
      if (!desc || !desc.configurable) return;
      if (typeof desc.value === "function") {
        var original = desc.value;
        desc.value = function () {
          if (phase === "write") violation("geometry", name);
          return original.apply(this, arguments);
        };
      } else if (desc.get) {
        var get = desc.get;
        desc.get = function () {
          if (phase === "write") violation("geometry", name);
          return get.call(this);
        };
      } else return;
      Object.defineProperty(proto, name, desc);
    }
    [win.Element, win.HTMLElement, win.SVGElement, win.Document, win.Window].forEach(function (type) {
      if (!type) return;
      Object.getOwnPropertyNames(type.prototype).forEach(function (name) {
        var desc = Object.getOwnPropertyDescriptor(type.prototype, name);
        if ((desc.get && /^(offset|client|scroll)/.test(name)) || /^(getBoundingClientRect|getClientRects|getComputedStyle|elementFromPoint|elementsFromPoint|innerText)$/.test(name)) patch(type.prototype, name);
      });
    });
    patch(win, "getComputedStyle");
  }
  function cancelFrame() {
    if (!frame) return;
    if (win.requestAnimationFrame) win.cancelAnimationFrame(frame); else clearTimeout(frame);
    frame = 0;
  }
  function schedule() {
    if (frame || flushing || holds) return;
    frame = win.requestAnimationFrame ? win.requestAnimationFrame(flush) : setTimeout(flush, 16);
  }
  function prune() {
    reads = reads.filter(function (step) { return step.active; });
    writes = writes.filter(function (step) { return step.active; });
    postReads = postReads.filter(function (step) { return step.active; });
    trailingWrites = trailingWrites.filter(function (step) { return step.active; });
    if (!reads.length && !writes.length && !postReads.length && !trailingWrites.length) cancelFrame();
  }
  function queue(list, fn, job, slot) {
    slot = slot || (list === reads ? "read" : "write");
    if (typeof fn !== "function") return { queued: false, cancel: function () {} };
    // Only primary write jobs opt into the scroll-only prefix; trailing and
    // post-write work keep plain FIFO order.
    var scrollOnly = !!(list === writes && job && job.scrollOnly === true);
    var state, previous, owner = job ? job.owner : fn.lpOwner;
    if (job) {
      var keys = owners.get(owner);
      if (!keys) { keys = new Map(); owners.set(owner, keys); }
      state = keys.get(job.key);
      if (!state) { state = { gen: -Infinity, read: null, write: null }; keys.set(job.key, state); }
      var gen = job.gen === undefined ? state.gen : job.gen;
      if (gen < state.gen) return { queued: false, cancel: function () {} };
      state.gen = gen;
      previous = state[slot];
      // Late-stage requeues cannot revive a job in the batch being drained.
      if (previous && previous.active && list.indexOf(previous) < 0 &&
          ((slot === "post" && (phase === "post-write-read" || trailingStage)) ||
           (slot === "write" && (phase === "post-write-read" || trailingStage)))) {
        retire(previous); previous = null;
        // retire may have released the now-idle entry; this queue reuses it.
        if (keys.get(job.key) !== state) keys.set(job.key, state);
        if (owners.get(owner) !== keys) owners.set(owner, keys);
      } else if (previous && previous.active && list === writes &&
                 scrollOnly !== !!previous.scrollOnly && list.indexOf(previous) < 0) {
        // Intent cannot change position inside the batch being drained; defer.
        retire(previous); previous = null;
        if (keys.get(job.key) !== state) keys.set(job.key, state);
        if (owners.get(owner) !== keys) owners.set(owner, keys);
      }
    }
    var previousScrollOnly = !!(previous && previous.scrollOnly);
    var step = previous && previous.active ? previous : { owner: owner, active: true };
    var token = {};
    step.fn = fn; step.job = job; step.token = token; step.state = state; step.gen = state ? state.gen : undefined;
    if (scrollOnly) step.scrollOnly = true;
    else if (step.scrollOnly) delete step.scrollOnly;
    if (!(previous && previous.active)) {
      if (scrollOnly) {
        // Scroll-only corrections stay a FIFO prefix before ordinary writes.
        var at = 0;
        while (at < list.length && list[at].scrollOnly) at++;
        list.splice(at, 0, step);
      } else list.push(step);
    } else if (scrollOnly !== previousScrollOnly) {
      // An intent change on a still-queued write moves it to its FIFO group.
      var from = list.indexOf(step);
      if (from >= 0) {
        list.splice(from, 1);
        var insertAt = 0;
        while (insertAt < list.length && list[insertAt].scrollOnly) insertAt++;
        list.splice(insertAt, 0, step);
      }
    }
    pending.add(step);
    if (state) state[slot] = step;
    schedule();
    return { queued: true, cancel: function () { if (step.token === token) retire(step); prune(); } };
  }
  // Residency follows the active working set: an owner/key entry stays only while
  // it holds a queued step or fences an explicit generation. Keys that never
  // carried a generation have nothing to fence, so they are released when idle.
  function release(owner, key, state) {
    if (state.read || state.write || state.post || state.gen !== -Infinity) return;
    var keys = owners.get(owner);
    if (!keys || keys.get(key) !== state) return;
    keys.delete(key);
    if (!keys.size) owners.delete(owner);
  }
  function retire(step) {
    step.active = false; pending.delete(step);
    var state = step.state;
    if (state) {
      if (state.read === step) state.read = null;
      if (state.write === step) state.write = null;
      if (state.post === step) state.post = null;
      release(step.owner, step.job.key, state);
    }
  }
  function cancelOwner(owner) {
    pending.forEach(function (step) { if (step.owner === owner) { step.active = false; pending.delete(step); } });
    var keys = owners.get(owner);
    if (keys) {
      keys.forEach(function (state, key) {
        state.read = state.write = state.post = null;
        // A cancelled generation cannot revive via an old async completion.
        if (state.gen !== -Infinity) state.gen++;
        else keys.delete(key);
      });
      if (!keys.size) owners.delete(owner);
    }
    prune();
  }
  function run(step) {
    if (!step.active) return;
    retire(step);
    // A newer accepted generation supersedes older work queued in any phase slot.
    if (step.state && step.gen < step.state.gen) return;
    current = step;
    if (observer) observer.takeRecords();
    try { step.fn(); } catch (error) { report(error); }
    finally {
      if (observer && (phase === "read" || phase === "post-write-read")) {
        observer.takeRecords().forEach(function (record) { violation("mutation", record.type); });
      }
      current = null;
    }
  }
  function flush(timed, jank) {
    if (flushing) return;
    cancelFrame();
    flushing = true;
    var start = now(), count = 0;
    jank = jank || (typeof WsJank !== "undefined" ? WsJank : null);
    var tok = timed === true && jank ? jank.begin("swap", "geometryReads", true) : null;
    try {
      phase = "read";
      for (var round = 0; round < ROUND_CAP && reads.length; round++) {
        var batch = reads; reads = [];
        var i = 0;
        for (; i < batch.length; i++) {
          if (count >= READ_JOB_CAP || (count > 0 && now() - start >= READ_BUDGET_MS)) break;
          if (batch[i].active) { count++; run(batch[i]); }
        }
        if (i < batch.length) { reads = batch.slice(i).concat(reads); break; }
      }
      if (tok) { jank.end(tok); tok = null; }
      // Apply already-computed writes even if a read budget was exhausted.
      phase = "write";
      tok = timed === true && jank ? jank.begin("swap", "applyWrites", true) : null;
      var batchWrites = writes; writes = [];
      batchWrites.forEach(run);
      if (tok) { jank.end(tok); tok = null; }
      if (postReads.length) {
        phase = "post-write-read";
        tok = timed === true && jank ? jank.begin("swap", "postWriteReads", true) : null;
        var batchPostReads = postReads; postReads = [];
        batchPostReads.forEach(run);
        if (tok) { jank.end(tok); tok = null; }
        // Only writes queued by this stage get the single trailing round.
        phase = "write";
        tok = timed === true && jank ? jank.begin("swap", "applyWrites", true) : null;
        trailingStage = true;
        var trailing = trailingWrites; trailingWrites = [];
        trailing.forEach(run);
      }
    } finally {
      if (tok) jank.end(tok);
      current = null; phase = ""; flushing = false; trailingStage = false;
      prune();
      if (reads.length || writes.length || postReads.length || trailingWrites.length) schedule();
    }
  }
  var api = {
    version: 1,
    // Hold automatic frames across yielded boot tasks; explicit flush still works.
    // Each caller releases its own hold, including cancelled overlapping swaps.
    holdFrames: function () {
      holds++; cancelFrame();
      var held = true;
      return function () {
        if (!held) return;
        held = false; holds--;
        if (reads.length || writes.length || postReads.length || trailingWrites.length) schedule();
      };
    },
    readPhase: function (fn, job) { return queue(reads, fn, job); },
    writePhase: function (fn, job) { return queue(phase === "post-write-read" ? trailingWrites : writes, fn, job); },
    postWriteRead: function (fn, job) { return queue(postReads, fn, job, "post"); },
    cancelOwner: cancelOwner,
    // Diagnostics for residency tests: retained owner and owner/key entries.
    residency: function () {
      var keyCount = 0;
      owners.forEach(function (keys) { keyCount += keys.size; });
      return { owners: owners.size, keys: keyCount };
    },
    // Read-only diagnostic for settle predicates: live queued steps per phase
    // slot, the scheduled frame, holds and an in-progress flush.
    pending: function () {
      var live = function (list) { var n = 0; for (var i = 0; i < list.length; i++) if (list[i].active) n++; return n; };
      return { reads: live(reads), writes: live(writes), postReads: live(postReads), trailingWrites: live(trailingWrites), frame: !!frame, holds: holds, flushing: flushing };
    },
    phase: function () { return phase; },
    flush: flush,
    violations: violations
  };
  win.wsLayoutScheduler = api;
  win.wsReadPhase = api.readPhase;
  win.wsWritePhase = api.writePhase;
  return api;
})(window);
// Bundle-local anonymous steps belong to this session; outer scripts call the
// window aliases and survive session swaps. Explicit jobs own their lifecycle.
var lpSessionOwner = {};
function lpBundle(fn, job, write) {
  if (typeof fn !== "function") return { queued: false, cancel: function () {} };
  if (!job) { var original = fn; fn = function () { original(); }; fn.lpOwner = lpSessionOwner; }
  return write === "post" ? wsLayoutInstance.postWriteRead(fn, job) : write ? wsLayoutInstance.writePhase(fn, job) : wsLayoutInstance.readPhase(fn, job);
}
function wsReadPhase(fn, job) { return lpBundle(fn, job, false); }
function wsWritePhase(fn, job) { return lpBundle(fn, job, true); }
function wsPostWriteRead(fn, job) { return lpBundle(fn, job, "post"); }
function wsLayoutFlush(timed) { wsLayoutInstance.flush(timed, typeof WsJank !== "undefined" ? WsJank : null); }
function lpReset() {
  if (typeof paneRevealQueued !== "undefined") paneRevealQueued = false;
  wsLayoutInstance.cancelOwner(lpSessionOwner);
}
if (typeof onSessionReset === "function") onSessionReset(lpReset);

// Re-publish after classic global declarations, including a second install.
window.wsReadPhase = wsLayoutInstance.readPhase;
window.wsWritePhase = wsLayoutInstance.writePhase;
