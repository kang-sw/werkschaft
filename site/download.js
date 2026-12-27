/* Werkschaft — desktop downloads and source build prompt. */
(function () {
  'use strict';

  var RELEASES = 'https://github.com/kang-sw/werkschaft/releases';
  var FORMATS = {
    macDmg: 'Werkschaft-darwin-arm64.dmg',
    winSetup: 'Werkschaft-win32-x64-setup.exe',
    winMsi: 'Werkschaft-win32-x64.msi',
    winPortable: 'Werkschaft-win32-x64-portable.zip',
    linuxAppImage: 'Werkschaft-linux-x64.AppImage'
  };
  var OS_FORMATS = {
    mac: ['macDmg'],
    win: ['winSetup', 'winMsi', 'winPortable'],
    lin: ['linuxAppImage']
  };

  // A partial Latest release must never borrow a file or digest from another tag.
  function readRelease(data) {
    var release = { version: '', assets: {}, sums: '' };
    if (!data || typeof data.version !== 'string' || !/^v\d+\.\d+\.\d+$/.test(data.version) ||
        !data.assets || typeof data.assets !== 'object' || Array.isArray(data.assets)) return release;

    var prefix = RELEASES + '/download/' + data.version + '/';
    Object.keys(FORMATS).forEach(function (key) {
      var a = data.assets[key];
      if (!a || a.name !== FORMATS[key] || a.url !== prefix + a.name ||
          typeof a.sha256 !== 'string' || !/^[0-9a-f]{64}$/.test(a.sha256) ||
          !Number.isSafeInteger(a.size) || a.size <= 0) return;
      release.version = data.version;
      release.assets[key] = {
        file: a.name, url: a.url, sha: a.sha256, size: (a.size / 1048576).toFixed(1) + ' MB'
      };
    });
    var sums = data.assets.sha256sums;
    if (release.version && sums && sums.name === 'Werkschaft-SHA256SUMS' && sums.url === prefix + sums.name) {
      release.sums = sums.url;
    }
    return release;
  }

  function shaCommand(os, file) {
    if (os === 'win') return 'Get-FileHash .\\' + file + ' -Algorithm SHA256';
    return (os === 'mac' ? 'shasum -a 256 ' : 'sha256sum ') + file;
  }

  function byId(id) { return document.getElementById(id); }

  function esc(s) {
    return String(s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  async function copyText(text) {
    try {
      if (navigator.clipboard && window.isSecureContext) {
        await navigator.clipboard.writeText(text);
        return true;
      }
    } catch (e) { /* Try the selection-based fallback. */ }
    var previous = document.activeElement;
    var field = document.createElement('textarea');
    try {
      field.value = text;
      field.readOnly = true;
      field.style.cssText = 'position:fixed;top:0;left:-9999px';
      document.body.appendChild(field);
      field.select();
      return document.execCommand('copy');
    } catch (e) {
      return false;
    } finally {
      field.remove();
      if (previous) previous.focus({ preventScroll: true });
    }
  }

  window.WsDownload = function (getT, detectedOS) {
    var root = byId('download');
    var stage = byId('dl-stage');
    if (!root || !stage) return { render: function () {} };

    var release = readRelease(window.WS_RELEASE);
    var tabs = Array.from(root.querySelectorAll('.dl-os-tab'));
    var activeOS = Object.hasOwn(OS_FORMATS, detectedOS) ? detectedOS : 'mac';
    var windowsFormat = OS_FORMATS.win.find(function (key) { return release.assets[key]; });
    var copiedButton, copyTimer, copyGeneration = 0;

    function resetFeedback() {
      copyGeneration++;
      clearTimeout(copyTimer);
      if (!copiedButton) return;
      copiedButton.textContent = getT()(copiedButton.dataset.i18n);
      copiedButton.closest('.dl-card, .bfs-card').querySelector('.dl-feedback').textContent = '';
      copiedButton = null;
    }

    root.querySelectorAll('[data-copy]').forEach(function (button) {
      button.addEventListener('click', async function () {
        resetFeedback();
        var generation = copyGeneration;
        var copied = await copyText(byId(button.dataset.copy).textContent);
        if (generation !== copyGeneration) return;
        copiedButton = button;
        var status = button.closest('.dl-card, .bfs-card').querySelector('.dl-feedback');
        status.classList.toggle('is-error', !copied);
        status.textContent = getT()(copied ? 'dl.copied' : 'dl.failed');
        if (copied) {
          button.textContent = status.textContent;
          copyTimer = setTimeout(resetFeedback, 1800);
        }
      });
    });

    function row(key) {
      var t = getT();
      var asset = release.assets[key];
      var title = t('dl.' + key + '.title');
      var badge = key === 'winSetup' && asset ? '<span class="dl-fmt-tag">' + esc(t('dl.rec')) + '</span>' : '';
      var description = t('dl.' + key + '.sub') + (asset ? ' · ' + asset.size : '');
      var label = '<span class="dl-meta-title-row"><span class="dl-meta-title">' + esc(title) + '</span>' + badge + '</span>' +
        '<span class="dl-meta-sub">' + esc(description) + '</span>';
      var meta = '<div class="dl-meta">' + label + '</div>';
      var action = '<button type="button" class="btn btn-tonal" disabled aria-disabled="true" data-format="' + key + '">' +
        esc(t('dl.unavailable.short')) + '</button>';
      if (asset) {
        if (activeOS === 'win') {
          meta = '<button type="button" class="dl-fmt-pick" data-win-fmt="' + key + '" aria-controls="dl-sha dl-verify-details"' +
            ' aria-label="' + esc(t('dl.pick', { file: title })) + '">' + label + '</button>';
        }
        var style = key === 'winMsi' || key === 'winPortable' ? 'is-secondary-blue' : 'btn-primary';
        action = '<a class="btn ' + style + '" data-format="' + key + '" href="' + esc(asset.url) +
          '" aria-label="' + esc(t('dl.btn.dl', { file: asset.file })) + '">' +
          '<svg aria-hidden="true"><use href="#ic-dl"/></svg><span>' + esc(asset.file) + '</span></a>';
      }
      return '<div class="' + (activeOS === 'win' ? 'dl-fmt-row' : 'dl-main-row') + '">' + meta + action + '</div>';
    }

    function showVerification(key) {
      resetFeedback();
      stage.querySelectorAll('[data-win-fmt]').forEach(function (pick) {
        var selected = String(pick.dataset.winFmt === key);
        pick.setAttribute('aria-pressed', selected);
        pick.parentElement.dataset.selected = selected;
      });
      var asset = release.assets[key];
      var t = getT();
      byId('dl-sha').hidden = byId('dl-verify-details').hidden = !asset;
      byId('dl-sha-lbl').textContent = asset ? t('dl.sha.lbl') + ' · ' + asset.file : '';
      byId('dl-sha-val').textContent = asset ? asset.sha : '';
      byId('dl-cmd').textContent = asset ? shaCommand(activeOS, asset.file) : '';
      byId('dl-hint').textContent = asset ? t('dl.' + key + '.hint') : '';
      // Keep execute permission separate from the command copied for verification.
      var chmod = byId('dl-chmod');
      chmod.hidden = !asset || activeOS !== 'lin';
      chmod.textContent = chmod.hidden ? '' : 'chmod +x ' + asset.file;
    }

    function render() {
      var t = getT();
      var link = byId('dl-release');
      link.textContent = release.version || t('dl.latest');
      link.href = RELEASES + (release.version ? '/tag/' + release.version : '/latest');
      var sums = byId('dl-sums');
      sums.hidden = !release.sums;
      if (release.sums) sums.href = release.sums;

      tabs.forEach(function (tab) {
        var active = tab.dataset.os === activeOS;
        tab.setAttribute('aria-selected', String(active));
        tab.tabIndex = active ? 0 : -1;
      });
      byId('dl-panel').setAttribute('aria-labelledby', 'dl-tab-' + activeOS);
      var keys = OS_FORMATS[activeOS];
      var selected = activeOS === 'win' ? windowsFormat : keys[0];
      var note = release.assets[selected] ? '' : t(release.version ? 'dl.unavailable' : 'dl.unknown', { ver: release.version });
      stage.innerHTML = keys.map(row).join('') + (note ? '<p class="dl-hint">' + esc(note) + '</p>' : '');
      showVerification(selected);
      byId('dl-tabs').hidden = byId('dl-panel').hidden = byId('bfs-copy-btn').hidden = false;
    }

    tabs.forEach(function (tab, i) {
      tab.addEventListener('click', function () {
        activeOS = tab.dataset.os;
        render();
      });
      tab.addEventListener('keydown', function (event) {
        var next;
        if (event.key === 'ArrowRight') next = (i + 1) % tabs.length;
        else if (event.key === 'ArrowLeft') next = (i + tabs.length - 1) % tabs.length;
        else if (event.key === 'Home') next = 0;
        else if (event.key === 'End') next = tabs.length - 1;
        else return;
        event.preventDefault();
        tabs[next].click();
        tabs[next].focus();
      });
    });

    // Keep the real link and keyboard selector mounted while updating their shared preview.
    function selectWindowsFormat(event) {
      var action = event.target.closest('[data-win-fmt], a[data-format]');
      if (!action || activeOS !== 'win') return;
      windowsFormat = action.dataset.winFmt || action.dataset.format;
      showVerification(windowsFormat);
    }
    stage.addEventListener('click', selectWindowsFormat);
    stage.addEventListener('auxclick', selectWindowsFormat);

    return { render: render };
  };
})();
