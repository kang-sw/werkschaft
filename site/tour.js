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

  var icons = {
    play: 'M7 4v16l13-8z',
    pause: 'M6 4h4v16H6zM14 4h4v16h-4z',
    sound: 'M3 9h4l5-5v16l-5-5H3zM15 8a5 5 0 0 1 0 8v-2a3 3 0 0 0 0-4zM17 4a9 9 0 0 1 0 16v-2a7 7 0 0 0 0-12z',
    muted: 'M3 9h4l5-5v16l-5-5H3zM15 10l1.5-1.5 2 2 2-2L22 10l-2 2 2 2-1.5 1.5-2-2-2 2L15 14l2-2z',
    expand: 'M3 3h7v2H5v5H3zM14 3h7v7h-2V5h-5zM3 14h2v5h5v2H3zM19 14h2v7h-7v-2h5z',
    shrink: 'M8 3h2v7H3V8h5zM14 3h2v5h5v2h-7zM3 14h7v7H8v-5H3zM14 14h7v2h-5v5h-2z'
  };

  function icon(name) {
    var svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('aria-hidden', 'true');
    var path = document.createElementNS(SVG_NS, 'path');
    path.setAttribute('d', icons[name]);
    path.setAttribute('fill', 'currentColor');
    svg.appendChild(path);
    return svg;
  }

  function label(node, value) {
    node.setAttribute('aria-label', value);
    node.title = value;
  }

  function button(cls) {
    var node = el('button', cls);
    node.type = 'button';
    return node;
  }

  function slider(cls, step) {
    var node = el('input', cls);
    node.type = 'range';
    node.min = 0;
    node.max = 1;
    node.step = step;
    return node;
  }

  // WebKit may add an MP4 mov_text track after metadata or fullscreen entry.
  function disableInBandTracks(video, tracks) {
    var list = video.textTracks;
    if (!list) return;
    for (var i = 0; i < list.length; i++) {
      var track = list[i];
      if (track.mode !== 'disabled' && !tracks.some(function (node) { return node.track === track; })) {
        track.mode = 'disabled';
      }
    }
  }

  function captions(video, tracks, strip, cc, box, on) {
    var selected = tracks.find(function (node) { return node.default; }) || null;
    var native = false;
    var off = el('option');
    strip.appendChild(el('span', 'tour-cc-lbl', 'CC'));
    var choices = tracks.concat(null).map(function (node) {
      var value = node ? node.srclang : 'off';
      var option = node ? el('option', null, node.label) : off;
      option.value = value;
      var b = button('tour-cc-btn');
      b.setAttribute('data-ttrack', value);
      if (node) {
        option.setAttribute('lang', value);
        b.setAttribute('lang', value);
        b.textContent = node.label;
        if (node.track) on(node.track, 'cuechange', paint);
      }
      cc.appendChild(option);
      strip.appendChild(b);
      on(b, 'click', function () { selected = node; sync(); });
      return b;
    });

    function paint() {
      var cues = !native && selected && selected.track && selected.track.activeCues;
      box.textContent = cues ? Array.from(cues, function (cue) { return cue.text; }).join('\n') : '';
      box.hidden = !box.textContent;
    }

    function sync() {
      disableInBandTracks(video, tracks);
      tracks.forEach(function (node) {
        var mode = node === selected ? (native ? 'showing' : 'hidden') : 'disabled';
        if (node.track && node.track.mode !== mode) node.track.mode = mode;
      });
      cc.value = selected ? selected.srclang : 'off';
      choices.forEach(function (b) {
        b.setAttribute('aria-pressed', String(b.getAttribute('data-ttrack') === cc.value));
      });
      if (selected) box.setAttribute('lang', selected.srclang);
      paint();
    }

    strip.hidden = cc.hidden = !video.textTracks || !tracks.length;
    on(cc, 'change', function () {
      selected = tracks.find(function (node) { return node.srclang === cc.value; }) || null;
      sync();
    });
    // Native video fullscreen cannot display the HTML overlay. Container
    // fullscreen keeps the overlay and never enables native captions.
    on(video, 'webkitbeginfullscreen', function () {
      var fullscreen = document.fullscreenElement || document.webkitFullscreenElement;
      native = !fullscreen || fullscreen === video;
      sync();
    });
    on(video, 'webkitendfullscreen', function () { native = false; sync(); });
    if (video.textTracks && video.textTracks.addEventListener) {
      on(video.textTracks, 'addtrack', sync);
      on(video.textTracks, 'change', sync);
    }
    sync();
    return {
      sync: sync,
      translate: function (t) {
        label(cc, t('tour.captions'));
        strip.setAttribute('aria-label', t('tour.captions'));
        off.textContent = choices[choices.length - 1].textContent = t('tour.off');
      }
    };
  }

  // One set of controls and listeners per source. A playable swap retains the
  // video node (and its volume), while detaching every old source callback.
  function player(stage, switcher, video, entry, getT, fail) {
    var cleanup = [];
    function on(target, type, fn) {
      target.addEventListener(type, fn);
      cleanup.push(function () { target.removeEventListener(type, fn); });
    }
    if (entry.poster) video.setAttribute('poster', entry.poster);
    else video.removeAttribute('poster');
    video.setAttribute('lang', entry.htmlLang);
    var source = el('source');
    source.src = entry.src;
    source.type = entry.type;
    on(source, 'error', function () { if (source.parentNode === video) fail(); });
    on(video, 'error', function () { if (video.error) fail(); });
    video.appendChild(source);
    var tracks = entry.tracks.map(function (tr) {
      var node = el('track');
      node.kind = tr.kind;
      node.src = tr.src;
      node.srclang = tr.srclang;
      node.label = tr.label;
      node.default = tr.isDefault;
      return video.appendChild(node);
    });

    var strip = el('div', 'tour-cc-strip');
    strip.setAttribute('role', 'group');
    if (switcher) switcher.parentNode.appendChild(strip);
    var box = el('span', 'tour-caption-box');
    var controls = el('div', 'tour-controls');
    var seek = slider('tour-seek', 1);
    var row = el('div', 'tour-ctrl-row');
    var play = button('tour-play');
    var mute = button('tour-mute');
    var volume = slider('tour-volume', 0.05);
    var time = el('span', 'tour-time');
    var cc = el('select', 'tour-cc');
    var fs = button('tour-fullscreen');
    row.replaceChildren(play, mute, volume, time, cc, fs);
    controls.replaceChildren(seek, row);
    stage.replaceChildren(video, box, controls);
    var subs = captions(video, tracks, strip, cc, box, on);

    function updateTime() {
      var duration = isFinite(video.duration) && video.duration > 0 ? video.duration : 0;
      var current = Math.floor(video.currentTime || 0);
      seek.disabled = !duration;
      seek.max = duration || entry.durationSec || 1;
      seek.value = current;
      time.textContent = formatDuration(current) + ' / ' + formatDuration(duration || entry.durationSec);
      seek.setAttribute('aria-valuetext', time.textContent);
    }
    function updatePlay() {
      label(play, getT()(video.paused ? 'tour.play' : 'tour.pause'));
      play.replaceChildren(icon(video.paused ? 'play' : 'pause'));
    }
    function updateVolume() {
      var silent = video.muted || video.volume === 0;
      label(mute, getT()(silent ? 'tour.unmute' : 'tour.mute'));
      mute.replaceChildren(icon(silent ? 'muted' : 'sound'));
      volume.value = video.muted ? 0 : video.volume;
      volume.setAttribute('aria-valuetext', Math.round(volume.value * 100) + '%');
    }
    function togglePlay() {
      if (!video.paused) video.pause();
      else video.play().catch(updatePlay);
    }

    var idleTimer;
    var keyboard = false;
    var dragging = null;
    var seeking = false;
    var picking = false;
    var revealTap = false;

    function showControls() {
      clearTimeout(idleTimer);
      idleTimer = null;
      if (stage.classList.contains('is-controls-hidden')) stage.classList.remove('is-controls-hidden');
    }
    function activity() {
      showControls();
      if (video.paused || video.ended || seeking || video.seeking || dragging !== null || picking) return;
      idleTimer = setTimeout(function () {
        idleTimer = null;
        if (video.paused || video.ended || (keyboard && controls.contains(document.activeElement))) return;
        stage.classList.add('is-controls-hidden');
      }, 2500);
    }
    cleanup.push(showControls);
    on(video, 'play', activity);
    on(video, 'pause', showControls);
    on(video, 'ended', showControls);
    on(video, 'volumechange', activity);
    on(volume, 'input', activity);
    on(stage, 'pointermove', activity);
    on(controls, 'focusin', activity);
    // Hiding can itself blur a pointer-focused control. Only keyboard focus
    // needs to restart the timer on its way out.
    on(controls, 'focusout', function () { if (keyboard) activity(); });
    // Reveal before Tab's default action skips visibility:hidden controls.
    on(document, 'keydown', function () {
      keyboard = true;
      revealTap = false;
      activity();
    });
    function touchOnHiddenVideo(event) {
      if (event.target !== video || !stage.classList.contains('is-controls-hidden')) return false;
      return event.pointerType ? event.pointerType === 'touch' :
        event.detail > 0 && window.matchMedia('(pointer: coarse)').matches;
    }
    on(stage, 'pointerdown', function (event) {
      keyboard = false;
      // A move can reveal the bar between touch-down and the synthesized click.
      revealTap = touchOnHiddenVideo(event);
      if (event.target === seek || event.target === volume) dragging = event.pointerId;
      if (event.target === cc) picking = true;
      activity();
    });
    function release(event) {
      if (event.type === 'pointercancel') revealTap = false;
      if (dragging === null || (event.type !== 'blur' && event.pointerId !== dragging)) return;
      dragging = null;
      endSeek();
    }
    on(document, 'pointerup', release);
    on(document, 'pointercancel', release);
    on(window, 'blur', release);
    function startSeek() { seeking = true; activity(); }
    function endSeek() { seeking = false; activity(); }
    on(video, 'seeking', startSeek);
    on(video, 'seeked', endSeek);
    on(seek, 'input', startSeek);
    on(seek, 'change', endSeek);
    on(cc, 'focus', function () { picking = true; activity(); });
    function endPick() { picking = false; activity(); }
    on(cc, 'change', endPick);
    on(cc, 'blur', function () { if (picking) endPick(); });
    on(video, 'click', function (event) {
      var reveal = revealTap || touchOnHiddenVideo(event);
      revealTap = false;
      activity();
      if (!reveal) togglePlay();
    });

    on(video, 'loadedmetadata', function () { subs.sync(); updateTime(); });
    on(video, 'durationchange', updateTime);
    on(video, 'timeupdate', updateTime);
    on(video, 'play', updatePlay);
    on(video, 'pause', updatePlay);
    on(video, 'volumechange', updateVolume);
    on(play, 'click', togglePlay);
    on(seek, 'input', function () { video.currentTime = Number(seek.value); });
    on(mute, 'click', function () {
      if (video.volume === 0) {
        video.volume = 1;
        video.muted = false;
      } else video.muted = !video.muted;
    });
    on(volume, 'input', function () {
      video.volume = Number(volume.value);
      video.muted = false;
      updateVolume();
    });

    var request = document.fullscreenEnabled !== false && stage.requestFullscreen;
    if (!request && document.webkitFullscreenEnabled !== false) request = stage.webkitRequestFullscreen;
    fs.hidden = !request && !video.webkitEnterFullscreen;
    function expanded() {
      return (document.fullscreenElement || document.webkitFullscreenElement) === stage;
    }
    function updateFullscreen() {
      label(fs, getT()(expanded() ? 'tour.exit' : 'tour.fullscreen'));
      fs.replaceChildren(icon(expanded() ? 'shrink' : 'expand'));
    }
    async function toggleFullscreen() {
      try {
        if (expanded()) await (document.exitFullscreen || document.webkitExitFullscreen).call(document);
        else if (request) await request.call(stage);
        // iOS native fullscreen owns controls and captions. Our auto-hide
        // applies inline and in container fullscreen only.
        else video.webkitEnterFullscreen();
      } catch (e) { updateFullscreen(); }
    }
    on(document, 'fullscreenchange', updateFullscreen);
    on(document, 'webkitfullscreenchange', updateFullscreen);
    on(fs, 'click', toggleFullscreen);

    video.load();
    updateTime();
    return {
      translate: function (t) {
        video.setAttribute('aria-label', t('tour.video.aria', { lang: entry.label }));
        label(seek, t('tour.seek'));
        label(volume, t('tour.volume'));
        subs.translate(t);
        activity();
        updatePlay();
        updateVolume();
        updateFullscreen();
      },
      dispose: function () {
        cleanup.forEach(function (remove) { remove(); });
        strip.remove();
        if (expanded()) toggleFullscreen();
        video.pause();
        tracks.forEach(function (node) { if (node.track) node.track.mode = 'disabled'; });
        while (video.firstChild) video.removeChild(video.firstChild);
        video.removeAttribute('src');
      }
    };
  }

  window.WsTour = function (getT, getSiteLang) {
    var stage = document.getElementById('tour-stage');
    var switcher = document.getElementById('tour-langs');
    var meta = document.getElementById('tour-meta');
    if (!stage) return { render: function () {} };

    var data = normalize(window.WS_MEDIA);
    var picked = '';     // keep the chosen language or active player across UI translations
    var failed = {};     // languages whose video failed to load in this session
    var video = null;    // mounted <video>, if any
    var active = null;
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

    function mountVideo(entry, t) {
      if (mounted !== entry) {
        if (active) active.dispose();
        if (!video) {
          video = el('video', 'tour-video');
          video.setAttribute('playsinline', '');
          video.setAttribute('preload', 'metadata');
        }
        stage.classList.remove('is-ph');
        stage.classList.add('is-video');
        mounted = entry;
        picked = entry.key;
        active = player(stage, switcher, video, entry, getT, function () {
          failed[entry.key] = true;
          renderStage();
        });
      }
      active.translate(t);
    }

    function mountPlaceholder(entry, t) {
      if (active) {
        active.dispose();
        video.load();
        active = mounted = video = null;
      }
      var broken = Boolean(entry && failed[entry.key]);
      var card = el('div', 'tour-ph');
      var ic = el('span', 'tour-ph-ic');
      ic.appendChild(icon('play'));
      card.appendChild(ic);
      if (entry) {
        var chip = el('span', 'tour-ph-chip', entry.label);
        chip.setAttribute('lang', entry.htmlLang);
        card.appendChild(chip);
      }
      card.appendChild(el('h3', 'tour-ph-t', t(broken ? 'tour.err.t' : 'tour.ph.t')));
      card.appendChild(el('p', 'tour-ph-p', t(broken ? 'tour.err.p' : 'tour.ph.p')));
      var link = el('a', 'btn btn-tonal tour-ph-link', t('tour.ph.link'));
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
          var b = button('tour-lang-btn');
          b.textContent = entry.label;
          if (entry.durationSec) b.appendChild(el('span', 'dur', formatDuration(entry.durationSec)));
          b.setAttribute('data-tour-lang', entry.key);
          b.setAttribute('lang', entry.htmlLang);
          b.addEventListener('click', function () {
            if (picked === entry.key) return;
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
