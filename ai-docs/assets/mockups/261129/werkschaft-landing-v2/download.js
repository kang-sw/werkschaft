/* Werkschaft landing v2 (Piece 4) — Interactive OS Switcher, Copy-to-Clipboard & Signing Posture. */
(function () {
  'use strict';

  var ICON_COPY = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="5.2" y="5.2" width="8" height="8.6" rx="1.6"/><path d="M10.8 5.2V3.6A1.4 1.4 0 0 0 9.4 2.2H3.6A1.4 1.4 0 0 0 2.2 3.6v6.2a1.4 1.4 0 0 0 1.4 1.4h1.6"/></svg>';
  var ICON_CHECK = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 8.5l3.2 3.1L13 4.6"/></svg>';
  var ICON_DL = '<svg class="ic" aria-hidden="true"><use href="#i-dl"/></svg>';
  var ICON_DOWN = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 6l4 4 4-4"/></svg>';

  var RELEASES_BASE = 'https://github.com/kang-sw/werkschaft/releases';

  var OS_DATA = {
    mac: {
      methodKey: 'dl.method.pkg',
      prompt: '$',
      pkgCmd: 'brew tap kang-sw/tap && brew install --cask werkschaft',
      defaultArch: 'arm64',
      archs: [
        {
          id: 'arm64',
          labelKey: 'dl.mac.arch.arm',
          file: 'Werkschaft-macOS-arm64.dmg',
          size: '46.8 MB',
          sha: '8f3c4e2a91b07d65c3e8f1a4b2d9071e4c6a5b8d2f0e91a3c7d4b6e2f8a109c4',
          shaCmd: 'shasum -a 256 Werkschaft-macOS-arm64.dmg'
        },
        {
          id: 'x64',
          labelKey: 'dl.mac.arch.x64',
          file: 'Werkschaft-macOS-x64.dmg',
          size: '49.1 MB',
          sha: '3a7e19c4d20f8b61e5a9c3f7024d8b16a9f0c4e2d7b3185f6e9a2c40d8b173e5',
          shaCmd: 'shasum -a 256 Werkschaft-macOS-x64.dmg'
        }
      ],
      quarantineCmd: 'xattr -dr com.apple.quarantine /Applications/Werkschaft.app'
    },
    win: {
      methodKey: 'dl.method.pkg',
      prompt: '>',
      pkgCmd: 'winget install kang-sw.Werkschaft',
      defaultArch: 'x64',
      archs: [
        {
          id: 'x64',
          labelKey: 'dl.win.arch.x64',
          file: 'Werkschaft-Windows-x64.exe',
          portable: 'Werkschaft-Windows-x64.zip',
          size: '44.3 MB',
          sha: 'c4b29e70a51d83f6e204b9a7c1d8f3506a2e9c47b1d0f835e6a4c291b7f0d38e',
          shaCmd: 'Get-FileHash .\\Werkschaft-Windows-x64.exe -Algorithm SHA256'
        },
        {
          id: 'arm64',
          labelKey: 'dl.win.arch.arm',
          file: 'Werkschaft-Windows-arm64.exe',
          portable: 'Werkschaft-Windows-arm64.zip',
          size: '42.9 MB',
          sha: '5d91f3a8c04e72b6d18a5f39e2c074b8a6f1d3e9c5072b48a1e6f9c3d704b28a',
          shaCmd: 'Get-FileHash .\\Werkschaft-Windows-arm64.exe -Algorithm SHA256'
        }
      ]
    },
    lin: {
      methodKey: 'dl.method.sh',
      prompt: '$',
      pkgCmd: 'curl -fsSL https://werkschaft.github.io/install.sh | sh',
      defaultArch: 'x64',
      archs: [
        {
          id: 'x64',
          labelKey: 'dl.lin.arch.x64',
          file: 'Werkschaft-Linux-x64.tar.gz',
          size: '38.4 MB',
          sha: '7b04e9d2c61a58f3b920d7e4a1c863f5d209b4e7a3c1f865d0e2a9c4b7f138d6',
          shaCmd: 'sha256sum Werkschaft-Linux-x64.tar.gz'
        },
        {
          id: 'arm64',
          labelKey: 'dl.lin.arch.arm',
          file: 'Werkschaft-Linux-arm64.tar.gz',
          size: '36.9 MB',
          sha: '1e68a4f0b93c27d5e801f4a6c2b975d3e084a1f6c9b2d753e8a0f4c6b1d927e3',
          shaCmd: 'sha256sum Werkschaft-Linux-arm64.tar.gz'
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
      var dlHref = RELEASES_BASE + '/download/' + ver + '/' + arch.file;
      var portableHref = arch.portable ? (RELEASES_BASE + '/download/' + ver + '/' + arch.portable) : '';
      var tagHref = RELEASES_BASE + '/tag/' + ver;

      var archBtns = cfg.archs.map(function (a) {
        var pressed = a.id === arch.id;
        return '<button type="button" class="dl-arch-btn" data-arch="' + a.id + '" aria-pressed="' + String(pressed) + '">' +
          esc(t(a.labelKey)) + '</button>';
      }).join('');

      var portableBtn = arch.portable
        ? '<a class="btn btn-soft" href="' + esc(portableHref) + '" rel="noopener">' + esc(t('dl.btn.portable')) + '</a>'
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
              cmdWell(cfg.prompt, cfg.pkgCmd, t) +
            '</div>' +
            '<div class="dl-block">' +
              '<span class="dl-lbl">' + esc(t('dl.method.direct')) + '</span>' +
              '<div class="dl-actions">' +
                '<a class="btn btn-primary" href="' + esc(dlHref) + '" rel="noopener">' +
                  ICON_DL + '<span>' + esc(t('dl.btn.dl', { file: arch.file })) + '</span>' +
                '</a>' +
                portableBtn +
                '<a class="dl-link-mut" href="' + esc(tagHref) + '" rel="noopener">' + esc(t('dl.btn.releases')) + ' ↗</a>' +
              '</div>' +
            '</div>' +
            '<div class="dl-block dl-sha-box">' +
              '<span class="dl-lbl">' + esc(t('dl.sha.lbl')) + '</span>' +
              cmdWell(cfg.prompt, arch.shaCmd, t) +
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
