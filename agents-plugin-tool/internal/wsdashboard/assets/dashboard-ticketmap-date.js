  // --- ticket map date filter (View C) ---------------------------------------
  // A segmented capsule radio (1d | 7d | 30d | all) in the constellation's
  // control bar. A ticket matches a finite range when its creation day (the
  // stem's leading YYMMDD) or its close day (the payload's `closed`,
  // YYYY-MM-DD) lies within N calendar days of today; "all" matches every
  // ticket. The range is view state only: View C's vis() asks ok(n) and
  // re-runs its filter(), so a change never re-runs the layout.
  ticketMap.date = (function () {
    var tm = ticketMap, DAY = 864e5, SPAN = { "1d": 1, "7d": 7, "30d": 30 };
    var KEYS = [["1d", "js.tmap.date.1d"], ["7d", "js.tmap.date.7d"], ["30d", "js.tmap.date.30d"], ["all", "js.tmap.date.all"]];
    var range = "all", btns = {};

    // day maps year, month (1-12) and day to a UTC day number.
    function day(y, m, d) {
      var t = new Date(Date.UTC(y, m - 1, d));
      return t.getUTCFullYear() === y && t.getUTCMonth() === m - 1 && t.getUTCDate() === d ? t.getTime() / DAY : NaN;
    }
    // stemDay is the creation day of a YYMMDD-prefixed stem, NaN without one.
    function stemDay(stem) {
      var m = /^(\d\d)(\d\d)(\d\d)/.exec(stem || "");
      return m ? day(2000 + +m[1], +m[2], +m[3]) : NaN;
    }
    // closedDay is the day of a YYYY-MM-DD string, NaN otherwise.
    function closedDay(s) {
      var m = /^(\d{4})-(\d\d)-(\d\d)$/.exec(s || "");
      return m ? day(+m[1], +m[2], +m[3]) : NaN;
    }
    // today is the local calendar day of now (ms).
    function today(now) {
      var d = new Date(now);
      return day(d.getFullYear(), d.getMonth() + 1, d.getDate());
    }
    // near reports whether a day lies within n days before today; one day
    // ahead is tolerated so a timezone offset never hides a fresh ticket.
    function near(d, t, n) { return t - d <= n && t - d >= -1; }
    // match is the pure rule: range r for node n at time now (ms).
    function match(n, r, now) {
      var days = SPAN[r];
      if (!days) return true;
      var t = today(now === undefined ? Date.now() : now);
      return near(stemDay(n.stem), t, days) || near(closedDay(n.closed), t, days);
    }
    function ok(n) { return match(n, range); }
    function get() { return range; }
    function sync() {
      KEYS.forEach(function (k) {
        var on = k[0] === range;
        btns[k[0]].setAttribute("aria-checked", String(on));
        btns[k[0]].tabIndex = on ? 0 : -1;
      });
    }
    function set(r) { range = r; sync(); }
    // row starts the control bar's second row.
    function row(parent) { parent.appendChild(tm.el("span", "d-tm-cbr")); }
    return { match: match, ok: ok, get: get, set: set, stemDay: stemDay, closedDay: closedDay, row: row, radio: radio };

    // radio appends the capsule group to parent; a change calls onChange.
    function radio(parent, onChange) {
      var g = tm.el("div", "d-tm-cdate", null);
      g.setAttribute("role", "radiogroup");
      g.setAttribute("aria-label", wsT("js.tmap.date.aria"));
      KEYS.forEach(function (k, ix) {
        var b = btns[k[0]] = tm.button("d-tm-cdb", wsT(k[1]));
        b.setAttribute("role", "radio");
        b.addEventListener("click", function () { pick(k[0]); });
        b.addEventListener("keydown", function (ev) {
          var step = ev.key === "ArrowRight" || ev.key === "ArrowDown" ? 1 : ev.key === "ArrowLeft" || ev.key === "ArrowUp" ? -1 : 0;
          if (!step) return;
          ev.preventDefault();
          var to = KEYS[(ix + step + KEYS.length) % KEYS.length][0];
          pick(to);
          btns[to].focus();
        });
        g.appendChild(b);
      });
      parent.appendChild(g);
      sync();
      function pick(r) {
        if (r === range) return;
        set(r);
        onChange();
      }
    }
  })();
