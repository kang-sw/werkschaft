/* sort-group.js — pure client-side sort / group / format helpers.
 * No DOM, no fixtures: takes fsEntry[] ({name, dir, link, size, mtime}) and
 * returns new arrays, so the same file ports into files.js unchanged.
 * Dates are rendered in KST (UTC+9) to match the mock clock.
 */
(function () {
  "use strict";
  var KST = 9 * 3600, DAY = 86400;
  var coll = new Intl.Collator(["ko", "en"], { sensitivity: "base", numeric: true });

  // Same label rule as files-views.js directoryEntry (ext uppercased, else 파일).
  function typeLabel(e) {
    return e.dir ? "폴더" : e.name.indexOf(".") >= 0 ? e.name.split(".").pop().toUpperCase() : "파일";
  }
  function cmpName(a, b) {
    return coll.compare(a.name, b.name) || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
  }

  // Folders always first (Windows Explorer). Direction applies inside each
  // half; ties fall back to ascending case-insensitive name.
  // by: "name" | "mtime" | "type" | "size"; dir: "asc" | "desc".
  function sortEntries(list, by, dir) {
    var s = dir === "desc" ? -1 : 1;
    return list.slice().sort(function (a, b) {
      var fa = a.dir ? 0 : 1, fb = b.dir ? 0 : 1;
      if (fa !== fb) return fa - fb;
      if (by === "name") return s * cmpName(a, b);
      var r = 0;
      if (by === "mtime") r = (a.mtime || 0) - (b.mtime || 0);
      else if (by === "type") r = coll.compare(typeLabel(a), typeLabel(b));
      else if (by === "size") r = (a.size || 0) - (b.size || 0);
      return s * r || cmpName(a, b);
    });
  }

  // ---- date buckets ---------------------------------------------------------
  var BUCKETS = [
    { id: "today", label: "오늘" }, { id: "yesterday", label: "어제" }, { id: "thisWeek", label: "이번 주 초" },
    { id: "lastWeek", label: "지난 주" }, { id: "thisMonth", label: "이번 달 초" }, { id: "lastMonth", label: "지난 달" },
    { id: "thisYear", label: "올해 초" }, { id: "older", label: "오래 전" }
  ];
  var WEEK_START = 0; // 0 = Sunday (ko-KR Windows default)

  function dayStart(sec) { return Math.floor((sec + KST) / DAY) * DAY - KST; }
  function dow(sec) { return new Date((sec + KST) * 1000).getUTCDay(); }
  function monthStart(sec) { var d = new Date((sec + KST) * 1000); return Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1) / 1000 - KST; }
  function yearStart(sec) { var d = new Date((sec + KST) * 1000); return Date.UTC(d.getUTCFullYear(), 0, 1) / 1000 - KST; }

  // Standard Windows Explorer precedence (owner decision (3095)=a), first match
  // wins: 오늘 > 어제 > 이번 주 초 > 지난 주 > 이번 달 초 > 지난 달 > 올해 초 > 오래 전.
  // 지난 주 precedes 이번 달 초, so early in a month (e.g. 2026-12-09) 이번 달 초 is
  // simply empty and omitted.
  function bucketOf(sec, now) {
    if (!sec) return "older";
    var today = dayStart(now), week = today - ((dow(now) - WEEK_START + 7) % 7) * DAY;
    var lastWeek = week - 7 * DAY, month = monthStart(now), lastMonth = monthStart(month - 1), year = yearStart(now);
    if (sec >= today) return "today";
    if (sec >= today - DAY) return "yesterday";
    if (sec >= week) return "thisWeek";
    if (sec >= lastWeek) return "lastWeek";
    if (sec >= month) return "thisMonth";
    if (sec >= lastMonth) return "lastMonth";
    if (sec >= year) return "thisYear";
    return "older";
  }

  // Splits an already sorted list into non-empty buckets, keeping each
  // bucket's order. Group order is recent-first, reversed when the active
  // sort is date ascending (Windows does the same).
  function groupByDate(sorted, now, reverse) {
    var map = {};
    sorted.forEach(function (e) { var id = bucketOf(e.mtime, now); (map[id] = map[id] || []).push(e); });
    var out = BUCKETS.filter(function (b) { return map[b.id]; }).map(function (b) { return { id: b.id, label: b.label, items: map[b.id] }; });
    return reverse ? out.reverse() : out;
  }

  // ---- formatting -----------------------------------------------------------
  function pad(n) { return n < 10 ? "0" + n : "" + n; }
  // 2026-12-09 오후 2:15
  function formatDate(sec) {
    if (!sec) return "";
    var d = new Date((sec + KST) * 1000), h = d.getUTCHours();
    return d.getUTCFullYear() + "-" + pad(d.getUTCMonth() + 1) + "-" + pad(d.getUTCDate()) + " " + (h < 12 ? "오전" : "오후") + " " + (h % 12 || 12) + ":" + pad(d.getUTCMinutes());
  }
  // unit "auto": 512 B / 12.4 KB / 12.1 MB / 1.2 GB; "kb": Windows' "12,345 KB".
  function formatSize(bytes, unit) {
    if (typeof bytes !== "number") return "";
    if (unit === "kb") return Math.max(1, Math.ceil(bytes / 1024)).toLocaleString("en-US") + " KB";
    if (bytes < 1024) return bytes + " B";
    var u = ["KB", "MB", "GB", "TB"], v = bytes / 1024, i = 0;
    while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
    return v.toFixed(1) + " " + u[i];
  }

  window.ExplorerSortGroup = {
    BUCKETS: BUCKETS, typeLabel: typeLabel, sortEntries: sortEntries, bucketOf: bucketOf,
    groupByDate: groupByDate, formatDate: formatDate, formatSize: formatSize
  };
})();
