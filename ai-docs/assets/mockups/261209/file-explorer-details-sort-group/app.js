/* app.js — mockup chrome only: theme, width mode, scenario, size-unit toggles and
 * the live state readout. All explorer behaviour lives in explorer.js. */
(function () {
  "use strict";
  var root = document.documentElement, stage = document.getElementById("stage");
  var explorer = window.ExplorerMock.create(document.getElementById("explorer-host"));

  function bindSeg(id, attr, apply) {
    var seg = document.getElementById(id);
    seg.addEventListener("click", function (e) {
      var b = e.target.closest("button[" + attr + "]");
      if (!b) return;
      Array.prototype.forEach.call(seg.querySelectorAll("button"), function (x) { x.setAttribute("aria-pressed", String(x === b)); });
      apply(b.getAttribute(attr));
    });
  }

  bindSeg("seg-theme", "data-theme-set", function (v) { if (v === "light") root.setAttribute("data-theme", "light"); else root.removeAttribute("data-theme"); });
  bindSeg("seg-width", "data-width", function (v) { stage.setAttribute("data-w", v); });
  bindSeg("seg-unit", "data-unit", function (v) { explorer.setSizeUnit(v); });
  bindSeg("seg-scenario", "data-scenario", function (v) {
    if (v === "grouped") explorer.reset({ scenario: "normal", det: { by: "mtime", dir: "desc", group: "date" } });
    else explorer.reset({ scenario: v });
  });
  document.getElementById("btn-fail").addEventListener("click", function () { window.MockApi.failNext(); document.querySelector(".frefresh").click(); });

  var out = document.getElementById("readout");
  explorer.onChange(function (s) {
    out.innerHTML =
      "<span>sortBy=<b data-k=\"sortBy\">" + s.sortBy + "</b></span><span>sortDir=<b data-k=\"sortDir\">" + s.sortDir + "</b></span>" +
      "<span>groupBy=<b data-k=\"groupBy\">" + s.groupBy + "</b></span><span>viewMode=<b data-k=\"viewMode\">" + s.viewMode + "</b></span>" +
      "<span class=\"mk-keep\">보관된 자세히 상태: <b data-k=\"detailsSort\">" + s.detailsSort + "</b> · group=<b data-k=\"detailsGroup\">" + s.detailsGroup + "</b> · nameDir=<b data-k=\"nameDir\">" + s.nameDir + "</b></span>" +
      "<span class=\"mk-keep\">more=<b data-k=\"more\">" + s.more + "</b> · 표시 " + s.count + "건</span>";
  });

  explorer.reset({ scenario: "normal" });
})();
