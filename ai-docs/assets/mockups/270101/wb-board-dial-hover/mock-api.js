// Adapter mirroring the host contract: {ok, data} / {ok:false, error:{code, message}}.
// In production the dial reads mounted nodes (anchorCards) and pick() calls anchorPick locally.
(function () {
  var failNext = false;
  function later(ms, value) { return new Promise(function (res) { setTimeout(function () { res(value); }, ms); }); }
  window.MockApi = {
    failNextLoad: function () { failNext = true; },
    getBoard: function () {
      if (failNext) { failNext = false; return later(250, { ok: false, error: { code: "board_unavailable", message: "보드를 불러오지 못했습니다." } }); }
      return later(150, { ok: true, data: JSON.parse(JSON.stringify(window.__WB_FIXTURES)) });
    },
    pick: function (items, idx) {
      if (!items[idx]) return { ok: false, error: { code: "not_mounted", message: "대상이 없습니다." } };
      return { ok: true, data: { index: idx, id: items[idx].id, align: items[idx].type === "topic" ? "bottom" : "top" } };
    }
  };
})();
