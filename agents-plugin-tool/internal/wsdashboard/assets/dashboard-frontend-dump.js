/* Gear-menu adapter for dashboard-frontend-dump-core.js. */
if (typeof window !== "undefined") window.WsFrontendDump = WsFrontendDump;

// tailPath keeps the end of a long path, where the file name is.
function tailPath(p) { return p.length > 56 ? "…" + p.slice(-55) : p; }
// fdumpResult words the outcome by what is known: the daemon wrote a file, a browser download
// started (its own UI shows it), or the desktop shell was only asked to download.
function fdumpResult(r) {
  if (r && r.via === "disk") return wsT(r.copied ? "js.fdump.copied" : "js.fdump.savedas", tailPath(r.path));
  return r && r.via === "blob" ? wsT("js.fdump.saved") : wsT("js.fdump.started");
}
// One action owns all entry points, including native shortcuts without page activation.
var frontendDumpPending = null, frontendDumpReset = null;
async function frontendDumpCopy(path) {
  try {
    if (window.werkschaftDesktop && window.werkschaftDesktop.copyDumpPath &&
        await window.werkschaftDesktop.copyDumpPath(path)) return true;
  } catch (e) { /* try browser clipboard */ }
  try { await window.navigator.clipboard.writeText(path); return true; } catch (e) { /* legacy clipboard */ }
  var area = doc.createElement("textarea"), active = doc.activeElement;
  area.value = path;
  area.style.position = "fixed";
  area.style.opacity = "0";
  doc.body.appendChild(area);
  try { area.select(); return doc.execCommand("copy"); }
  catch (e) { return false; }
  finally { area.remove(); if (active && active.focus) active.focus(); }
}
function frontendDumpTrigger() {
  if (frontendDumpPending) return frontendDumpPending;
  if (window !== window.top || !root || !root.hasAttribute("data-sysopen")) return Promise.resolve(null);
  function say(text) {
    var btn = doc.getElementById("fdump-open");
    if (btn) {
      btn.querySelector(".gs").textContent = text;
      clearTimeout(frontendDumpReset);
      if (text !== wsT("js.fdump.busy")) frontendDumpReset = setTimeout(function () { btn.querySelector(".gs").textContent = wsT("js.fdump.sub"); }, 4000);
    }
    if (window.WsToast) window.WsToast.show(text);
  }
  say(wsT("js.fdump.busy"));
  frontendDumpPending = Promise.resolve().then(function () { return WsFrontendDump.run(window); }).then(async function (r) {
    if (r.via === "disk" && r.path) r.copied = await frontendDumpCopy(r.path);
    say(fdumpResult(r));
    return r;
  }).catch(function (e) {
    say(wsT("js.fdump.failed", String(e && e.message || e).slice(0, 40)));
    return null;
  }).finally(function () { frontendDumpPending = null; });
  return frontendDumpPending;
}
if (typeof window !== "undefined") {
  window.frontendDumpTrigger = frontendDumpTrigger;
  window.addEventListener("keydown", function (e) {
    if (e.ctrlKey && !e.altKey && !e.shiftKey && !e.metaKey && e.key === "F12" && !e.repeat) {
      e.preventDefault();
      if (window === window.top) frontendDumpTrigger();
      else window.top.postMessage({ wsShell: "key", key: "frontend-dump" }, window.location.origin);
    }
  });
}
var frontendDumpMounted = false;
function frontendDumpMenuMount() {
  if (frontendDumpMounted || window !== window.top) return;
  if (!root || !root.hasAttribute("data-sysopen")) return;
  var card = gmenu && gmenu.querySelector(".gmenu");
  if (!card || typeof WsFrontendDump === "undefined") return;
  frontendDumpMounted = true;
  var note = card.querySelector(".gn");
  if (!card.querySelector("#jank-menu-head")) {
    var head = doc.createElement("span");
    head.id = "jank-menu-head";
    head.className = "gt gt2";
    head.textContent = wsT("js.jank.section");
    card.insertBefore(head, note);
  }
  var btn = doc.createElement("button");
  btn.type = "button";
  btn.id = "fdump-open";
  btn.innerHTML = '<span class="gk"></span><span><span class="fdump-label"></span><span class="gs"></span></span>';
  var gk = btn.querySelector(".gk"), lbl = btn.querySelector(".fdump-label"), sub = btn.querySelector(".gs");
  gk.textContent = "⤓";
  lbl.textContent = wsT("js.fdump.open");
  sub.textContent = wsT("js.fdump.sub");
  var jank = card.querySelector("#jank-open");
  card.insertBefore(btn, jank && jank.nextSibling ? jank.nextSibling : note);
  btn.addEventListener("click", frontendDumpTrigger);
}

// Perfetto trace capture (desktop shell only): a Diagnostics menu action and a status-bar
// recording control over werkschaftDesktop.traceCapture. Every use needs the shell to declare
// "trace-capture.v1" and the bridge to be callable; a plain browser, a legacy shell and a
// malformed bridge get no UI and no calls. Ctrl+F9 is handled by the shell, shown here only.
var TRACE_PHASES = { idle: 1, starting: 1, recording: 1, stopping: 1 };
var TRACE_OUTCOMES = { failed: 1, saved: 1, "copy-failed": 1 };
var traceUnsub = null, traceGen = 0, traceRev = -1, traceSnap = null, tracePending = false;
var traceMenuBtn = null, traceRecBtn = null, traceLifecycleBound = false;
function traceBridge() {
  try {
    if (window !== window.top || !window.WsDesktopCaps || typeof window.WsDesktopCaps.has !== "function" ||
        !window.WsDesktopCaps.has("trace-capture.v1")) return null;
    var api = window.werkschaftDesktop && window.werkschaftDesktop.traceCapture;
    return api && typeof api.state === "function" && typeof api.toggle === "function" &&
      typeof api.onChange === "function" ? api : null;
  } catch (e) { return null; }
}
// traceSnapshot accepts only a well-formed snapshot; anything else is dropped as if never sent.
// Own-property lookups keep prototype keys ("constructor", "toString") out of the enums, and
// the revision must be a safe nonnegative integer.
function traceSnapshot(s) {
  if (!s || typeof s !== "object" || !Object.hasOwn(TRACE_PHASES, s.phase) ||
      !Number.isSafeInteger(s.revision) || s.revision < 0) return null;
  var out = { phase: s.phase, revision: s.revision };
  if (typeof s.outcome === "string" && Object.hasOwn(TRACE_OUTCOMES, s.outcome)) out.outcome = s.outcome;
  if (typeof s.fileName === "string" && s.fileName && s.fileName.length <= 255 && !/[\\/]/.test(s.fileName)) out.fileName = s.fileName;
  return out;
}
function traceSubText(s) {
  if (s.phase === "recording") return wsT("js.trace.sub.recording");
  if (s.phase === "starting") return wsT("js.trace.sub.starting");
  if (s.phase === "stopping") return wsT("js.trace.sub.stopping");
  if (s.outcome === "saved") return s.fileName ? wsT("js.trace.saved", s.fileName) : wsT("js.fdump.saved");
  if (s.outcome === "copy-failed") return wsT("js.trace.copyfailed", s.fileName || "");
  if (s.outcome === "failed") return wsT("js.trace.failed");
  return wsT("js.trace.sub.idle");
}
function traceRender() {
  var s = traceSnap || { phase: "idle", revision: -1 }, busy = s.phase === "starting" || s.phase === "stopping";
  if (traceMenuBtn) {
    traceMenuBtn.setAttribute("data-trace-phase", s.phase);
    traceMenuBtn.setAttribute("aria-disabled", busy ? "true" : "false");
    traceMenuBtn.querySelector(".gk").textContent = s.phase === "recording" ? "■" : "●";
    traceMenuBtn.querySelector(".gs").textContent = traceSubText(s);
  }
  if (traceRecBtn) {
    traceRecBtn.hidden = s.phase === "idle";
    traceRecBtn.setAttribute("data-trace-phase", s.phase);
    traceRecBtn.setAttribute("aria-disabled", s.phase === "recording" ? "false" : "true");
  }
}
// traceApply keeps the newest snapshot: a reply older than what is shown, or from before the
// page last unbound, never overwrites it.
function traceApply(raw, gen) {
  var s = traceSnapshot(raw);
  if (!s || gen !== traceGen || s.revision <= traceRev) return;
  traceRev = s.revision;
  traceSnap = s;
  traceRender();
}
function traceToggle() {
  var api = traceUnsub ? traceBridge() : null, gen = traceGen;
  if (!api || tracePending || (traceSnap && (traceSnap.phase === "starting" || traceSnap.phase === "stopping"))) return;
  tracePending = true;
  Promise.resolve().then(function () { return api.toggle(); }).then(function (r) { traceApply(r, gen); }, function () {}).then(function () {
    if (gen === traceGen) tracePending = false;
  });
}
function traceUnbind() {
  traceGen++;
  tracePending = false;
  var off = traceUnsub;
  traceUnsub = null;
  if (typeof off === "function") try { off(); } catch (e) { /* already gone */ }
}
// traceDropControls removes the mounted controls so a failed subscription never leaves dead
// buttons behind.
function traceDropControls() {
  if (traceMenuBtn) { traceMenuBtn.remove(); traceMenuBtn = null; }
  if (traceRecBtn) { traceRecBtn.remove(); traceRecBtn = null; }
}
function traceBind() {
  if (traceUnsub || window !== window.top) return;
  // No mounted control means nothing to render, read, or listen for.
  if (!traceMenuBtn && !traceRecBtn) return;
  var api = traceBridge();
  if (!api) return;
  var gen = ++traceGen, off;
  try { off = api.onChange(function (s) { traceApply(s, gen); }); } catch (e) { off = null; }
  if (typeof off !== "function") {
    // An unusable subscription must not leave dead controls: drop them and stop here.
    traceGen++;
    traceDropControls();
    return;
  }
  traceUnsub = off;
  Promise.resolve().then(function () { return api.state(); }).then(function (r) { traceApply(r, gen); }, function () {});
}
function traceItem() {
  var b = doc.createElement("button");
  b.type = "button";
  return b;
}
function traceMenuMount() {
  if (window !== window.top || !traceBridge()) return;
  var card = gmenu && gmenu.querySelector(".gmenu");
  if (card && root && root.hasAttribute("data-sysopen") && !traceMenuBtn) {
    var note = card.querySelector(".gn");
    if (!card.querySelector("#jank-menu-head")) {
      var head = doc.createElement("span");
      head.id = "jank-menu-head";
      head.className = "gt gt2";
      head.textContent = wsT("js.jank.section");
      card.insertBefore(head, note);
    }
    traceMenuBtn = traceItem();
    traceMenuBtn.id = "trace-open";
    traceMenuBtn.innerHTML = '<span class="gk"></span><span><span class="trace-label"></span><span class="gs"></span></span>';
    traceMenuBtn.querySelector(".trace-label").textContent = wsT("js.trace.open");
    var after = card.querySelector("#fdump-open") || card.querySelector("#jank-open");
    card.insertBefore(traceMenuBtn, after && after.nextSibling ? after.nextSibling : note);
    traceMenuBtn.addEventListener("click", traceToggle);
  }
  var slot = doc.getElementById("slot-bot-left");
  if (slot && !traceRecBtn) {
    traceRecBtn = traceItem();
    traceRecBtn.id = "trace-rec";
    traceRecBtn.className = "bot-btn trace-rec";
    traceRecBtn.hidden = true;
    traceRecBtn.title = wsT("js.trace.stop");
    traceRecBtn.setAttribute("aria-label", wsT("js.trace.stop"));
    traceRecBtn.innerHTML = '<span class="trace-dot" aria-hidden="true"></span><span class="bot-lbl"></span>';
    traceRecBtn.querySelector(".bot-lbl").textContent = wsT("js.trace.indicator");
    slot.appendChild(traceRecBtn);
    traceRecBtn.addEventListener("click", function () {
      if (traceSnap && traceSnap.phase === "recording") traceToggle();
    });
  }
  if (!traceMenuBtn && !traceRecBtn) return;
  traceRender();
  traceBind();
  // A failed subscription drops the controls; do not keep page listeners for them.
  if (!traceMenuBtn && !traceRecBtn) return;
  if (!traceLifecycleBound) {
    traceLifecycleBound = true;
    // The page never keeps a bridge subscription while hidden in the back/forward cache.
    window.addEventListener("pagehide", traceUnbind);
    window.addEventListener("pageshow", function (event) { if (event.persisted) traceBind(); });
  }
}
