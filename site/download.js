/* Werkschaft landing v2 (Piece 4) — Interactive OS Switcher, Copy-to-Clipboard & Signing Posture. */
(function () {
  'use strict';

  var ICON_COPY = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="5.2" y="5.2" width="8" height="8.6" rx="1.6"/><path d="M10.8 5.2V3.6A1.4 1.4 0 0 0 9.4 2.2H3.6A1.4 1.4 0 0 0 2.2 3.6v6.2a1.4 1.4 0 0 0 1.4 1.4h1.6"/></svg>';
  var ICON_CHECK = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 8.5l3.2 3.1L13 4.6"/></svg>';
  var ICON_DL = '<svg class="ic" aria-hidden="true"><use href="#i-dl"/></svg>';
  var ICON_DOWN = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 6l4 4 4-4"/></svg>';

  var RELEASES_BASE = 'https://github.com/kang-sw/werkschaft/releases';

  // Real assets published by .github/workflows/ws-mcp-release.yml and
  // werkschaft-tauri-build.yml. Sizes and digests are pinned to the version
  // app.js passes in (v0.53.2); bump them together with that version.
  // `{u}` expands to the pinned release download base URL.
  var OS_DATA = {
    mac: {
      methodKey: 'dl.method.cli',
      prompt: '$',
      defaultArch: 'arm64',
      archs: [
        {
          id: 'arm64',
          labelKey: 'dl.mac.arch.arm',
          file: 'Werkschaft-darwin-arm64.app.tar.gz',
          size: '23.8 MB',
          sha: 'ac8793cb9c636cc44192e8a5841c437a5b5f33744ebe99253d79f90f7d2995ff',
          cmd: 'curl -fLO {u}Werkschaft-darwin-arm64.app.tar.gz && tar -xzf Werkschaft-darwin-arm64.app.tar.gz -C /Applications',
          shaCmd: 'shasum -a 256 Werkschaft-darwin-arm64.app.tar.gz'
        }
      ],
      quarantineCmd: 'xattr -dr com.apple.quarantine /Applications/Werkschaft.app'
    },
    win: {
      methodKey: 'dl.method.cli',
      prompt: '>',
      defaultArch: 'x64',
      archs: [
        {
          id: 'x64',
          labelKey: 'dl.win.arch.x64',
          file: 'Werkschaft-win32-x64-setup.exe',
          alt: 'Werkschaft-win32-x64.msi',
          size: '19.7 MB',
          sha: '7c0f22a9d7d5583a9fe65b27cd59e5fd28f9bb30f6dd795fc9a9f4cd662c7553',
          cmd: 'curl.exe -fLO {u}Werkschaft-win32-x64-setup.exe',
          shaCmd: 'Get-FileHash .\\Werkschaft-win32-x64-setup.exe -Algorithm SHA256'
        }
      ]
    },
    lin: {
      methodKey: 'dl.method.cli',
      prompt: '$',
      defaultArch: 'x64',
      archs: [
        {
          id: 'x64',
          labelKey: 'dl.lin.arch.x64',
          file: 'ws-mcp-linux-amd64',
          size: '47.2 MB',
          sha: 'd2bb6a6f908e778c560dbe1d624df383dc973a757b79546dd8b5900c7863d6e9',
          cmd: 'curl -fLO {u}ws-mcp-linux-amd64 && chmod +x ws-mcp-linux-amd64',
          shaCmd: 'curl -fLO {u}SHA256SUMS && sha256sum -c --ignore-missing SHA256SUMS'
        },
        {
          id: 'arm64',
          labelKey: 'dl.lin.arch.arm',
          file: 'ws-mcp-linux-arm64',
          size: '45.1 MB',
          sha: '0893e72b6833a4e6d154956fac8044627f2aef9f755a5d07c9033243a23d9b66',
          cmd: 'curl -fLO {u}ws-mcp-linux-arm64 && chmod +x ws-mcp-linux-arm64',
          shaCmd: 'curl -fLO {u}SHA256SUMS && sha256sum -c --ignore-missing SHA256SUMS'
        }
      ]
    }
  };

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

    var ver = version || 'v0.53.2';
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
        return '' +
          '<aside class="dl-trust is-ok">' +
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

    function renderStage() {
      var t = getT();
      var cfg = OS_DATA[activeOS];
      var arch = curArch(activeOS);
      var base = RELEASES_BASE + '/download/' + ver + '/';
      var fill = function (s) { return s.split('{u}').join(base); };
      var dlHref = base + arch.file;
      var altHref = arch.alt ? (base + arch.alt) : '';
      var tagHref = RELEASES_BASE + '/tag/' + ver;

      var archBtns = cfg.archs.map(function (a) {
        var pressed = a.id === arch.id;
        return '<button type="button" class="dl-arch-btn" data-arch="' + a.id + '" aria-pressed="' + String(pressed) + '">' +
          esc(t(a.labelKey)) + '</button>';
      }).join('');

      var altBtn = arch.alt
        ? '<a class="btn btn-soft" href="' + esc(altHref) + '" rel="noopener">' + esc(t('dl.btn.alt')) + '</a>'
        : '';

      stage.innerHTML = '' +
        '<div class="dl-grid" role="tabpanel" id="dl-panel-' + activeOS + '" aria-labelledby="dl-tab-' + activeOS + '">' +
          '<div class="dl-card">' +
            '<div class="dl-card-top">' +
              '<div class="dl-arch-seg" role="group" aria-label="' + esc(t('dl.arch.aria')) + '">' + archBtns + '</div>' +
              '<span class="dl-spec">' + esc(ver) + ' · ' + esc(arch.size) + '</span>' +
            '</div>' +
            '<div class="dl-block">' +
              '<span class="dl-lbl">' + esc(t(cfg.methodKey)) + '</span>' +
              cmdWell(cfg.prompt, fill(arch.cmd), t) +
            '</div>' +
            '<div class="dl-block">' +
              '<span class="dl-lbl">' + esc(t('dl.method.direct')) + '</span>' +
              '<div class="dl-actions">' +
                '<a class="btn btn-primary" href="' + esc(dlHref) + '" rel="noopener">' +
                  ICON_DL + '<span>' + esc(t('dl.btn.dl', { file: arch.file })) + '</span>' +
                '</a>' +
                altBtn +
                '<a class="dl-link-mut" href="' + esc(tagHref) + '" rel="noopener">' + esc(t('dl.btn.releases')) + ' ↗</a>' +
              '</div>' +
            '</div>' +
            '<div class="dl-block dl-sha-box">' +
              '<span class="dl-lbl">' + esc(t('dl.sha.lbl')) + '</span>' +
              cmdWell(cfg.prompt, fill(arch.shaCmd), t) +
              '<div class="dl-digest-row">' +
                '<div class="dl-digest-meta">' +
                  '<span class="dl-digest-k">' + esc(t('dl.sha.digest')) + '</span>' +
                  '<code class="dl-digest-v">' + esc(arch.sha) + '</code>' +
                '</div>' +
                '<button type="button" class="dl-copy" data-copy="' + esc(arch.sha) + '" aria-label="' + esc(t('dl.copy.aria')) + '">' +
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
