/* Werkschaft landing v2 (Piece 1) — Top Nav, Hero CTA, i18n/theme toggle, and real-DOM stage bootstrap. */
(function () {
  'use strict';
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  var I18N = window.WS_I18N;
  // release-data.js supplies the single Latest snapshot; absent data has no version claim.
  var REL = window.WS_RELEASE;
  var VERSION = REL && /^v\d+\.\d+\.\d+$/.test(REL.version || '') ? REL.version : '';

  var store = {
    get: function (k) { try { return localStorage.getItem(k); } catch (e) { return null; } },
    set: function (k, v) { try { localStorage.setItem(k, v); } catch (e) {} }
  };

  function detectOS() {
    var p = ((navigator.userAgentData && navigator.userAgentData.platform) || navigator.platform || navigator.userAgent || '').toLowerCase();
    return /win/.test(p) ? 'win' : (/linux|x11|cros/.test(p) && !/android/.test(p)) ? 'lin' : 'mac';
  }

  var S = {
    lang: store.get('ws-v2-lang') || ((navigator.language || 'en').slice(0, 2) === 'ko' ? 'ko' : 'en'),
    theme: store.get('ws-v2-theme') || 'dark',
    platform: detectOS()
  };

  var t = function (k, v) { return I18N.t(S.lang, k, v); };
  var stageCtrl = window.WsStageReal ? window.WsStageReal(function () { return t; }) : { render: function () {} };
  var featCtrl = window.WsFeatures ? window.WsFeatures(function () { return t; }) : { render: function () {} };
  var dlCtrl = window.WsDownload ? window.WsDownload(function () { return t; }, S.platform, VERSION) : { render: function () {} };
  var docsCtrl = window.WsDocs ? window.WsDocs(function () { return t; }) : { render: function () {} };
  var clCtrl = window.WsChangelog ? window.WsChangelog(function () { return t; }, function () { return S.lang; }) : { render: function () {} };

  function applyTheme() {
    document.documentElement.setAttribute('data-theme', S.theme);
    var light = S.theme === 'light';
    var use = $('#theme-toggle use');
    var lbl = $('#theme-label');
    if (use) use.setAttribute('href', light ? '#i-moon' : '#i-sun');
    if (lbl) {
      lbl.setAttribute('data-i18n', light ? 'theme.dark' : 'theme.light');
      lbl.textContent = t(light ? 'theme.dark' : 'theme.light');
    }
  }

  function renderHero() {
    var ctaT = $('#hero-cta-t');
    var ver = $('#hero-ver');
    if (ctaT) ctaT.textContent = t('cta.dl', { os: t('os.' + S.platform) });
    if (ver) ver.textContent = VERSION || t('dl.latest');
    $$('.dl-meta-ver').forEach(function (n) { n.textContent = VERSION || t('dl.latest'); });
  }

  function applyI18n() {
    document.documentElement.lang = S.lang;
    var titleKey = (document.body && document.body.getAttribute('data-title-key')) || 'title';
    document.title = t(titleKey);
    $$('[data-i18n]').forEach(function (n) { n.textContent = t(n.getAttribute('data-i18n'), { ver: VERSION }); });
    $$('[data-i18n-aria]').forEach(function (n) { n.setAttribute('aria-label', t(n.getAttribute('data-i18n-aria'))); });
    $$('[data-i18n-ph]').forEach(function (n) { n.setAttribute('placeholder', t(n.getAttribute('data-i18n-ph'))); });
    $$('[data-lang]').forEach(function (b) { b.setAttribute('aria-pressed', String(b.dataset.lang === S.lang)); });
    applyTheme();
    renderHero();
    stageCtrl.render();
    featCtrl.render();
    dlCtrl.render();
    docsCtrl.render();
    clCtrl.render();
  }

  $$('[data-lang]').forEach(function (b) {
    b.addEventListener('click', function () {
      S.lang = b.dataset.lang;
      store.set('ws-v2-lang', S.lang);
      applyI18n();
    });
  });

  $('#theme-toggle').addEventListener('click', function () {
    S.theme = S.theme === 'dark' ? 'light' : 'dark';
    store.set('ws-v2-theme', S.theme);
    applyTheme();
  });

  function initHeroChoreography() {
    var root = document.documentElement;
    var nav = $('#site-nav');
    var gate = $('#hero-gate');
    var sticky = $('#hero-gate-sticky');
    var copy = $('#hero-copy');
    var cue = sticky ? $('.hero-scroll', sticky) : null;

    function syncNavH() {
      var h = nav ? Math.round(nav.getBoundingClientRect().height) : 56;
      if (h > 0) root.style.setProperty('--nav-h', h + 'px');
      return h || 56;
    }

    if (!gate || !sticky) {
      root.style.setProperty('--hero-p', '1');
      root.style.setProperty('--stage-p', '1');
      syncNavH();
      window.addEventListener('resize', syncNavH, { passive: true });
      return;
    }

    var mqReduce = window.matchMedia('(prefers-reduced-motion: reduce)');
    var mqMobile = window.matchMedia('(max-width: 767px)');
    var rafId = 0;

    function update() {
      rafId = 0;
      var navH = syncNavH();
      if (mqReduce.matches || mqMobile.matches) {
        root.style.setProperty('--hero-p', '0');
        root.style.setProperty('--stage-p', '1');
        if (copy) copy.classList.remove('hero-faded');
        if (cue) cue.classList.remove('is-gone');
        return;
      }
      var rect = gate.getBoundingClientRect();
      var stickyH = sticky.offsetHeight || Math.max(1, window.innerHeight - navH);
      var maxScroll = Math.max(1, gate.offsetHeight - stickyH);
      var raw = (navH - rect.top) / maxScroll;
      var p = raw < 0 ? 0 : raw > 1 ? 1 : raw;

      /* Stage glides in smoothly across p = 0.06..0.84 with gentle ease-out */
      var sRaw = (p - 0.06) / 0.78;
      var sClamped = sRaw < 0 ? 0 : sRaw > 1 ? 1 : sRaw;
      var stageP = 1 - Math.pow(1 - sClamped, 2);

      root.style.setProperty('--hero-p', p.toFixed(4));
      root.style.setProperty('--stage-p', stageP.toFixed(4));
      if (copy) copy.classList.toggle('hero-faded', p >= 0.78);
      if (cue) cue.classList.toggle('is-gone', p >= 0.28);
    }

    function schedule() {
      if (!rafId) rafId = window.requestAnimationFrame(update);
    }

    window.addEventListener('scroll', schedule, { passive: true });
    window.addEventListener('resize', schedule, { passive: true });
    if (mqReduce.addEventListener) mqReduce.addEventListener('change', schedule);
    if (mqMobile.addEventListener) mqMobile.addEventListener('change', schedule);
    update();
  }

  $$('a[href="#security"]').forEach(function (a) {
    a.addEventListener('click', function () {
      var polBtn = $('#dl-pol-btn');
      if (polBtn && polBtn.getAttribute('aria-expanded') === 'false') polBtn.click();
    });
  });

  // Deep links to #security (including ./index.html#security from other
  // pages) open the signing policy panel, on load and on hash changes.
  function openSecurityIfHash() {
    if (window.location.hash !== '#security') return;
    var polBtn = $('#dl-pol-btn');
    if (!polBtn) return;
    if (polBtn.getAttribute('aria-expanded') !== 'true') polBtn.click();
    var target = $('#dl-policy');
    if (!target) return;
    var reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    window.requestAnimationFrame(function () {
      target.scrollIntoView({ behavior: reduced ? 'auto' : 'smooth', block: 'start' });
    });
  }

  applyI18n();
  initHeroChoreography();
  openSecurityIfHash();
  window.addEventListener('hashchange', openSecurityIfHash);
})();
