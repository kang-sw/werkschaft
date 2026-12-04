import type { RenderedTermData, TermChipElement, TermController, TermControllerDeps, TermState } from "./types.ts";
import { toneClass } from "./sanitize.ts";
import { viewT } from "./i18n-theme.ts";

export const HOVER_OPEN_MS = 100;
export const HOVER_CLOSE_MS = 200;
export const TERM_NARROW_PX = 360;

export function createTermController(deps: TermControllerDeps): TermController {
  const { doc, global, viewEl, cleanups, hydrateViewMath } = deps;
  var termPopoverEl: HTMLDivElement | null = null;
  var termHoverOpenTimer: number | null = null;
  var termHoverCloseTimer: number | null = null;
  var termState: TermState = { anchorEl: null, pinned: false };

  function clearTermTimers() {
    if (termHoverOpenTimer) { global.clearTimeout(termHoverOpenTimer); termHoverOpenTimer = null; }
    if (termHoverCloseTimer) { global.clearTimeout(termHoverCloseTimer); termHoverCloseTimer = null; }
  }

  function isTermNarrow() {
    var w = viewEl.clientWidth || (viewEl.getBoundingClientRect ? viewEl.getBoundingClientRect().width : 0);
    return w > 0 && w <= TERM_NARROW_PX;
  }

  function buildTermCardContent(termData: RenderedTermData, pinned: boolean, isInline: boolean): DocumentFragment {
    var frag = doc.createDocumentFragment();
    var head = doc.createElement("div");
    head.className = "wsv-term-pop-head";

    var titleRow = doc.createElement("span");
    titleRow.className = "wsv-term-pop-title-row";
    var dot = doc.createElement("i");
    dot.className = "wsv-term-pop-dot";
    dot.setAttribute("aria-hidden", "true");
    var titleEl = doc.createElement("span");
    titleEl.className = "wsv-term-pop-title";
    titleEl.textContent = termData.title;
    titleRow.appendChild(dot);
    titleRow.appendChild(titleEl);
    if (termData.tag) {
      var tagEl = doc.createElement("span");
      tagEl.className = "wsv-term-pop-tag";
      tagEl.textContent = termData.tag;
      titleRow.appendChild(tagEl);
    }
    head.appendChild(titleRow);

    var actions = doc.createElement("div");
    actions.className = "wsv-term-pop-actions";
    if (pinned && !isInline) {
      var pinPill = doc.createElement("span");
      pinPill.className = "wsv-term-pin-pill";
      pinPill.textContent = viewT("js.wb.view.term.pinned");
      actions.appendChild(pinPill);
    }
    var closeBtn = doc.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "wsv-term-pop-close";
    closeBtn.setAttribute("data-term-close", "true");
    closeBtn.textContent = viewT("js.wb.view.term.close");
    actions.appendChild(closeBtn);
    head.appendChild(actions);
    frag.appendChild(head);

    if (termData.formula) {
      var mathEl = doc.createElement("div");
      mathEl.className = "wsv-math-compact ws-math ws-math-block";
      mathEl.setAttribute("data-ws-math", "block");
      mathEl.textContent = termData.formula;
      frag.appendChild(mathEl);
    }

    var bodyClone = termData.bodyTemplate.cloneNode(true) as HTMLElement;
    var miniSvg = bodyClone.querySelector("svg");
    if (miniSvg) {
      var svgParent = miniSvg.parentNode as HTMLElement;
      svgParent.removeChild(miniSvg);
      if (svgParent && svgParent !== bodyClone && svgParent.tagName === "P" && !(svgParent.textContent || "").trim() && !svgParent.children.length && svgParent.parentNode) {
        svgParent.parentNode.removeChild(svgParent);
      }
      var grid = doc.createElement("div");
      grid.className = "wsv-term-pop-grid";
      var defBox = doc.createElement("div");
      defBox.className = "wsv-term-pop-def";
      while (bodyClone.firstChild) defBox.appendChild(bodyClone.firstChild);
      var svgWrap = doc.createElement("div");
      svgWrap.className = "wsv-term-mini-svg";
      svgWrap.appendChild(miniSvg);
      grid.appendChild(defBox);
      grid.appendChild(svgWrap);
      frag.appendChild(grid);
    } else if (bodyClone.childNodes.length) {
      var defOnly = doc.createElement("div");
      defOnly.className = "wsv-term-pop-def";
      while (bodyClone.firstChild) defOnly.appendChild(bodyClone.firstChild);
      frag.appendChild(defOnly);
    }

    if (!isInline) {
      var hint = doc.createElement("div");
      hint.className = "wsv-term-pop-hint";
      hint.textContent = pinned ? viewT("js.wb.view.term.hint.pinned") : viewT("js.wb.view.term.hint.hover");
      frag.appendChild(hint);
    }
    return frag;
  }

  function closeTermPopover() {
    clearTermTimers();
    termState.anchorEl = null;
    termState.pinned = false;
    viewEl.querySelectorAll(".wsv-term-chip").forEach(function (c) {
      c.setAttribute("data-open", "false");
      c.setAttribute("data-pinned", "false");
      c.setAttribute("aria-expanded", "false");
    });
    viewEl.querySelectorAll(".wsv-term-inline-card").forEach(function (card) {
      if (card.parentNode) card.parentNode.removeChild(card);
    });
    if (termPopoverEl) {
      termPopoverEl.setAttribute("data-visible", "false");
      termPopoverEl.hidden = true;
    }
  }

  function positionTermPopover(chipEl: HTMLElement) {
    if (!termPopoverEl || termPopoverEl.hidden || !chipEl) return;
    var hostRect = viewEl.getBoundingClientRect();
    var chipRect = chipEl.getBoundingClientRect();
    var hostW = viewEl.clientWidth || hostRect.width || 370;
    var popW = Math.min(370, Math.max(240, hostW - 16));
    termPopoverEl.style.width = Math.round(popW) + "px";

    var left = chipRect.left - hostRect.left + chipRect.width / 2 - popW / 2;
    left = Math.max(4, Math.min(Math.max(4, hostW - popW - 4), left));

    var popH = termPopoverEl.offsetHeight || 120;
    var top = chipRect.bottom - hostRect.top + 6;
    var vpBottom = Math.min(hostRect.bottom, global.innerHeight || hostRect.bottom);
    if ((chipRect.bottom + 6 + popH > vpBottom) && (chipRect.top - hostRect.top > popH + 10)) {
      top = chipRect.top - hostRect.top - popH - 6;
    }
    termPopoverEl.style.left = Math.round(left) + "px";
    termPopoverEl.style.top = Math.round(Math.max(4, top)) + "px";
  }

  function openTermForChip(chipEl: TermChipElement, pinned: boolean) {
    var termData = chipEl && chipEl.__wsvTermData;
    if (!termData) return;
    clearTermTimers();
    termState.anchorEl = chipEl;
    termState.pinned = !!pinned;

    viewEl.querySelectorAll(".wsv-term-chip").forEach(function (c) {
      var match = c === chipEl;
      c.setAttribute("data-open", match ? "true" : "false");
      c.setAttribute("data-pinned", match && termState.pinned ? "true" : "false");
      c.setAttribute("aria-expanded", match ? "true" : "false");
    });
    viewEl.querySelectorAll(".wsv-term-inline-card").forEach(function (card) {
      if (card.parentNode) card.parentNode.removeChild(card);
    });

    if (isTermNarrow()) {
      if (termPopoverEl) {
        termPopoverEl.setAttribute("data-visible", "false");
        termPopoverEl.hidden = true;
      }
      var inlineCard = doc.createElement("div");
      inlineCard.className = "wsv-term-inline-card " + toneClass(termData.tone, "blue");
      inlineCard.setAttribute("role", "region");
      inlineCard.setAttribute("aria-label", termData.title || viewT("js.wb.view.term.dialog"));
      inlineCard.appendChild(buildTermCardContent(termData, true, true));

      var liHost = chipEl.closest && chipEl.closest("li");
      if (liHost) {
        liHost.appendChild(inlineCard);
      } else {
        var pHost = chipEl.closest && chipEl.closest("p");
        if (pHost && pHost.parentNode) {
          pHost.parentNode.insertBefore(inlineCard, pHost.nextSibling);
        } else {
          var blkHost = (chipEl.closest && chipEl.closest(".wsv-beat-block, .wsv-beat-prose-box")) || chipEl.parentElement;
          if (blkHost) blkHost.appendChild(inlineCard);
        }
      }
      hydrateViewMath(inlineCard);
      return;
    }

    if (!termPopoverEl) return;
    termPopoverEl.className = "wsv-term-popover " + toneClass(termData.tone, "blue");
    termPopoverEl.innerHTML = "";
    termPopoverEl.appendChild(buildTermCardContent(termData, termState.pinned, false));
    termPopoverEl.setAttribute("data-visible", "false");
    termPopoverEl.hidden = false;
    hydrateViewMath(termPopoverEl);
    positionTermPopover(chipEl);

    global.requestAnimationFrame(function () {
      if (termPopoverEl && !termPopoverEl.hidden && termState.anchorEl === chipEl) {
        positionTermPopover(chipEl);
        termPopoverEl.setAttribute("data-visible", "true");
      }
    });
  }

  function scheduleTermHoverClose() {
    if (termState.pinned) return;
    if (termHoverOpenTimer) { global.clearTimeout(termHoverOpenTimer); termHoverOpenTimer = null; }
    if (termHoverCloseTimer) global.clearTimeout(termHoverCloseTimer);
    termHoverCloseTimer = global.setTimeout(function () {
      termHoverCloseTimer = null;
      if (!termState.pinned) closeTermPopover();
    }, HOVER_CLOSE_MS);
  }

  function attachTermInteractions() {
    if (termPopoverEl) return;
    termPopoverEl = doc.createElement("div");
    termPopoverEl.className = "wsv-term-popover";
    termPopoverEl.setAttribute("role", "dialog");
    termPopoverEl.setAttribute("aria-label", viewT("js.wb.view.term.dialog"));
    termPopoverEl.hidden = true;
    viewEl.appendChild(termPopoverEl);

    termPopoverEl.addEventListener("mouseenter", function () {
      if (termHoverCloseTimer) { global.clearTimeout(termHoverCloseTimer); termHoverCloseTimer = null; }
    });
    termPopoverEl.addEventListener("mouseleave", function () {
      scheduleTermHoverClose();
    });
    termPopoverEl.addEventListener("click", function (ev) {
      if ((ev.target as Element | null)?.closest?.("[data-term-close]")) {
        ev.stopPropagation();
        closeTermPopover();
        return;
      }
      ev.stopPropagation();
    });

    viewEl.addEventListener("mouseover", function (ev) {
      if (isTermNarrow()) return;
      const chip = (ev.target as Element | null)?.closest?.<TermChipElement>(".wsv-term-chip");
      if (!chip || !viewEl.contains(chip)) return;
      if (termHoverCloseTimer) { global.clearTimeout(termHoverCloseTimer); termHoverCloseTimer = null; }
      if (termState.pinned && termState.anchorEl !== chip) return;
      if (termState.anchorEl === chip) return;
      if (termHoverOpenTimer) global.clearTimeout(termHoverOpenTimer);
      termHoverOpenTimer = global.setTimeout(function () {
        termHoverOpenTimer = null;
        if (chip.isConnected && !isTermNarrow()) openTermForChip(chip, false);
      }, HOVER_OPEN_MS);
    });

    viewEl.addEventListener("mouseout", function (ev) {
      if (isTermNarrow()) return;
      var chip = (ev.target as Element | null)?.closest?.<TermChipElement>(".wsv-term-chip");
      if (!chip || !viewEl.contains(chip)) return;
      var toEl = ev.relatedTarget as Node | null;
      if (toEl && (chip.contains(toEl) || (termPopoverEl && termPopoverEl.contains(toEl)))) return;
      scheduleTermHoverClose();
    });

    viewEl.addEventListener("click", function (ev) {
      if ((ev.target as Element | null)?.closest?.("[data-term-close]")) {
        ev.stopPropagation();
        closeTermPopover();
        return;
      }
      var chip = (ev.target as Element | null)?.closest?.<TermChipElement>(".wsv-term-chip");
      if (!chip || !viewEl.contains(chip)) return;
      ev.stopPropagation();
      clearTermTimers();
      var sameChip = termState.anchorEl === chip;
      if (isTermNarrow()) {
        if (sameChip) closeTermPopover();
        else openTermForChip(chip, true);
        return;
      }
      if (sameChip && termState.pinned) {
        closeTermPopover();
      } else {
        openTermForChip(chip, true);
      }
    });

    if (typeof ResizeObserver !== "undefined") {
      var lastNarrow = isTermNarrow();
      var termRo = new ResizeObserver(function () {
        var nowNarrow = isTermNarrow();
        if (termState.anchorEl) {
          if (nowNarrow !== lastNarrow) closeTermPopover();
          else if (!nowNarrow && termPopoverEl && !termPopoverEl.hidden) positionTermPopover(termState.anchorEl);
        }
        lastNarrow = nowNarrow;
      });
      termRo.observe(viewEl);
      cleanups.push(function () { termRo.disconnect(); });
    }
    cleanups.push(clearTermTimers);
    function onDocClick(ev: MouseEvent) {
      if (!termState.anchorEl) return;
      var target = ev.target as Element | null;
      var inside = target?.closest?.(".wsv-term-chip, .wsv-term-popover, .wsv-term-inline-card");
      if (!inside) closeTermPopover();
    }
    function onDocKey(ev: KeyboardEvent) {
      if (ev.key === "Escape" && termState.anchorEl) {
        ev.preventDefault();
        closeTermPopover();
      }
    }
    doc.addEventListener("click", onDocClick);
    doc.addEventListener("keydown", onDocKey);
    cleanups.push(function () {
      closeTermPopover();
      doc.removeEventListener("click", onDocClick);
      doc.removeEventListener("keydown", onDocKey);
    });
  }

  return {
    state: termState,
    get popoverEl() { return termPopoverEl; },
    attachTermInteractions, clearTermTimers, closeTermPopover,
    openTermForChip, positionTermPopover, isTermNarrow
  };
}
