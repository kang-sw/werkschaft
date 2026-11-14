;(function () {
  // Topic updates and recent history times share a minute refresh. Keep each
  // entry's original local HH:MM for older labels and merged fold ranges;
  // data-at/data-stamp remain the exact event time. Frozen embeds do not run
  // this. Dashboard swaps reuse the single timer.
  function text(at) {
    var m = Math.floor((Date.now() - at) / 60000);
    return m < 1 ? wsT("js.wb.ago.now") : m < 60 ? wsT("js.wb.ago.min", m) :
      m < 1440 ? wsT("js.wb.ago.hour", Math.floor(m / 60)) : wsT("js.wb.ago.day", Math.floor(m / 1440));
  }
  function ago(root) {
    Array.prototype.forEach.call(root.querySelectorAll("time.tago[data-at]"), function (t) {
      t.textContent = text(+t.getAttribute("data-at"));
    });
    Array.prototype.forEach.call(root.querySelectorAll("time.entry-at[data-at]"), function (t) {
      if (t._wbClock === undefined) t._wbClock = t.textContent;
      var at = +t.getAttribute("data-at");
      var label = Date.now() - at < 3600000 ? text(at) : t._wbClock;
      if (t.textContent !== label) t.textContent = label;
    });
  }
  if (!window.wsT) return;
  window.wbAgo = ago;
  window.wbAgoText = text;
  ago(document);
  if (!window.wbAgoTimer) window.wbAgoTimer = setInterval(function () { window.wbAgo(document); }, 60000);
})();
