/* Mockup host controller (v2): mounts real WsUsage popover and drives Before/After + Werk + Viewport comparison */
(function (window, document) {
  "use strict";

  var vpFrame = document.getElementById("vp-frame");
  var footerEl = document.querySelector(".m-footer");
  var usageHost = document.getElementById("usage-host");
  var dimLabel = document.getElementById("m-dim");
  var dimNote = document.getElementById("m-dim-note");
  var modeSeg = document.getElementById("m-polish-mode");
  var werkSeg = document.getElementById("m-werk-mode");
  var vpSeg = document.getElementById("m-vp-size");
  var openBtn = document.getElementById("m-reopen");

  var polishMode = "after"; // "before" | "after"
  var werkConnected = false; // false = 미연결, true = 연결됨
  var vpPreset = "default"; // "default" | "920x620" | "720x620"
  var matrixUserTouched = false;
  var sessUserTouched = false;
  var isApplyingHook = false;
  var pop = null;

  function openSettingsPreview(href) {
    var banner = pop && pop.el && pop.el.querySelector(".up-banner");
    if (banner) {
      banner.className = "up-banner";
      banner.textContent = "설정 이동 미리보기: " + href;
      banner.hidden = false;
      window.setTimeout(function () { if (banner) banner.hidden = true; }, 2600);
    }
  }

  function updateDimReadout() {
    var w = 1000;
    var h = 620;
    if (pop && pop.el && !pop.el.hidden) {
      var rect = pop.el.getBoundingClientRect();
      if (rect && rect.width > 0 && rect.height > 0) {
        w = Math.round(rect.width);
        h = Math.round(rect.height);
      }
    } else if (vpPreset === "default") {
      w = polishMode === "before" ? 1080 : 1000;
      h = polishMode === "before" ? 720 : 620;
    } else if (vpPreset === "920x620") {
      w = 920;
      h = 620;
    } else if (vpPreset === "720x620") {
      w = 720;
      h = 620;
    }
    if (dimLabel) dimLabel.textContent = w + " × " + h + " px";
    if (dimNote) {
      dimNote.textContent = polishMode === "after"
        ? "· 탭 전환 시 0px 고정"
        : "· 현행 Before 기준";
      dimNote.classList.toggle("is-before", polishMode !== "after");
    }
  }

  function applyViewport() {
    var isAfter = polishMode === "after";
    if (vpPreset === "default") {
      if (isAfter) {
        vpFrame.style.width = "min(1000px, calc(100vw - 16px))";
        vpFrame.style.height = "min(620px, calc(100dvh - 84px))";
      } else {
        vpFrame.style.width = "1080px";
        vpFrame.style.height = "720px";
      }
    } else if (vpPreset === "920x620") {
      vpFrame.style.width = "min(920px, calc(100vw - 16px))";
      vpFrame.style.height = "min(620px, calc(100dvh - 84px))";
    } else {
      vpFrame.style.width = "min(720px, calc(100vw - 16px))";
      vpFrame.style.height = "min(620px, calc(100dvh - 84px))";
    }

    if (footerEl) {
      if (vpPreset === "920x620") footerEl.style.width = "min(920px, 100%)";
      else if (vpPreset === "720x620") footerEl.style.width = "min(720px, 100%)";
      else footerEl.style.width = isAfter ? "min(1000px, 100%)" : "min(1080px, 100%)";
    }

    if (vpSeg) {
      Array.prototype.forEach.call(vpSeg.querySelectorAll(".m-opt"), function (b) {
        var on = b.getAttribute("data-preset") === vpPreset;
        b.classList.toggle("is-on", on);
        b.setAttribute("aria-pressed", String(on));
      });
    }
    updateDimReadout();
  }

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

  function ensureSlimWerkStrip(grp2) {
    if (!grp2) return;
    var existing = grp2.querySelector(".up-w-slim");
    if (existing) return;

    var slim = document.createElement("div");
    slim.className = "up-w-slim";

    var title = document.createElement("span");
    title.className = "up-w-slim-title";
    var badge = document.createElement("span");
    badge.className = "up-grp-n";
    badge.textContent = "\u2461";
    var lbl = document.createElement("span");
    lbl.textContent = "Werk API \u00b7 \ubbf8\uc5f0\uacb0";
    title.appendChild(badge);
    title.appendChild(lbl);

    var desc = document.createElement("span");
    desc.className = "up-w-slim-desc";
    desc.textContent = "OpenRouter \ub610\ub294 Werk OpenAI \ud0a4\ub97c \uc5f0\uacb0\ud558\uba74 3\uc2dc\uac04 \uc9c0\ucd9c\u00b7\uc794\uc561\uacfc \ubaa8\ub378 \ube44\uc911\uc744 \ucd94\uc801\ud569\ub2c8\ub2e4";

    var spacer = document.createElement("span");
    spacer.className = "up-rsp";

    var cta = document.createElement("a");
    cta.className = "up-w-ghost";
    cta.href = "/settings?section=account";
    cta.textContent = "\uc124\uc815\uc5d0\uc11c API \ud0a4 \uc5f0\uacb0 \u2197";
    cta.addEventListener("click", function (ev) {
      if (ev && (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || ev.button)) return;
      if (ev) {
        if (ev.preventDefault) ev.preventDefault();
        if (ev.stopPropagation) ev.stopPropagation();
      }
      var prodCta = grp2.querySelector(".up-ph .up-w-ghost, .up-w-foot .up-w-ghost");
      if (prodCta) prodCta.click();
      else openSettingsPreview("/settings?section=account");
    });

    slim.appendChild(title);
    slim.appendChild(desc);
    slim.appendChild(spacer);
    slim.appendChild(cta);
    grp2.appendChild(slim);
  }

  function removeSlimWerkStrip(grp2) {
    if (!grp2) return;
    grp2.classList.remove("is-werk-slim");
    var slim = grp2.querySelector(".up-w-slim");
    if (slim && slim.parentNode) slim.parentNode.removeChild(slim);
  }

  function setSessExpanded(sess, wantOpen) {
    if (!sess || sess.hidden) return;
    var hd = sess.querySelector(".up-sess-hd");
    if (!hd) return;
    var cur = hd.getAttribute("aria-expanded") === "true";
    if (cur !== wantOpen) {
      isApplyingHook = true;
      try {
        hd.click();
      } finally {
        isApplyingHook = false;
      }
    }
  }

  function applyPolishDom() {
    if (!pop || !pop.el) return;
    var box = pop.el;
    var isAfter = polishMode === "after";
    box.classList.toggle("up-polish-after", isAfter);

    var bodyGrid = box.querySelector(".up-body-grid");
    var bottomSplit = box.querySelector(".up-bottom-split");
    var col1 = box.querySelector(".up-col1");
    var col2 = box.querySelector(".up-col2");
    var grp2 = box.querySelector(".up-grp2");
    var sess = box.querySelector(".up-sess");

    var isWerkEmpty = !!(grp2 && !grp2.hidden && (grp2.querySelector(".up-ph") || grp2.querySelector(".up-w-empty")));

    if (isAfter && isWerkEmpty) {
      // Reclaim Column 2 for expanded active sessions; collapse empty Werk to 1-line strip under bottomSplit
      if (sess && col2 && sess.parentNode !== col2) {
        col2.appendChild(sess);
      }
      if (grp2 && bodyGrid && bottomSplit) {
        if (grp2.parentNode !== bodyGrid || grp2.previousElementSibling !== bottomSplit) {
          bodyGrid.appendChild(grp2);
        }
        grp2.classList.add("is-werk-slim");
        ensureSlimWerkStrip(grp2);
      }
      if (bottomSplit) {
        bottomSplit.setAttribute("data-after-werk", "empty");
      }
      if (!sessUserTouched) {
        setSessExpanded(sess, true);
      }
    } else if (isAfter && !isWerkEmpty) {
      // Werk connected: Group 2 owns Column 2, sessions sit cleanly below Group 1 in Column 1
      removeSlimWerkStrip(grp2);
      if (grp2 && col2 && grp2.parentNode !== col2) {
        col2.insertBefore(grp2, col2.firstChild);
      }
      if (sess && col1 && !col1.hidden && sess.parentNode !== col1) {
        col1.appendChild(sess);
      }
      if (bottomSplit) {
        bottomSplit.removeAttribute("data-after-werk");
      }
      if (!sessUserTouched) {
        setSessExpanded(sess, false);
      }
    } else {
      // Before mode: 100% unmodified production placement (Group 2 + collapsed sessions in Column 2)
      removeSlimWerkStrip(grp2);
      if (grp2 && col2 && grp2.parentNode !== col2) {
        col2.insertBefore(grp2, col2.firstChild);
      }
      if (sess && col2) {
        if (sess.parentNode !== col2) col2.appendChild(sess);
        else if (grp2 && grp2.nextElementSibling !== sess) col2.appendChild(sess);
      }
      if (bottomSplit) {
        bottomSplit.removeAttribute("data-after-werk");
      }
      if (!sessUserTouched) {
        setSessExpanded(sess, false);
      }
    }

    // Re-query .up-sess in case setSessExpanded re-rendered it
    sess = box.querySelector(".up-sess");
    if (sess) {
      var shd = sess.querySelector(".up-sess-hd");
      sess.classList.toggle("open", !!(shd && shd.getAttribute("aria-expanded") === "true"));
    }

    applyMatrixDefaultExpansion();
    updateDimReadout();
  }

  function setViewportPreset(preset) {
    vpPreset = (preset === "920x620" || preset === "720x620") ? preset : "default";
    applyViewport();
  }

  function setPolishMode(next) {
    polishMode = next === "before" ? "before" : "after";
    matrixUserTouched = false;
    sessUserTouched = false;
    if (modeSeg) {
      Array.prototype.forEach.call(modeSeg.querySelectorAll(".m-opt"), function (b) {
        var on = b.getAttribute("data-mode") === polishMode;
        b.classList.toggle("is-on", on);
        b.setAttribute("aria-pressed", String(on));
      });
    }
    applyViewport();
    applyPolishDom();
  }

  function setWerkMode(connected) {
    werkConnected = !!connected;
    sessUserTouched = false;
    if (window.WsMockUsage && typeof window.WsMockUsage.setWerkConnected === "function") {
      window.WsMockUsage.setWerkConnected(werkConnected);
    }
    if (werkSeg) {
      var targetVal = werkConnected ? "connected" : "disconnected";
      Array.prototype.forEach.call(werkSeg.querySelectorAll(".m-opt"), function (b) {
        var on = b.getAttribute("data-werk") === targetVal;
        b.classList.toggle("is-on", on);
        b.setAttribute("aria-pressed", String(on));
      });
    }
    var refreshBtn = pop && pop.el && pop.el.querySelector(".up-refresh-btn");
    if (refreshBtn) {
      refreshBtn.click();
    }
  }

  // Mount real production WsUsage
  var usage = window.WsUsage.mount(document, usageHost, {
    accountSwitcher: true,
    openSettings: openSettingsPreview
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

  // Track genuine user clicks on matrix rows and sessions header so user expand/collapse is respected
  pop.el.addEventListener("click", function (ev) {
    if (isApplyingHook || !ev.isTrusted) return;
    var t = ev.target;
    if (!t || !t.closest) return;
    if ((t.closest(".up-tv-a-row") || t.closest(".up-tv-harness")) && t.closest(".up-tv-a-table")) {
      matrixUserTouched = true;
    }
    if (t.closest(".up-sess-hd")) {
      sessUserTouched = true;
    }
  }, true);

  vpFrame.appendChild(pop.el);

  if (typeof window.ResizeObserver === "function") {
    var ro = new window.ResizeObserver(function () {
      updateDimReadout();
    });
    ro.observe(pop.el);
  }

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

  if (modeSeg) {
    modeSeg.addEventListener("click", function (ev) {
      var btn = ev.target && ev.target.closest ? ev.target.closest(".m-opt") : null;
      if (!btn) return;
      setPolishMode(btn.getAttribute("data-mode"));
    });
  }

  if (werkSeg) {
    werkSeg.addEventListener("click", function (ev) {
      var btn = ev.target && ev.target.closest ? ev.target.closest(".m-opt") : null;
      if (!btn) return;
      setWerkMode(btn.getAttribute("data-werk") === "connected");
    });
  }

  if (vpSeg) {
    vpSeg.addEventListener("click", function (ev) {
      var btn = ev.target && ev.target.closest ? ev.target.closest(".m-opt") : null;
      if (!btn) return;
      setViewportPreset(btn.getAttribute("data-preset"));
    });
  }

  // Boot
  applyViewport();
  setPolishMode("after");
  showPopover();
})(window, document);
