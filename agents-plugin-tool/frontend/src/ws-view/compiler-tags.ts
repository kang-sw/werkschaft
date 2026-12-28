import { evalExpr } from "./dsl.ts";
import { normalizeTone, toneClass } from "./sanitize.ts";
import { viewT } from "./i18n-theme.ts";
import { buildInteractiveCanvas } from "./canvas.ts";
import { mountChart } from "./compiler-helpers.ts";
import type { CompiledNode, CompilerRuntime, TabButtonEntry } from "./compiler-helpers.ts";
import type { TermChipElement } from "./types.ts";

function compileEditorialTag(rt: CompilerRuntime, tag: string, el: Element): CompiledNode | undefined {
  const { doc, global, mountTarget, viewEl, prep, stepStack, termController } = rt;

  if (tag === "v:article") {
    let art = doc.createElement("article");
    art.className = "wsv-art-root";
    let eyebrow = el.getAttribute("eyebrow");
    let artTitle = el.getAttribute("title");
    let subtitle = el.getAttribute("subtitle");
    let header = null;
    if (eyebrow || artTitle || subtitle) {
      header = doc.createElement("header");
      header.className = "wsv-art-header";
      if (eyebrow) {
        let eb = doc.createElement("span");
        eb.className = "wsv-art-eyebrow";
        eb.textContent = eyebrow;
        header.appendChild(eb);
      }
      if (artTitle) {
        let h1 = doc.createElement("h1");
        h1.className = "wsv-art-h1";
        h1.textContent = artTitle;
        header.appendChild(h1);
      }
      if (subtitle) {
        let sub = doc.createElement("p");
        sub.className = "wsv-art-subtitle";
        sub.textContent = subtitle;
        header.appendChild(sub);
      }
      art.appendChild(header);
    }

    let beatsStack = doc.createElement("div");
    beatsStack.className = "wsv-beats-stack";
    rt.compileEditorialChildren(el, beatsStack, false);
    art.appendChild(beatsStack);
    rt.recordLocator(el, art, header || art, beatsStack);

    return art;
  }

  if (tag === "v:beat") {
    let sec = doc.createElement("section");
    sec.className = "wsv-beat-section";
    let beatId = el.getAttribute("id");
    if (beatId && /^[a-zA-Z0-9_-]+$/.test(beatId)) sec.id = beatId;
    let bNum = el.getAttribute("num");
    let bTitle = el.getAttribute("title");
    let bHead = null;
    if (bNum || bTitle) {
      bHead = doc.createElement("div");
      bHead.className = "wsv-beat-head";
      if (bNum) {
        let nEl = doc.createElement("span");
        nEl.className = "wsv-beat-num";
        nEl.textContent = bNum;
        bHead.appendChild(nEl);
      }
      if (bTitle) {
        let tEl = doc.createElement("h2");
        tEl.className = "wsv-beat-title";
        tEl.textContent = bTitle;
        bHead.appendChild(tEl);
      }
      sec.appendChild(bHead);
    }
    rt.compileEditorialChildren(el, sec, true);
    rt.recordLocator(el, sec, bHead || sec, sec);
    return sec;
  }

  if (tag === "v:lead") {
    let leadP = doc.createElement("p");
    leadP.className = "wsv-beat-lead";
    let tmpLead = doc.createElement("div");
    rt.compileChildren(el, tmpLead);
    let leadChildren = Array.from(tmpLead.childNodes);
    let meaningful = leadChildren.filter(function (n) {
      return n.nodeType !== 3 || (n.textContent && n.textContent.trim());
    });
    if (meaningful.length === 1 && meaningful[0]!.nodeType === 1 && (meaningful[0] as Element).tagName === "P") {
      while (meaningful[0]!.firstChild) leadP.appendChild(meaningful[0]!.firstChild!);
    } else {
      let pIdx = 0;
      leadChildren.forEach(function (n) {
        if (n.nodeType === 1 && (n as Element).tagName === "P") {
          if (pIdx > 0) leadP.appendChild(doc.createElement("br"));
          while (n.firstChild) leadP.appendChild(n.firstChild);
          pIdx++;
        } else {
          leadP.appendChild(n);
        }
      });
    }
    return leadP;
  }

  if (tag === "v:steps") {
    let stepsEl = doc.createElement("div");
    stepsEl.className = "wsv-steps wsv-beats-stack";
    stepStack.push({ count: 0 });
    rt.compileChildren(el, stepsEl);
    stepStack.pop();
    return stepsEl;
  }

  if (tag === "v:step") {
    let stepCtx = stepStack.length ? stepStack[stepStack.length - 1] : null;
    if (stepCtx) stepCtx.count++;
    let sNum = el.getAttribute("num");
    if (!sNum && stepCtx) {
      sNum = stepCtx.count < 10 ? "0" + stepCtx.count : String(stepCtx.count);
    }
    let sTone = normalizeTone(el.getAttribute("tone"), "blue");
    let stepSec = doc.createElement("section");
    stepSec.className = "wsv-step wsv-beat-section " + toneClass(sTone, "blue");
    let stepId = el.getAttribute("id");
    if (stepId && /^[a-zA-Z0-9_-]+$/.test(stepId)) stepSec.id = stepId;
    let sTitle = el.getAttribute("title");
    let sHead = null;
    if (sNum || sTitle) {
      sHead = doc.createElement("div");
      sHead.className = "wsv-beat-head";
      if (sNum) {
        let snEl = doc.createElement("span");
        snEl.className = "wsv-beat-num";
        snEl.textContent = sNum;
        sHead.appendChild(snEl);
      }
      if (sTitle) {
        let stEl = doc.createElement("h2");
        stEl.className = "wsv-beat-title";
        stEl.textContent = sTitle;
        sHead.appendChild(stEl);
      }
      stepSec.appendChild(sHead);
    }
    rt.compileEditorialChildren(el, stepSec, true);
    rt.recordLocator(el, stepSec, sHead || stepSec, stepSec);
    return stepSec;
  }

  if (tag === "v:em") {
    let emTone = normalizeTone(el.getAttribute("tone"), "blue");
    if (emTone === "default") emTone = "blue";
    let emSpan = doc.createElement("span");
    emSpan.className = "wsv-em wsv-em-" + emTone;
    rt.compileChildren(el, emSpan);
    return emSpan;
  }

  if (tag === "v:term") {
    rt.hasTerms = true;
    if (viewEl.isConnected) termController.attachTermInteractions();
    let termTone = normalizeTone(el.getAttribute("tone"), "blue");
    let label = el.getAttribute("label") || el.getAttribute("title") || "";
    let termTitle = el.getAttribute("title") || label;
    let termTag = el.getAttribute("tag") || "";
    let termFormula = el.getAttribute("formula") || "";

    let bodyTemplate = doc.createElement("div");
    rt.svgContextDepth++;
    let termIdx = parseInt(el.getAttribute("data-wsv-term-idx") || "", 10);
    if (Object.prototype.hasOwnProperty.call(prep.termBodies, termIdx)) {
      rt.compileHtmlFragment(prep.termBodies[termIdx]!, bodyTemplate);
    } else {
      rt.compileChildren(el, bodyTemplate);
    }
    rt.svgContextDepth--;

    let chipBtn: HTMLButtonElement & TermChipElement = doc.createElement("button");
    chipBtn.type = "button";
    chipBtn.className = "wsv-term-chip " + toneClass(termTone, "blue");
    chipBtn.setAttribute("aria-haspopup", "dialog");
    chipBtn.setAttribute("aria-expanded", "false");
    chipBtn.setAttribute("data-open", "false");
    chipBtn.setAttribute("data-pinned", "false");

    let chipDot = doc.createElement("i");
    chipDot.className = "wsv-term-chip-dot";
    chipDot.setAttribute("aria-hidden", "true");
    let chipLbl = doc.createElement("span");
    chipLbl.textContent = label || termTitle;
    chipBtn.appendChild(chipDot);
    chipBtn.appendChild(chipLbl);

    chipBtn.__wsvTermData = {
      tone: termTone,
      title: termTitle,
      tag: termTag,
      formula: termFormula,
      bodyTemplate: bodyTemplate
    };
    return chipBtn;
  }

  if (tag === "v:deep") {
    let deepTone = normalizeTone(el.getAttribute("tone"), "blue");
    let initOpen = el.hasAttribute("open") && el.getAttribute("open") !== "false";
    let rail = doc.createElement("div");
    rail.className = "wsv-deep-rail " + toneClass(deepTone, "blue");
    rail.setAttribute("data-open", initOpen ? "true" : "false");

    let trigBtn = doc.createElement("button");
    trigBtn.type = "button";
    trigBtn.className = "wsv-deep-trigger";
    trigBtn.setAttribute("aria-expanded", initOpen ? "true" : "false");

    let trigLeft = doc.createElement("span");
    trigLeft.className = "wsv-deep-trigger-left";
    let caret = doc.createElement("span");
    caret.className = "wsv-deep-caret";
    caret.setAttribute("aria-hidden", "true");
    caret.textContent = "▸";
    let lblSpan = doc.createElement("span");
    lblSpan.className = "wsv-deep-label";
    let prefix = viewT("js.wb.view.deep.prefix");
    let rawSum = (el.getAttribute("summary") || "").trim();
    lblSpan.textContent = rawSum ? el.getAttribute("summary")! : prefix;
    trigLeft.appendChild(caret);
    trigLeft.appendChild(lblSpan);
    trigBtn.appendChild(trigLeft);

    let deepBadge = el.getAttribute("badge");
    if (deepBadge) {
      let dbSpan = doc.createElement("span");
      dbSpan.className = "wsv-deep-badge";
      dbSpan.textContent = deepBadge;
      trigBtn.appendChild(dbSpan);
    }
    rail.appendChild(trigBtn);

    let deepPanel = doc.createElement("div");
    deepPanel.className = "wsv-deep-panel";
    let deepClip = doc.createElement("div");
    deepClip.className = "wsv-deep-clip";
    let deepBody = doc.createElement("div");
    deepBody.className = "wsv-deep-body";
    rt.compileChildren(el, deepBody, "prose");
    deepClip.appendChild(deepBody);
    deepPanel.appendChild(deepClip);
    rail.appendChild(deepPanel);

    let open = initOpen;
    trigBtn.addEventListener("click", function () {
      open = !open;
      rail.setAttribute("data-open", open ? "true" : "false");
      trigBtn.setAttribute("aria-expanded", open ? "true" : "false");
      if (open) rt.hydrateViewMath(rail);
      if (global.wbPanelDiff && global.wbPanelDiff.relayout) global.wbPanelDiff.relayout(mountTarget);
    });
    deepPanel.addEventListener("transitionend", function (ev) {
      if (ev.target === deepPanel && global.wbPanelDiff && global.wbPanelDiff.relayout) {
        global.wbPanelDiff.relayout(mountTarget);
      }
    });
    return rail;
  }

  return undefined;
}

function compileLayoutTag(rt: CompilerRuntime, tag: string, el: Element): CompiledNode | undefined {
  const { doc } = rt;

  if (tag === "v:compare") {
    let cmp = doc.createElement("div");
    let cmpCols = (el.getAttribute("cols") || "1:1").trim();
    cmp.className = "wsv-compare-grid";
    if (cmpCols && cmpCols !== "1:1" && /^[1-9]:[1-9]$/.test(cmpCols)) {
      cmp.className += " wsv-compare-" + cmpCols.replace(":", "-");
    }
    rt.compileChildren(el, cmp);
    return cmp;
  }

  if (tag === "v:figure") {
    let figTone = normalizeTone(el.getAttribute("tone"), "default");
    let fig = doc.createElement("figure");
    fig.className = "wsv-figure " + toneClass(figTone, "default");
    let figTitle = el.getAttribute("title");
    if (figTitle) {
      let fHead = doc.createElement("div");
      fHead.className = "wsv-figure-head";
      let fTitle = doc.createElement("div");
      fTitle.className = "wsv-figure-title";
      fTitle.textContent = figTitle;
      fHead.appendChild(fTitle);
      fig.appendChild(fHead);
    }
    let fBody = doc.createElement("div");
    fBody.className = "wsv-figure-body";
    rt.svgContextDepth++;
    rt.compileChildren(el, fBody, "figure");
    rt.svgContextDepth--;
    fig.appendChild(fBody);
    let figCaption = el.getAttribute("caption");
    if (figCaption) {
      let fCap = doc.createElement("figcaption");
      fCap.className = "wsv-figure-caption";
      fCap.textContent = figCaption;
      fig.appendChild(fCap);
    }
    return fig;
  }

  if (tag === "v:metric") {
    let metTone = normalizeTone(el.getAttribute("tone"), "muted");
    let met = doc.createElement("div");
    met.className = "wsv-metric " + toneClass(metTone, "muted");
    let metLabel = el.getAttribute("label");
    if (metLabel) {
      let ml = doc.createElement("div");
      ml.className = "wsv-metric-label";
      ml.textContent = metLabel;
      met.appendChild(ml);
    }
    let valRow = doc.createElement("div");
    valRow.className = "wsv-metric-val-row";
    let valEl = doc.createElement("span");
    valEl.className = "wsv-metric-value";
    let metVal = el.getAttribute("value");
    if (metVal !== null) valEl.textContent = metVal;
    else rt.compileChildren(el, valEl);
    valRow.appendChild(valEl);
    let metUnit = el.getAttribute("unit");
    if (metUnit) {
      let mu = doc.createElement("span");
      mu.className = "wsv-metric-unit";
      mu.textContent = metUnit;
      valRow.appendChild(mu);
    }
    let metDelta = el.getAttribute("delta");
    if (metDelta) {
      let md = doc.createElement("span");
      md.className = "wsv-metric-delta";
      md.textContent = metDelta;
      valRow.appendChild(md);
    }
    met.appendChild(valRow);
    return met;
  }

  if (tag === "v:split") {
    let d = doc.createElement("div");
    d.className = "wsv-split wsv-split-" + (el.getAttribute("cols") || "1:1").replace(":", "-");
    rt.compileChildren(el, d);
    return d;
  }
  if (tag === "v:grid") {
    let g = doc.createElement("div");
    g.className = "wsv-grid wsv-grid-" + (el.getAttribute("cols") || "2");
    rt.compileChildren(el, g);
    return g;
  }
  if (tag === "v:stack" || tag === "v:row") {
    let box = doc.createElement("div");
    box.className = tag === "v:stack" ? "wsv-stack" : "wsv-row";
    let align = el.getAttribute("align");
    if (align === "between") box.className += " wsv-row-between";
    if (align === "end") box.className += " wsv-row-end";
    rt.compileChildren(el, box);
    return box;
  }

  return undefined;
}

function compileInteractiveTag(rt: CompilerRuntime, tag: string, el: Element): CompiledNode | null | undefined {
  const {
    doc, global, mountTarget, viewSeq, prep, state, continuity, termController,
    tabGroupMeta, watchers, popovers, mermaidControllers, chartControllers,
    cleanups, hasDiff, nodeToLoc, locatorMap, containerBodyMap, diffDelContainers
  } = rt;

  if (tag === "v:tabs") {
    let sk = el.getAttribute("state") || "tab";
    let groupId = "wsv-t-" + viewSeq + "-" + (++rt.tabGroupSeq);
    let wrap = doc.createElement("div");
    wrap.className = "wsv-tabs-wrap";
    let bar = doc.createElement("div");
    bar.className = "wsv-tabs";
    bar.setAttribute("role", "tablist");
    wrap.appendChild(bar);
    let buttons: TabButtonEntry[] = [];
    let inlinePanels: HTMLDivElement[] = [];
    Array.from(el.children).filter(function (c) { return c.tagName.toLowerCase() === "v:tab"; }).forEach(function (tabSrc, idx) {
      const explicit = tabSrc.getAttribute("value"), label = tabSrc.getAttribute("label");
      const val = explicit || String(idx);
      const choice = explicit ? "value:" + explicit : label ? "label:" + label : "";
      continuity.tab(sk, choice, val);
      if (state[sk] === undefined && idx === 0) state[sk] = val;
      let tabId = groupId + "-tab-" + idx;
      let btn = doc.createElement("button");
      btn.type = "button";
      btn.className = "wsv-tab";
      btn.setAttribute("id", tabId);
      btn.setAttribute("role", "tab");
      btn.textContent = tabSrc.getAttribute("label") || val;
      btn.addEventListener("click", function () { state[sk] = val; continuity.choose("tab", sk, choice); rt.sync(); });
      btn.addEventListener("keydown", function (event) {
        const ev = event as KeyboardEvent;
        if (ev.altKey || ev.ctrlKey || ev.metaKey || !buttons.length) return;
        let nextIdx = -1;
        if (ev.key === "ArrowRight") nextIdx = (idx + 1) % buttons.length;
        else if (ev.key === "ArrowLeft") nextIdx = (idx - 1 + buttons.length) % buttons.length;
        else if (ev.key === "Home") nextIdx = 0;
        else if (ev.key === "End") nextIdx = buttons.length - 1;
        if (nextIdx < 0) return;
        ev.preventDefault();
        const target = buttons[nextIdx]!;
        (target.btn as HTMLElement & { focus?: () => void }).focus?.();
        (target.btn as HTMLElement & { scrollIntoView?: (opts?: ScrollIntoViewOptions) => void }).scrollIntoView?.({ block: "nearest", inline: "nearest" });
        state[sk] = target.val;
        continuity.choose("tab", sk, target.choice);
        rt.sync();
      });
      bar.appendChild(btn);
      let tabLoc = hasDiff ? nodeToLoc!.get(tabSrc) : undefined;
      let panel: HTMLDivElement | null = null;
      if (tabSrc.innerHTML.trim() || (tabLoc && diffDelContainers!.has(tabLoc))) {
        let panelId = groupId + "-panel-" + idx;
        panel = doc.createElement("div");
        panel.className = "wsv-tab-panel";
        panel.setAttribute("id", panelId);
        panel.setAttribute("role", "tabpanel");
        panel.setAttribute("aria-labelledby", tabId);
        btn.setAttribute("aria-controls", panelId);
        rt.compileChildren(tabSrc, panel, "prose");
        wrap.appendChild(panel);
        inlinePanels.push(panel);
      }
      if (hasDiff && tabLoc !== undefined) {
        let tabTarget = panel || wrap;
        locatorMap!.set(tabLoc, tabTarget);
        containerBodyMap!.set(tabLoc, { host: tabTarget, block: tabTarget });
      }
      buttons.push({ btn, val, choice, panel });
    });
    watchers.push(function () {
      let anyActive = false;
      let anyInlineVisible = false;
      buttons.forEach(function (entry) {
        const active = String(state[sk] || "") === entry.val;
        if (active) anyActive = true;
        entry.btn.setAttribute("data-ws-active", active ? "true" : "false");
        entry.btn.setAttribute("aria-selected", active ? "true" : "false");
        entry.btn.setAttribute("tabindex", active ? "0" : "-1");
        if (entry.panel) {
          entry.panel.hidden = !active;
          if (active) anyInlineVisible = true;
        }
      });
      if (!anyActive && buttons.length) buttons[0]!.btn.setAttribute("tabindex", "0");
      wrap.classList.toggle("wsv-tabs-attached", anyInlineVisible);
    });
    tabGroupMeta.set(wrap, { stateKey: sk, groupId, buttons, inlinePanels });
    rt.recordLocator(el, wrap, bar, wrap);
    return wrap;
  }
  if (tag === "v:card") {
    let card = doc.createElement("div");
    let tone = el.getAttribute("tone") || "default";
    card.className = "wsv-card " + toneClass(tone);
    if (rt.bindInteractiveAttrs(el, card)) card.classList.add("wsv-interactive");
    let title = el.getAttribute("title"), subtitle = el.getAttribute("subtitle"), badge = el.getAttribute("badge");
    if (title || subtitle || badge) {
      let head = doc.createElement("div"); head.className = "wsv-card-head";
      let titles = doc.createElement("div"); titles.className = "wsv-card-titles";
      if (title) { let h = doc.createElement("div"); h.className = "wsv-card-title"; h.textContent = title; titles.appendChild(h); }
      if (subtitle) { let sub = doc.createElement("div"); sub.className = "wsv-card-sub"; sub.textContent = subtitle; titles.appendChild(sub); }
      head.appendChild(titles);
      if (badge) { let b = doc.createElement("span"); b.className = "wsv-badge " + toneClass(el.getAttribute("badge-tone") || tone); b.textContent = badge; head.appendChild(b); }
      card.appendChild(head);
    }
    let body = doc.createElement("div"); body.className = "wsv-card-body";
    rt.compileChildren(el, body, "prose");
    if (body.childNodes.length) card.appendChild(body);
    return card;
  }
  if (tag === "v:callout") {
    let co = doc.createElement("div");
    co.className = "wsv-callout " + toneClass(el.getAttribute("tone") || "blue");
    if (el.getAttribute("title")) { let cth = doc.createElement("div"); cth.className = "wsv-callout-title"; cth.textContent = el.getAttribute("title"); co.appendChild(cth); }
    let cbody = doc.createElement("div"); rt.compileChildren(el, cbody); co.appendChild(cbody);
    return co;
  }
  if (tag === "v:badge") {
    let bd = doc.createElement("span");
    bd.className = "wsv-badge " + toneClass(el.getAttribute("tone") || "default");
    if (el.hasAttribute("dot")) { let dot = doc.createElement("span"); dot.className = "wsv-badge-dot"; bd.appendChild(dot); }
    rt.compileChildren(el, bd);
    rt.bindInteractiveAttrs(el, bd);
    return bd;
  }
  if (tag === "v:kv") {
    let row = doc.createElement("div"); row.className = "wsv-kv";
    let kEl = doc.createElement("span"); kEl.className = "wsv-kv-k"; kEl.textContent = el.getAttribute("k") || el.getAttribute("label") || "";
    let vEl = doc.createElement("span"); vEl.className = "wsv-kv-v";
    if (el.hasAttribute("mono")) vEl.classList.add("wsv-mono");
    if (el.getAttribute("tone")) vEl.classList.add(toneClass(el.getAttribute("tone")));
    let vAttr = el.getAttribute("v") || el.getAttribute("value");
    if (vAttr) vEl.textContent = vAttr;
    else { rt.compileChildren(el, vEl); if (vEl.childNodes.length) row.classList.add("wsv-kv-block"); }
    row.appendChild(kEl); row.appendChild(vEl);
    return row;
  }
  if (tag === "v:trigger") {
    let trig = doc.createElement("button"); trig.type = "button";
    trig.className = "wsv-trigger wsv-var-" + (el.getAttribute("variant") || "subtle");
    rt.compileChildren(el, trig);
    rt.bindInteractiveAttrs(el, trig);
    return trig;
  }
  if (tag === "v:when") {
    let expr = el.getAttribute("expr") || "";
    let w = doc.createElement("div"); w.className = "wsv-when";
    rt.compileChildren(el, w, "prose");
    watchers.push(function () { w.hidden = !evalExpr(expr, state); });
    return w;
  }
  if (tag === "v:drawer") {
    let drExpr = el.getAttribute("when") || "";
    let dr = doc.createElement("div"); dr.className = "wsv-drawer"; dr.setAttribute("data-ws-open", "false");
    let clip = doc.createElement("div"); clip.className = "wsv-drawer-clip";
    let inner = doc.createElement("div"); inner.className = "wsv-drawer-inner";
    let dt = null;
    if (el.getAttribute("title")) { dt = doc.createElement("div"); dt.className = "wsv-drawer-title"; dt.textContent = el.getAttribute("title"); inner.appendChild(dt); }
    rt.compileChildren(el, inner, "prose"); clip.appendChild(inner); dr.appendChild(clip);
    watchers.push(function () { dr.setAttribute("data-ws-open", evalExpr(drExpr, state) ? "true" : "false"); });
    dr.addEventListener("transitionend", function (ev) {
      if (ev.target === dr && global.wbPanelDiff && global.wbPanelDiff.relayout) {
        global.wbPanelDiff.relayout(mountTarget);
      }
    });
    rt.recordLocator(el, dr, dt || dr, inner);
    return dr;
  }
  if (tag === "v:mermaid") {
    let idx = parseInt(el.getAttribute("data-wsv-mmd-idx") || "", 10);
    return prep.mmdBlocks[idx] ? buildInteractiveCanvas(prep.mmdBlocks[idx]!, {
      doc, global, state, continuity, cleanups, popovers, mermaidControllers, termController,
      compileHtmlFragment: rt.compileHtmlFragment, hydrateViewMath: rt.hydrateViewMath
    }) : null;
  }
  if (tag === "v:chart") {
    // The JSON body never reaches the HTML parser; an index-less chart is unclosed.
    const chartIdx = parseInt(el.getAttribute("data-wsv-chart-idx") || "", 10);
    const extracted = prep.chartBlocks[chartIdx];
    const block = extracted || { attrs: { title: el.getAttribute("title") || "" }, source: el.textContent || "" };
    const ordinal = extracted ? chartIdx + 1 : prep.chartBlocks.length + 1;
    const chart = mountChart(doc, global, block, viewSeq, ordinal);
    chartControllers.push(chart);
    cleanups.push(function () { chart.destroy(); });
    rt.recordLocator(el, chart.el);
    return chart.el;
  }

  return undefined;
}

export function compileTagElement(rt: CompilerRuntime, tag: string, el: Element): CompiledNode | null | undefined {
  const editorial = compileEditorialTag(rt, tag, el);
  if (editorial !== undefined) return editorial;
  const layout = compileLayoutTag(rt, tag, el);
  if (layout !== undefined) return layout;
  return compileInteractiveTag(rt, tag, el);
}
