import {clock, idleControls, type Selection} from "./onboarding-intro.ts";

export type Translate = (key: string, ...args: string[]) => string;

export function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls = "", text?: string): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  if (cls) node.className = cls;
  if (text) node.textContent = text;
  return node;
}

const icons = {
  play: "M7 4v16l13-8z",
  pause: "M6 4h4v16H6zM14 4h4v16h-4z",
  sound: "M3 9h4l5-5v16l-5-5H3zM15 8a5 5 0 0 1 0 8v-2a3 3 0 0 0 0-4zM17 4a9 9 0 0 1 0 16v-2a7 7 0 0 0 0-12z",
  muted: "M3 9h4l5-5v16l-5-5H3zM15 10l1.5-1.5 2 2 2-2L22 10l-2 2 2 2-1.5 1.5-2-2-2 2L15 14l2-2z",
  expand: "M3 3h7v2H5v5H3zM14 3h7v7h-2V5h-5zM3 14h2v5h5v2H3zM19 14h2v7h-7v-2h5z",
  shrink: "M8 3h2v7H3V8h5zM14 3h2v5h5v2h-7zM3 14h7v7H8v-5H3zM14 14h7v2h-5v5h-2z",
};

function icon(button: HTMLButtonElement, name: keyof typeof icons, label: string) {
  if (button.dataset.icon === name) return;
  button.type = "button";
  button.title = label;
  button.setAttribute("aria-label", label);
  button.dataset.icon = name;
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS(svg.namespaceURI, "path");
  path.setAttribute("fill", "currentColor");
  path.setAttribute("d", icons[name]);
  svg.append(path);
  button.replaceChildren(svg);
}

function range(cls: string, label: string, step: string) {
  const input = el("input", cls);
  input.type = "range";
  input.min = "0";
  input.max = "1";
  input.step = step;
  input.setAttribute("aria-label", label);
  return input;
}

function captions(t: Translate, current: Selection, video: HTMLVideoElement, signal: AbortSignal,
                  onChange: (cc: string) => void) {
  const box = el("div", "wob-intro-caption");
  const picker = el("select", "wob-intro-cc");
  picker.setAttribute("aria-label", t("js.onboarding.intro.cc"));
  picker.add(new Option(t("js.onboarding.intro.cc_off"), "off"));
  const tracks = new Map<string, HTMLTrackElement>();
  for (const caption of current.variant.captions) {
    const {srclang, label, src} = caption;
    const option = new Option("CC " + label, srclang);
    option.lang = srclang;
    picker.add(option);
    const track = el("track");
    track.kind = "subtitles";
    track.srclang = srclang;
    track.label = label;
    track.src = src;
    tracks.set(srclang, track);
    video.append(track);
    track.track.addEventListener("cuechange", paint, {signal});
    track.addEventListener("load", paint, {signal});
    track.addEventListener("error", paint, {signal});
  }
  picker.value = current.cc;
  function paint() {
    const selected = tracks.get(picker.value);
    const track = selected?.track;
    const failed = selected?.readyState === HTMLTrackElement.ERROR;
    const preview = !video.hasAttribute("src") && track?.cues?.[0];
    const cues = preview ? [preview] : track?.activeCues;
    box.lang = failed ? "" : picker.value;
    box.textContent = failed ? t("js.onboarding.intro.cc_error") :
      cues ? Array.from(cues, cue => (cue as VTTCue).text).join("\n") : "";
    box.hidden = !box.textContent;
  }
  function sync() {
    const selected = tracks.get(picker.value);
    // The HTML overlay handles placement. Disable any embedded MP4 tracks
    // the browser discovers later to avoid duplicate/native subtitles.
    for (const track of video.textTracks) {
      const mode = track === selected?.track ? "hidden" : "disabled";
      if (track.mode !== mode) track.mode = mode;
    }
    paint();
  }
  picker.addEventListener("change", () => {
    onChange(picker.value);
    sync();
  }, {signal});
  video.textTracks.addEventListener("addtrack", sync, {signal});
  video.textTracks.addEventListener("change", sync, {signal});
  video.addEventListener("loadstart", paint, {signal});
  video.addEventListener("loadedmetadata", sync, {signal});
  sync();
  return {box, picker};
}

function expansion(t: Translate, root: HTMLElement, full: HTMLButtonElement, signal: AbortSignal, activity: () => void) {
  let expanded = false;
  let generation = 0;
  function display(on: boolean) {
    expanded = on;
    root.classList.toggle("is-expanded", on);
    if (on) icon(full, "shrink", t("js.onboarding.intro.exit_fullscreen"));
    else icon(full, "expand", t("js.onboarding.intro.fullscreen"));
  }
  function exit(restore = true) {
    generation++;
    if (document.fullscreenElement === root) void document.exitFullscreen().catch(() => {});
    if (!expanded) return;
    if (root.popover) {
      root.hidePopover();
      root.removeAttribute("popover");
    }
    display(false);
    if (restore) {
      activity();
      full.focus({preventScroll: true});
    }
  }
  async function enter() {
    const attempt = ++generation;
    if (document.fullscreenEnabled && root.requestFullscreen) {
      try {
        await root.requestFullscreen();
      } catch { /* A shell frame may not have fullscreen permission. */ }
    }
    if (generation !== attempt || signal.aborted || !root.isConnected) {
      if (document.fullscreenElement === root) exit(false);
      return;
    }
    if (document.fullscreenElement !== root && root.showPopover) {
      // Escape the card's clipping and containment without reparenting a
      // playing video, which would interrupt playback in some browsers.
      root.popover = "manual";
      root.showPopover();
    }
    display(true);
    root.focus({preventScroll: true});
  }
  full.addEventListener("click", () => expanded ? exit() : void enter(), {signal});
  document.addEventListener("fullscreenchange", () => {
    if (expanded && !root.popover && document.fullscreenElement !== root) exit();
  }, {signal});
  document.addEventListener("keydown", event => {
    if (expanded && event.key === "Escape") {
      event.preventDefault();
      exit();
    }
  }, {signal});
  document.addEventListener("focusin", event => {
    if (expanded && !root.contains(event.target as Node)) exit(false);
  }, {signal});
  display(false);
  return exit;
}

export function createPlayer(t: Translate, current: Selection, poster: HTMLImageElement,
                             sound: {volume: number; muted: boolean}, onCC: (cc: string) => void, onError: () => void) {
  const lifecycle = new AbortController();
  const {signal} = lifecycle;
  const root = el("div", "wob-intro-player");
  root.tabIndex = 0;
  root.setAttribute("role", "group");
  root.setAttribute("aria-label", t("js.onboarding.intro.player", current.video.title));
  const video = el("video");
  video.preload = "none";
  video.playsInline = true;
  video.volume = sound.volume;
  video.muted = sound.muted;
  const big = el("button", "wob-intro-bigplay");
  icon(big, "play", t("js.onboarding.intro.play"));
  const controls = el("div", "wob-intro-controls");
  const seek = range("wob-intro-seek", t("js.onboarding.intro.seek"), "1");
  const row = el("div", "wob-intro-row");
  const play = el("button", "wob-intro-play");
  const mute = el("button", "wob-intro-mute");
  const volume = range("wob-intro-volume", t("js.onboarding.intro.volume"), "0.05");
  const time = el("span", "wob-intro-time");
  const {box, picker} = captions(t, current, video, signal, onCC);
  const full = el("button", "wob-intro-full");
  const collapse = expansion(t, root, full, signal, activity);
  row.append(play, mute, volume, time, picker, full);
  controls.append(seek, row);
  root.append(video, poster, big, box, controls);

  let seen = true;
  let dragging: number | null = null;
  let reveal = false;
  let attempt = 0;
  let pendingSeek = 0;
  const position = () => video.hasAttribute("src") ? video.currentTime : pendingSeek;
  const playing = () => !video.paused && !video.ended;
  const idle = idleControls(window, () => ({
    playing: seen && playing(),
    seeking: video.seeking || dragging !== null,
    picking: document.activeElement === picker,
    keyboardFocus: controls.contains(document.activeElement) && !!document.activeElement?.matches(":focus-visible"),
  }), hidden => {
    if (hidden === controls.inert) return;
    if (hidden && controls.contains(document.activeElement)) root.focus({preventScroll: true});
    controls.inert = hidden;
    root.classList.toggle("is-idle", hidden);
  });
  function activity() {
    if (seen && !signal.aborted) idle.activity();
  }

  function updatePlay() {
    if (!seen) return;
    if (playing()) {
      if (document.activeElement === big) root.focus({preventScroll: true});
      icon(play, "pause", t("js.onboarding.intro.pause"));
    } else {
      icon(play, "play", t("js.onboarding.intro.play"));
    }
    big.hidden = playing();
    activity();
  }
  function updateVolume() {
    sound.volume = video.volume;
    sound.muted = video.muted;
    volume.value = String(sound.muted ? 0 : sound.volume);
    if (sound.muted || sound.volume === 0) icon(mute, "muted", t("js.onboarding.intro.unmute"));
    else icon(mute, "sound", t("js.onboarding.intro.mute"));
  }
  function duration() {
    return Number.isFinite(video.duration) && video.duration > 0 ? video.duration : current.variant.durationSec;
  }
  function updateTime() {
    if (!seen) return;
    const end = duration();
    const now = position();
    if (seek.max !== String(end)) seek.max = String(end);
    seek.value = String(now);
    const label = clock(now) + " / " + clock(end);
    if (time.textContent !== label) {
      time.textContent = label;
      seek.setAttribute("aria-valuetext", label);
    }
  }
  function seekTo(seconds: number) {
    pendingSeek = Math.min(duration(), Math.max(0, seconds));
    if (video.hasAttribute("src")) video.currentTime = pendingSeek;
    updateTime();
    activity();
  }
  async function toggle() {
    if (!seen || signal.aborted) return;
    const id = ++attempt;
    if (playing()) {
      video.pause();
      return;
    }
    // The sole MP4 assignment. Even seek and fullscreen before Play must
    // leave the element without a media URL.
    if (!video.hasAttribute("src")) {
      video.src = current.variant.src;
      if (pendingSeek) video.currentTime = pendingSeek;
    }
    try {
      await video.play();
    } catch {
      if (!signal.aborted && seen && attempt === id) onError();
    }
  }
  video.addEventListener("loadedmetadata", () => {
    if (pendingSeek) seekTo(pendingSeek);
    else updateTime();
  }, {signal});
  video.addEventListener("error", () => { if (seen) onError(); }, {signal});
  video.addEventListener("playing", () => { poster.hidden = true; }, {signal});
  for (const type of ["play", "pause", "ended"]) video.addEventListener(type, updatePlay, {signal});
  for (const type of ["durationchange", "timeupdate"]) video.addEventListener(type, updateTime, {signal});
  for (const type of ["seeking", "seeked"]) video.addEventListener(type, activity, {signal});
  video.addEventListener("volumechange", updateVolume, {signal});
  big.addEventListener("click", toggle, {signal});
  play.addEventListener("click", toggle, {signal});
  seek.addEventListener("input", () => seekTo(seek.valueAsNumber), {signal});
  mute.addEventListener("click", () => {
    if (!video.volume) {
      video.volume = 0.8;
      video.muted = false;
    } else video.muted = !video.muted;
    updateVolume();
  }, {signal});
  volume.addEventListener("input", () => {
    video.volume = volume.valueAsNumber;
    video.muted = false;
    updateVolume();
    activity();
  }, {signal});

  root.addEventListener("pointerdown", event => {
    // Keep controls inert through the synthesized touch click. Revealing on
    // pointerdown can let a second hit test activate a slider or the picker.
    reveal = controls.inert;
    if (reveal) return;
    if (event.target === seek || event.target === volume) dragging = event.pointerId;
    activity();
  }, {signal});
  root.addEventListener("pointermove", () => { if (!reveal) activity(); }, {signal});
  function release(event: PointerEvent | FocusEvent) {
    if (event.type !== "pointerup") reveal = false;
    if (dragging !== null && (!("pointerId" in event) || event.pointerId === dragging)) {
      dragging = null;
      activity();
    }
  }
  document.addEventListener("pointerup", release, {signal});
  document.addEventListener("pointercancel", release, {signal});
  window.addEventListener("blur", release, {signal});
  video.addEventListener("click", () => {
    const onlyReveal = reveal || controls.inert;
    reveal = false;
    activity();
    root.focus({preventScroll: true});
    if (!onlyReveal) void toggle();
  }, {signal});
  controls.addEventListener("focusin", activity, {signal});
  controls.addEventListener("focusout", () => {
    // Wait for the new focus target before deciding whether to pin.
    queueMicrotask(() => { if (!controls.inert) activity(); });
  }, {signal});
  root.addEventListener("keydown", event => {
    reveal = false;
    activity();
    if (event.altKey || event.ctrlKey || event.metaKey || event.target === picker ||
        event.target === seek || event.target === volume) return;
    if (event.key.toLowerCase() === "k" || (event.key === " " && event.target === root)) {
      event.preventDefault();
      if (!event.repeat) void toggle();
    } else if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
      event.preventDefault();
      seekTo(position() + (event.key === "ArrowLeft" ? -5 : 5));
    }
  }, {signal});

  updateTime();
  updateVolume();
  updatePlay();
  return {
    root,
    visibility(visible: boolean) {
      seen = visible;
      if (!seen) {
        attempt++;
        dragging = null;
        reveal = false;
        idle.clear();
        collapse(false);
        video.pause();
      } else if (video.error) {
        onError();
      } else {
        updateTime();
        updatePlay();
      }
    },
    dispose() {
      lifecycle.abort();
      idle.clear();
      collapse(false);
      video.pause();
      for (const track of video.querySelectorAll("track")) {
        track.track.mode = "disabled";
        track.removeAttribute("src");
      }
      poster.removeAttribute("src");
      video.replaceChildren();
      video.removeAttribute("src");
      video.load();
      root.remove();
    },
  };
}
