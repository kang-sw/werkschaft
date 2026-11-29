// --- Home onboarding: Guide chapters ---------------------------------------------
// The Home card's Guide chapters fold the landing's server-rendered "Getting
// started" steps (#guide .dguide li.dstep) into three chapters: workspaces and
// sessions, the whiteboard and answers, files and settings. A chapter copies
// its steps' title, text, and figure with both theme screenshots (the theme
// CSS shows one, and only that lazy image loads, once its chapter shows), keeping
// each step's number from the whole guide. A step no chapter names joins the
// last chapter, so the card never drops one. The landing's own article stays
// in the DOM, hidden while the card shows.
(function () {
  "use strict";
  var NS = window.WsOnboarding = window.WsOnboarding || {};
  var CHAPTERS = [
    { id: "guide-sessions", label: "js.onboarding.toc.g_sessions", lead: "js.onboarding.guide.sessions_lead", steps: ["open", "workspace", "new"] },
    { id: "guide-board", label: "js.onboarding.toc.g_board", lead: "js.onboarding.guide.board_lead", steps: ["ask", "board", "answer"] },
    { id: "guide-files", label: "js.onboarding.toc.g_files", lead: "js.onboarding.guide.files_lead", steps: ["files", "settings"] }
  ];

  // steps reads the source article's steps in order: [{id, n, node}].
  function steps(article) {
    var out = [];
    if (!article || typeof article.querySelectorAll !== "function") return out;
    var lis = article.querySelectorAll("li.dstep[data-step]");
    for (var i = 0; i < lis.length; i++) out.push({ id: lis[i].getAttribute("data-step"), n: i + 1, node: lis[i] });
    return out;
  }
  // assign maps each chapter to its steps in guide order; a step no chapter
  // names goes to the last chapter.
  function assign(list) {
    var out = CHAPTERS.map(function () { return []; });
    list.forEach(function (s) {
      var at = out.length - 1;
      for (var c = 0; c < CHAPTERS.length; c++) if (CHAPTERS[c].steps.indexOf(s.id) >= 0) { at = c; break; }
      out[at].push(s);
    });
    return out;
  }
  // figure copies a step's figure. Each screenshot is a new image whose
  // loading="lazy" is set before its source: a cloned image takes the
  // server's src first and starts loading at once, which would fetch the
  // hidden theme's screenshot as well.
  var IMG_ATTRS = ["class", "width", "height", "alt", "decoding", "sizes", "srcset", "src"];
  function figure(ctx, src) {
    var fig = src.cloneNode(false), kids = src.children || [];
    for (var i = 0; i < kids.length; i++) {
      var k = kids[i];
      if (String(k.tagName).toUpperCase() !== "IMG") { fig.appendChild(k.cloneNode(true)); continue; }
      var img = ctx.el("img");
      img.setAttribute("loading", "lazy");
      IMG_ATTRS.forEach(function (a) { var v = k.getAttribute(a); if (v != null) img.setAttribute(a, v); });
      fig.appendChild(img);
    }
    return fig;
  }
  function stepNode(ctx, s) {
    var el = ctx.el, src = s.node;
    var li = el("li", "wob-gstep");
    li.setAttribute("data-step", s.id);
    var n = el("span", "wob-gstep-n", String(s.n));
    n.setAttribute("aria-hidden", "true");
    li.appendChild(n);
    var body = el("div", "wob-gstep-body");
    var h = src.querySelector("h3");
    body.appendChild(el("h4", "wob-gstep-title", h ? h.textContent : ""));
    var p = src.querySelector("p");
    if (p) {
      var text = p.cloneNode(true);
      text.className = "wob-gstep-text";
      body.appendChild(text);
    }
    var fig = src.querySelector("figure");
    if (fig) body.appendChild(figure(ctx, fig));
    li.appendChild(body);
    return li;
  }

  function mount(ctx, host, index) {
    var t = ctx.t, el = ctx.el;
    var c = CHAPTERS[index] || CHAPTERS[0];
    var article = ctx.guideSource();
    var mine = assign(steps(article))[CHAPTERS.indexOf(c)] || [];
    var root = el("div", "wob-step wob-guide");
    root.setAttribute("data-onboarding-step", c.id);
    root.appendChild(el("h3", "wob-step-title", t(c.label)));
    root.appendChild(el("p", "wob-step-lead", t(c.lead)));
    var hint = article && article.querySelector("header p");
    if (hint && hint.textContent) root.appendChild(el("p", "wob-guide-hint", hint.textContent));
    if (!mine.length) {
      root.appendChild(el("p", "wob-note", t("js.onboarding.guide.missing")));
    } else {
      var ol = el("ol", "wob-gsteps");
      mine.forEach(function (s) { ol.appendChild(stepNode(ctx, s)); });
      root.appendChild(ol);
    }
    host.appendChild(root);
    return { dispose: function () { root.remove(); } };
  }

  NS.guide = { chapters: CHAPTERS, mount: mount, steps: steps, assign: assign };
})();
