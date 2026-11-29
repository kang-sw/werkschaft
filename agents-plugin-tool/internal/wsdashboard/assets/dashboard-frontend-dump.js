/* Frontend dump orchestrator and gear-menu entry (Diagnostics group, below the UI stall log).
   One click collects the shell and every cached session frame (dashboard-frontend-dump-collect.js),
   zips it (dashboard-frontend-dump-zip.js) and saves werkschaft-frontend-dump-YYYYMMDD-HHMMSS.zip.
   Browsers save the zip from a blob URL. The desktop webview refuses blob: downloads, so the zip is
   echoed through the daemon's in-memory /api/frontend-dump slot and downloaded from that URL. */
var WsFrontendDump = (function () {
  "use strict";
  var ROUTE = "/api/frontend-dump";
  var MAX_BYTES = 48 * 1024 * 1024;
  function pad(n) { return (n < 10 ? "0" : "") + n; }
  function fileName(d) {
    return "werkschaft-frontend-dump-" + d.getFullYear() + pad(d.getMonth() + 1) + pad(d.getDate()) + "-" + pad(d.getHours()) + pad(d.getMinutes()) + pad(d.getSeconds()) + ".zip";
  }
  function isDesktop(win) { return !!(win.werkschaftDesktop); }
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
  // run collects, zips and delivers; it resolves {name, bytes, via} or rejects with the failing step.
  function run(win, opts) {
    var now = new Date(), name = fileName(now);
    return WsDumpCollect.collectAll(win, opts).then(function (res) {
      return WsDumpZip.build(res.files, { date: now }).then(function (bytes) {
        var desktop = isDesktop(win);
        if (desktop) return echo(win, bytes, name).then(function () { return { name: name, bytes: bytes.length, via: "daemon" }; });
        try { saveBlob(win, bytes, name); return { name: name, bytes: bytes.length, via: "blob" }; } catch (e) {
          return echo(win, bytes, name).then(function () { return { name: name, bytes: bytes.length, via: "daemon" }; });
        }
      });
    });
  }

  return { run: run, fileName: fileName };
})();
if (typeof window !== "undefined") window.WsFrontendDump = WsFrontendDump;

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
  var busy = false, resetTimer = null;
  function say(text, ms) {
    sub.textContent = text;
    clearTimeout(resetTimer);
    if (ms) resetTimer = setTimeout(function () { sub.textContent = wsT("js.fdump.sub"); }, ms);
  }
  btn.addEventListener("click", function () {
    if (busy) return;
    busy = true;
    btn.setAttribute("aria-busy", "true");
    say(wsT("js.fdump.busy"));
    var done = function (text) { busy = false; btn.removeAttribute("aria-busy"); say(text, 4000); };
    try {
      WsFrontendDump.run(window).then(function () { done(wsT("js.fdump.saved")); }, function (e) {
        done(wsT("js.fdump.failed", String(e && e.message || e).slice(0, 40)));
      });
    } catch (e) { done(wsT("js.fdump.failed", String(e && e.message || e).slice(0, 40))); }
  });
}
