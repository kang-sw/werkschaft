// Draws a topic body's change marks as thin bars in the gutter left of its
// text column: green beside a new block, blue beside a rewritten one, and a
// short red tick where a block was deleted. The server leaves the marks in
// the body as comments (changes.go): <!--wbchg:new-->, <!--wbchg:mod-->, and
// <!--wbchg:del--> go before the block they mark, <!--wbchg:delafter--> after
// the last block. The bars live in a zero-height layer after the body, so the
// body's own layout and :first-child/:last-child rules stay as written.
function wbChangeMarks(body) {
  var marks = [], walk = document.createTreeWalker(body, NodeFilter.SHOW_COMMENT), c;
  while ((c = walk.nextNode())) if (c.data.indexOf("wbchg:") === 0) marks.push(c);
  return marks;
}

function wbChangeLayer(body) {
  var layer = body.nextElementSibling;
  return layer && layer.classList.contains("wb-chg-layer") ? layer : null;
}

function wbChangeMeasure(body) {
  if (!body || body.isConnected === false) return null;
  var marks = wbChangeMarks(body), layer = wbChangeLayer(body);
  if (!marks.length) return { remove: !!layer, layer: layer, w: -1, h: -1 };
  if (!layer) return { needsLayer: true, w: -1, h: -1 };
  var origin = layer.getBoundingClientRect(), box = body.getBoundingClientRect();
  var w = Math.round(box.width), h = Math.round(box.height);
  if (!box.width) return { empty: true, layer: layer, stale: body.classList.contains("chg-stale"), w: w, h: h };
  // 9px left of the text column; the body's padding is the gutter.
  var x = box.left + parseFloat((window.getComputedStyle || globalThis.getComputedStyle)(body).paddingLeft || "0") - 9 - origin.left;
  var bars = [];
  for (var i = 0; i < marks.length; i++) {
    var m = marks[i], kind = m.data.slice(6), el = kind === "delafter" ? m.previousElementSibling : m.nextElementSibling;
    if (!el) continue;
    var r = el.getBoundingClientRect();
    if (kind === "new" || kind === "mod") {
      // A list item's bar stops where its nested list starts: the nested
      // items carry their own marks.
      var bh = r.height, nested = el.querySelector(":scope > ul, :scope > ol");
      if (nested) bh = nested.getBoundingClientRect().top - r.top;
      if (bh > 0) bars.push({ kind: kind, top: r.top - origin.top, height: bh, wide: false });
    } else {
      bars.push({ kind: "del", top: (kind === "del" ? r.top : r.bottom) - origin.top - 1, height: 0, wide: true });
    }
  }
  return { layer: layer, boxLeft: box.left, originLeft: origin.left, x: x, stale: body.classList.contains("chg-stale"), bars: bars, w: w, h: h };
}

function wbChangeApply(body, plan) {
  if (!plan) return;
  var layer = plan.layer;
  function hideTip() {
    if (!layer || !layer.wbTip) return;
    layer.wbTip.hidden = true;
    if (layer.wbTip.wbBodyAgeEnd) layer.wbTip.wbBodyAgeEnd();
  }
  hideTip();
  if (plan.remove) { if (layer) layer.remove(); return; }
  if (!layer) return;
  // A body whose topic moved on after its edit (chg-stale) keeps its bars,
  // dimmed. Set here rather than in page.css because it is runtime state.
  layer.style.opacity = plan.stale ? ".35" : "";
  layer.textContent = "";
  if (plan.empty || !plan.bars) return;
  var x = plan.x, boxLeft = plan.boxLeft, originLeft = plan.originLeft;
  function bar(kind, top, height, wide) {
    var b = document.createElement("div");
    b.className = "wb-chg-bar " + kind;
    if (height) b.style.height = height + "px";
    // Keep the painted bar's resting geometry. A separate, stable hit box
    // grows neither on hover nor into the text column.
    var hit = document.createElement("div"), hitHeight = Math.max(12, height || 2), pad = (hitHeight - (height || 2)) / 2;
    hit.className = "wb-chg-hit";
    var paintedLeft = wide ? x - 3 : x;
    var hitLeft = wide ? Math.max(boxLeft - originLeft, x - 8) : x - 5;
    hit.style.left = hitLeft + "px";
    hit.style.top = (top - pad) + "px";
    hit.style.height = hitHeight + "px";
    hit.style.width = "12px";
    b.style.left = (paintedLeft - hitLeft) + "px";
    b.style.top = pad + "px";
    hit.appendChild(b);
    layer.appendChild(hit);
    hit.addEventListener("pointerenter", function () {
      hideTip();
      var tip = layer.wbTip;
      if (!tip) {
        tip = document.createElement("div");
        tip.className = "wb-chg-tip";
        tip.hidden = true;
        tip.setAttribute("role", "tooltip");
        tip.setAttribute("data-body-age", "");
        document.body.appendChild(tip);
        layer.wbTip = tip;
      }
      // Use the frame's validated metadata, never overall topic activity or
      // the parent document.
      var root = body.closest(".topic") || document;
      var source = root.querySelector(".tdoc[data-body-at], meta[name=wb-body-at]");
      var at = source ? source.getAttribute("data-body-at") : "";
      tip.setAttribute("data-body-at", at);
      window.wbBodyAgeHover(tip, function (value) {
        tip.textContent = value;
        tip.hidden = false;
        // Fixed overlay, clamped inside this document (including short opaque
        // frames). It never changes body height or asks the host to scroll.
        tip.style.left = "0px";
        tip.style.top = "0px";
        var r = hit.getBoundingClientRect(), tr = tip.getBoundingClientRect();
        tip.style.left = Math.max(0, Math.min(r.right + 6, window.innerWidth - tr.width)) + "px";
        tip.style.top = Math.max(0, Math.min(r.top, window.innerHeight - tr.height)) + "px";
      });
    });
    hit.addEventListener("pointerleave", hideTip);
  }
  for (var i = 0; i < plan.bars.length; i++) {
    var item = plan.bars[i];
    bar(item.kind, item.top, item.height, item.wide);
  }
}

function wbChangeBars(body) {
  var marks = wbChangeMarks(body), layer = wbChangeLayer(body);
  if (!marks.length) {
    wbChangeApply(body, { remove: !!layer, layer: layer });
    return null;
  }
  if (!layer) {
    layer = document.createElement("div");
    layer.className = "wb-chg-layer";
    body.parentNode.insertBefore(layer, body.nextSibling);
  }
  var plan = wbChangeMeasure(body);
  wbChangeApply(body, plan);
  return plan;
}

// wbWatchChanges keeps body's bars in step with its layout: a body that opens,
// resizes, or loads an image lays out again.
var wbChangeWatchSeq = 0;
function wbWatchChanges(body) {
  var initial = wbChangeBars(body);
  if (window.ResizeObserver) {
    var lastW = initial && typeof initial.w === "number" ? initial.w : -1;
    var lastH = initial && typeof initial.h === "number" ? initial.h : -1;
    var job = { owner: "wb-chg", key: "bars-" + (++wbChangeWatchSeq) };
    var fallbackQueued = false;
    function scheduleBars() {
      if (typeof window.wsReadPhase === "function" && typeof window.wsWritePhase === "function") {
        window.wsReadPhase(function () {
          if (body.isConnected === false) return;
          var plan = wbChangeMeasure(body);
          if (!plan) return;
          window.wsWritePhase(function () {
            if (body.isConnected === false) return;
            if (plan.needsLayer) {
              var layer = wbChangeLayer(body);
              if (!layer && body.parentNode) {
                layer = document.createElement("div");
                layer.className = "wb-chg-layer";
                body.parentNode.insertBefore(layer, body.nextSibling);
              }
              if (layer) scheduleBars();
              return;
            }
            wbChangeApply(body, plan);
          }, job);
        }, job);
        return;
      }
      if (fallbackQueued) return;
      fallbackQueued = true;
      var runFallback = function () {
        fallbackQueued = false;
        if (body.isConnected === false) return;
        wbChangeBars(body);
      };
      if (typeof queueMicrotask === "function") queueMicrotask(runFallback);
      else Promise.resolve().then(runFallback);
    }
    new ResizeObserver(function (entries) {
      var entry = entries && entries[0];
      if (entry) {
        var b = entry.borderBoxSize && entry.borderBoxSize[0];
        var r = entry.contentRect;
        var rw = b && typeof b.inlineSize === "number" ? b.inlineSize : (r && typeof r.width === "number" ? r.width : NaN);
        var rh = b && typeof b.blockSize === "number" ? b.blockSize : (r && typeof r.height === "number" ? r.height : NaN);
        if (isFinite(rw) && isFinite(rh)) {
          var w = Math.round(rw), h = Math.round(rh);
          if (w === lastW && h === lastH) return;
          lastW = w; lastH = h;
        }
      }
      scheduleBars();
    }).observe(body);
  }
  window.addEventListener("load", function () { wbChangeBars(body); });
}
