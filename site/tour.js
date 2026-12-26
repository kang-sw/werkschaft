/* Werkschaft landing — 4-language tour video driven by media-data.js (window.WS_MEDIA).
 * Anything missing or invalid in the manifest renders a placeholder card that
 * links to the release page instead of an empty player. */
(function () {
  'use strict';

  var DEFAULT_FALLBACK = 'https://github.com/kang-sw/werkschaft/releases/latest';
  var KEYS = ['en', 'ko', 'ja', 'zh-Hans'];
  var SVG_NS = 'http://www.w3.org/2000/svg';

  function httpsURL(v) {
    if (typeof v !== 'string' || !v) return '';
    try {
      var u = new URL(v);
      return u.protocol === 'https:' && u.hostname ? u.href : '';
    } catch (e) { return ''; }
  }

  // Same-origin './'-relative paths or absolute https URLs.
  function assetURL(v) {
    if (typeof v === 'string' && /^\.\/[A-Za-z0-9._~\/-]+$/.test(v) && v.indexOf('..') < 0) return v;
    return httpsURL(v);
  }

  function langTag(v) {
    return typeof v === 'string' && /^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*$/.test(v) ? v : '';
  }

  function text(v, fallback) {
    return typeof v === 'string' && v.trim() ? v.trim() : fallback;
  }

  function normalizeTracks(list) {
    var out = [];
    var hasDefault = false;
    (Array.isArray(list) ? list : []).forEach(function (tr) {
      if (!tr || typeof tr !== 'object') return;
      var src = assetURL(tr.src);
      var srclang = langTag(tr.srclang);
      if (!src || !srclang) return;
      var isDefault = tr.default === true && !hasDefault;
      if (isDefault) hasDefault = true;
      out.push({
        src: src,
        srclang: srclang,
        label: text(tr.label, srclang),
        kind: tr.kind === 'captions' ? 'captions' : 'subtitles',
        isDefault: isDefault
      });
    });
    return out;
  }

  // Validate the manifest into a closed shape; invalid entries are dropped and
  // an invalid or pending src becomes '' (placeholder).
  function normalize(media) {
    var out = { fallbackUrl: DEFAULT_FALLBACK, defaultLang: '', languages: [] };
    var tour = media && typeof media === 'object' ? media.tour : null;
    if (!tour || typeof tour !== 'object') return out;
    out.fallbackUrl = httpsURL(tour.fallbackUrl) || DEFAULT_FALLBACK;
    var seen = {};
    (Array.isArray(tour.languages) ? tour.languages : []).forEach(function (l) {
      if (!l || typeof l !== 'object' || KEYS.indexOf(l.key) < 0 || seen[l.key]) return;
      seen[l.key] = true;
      out.languages.push({
        key: l.key,
        label: text(l.label, l.key),
        htmlLang: langTag(l.htmlLang) || l.key,
        src: httpsURL(l.src),
        type: typeof l.type === 'string' && /^video\/[\w.+-]+$/.test(l.type) ? l.type : 'video/mp4',
        poster: assetURL(l.poster),
        durationSec: typeof l.durationSec === 'number' && isFinite(l.durationSec) && l.durationSec > 0 ? l.durationSec : 0,
        tracks: normalizeTracks(l.tracks)
      });
    });
    out.defaultLang = seen[tour.defaultLang] ? tour.defaultLang : (out.languages[0] ? out.languages[0].key : '');
    return out;
  }

  function formatDuration(sec) {
    var s = Math.round(sec);
    var m = Math.floor(s / 60);
    var r = s % 60;
    return m + ':' + (r < 10 ? '0' : '') + r;
  }

  function el(tag, cls, txt) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (txt != null) n.textContent = txt;
    return n;
  }

  function playIcon() {
    var svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('aria-hidden', 'true');
    var path = document.createElementNS(SVG_NS, 'path');
    path.setAttribute('d', 'M9 7.2v9.6a.6.6 0 0 0 .9.5l7.6-4.8a.6.6 0 0 0 0-1L9.9 6.7a.6.6 0 0 0-.9.5z');
    path.setAttribute('fill', 'currentColor');
    svg.appendChild(path);
    return svg;
  }

  // WebKit renders an MP4's in-band mov_text track itself and ignores ::cue, so
  // every text track not backed by a <track> child is switched off.
  function disableInBandTracks(node) {
    var list = node.textTracks;
    if (!list) return;
    var own = [];
    Array.prototype.forEach.call(node.querySelectorAll('track'), function (trackEl) { own.push(trackEl.track); });
    for (var i = 0; i < list.length; i++) {
      if (own.indexOf(list[i]) < 0) list[i].mode = 'disabled';
    }
  }

  // Bind once per <video>; in-band tracks can appear after any source swap.
  function watchTextTracks(node) {
    function sweep() { disableInBandTracks(node); }
    if (node.addEventListener) node.addEventListener('loadedmetadata', sweep);
    if (node.textTracks && node.textTracks.addEventListener) node.textTracks.addEventListener('addtrack', sweep);
  }

  window.WsTour = function (getT, getSiteLang) {
    var stage = document.getElementById('tour-stage');
    var switcher = document.getElementById('tour-langs');
    var meta = document.getElementById('tour-meta');
    if (!stage) return { render: function () {} };

    var data = normalize(window.WS_MEDIA);
    var picked = '';     // explicit viewer choice; survives site-language changes
    var failed = {};     // languages whose video failed to load in this session
    var video = null;    // mounted <video>, if any
    var mounted = null;  // entry currently loaded into the video

    function find(key) {
      for (var i = 0; i < data.languages.length; i++) if (data.languages[i].key === key) return data.languages[i];
      return null;
    }

    function currentKey() {
      if (picked && find(picked)) return picked;
      var site = getSiteLang();
      return find(site) ? site : data.defaultLang;
    }

    function teardownVideo() {
      if (!video) return;
      video.pause();
      while (video.firstChild) video.removeChild(video.firstChild);
      video.removeAttribute('src');
      video.load();
      video = null;
      mounted = null;
    }

    function fill(entry, t) {
      video.pause();
      while (video.firstChild) video.removeChild(video.firstChild);
      video.removeAttribute('src');
      if (entry.poster) video.setAttribute('poster', entry.poster);
      else video.removeAttribute('poster');
      video.setAttribute('lang', entry.htmlLang);
      video.setAttribute('aria-label', t('tour.video.aria', { lang: entry.label }));
      var source = document.createElement('source');
      source.src = entry.src;
      source.type = entry.type;
      source.addEventListener('error', function () {
        // Ignore errors from a source that was already swapped out.
        if (!video || source.parentNode !== video) return;
        failed[entry.key] = true;
        renderStage();
      });
      video.appendChild(source);
      entry.tracks.forEach(function (tr) {
        var track = document.createElement('track');
        track.kind = tr.kind;
        track.src = tr.src;
        track.srclang = tr.srclang;
        track.label = tr.label;
        if (tr.isDefault) track.default = true;
        video.appendChild(track);
      });
      mounted = entry;
      video.load();
      disableInBandTracks(video);
    }

    function mountVideo(entry, t) {
      if (!video) {
        video = document.createElement('video');
        video.className = 'tour-video';
        video.controls = true;
        video.setAttribute('playsinline', '');
        video.setAttribute('preload', 'metadata');
        watchTextTracks(video);
        stage.replaceChildren(video);
        stage.classList.remove('is-ph');
        stage.classList.add('is-video');
      }
      if (mounted !== entry) fill(entry, t);
      else video.setAttribute('aria-label', t('tour.video.aria', { lang: entry.label }));
    }

    function mountPlaceholder(entry, t) {
      teardownVideo();
      var broken = Boolean(entry && failed[entry.key]);
      var card = el('div', 'tour-ph');
      var ic = el('span', 'tour-ph-ic');
      ic.appendChild(playIcon());
      card.appendChild(ic);
      if (entry) {
        var chip = el('span', 'tour-ph-chip', entry.label);
        chip.setAttribute('lang', entry.htmlLang);
        card.appendChild(chip);
      }
      card.appendChild(el('h3', 'tour-ph-t', t(broken ? 'tour.err.t' : 'tour.ph.t')));
      card.appendChild(el('p', 'tour-ph-p', t(broken ? 'tour.err.p' : 'tour.ph.p')));
      var link = el('a', 'btn btn-soft tour-ph-link', t('tour.ph.link'));
      link.href = data.fallbackUrl;
      link.target = '_blank';
      link.rel = 'noopener';
      card.appendChild(link);
      stage.replaceChildren(card);
      stage.classList.remove('is-video');
      stage.classList.add('is-ph');
    }

    function renderSwitcher(key, t) {
      if (!switcher) return;
      if (data.languages.length < 2) { switcher.hidden = true; return; }
      if (!switcher.childElementCount) {
        data.languages.forEach(function (entry) {
          var b = el('button', null, entry.label);
          b.type = 'button';
          b.setAttribute('data-tour-lang', entry.key);
          b.setAttribute('lang', entry.htmlLang);
          b.addEventListener('click', function () {
            if (currentKey() === entry.key) return;
            picked = entry.key;
            render();
          });
          switcher.appendChild(b);
        });
      }
      switcher.setAttribute('aria-label', t('tour.lang.aria'));
      Array.prototype.forEach.call(switcher.children, function (b) {
        b.setAttribute('aria-pressed', String(b.getAttribute('data-tour-lang') === key));
      });
      switcher.hidden = false;
    }

    function renderMeta(entry) {
      if (!meta) return;
      var playing = Boolean(video && entry && mounted === entry);
      meta.textContent = playing ? entry.label + (entry.durationSec ? ' · ' + formatDuration(entry.durationSec) : '') : '';
      meta.hidden = !playing;
    }

    function renderStage() {
      var t = getT();
      var entry = find(currentKey());
      if (entry && entry.src && !failed[entry.key]) mountVideo(entry, t);
      else mountPlaceholder(entry, t);
      renderMeta(entry);
    }

    function render() {
      renderSwitcher(currentKey(), getT());
      renderStage();
    }

    return { render: render };
  };
  window.WsTour.normalize = normalize;
})();
