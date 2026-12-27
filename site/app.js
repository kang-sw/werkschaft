/* Werkschaft — shared page language and progressive landing transitions. */
(function () {
  'use strict';

  function detectOS() {
    var platform = ((navigator.userAgentData && navigator.userAgentData.platform) || navigator.platform || navigator.userAgent || '').toLowerCase();
    return /win/.test(platform) ? 'win' : (/linux|x11|cros/.test(platform) && !/android/.test(platform)) ? 'lin' : 'mac';
  }

  var lang = (navigator.language || '').startsWith('ko') ? 'ko' : 'en';
  try {
    var saved = localStorage.getItem('ws-v2-lang');
    if (saved === 'ko' || saved === 'en') lang = saved;
  } catch (e) {}

  function t(key, vars) { return window.WS_I18N.t(lang, key, vars); }
  function getT() { return t; }
  function getLang() { return lang; }

  var controllers = [];
  if (window.WsDownload) controllers.push(window.WsDownload(getT, detectOS()));
  if (window.WsTour) controllers.push(window.WsTour(getT, getLang));
  if (window.WsChangelog) controllers.push(window.WsChangelog(getT, getLang));

  var languages = document.querySelectorAll('[data-lang]');
  function render() {
    document.documentElement.lang = lang;
    document.title = t(document.body.dataset.titleKey || 'title');
    document.querySelectorAll('[data-i18n]').forEach(function (el) { el.textContent = t(el.dataset.i18n); });
    document.querySelectorAll('[data-i18n-aria]').forEach(function (el) { el.setAttribute('aria-label', t(el.dataset.i18nAria)); });
    document.querySelectorAll('[data-i18n-ph]').forEach(function (el) { el.placeholder = t(el.dataset.i18nPh); });
    document.querySelectorAll('[data-i18n-title]').forEach(function (el) { el.title = t(el.dataset.i18nTitle); });
    languages.forEach(function (button) { button.setAttribute('aria-pressed', String(button.dataset.lang === lang)); });
    controllers.forEach(function (controller) { controller.render(); });
  }

  languages.forEach(function (button) {
    button.addEventListener('click', function () {
      lang = button.dataset.lang;
      try { localStorage.setItem('ws-v2-lang', lang); } catch (e) {}
      render();
    });
  });
  render();

  var runway = document.getElementById('choreo-runway');
  if (!runway) return;

  var layers = runway.querySelectorAll('.stage-layer');
  var cue = document.getElementById('scroll-cue');
  var motion = window.matchMedia('(min-width: 768px) and (min-height: 640px) and (prefers-reduced-motion: no-preference)');
  var frame = 0;

  function smoothstep(a, b, x) {
    var t = Math.max(0, Math.min(1, (x - a) / (b - a)));
    return t * t * (3 - 2 * t);
  }

  function layer(el, opacity, y, scale, active) {
    el.style.opacity = opacity.toFixed(4);
    el.style.transform = 'translate3d(0,' + y.toFixed(1) + 'px,0) scale(' + scale.toFixed(4) + ')';
    el.style.visibility = opacity > 0.005 ? 'visible' : 'hidden';
    el.toggleAttribute('inert', !active);
  }

  function paint() {
    if (!motion.matches) return;
    var bounds = runway.getBoundingClientRect();
    var p = -bounds.top / (bounds.height - window.innerHeight);
    var heroOut = smoothstep(0.14, 0.27, p);
    var appIn = smoothstep(0.14, 0.28, p);
    var appOut = smoothstep(0.66, 0.78, p);
    var tourIn = smoothstep(0.64, 0.77, p);
    // Only the dominant layer participates in hit testing and keyboard navigation.
    var active = bounds.bottom <= 0 ? -1 : heroOut < 0.5 ? 0 : tourIn < 0.5 ? 1 : 2;
    layer(layers[0], 1 - heroOut, -20 * heroOut, 1 - 0.024 * heroOut, active === 0);
    layer(layers[1], appIn * (1 - appOut), 28 * (1 - appIn) - 20 * appOut, 0.975 + 0.025 * appIn - 0.022 * appOut, active === 1);
    layer(layers[2], tourIn, 28 * (1 - tourIn), 0.975 + 0.025 * tourIn, active === 2);
    cue.style.opacity = String(1 - smoothstep(0, 0.07, p));
  }

  function schedule() {
    if (!motion.matches || frame) return;
    frame = requestAnimationFrame(function () {
      frame = 0;
      paint();
    });
  }

  function setLayout() {
    document.documentElement.classList.toggle('choreo-active', motion.matches);
    if (motion.matches) {
      paint();
    } else {
      layers.forEach(function (el) {
        el.style.opacity = el.style.transform = el.style.visibility = '';
        el.inert = false;
      });
    }
  }

  // Sticky sections share a box, so a native fragment scroll cannot distinguish
  // them. Other sections follow normal document flow below the entire runway.
  function jump() {
    var hash = location.hash;
    var target = document.getElementById(hash.slice(1));
    if (!target || !motion.matches) return;
    var top = runway.offsetTop;
    var travel = runway.offsetHeight - window.innerHeight;
    if (hash === '#app') top += travel / 2;
    else if (hash === '#tour') top += travel;
    else if (target.closest('.stage-4')) {
      top = Math.max(top + runway.offsetHeight,
        target.getBoundingClientRect().top + window.scrollY - document.getElementById('site-hdr').offsetHeight - 4);
    } else if (hash !== '#hero') return;
    window.scrollTo(0, Math.round(top));
    paint();
    target.focus({ preventScroll: true });
  }

  // A fresh fragment link is corrected again after the browser's own fragment
  // scroll and once late layout has loaded, but only until the visitor takes over.
  var intents = ['wheel', 'touchstart', 'pointerdown', 'keydown'];
  var pending = false;
  var placed = null;

  function release() {
    if (!pending) return;
    pending = false;
    intents.forEach(function (type) { window.removeEventListener(type, release, true); });
  }

  // Input inside the cockpit frame never reaches this window. It shows up only
  // as a scroll away from the corrected position or as focus on the frame.
  function correct() {
    if (!pending) return;
    var focused = document.activeElement;
    var moved = placed !== null && Math.abs(window.scrollY - placed) > 1;
    var refocused = focused && focused !== document.body && focused !== document.getElementById(location.hash.slice(1));
    if (moved || refocused) {
      release();
      return;
    }
    jump();
    placed = window.scrollY;
  }

  function follow() {
    release();
    jump();
  }

  // Reload and history traversal restore the visitor's own scroll position.
  function restores() {
    var entry = window.performance && window.performance.getEntriesByType && window.performance.getEntriesByType('navigation')[0];
    return Boolean(entry) && (entry.type === 'reload' || entry.type === 'back_forward');
  }

  setLayout();
  if (location.hash && !restores()) {
    pending = true;
    intents.forEach(function (type) { window.addEventListener(type, release, { capture: true, passive: true }); });
    jump();
    // The native fragment scroll follows DOMContentLoaded and precedes the next frame.
    document.addEventListener('DOMContentLoaded', function () { requestAnimationFrame(correct); }, { once: true });
    window.addEventListener('load', function () {
      correct();
      release();
    }, { once: true });
  }
  motion.addEventListener('change', setLayout);
  window.addEventListener('resize', schedule);
  window.addEventListener('scroll', schedule, { passive: true });
  window.addEventListener('hashchange', follow);
  // Reopening the current fragment does not fire hashchange. Observe browser
  // navigation where supported and handle repeated local links everywhere.
  if (window.navigation) {
    window.navigation.addEventListener('navigate', function (event) {
      if (event.destination.sameDocument && event.destination.url === location.href && location.hash) {
        release();
        requestAnimationFrame(jump);
      }
    });
  }
  document.addEventListener('click', function (event) {
    if (event.defaultPrevented || event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    var link = event.target.closest('a[href^="#"]');
    if (link && link.hash === location.hash && motion.matches) {
      event.preventDefault();
      follow();
    }
  });
})();
