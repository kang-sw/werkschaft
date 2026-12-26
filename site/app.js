/* Werkschaft site — shared nav, i18n/theme toggles and page controllers (landing, install, changelog). */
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
  var getT = function () { return t; };
  var getLang = function () { return S.lang; };
  var noop = { render: function () {} };
  // Each controller mounts only when its page loads the script and markup.
  var controllers = [
    window.WsDownload ? window.WsDownload(getT, S.platform, VERSION) : noop,
    window.WsTour ? window.WsTour(getT, getLang) : noop,
    window.WsChangelog ? window.WsChangelog(getT, getLang) : noop
  ];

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

  function renderRelease() {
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
    renderRelease();
    controllers.forEach(function (c) { c.render(); });
  }

  $$('[data-lang]').forEach(function (b) {
    b.addEventListener('click', function () {
      S.lang = b.dataset.lang;
      store.set('ws-v2-lang', S.lang);
      applyI18n();
    });
  });

  var themeBtn = $('#theme-toggle');
  if (themeBtn) {
    themeBtn.addEventListener('click', function () {
      S.theme = S.theme === 'dark' ? 'light' : 'dark';
      store.set('ws-v2-theme', S.theme);
      applyTheme();
    });
  }

  // Sticky offsets (scroll-padding, changelog filter bar) follow the real nav height.
  function syncNavH() {
    var nav = $('#site-nav');
    var h = nav ? Math.round(nav.getBoundingClientRect().height) : 0;
    if (h > 0) document.documentElement.style.setProperty('--nav-h', h + 'px');
  }

  $$('a[href="#security"]').forEach(function (a) {
    a.addEventListener('click', function () {
      var polBtn = $('#dl-pol-btn');
      if (polBtn && polBtn.getAttribute('aria-expanded') === 'false') polBtn.click();
    });
  });

  // Deep links to #security (including ./install.html#security from other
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
  syncNavH();
  window.addEventListener('resize', syncNavH, { passive: true });
  openSecurityIfHash();
  window.addEventListener('hashchange', openSecurityIfHash);
})();
