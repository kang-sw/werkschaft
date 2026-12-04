/* Frontend dump orchestrator and gear-menu entry (Diagnostics group, below the UI stall log).
   One click collects the shell and every cached session frame (dashboard-frontend-dump-collect.js),
   zips it (dashboard-frontend-dump-zip.js) and saves werkschaft-frontend-dump-YYYYMMDD-HHMMSS.zip.
   A page cannot observe a webview download, and the desktop webview silently drops blob: downloads,
   so the first choice is the daemon writing the zip to Downloads itself (POST ?save=1): it answers the
   real path or a real error. Only when that refuses (a remote viewer, a failing disk) does the page
   fall back to a blob download (browsers) or the daemon's in-memory /api/frontend-dump echo
   (desktop), neither of which can confirm the save, so the result says how it was delivered. */
var WsFrontendDump = (function () {
  "use strict";
  var ROUTE = "/api/frontend-dump";
  var MAX_BYTES = 48 * 1024 * 1024;
  function pad(n) { return (n < 10 ? "0" : "") + n; }
  function fileName(d) {
    return "werkschaft-frontend-dump-" + d.getFullYear() + pad(d.getMonth() + 1) + pad(d.getDate()) + "-" + pad(d.getHours()) + pad(d.getMinutes()) + pad(d.getSeconds()) + ".zip";
  }
  // The desktop shell: its update bridge object (absent in builds without an updater and in
  // secondary windows), the macOS user agent token, or the Windows WebView2 host object.
  function isDesktop(win) {
    var nav = win.navigator, ua = nav && nav.userAgent || "";
    return !!(win.werkschaftDesktop || /Werkschaft\//.test(ua) || (win.chrome && win.chrome.webview));
  }
  function clickDownload(win, href, name) {
    var doc = win.document, a = doc.createElement("a");
    a.href = href;
    a.download = name || "";
    a.rel = "noopener";
    a.style.display = "none";
    // Anchored inside the gear menu so its outside-click handler does not close the menu mid-save.
    var host = doc.getElementById("gmenu") || doc.body;
    host.appendChild(a);
    a.click();
    a.remove();
  }
  function saveBlob(win, bytes, name) {
    var url = win.URL.createObjectURL(new win.Blob([bytes], { type: "application/zip" }));
    clickDownload(win, url, name);
    setTimeout(function () { try { win.URL.revokeObjectURL(url); } catch (e) { /* gone */ } }, 60000);
  }
  // echo posts the zip to the daemon slot and navigates to its attachment URL.
  function echo(win, bytes, name) {
    // The daemon refuses larger bodies; fail here instead of uploading them first.
    if (bytes.length > MAX_BYTES) return Promise.reject(new Error("dump over 48 MiB"));
    return win.fetch(ROUTE + "?name=" + encodeURIComponent(name), { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/zip" }, body: bytes }).then(function (r) {
      if (!r.ok) throw new Error("daemon " + r.status);
      return r.json();
    }).then(function (j) {
      if (!j || !j.id) throw new Error("daemon answered without an id");
      clickDownload(win, ROUTE + "?id=" + encodeURIComponent(j.id), name);
    });
  }
  // saveOnDisk asks the daemon to write the zip to Downloads. It resolves {path} on success and null
  // when the daemon DECLINES, so the caller falls back to a client download: 404 (a remote viewer),
  // an answer without a path (an older daemon ignoring ?save=1) or a network error. Any other HTTP
  // refusal or failure (5xx, 413, 415, 403, 429) is real: it rejects, so the user sees the failure
  // instead of a blob download that nothing can confirm.
  function saveOnDisk(win, bytes, name) {
    return win.fetch(ROUTE + "?save=1&name=" + encodeURIComponent(name), { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/zip" }, body: bytes }).then(function (r) {
      if (r.status === 404) return null;
      if (!r.ok) throw new Error("daemon " + r.status);
      return r.json().then(function (j) { return j && typeof j.path === "string" && j.path ? { path: j.path } : null; }, function () { return null; });
    }, function () { return null; });
  }
  function deliver(win, bytes, name) {
    var res = function (via) { return { name: name, bytes: bytes.length, via: via }; };
    var viaClient = function () {
      if (isDesktop(win)) return echo(win, bytes, name).then(function () { return res("daemon"); });
      try { saveBlob(win, bytes, name); return res("blob"); } catch (e) {
        return echo(win, bytes, name).then(function () { return res("daemon"); });
      }
    };
    return saveOnDisk(win, bytes, name).then(function (saved) {
      if (!saved) return viaClient();
      var out = res("disk");
      out.path = saved.path;
      return out;
    });
  }
  // run collects, zips and delivers; it resolves {name, bytes, via, path?} (via "disk" means the daemon
  // wrote path) or rejects with the failing step.
  function run(win, opts) {
    var now = new Date(), name = fileName(now);
    return WsDumpCollect.collectAll(win, opts).then(function (res) {
      return WsDumpZip.build(res.files, { date: now }).then(function (bytes) {
        // The daemon refuses larger bodies; fail here instead of uploading them first.
        if (bytes.length > MAX_BYTES) throw new Error("dump over 48 MiB");
        return deliver(win, bytes, name);
      });
    });
  }

  return { run: run, fileName: fileName };
})();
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
