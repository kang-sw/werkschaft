  // --- time formats: one Intl.DateTimeFormat per language and kind --------------
  // toLocaleString and toLocaleDateString build a fresh formatter on every call,
  // which dominated a session switch's time pass (hundreds of elements). A kind
  // names its options: "wd" a short weekday, "dt" a short date with a clock,
  // "d" a date-only label (numeric year/day, long month, short weekday, local
  // timezone), and "t" the full local date and time (an element's title). The cache holds the
  // formatters of the current language only, so a language change drops it.
  // dashboard.js formats times while it still initializes, before this file's
  // top level would run, so the state is created lazily inside wsDtf and no
  // top-level initializer is needed. Intl.DateTimeFormat.format throws a
  // RangeError on a non-finite or out-of-range time, where toLocaleString
  // answered "Invalid Date"; a throw would abort the whole fmtTimes/tickTimes
  // pass, so the cached formatter answers "" for such a time instead.
  var wsDtfCache;
  function wsDtf(kind) {
    var lang = typeof wsI18n === "object" && wsI18n && wsI18n.lang || undefined;
    if (!wsDtfCache || wsDtfCache.lang !== lang) wsDtfCache = { lang: lang };
    if (wsDtfCache[kind]) return wsDtfCache[kind];
    var o = kind === "wd" ? { weekday: "short" } : kind === "dt" ? { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }
      : kind === "d" ? { year: "numeric", month: "long", day: "numeric", weekday: "short" }
      : { year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric" };
    var f = new Intl.DateTimeFormat(lang, o);
    return (wsDtfCache[kind] = { format: function (ms) {
      if (!isFinite(ms)) return "";
      try { return f.format(ms); } catch (e) { return ""; }
    } });
  }
