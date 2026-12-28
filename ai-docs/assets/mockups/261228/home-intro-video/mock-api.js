/* Adapter layer modelling the daemon proxy. Every call resolves to
 * {ok:true,data} or {ok:false,error:{code,message}}. No network is used; the
 * request log records what the real app would ask the daemon to fetch. */
(function () {
  'use strict';
  var log = [], watchers = [], offline = false, hold = false;

  function record(kind) {
    log.push(kind);
    watchers.forEach(function (fn) { fn(log.slice()); });
  }
  function reply(kind, delay, make) {
    record(kind);
    return new Promise(function (resolve) {
      if (hold && kind === 'manifest') return; /* "Loading" state: never settles */
      setTimeout(function () {
        if (offline) resolve({ ok: false, error: { code: 'timeout', message: '응답 시간이 초과되었습니다' } });
        else resolve({ ok: true, data: make() });
      }, delay);
    });
  }
  function clone(v) { return JSON.parse(JSON.stringify(v)); }

  /* Cues for one video/dub/locale; sample=true when no authored track exists. */
  function cuesFor(videoId, dub, lang) {
    var all = window.FIX_CAPTIONS, lines = window.FIX_SAMPLE_LINES[lang];
    if (videoId === 'product-tour') {
      if (all[dub] && all[dub][lang]) return { cues: all[dub][lang], sample: false };
      var base = all[dub].en || all[dub][dub];
      if (!lines || lines.length < 3) {
        var other = (all.en && all.en[lang]) || (all[lang] && all[lang][lang]);
        if (other) lines = other.map(function (c) { return c[2]; });
      }
      return { cues: base.map(function (c, i) { return [c[0], c[1], lines[i % lines.length]]; }), sample: true };
    }
    var out = [];
    for (var i = 0; i < 40; i++) out.push([i * 5 + 0.2, i * 5 + 4.6, lines[i % lines.length]]);
    return { cues: out, sample: true };
  }

  window.MockApi = {
    getVideoManifest: function () {
      return reply('manifest', 900, function () { return clone(window.FIX_MANIFEST); });
    },
    getPosters: function () { return reply('posters', 350, function () { return true; }); },
    getCaptions: function (videoId, dub, lang) {
      return reply('captions', 180, function () { return cuesFor(videoId, dub, lang); });
    },
    openMedia: function () { record('media'); },
    openExternal: function () { return 'shell.openExternal(릴리스 페이지) — 모의 호출'; },
    setFault: function (f) { offline = f === 'offline'; hold = f === 'hold'; },
    reset: function () { log.length = 0; watchers.forEach(function (fn) { fn([]); }); },
    onRequest: function (fn) { watchers.push(fn); fn(log.slice()); }
  };
})();
