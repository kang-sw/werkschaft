  // --- context meter breakdown popover -------------------------------------------
  // Clicking (or Enter/Space on) the composer's context meter opens a popover
  // with the numeric summary and the server-rendered donut of the estimated
  // active-context breakdown (pageview_ctxbreakdown.go). The server sends its
  // markup as an inert <template class="ctx-bd-src"> inside the r-ctx region.
  // That region's contents are replaced on every status update, so the popover
  // is a body-level element outside it: its open state lives here, a
  // MutationObserver on the region refills it from the new source (only when
  // the markup changed) and re-anchors it, and focus the meter held moves to
  // the new meter. Hover cards (.shp) never open it. Esc, an outside click,
  // and a second click close it; while open, #r-ctx.cbd-open hides the hover
  // tip so the two never overlap. No file or network access happens here.
  var cbd = { el: null, open: false, sig: "", focus: false, mo: null, watched: null, raf: 0 };
  if (typeof onSessionReset === "function") onSessionReset(function () {
    cbdClose(false);
    if (cbd.raf) cancelAnimationFrame(cbd.raf);
    cbd.raf = 0;
    if (cbd.mo) cbd.mo.disconnect();
    cbd.mo = cbd.watched = null;
    cbd.sig = ""; cbd.focus = false;
    if (cbd.el) cbd.el.replaceChildren();
  });
  if (typeof onSessionBoot === "function") onSessionBoot(cbdWatch);
  function cbdRegion() { return doc.getElementById("r-ctx"); }
  function cbdSource() { var r = cbdRegion(); return r ? r.querySelector("template.ctx-bd-src") : null; }
  function cbdMeter() { var r = cbdRegion(); return r ? r.querySelector(".sb-ctx") : null; }
  function cbdHighlight(key) {
    if (!cbd.el) return;
    var nodes = cbd.el.querySelectorAll("[data-k]");
    for (var i = 0; i < nodes.length; i++) nodes[i].classList.toggle("cbd-dim", !!key && nodes[i].getAttribute("data-k") !== key);
  }
  function cbdPopover() {
    if (cbd.el) return cbd.el;
    var el = doc.createElement("div");
    el.className = "ctx-bd";
    el.hidden = true;
    el.tabIndex = -1;
    // A disclosure beside the meter, not a modal dialog: focus stays on the meter.
    el.setAttribute("role", "group");
    function keyOf(e) { var n = e.target && e.target.closest ? e.target.closest("[data-k]") : null; return n ? n.getAttribute("data-k") : ""; }
    el.addEventListener("mouseover", function (e) { cbdHighlight(keyOf(e)); });
    el.addEventListener("focusin", function (e) { cbdHighlight(keyOf(e)); });
    el.addEventListener("mouseleave", function () { cbdHighlight(""); });
    el.addEventListener("focusout", function () { cbdHighlight(""); });
    doc.body.appendChild(el);
    cbd.el = el;
    return el;
  }
  function cbdFill(src) {
    var el = cbdPopover(), sig = src.innerHTML;
    el.setAttribute("aria-label", src.getAttribute("data-label") || "");
    if (sig === cbd.sig) return;
    cbd.sig = sig;
    el.replaceChildren(src.content.cloneNode(true));
  }
  // cbdPlace anchors the popover above the meter (below it when there is no
  // room above), centred and clamped inside the viewport.
  function cbdPlace() {
    var el = cbd.el, m = cbdMeter();
    if (!cbd.open || !el || !m) return;
    if (!m.getClientRects().length) { cbdClose(false); return; }
    var a = m.getBoundingClientRect(), gap = 8, vw = root.clientWidth, vh = root.clientHeight;
    el.style.maxHeight = "";
    var w = el.offsetWidth, h = el.offsetHeight;
    var above = a.top - 2 * gap, below = vh - a.bottom - 2 * gap;
    var up = h <= above || above >= below;
    var room = Math.max(up ? above : below, 80);
    if (h > room) { el.style.maxHeight = Math.round(room) + "px"; h = el.offsetHeight; }
    var left = Math.min(Math.max(a.left + a.width / 2 - w / 2, gap), Math.max(vw - w - gap, gap));
    var top = up ? Math.max(a.top - h - gap, gap) : Math.min(a.bottom + gap, Math.max(vh - h - gap, gap));
    el.style.left = Math.round(left) + "px";
    el.style.top = Math.round(top) + "px";
  }
  function cbdPlaceSoon() {
    if (!cbd.open || cbd.raf) return;
    cbd.raf = requestAnimationFrame(function () { cbd.raf = 0; cbdPlace(); });
  }
  function cbdClose(refocus) {
    if (!cbd.open) return;
    cbd.open = false;
    if (cbd.el) cbd.el.hidden = true;
    var r = cbdRegion(), m = cbdMeter();
    if (r) r.classList.remove("cbd-open");
    if (refocus && m) m.focus({ preventScroll: true });
  }
  // cbdSync follows a region swap: refill, keep the tip hidden, and move the
  // meter's focus onto the new meter; a meter or source that went away closes.
  function cbdSync() {
    if (!cbd.open) return;
    var src = cbdSource(), m = cbdMeter(), r = cbdRegion();
    if (!src || !m || !r) { cbdClose(false); return; }
    r.classList.add("cbd-open");
    cbdFill(src);
    if (cbd.focus && (!doc.activeElement || doc.activeElement === doc.body)) m.focus({ preventScroll: true });
    cbdPlace();
  }
  function cbdWatch() {
    var r = cbdRegion();
    if (!r || cbd.watched === r || !window.MutationObserver) return;
    if (cbd.mo) cbd.mo.disconnect();
    cbd.watched = r;
    cbd.mo = new MutationObserver(cbdSync);
    cbd.mo.observe(r, { childList: true, subtree: true });
  }
  function cbdOpen() {
    var src = cbdSource(), r = cbdRegion();
    if (!src || !r) return;
    cbdWatch();
    cbdFill(src);
    cbdPopover().hidden = false;
    cbd.open = true;
    r.classList.add("cbd-open");
    cbdPlace();
  }
  function cbdMeterOf(e) {
    var t = e.target;
    if (!t || !t.closest || t.closest(".shp")) return null;
    return t.closest("#r-ctx .sb-ctx");
  }
  doc.addEventListener("click", function (e) {
    if (cbdMeterOf(e)) { if (cbd.open) cbdClose(false); else cbdOpen(); return; }
    if (cbd.open && !(e.target && e.target.closest && e.target.closest(".ctx-bd"))) cbdClose(false);
  });
  doc.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && cbd.open) { e.preventDefault(); e.stopPropagation(); cbdClose(true); return; }
    if ((e.key === "Enter" || e.key === " ") && !e.isComposing && cbdMeterOf(e)) {
      e.preventDefault();
      if (cbd.open) cbdClose(false); else cbdOpen();
    }
  }, true);
  doc.addEventListener("focusin", function (e) { cbd.focus = !!(e.target && e.target.closest && e.target.closest("#r-ctx .sb-ctx")); });
  window.addEventListener("resize", cbdPlaceSoon);
  doc.addEventListener("scroll", cbdPlaceSoon, true);
  cbdWatch();
