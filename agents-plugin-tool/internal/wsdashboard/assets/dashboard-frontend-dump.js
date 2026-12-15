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
