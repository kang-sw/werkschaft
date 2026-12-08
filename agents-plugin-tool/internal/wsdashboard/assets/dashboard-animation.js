  // A shared clock keeps newly mounted spinners at the phase their predecessors
  // would have reached. Reading CSS duration here would force style resolution.
  var ANIMATION_PERIOD_MS = { thinking: 1000, tool: 1000, hbr: 1000, xring: 1000, spin: 750, tracker: 1000 };
  function animationPhaseOffset(seedKey, periodMs) {
    if (!seedKey) return 0;
    var hash = 2166136261;
    for (var i = 0; i < seedKey.length; i++) {
      hash ^= seedKey.charCodeAt(i);
      hash = Math.imul(hash, 16777619);
    }
    var stepMs = 125;
    if (periodMs >= stepMs && periodMs % stepMs === 0) return ((hash >>> 0) % (periodMs / stepMs)) * stepMs;
    return (hash >>> 0) % periodMs;
  }
  function animationTimelineNow() {
    if (doc.documentElement && doc.documentElement.hasAttribute("data-animation-paused")) return 0;
    var base = typeof performance !== "undefined" && typeof performance.timeOrigin === "number" ? performance.timeOrigin : 0;
    if (doc.timeline && typeof doc.timeline.currentTime === "number") return base + doc.timeline.currentTime;
    return typeof performance !== "undefined" && typeof performance.now === "function" ? base + performance.now() : Date.now();
  }
  function animationPhaseDelay(el, periodMs, seedKey, stateKey, force) {
    var stamp = stateKey + "|" + seedKey + "|" + periodMs;
    if (!force && el.wsAnimationStamp === stamp) return;
    var now = animationTimelineNow(), offset = animationPhaseOffset(seedKey, periodMs);
    var phase = ((now + offset) % periodMs + periodMs) % periodMs;
    if (stateKey === "spin") el.style.animationDelay = (-phase).toFixed(1) + "ms";
    else el.style.setProperty("--ws-phase", (-phase).toFixed(1) + "ms");
    el.wsAnimationStamp = stamp;
  }
  // Keep the active rects mounted when only a working state's color changes.
  function animationRingSvg(host, active) {
    var svg = host.querySelector(".ws-ring-svg"), ns = "http://www.w3.org/2000/svg";
    function rect(cls) {
      var el = doc.createElementNS(ns, "rect");
      el.setAttribute("class", cls);
      el.setAttribute("x", "0.75"); el.setAttribute("y", "0.75");
      el.setAttribute("width", "22.5"); el.setAttribute("height", "22.5");
      el.setAttribute("rx", "6.25"); el.setAttribute("pathLength", "80");
      return el;
    }
    if (!svg) {
      svg = doc.createElementNS(ns, "svg");
      svg.setAttribute("class", "ws-ring-svg");
      svg.setAttribute("viewBox", "0 0 24 24"); svg.setAttribute("aria-hidden", "true");
      svg.appendChild(rect("ws-ring-trk")); host.appendChild(svg);
    }
    function sweep(cls) {
      var mask = doc.createElement("span"), arc = doc.createElement("span");
      mask.className = "ws-ring-mask" + (cls === "ws-ring-permission" ? " ws-ring-permission-mask" : "");
      arc.className = cls;
      mask.setAttribute("aria-hidden", "true");
      mask.appendChild(arc); host.appendChild(mask);
      return arc;
    }
    if (!host.querySelector(".ws-ring-permission")) sweep("ws-ring-permission");
    ["ws-ring-tail", "ws-ring-head"].forEach(function (cls) {
      var el = host.querySelector("." + cls);
      if (active && !el) sweep(cls);
      else if (!active && el) el.parentNode.remove();
    });
  }

  function animationSeed(el, selector) {
    var owner = el.closest(selector);
    if (!owner) return "";
    return owner.getAttribute("data-xid") || owner.getAttribute("data-sid") || owner.getAttribute("data-rid") || owner.getAttribute("data-id") || owner.getAttribute("data-key") || owner.getAttribute("href") || "";
  }
  function syncSpinnerPhases(root) {
    if (!root || !root.querySelectorAll) return;
    function visit(selector, apply) {
      if (root.matches && root.matches(selector)) apply(root);
      root.querySelectorAll(selector).forEach(apply);
    }
    visit(".hb .hbr", function (el) {
      animationPhaseDelay(el, ANIMATION_PERIOD_MS.hbr, animationSeed(el, "[data-sid], [data-rid], [data-id], [data-key], a[href]"), "hbr");
    });
    visit(".hud-ring", function (el) {
      var owner = el.closest(".hud-node"), state = owner && owner.getAttribute("data-state");
      if (state === "thinking" || state === "tool") animationPhaseDelay(el, ANIMATION_PERIOD_MS[state], owner.getAttribute("data-id") || "", "ws-ring-chase");
    });
    visit(".xring", function (el) {
      var owner = el.closest(".xnode");
      if (owner && owner.getAttribute("data-st") === "running") animationPhaseDelay(el, ANIMATION_PERIOD_MS.xring, animationSeed(el, "[data-xid]"), "xring");
    });
    visit(".tk .tk-job-spin", function (el) {
      var owner = el.closest('[data-job-id]');
      animationPhaseDelay(el, ANIMATION_PERIOD_MS.tracker, owner ? owner.getAttribute('data-job-id') : '', 'tracker');
    });
    visit(".spin", function (el) {
      animationPhaseDelay(el, ANIMATION_PERIOD_MS.spin, animationSeed(el, "[data-key], [data-sid], [data-rid], [data-id], a[href]"), "spin");
    });
  }

  function animationSpinBlocks(host) {
    if (host === null) return;
    var el = host || doc.createElement("span");
    el.className = "ws-spin-blocks";
    el.setAttribute("aria-hidden", "true");
    for (var i = 0; i < 3; i++) el.appendChild(doc.createElement("i"));
    return el;
  }
