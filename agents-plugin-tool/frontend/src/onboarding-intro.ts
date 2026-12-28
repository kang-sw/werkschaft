// Synchronous bridge for the classic Home controller. No media work at boot.
import {
  clock, hasStrip, initialSelection, normalizeManifest, switchCC, switchVideo, TOUR_URL,
  type IntroVideo, type Manifest, type Selection,
} from "./lib/onboarding-intro.ts";
import {createPlayer, el, type Translate} from "./lib/onboarding-intro-player.ts";

interface Context {
  t: Translate;
  seen(): boolean;
  onSeen(fn: (seen: boolean) => void): () => void;
}

const languages = new Map([
  ["en", "js.onboarding.intro.language.en"],
  ["ko", "js.onboarding.intro.language.ko"],
  ["ja", "js.onboarding.intro.language.ja"],
  ["zh-Hans", "js.onboarding.intro.language.zh-hans"],
  ["zh-Hant", "js.onboarding.intro.language.zh-hant"],
  ["es", "js.onboarding.intro.language.es"],
  ["fr", "js.onboarding.intro.language.fr"],
  ["de", "js.onboarding.intro.language.de"],
  ["pt-BR", "js.onboarding.intro.language.pt-br"],
  ["ru", "js.onboarding.intro.language.ru"],
  ["it", "js.onboarding.intro.language.it"],
]);

function loading(t: Translate) {
  const skeleton = el("div", "wob-intro-loading");
  skeleton.setAttribute("aria-busy", "true");
  skeleton.setAttribute("role", "status");
  const row = el("div", "wob-intro-sk-row");
  for (let i = 0; i < 3; i++) row.append(el("div", "wob-intro-sk-card"));
  skeleton.append(el("div", "wob-intro-sk-tabs"),
    el("div", "wob-intro-sk-frame", t("js.onboarding.intro.loading")), row);
  return skeleton;
}

function mount(ctx: Context, body: HTMLElement) {
  const {t} = ctx;
  const locale = document.documentElement.dataset.lang || "en";
  const root = el("div", "wob-intro");
  body.replaceChildren(root);
  let disposed = false;
  let seen = ctx.seen();
  let request: AbortController | undefined;
  let player: ReturnType<typeof createPlayer> | undefined;
  let manifest: Manifest | undefined;
  let selection: Selection | undefined;
  let pending = true;
  let retryFocus = false;
  const sound = {volume: 0.8, muted: false};

  function language(code: string) {
    const key = languages.get(code);
    return key ? t(key) : code;
  }

  function fail() {
    if (disposed) return;
    const focus = root.contains(document.activeElement) || (retryFocus && document.activeElement === document.body);
    request?.abort();
    player?.dispose();
    request = undefined;
    player = undefined;
    clearLibrary();
    pending = false;
    const card = el("div", "wob-intro-error");
    card.setAttribute("role", "alert");
    const actions = el("div", "wob-step-acts");
    const retry = el("button", "wob-btn wob-primary wob-intro-retry", t("js.onboarding.intro.retry"));
    retry.type = "button";
    retry.onclick = () => {
      if (disposed || !seen) return;
      retryFocus = true;
      manifest = undefined;
      selection = undefined;
      load();
    };
    const external = el("a", "wob-btn wob-ghost", t("js.onboarding.intro.external"));
    external.href = manifest?.fallbackUrl ?? TOUR_URL;
    external.target = "_blank";
    external.rel = "noopener noreferrer";
    actions.append(retry, external);
    card.append(el("h3", "wob-step-title", t("js.onboarding.intro.error_title")),
      el("p", "wob-step-lead", t("js.onboarding.intro.error_body")), actions);
    root.replaceChildren(card);
    if (focus && seen) retry.focus();
  }

  // Keep the tabs and strip mounted across switches. Only the player owns
  // per-variant media, timers and document listeners.
  const top = el("div", "wob-intro-top");
  const tabs = el("div", "wob-intro-dubs");
  tabs.setAttribute("role", "group");
  tabs.setAttribute("aria-label", t("js.onboarding.intro.audio_language"));
  const chip = el("span", "wob-intro-auto-cc");
  top.append(tabs, chip);
  const holder = el("div", "wob-intro-holder");
  const strip = el("div", "wob-intro-strip");
  strip.setAttribute("role", "group");
  strip.setAttribute("aria-label", t("js.onboarding.intro.videos"));
  const cards = new Map<IntroVideo, {
    card: HTMLButtonElement;
    image: HTMLImageElement;
    badge: HTMLSpanElement;
  }>();

  function clearLibrary() {
    for (const {image} of cards.values()) image.removeAttribute("src");
    cards.clear();
    strip.replaceChildren();
    tabs.replaceChildren();
    holder.replaceChildren();
  }

  function choose(video: IntroVideo, dub?: string) {
    if (disposed || !seen || !selection) return;
    const next = switchVideo(selection, video, dub);
    if (selection.variant === next.variant) return;
    const changedVideo = selection.video !== video;
    selection = next;
    updateSelection(next, changedVideo);
    load();
  }

  function updateSelection(current: Selection, changedVideo: boolean) {
    const {video, variant, autoCC, cc} = current;
    chip.hidden = !autoCC;
    if (autoCC) chip.textContent = t("js.onboarding.intro.auto_cc", language(variant.dub), language(cc));
    if (changedVideo) {
      tabs.replaceChildren(el("span", "wob-intro-label", t("js.onboarding.intro.audio")));
      for (const option of video.variants.values()) {
        const name = option.captions.find(c => c.srclang === option.dub)?.label ?? language(option.dub);
        const button = el("button", "wob-intro-dub", name);
        button.lang = option.dub;
        button.type = "button";
        button.append(el("span", "wob-intro-duration", clock(option.durationSec)));
        button.onclick = () => choose(video, option.dub);
        tabs.append(button);
      }
    }
    for (const tab of tabs.querySelectorAll("button")) {
      tab.setAttribute("aria-pressed", String(tab.lang === variant.dub));
    }
    for (const [item, {card, image, badge}] of cards) {
      const preview = item.variants.get(variant.dub) ?? item.defaultVariant;
      if (image.getAttribute("src") !== preview.poster) {
        image.src = preview.poster;
      }
      const duration = clock(preview.durationSec);
      if (badge.textContent !== duration) badge.textContent = duration;
      const pressed = String(item === video);
      if (card.getAttribute("aria-pressed") !== pressed) card.setAttribute("aria-pressed", pressed);
    }
  }

  function showLibrary(data: Manifest, current: Selection) {
    const multi = hasStrip(data);
    root.classList.toggle("no-strip", !multi);
    root.replaceChildren(top, holder);
    if (multi) {
      for (const item of data.videos) {
        const card = el("button", "wob-intro-card");
        card.type = "button";
        card.title = item.title;
        const thumb = el("span", "wob-intro-thumb");
        const image = el("img");
        image.alt = "";
        image.loading = "lazy";
        const badge = el("span", "wob-intro-badge");
        thumb.append(image, badge);
        const info = el("span", "wob-intro-info");
        info.append(el("span", "wob-intro-title", item.title), el("span", "wob-intro-summary", item.summary));
        card.append(thumb, info);
        card.onclick = () => choose(item);
        strip.append(card);
        cards.set(item, {card, image, badge});
      }
      root.append(strip);
    }
    updateSelection(current, true);
  }

  async function load() {
    request?.abort();
    player?.dispose();
    player = undefined;
    pending = true;
    const first = holder.parentElement !== root;
    if (first) root.replaceChildren(loading(t));
    else holder.replaceChildren(loading(t));
    if (!seen) return;
    const controller = new AbortController();
    request = controller;
    const {signal} = controller;
    try {
      if (!manifest) {
        const response = await fetch("/api/onboarding/intro/manifest", {signal, redirect: "error"});
        if (signal.aborted) return;
        if (!response.ok) return fail();
        const raw: unknown = await response.json();
        if (signal.aborted) return;
        const data = normalizeManifest(raw, locale);
        if (!data) return fail();
        manifest = data;
        selection = initialSelection(data.videos[0]!, locale);
      }
      if (!selection) return fail();
      const current = selection;
      // The selected poster gates readiness. Use this very image on the
      // stage, since the daemon deliberately serves no-store responses.
      const poster = el("img", "wob-intro-poster");
      poster.alt = "";
      signal.addEventListener("abort", () => poster.removeAttribute("src"), {once: true});
      poster.src = current.variant.poster;
      await poster.decode();
      if (signal.aborted) return;
      if (first) showLibrary(manifest, current);
      player = createPlayer(t, current, poster, sound, cc => {
        selection = switchCC(current, cc);
        chip.hidden = true;
      }, fail);
      holder.replaceChildren(player.root);
      pending = false;
      request = undefined;
      if (retryFocus && document.activeElement === document.body) player.root.focus();
      retryFocus = false;
    } catch {
      if (!signal.aborted) fail();
    }
  }

  const unsubscribe = ctx.onSeen(visible => {
    if (disposed || seen === visible) return;
    seen = visible;
    player?.visibility(visible);
    if (!seen) request?.abort();
    else if (pending) load();
  });
  load();
  return {
    dispose() {
      if (disposed) return;
      disposed = true;
      unsubscribe();
      request?.abort();
      player?.dispose();
      clearLibrary();
      root.remove();
    },
  };
}

declare global {
  interface Window {
    WsOnboardingIntro: {mount: typeof mount};
  }
}
window.WsOnboardingIntro = {mount};
