/* Werkschaft landing v2 (Piece 4) — Interactive OS Switcher, Copy-to-Clipboard & Signing Posture. */
(function () {
  'use strict';

  var ICON_COPY = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="5.2" y="5.2" width="8" height="8.6" rx="1.6"/><path d="M10.8 5.2V3.6A1.4 1.4 0 0 0 9.4 2.2H3.6A1.4 1.4 0 0 0 2.2 3.6v6.2a1.4 1.4 0 0 0 1.4 1.4h1.6"/></svg>';
  var ICON_CHECK = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 8.5l3.2 3.1L13 4.6"/></svg>';
  var ICON_DL = '<svg class="ic" aria-hidden="true"><use href="#i-dl"/></svg>';
  var ICON_DOWN = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 6l4 4 4-4"/></svg>';

  var RELEASES_BASE = 'https://github.com/kang-sw/werkschaft/releases';
  var DOWNLOAD_PREFIX = RELEASES_BASE + '/download/';

  // One generated Latest snapshot owns every asset. Missing data fails closed;
  // no asset falls back to another release or to the updater archive.
  var LIVE = window.WS_RELEASE;
  var REL = LIVE && /^v\d+\.\d+\.\d+$/.test(LIVE.version || '') && LIVE.assets
    ? LIVE : { version: '', assets: {} };
  var FORMATS = {
    macDmg: 'Werkschaft-darwin-arm64.dmg',
    winSetup: 'Werkschaft-win32-x64-setup.exe',
    winPortable: 'Werkschaft-win32-x64-portable.zip',
    winMsi: 'Werkschaft-win32-x64.msi',
    linuxAppImage: 'Werkschaft-linux-x64.AppImage'
  };

  function asset(key) {
    var a = REL.assets[key];
    var url = DOWNLOAD_PREFIX + REL.version + '/' + FORMATS[key];
    if (!a || a.name !== FORMATS[key] || a.url !== url ||
        !/^[0-9a-f]{64}$/.test(a.sha256 || '') || !(a.size > 0)) return null;
    return { file: a.name, url: url, size: (a.size / 1048576).toFixed(1) + ' MB', sha: a.sha256 };
  }

  var OS_DATA = {
    mac: { primary: 'macDmg', labelKey: 'dl.mac.arch.arm', installKey: 'dl.mac.install', prompt: '$' },
    win: { primary: 'winSetup', labelKey: 'dl.win.arch.setup', installKey: 'dl.win.install', prompt: '>' },
    lin: { primary: 'linuxAppImage', labelKey: 'dl.lin.arch.x64', installKey: 'dl.lin.install', prompt: '$' }
  };

  function shaCommand(osKey, file) {
    if (osKey === 'win') return 'Get-FileHash .\\' + file + ' -Algorithm SHA256';
    return (osKey === 'mac' ? 'shasum -a 256 ' : 'sha256sum ') + file;
  }

  function esc(s) {
    return String(s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text).catch(function () {
        return fallbackCopy(text);
      });
    }
    return Promise.resolve(fallbackCopy(text));
  }

  function fallbackCopy(text) {
    try {
      var ta = document.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', '');
      ta.style.position = 'fixed';
      ta.style.left = '-9999px';
      ta.style.top = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
    } catch (e) {}
  }

  window.WsDownload = function (getT, detectedOS) {
    var root = document.getElementById('download');
    var stage = document.getElementById('dl-stage');
    var policyBtn = document.getElementById('dl-pol-btn');
    var policyBody = document.getElementById('dl-pol-body');
    var policyLbl = document.getElementById('dl-pol-toggle-lbl');
    if (!root || !stage) return { render: function () {} };

    var osTabs = Array.prototype.slice.call(root.querySelectorAll('.dl-os-tab'));
    var osOrder = ['mac', 'win', 'lin'];
    var activeOS = OS_DATA[detectedOS] ? detectedOS : 'mac';
    var policyOpen = false;
    var copyTimers = new WeakMap();

    function cmdWell(prompt, text, t, ariaLabel) {
      return '' +
        '<div class="dl-cmd">' +
          '<div class="dl-cmd-code">' +
            (prompt ? '<span class="dl-prompt" aria-hidden="true">' + esc(prompt) + '</span>' : '') +
            '<code class="dl-cmd-text">' + esc(text) + '</code>' +
          '</div>' +
          '<button type="button" class="dl-copy" data-copy="' + esc(text) + '" aria-label="' + esc(ariaLabel || t('dl.copy.aria')) + '">' +
            ICON_COPY + '<span>' + esc(t('dl.copy')) + '</span>' +
          '</button>' +
        '</div>';
    }

    function buildTrustCard(osKey, t) {
      if (osKey === 'mac') {
        return '' +
          '<aside class="dl-trust is-warn">' +
            '<div class="dl-trust-top">' +
              '<span class="dl-tbadge"><span class="dl-tdot" aria-hidden="true"></span>' + esc(t('dl.mac.trust.badge')) + '</span>' +
              '<h3>' + esc(t('dl.mac.trust.t')) + '</h3>' +
              '<p class="dl-trust-p">' + esc(t('dl.mac.trust.p')) + '</p>' +
              '<div class="dl-gui-note">' +
                '<span class="dl-gui-k">' + esc(t('dl.mac.trust.gui.k')) + '</span>' +
                '<span class="dl-gui-v">' + esc(t('dl.mac.trust.gui.v')) + '</span>' +
              '</div>' +
            '</div>' +
            '<div class="dl-trust-foot">' +
              '<button type="button" class="dl-pol-jump" data-open-policy>' +
                '<span>' + esc(t('dl.trust.link')) + '</span>' + ICON_DOWN +
              '</button>' +
            '</div>' +
          '</aside>';
      }

      if (osKey === 'win') {
        return '' +
          '<aside class="dl-trust is-warn">' +
            '<div class="dl-trust-top">' +
              '<span class="dl-tbadge"><span class="dl-tdot" aria-hidden="true"></span>' + esc(t('dl.win.trust.badge')) + '</span>' +
              '<h3>' + esc(t('dl.win.trust.t')) + '</h3>' +
              '<p class="dl-trust-p">' + esc(t('dl.win.trust.p')) + '</p>' +
              '<div class="dl-kv-list">' +
                '<div class="dl-kv"><span class="dl-kv-k">' + esc(t('dl.win.f1.k')) + '</span><span class="dl-kv-v">' + esc(t('dl.win.f1.v')) + '</span></div>' +
                '<div class="dl-kv"><span class="dl-kv-k">' + esc(t('dl.win.f2.k')) + '</span><span class="dl-kv-v">' + esc(t('dl.win.f2.v')) + '</span></div>' +
                '<div class="dl-kv"><span class="dl-kv-k">' + esc(t('dl.win.f3.k')) + '</span><span class="dl-kv-v">' + esc(t('dl.win.f3.v')) + '</span></div>' +
              '</div>' +
            '</div>' +
            '<div class="dl-trust-foot">' +
              '<button type="button" class="dl-pol-jump" data-open-policy>' +
                '<span>' + esc(t('dl.trust.link')) + '</span>' + ICON_DOWN +
              '</button>' +
            '</div>' +
          '</aside>';
      }

      return '' +
        '<aside class="dl-trust is-tech">' +
          '<div class="dl-trust-top">' +
            '<span class="dl-tbadge"><span class="dl-tdot" aria-hidden="true"></span>' + esc(t('dl.lin.trust.badge')) + '</span>' +
            '<h3>' + esc(t('dl.lin.trust.t')) + '</h3>' +
            '<p class="dl-trust-p">' + esc(t('dl.lin.trust.p')) + '</p>' +
            '<div class="dl-kv-list">' +
              '<div class="dl-kv"><span class="dl-kv-k">' + esc(t('dl.lin.f1.k')) + '</span><span class="dl-kv-v">' + esc(t('dl.lin.f1.v')) + '</span></div>' +
              '<div class="dl-kv"><span class="dl-kv-k">' + esc(t('dl.lin.f2.k')) + '</span><span class="dl-kv-v">' + esc(t('dl.lin.f2.v')) + '</span></div>' +
            '</div>' +
          '</div>' +
          '<div class="dl-trust-foot">' +
            '<button type="button" class="dl-pol-jump" data-open-policy>' +
              '<span>' + esc(t('dl.trust.link')) + '</span>' + ICON_DOWN +
            '</button>' +
          '</div>' +
        '</aside>';
    }

    function syncPolicyUI() {
      var t = getT();
      if (!policyBtn || !policyBody) return;
      policyBtn.setAttribute('aria-expanded', String(policyOpen));
      policyBody.hidden = !policyOpen;
      if (policyLbl) policyLbl.textContent = t(policyOpen ? 'dl.pol.close' : 'dl.pol.open');
    }

    function syncOSTabs() {
      var t = getT();
      osTabs.forEach(function (tab) {
        var key = tab.getAttribute('data-os');
        var sel = key === activeOS;
        tab.setAttribute('aria-selected', String(sel));
        tab.setAttribute('tabindex', sel ? '0' : '-1');
        var det = tab.querySelector('.dl-det');
        if (det) {
          det.hidden = key !== detectedOS;
          det.textContent = t('dl.detected');
        }
      });
    }

    function downloadAction(key, label, primary, t) {
      var a = asset(key);
      var cls = primary ? 'btn btn-primary' : 'btn btn-soft';
      if (!a) return '<button type="button" class="' + cls + '" disabled aria-disabled="true" data-format="' + key + '">' + esc(label) + ' · ' + esc(t('dl.unavailable.short')) + '</button>';
      return '<a class="' + cls + '" data-format="' + key + '" href="' + esc(a.url) + '" rel="noopener">' +
        ICON_DL + '<span>' + esc(label) + '</span></a>';
    }

    function verification(key, osKey, t) {
      var a = asset(key);
      if (!a) return '';
      return '<details class="dl-block dl-sha-box"><summary class="dl-lbl">' + esc(t('dl.sha.lbl')) +
        ' · <span class="dl-lbl-f">' + esc(a.file) + '</span></summary>' +
        cmdWell(OS_DATA[osKey].prompt, shaCommand(osKey, a.file), t) +
        '<div class="dl-digest-row"><div class="dl-digest-meta"><span class="dl-digest-k">' +
        esc(t('dl.sha.digest')) + '</span><code class="dl-digest-v">' + esc(a.sha) + '</code></div>' +
        '<button type="button" class="dl-copy" data-copy="' + esc(a.sha) + '" aria-label="' + esc(t('dl.copy.digest')) + '">' +
        ICON_COPY + '<span>' + esc(t('dl.copy')) + '</span></button></div></details>';
    }

    function altOption(key, titleKey, tagKey, hintKey, osKey, t) {
      var a = asset(key);
      var meta = a
        ? esc(REL.version) + ' · ' + esc(a.size)
        : esc(REL.version ? t('dl.not.in.ver', { ver: REL.version }) : t('dl.unavailable.short'));
      var btnLabel = a ? t('dl.btn.dl', { file: FORMATS[key] }) : t(titleKey);
      return '<div class="dl-alt-item' + (a ? '' : ' is-missing') + '">' +
        '<div class="dl-alt-hd">' +
          '<div class="dl-alt-title">' +
            '<span class="dl-alt-name">' + esc(t(titleKey)) + '</span>' +
            '<span class="dl-alt-tag">' + esc(t(tagKey)) + '</span>' +
          '</div>' +
          '<span class="dl-spec">' + meta + '</span>' +
        '</div>' +
        '<div class="dl-actions">' + downloadAction(key, btnLabel, false, t) + '</div>' +
        '<p class="dl-alt-desc">' + esc(t(hintKey)) + '</p>' +
        verification(key, osKey, t) +
      '</div>';
    }

    function renderStage() {
      var t = getT();
      var cfg = OS_DATA[activeOS];
      var a = asset(cfg.primary);
      var tagHref = RELEASES_BASE + (REL.version ? '/tag/' + REL.version : '/latest');
      var secondary = '';
      if (activeOS === 'win') {
        secondary = '<div class="dl-block"><span class="dl-lbl">' + esc(t('dl.secondary')) + '</span>' +
          '<div class="dl-alt-list">' +
            altOption('winPortable', 'dl.win.arch.portable', 'dl.win.portable.tag', 'dl.win.portable.hint', activeOS, t) +
            altOption('winMsi', 'dl.win.arch.msi', 'dl.win.msi.tag', 'dl.win.msi.hint', activeOS, t) +
          '</div></div>';
      }
      var sums = REL.assets.sha256sums;
      var sumsURL = DOWNLOAD_PREFIX + REL.version + '/Werkschaft-SHA256SUMS';
      var hasSums = Boolean(sums && sums.name === 'Werkschaft-SHA256SUMS' && sums.url === sumsURL);
      var sumsLink = hasSums
        ? '<a class="dl-link-mut" href="' + esc(sumsURL) + '" rel="noopener">Werkschaft-SHA256SUMS ↗</a>' : '';
      var sumsNote = REL.version
        ? '<p class="dl-foot-note">' + esc(t(hasSums ? 'dl.sums.present' : 'dl.sums.absent', { ver: REL.version })) + '</p>'
        : '';

      stage.innerHTML = '<div class="dl-grid" role="tabpanel" id="dl-panel-' + activeOS + '" aria-labelledby="dl-tab-' + activeOS + '">' +
        '<div class="dl-card"><div class="dl-card-top"><span class="dl-lbl">' + esc(t(cfg.labelKey)) + '</span>' +
        '<span class="dl-spec">' + esc(REL.version || t('dl.latest')) + (a ? ' · ' + esc(a.size) : '') + '</span></div>' +
        '<div class="dl-block"><span class="dl-lbl">' + esc(t('dl.method.direct')) + '</span><div class="dl-actions">' +
        downloadAction(cfg.primary, t('dl.btn.dl', { file: FORMATS[cfg.primary] }), true, t) + '</div>' +
        '<p class="dl-trust-p">' + esc(t(a ? cfg.installKey : (REL.version ? 'dl.unavailable' : 'dl.unknown'), { ver: REL.version })) + '</p></div>' +
        verification(cfg.primary, activeOS, t) + secondary +
        '<div class="dl-foot"><div class="dl-actions"><a class="dl-link-mut" href="' + esc(tagHref) + '" rel="noopener">' +
        esc(t('dl.btn.releases')) + ' ↗</a>' + sumsLink + '</div>' + sumsNote + '</div></div>' + buildTrustCard(activeOS, t) + '</div>';
    }

    function setOS(nextOS) {
      if (!OS_DATA[nextOS]) return;
      activeOS = nextOS;
      syncOSTabs();
      renderStage();
    }

    function flashCopied(btn) {
      var t = getT();
      var prev = copyTimers.get(btn);
      if (prev) clearTimeout(prev);
      btn.classList.add('is-copied');
      btn.innerHTML = ICON_CHECK + '<span>' + esc(t('dl.copied')) + '</span>';
      copyTimers.set(btn, setTimeout(function () {
        if (!btn.isConnected) return;
        btn.classList.remove('is-copied');
        btn.innerHTML = ICON_COPY + '<span>' + esc(getT()('dl.copy')) + '</span>';
      }, 1700));
    }

    osTabs.forEach(function (tab) {
      tab.addEventListener('click', function () {
        setOS(tab.getAttribute('data-os'));
      });
      tab.addEventListener('keydown', function (e) {
        var idx = osOrder.indexOf(tab.getAttribute('data-os'));
        var next = -1;
        if (e.key === 'ArrowRight') next = (idx + 1) % osOrder.length;
        else if (e.key === 'ArrowLeft') next = (idx - 1 + osOrder.length) % osOrder.length;
        else if (e.key === 'Home') next = 0;
        else if (e.key === 'End') next = osOrder.length - 1;
        if (next < 0) return;
        e.preventDefault();
        setOS(osOrder[next]);
        var nextBtn = root.querySelector('.dl-os-tab[data-os="' + osOrder[next] + '"]');
        if (nextBtn) nextBtn.focus();
      });
    });

    stage.addEventListener('click', function (e) {
      var copyBtn = e.target.closest('.dl-copy');
      if (copyBtn) {
        var val = copyBtn.getAttribute('data-copy') || '';
        copyText(val).then(function () { flashCopied(copyBtn); });
        return;
      }

      var openPol = e.target.closest('[data-open-policy]');
      if (openPol && policyBtn) {
        policyOpen = true;
        syncPolicyUI();
        var polEl = document.getElementById('dl-policy');
        if (polEl) {
          var reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
          polEl.scrollIntoView({ behavior: reduced ? 'auto' : 'smooth', block: 'nearest' });
        }
      }
    });

    if (policyBtn) {
      policyBtn.addEventListener('click', function () {
        policyOpen = !policyOpen;
        syncPolicyUI();
      });
    }

    return {
      render: function () {
        syncOSTabs();
        renderStage();
        syncPolicyUI();
      }
    };
  };
})();
