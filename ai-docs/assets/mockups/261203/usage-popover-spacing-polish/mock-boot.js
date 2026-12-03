/* Mockup host controller: mounts real WsUsage popover and drives Before/After + Viewport comparison */
(function (window, document) {
  "use strict";

  var vpFrame = document.getElementById("vp-frame");
  var usageHost = document.getElementById("usage-host");
  var dimLabel = document.getElementById("m-dim");
  var modeSeg = document.getElementById("m-polish-mode");
  var vpSeg = document.getElementById("m-vp-size");
  var openBtn = document.getElementById("m-reopen");

  var polishMode = "after"; // "before" | "after"
  var vpWidth = 1080;
  var vpHeight = 720;
  var matrixUserTouched = false;
  var isApplyingHook = false;
  var pop = null;

  function applyMatrixDefaultExpansion() {
    if (!pop || !pop.el || matrixUserTouched) return;
    var table = pop.el.querySelector(".up-tv-a-table");
    if (!table) return;
    var rows = Array.prototype.slice.call(table.querySelectorAll("tbody > tr.up-tv-a-row"));
    if (!rows.length) return;

    // Pick 1st-rank 7D harness in After mode (e.g. "codex")
    var targetId = null;
    if (polishMode === "after") {
      var bestVal = -1;
      rows.forEach(function (tr) {
        var weekCell = tr.querySelector("td.up-tv-a-week .up-tv-a-num");
        var txt = weekCell ? (weekCell.title || weekCell.textContent || "") : "";
        var num = Number(String(txt).replace(/[^0-9.]/g, "")) || 0;
        if (num > bestVal) {
          bestVal = num;
          targetId = tr.getAttribute("data-harness");
        }
      });
    }

    isApplyingHook = true;
    try {
      rows.forEach(function (tr) {
        var btn = tr.querySelector(".up-tv-harness");
        if (!btn) return;
        var expanded = btn.getAttribute("aria-expanded") === "true";
        var want = polishMode === "after" && tr.getAttribute("data-harness") === targetId;
        if (expanded !== want) {
          btn.click();
        }
      });
    } finally {
      isApplyingHook = false;
    }
  }

  function applyPolishDom() {
    if (!pop || !pop.el) return;
    var box = pop.el;
    var isAfter = polishMode === "after";
    box.classList.toggle("up-polish-after", isAfter);

    var col1 = box.querySelector(".up-col1");
    var col2 = box.querySelector(".up-col2");
    var sess = box.querySelector(".up-sess");
    if (sess) {
      if (isAfter && col1 && !col1.hidden) {
        if (sess.parentNode !== col1) col1.appendChild(sess);
      } else if (col2) {
        if (sess.parentNode !== col2) col2.appendChild(sess);
      }
    }

    applyMatrixDefaultExpansion();
  }

  function setViewport(w, h) {
    vpWidth = w;
    vpHeight = h;
    vpFrame.style.width = w + "px";
    vpFrame.style.height = h + "px";
    if (dimLabel) dimLabel.textContent = w + " × " + h;
    Array.prototype.forEach.call(vpSeg.querySelectorAll(".m-opt"), function (b) {
      var on = Number(b.getAttribute("data-w")) === w && Number(b.getAttribute("data-h")) === h;
      b.classList.toggle("is-on", on);
      b.setAttribute("aria-pressed", String(on));
    });
  }

  function setPolishMode(next) {
    polishMode = next === "before" ? "before" : "after";
    matrixUserTouched = false;
    Array.prototype.forEach.call(modeSeg.querySelectorAll(".m-opt"), function (b) {
      var on = b.getAttribute("data-mode") === polishMode;
      b.classList.toggle("is-on", on);
      b.setAttribute("aria-pressed", String(on));
    });
    applyPolishDom();
  }

  // Mount real production WsUsage
  var usage = window.WsUsage.mount(document, usageHost, {
    accountSwitcher: true,
    openSettings: function (href) {
      var banner = pop && pop.el && pop.el.querySelector(".up-banner");
      if (banner) {
        banner.className = "up-banner";
        banner.textContent = "설정 이동 미리보기: " + href;
        banner.hidden = false;
        window.setTimeout(function () { if (banner) banner.hidden = true; }, 2600);
      }
    }
  });

  function showPopover() {
    if (!pop) return;
    pop.el.hidden = false;
    var trigger = usageHost.querySelector(".usage-toggle");
    if (trigger) trigger.setAttribute("aria-expanded", "true");
    if (openBtn) openBtn.hidden = true;
    pop.open();
    applyPolishDom();
  }

  function hidePopover() {
    if (!pop) return;
    pop.close();
    pop.el.hidden = true;
    var trigger = usageHost.querySelector(".usage-toggle");
    if (trigger) trigger.setAttribute("aria-expanded", "false");
    if (openBtn) openBtn.hidden = false;
  }

  pop = usage.makePopover(function onPlace() {
    if (!isApplyingHook) {
      applyPolishDom();
    }
  }, hidePopover);

  // Track genuine user clicks on matrix rows so user expand/collapse is respected
  pop.el.addEventListener("click", function (ev) {
    if (isApplyingHook || !ev.isTrusted) return;
    var t = ev.target;
    if (t && t.closest && (t.closest(".up-tv-a-row") || t.closest(".up-tv-harness"))) {
      if (t.closest(".up-tv-a-table")) {
        matrixUserTouched = true;
      }
    }
  }, true);

  vpFrame.appendChild(pop.el);

  var triggerBtn = usageHost.querySelector(".usage-toggle");
  if (triggerBtn) {
    triggerBtn.addEventListener("click", function () {
      if (pop.el.hidden) showPopover();
      else hidePopover();
    });
  }
  if (openBtn) {
    openBtn.addEventListener("click", showPopover);
  }

  modeSeg.addEventListener("click", function (ev) {
    var btn = ev.target && ev.target.closest ? ev.target.closest(".m-opt") : null;
    if (!btn) return;
    setPolishMode(btn.getAttribute("data-mode"));
  });

  vpSeg.addEventListener("click", function (ev) {
    var btn = ev.target && ev.target.closest ? ev.target.closest(".m-opt") : null;
    if (!btn) return;
    setViewport(Number(btn.getAttribute("data-w")), Number(btn.getAttribute("data-h")));
  });

  // Boot
  setViewport(vpWidth, vpHeight);
  setPolishMode("after");
  showPopover();
})(window, document);
