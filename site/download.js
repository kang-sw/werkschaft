/* Werkschaft landing v2 (Piece 4) — Interactive OS Switcher, Copy-to-Clipboard & Signing Posture. */
(function () {
  'use strict';

  var ICON_COPY = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="5.2" y="5.2" width="8" height="8.6" rx="1.6"/><path d="M10.8 5.2V3.6A1.4 1.4 0 0 0 9.4 2.2H3.6A1.4 1.4 0 0 0 2.2 3.6v6.2a1.4 1.4 0 0 0 1.4 1.4h1.6"/></svg>';
  var ICON_CHECK = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 8.5l3.2 3.1L13 4.6"/></svg>';
  var ICON_DL = '<svg class="ic" aria-hidden="true"><use href="#i-dl"/></svg>';
  var ICON_DOWN = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 6l4 4 4-4"/></svg>';

  var RELEASES_BASE = 'https://github.com/kang-sw/werkschaft/releases';
  var DOWNLOAD_PREFIX = RELEASES_BASE + '/download/';

  // Flip to true once SignPath Foundation OSS enrollment completes and Windows
  // installers ship signed; the trust card then switches to the signed copy.
  var WIN_SIGNED = false;

  // Built-in fallback for when release-data.js is missing or malformed.
  // release-data.js (scripts/build-werkschaft-release-data.mjs) is the source
  // of truth and is refreshed by .github/workflows/pages.yml on each release.
  var FALLBACK = {
    version: 'v0.53.2',
    assets: {
      macArm64: { name: 'Werkschaft-darwin-arm64.app.tar.gz', size: 24964823, sha256: 'ac8793cb9c636cc44192e8a5841c437a5b5f33744ebe99253d79f90f7d2995ff' },
      winSetup: { name: 'Werkschaft-win32-x64-setup.exe', size: 20702412, sha256: '7c0f22a9d7d5583a9fe65b27cd59e5fd28f9bb30f6dd795fc9a9f4cd662c7553' },
      winMsi: { name: 'Werkschaft-win32-x64.msi', size: 26935239, sha256: '0f5bb5d1200f206ad7ae9c77d589f3eb7aec8584a42569c46c53e1f4cbbc59d7' },
      linuxAmd64: { name: 'ws-mcp-linux-amd64', size: 49512600, sha256: 'd2bb6a6f908e778c560dbe1d624df383dc973a757b79546dd8b5900c7863d6e9' },
      linuxArm64: { name: 'ws-mcp-linux-arm64', size: 47317144, sha256: '0893e72b6833a4e6d154956fac8044627f2aef9f755a5d07c9033243a23d9b66' }
    }
  };

  var TAG_RE = /^v\d+\.\d+\.\d+$/;
  var NAME_RE = /^[\w.-]+$/;
  var SHA_RE = /^[0-9a-f]{64}$/;

  function validAsset(a) {
    return !!a && NAME_RE.test(a.name || '') && SHA_RE.test(a.sha256 || '') && a.size > 0 &&
      (a.url == null || String(a.url).indexOf(DOWNLOAD_PREFIX) === 0);
  }

  var LIVE = window.WS_RELEASE;
  var REL = LIVE && TAG_RE.test(LIVE.version || '') && LIVE.assets ? LIVE : FALLBACK;

  // Each asset keeps its own URL, size, and digest together, so a per-asset
  // fallback can never pair one release's URL with another release's digest.
  function asset(key) {
    var live = REL.assets[key];
    var a = validAsset(live) ? live : FALLBACK.assets[key];
    var ver = a === live ? REL.version : FALLBACK.version;
    var url = a.url || (DOWNLOAD_PREFIX + ver + '/' + a.name);
    return {
      ver: ver,
      file: a.name,
      url: url,
      sums: url.replace(/[^/]+$/, 'SHA256SUMS'),
      size: (a.size / 1048576).toFixed(1) + ' MB',
      sha: a.sha256
    };
  }

  // Command templates: {url} asset URL, {f} file name, {sums} SHA256SUMS URL.
  var OS_DATA = {
    mac: {
      methodKey: 'dl.method.cli',
      prompt: '$',
      defaultArch: 'arm64',
      archs: [
        {
          id: 'arm64', labelKey: 'dl.mac.arch.arm', asset: 'macArm64',
          cmd: 'curl -fLO {url} && tar -xzf {f} -C /Applications',
          shaCmd: 'shasum -a 256 {f}'
        }
      ],
      quarantineCmd: 'xattr -dr com.apple.quarantine /Applications/Werkschaft.app'
    },
    win: {
      methodKey: 'dl.method.cli',
      prompt: '>',
      defaultArch: 'setup',
      archs: [
        {
          id: 'setup', labelKey: 'dl.win.arch.setup', asset: 'winSetup',
          cmd: 'curl.exe -fLO {url}',
          shaCmd: 'Get-FileHash .\\{f} -Algorithm SHA256'
        },
        {
          id: 'msi', labelKey: 'dl.win.arch.msi', asset: 'winMsi',
          cmd: 'curl.exe -fLO {url}',
          shaCmd: 'Get-FileHash .\\{f} -Algorithm SHA256'
        }
      ]
    },
    lin: {
      methodKey: 'dl.method.cli',
      prompt: '$',
      defaultArch: 'x64',
      archs: [
        {
          id: 'x64', labelKey: 'dl.lin.arch.x64', asset: 'linuxAmd64',
          cmd: 'curl -fLO {url} && chmod +x {f}',
          shaCmd: 'curl -fLO {sums} && sha256sum -c --ignore-missing SHA256SUMS'
        },
        {
          id: 'arm64', labelKey: 'dl.lin.arch.arm', asset: 'linuxArm64',
          cmd: 'curl -fLO {url} && chmod +x {f}',
          shaCmd: 'curl -fLO {sums} && sha256sum -c --ignore-missing SHA256SUMS'
        }
      ]
    }
  };

  function fillCmd(template, a) {
    return template.split('{url}').join(a.url).split('{sums}').join(a.sums).split('{f}').join(a.file);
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

  window.WsDownload = function (getT, detectedOS, version) {
    var root = document.getElementById('download');
    var stage = document.getElementById('dl-stage');
    var policyBtn = document.getElementById('dl-pol-btn');
    var policyBody = document.getElementById('dl-pol-body');
    var policyLbl = document.getElementById('dl-pol-toggle-lbl');
    if (!root || !stage) return { render: function () {} };

    // Each asset's version, URL, size, and digest come from asset(); the
    // `version` argument is kept for call compatibility only.
    var osTabs = Array.prototype.slice.call(root.querySelectorAll('.dl-os-tab'));
    var osOrder = ['mac', 'win', 'lin'];
    var activeOS = OS_DATA[detectedOS] ? detectedOS : 'mac';
    var archByOS = {
      mac: OS_DATA.mac.defaultArch,
      win: OS_DATA.win.defaultArch,
      lin: OS_DATA.lin.defaultArch
    };
    var policyOpen = false;
    var copyTimers = new WeakMap();

    function curArch(osKey) {
      var cfg = OS_DATA[osKey];
      var id = archByOS[osKey];
      for (var i = 0; i < cfg.archs.length; i++) {
        if (cfg.archs[i].id === id) return cfg.archs[i];
      }
      return cfg.archs[0];
    }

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
              cmdWell('$', OS_DATA.mac.quarantineCmd, t) +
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
        // Amber (is-warn) until installers actually ship signed.
        return '' +
          '<aside class="dl-trust ' + (WIN_SIGNED ? 'is-ok' : 'is-warn') + '">' +
            '<div class="dl-trust-top">' +
              '<span class="dl-tbadge"><span class="dl-tdot" aria-hidden="true"></span>' + esc(t(WIN_SIGNED ? 'dl.win.trust.badge.ok' : 'dl.win.trust.badge')) + '</span>' +
              '<h3>' + esc(t('dl.win.trust.t')) + '</h3>' +
              '<p class="dl-trust-p">' + esc(t(WIN_SIGNED ? 'dl.win.trust.p.ok' : 'dl.win.trust.p')) + '</p>' +
              '<div class="dl-kv-list">' +
                '<div class="dl-kv"><span class="dl-kv-k">' + esc(t('dl.win.f1.k')) + '</span><span class="dl-kv-v">' + esc(t('dl.win.f1.v')) + '</span></div>' +
                '<div class="dl-kv"><span class="dl-kv-k">' + esc(t('dl.win.f2.k')) + '</span><span class="dl-kv-v">' + esc(t('dl.win.f2.v')) + '</span></div>' +
                '<div class="dl-kv"><span class="dl-kv-k">' + esc(t('dl.win.f3.k')) + '</span><span class="dl-kv-v">' + esc(t(WIN_SIGNED ? 'dl.win.f3.v.ok' : 'dl.win.f3.v')) + '</span></div>' +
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

    function renderStage() {
      var t = getT();
      var cfg = OS_DATA[activeOS];
      var arch = curArch(activeOS);
      var a = asset(arch.asset);
      var tagHref = RELEASES_BASE + '/tag/' + a.ver;

      var archBtns = cfg.archs.map(function (a) {
        var pressed = a.id === arch.id;
        return '<button type="button" class="dl-arch-btn" data-arch="' + a.id + '" aria-pressed="' + String(pressed) + '">' +
          esc(t(a.labelKey)) + '</button>';
      }).join('');

      stage.innerHTML = '' +
        '<div class="dl-grid" role="tabpanel" id="dl-panel-' + activeOS + '" aria-labelledby="dl-tab-' + activeOS + '">' +
          '<div class="dl-card">' +
            '<div class="dl-card-top">' +
              '<div class="dl-arch-seg" role="group" aria-label="' + esc(t('dl.arch.aria')) + '">' + archBtns + '</div>' +
              '<span class="dl-spec">' + esc(a.ver) + ' · ' + esc(a.size) + '</span>' +
            '</div>' +
            '<div class="dl-block">' +
              '<span class="dl-lbl">' + esc(t(cfg.methodKey)) + '</span>' +
              cmdWell(cfg.prompt, fillCmd(arch.cmd, a), t) +
            '</div>' +
            '<div class="dl-block">' +
              '<span class="dl-lbl">' + esc(t('dl.method.direct')) + '</span>' +
              '<div class="dl-actions">' +
                '<a class="btn btn-primary" href="' + esc(a.url) + '" rel="noopener">' +
                  ICON_DL + '<span>' + esc(t('dl.btn.dl', { file: a.file })) + '</span>' +
                '</a>' +
                '<a class="dl-link-mut" href="' + esc(tagHref) + '" rel="noopener">' + esc(t('dl.btn.releases')) + ' ↗</a>' +
              '</div>' +
            '</div>' +
            '<div class="dl-block dl-sha-box">' +
              '<span class="dl-lbl">' + esc(t('dl.sha.lbl')) + ' <span class="dl-lbl-f">· ' + esc(a.file) + '</span></span>' +
              cmdWell(cfg.prompt, fillCmd(arch.shaCmd, a), t) +
              '<div class="dl-digest-row">' +
                '<div class="dl-digest-meta">' +
                  '<span class="dl-digest-k">' + esc(t('dl.sha.digest')) + ' · <span class="dl-digest-f">' + esc(a.file) + '</span></span>' +
                  '<code class="dl-digest-v" title="' + esc(a.file) + '">' + esc(a.sha) + '</code>' +
                '</div>' +
                '<button type="button" class="dl-copy" data-copy="' + esc(a.sha) + '" aria-label="' + esc(t('dl.copy.aria')) + '">' +
                  ICON_COPY + '<span>' + esc(t('dl.copy')) + '</span>' +
                '</button>' +
              '</div>' +
            '</div>' +
          '</div>' +
          buildTrustCard(activeOS, t) +
        '</div>';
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
      var archBtn = e.target.closest('.dl-arch-btn');
      if (archBtn) {
        archByOS[activeOS] = archBtn.getAttribute('data-arch');
        renderStage();
        return;
      }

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
