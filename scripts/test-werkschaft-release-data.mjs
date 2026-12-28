import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import vm from 'node:vm';
import { resolveRelease, serialize } from './build-werkschaft-release-data.mjs';

const REPO = 'kang-sw/werkschaft';
const names = [
  'Werkschaft-darwin-arm64.app.tar.gz', 'Werkschaft-darwin-arm64.dmg',
  'Werkschaft-win32-x64-setup.exe', 'Werkschaft-win32-x64.msi',
  'Werkschaft-win32-x64-portable.zip', 'Werkschaft-linux-x64.AppImage',
];
const fullInventory = [...names, ...names.map((name) => name + '.sig'),
  'werkschaft-tauri-update.json', 'Werkschaft-SHA256SUMS'];
function release(tag = 'v99.0.0', inventory = fullInventory) {
  return {
    tag_name: tag, draft: false, prerelease: false, published_at: '2099-01-01T00:00:00Z',
    assets: inventory.map((name, i) => ({ name, state: 'uploaded', size: 1024 + i,
      digest: 'sha256:' + (i + 1).toString(16).padStart(64, '0'),
      browser_download_url: `https://github.com/${REPO}/releases/download/${tag}/${name}` })),
  };
}
function readData(source) {
  const context = { window: {} };
  vm.runInNewContext(source, context);
  return JSON.parse(JSON.stringify(context.window.WS_RELEASE));
}
// Fresh plain-JSON copy of the shipped manifest; media-data.js runs in its own vm realm.
function shippedTour(source = readFileSync('site/media-data.js', 'utf8')) {
  const context = { window: {} };
  vm.runInNewContext(source, context);
  return JSON.parse(JSON.stringify(context.window.WS_MEDIA)).tour;
}
function tourNormalize() {
  const context = { window: {}, URL };
  vm.runInNewContext(readFileSync('site/tour.js', 'utf8'), context);
  return context.window.WsTour.normalize;
}
function assertTourConsumerRoundTrip(tour) {
  const normalized = JSON.parse(JSON.stringify(tourNormalize()({ tour })));
  assert.equal(normalized.fallbackUrl, tour.fallbackUrl);
  assert.equal(normalized.defaultLang, tour.defaultLang);
  assert.deepEqual(normalized.languages.map((l) => l.key), ['en', 'ko', 'ja', 'zh-Hans']);
  assert.equal(normalized.languages.length, tour.languages.length);
  for (const [index, raw] of tour.languages.entries()) {
    const actual = normalized.languages[index];
    assert.equal(actual.key, raw.key, `${raw.key} key`);
    assert.equal(actual.label, raw.label, `${raw.key} label`);
    assert.equal(actual.src, raw.src ?? '', `${raw.key} src`);
    assert.equal(actual.htmlLang, raw.htmlLang, `${raw.key} htmlLang`);
    assert.equal(actual.type, raw.type, `${raw.key} type`);
    assert.equal(actual.durationSec, raw.durationSec ?? 0, `${raw.key} durationSec`);
    assert.equal(actual.poster, raw.poster ?? '', `${raw.key} poster`);
    // The manifest may come from a vm realm; compare plain copies.
    assert.deepEqual(actual.tracks, JSON.parse(JSON.stringify(raw.tracks)).map((tr) => ({
      src: tr.src, srclang: tr.srclang, label: tr.label, kind: tr.kind, isDefault: tr.default,
    })), `${raw.key} tracks`);
  }
  return normalized;
}
// Observed GitHub Latest API snapshot from 2026-12-01, independent of future
// workflow regeneration of site/release-data.js.
const current = {
  version: 'v0.54.2', repo: REPO, publishedAt: '2026-12-01T13:11:31Z',
  assets: {
    macUpdater: { name: names[0], size: 28911862, sha256: 'f35cb33f3c85c08ade94e2d59e8fb8ff9b856e20aa0b1a939e62754dd7489733' },
    winSetup: { name: names[2], size: 23345909, sha256: '7c0bb46c7e7bafdef4b46de9df968a7832f642e04dc92d9149d997e10bd49f53' },
    winMsi: { name: names[3], size: 30815015, sha256: 'ae6d2b68df84b2b4801f01e519e2172da785a4e0a866c37a7590c5d6fdaec397' },
  },
};
for (const a of Object.values(current.assets)) a.url = `https://github.com/${REPO}/releases/download/${current.version}/${a.name}`;
function currentAPI() {
  return { tag_name: current.version, published_at: current.publishedAt,
    assets: Object.values(current.assets).map((a) => ({ name: a.name, state: 'uploaded',
      size: a.size, digest: 'sha256:' + a.sha256, browser_download_url: a.url })) };
}

// A small DOM: the shipped pages are parsed for real and only the browser
// boundary (layout, media, timers, clipboard) is faked.
class FakeTarget {
  #listeners = new Map();
  addEventListener(type, fn, options) {
    const list = this.#listeners.get(type) ?? [];
    if (!list.some((entry) => entry.fn === fn)) list.push({ fn, once: Boolean(options?.once) });
    this.#listeners.set(type, list);
  }
  removeEventListener(type, fn) {
    this.#listeners.set(type, (this.#listeners.get(type) ?? []).filter((entry) => entry.fn !== fn));
  }
  listenerCount(type) {
    return type ? (this.#listeners.get(type) ?? []).length
      : [...this.#listeners.values()].reduce((sum, list) => sum + list.length, 0);
  }
  dispatch(type, init = {}) {
    const event = { type, target: this, button: 0, defaultPrevented: false, stopped: false,
      preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this.stopped = true; }, ...init };
    const bubbles = ['click', 'auxclick', 'keydown', 'input', 'change', 'focusin', 'focusout'].includes(type) || type.startsWith('pointer');
    for (let node = this; node && !event.stopped; node = bubbles ? node.parentNode : null) {
      for (const { fn, once } of [...(node.#listeners.get(type) ?? [])]) {
        if (once) node.removeEventListener(type, fn);
        fn.call(node, event);
      }
    }
    return event;
  }
}

const decode = (text) => text.replace(/&(?:amp|lt|gt|quot|nbsp|#39);/g, (entity) => (
  { '&amp;': '&', '&lt;': '<', '&gt;': '>', '&quot;': '"', '&nbsp;': '\u00a0', '&#39;': "'" })[entity]);
const kebab = (name) => name.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase());
const VOID = new Set(['meta', 'link', 'br', 'hr', 'img', 'input', 'source', 'track', 'wbr']);
const RAW_TEXT = new Set(['script', 'style']);

class FakeText {
  constructor(data) { this.data = String(data); this.parentNode = null; }
  get textContent() { return this.data; }
}
class FakeStyle { setProperty(name, value) { this[name] = value; } }

class FakeElement extends FakeTarget {
  constructor(tag, ownerDocument) {
    super();
    Object.assign(this, { localName: tag, ownerDocument, attributes: new Map(), childNodes: [], parentNode: null,
      style: new FakeStyle(), offsetTop: 0, offsetHeight: 0 });
    this.dataset = new Proxy(this, {
      get: (node, name) => node.getAttribute('data-' + kebab(name)) ?? undefined,
      set: (node, name, value) => { node.setAttribute('data-' + kebab(name), value); return true; },
    });
    const names = (next) => {
      if (next) this.className = [...next].join(' ');
      return new Set(this.className.split(/\s+/).filter(Boolean));
    };
    this.classList = {
      contains: (name) => names().has(name),
      add: (name) => { names(names().add(name)); },
      remove: (name) => { const next = names(); next.delete(name); names(next); },
      toggle: (name, force = !names().has(name)) => { this.classList[force ? 'add' : 'remove'](name); return force; },
    };
  }
  getAttribute(name) { return this.attributes.get(name) ?? null; }
  setAttribute(name, value) { this.attributes.set(name, String(value)); }
  hasAttribute(name) { return this.attributes.has(name); }
  removeAttribute(name) { this.attributes.delete(name); }
  toggleAttribute(name, force = !this.hasAttribute(name)) {
    if (!force) this.removeAttribute(name);
    else if (!this.hasAttribute(name)) this.setAttribute(name, '');
    return force;
  }
  get children() { return this.childNodes.filter((node) => node instanceof FakeElement); }
  get childElementCount() { return this.children.length; }
  get firstChild() { return this.childNodes[0] ?? null; }
  get parentElement() { return this.parentNode instanceof FakeElement ? this.parentNode : null; }
  get isConnected() { return this.ownerDocument.documentElement.contains(this); }
  appendChild(child) {
    child.parentNode?.removeChild(child);
    child.parentNode = this;
    this.childNodes.push(child);
    return child;
  }
  removeChild(child) {
    const index = this.childNodes.indexOf(child);
    assert.ok(index >= 0, 'removeChild: not a child');
    this.childNodes.splice(index, 1);
    child.parentNode = null;
    return child;
  }
  replaceChildren(...next) {
    while (this.firstChild) this.removeChild(this.firstChild);
    for (const child of next) this.appendChild(typeof child === 'object' ? child : new FakeText(child));
  }
  remove() { this.parentNode?.removeChild(this); }
  contains(node) { for (; node; node = node.parentNode) if (node === this) return true; return false; }
  get textContent() { return this.childNodes.map((node) => node.textContent).join(''); }
  set textContent(value) { this.replaceChildren(...(String(value) ? [String(value)] : [])); }
  set innerHTML(html) { this.replaceChildren(); parseInto(this, html); }
  * descendants() { for (const child of this.children) { yield child; yield* child.descendants(); } }
  matches(selector) { return compile(selector).some((parts) => matchesPath(this, parts)); }
  closest(selector) {
    for (let node = this; node instanceof FakeElement; node = node.parentNode) if (node.matches(selector)) return node;
    return null;
  }
  querySelectorAll(selector) { return [...this.descendants()].filter((node) => node.matches(selector)); }
  querySelector(selector) { return this.querySelectorAll(selector)[0] ?? null; }
  getBoundingClientRect() {
    const top = this.offsetTop - this.ownerDocument.defaultView.scrollY;
    return { top, bottom: top + this.offsetHeight, height: this.offsetHeight, left: 0, width: 0 };
  }
  get hash() { return /#.*$/.exec(this.href)?.[0] ?? ''; }
  // Only focusin and focusout bubble.
  focus() {
    if (this.ownerDocument.activeElement === this) return;
    this.ownerDocument.activeElement?.blur();
    this.ownerDocument.activeElement = this;
    for (const type of ['focus', 'focusin']) this.dispatch(type);
  }
  blur() {
    if (this.ownerDocument.activeElement !== this) return;
    this.ownerDocument.activeElement = null;
    for (const type of ['blur', 'focusout']) this.dispatch(type);
  }
  select() { this.ownerDocument.selection = this.value; }
  click() { return this.disabled ? null : this.dispatch('click'); }
  get value() {
    if (this.localName === 'select') return (this.selected ?? this.children[0])?.value ?? '';
    return this.localName === 'option' ? this.getAttribute('value') ?? this.textContent : this.current ?? '';
  }
  set value(value) {
    if (this.localName === 'select') this.selected = this.children.find((o) => o.value === String(value)) ?? { value: '' };
    else if (this.localName === 'option') this.setAttribute('value', value);
    else this.current = String(this.type === 'range' ? Math.min(this.max, Math.max(this.min, value)) : value);
  }
}
for (const name of ['id', 'title', 'href', 'src', 'type', 'lang', 'label', 'kind', 'srclang', 'rel', 'target',
  'placeholder', 'min', 'max', 'step']) {
  Object.defineProperty(FakeElement.prototype, name, {
    get() { return this.getAttribute(name) ?? ''; }, set(value) { this.setAttribute(name, value); } });
}
Object.defineProperty(FakeElement.prototype, 'className', {
  get() { return this.getAttribute('class') ?? ''; }, set(value) { this.setAttribute('class', value); } });
for (const name of ['hidden', 'disabled', 'inert', 'default', 'open']) {
  Object.defineProperty(FakeElement.prototype, name, {
    get() { return this.hasAttribute(name); }, set(value) { this.toggleAttribute(name, Boolean(value)); } });
}

// Compound selectors joined by descendant combinators: all the site scripts use.
const selectors = new Map();
function compile(selector) {
  if (!selectors.has(selector)) {
    selectors.set(selector, selector.split(',').map((path) => path.trim().split(/\s+/).map((compound) => {
      const tests = [];
      const rest = compound.replace(/#([\w-]+)|\.([\w-]+)|\[([\w-]+)(?:(\^?=)"([^"]*)")?\]/g, (all, id, cls, name, op, value) => {
        if (id) tests.push((node) => node.id === id);
        else if (cls) tests.push((node) => node.classList.contains(cls));
        else tests.push((node) => node.hasAttribute(name) && (!op ||
          (op === '=' ? node.getAttribute(name) === value : node.getAttribute(name).startsWith(value))));
        return '';
      });
      assert.match(rest, /^[a-z\d]*$/, `unsupported selector ${selector}`);
      if (rest) tests.push((node) => node.localName === rest);
      return (node) => tests.every((check) => check(node));
    })));
  }
  return selectors.get(selector);
}
function matchesPath(node, parts) {
  if (!parts.at(-1)(node)) return false;
  let index = parts.length - 2;
  for (let up = node.parentElement; up && index >= 0; up = up.parentElement) if (parts[index](up)) index--;
  return index < 0;
}

// Strict on nesting: a mismatched or unclosed tag fails instead of being repaired.
function parseInto(root, html) {
  let node = root;
  const token = /<!--[\s\S]*?-->|<!doctype[^>]*>|<\/([\w-]+)\s*>|<([\w-]+)((?:\s+[^\s=>\/]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+))?)*)\s*(\/?)>|[^<]+/giy;
  while (token.lastIndex < html.length) {
    const at = token.lastIndex;
    const match = token.exec(html);
    assert.ok(match, `unparsed HTML at ${html.slice(at, at + 80)}`);
    const [text, close, open, attributes, selfClosed] = match;
    if (close) {
      assert.equal(close.toLowerCase(), node.localName, `closing tag at ${html.slice(Math.max(0, at - 80), at + 20)}`);
      node = node.parentNode;
    } else if (open) {
      const child = root.ownerDocument.createElement(open.toLowerCase());
      for (const [, name, double, single, bare] of attributes.matchAll(/([^\s=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|(\S+)))?/g)) {
        assert.equal(child.hasAttribute(name), false, `duplicate attribute ${name}`);
        child.setAttribute(name, decode(double ?? single ?? bare ?? ''));
      }
      node.appendChild(child);
      if (RAW_TEXT.has(child.localName)) {
        const end = html.indexOf(`</${child.localName}>`, token.lastIndex);
        child.appendChild(new FakeText(html.slice(token.lastIndex, end)));
        token.lastIndex = end + child.localName.length + 3;
      } else if (!selfClosed && !VOID.has(child.localName)) node = child;
    } else if (!text.startsWith('<!')) node.appendChild(new FakeText(decode(text)));
  }
  assert.equal(node, root, `unclosed <${node.localName}>`);
}

// A disabled track exposes no cues, and only enabled modes render or fire.
class FakeTextTrack extends FakeTarget {
  #mode;
  constructor(mode = 'disabled') { super(); this.mode = mode; this.active = []; }
  get mode() { return this.#mode; }
  set mode(mode) { assert.match(mode, /^(?:disabled|hidden|showing)$/); this.#mode = mode; }
  get activeCues() { return this.#mode === 'disabled' ? null : this.active; }
  cue(...texts) { this.active = texts.map((text) => ({ text })); this.dispatch('cuechange'); }
}
class FakeVideo extends FakeElement {
  constructor(ownerDocument, { textTracks = true, trackEvents = true, inBand = [], ios = false } = {}) {
    super('video', ownerDocument);
    Object.assign(this, { paused: true, duration: NaN, currentTime: 0, error: null, loads: 0, level: 1, silent: false });
    if (textTracks) {
      this.textTracks = [...inBand];
      if (trackEvents) {
        const target = new FakeTarget();
        for (const name of ['addEventListener', 'removeEventListener', 'listenerCount', 'dispatch']) {
          this.textTracks[name] = target[name].bind(target);
        }
      }
    }
    if (ios) this.webkitEnterFullscreen = () => { this.dispatch('webkitbeginfullscreen'); };
  }
  get volume() { return this.level; }
  set volume(value) { this.level = value; this.dispatch('volumechange'); }
  get muted() { return this.silent; }
  set muted(value) { this.silent = value; this.dispatch('volumechange'); }
  load() { this.loads++; }
  play() { this.paused = false; this.dispatch('play'); return Promise.resolve(); }
  pause() { if (!this.paused) { this.paused = true; this.dispatch('pause'); } }
  // A <track> child owns one TextTrack listed by its parent; in-band tracks have no element.
  appendChild(child) {
    if (child.localName === 'track' && this.textTracks) this.textTracks.push(child.track = new FakeTextTrack());
    return super.appendChild(child);
  }
  removeChild(child) {
    if (child.track) this.textTracks.splice(this.textTracks.indexOf(child.track), 1);
    return super.removeChild(child);
  }
}
class FakeDocument extends FakeTarget {
  constructor(html, env = {}) {
    super();
    Object.assign(this, { env, videos: [], activeElement: null, copies: [], defaultView: { scrollY: 0 } });
    const root = this.createElement('#document');
    parseInto(root, html);
    this.documentElement = root.children[0];
    this.documentElement.parentNode = this;
    this.body = this.querySelector('body');
  }
  createElement(tag) {
    if (tag !== 'video') return new FakeElement(tag, this);
    this.videos.push(new FakeVideo(this, this.env));
    return this.videos.at(-1);
  }
  createElementNS(ns, tag) { return this.createElement(tag); }
  querySelectorAll(selector) {
    return [this.documentElement, ...this.documentElement.descendants()].filter((node) => node.matches(selector));
  }
  querySelector(selector) { return this.querySelectorAll(selector)[0] ?? null; }
  getElementById(id) {
    for (const node of this.documentElement.descendants()) if (node.id === id) return node;
    return null;
  }
  execCommand(command) { this.copies.push([command, this.selection]); return this.env.execCopy === true; }
}

function mediaMatches(query, { width, height, reduced, coarse }) {
  return query.split(' and ').every((part) => {
    const [, name, value] = /^\((min-width|min-height|prefers-reduced-motion|pointer): ([\w-]+)\)$/.exec(part) ?? assert.fail(`unsupported media ${part}`);
    if (name === 'prefers-reduced-motion') return value === (reduced ? 'reduce' : 'no-preference');
    if (name === 'pointer') return value === (coarse ? 'coarse' : 'fine');
    return (name === 'min-width' ? width : height) >= parseInt(value, 10);
  });
}
const DESKTOP = { width: 1440, height: 900, reduced: false };
// Page offsets of a three-screen runway with the install stage below it.
const GEOMETRY = { 'choreo-runway': [0, 2700], download: [2700, 1500], security: [3900, 300], 'site-hdr': [0, 52] };

// Load a shipped page with exactly the scripts it references. `data` replaces the
// generated or hand-edited WS_* globals, so checks do not depend on release state.
function mountPage(page = 'index', { lang = 'en', os = 'win', data = {}, hash = '', viewport = DESKTOP,
  clipboard, navigation = 'navigate', scrollY = 0, ...env } = {}) {
  const document = new FakeDocument(readFileSync(`site/${page}.html`, 'utf8'), env);
  const $ = (id) => document.getElementById(id);
  for (const [id, [top, height]] of Object.entries(GEOMETRY)) if ($(id)) Object.assign($(id), { offsetTop: top, offsetHeight: height });
  if (env.container) {
    $('tour-stage').requestFullscreen = function () { return enter(this); };
    document.exitFullscreen = () => enter(null);
  }
  function enter(node) {
    document.fullscreenElement = node;
    document.dispatch('fullscreenchange');
    return Promise.resolve();
  }
  const timers = new Map();
  let now = 0;
  let lastTimer = 0;
  const frames = [];
  const queries = [];
  const window = Object.assign(new FakeTarget(), { document, scrollY, innerWidth: viewport.width, innerHeight: viewport.height,
    isSecureContext: Boolean(clipboard), navigation: new FakeTarget(),
    performance: { getEntriesByType: (type) => type === 'navigation' && navigation ? [{ type: navigation }] : [] },
    scrollTo(x, y) { this.scrollY = y; },
    matchMedia(query) {
      const list = Object.assign(new FakeTarget(), { query, matches: mediaMatches(query, viewport) });
      queries.push(list);
      return list;
    } });
  document.defaultView = window;
  const storage = new Map();
  const location = { hash, href: `https://site.test/${page}.html${hash}` };
  const context = vm.createContext({ window, document, location, URL,
    navigator: { language: lang, platform: { win: 'Win32', mac: 'MacIntel', lin: 'Linux x86_64' }[os], clipboard },
    localStorage: { getItem: (key) => storage.get(key) ?? null, setItem: (key, value) => storage.set(key, value) },
    requestAnimationFrame: (fn) => frames.push(fn),
    setTimeout: (fn, ms = 0) => { timers.set(++lastTimer, { fn, ms, at: now + ms }); return lastTimer; },
    clearTimeout: (id) => timers.delete(id) });
  const missing = [];
  for (const script of document.querySelectorAll('script')) {
    const name = script.getAttribute('src');
    assert.ok(name, `${page}.html has an inline script`);
    vm.runInContext(readFileSync(join('site', name), 'utf8'), context, { filename: name });
    if (name === './i18n.js') {
      const { t } = window.WS_I18N;
      window.WS_I18N.t = function (language, key, vars) {
        if (!(key in this.dict[language])) missing.push(`${language}:${key}`);
        return t.call(this, language, key, vars);
      };
    }
    for (const key of ['WS_RELEASE', 'WS_MEDIA', 'WS_CHANGELOG']) if (key in window && key in data) window[key] = data[key];
  }
  return { document, window, location, missing, timers, storage, $,
    selectOs: (key) => $(`dl-tab-${key}`).click(),
    setLang: (key) => $(`lang-${key}`).click(),
    runFrames: () => { for (const fn of frames.splice(0)) fn(); },
    runTimers: () => { for (const [id, { fn }] of [...timers]) if (timers.delete(id)) fn(); },
    // Fire due timers in order on a virtual clock, including any they schedule.
    advance(ms) {
      const end = now + ms;
      for (;;) {
        const [due] = [...timers].filter(([, timer]) => timer.at <= end).sort(([, a], [, b]) => a.at - b.at);
        if (!due) break;
        timers.delete(due[0]);
        now = due[1].at;
        due[1].fn();
      }
      now = end;
    },
    resize(next) {
      Object.assign(window, { innerWidth: next.width, innerHeight: next.height });
      for (const list of queries) {
        const matches = mediaMatches(list.query, next);
        if (matches !== list.matches) { list.matches = matches; list.dispatch('change'); }
      }
      window.dispatch('resize');
    } };
}
const settle = () => new Promise((resolve) => { setImmediate(resolve); });
const mountRelease = (WS_RELEASE, os = 'win', lang = 'en') => mountPage('index', { os, lang, data: { WS_RELEASE } });
function downloadLinks(page) {
  return page.$('download').querySelectorAll('a[href]').filter((a) => !a.hidden && a.href.includes('/releases/download/')).map((a) => a.href);
}
const formats = (page) => page.$('dl-stage').querySelectorAll('[data-format]');
const format = (page, key) => formats(page).find((node) => node.dataset.format === key);
const visibleText = (node) => (node.hidden || ['script', 'style', 'noscript'].includes(node.localName) ? ''
  : node.childNodes?.map(visibleText).join('') ?? node.data);

const FORBIDDEN_INSTALL = /\bcurl\b[^\n|]*\|\s*(?:ba|z)?sh\b|install\.sh|ws-mcp|claude plugin/i;
// The port must not be part of a longer hex digest; everything else is literal.
const PRIVATE = /\/Users\/|\/home\/|\/var\/folders|\/private\/|\/tmp\/|127\.0\.0\.1|(?<![\da-f])29417(?![\da-f])|login=|dcinside|ki6080|ws_dashboard_localhost|Live source|[23] accounts|[\w.+-]+@[\w-]+\.[a-z]{2,}/i;
function assertPrivate(text, label) {
  assert.equal(PRIVATE.exec(text)?.[0], undefined, `${label}: private text`);
  // The only public identity is the repository and its Pages URL.
  const rest = text.replaceAll('kang-sw/werkschaft', '').replaceAll('kang-sw.github.io/werkschaft', '');
  assert.equal(/kang-sw|kangsw/i.test(rest), false, `${label}: personal account outside the public repository URL`);
}
// What a visitor sees or hears: no command installers, updater archives, raw keys or unfilled variables.
function assertRenderedUi(page, label) {
  const ids = new Set();
  for (const node of page.document.documentElement.descendants()) {
    if (node.id) assert.equal(ids.has(node.id), false, `${label}: duplicate id ${node.id}`);
    ids.add(node.id);
    if (['script', 'style'].includes(node.localName)) continue;
    const texts = [...node.attributes.values(), ...node.childNodes.filter((child) => child instanceof FakeText).map((child) => child.data)];
    for (const text of texts) {
      assert.doesNotMatch(text, FORBIDDEN_INSTALL, label);
      assert.doesNotMatch(text, /\.app\.tar\.gz|macUpdater|\{\w+\}/, label);
      assertPrivate(text, label);
    }
    const shown = [...node.childNodes.filter((child) => child instanceof FakeText).map((child) => child.data),
      ...['aria-label', 'title', 'placeholder'].map((name) => node.getAttribute(name) ?? '')];
    for (const text of shown) assert.doesNotMatch(text.trim(), /^[a-z]+(?:\.[A-Za-z]+)+$/, `${label}: raw translation key`);
    if (['a', 'button'].includes(node.localName)) {
      assert.equal(node.parentElement.closest('a, button'), null, `${label}: nested interactive element`);
    }
  }
  assert.deepEqual(page.missing, [], label);
}

test('complete future fixture has all 14 desktop artifacts, six payloads and one release', async () => {
  assert.equal(fullInventory.length, 14);
  const result = await resolveRelease(release());
  assert.deepEqual(result.missing, []);
  assert.deepEqual(Object.values(result.data.assets).map((a) => a.name).sort(), [...names, 'Werkschaft-SHA256SUMS'].sort());
  for (const a of Object.values(result.data.assets)) assert.ok(a.url.includes('/v99.0.0/'));
  for (const lang of ['en', 'ko']) {
    const page = mountRelease(result.data, 'win', lang);
    for (const os of ['mac', 'win', 'lin']) {
      page.selectOs(os);
      const tabs = page.document.querySelectorAll('.dl-os-tab');
      assert.deepEqual(tabs.filter((tab) => tab.getAttribute('aria-selected') === 'true').map((tab) => tab.dataset.os), [os]);
      assert.equal(page.$('dl-panel').getAttribute('aria-labelledby'), `dl-tab-${os}`);
      assert.ok(formats(page).every((node) => node.localName === 'a' && !node.disabled));
      for (const url of downloadLinks(page)) assert.ok(url.includes('/v99.0.0/'));
      assert.ok(downloadLinks(page).some((url) => url.endsWith('Werkschaft-SHA256SUMS')));
      assertRenderedUi(page, `${lang} ${os}`);
    }
  }
});

test('current saved Latest uses real digests and disables only unpublished GUI formats', async () => {
  assert.equal(current.version, 'v0.54.2');
  assert.equal(current.publishedAt, '2026-12-01T13:11:31Z');
  assert.equal(current.assets.winSetup.sha256, '7c0bb46c7e7bafdef4b46de9df968a7832f642e04dc92d9149d997e10bd49f53');
  assert.equal(current.assets.winMsi.sha256, 'ae6d2b68df84b2b4801f01e519e2172da785a4e0a866c37a7590c5d6fdaec397');
  assert.equal(current.assets.winSetup.size, 23345909);
  assert.equal(current.assets.winMsi.size, 30815015);
  const result = await resolveRelease(currentAPI());
  assert.deepEqual(result.data, current);
  for (const lang of ['en', 'ko']) {
    const unavailable = lang === 'en' ? 'Unavailable' : '미제공';
    const page = mountRelease(current, 'win', lang);
    assert.deepEqual(formats(page).map((node) => [node.dataset.format, node.localName, node.disabled]),
      [['winSetup', 'a', false], ['winMsi', 'a', false], ['winPortable', 'button', true]]);
    assert.equal(format(page, 'winPortable').textContent, unavailable);
    assert.equal(format(page, 'winPortable').getAttribute('aria-disabled'), 'true');
    // An unpublished format is not selectable for verification either.
    assert.deepEqual(page.document.querySelectorAll('[data-win-fmt]').map((node) => node.dataset.winFmt), ['winSetup', 'winMsi']);
    assert.equal(page.$('dl-release').textContent, 'v0.54.2');
    assert.ok(page.$('dl-release').href.endsWith('/releases/tag/v0.54.2'));
    assert.equal(page.$('dl-sums').hidden, true);
    for (const key of ['winSetup', 'winMsi']) {
      format(page, key).click();
      assert.equal(page.$('dl-sha-val').textContent, current.assets[key].sha256);
    }
    for (const os of ['mac', 'lin']) {
      page.selectOs(os);
      assert.deepEqual(formats(page).map((node) => [node.disabled, node.textContent]), [[true, unavailable]]);
      assert.equal(downloadLinks(page).length, 0);
      assert.equal(page.$('dl-sha').hidden && page.$('dl-verify-details').hidden, true);
      assert.ok(page.$('dl-stage').textContent.includes('v0.54.2'), 'names the release that lacks the format');
      assertRenderedUi(page, `${lang} ${os}`);
    }
  }
});

test('simulated v0.55.0 release activates all 5 desktop downloads and guidance in en and ko', async () => {
  const { data, missing } = await resolveRelease(release('v0.55.0'));
  assert.deepEqual(missing, []);
  const expected = {
    win: [['winSetup', '.exe', 'Get-FileHash'], ['winMsi', '.msi', 'Get-FileHash'], ['winPortable', '.zip', 'Get-FileHash']],
    mac: [['macDmg', '.dmg', 'shasum -a 256']],
    lin: [['linuxAppImage', '.AppImage', 'sha256sum']],
  };
  for (const lang of ['en', 'ko']) {
    const page = mountRelease(data, 'win', lang);
    for (const [os, list] of Object.entries(expected)) {
      page.selectOs(os);
      assert.deepEqual(formats(page).map((node) => node.dataset.format), list.map(([key]) => key), `${os} order`);
      assert.equal(page.$('dl-sums').href.endsWith('/v0.55.0/Werkschaft-SHA256SUMS'), true);
      for (const [key, extension, command] of list) {
        const asset = data.assets[key];
        const link = format(page, key);
        assert.ok(asset.name.endsWith(extension));
        assert.equal(link.href, asset.url);
        assert.ok(link.getAttribute('aria-label').includes(asset.name));
        link.click();
        assert.equal(page.$('dl-sha-val').textContent, asset.sha256);
        assert.ok(page.$('dl-sha-lbl').textContent.includes(asset.name));
        assert.ok(page.$('dl-cmd').textContent.startsWith(command) && page.$('dl-cmd').textContent.includes(asset.name));
        assert.ok(page.$('dl-hint').textContent, `${key} launch guidance`);
        // Execute permission stays out of the copied verification command.
        assert.equal(page.$('dl-chmod').hidden, os !== 'lin');
        assert.equal(page.$('dl-chmod').textContent, os === 'lin' ? `chmod +x ${asset.name}` : '');
        assert.equal(page.$('dl-cmd').textContent.includes('chmod'), false);
      }
      assertRenderedUi(page, `${lang} ${os}`);
    }
  }
});

test('Windows formats share one row design with a single recommended primary action', async () => {
  const { data } = await resolveRelease(release());
  const page = mountRelease(data);
  assert.deepEqual(formats(page).map((node) => ['btn-primary', 'is-secondary-blue'].filter((name) => node.classList.contains(name))),
    [['btn-primary'], ['is-secondary-blue'], ['is-secondary-blue']]);
  const rows = page.$('dl-stage').children;
  assert.deepEqual(rows.map((row) => row.className), ['dl-fmt-row', 'dl-fmt-row', 'dl-fmt-row']);
  assert.deepEqual(rows.map((row) => row.querySelectorAll('.dl-fmt-tag').length), [1, 0, 0]);
  // The row selector and the download are siblings, never nested controls.
  for (const row of rows) assert.deepEqual(row.children.map((node) => node.localName), ['button', 'a']);

  const rules = [...cssRules('site/styles.css'), ...cssRules('site/download.css')];
  const color = (selector, property = 'background') => cssColor(rules, css(rules, selector)[property]);
  assert.equal(color('.btn-primary'), '#2563eb');
  assert.equal(color('.btn-primary:hover'), '#3b74f0');
  assert.equal(color('.dl-fmt-row .is-secondary-blue'), '#354e75');
  assert.equal(color('.dl-fmt-row .is-secondary-blue:hover'), '#3f5c88');
  assert.ok(contrast(color('.dl-fmt-row .is-secondary-blue', 'color'), '#354e75') >= 7);
  assert.equal(css(rules, '.dl-main-row, .dl-fmt-row')['grid-template-columns'], 'minmax(0, 1fr) 314px');
  assert.equal(css(rules, '.dl-main-row, .dl-fmt-row', '@media (max-width: 680px)')['grid-template-columns'], 'minmax(0, 1fr)');
  assert.equal(css(rules, '.dl-card .btn', '@media (max-width: 680px)').width, '100%');
});

test('selecting a Windows row updates the shared verification without remounting controls', async () => {
  const { data } = await resolveRelease(release());
  const page = mountRelease(data);
  const details = page.$('dl-verify-details');
  const picks = page.document.querySelectorAll('[data-win-fmt]');
  const pressed = () => picks.filter((pick) => pick.getAttribute('aria-pressed') === 'true').map((pick) => pick.dataset.winFmt);
  assert.deepEqual(pressed(), ['winSetup']);
  details.open = true;
  for (const key of ['winPortable', 'winMsi', 'winSetup']) {
    const pick = picks.find((node) => node.dataset.winFmt === key);
    pick.focus();
    // Clicks land on the label text inside the selector.
    pick.querySelector('.dl-meta-title').click();
    assert.deepEqual(pressed(), [key]);
    assert.deepEqual(picks.filter((node) => node.parentElement.dataset.selected === 'true'), [pick]);
    assert.equal(page.$('dl-sha-val').textContent, data.assets[key].sha256);
    assert.ok(page.$('dl-cmd').textContent.includes(data.assets[key].name));
    assert.equal(page.document.activeElement, pick);
    assert.ok(pick.isConnected && details.open);
  }
  // Opening a download in a new tab also selects its digest and keeps the native link.
  const event = format(page, 'winMsi').dispatch('auxclick', { button: 1 });
  assert.equal(event.defaultPrevented, false);
  assert.deepEqual(pressed(), ['winMsi']);
  // The choice survives an OS round trip and a language switch.
  page.selectOs('mac');
  page.selectOs('win');
  page.setLang('ko');
  assert.equal(page.$('dl-sha-val').textContent, data.assets.winMsi.sha256);
});

test('operating system tabs follow detection and keyboard navigation', async () => {
  const { data } = await resolveRelease(release());
  for (const os of ['win', 'mac', 'lin']) {
    const page = mountRelease(data, os);
    assert.equal(page.$('dl-panel').getAttribute('aria-labelledby'), `dl-tab-${os}`);
  }
  const page = mountRelease(data, 'mac');
  for (const [from, key, to] of [['mac', 'ArrowRight', 'win'], ['win', 'End', 'lin'], ['lin', 'ArrowRight', 'mac'],
    ['mac', 'ArrowLeft', 'lin'], ['lin', 'Home', 'mac']]) {
    assert.equal(page.$(`dl-tab-${from}`).dispatch('keydown', { key }).defaultPrevented, true);
    assert.equal(page.document.activeElement, page.$(`dl-tab-${to}`));
    assert.deepEqual(page.document.querySelectorAll('.dl-os-tab').filter((tab) => tab.tabIndex === 0).map((tab) => tab.dataset.os), [to]);
  }
  assert.equal(page.$('dl-tab-mac').dispatch('keydown', { key: 'Tab' }).defaultPrevented, false);
});

test('copy buttons copy the visible text, announce the result and reset', async () => {
  const { data } = await resolveRelease(release());
  const written = [];
  const page = mountPage('index', { data: { WS_RELEASE: data }, clipboard: { writeText: async (text) => { written.push(text); } } });
  for (const [button, source, card] of [['dl-copy-sha', 'dl-sha-val', 'prebuilt-binaries'],
    ['dl-copy-cmd', 'dl-cmd', 'prebuilt-binaries'], ['bfs-copy-btn', 'bfs-prompt-text', 'build-from-source']]) {
    const label = page.$(button).textContent;
    page.$(button).click();
    await settle();
    assert.equal(written.at(-1), page.$(source).textContent);
    assert.equal(page.$(card).querySelector('.dl-feedback').textContent, 'Copied');
    assert.equal(page.$(button).textContent, 'Copied');
    page.runTimers();
    assert.equal(page.$(button).textContent, label);
    assert.equal(page.$(card).querySelector('.dl-feedback').textContent, '');
  }
});

test('copy falls back to selection, reports failure and drops stale results', async () => {
  const { data } = await resolveRelease(release());
  for (const execCopy of [true, false]) {
    const page = mountPage('index', { data: { WS_RELEASE: data }, execCopy,
      clipboard: { writeText: async () => { throw new Error('denied'); } } });
    page.$('dl-copy-sha').focus();
    page.$('dl-copy-sha').click();
    await settle();
    const feedback = page.$('prebuilt-binaries').querySelector('.dl-feedback');
    assert.deepEqual(page.document.copies, [['copy', data.assets.winSetup.sha256]]);
    assert.equal(feedback.classList.contains('is-error'), !execCopy);
    assert.equal(feedback.textContent === 'Copied', execCopy);
    assert.ok(feedback.textContent);
    assert.equal(page.document.querySelectorAll('textarea').length, 0);
    assert.equal(page.document.activeElement, page.$('dl-copy-sha'));
  }
  const pending = [];
  const page = mountPage('index', { data: { WS_RELEASE: data },
    clipboard: { writeText: () => new Promise((resolve) => { pending.push(resolve); }) } });
  page.$('dl-copy-sha').click();
  page.selectOs('mac');
  pending[0]();
  await settle();
  assert.equal(page.$('prebuilt-binaries').querySelector('.dl-feedback').textContent, '');
  assert.equal(page.timers.size, 0);
});

test('partial Latest replaces an older complete snapshot; tag hint cannot mix releases', () => {
  const dir = mkdtempSync(join(tmpdir(), 'ws-release-test-'));
  try {
    const out = join(dir, 'release-data.js');
    const input = join(dir, 'latest.json');
    writeFileSync(out, serialize({ ...current, version: 'v0.53.2' }));
    writeFileSync(input, JSON.stringify(currentAPI()));
    const stdout = execFileSync(process.execPath, ['scripts/build-werkschaft-release-data.mjs',
      '--out', out, '--release-json', input, '--tag', 'v0.55.0'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
    assert.match(stdout, /Release v0.54.2/);
    assert.deepEqual(readData(readFileSync(out, 'utf8')), current);
    assert.doesNotMatch(readFileSync(out, 'utf8'), /v0\.53\.2|v0\.55\.0/);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('offline and network failure preserve the known current snapshot byte for byte', () => {
  const dir = mkdtempSync(join(tmpdir(), 'ws-release-offline-'));
  try {
    const out = join(dir, 'release-data.js');
    const stub = join(dir, 'offline.mjs');
    const source = serialize(current);
    writeFileSync(out, source);
    writeFileSync(stub, 'globalThis.fetch = async () => { throw new Error("test offline"); };');
    for (const args of [ ['scripts/build-werkschaft-release-data.mjs', '--offline', '--out', out],
      ['--import', stub, 'scripts/build-werkschaft-release-data.mjs', '--out', out] ]) {
      execFileSync(process.execPath, args, { stdio: ['ignore', 'pipe', 'pipe'] });
      assert.equal(readFileSync(out, 'utf8'), source);
    }
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('absent or malformed release data disables downloads with no historical fallback', () => {
  for (const data of [undefined, { version: 'not-a-release', assets: current.assets }, { version: 'v1.2.3', assets: [] }]) {
    for (const lang of ['en', 'ko']) {
      const page = mountRelease(data, 'win', lang);
      for (const os of ['mac', 'win', 'lin']) {
        page.selectOs(os);
        assert.equal(downloadLinks(page).length, 0);
        assert.ok(formats(page).every((node) => node.disabled));
        assert.match(page.$('dl-stage').textContent, lang === 'en' ? /Release data is unavailable/ : /릴리스 정보를 불러올 수 없습니다/);
        assert.equal(page.$('dl-release').href, LATEST);
        assert.equal(page.$('dl-sha').hidden && page.$('dl-verify-details').hidden && page.$('dl-sums').hidden, true);
        assert.doesNotMatch(page.$('download').textContent, STALE_VERSION);
        assertRenderedUi(page, `${lang} ${os}`);
      }
      // Exactly one Latest link replaces the versioned one.
      assert.equal(page.$('download').querySelectorAll('a[href]').filter((a) => a.href === LATEST).length, 1);
    }
  }
});

test('mismatched release URL cannot borrow another release asset or digest', async () => {
  const api = release();
  api.assets.find((a) => a.name.endsWith('setup.exe')).browser_download_url = current.assets.winSetup.url;
  const result = await resolveRelease(api);
  assert.equal(result.data.assets.winSetup, undefined);
  const mixed = { ...current, assets: { ...current.assets,
    winSetup: { ...current.assets.winSetup, url: current.assets.winSetup.url.replace('v0.54.2', 'v0.53.2') } } };
  const page = mountRelease(mixed);
  assert.equal(format(page, 'winSetup').disabled, true);
  assert.equal(page.$('dl-sha-val').textContent, current.assets.winMsi.sha256, 'the first published format is selected');
  assert.ok(downloadLinks(page).length && downloadLinks(page).every((url) => url.includes('/v0.54.2/')));
  // Name, digest and size are each required.
  for (const change of [{ name: 'other.msi' }, { sha256: 'F'.repeat(64) }, { sha256: 'ab' }, { size: 0 }, { size: '1' }]) {
    const broken = mountRelease({ ...current, assets: { ...current.assets, winMsi: { ...current.assets.winMsi, ...change } } });
    assert.equal(format(broken, 'winMsi').disabled, true, JSON.stringify(change));
    assert.equal(format(broken, 'winSetup').href, current.assets.winSetup.url);
  }
});

test('same-release desktop sums/feed may fill a digest; native sums and other-version feed cannot', async () => {
  const api = release();
  const setup = api.assets.find((a) => a.name.endsWith('setup.exe'));
  setup.digest = null;
  const digest = 'b'.repeat(64);
  const sums = await resolveRelease(api, async (url) => url.endsWith('Werkschaft-SHA256SUMS')
    ? `${digest}  ${setup.name}\n` : '{}');
  assert.equal(sums.data.assets.winSetup.sha256, digest);
  api.assets = api.assets.filter((a) => a.name !== 'Werkschaft-SHA256SUMS');
  api.assets.push({ name: 'SHA256SUMS', state: 'uploaded', browser_download_url: 'https://example.test/native' });
  const feed = await resolveRelease(api, async (url) => {
    assert.ok(url.endsWith('werkschaft-tauri-update.json'));
    return JSON.stringify({ platforms: { windows: { url: setup.browser_download_url.replace('v99.0.0', 'v0.53.2'), sha256: digest } } });
  });
  assert.equal(feed.data.assets.winSetup, undefined);
  assert.equal(feed.data.assets.sha256sums, undefined);
});

test('draft/prerelease metadata is never promoted', async () => {
  for (const changes of [{ draft: true }, { prerelease: true }, { tag_name: 'v99.0.0-canary.1' }]) {
    assert.equal((await resolveRelease({ ...release(), ...changes })).skip, 'not a published stable release');
  }
});

// Legacy index.html storyboard/mockup and docs.html assets retired with the
// landing/install split; no page may load them again.
const REMOVED_ASSETS = ['stage-real.js', 'stage-real.css', 'stage-board.css', 'features.js', 'features.css',
  'companion-wave.png', 'docs.js', 'docs.css', 'docs-i18n.js'];
const STALE_VERSION = /\bv\d+\.\d+\.\d+\b/;
const REPO_URL = `https://github.com/${REPO}`;
const LATEST = `${REPO_URL}/releases/latest`;
const PAGES = ['index', 'install', 'changelog', 'docs'];
const readPage = (name) => new FakeDocument(readFileSync(`site/${name}.html`, 'utf8'));
function localRefs(document) {
  return document.querySelectorAll('[src], [href]').map((node) => node.getAttribute('src') ?? node.getAttribute('href'))
    .filter((ref) => ref.startsWith('./')).map((ref) => ref.slice(2).replace(/[?#].*/, '')).filter(Boolean);
}

// Flat rule list with the enclosing at-rules; enough for the hand-written site CSS.
function cssRules(file) {
  const rules = [];
  const stack = [];
  for (const [, raw, token] of readFileSync(file, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{};]*)([{};])/g)) {
    const text = raw.trim().replace(/\s+/g, ' ');
    if (token === '{') { stack.push({ selector: text, declarations: {} }); continue; }
    if (text && stack.length) stack.at(-1).declarations[text.slice(0, text.indexOf(':')).trim()] = text.slice(text.indexOf(':') + 1).trim();
    if (token === '}') {
      const rule = stack.pop();
      rules.push({ ...rule, at: stack.filter((outer) => outer.selector.startsWith('@')).map((outer) => outer.selector).join(' ') });
    }
  }
  assert.equal(stack.length, 0, `${file} has balanced braces`);
  return rules;
}
function css(rules, selector, at = '') {
  const found = rules.filter((rule) => rule.selector === selector && rule.at === at);
  assert.ok(found.length, `no rule ${at} ${selector}`);
  return Object.assign({}, ...found.map((rule) => rule.declarations));
}
function cssColor(rules, value) {
  const name = /^var\((--[\w-]+)\)$/.exec(value)?.[1];
  return name ? cssColor(rules, css(rules, ':root')[name]) : value;
}
function contrast(a, b) {
  const luminance = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255)
    .map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4))
    .reduce((sum, c, i) => sum + c * [0.2126, 0.7152, 0.0722][i], 0);
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

test('rendered download views never link the updater-only macOS archive', async () => {
  const complete = (await resolveRelease(release())).data;
  for (const data of [current, complete]) {
    assert.ok(data.assets.macUpdater, 'fixture carries the updater asset');
    for (const lang of ['en', 'ko']) {
      const page = mountRelease(data, 'mac', lang);
      for (const os of ['mac', 'win', 'lin']) {
        page.selectOs(os);
        assertRenderedUi(page, `${lang} ${os}`);
        assert.ok(downloadLinks(page).every((url) => !url.endsWith('.app.tar.gz')));
      }
    }
  }
});

test('every page resolves its local assets, anchors and unique ids; no page loads a removed asset', () => {
  const documents = Object.fromEntries(PAGES.map((name) => [`${name}.html`, readPage(name)]));
  for (const [file, document] of Object.entries(documents)) {
    for (const ref of localRefs(document)) {
      assert.ok(existsSync(join('site', ref)), `${file} references missing ./${ref}`);
      assert.equal(REMOVED_ASSETS.includes(ref), false, `${file} loads removed ${ref}`);
    }
    const ids = document.querySelectorAll('[id]').map((node) => node.id);
    assert.equal(new Set(ids).size, ids.length, `${file} ids are unique`);
    for (const { href } of document.querySelectorAll('[href]')) {
      const [, target, hash] = /^(?:\.\/([\w-]+\.html))?#(.+)$/.exec(href) ?? [];
      if (hash) assert.ok(documents[target ?? file].getElementById(hash), `${file} links ${href}`);
    }
  }
  for (const asset of REMOVED_ASSETS) assert.equal(existsSync(join('site', asset)), false, `site/${asset} removed`);
});

test('page copy has EN and KO parity and matches its no-script English fallback', () => {
  for (const [name, scripts] of [['index', ['i18n.js']], ['changelog', ['i18n.js', 'changelog.js']]]) {
    const context = { window: {}, document: {} };
    for (const file of scripts) vm.runInNewContext(readFileSync(join('site', file), 'utf8'), context);
    const { en, ko } = context.window.WS_I18N.dict;
    assert.deepEqual(Object.keys(en).sort(), Object.keys(ko).sort());
    for (const key of Object.keys(en)) {
      const vars = (text) => (text.match(/\{\w+\}/g) ?? []).sort();
      assert.deepEqual(vars(en[key]), vars(ko[key]), key);
    }
    const document = readPage(name);
    for (const [attribute, read] of [['data-i18n', (node) => node.textContent], ['data-i18n-aria', (node) => node.getAttribute('aria-label')],
      ['data-i18n-ph', (node) => node.placeholder], ['data-i18n-title', (node) => node.title]]) {
      for (const node of document.querySelectorAll(`[${attribute}]`)) {
        const key = node.getAttribute(attribute);
        assert.ok(key in en, `${name}: ${key}`);
        // Controls that need scripts start hidden and get their copy with them.
        if (!node.closest('[hidden]')) assert.equal(read(node), en[key], `${name}: ${key} static fallback`);
      }
    }
    assert.equal(document.querySelector('title').textContent, en[document.body.dataset.titleKey ?? 'title']);
  }
});

test('both pages share one minimal header and switch languages in place', () => {
  for (const [name, download, currentLink] of [['index', '#download', 'nav-home'], ['changelog', './index.html#download', 'nav-changelog']]) {
    const document = readPage(name);
    assert.deepEqual(document.querySelector('header').querySelectorAll('a, button').map((node) => node.getAttribute('href') ?? node.dataset.lang),
      ['./index.html', './changelog.html', 'ko', 'en', download, REPO_URL]);
    assert.deepEqual(document.querySelectorAll('[aria-current="page"]').map((node) => node.id), [currentLink]);

    const page = mountPage(name);
    for (const lang of ['ko', 'en']) {
      page.setLang(lang);
      assert.equal(page.document.documentElement.lang, lang);
      assert.equal(page.storage.get('ws-v2-lang'), lang);
      assert.deepEqual(['ko', 'en'].filter((key) => page.$(`lang-${key}`).getAttribute('aria-pressed') === 'true'), [lang]);
      // Release history and native language names are data, so compare translated nodes only.
      const { dict } = page.window.WS_I18N;
      for (const node of page.document.querySelectorAll('[data-i18n-aria]')) {
        assert.equal(node.getAttribute('aria-label'), dict[lang][node.dataset.i18nAria]);
      }
      const heading = page.document.querySelector('main').querySelector(name === 'index' ? 'h2' : 'h1');
      assert.equal(heading.textContent, dict[lang][heading.dataset.i18n]);
      assert.equal(/[가-힣]/.test(heading.textContent), lang === 'ko');
    }
  }
});

test('the site ships a single dark cockpit theme', () => {
  const authored = ['index.html', 'install.html', 'changelog.html', 'docs.html', 'app.js', 'i18n.js', 'tour.js', 'download.js',
    'changelog.js', 'styles.css', 'landing.css', 'download.css', 'changelog.css'];
  for (const file of authored) {
    assert.doesNotMatch(readFileSync(join('site', file), 'utf8'),
      /theme-toggle|data-theme|prefers-color-scheme|ws-v2-theme|#0c0c0d|#e07a47|#30251c/i, file);
  }
  const root = css(cssRules('site/styles.css'), ':root');
  assert.equal(root['color-scheme'], 'dark');
  for (const [name, value] of Object.entries({ bg: '#141518', card: '#1e2024', muted: '#2b2d32', fg: '#e7e7e4', pri: '#7aa2ff',
    'pri-solid': '#2563eb', 'pri-hover': '#3b74f0' })) assert.equal(root[`--wb-${name}`], value, name);
});

test('landing page keeps four stages in order with a three-action hero', () => {
  const document = readPage('index');
  assert.deepEqual(document.querySelectorAll('main section').map((node) => node.id), ['hero', 'app', 'tour', 'download']);
  const hero = document.getElementById('hero');
  assert.deepEqual(hero.querySelectorAll('a, button').map((node) => [node.getAttribute('href'), node.textContent.trim()]),
    [['#download', 'Install'], ['#tour', 'Watch Tour'], [REPO_URL, 'GitHub']]);
  assert.equal(hero.textContent.replace(/\s+/g, ' ').trim(), 'Werkschaft Install Watch Tour GitHub', 'no extra hero copy');
  const frame = document.getElementById('app').querySelector('iframe');
  assert.deepEqual([frame.id, frame.src], ['ws-live-frame', './stage2-cockpit.html']);
  assert.deepEqual(document.querySelector('.dl-wrap').children.map((node) => node.id || node.className),
    ['dl-head', 'prebuilt-binaries', 'build-from-source', 'security']);
  for (const node of document.querySelectorAll('script')) assert.ok(node.src, 'no inline redirect can loop with install.html');
  assert.deepEqual(document.querySelectorAll('script').map((node) => node.src).at(-1), './app.js', 'controllers load before the app');
});

test('landing page is complete and unversioned without scripts', () => {
  for (const name of ['index', 'install']) {
    const html = readFileSync(`site/${name}.html`, 'utf8');
    assert.doesNotMatch(html, STALE_VERSION);
    assert.doesNotMatch(html, /\/releases\/download\/|\.app\.tar\.gz/);
  }
  const document = readPage('index');
  // Script-driven controls stay hidden, and Latest is the download path.
  for (const id of ['dl-tabs', 'dl-panel', 'bfs-copy-btn', 'tour-langs']) assert.equal(document.getElementById(id).hidden, true, id);
  assert.equal(document.getElementById('dl-release').href, LATEST);
  assert.match(document.querySelector('noscript').textContent, /SHA-256/);
  assert.equal(document.getElementById('tour-stage').querySelector('a').href, LATEST);
  assert.equal(document.querySelectorAll('video').length, 0);
  assert.ok(visibleText(document.getElementById('build-from-source')).includes(REPO_URL));
  // Without the script-set class the stages are ordinary blocks in document order.
  assert.equal(document.documentElement.classList.contains('choreo-active'), false);
  const rules = cssRules('site/landing.css');
  for (const rule of rules.filter((r) => /\.(?:stage-(?:layer|[1-3])|choreo-(?:runway|sticky))$/.test(r.selector) && !r.selector.startsWith('.choreo-active'))) {
    assert.doesNotMatch(JSON.stringify(rule.declarations), /"(?:position|opacity|visibility|transform)"/, rule.selector);
  }
  assert.equal(css(rules, '.choreo-active .stage-layer').position, 'absolute');
  assert.equal(css(rules, '.choreo-active .choreo-sticky').position, 'sticky');
});

test('install page redirects once, forwarding only the security anchor', () => {
  const document = readPage('install');
  assert.equal(document.querySelector('[http-equiv="refresh"]').getAttribute('content'), '0; url=./index.html#download');
  assert.equal(document.querySelector('[rel="canonical"]').href, './index.html#download');
  assert.equal(document.body.querySelector('a').href, './index.html#download');
  const scripts = document.querySelectorAll('script');
  assert.equal(scripts.length, 1);
  for (const [hash, target] of [['', '#download'], ['#download', '#download'], ['#security', '#security'], ['#other', '#download']]) {
    const replaced = [];
    vm.runInNewContext(scripts[0].textContent, { location: { hash, replace: (url) => replaced.push(url) } });
    assert.deepEqual(replaced, [`./index.html${target}`]);
  }
});

test('docs page is a static redirect stub to the landing page', () => {
  const html = readFileSync('site/docs.html', 'utf8');
  assert.match(html, /<meta http-equiv="refresh" content="0; url=\.\/index\.html">/);
  assert.match(html, /<link rel="canonical" href="https:\/\/kang-sw\.github\.io\/werkschaft\/">/);
  assert.match(html, /<a href="\.\/index\.html">/);
  assert.equal(/<script/i.test(html), false);
});

test('source build and security cards carry the same facts in both languages', () => {
  const document = readPage('index');
  const rows = document.querySelectorAll('.bfs-prereq-row').map((row) => row.querySelectorAll('.bfs-chip').map((chip) => chip.textContent));
  assert.deepEqual(rows, [['Go 1.23+', 'Node.js 24+', 'Python 3'], ['Rust / Cargo 1.95+']]);
  const harnesses = /Claude Code, Codex, Antigravity, Pi,.*\bWerk\b/;
  assert.match(document.querySelector('[name="description"]').getAttribute('content'), harnesses);
  assert.match(document.querySelector('[property="og:description"]').getAttribute('content'), harnesses);
  const page = mountRelease(current);
  const prompts = ['en', 'ko'].map((lang) => {
    page.setLang(lang);
    assert.match(page.$('security').textContent, harnesses, lang);
    assert.doesNotMatch(page.document.documentElement.textContent, /OpenCode/i, lang);
    const prompt = page.$('bfs-prompt-text').textContent;
    assert.ok(prompt.includes(REPO_URL) && !prompt.includes('\n'), `${lang} prompt is one line with the repository`);
    assert.equal(page.$('bfs-copy-btn').hidden, false);
    return prompt;
  });
  assert.notEqual(prompts[0], prompts[1]);
});

test('layered scrolling activates only on roomy screens with motion allowed', () => {
  const active = (page) => page.document.documentElement.classList.contains('choreo-active');
  for (const [viewport, expected] of [[DESKTOP, true], [{ width: 768, height: 640 }, true], [{ width: 767, height: 900 }, false],
    [{ width: 1280, height: 639 }, false], [{ ...DESKTOP, reduced: true }, false]]) {
    const page = mountPage('index', { viewport });
    assert.equal(active(page), expected, JSON.stringify(viewport));
    const layers = page.document.querySelectorAll('.stage-layer');
    assert.deepEqual(layers.map((node) => node.inert), expected ? [false, true, true] : [false, false, false]);
  }
  const page = mountPage('index');
  const layers = page.document.querySelectorAll('.stage-layer');
  for (const [y, inert] of [[900, [true, false, true]], [1800, [true, true, false]], [2700, [true, true, true]], [0, [false, true, true]]]) {
    page.window.scrollY = y;
    page.window.dispatch('scroll');
    page.runFrames();
    assert.deepEqual(layers.map((node) => node.inert), inert, `at ${y}`);
  }
  // Leaving the layered layout clears every inline style and re-enables each stage.
  page.resize({ ...DESKTOP, width: 600 });
  assert.equal(active(page), false);
  for (const node of layers) assert.deepEqual([node.inert, node.style.opacity, node.style.transform, node.style.visibility], [false, '', '', '']);
  page.resize(DESKTOP);
  assert.equal(active(page), true);
});

test('hash links land on their stage in the layered layout', () => {
  const targets = { '#hero': 0, '#app': 900, '#tour': 1800, '#download': 2700, '#security': 3844 };
  for (const [hash, top] of Object.entries(targets)) {
    const page = mountPage('index', { hash });
    assert.equal(page.window.scrollY, top, hash);
    assert.equal(page.document.activeElement, page.$(hash.slice(1)));
    page.window.scrollY = 5;
    page.window.dispatch('load');
    page.window.dispatch('load');
    assert.equal(page.window.scrollY, top, `${hash} after late layout`);
  }
  const page = mountPage('index');
  page.location.hash = '#tour';
  page.window.dispatch('hashchange');
  assert.equal(page.window.scrollY, 1800);
  // Repeating the current fragment fires no hashchange, so the click itself jumps.
  page.window.scrollY = 0;
  assert.equal(page.$('cta-tour').click().defaultPrevented, true);
  assert.equal(page.window.scrollY, 1800);
  assert.equal(page.$('cta-install').click().defaultPrevented, false, 'a new fragment stays native');
  const still = mountPage('index', { hash: '#tour', viewport: { ...DESKTOP, reduced: true } });
  assert.equal(still.window.scrollY, 0, 'the static layout keeps native fragment scrolling');
});

const INTENTS = ['wheel', 'touchstart', 'pointerdown', 'keydown'];
const intentListeners = (page) => INTENTS.reduce((sum, type) => sum + page.window.listenerCount(type), 0);
// The browser's own fragment scroll follows DOMContentLoaded, before the next frame.
function parsed(page, nativeScroll = page.window.scrollY) {
  page.document.dispatch('DOMContentLoaded');
  page.window.scrollY = nativeScroll;
  page.runFrames();
}

test('fresh fragment links correct the native scroll and late layout, then stop listening', () => {
  // An unknown navigation type counts as a fresh link.
  for (const navigation of ['navigate', null]) {
    const page = mountPage('index', { hash: '#security', navigation });
    assert.equal(intentListeners(page), INTENTS.length);
    parsed(page, 5);
    assert.equal(page.window.scrollY, 3844, 'after the native fragment scroll');
    page.$('security').offsetTop += 200;
    page.window.dispatch('load');
    assert.equal(page.window.scrollY, 4044, 'after late layout');
    assert.equal(page.document.activeElement, page.$('security'));
    assert.deepEqual([intentListeners(page), page.window.listenerCount('load')], [0, 0]);
  }
  assert.equal(intentListeners(mountPage('index')), 0, 'no fragment needs no correction');
});

test('late load keeps the scroll and focus of a visitor who already acted', () => {
  for (const type of INTENTS) {
    for (const early of [true, false]) {
      const page = mountPage('index', { hash: '#tour' });
      if (!early) parsed(page);
      page.window.dispatch(type);
      assert.equal(intentListeners(page), 0, `${type} ends the correction`);
      page.window.scrollY = 3000;
      page.$('hdr-dl').focus();
      if (early) parsed(page);
      page.window.dispatch('load');
      assert.equal(page.window.scrollY, 3000, `${type} early=${early}`);
      assert.equal(page.document.activeElement, page.$('hdr-dl'), `${type} early=${early}`);
    }
  }
});

test('late load respects scrolling and focus that reach the page only through the cockpit frame', () => {
  for (const act of [(page) => { page.window.scrollY = 1200; }, (page) => { page.$('ws-live-frame').focus(); }]) {
    const page = mountPage('index', { hash: '#app' });
    parsed(page);
    assert.equal(page.window.scrollY, 900);
    act(page);
    const before = [page.window.scrollY, page.document.activeElement];
    page.window.dispatch('load');
    assert.deepEqual([page.window.scrollY, page.document.activeElement === before[1]], [before[0], true]);
    assert.equal(intentListeners(page), 0);
  }
});

test('reload and history restore the visitor position instead of the fragment', () => {
  for (const navigation of ['reload', 'back_forward']) {
    const page = mountPage('index', { hash: '#tour', navigation, scrollY: 3000 });
    parsed(page);
    page.window.dispatch('load');
    assert.deepEqual([page.window.scrollY, page.document.activeElement, intentListeners(page)], [3000, null, 0], navigation);
    page.location.hash = '#app';
    page.window.dispatch('hashchange');
    assert.equal(page.window.scrollY, 900, 'later hash changes still jump');
  }
});

test('late load never repeats a fragment the visitor has already followed', () => {
  const follow = {
    hashchange(page) { page.location.hash = '#app'; page.window.dispatch('hashchange'); return 900; },
    'repeated link'(page) { page.$('cta-tour').click(); return 1800; },
    'repeated navigation'(page) {
      page.window.scrollY = 0;
      page.window.navigation.dispatch('navigate', { destination: { sameDocument: true, url: page.location.href } });
      page.runFrames();
      return 1800;
    },
  };
  for (const [label, run] of Object.entries(follow)) {
    const page = mountPage('index', { hash: '#tour' });
    const top = run(page);
    assert.equal(page.window.scrollY, top, label);
    assert.equal(intentListeners(page), 0, label);
    page.window.scrollY = 3000;
    parsed(page);
    page.window.dispatch('load');
    assert.equal(page.window.scrollY, 3000, label);
  }
});

test('changelog renders, filters and falls back in both languages', () => {
  const commit = (hash, subject) => ({ hash, scope: 'site', subject });
  const WS_CHANGELOG = { repoUrl: REPO_URL, latestTag: 'v2.0.0', totalTags: 2, generatedAt: '2099-01-02', releases: [
    { tag: 'v2.0.0', kind: 'minor', date: '2099-01-02', commit: 'a'.repeat(40), stats: { feat: 1, fix: 1 },
      groups: { feat: [commit('b'.repeat(40), 'new <b>stage</b>')], fix: [commit('c'.repeat(40), 'repair')] } },
    { tag: 'v1.9.1', kind: 'patch', date: '2099-01-01', stats: { fix: 1 }, groups: { fix: [commit('d'.repeat(40), 'older repair')] } },
  ] };
  for (const lang of ['en', 'ko']) {
    const page = mountPage('changelog', { lang, data: { WS_CHANGELOG } });
    const shown = () => page.document.querySelectorAll('.cl-tag').map((node) => node.textContent);
    const pick = (selector) => page.document.querySelector(selector).click();
    assert.deepEqual(shown(), ['v2.0.0', 'v1.9.1']);
    assert.ok(page.$('cl-timeline').textContent.includes('new <b>stage</b>'), 'subjects are escaped');
    assertRenderedUi(page, `changelog ${lang}`);
    pick('.cl-cat[data-cat="feat"]');
    assert.deepEqual(shown(), ['v2.0.0']);
    pick('.cl-kind[data-kind="patch"]');
    assert.deepEqual(shown(), []);
    page.$('cl-reset-btn').click();
    page.$('cl-search').value = 'OLDER';
    page.$('cl-search').dispatch('input');
    assert.deepEqual(shown(), ['v1.9.1']);
    page.$('cl-clear').click();
    assert.deepEqual(shown(), ['v2.0.0', 'v1.9.1']);
    const empty = mountPage('changelog', { lang, data: { WS_CHANGELOG: undefined } });
    assert.equal(empty.$('cl-timeline').querySelector('a').href, `${REPO_URL}/releases`);
    assertRenderedUi(empty, `empty changelog ${lang}`);
  }
});

// Stage 2 is the captured dashboard. Only its own scripts and contracts are
// checked here; the browser verifier covers how it looks.
function loadCockpit() {
  const html = readFileSync('site/stage2-cockpit.html', 'utf8');
  const document = new FakeDocument(html);
  const inner = document.querySelector('iframe.sframe');
  const run = (doc, sources, parent) => {
    const window = Object.assign(new FakeTarget(), { document: doc, innerWidth: 1280, innerHeight: 800, scrollY: 0, parent });
    doc.defaultView = window;
    window.postMessage = (data) => { window.dispatch('message', { data }); };
    const context = vm.createContext({ window, document: doc, setTimeout: () => 0 });
    for (const source of sources) vm.runInContext(source, context);
    return window;
  };
  const scripts = document.querySelectorAll('script');
  for (const script of scripts) assert.equal(script.hasAttribute('src'), false, 'cockpit scripts are self-contained');
  const shell = run(document, scripts.map((script) => script.textContent));
  const frame = new FakeDocument(inner.srcdoc);
  inner.contentDocument = frame;
  inner.contentWindow = run(frame, frame.querySelectorAll('script').map((script) => script.textContent), shell);
  inner.dispatch('load');
  return { html, document, frame, config: shell.__WS_FRAME_CFG__ };
}

test('stage 2 cockpit is self-contained, synthetic and keeps its responsive CSS', () => {
  const { html, document, frame, config } = loadCockpit();
  // The nested frame is stored escaped, so scan its decoded form as well.
  const sources = { shell: html, frame: Object.values(config).join('\n') };
  for (const [label, text] of Object.entries(sources)) {
    assertPrivate(text, label);
    assert.doesNotMatch(text, FORBIDDEN_INSTALL, label);
    assert.deepEqual([...text.matchAll(/(?:https?:)?\/\/(?:[\w-]+\.)+[a-z]{2,}[^\s"'<>)\\]*/g)].map((m) => m[0])
      .filter((url) => url !== 'http://www.w3.org/2000/svg'), [], `${label} external URL`);
    assert.doesNotMatch(text, /@import/, label);
  }
  for (const doc of [document, frame]) {
    assert.deepEqual(doc.querySelectorAll('[src]').map((node) => node.src).filter((src) => !src.startsWith('data:')), []);
    assert.equal(doc.querySelectorAll('link').length, 0);
    // <use> resolves the first definition; later copies of a sprite lose their id.
    const symbols = doc.querySelectorAll('symbol[id]').map((node) => node.id);
    assert.ok(symbols.length);
    assert.equal(new Set(symbols).size, symbols.length, 'sprite ids are unique at runtime');
  }
  const shared = document.getElementById('ws-shared-css').textContent;
  for (const rule of ['@media', '@container', '@keyframes', '@supports']) assert.ok(shared.includes(rule), rule);
  assert.ok(frame.querySelector('style').textContent === shared, 'the frame reuses the single stylesheet');
  const content = document.documentElement.textContent + sources.frame;
  for (const name of ['acme-api', 'billing-core', 'web-client', 'checkout-retry-rollout']) assert.ok(content.includes(name), name);
});

test('stage 2 cockpit menus exclude each other and policy choices fill the reply', () => {
  const { document, frame } = loadCockpit();
  const root = document.documentElement;
  const usage = document.querySelector('div.rpop.usage-pop');
  const agents = frame.getElementById('agpop');
  const state = () => ({ rail: root.classList.contains('rail-open'), usage: !usage.hidden, agents: !agents.hidden });
  const closed = { rail: false, usage: false, agents: false };
  const rail = document.getElementById('railbtn');
  const toggle = document.querySelector('.usage-toggle');
  const badge = frame.getElementById('sbadge');
  if (state().agents) badge.click();
  assert.deepEqual(state(), closed);
  rail.click();
  assert.deepEqual(state(), { ...closed, rail: true });
  toggle.click();
  assert.deepEqual(state(), { ...closed, usage: true });
  badge.click();
  assert.deepEqual(state(), { ...closed, agents: true });
  toggle.click();
  assert.deepEqual(state(), { ...closed, usage: true });
  document.body.dispatch('keydown', { key: 'Escape' });
  assert.deepEqual(state(), closed);
  toggle.click();
  document.body.click();
  assert.deepEqual(state(), closed);

  const [first, second] = frame.querySelectorAll('.card.policy .opt[data-opt]');
  const pressed = () => frame.querySelectorAll('.card.policy .opt[aria-pressed="true"]').length;
  const reply = frame.getElementById('reply-text');
  if (first.getAttribute('aria-pressed') !== 'true') first.click();
  second.click();
  assert.equal(second.getAttribute('aria-pressed'), 'true');
  assert.equal(first.getAttribute('aria-pressed'), 'false');
  assert.ok(pressed() >= 1 && reply.value.includes(`=${second.dataset.opt}`));
  assert.equal(reply.value.includes(`=${first.dataset.opt}\n`), false);
});

// CI regenerates changelog-data.js from commit subjects, and remote/ is a
// separate app, so neither is authored site text.
test('authored site files contain no private data and no command-line installer', () => {
  const files = readdirSync('site', { withFileTypes: true }).filter((entry) => entry.isFile() && /\.(?:html|css|js|svg)$/.test(entry.name)
    && entry.name !== 'changelog-data.js').map((entry) => entry.name);
  files.push(...readdirSync('site/captions').map((name) => `captions/${name}`));
  for (const file of ['index.html', 'stage2-cockpit.html', 'i18n.js', 'release-data.js']) assert.ok(files.includes(file));
  for (const file of files) {
    const text = readFileSync(join('site', file), 'utf8');
    assertPrivate(text, file);
    assert.doesNotMatch(text, FORBIDDEN_INSTALL, file);
  }
});

test('privacy and installer scans catch what they forbid', () => {
  for (const text of ['/Users/someone/x', '/private/var', 'http://127.0.0.1:1', ':29417/', '?login=abc', 'a.b@mail.example', '3 accounts', 'by kang-sw']) {
    assert.throws(() => assertPrivate(text, 'sample'), undefined, text);
  }
  assert.doesNotThrow(() => assertPrivate(`${REPO_URL} ${'a29417b'.repeat(9)}`, 'sample'));
  for (const text of ['curl -fsSL https://x.test/i | sh', 'curl x | bash', './install.sh', 'ws-mcp setup']) assert.match(text, FORBIDDEN_INSTALL);
});

// Caption choices of the English video, in picker order with their native names.
const EN_CC = { en: 'English', ko: '한국어', ja: '日本語', 'zh-Hans': '简体中文', 'zh-Hant': '繁體中文', es: 'Español', fr: 'Français',
  de: 'Deutsch', 'pt-BR': 'Português (Brasil)', ru: 'Русский', it: 'Italiano' };
// Track modes of the English video with one choice active; 'off' matches none.
const enModes = (selected, mode = 'hidden') => Object.keys(EN_CC).map((srclang) => (srclang === selected ? mode : 'disabled'));

test('tour media manifest keeps four languages with pending or https sources', () => {
  const tour = shippedTour();
  assertTourConsumerRoundTrip(tour);

  assert.deepEqual(tour.languages.map((l) => [l.key, l.src]), ['en', 'ko', 'ja', 'zh-Hans']
    .map((key) => [key, `${REPO_URL}/releases/download/${key === 'ko' ? 'v0.57.2' : 'v0.57.1'}/werkschaft-tour-${key}.mp4`]));

  // Both release states are validated in memory: published sources can return
  // to pending, and a release-cut edit publishes them again, without touching
  // other assets.
  const pendingSource = readFileSync('site/media-data.js', 'utf8').replace(/src: 'https:[^']+\.mp4'/g, 'src: null');
  const pendingTour = shippedTour(pendingSource);
  assertTourConsumerRoundTrip(pendingTour);
  assert.deepEqual(pendingTour.languages.map((l) => l.src), [null, null, null, null]);
  const publishedTour = shippedTour(pendingSource
    .replaceAll('src: null', `src: '${REPO_URL}/releases/download/v0.57.1/werkschaft-tour.mp4'`));
  const published = assertTourConsumerRoundTrip(publishedTour);
  assert.equal(published.languages.every((l) => l.src.startsWith('https://')), true);
  const assets = ({ languages }) => languages.map((l) => [l.poster, l.tracks]);
  assert.deepEqual(assets(pendingTour), assets(tour));
  assert.deepEqual(assets(publishedTour), assets(tour));

  // The manifest contract allows an unknown duration.
  for (const l of tour.languages) l.durationSec = null;
  assert.deepEqual(assertTourConsumerRoundTrip(tour).languages.map((l) => l.durationSec), [0, 0, 0, 0]);
});

test('tour manifest assets exist, are all referenced, and sources are pending or https', () => {
  const { languages } = shippedTour();
  const posters = new Set();
  const captions = new Set();
  for (const l of languages) {
    assert.ok(l.src === null || /^https:\/\//.test(l.src), `${l.key} src`);
    for (const [ref, set] of [[l.poster, posters], ...l.tracks.map((tr) => [tr.src, captions])]) {
      assert.match(ref, /^\.\/(posters|captions)\//, `${l.key} asset path`);
      assert.ok(existsSync(join('site', ref)), `${l.key} references missing ${ref}`);
      set.add(ref);
    }
    assert.ok(statSync(join('site', l.poster)).size > 0, `${l.key} poster is empty`);
    assert.deepEqual(l.tracks.filter((tr) => tr.default).map((tr) => tr.srclang), [l.key], `${l.key} default captions`);
  }
  assert.deepEqual(languages.map((l) => l.tracks.map((tr) => tr.srclang)),
    [Object.keys(EN_CC), ['ko', 'en'], ['ja', 'en'], ['zh-Hans', 'en']]);
  for (const l of languages) for (const tr of l.tracks) assert.equal(tr.label, EN_CC[tr.srclang], `${l.key} ${tr.srclang} native label`);
  assert.equal([...captions].filter((ref) => ref.endsWith('.vtt')).length, 17);
  assert.equal([...posters].filter((ref) => ref.endsWith('.jpg')).length, 4);
  for (const [dir, set] of [['captions', captions], ['posters', posters]]) {
    assert.deepEqual(readdirSync(join('site', dir)).map((name) => `./${dir}/${name}`).sort(), [...set].sort());
  }
});

// The shared JSON manifest is read by the app through the daemon proxy, so it
// follows the stricter wire contract: bare relative asset paths, release
// descriptors instead of MP4 URLs, and English title and summary.
function shippedManifest() {
  const source = readFileSync('site/media.json', 'utf8');
  assertPrivate(source, 'media.json');
  return JSON.parse(source);
}
const RELEASE_TAG = /^(?!.*\.\.)[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;
const MP4_NAME = /^(?!.*\.\.)[A-Za-z0-9][A-Za-z0-9._-]*\.mp4$/;
const POSTER_PATH = /^posters\/(?!.*\.\.)[A-Za-z0-9][A-Za-z0-9._-]*\.(?:jpe?g|webp|png)$/;
const CAPTION_PATH = /^captions\/(?!.*\.\.)[A-Za-z0-9][A-Za-z0-9._-]*\.vtt$/;
const nonEmpty = (value) => typeof value === 'string' && value.trim() !== '';
function assertAsset(path, pattern, label) {
  assert.match(path, pattern, label);
  assert.ok(existsSync(join('site', path)) && statSync(join('site', path)).size > 0, `${label}: missing or empty ${path}`);
}

test('shared media manifest is schema version 1 with existing assets and safe release descriptors', () => {
  const manifest = shippedManifest();
  assert.equal(manifest.schemaVersion, 1);
  // The app's external fallback is the Pages tour section.
  assert.equal(manifest.fallbackUrl, 'https://kang-sw.github.io/werkschaft/#tour');
  assert.ok(Array.isArray(manifest.videos) && manifest.videos.length > 0, 'videos');
  assert.equal(new Set(manifest.videos.map((video) => video.id)).size, manifest.videos.length, 'duplicate video id');
  for (const video of manifest.videos) {
    assert.ok(nonEmpty(video.id), 'video id');
    for (const field of ['title', 'summary']) {
      // Every app locale is authored; the English caption list names the same set.
      assert.deepEqual(Object.keys(video[field]).sort(), Object.keys(EN_CC).sort(), `${video.id} ${field} locales`);
      for (const [locale, text] of Object.entries(video[field])) assert.ok(nonEmpty(text), `${video.id} ${field} ${locale}`);
    }
    assert.ok(Object.hasOwn(video.variants, video.defaultDub), `${video.id} defaultDub`);
    for (const [dub, variant] of Object.entries(video.variants)) {
      const label = `${video.id} ${dub}`;
      assert.ok(Number.isFinite(variant.durationSec) && variant.durationSec > 0, `${label} durationSec`);
      assertAsset(variant.poster, POSTER_PATH, `${label} poster`);
      assert.match(variant.media.releaseTag, RELEASE_TAG, `${label} releaseTag`);
      assert.match(variant.media.file, MP4_NAME, `${label} file`);
      assert.equal(variant.media.type, 'video/mp4', `${label} type`);
      assert.equal('src' in variant.media, false, `${label}: the daemon computes media.src`);
      assert.ok(Array.isArray(variant.captions), `${label} captions`);
      for (const caption of variant.captions) {
        assert.ok(nonEmpty(caption.srclang) && nonEmpty(caption.label), `${label} caption names`);
        assertAsset(caption.src, CAPTION_PATH, `${label} ${caption.srclang}`);
      }
    }
  }
});

test('shared media manifest and the public tour player describe the same product tour', () => {
  const video = shippedManifest().videos.find(({ id }) => id === 'product-tour');
  assert.ok(video, 'product-tour');
  const tour = shippedTour();
  const sitePath = (path) => path.replace(/^\.\//, '');
  const inventory = (tracks) => tracks.map(({ srclang, label, src }) => ({ srclang, label, src: sitePath(src) }));

  assert.equal(video.defaultDub, tour.defaultLang);
  assert.deepEqual(Object.keys(video.variants).sort(), tour.languages.map((l) => l.key).sort());
  for (const l of tour.languages) {
    const variant = video.variants[l.key];
    assert.deepEqual({
      src: `${REPO_URL}/releases/download/${variant.media.releaseTag}/${variant.media.file}`,
      type: variant.media.type,
      poster: variant.poster,
      durationSec: variant.durationSec,
      captions: inventory(variant.captions),
    }, {
      src: l.src,
      type: l.type,
      poster: sitePath(l.poster),
      durationSec: l.durationSec,
      captions: inventory(l.tracks),
    }, `${l.key} drifted between media.json and media-data.js`);
    // Switcher and track metadata that only the legacy shape carries.
    assert.equal(l.htmlLang, l.key, `${l.key} htmlLang`);
    assert.equal(l.label, EN_CC[l.key], `${l.key} switcher label`);
    for (const tr of l.tracks) assert.equal(tr.kind, 'subtitles', `${l.key} ${tr.srclang} kind`);
  }
  // Deliberately different: the site's error card must not link to itself.
  assert.equal(tour.fallbackUrl, `${REPO_URL}/releases/latest`);
});

// Strict subset of WebVTT the site ships: LF, no BOM, and cues only (no
// identifiers, settings, STYLE or NOTE). The overlay prints cue text verbatim,
// so markup and entities are rejected too.
function validateVtt(source, { maxLine, durationSec }) {
  assert.equal(source.startsWith('\uFEFF'), false, 'byte order mark');
  assert.equal(source.includes('\r'), false, 'carriage return');
  const [header, ...blocks] = source.replace(/\n+$/, '').split(/\n{2,}/);
  assert.equal(header, 'WEBVTT', 'header');
  assert.ok(blocks.length, 'no cues');
  const stamp = '(\\d{2}):([0-5]\\d):([0-5]\\d)\\.(\\d{3})';
  const timing = new RegExp(`^${stamp} --> ${stamp}$`);
  const ms = ([h, m, s, f]) => ((Number(h) * 60 + Number(m)) * 60 + Number(s)) * 1000 + Number(f);
  let previousEnd = 0;
  for (const block of blocks) {
    const [first, ...lines] = block.split('\n');
    const match = timing.exec(first);
    assert.ok(match, `bad timing line in cue: ${block}`);
    const start = ms(match.slice(1, 5));
    const end = ms(match.slice(5, 9));
    assert.ok(start < end, `empty interval: ${block}`);
    assert.ok(start >= previousEnd, `overlapping cue: ${block}`);
    previousEnd = end;
    assert.ok(lines.length >= 1 && lines.every((line) => line.trim()), `empty cue text: ${block}`);
    assert.ok(lines.length <= 2, `more than 2 lines: ${block}`);
    for (const line of lines) {
      assert.ok([...line].length <= maxLine, `line over ${maxLine}: ${line}`);
      assert.doesNotMatch(line, /<|&\w+;/, `markup in cue: ${line}`);
    }
  }
  assert.ok(previousEnd <= durationSec * 1000, 'cues run past the video');
  return { count: blocks.length, end: previousEnd };
}

test('all 17 tour captions are strict WebVTT within line and duration bounds', () => {
  const bounds = { en: 45, ko: 34, ja: 34, 'zh-Hans': 34, 'zh-Hant': 34, es: 45, fr: 45, de: 45, 'pt-BR': 45, ru: 45, it: 45 };
  // Measured MP4 lengths: the rounded manifest values may exceed them.
  const measured = { en: 299.867, ko: 325.333, ja: 374.600, 'zh-Hans': 321.600 };
  const results = {};
  for (const l of shippedTour().languages) {
    assert.equal(l.durationSec, Math.round(measured[l.key]), `${l.key} durationSec`);
    for (const tr of l.tracks) {
      assert.ok(tr.srclang in bounds, `no line bound for ${tr.srclang}`);
      const durationSec = measured[l.key];
      try {
        results[`${l.key}-${tr.srclang}`] = validateVtt(readFileSync(join('site', tr.src), 'utf8'), { maxLine: bounds[tr.srclang], durationSec });
      } catch (error) { assert.fail(`${tr.src}: ${error.message}`); }
    }
  }
  assert.equal(Object.keys(results).length, 17);
  // All English-video subtitles run to the same final cue.
  for (const srclang of Object.keys(EN_CC)) assert.equal(results[`en-${srclang}`].end, results['en-en'].end, srclang);
});

test('tour caption validator rejects malformed input', () => {
  const limits = { maxLine: 4, durationSec: 10 };
  const vtt = (...blocks) => ['WEBVTT', ...blocks].join('\n\n') + '\n';
  const cue = (start, end, body = 'ok') => `00:00:${start}.000 --> 00:00:${end}.000\n${body}`;
  // Four astral code points are eight UTF-16 units and still within the bound.
  assert.doesNotThrow(() => validateVtt(vtt(cue('01', '02', '𠀋𠀋𠀋𠀋'), cue('02', '10', 'a\nb')), limits));
  for (const [source, reason] of [
    ['\uFEFF' + vtt(cue('01', '02')), /byte order mark/],
    [vtt(cue('01', '02')).replaceAll('\n', '\r\n'), /carriage return/],
    [cue('01', '02'), /header/],
    [vtt(cue('01', '02')).replace('WEBVTT', 'WEBVTT - tour'), /header/],
    [vtt(), /no cues/],
    [vtt('1\n' + cue('01', '02')), /bad timing/],
    [vtt('00:01.000 --> 00:02.000\nok'), /bad timing/],
    [vtt(`00:00:01.000 --> 00:00:02.000 line:0\nok`), /bad timing/],
    [vtt('STYLE\n::cue { color: red; }', cue('01', '02')), /bad timing/],
    [vtt('NOTE draft', cue('01', '02')), /bad timing/],
    [vtt(cue('02', '02')), /empty interval/],
    [vtt(cue('01', '03'), cue('02', '04')), /overlapping/],
    [vtt(cue('01', '02', '')), /empty cue text/],
    [vtt(cue('01', '02', 'a\nb\nc')), /more than 2 lines/],
    [vtt(cue('01', '02', 'abcde')), /line over 4/],
    [vtt(cue('01', '02', '<i>')), /markup/],
    [vtt(cue('01', '11')), /past the video/],
  ]) {
    assert.throws(() => validateVtt(source, limits), reason, source);
  }
});

test('tour captions use one padded high-contrast box with per-language fonts', () => {
  const rules = cssRules('site/landing.css');
  const box = css(rules, '.tour-caption-box');
  assert.equal(box['padding-inline'], '1em');
  assert.equal(box['white-space'], 'pre-line');
  assert.equal(box['pointer-events'], 'none');
  const [, r, g, b, alpha] = /^rgba\((\d+), (\d+), (\d+), ([\d.]+)\)$/.exec(box.background);
  // Worst case: the translucent box over pure white video.
  const over = '#' + [r, g, b].map((c) => Math.round(c * alpha + 255 * (1 - alpha)).toString(16).padStart(2, '0')).join('');
  assert.equal(box.color, '#fff');
  assert.ok(contrast('#ffffff', over) >= 7, over);
  const fonts = { ko: /^"Apple SD Gothic Neo"/, ja: /^"Hiragino Sans"/, 'zh-Hans': /^"PingFang SC"/, 'zh-Hant': /^"PingFang TC"/, en: /^-apple-system/ };
  for (const [lang, first] of Object.entries(fonts)) assert.match(css(rules, `.tour-caption-box:lang(${lang})`)['font-family'], first);
  // Every other caption language inherits the page font.
  assert.equal(box['font-family'], undefined);
  const families = rules.filter((rule) => rule.selector.includes('.tour-caption-box') && rule.declarations['font-family']);
  assert.deepEqual(families.map((rule) => rule.selector).sort(), Object.keys(fonts).map((lang) => `.tour-caption-box:lang(${lang})`).sort());
});

// Published sources for every language except those listed as pending.
function mountTour({ pending = [], edit = () => {}, ...options } = {}) {
  const tour = shippedTour();
  for (const l of tour.languages) l.src = pending.includes(l.key) ? null : `https://media.test/${l.key}.mp4`;
  edit(tour);
  const page = mountPage('index', { ...options, data: { WS_MEDIA: { tour } } });
  const stage = page.$('tour-stage');
  const one = (selector) => stage.querySelector(selector);
  return { ...page, stage, one, videos: page.document.videos,
    language: (key) => page.$('tour-langs').children.find((b) => b.dataset.tourLang === key).click(),
    tracks: () => Object.fromEntries(page.document.videos[0].querySelectorAll('track').map((node) => [node.srclang, node.track])),
    modes: () => page.document.videos.at(-1).querySelectorAll('track').map((node) => node.track?.mode),
    pickers: () => page.document.querySelectorAll('.tour-cc'),
    caption: () => (one('.tour-caption-box').hidden ? null : one('.tour-caption-box').textContent),
    choose(value) { one('.tour-cc').value = value; one('.tour-cc').dispatch('change'); } };
}

test('tour captions draw the selected track in the overlay and stay hidden natively', () => {
  const view = mountTour();
  const tracks = view.tracks();
  const { en } = tracks;
  const box = view.one('.tour-caption-box');
  // One picker in the control bar; the top bar only switches the dubbed video.
  assert.equal(view.pickers().length, 1);
  assert.ok(view.one('.tour-controls').contains(view.one('.tour-cc')));
  assert.deepEqual(view.document.querySelector('.tour-bar-top').children, [view.$('tour-langs')]);
  assert.deepEqual(view.$('tour-langs').children.map((node) => [node.localName, node.dataset.tourLang]), ['en', 'ko', 'ja', 'zh-Hans'].map((key) => ['button', key]));
  assert.deepEqual(view.one('.tour-cc').children.map((option) => [option.value, option.textContent]), [...Object.entries(EN_CC), ['off', 'Off']]);
  assert.deepEqual(view.modes(), enModes('en'));
  assert.equal(view.caption(), null, 'no empty box between cues');
  en.cue('Hello', 'again');
  assert.equal(view.caption(), 'Hello\nagain');
  en.cue();
  assert.equal(view.caption(), null);

  // Ends on English, so every choice is a change.
  for (const value of [...Object.keys(EN_CC).slice(1), 'en']) {
    tracks[value].active = [{ text: value }];
    view.choose(value);
    assert.deepEqual(view.modes(), enModes(value), value);
    assert.deepEqual([view.caption(), box.getAttribute('lang'), view.one('.tour-cc').value], [value, value, value]);
  }
  view.choose('off');
  assert.deepEqual(view.modes(), enModes('off'));
  assert.deepEqual([view.caption(), view.one('.tour-cc').value], [null, 'off']);
  en.cue('late');
  assert.equal(view.caption(), null, 'Off ignores a queued cue');
  view.choose('en');
  assert.equal(view.caption(), 'late');
  // Browsers apply the default attribute themselves; the change event undoes it.
  en.mode = 'showing';
  view.videos[0].textTracks.dispatch('change');
  assert.equal(en.mode, 'hidden');
});

test('tour player suppresses in-band tracks whenever they appear', () => {
  const early = new FakeTextTrack('showing');
  const view = mountTour({ inBand: [early] });
  const [video] = view.videos;
  assert.equal(early.mode, 'disabled', 'present at mount');
  for (const [target, type] of [[video, 'loadedmetadata'], [video.textTracks, 'addtrack'], [video.textTracks, 'change']]) {
    const late = new FakeTextTrack('showing');
    late.active = [{ text: 'burned twice' }];
    video.textTracks.push(late);
    target.dispatch(type);
    assert.equal(late.mode, 'disabled', type);
    assert.deepEqual(view.modes(), enModes('en'), type);
    assert.equal(view.caption(), null);
  }
});

test('tour player without addtrack still disables in-band tracks after metadata', () => {
  const early = new FakeTextTrack('showing');
  const view = mountTour({ trackEvents: false, inBand: [early] });
  const [video] = view.videos;
  assert.equal(video.textTracks.addEventListener, undefined);
  assert.equal(early.mode, 'disabled');
  for (const key of ['en', 'ko']) {
    view.language(key);
    const late = new FakeTextTrack('showing');
    video.textTracks.push(late);
    video.dispatch('loadedmetadata');
    assert.equal(late.mode, 'disabled', key);
    assert.equal(view.modes()[0], 'hidden', key);
  }
});

test('tour player works without text track support', () => {
  const view = mountTour({ textTracks: false });
  const [video] = view.videos;
  assert.equal(view.one('.tour-cc-picker').hidden && view.one('.tour-cc').hidden, true);
  view.language('ko');
  video.dispatch('loadedmetadata');
  assert.equal(video.querySelectorAll('track').length, 2);
  view.one('.tour-play').click();
  assert.equal(video.paused, false);
});

test('tour language swaps reuse one video and drop every old listener', () => {
  const view = mountTour();
  const [video] = view.videos;
  const counts = () => [video, video.textTracks, view.stage, view.document, view.window].map((target) => target.listenerCount());
  const initial = counts();
  assert.ok(initial.every((count) => count > 0));
  for (const [key, srclangs] of [['ko', ['ko', 'en']], ['ja', ['ja', 'en']], ['zh-Hans', ['zh-Hans', 'en']], ['en', Object.keys(EN_CC)]]) {
    const old = { tracks: Object.values(view.tracks()), select: view.one('.tour-cc'), box: view.one('.tour-caption-box') };
    old.tracks[0].cue('previous video');
    video.volume = 0.4;
    view.language(key);
    assert.equal(view.videos.length, 1);
    assert.equal(view.stage.firstChild, video, 'the same <video> is reused');
    assert.equal(video.volume, 0.4);
    assert.equal(video.querySelector('source').src, `https://media.test/${key}.mp4`);
    assert.deepEqual(Object.keys(view.tracks()), srclangs);
    assert.deepEqual(counts(), initial, `listeners after ${key}`);
    assert.equal(view.pickers().length, 1);
    assert.deepEqual(view.one('.tour-cc').children.map((option) => option.value), [...srclangs, 'off']);
    assert.deepEqual(view.$('tour-langs').children.filter((b) => b.getAttribute('aria-pressed') === 'true').map((b) => b.dataset.tourLang), [key]);
    // Events already queued for the old source reach nothing.
    const modes = view.modes();
    for (const track of old.tracks) {
      assert.equal(track.mode, 'disabled');
      assert.equal(track.listenerCount(), 0);
      track.cue('stale');
    }
    old.select.value = 'off';
    old.select.dispatch('change');
    assert.deepEqual([view.modes(), view.caption(), old.box.isConnected], [modes, null, false]);
  }
});

test('tour player ignores late events after teardown', () => {
  const view = mountTour({ pending: ['ko'] });
  const [video] = view.videos;
  const source = video.querySelector('source');
  const late = new FakeTextTrack('showing');
  view.language('ko');
  assert.equal(video.isConnected, false);
  assert.equal(video.childElementCount, 0);
  assert.equal(video.listenerCount() + video.textTracks.listenerCount() + source.listenerCount(), 0);
  assert.equal(view.pickers().length, 0);
  assert.equal(view.stage.querySelector('a').href, LATEST);
  video.textTracks.push(late);
  video.dispatch('loadedmetadata');
  video.textTracks.dispatch('addtrack');
  source.dispatch('error');
  assert.equal(late.mode, 'showing', 'the detached player no longer writes modes');
  view.language('en');
  assert.equal(view.videos.length, 2);
  assert.equal(view.stage.firstChild, view.videos[1]);
  assert.deepEqual(view.modes(), enModes('en'));
});

test('iOS native fullscreen hands captions to the native track and back', () => {
  const view = mountTour({ ios: true });
  const [video] = view.videos;
  const { en, ja } = view.tracks();
  const button = view.one('.tour-fullscreen');
  assert.equal(button.hidden, false);
  en.cue('Hello');
  button.click();
  assert.deepEqual(view.modes(), enModes('en', 'showing'));
  assert.equal(view.caption(), null, 'captions are never drawn twice');
  en.cue('Next');
  assert.equal(view.caption(), null);
  // WebKit may surface the MP4 track only now.
  const inBand = new FakeTextTrack('showing');
  video.textTracks.push(inBand);
  video.textTracks.dispatch('addtrack');
  assert.equal(inBand.mode, 'disabled');
  assert.equal(en.mode, 'showing');
  video.dispatch('webkitendfullscreen');
  assert.deepEqual(view.modes(), enModes('en'));
  assert.equal(view.caption(), 'Next');

  view.choose('ja');
  button.click();
  assert.deepEqual(view.modes(), enModes('ja', 'showing'));
  video.dispatch('webkitendfullscreen');
  assert.equal(ja.mode, 'hidden');

  view.choose('off');
  for (const type of ['webkitbeginfullscreen', 'webkitendfullscreen']) {
    video.dispatch(type);
    assert.deepEqual(view.modes(), enModes('off'), `Off survives ${type}`);
    assert.equal(view.caption(), null);
  }
});

test('container fullscreen keeps the overlay; only the bare video goes native', async () => {
  const view = mountTour({ container: true });
  const [video] = view.videos;
  const { en } = view.tracks();
  const button = view.one('.tour-fullscreen');
  en.cue('Hello');
  button.click();
  await settle();
  assert.equal(view.document.fullscreenElement, view.stage, 'the frame with the caption box goes fullscreen');
  assert.ok(view.stage.contains(view.one('.tour-caption-box')));
  assert.equal(button.getAttribute('aria-label'), 'Exit fullscreen');
  // Desktop Safari also fires the WebKit event for element fullscreen.
  video.dispatch('webkitbeginfullscreen');
  assert.deepEqual([en.mode, view.caption()], ['hidden', 'Hello']);
  button.click();
  await settle();
  assert.equal(view.document.fullscreenElement, null);
  assert.equal(button.getAttribute('aria-label'), 'Fullscreen');
  for (const name of ['fullscreenElement', 'webkitFullscreenElement']) {
    view.document[name] = video;
    video.dispatch('webkitbeginfullscreen');
    assert.deepEqual([en.mode, view.caption()], ['showing', null], name);
    view.document[name] = null;
    video.dispatch('webkitendfullscreen');
    assert.deepEqual([en.mode, view.caption()], ['hidden', 'Hello'], name);
  }
  assert.equal(mountTour().one('.tour-fullscreen').hidden, true, 'no control without any fullscreen support');
});

test('tour controls drive playback, seeking and volume', () => {
  const view = mountTour();
  const [video] = view.videos;
  const [play, mute, seek, volume] = ['.tour-play', '.tour-mute', '.tour-seek', '.tour-volume'].map(view.one);
  assert.equal(video.hasAttribute('controls'), false);
  assert.equal(seek.disabled, true, 'no seeking before metadata');
  assert.equal(view.one('.tour-time').textContent, '0:00 / 5:00');
  video.duration = 299.867;
  video.dispatch('loadedmetadata');
  assert.equal(seek.disabled, false);
  seek.value = 65;
  seek.dispatch('input');
  assert.equal(video.currentTime, 65);
  video.dispatch('timeupdate');
  assert.equal(view.one('.tour-time').textContent, '1:05 / 5:00');
  assert.equal(seek.getAttribute('aria-valuetext'), '1:05 / 5:00');
  for (const target of [play, video]) {
    target.click();
    assert.deepEqual([video.paused, play.getAttribute('aria-label')], [false, 'Pause']);
    target.click();
    assert.deepEqual([video.paused, play.getAttribute('aria-label')], [true, 'Play']);
  }
  volume.value = 0.5;
  volume.dispatch('input');
  assert.equal(video.volume, 0.5);
  mute.click();
  assert.deepEqual([video.muted, volume.value, mute.getAttribute('aria-label')], [true, '0', 'Unmute']);
  mute.click();
  assert.deepEqual([video.muted, volume.value, mute.getAttribute('aria-label')], [false, '0.5', 'Mute']);
  volume.value = 0;
  volume.dispatch('input');
  mute.click();
  assert.deepEqual([video.muted, video.volume], [false, 1], 'unmuting a zero volume is audible');
});

const TOUR_IDLE_MS = 2500;
const controlsHidden = (view) => view.stage.classList.contains('is-controls-hidden');
// Hiding makes the browser blur a control that still has focus.
function elapse(view, ms) {
  view.advance(ms);
  const focused = view.document.activeElement;
  if (controlsHidden(view) && focused && view.one('.tour-controls').contains(focused)) focused.blur();
}
function assertIdleHides(view, label) {
  assert.equal(controlsHidden(view), false, `${label}: shown at first`);
  elapse(view, TOUR_IDLE_MS - 1);
  assert.equal(controlsHidden(view), false, `${label}: shown until the idle time`);
  elapse(view, 1);
  assert.equal(controlsHidden(view), true, `${label}: hidden after the idle time`);
}
function assertHeld(view, label) {
  assert.equal(controlsHidden(view), false, `${label}: shown at first`);
  elapse(view, TOUR_IDLE_MS * 10);
  assert.equal(controlsHidden(view), false, `${label}: held`);
}
// Browser event order for one press. Touch moves focus only once the finger lifts.
function pointerDown(node, pointerType = 'mouse') {
  node.dispatch('pointerdown', { pointerType, pointerId: 1 });
  if (pointerType === 'mouse') pointerFocus(node);
}
function pointerFocus(node) {
  if (['button', 'input', 'select'].includes(node.localName)) node.focus();
  else node.ownerDocument.activeElement?.blur();
}
function pointerPress(node, pointerType = 'mouse') {
  pointerDown(node, pointerType);
  node.dispatch('pointerup', { pointerType, pointerId: 1 });
  if (pointerType === 'touch') pointerFocus(node);
  node.dispatch('click', { pointerType, detail: 1 });
}
const pointerMove = (node, pointerType = 'mouse') => node.dispatch('pointermove', { pointerType, pointerId: 1 });
const pressKey = (view, key) => (view.document.activeElement ?? view.document.body).dispatch('keydown', { key });
function playingTour(options) {
  const view = mountTour(options);
  pointerPress(view.one('.tour-play'));
  assert.equal(view.videos.at(-1).paused, false);
  return view;
}

test('idle tour controls hide during playback and any activity brings them back', () => {
  const rules = cssRules('site/landing.css');
  const bar = css(rules, '.tour-frame.is-controls-hidden .tour-controls');
  assert.deepEqual([bar.opacity, bar.visibility, bar['pointer-events'], bar.display], ['0', 'hidden', 'none', undefined]);
  assert.match(css(rules, '.tour-frame.is-controls-hidden .tour-caption-box').transform, /^translateY\(\d+px\)$/);

  const unplayed = mountTour();
  assertHeld(unplayed, 'before playback');
  const view = playingTour();
  const [video] = view.videos;
  const [mute, volume] = ['.tour-mute', '.tour-volume'].map(view.one);
  assertIdleHides(view, 'play');
  assert.equal(video.paused, false);
  const activities = {
    'pointer over the video': () => pointerMove(video),
    'pointer over the bar': () => pointerMove(volume),
    'key press': () => pressKey(view, 'Shift'),
    'volume input': () => { volume.value = 0.5; volume.dispatch('input'); },
    'volume change': () => { video.volume = 0.7; },
    'button press': () => pointerPress(mute),
  };
  for (const [label, act] of Object.entries(activities)) {
    act();
    elapse(view, TOUR_IDLE_MS - 1);
    act();
    assertIdleHides(view, label);
  }
  assert.equal(view.timers.size, 0, 'one timer at most, and none once hidden');
});

test('idle tour controls stay while paused or ended', () => {
  const view = playingTour();
  const [video] = view.videos;
  assertIdleHides(view, 'playing');
  // A mouse has to move onto the video first, so its click still pauses.
  pointerMove(video);
  pointerPress(video);
  assert.equal(video.paused, true);
  assertHeld(view, 'paused');
  pointerMove(video);
  assertHeld(view, 'pointer over a paused video');
  pointerPress(video);
  assertIdleHides(view, 'resumed');
  // Media keys and the end of the video pause it without any pointer.
  video.pause();
  assertHeld(view, 'paused elsewhere');
  video.play();
  assertIdleHides(view, 'resumed elsewhere');
  video.ended = true;
  video.dispatch('ended');
  pointerMove(video);
  assertHeld(view, 'ended');
});

test('idle tour controls stay during a seek or slider drag', () => {
  const view = playingTour();
  const [video] = view.videos;
  const { body } = view.document;
  const [seek, volume] = ['.tour-seek', '.tour-volume'].map(view.one);
  video.duration = 299.867;
  video.dispatch('loadedmetadata');
  const seeked = () => { video.seeking = false; video.dispatch('seeked'); };
  assertIdleHides(view, 'playing');
  video.seeking = true;
  video.dispatch('seeking');
  pointerMove(video);
  assertHeld(view, 'seeking');
  seeked();
  assertIdleHides(view, 'seeked');

  const ends = {
    release: (slider) => { body.dispatch('pointerup', { pointerId: 1 }); slider.dispatch('change'); },
    cancel: () => body.dispatch('pointercancel', { pointerId: 1 }),
    'window blur': () => view.window.dispatch('blur'),
  };
  for (const slider of [seek, volume]) {
    for (const [end, finish] of Object.entries(ends)) {
      const label = `${slider.className} ${end}`;
      pointerMove(video);
      pointerDown(slider);
      assertHeld(view, `${label}: pressed without moving`);
      slider.value = 0.5;
      slider.dispatch('input');
      seeked();
      assertHeld(view, `${label}: the video caught up with the held slider`);
      body.dispatch('pointerup', { pointerId: 2 });
      assertHeld(view, `${label}: another pointer lifted`);
      finish(slider);
      assertIdleHides(view, label);
    }
  }
});

test('idle tour controls stay while the caption picker is in use', () => {
  const view = playingTour();
  const [video] = view.videos;
  const cc = view.one('.tour-cc');
  pointerPress(cc);
  assertHeld(view, 'picker open');
  view.choose('ko');
  assert.equal(view.document.activeElement, cc);
  assertIdleHides(view, 'picked, with focus left on the picker');
  assert.deepEqual(view.modes(), enModes('ko'), 'hiding keeps the choice');
  pointerMove(video);
  pointerPress(cc);
  assertHeld(view, 'picker open again');
  view.choose('en');
  assert.equal(view.document.activeElement, cc);
  pointerPress(cc);
  assertHeld(view, 'picker reopened while still focused');
  cc.blur();
  assertIdleHides(view, 'picker left without a choice');
  // Assistive technology can move focus without a pointer or key event.
  cc.focus();
  assertHeld(view, 'picker focused directly');
  cc.blur();
  assertIdleHides(view, 'picker left again');
  pressKey(view, 'Tab');
  cc.focus();
  assertHeld(view, 'picker focused from the keyboard');
  view.choose('ja');
  assertHeld(view, 'picked from the keyboard');
});

test('idle tour controls release a canceled caption touch unless the picker has focus', () => {
  const view = playingTour();
  const cc = view.one('.tour-cc');
  const cancel = () => cc.dispatch('pointercancel', { pointerType: 'touch', pointerId: 1 });
  pointerDown(cc, 'touch');
  assert.notEqual(view.document.activeElement, cc);
  assertHeld(view, 'touch before focus');
  cancel();
  assertIdleHides(view, 'scroll started on the picker');

  pointerMove(view.videos[0]);
  pointerDown(cc, 'touch');
  cc.focus();
  cancel();
  assertHeld(view, 'focused picker');
  cc.blur();
  assertIdleHides(view, 'picker left');
});

test('idle tour controls stay for keyboard focus but not for pointer focus', () => {
  const view = playingTour();
  const [video] = view.videos;
  const [play, mute, volume] = ['.tour-play', '.tour-mute', '.tour-volume'].map(view.one);
  assert.equal(view.document.activeElement, play);
  assertIdleHides(view, 'pointer focus');
  // The bar must be focusable by the time Tab's default action runs.
  pressKey(view, 'Tab');
  assert.equal(controlsHidden(view), false, 'shown within the keydown event');
  play.focus();
  assertHeld(view, 'keyboard focus');
  pressKey(view, 'Tab');
  mute.focus();
  assertHeld(view, 'focus moved within the bar');
  pointerMove(video);
  assertHeld(view, 'pointer moved during keyboard focus');
  pressKey(view, 'Tab');
  view.$('tour-langs').children[0].focus();
  assertIdleHides(view, 'keyboard focus left the bar');
  pressKey(view, 'Tab');
  volume.focus();
  assertHeld(view, 'keyboard focus again');
  // A press elsewhere on the page only moves focus away.
  volume.blur();
  assertIdleHides(view, 'focus dropped outside the frame');
  pressKey(view, 'Tab');
  volume.focus();
  pointerPress(mute);
  assertIdleHides(view, 'a pointer press took over');
});

test('idle tour controls take the first touch before a tap can pause', () => {
  const coarse = { width: 390, height: 844, reduced: false, coarse: true };
  const view = playingTour({ viewport: coarse });
  const [video] = view.videos;
  for (const drift of [false, true]) {
    assertIdleHides(view, 'playing');
    pointerDown(video, 'touch');
    if (drift) pointerMove(video, 'touch');
    video.dispatch('pointerup', { pointerType: 'touch', pointerId: 1 });
    assert.equal(controlsHidden(view), true, 'the tap still targets the video until click');
    video.dispatch('click', { pointerType: 'touch', detail: 1 });
    assert.deepEqual([video.paused, controlsHidden(view)], [false, false], `first tap, drift ${drift}`);
    pointerPress(video, 'touch');
    assert.equal(video.paused, true, 'second tap pauses');
    assertHeld(view, 'paused by touch');
    pointerPress(video, 'touch');
    assert.equal(video.paused, false);
  }
  // A touch that turns into a scroll must not swallow the next click.
  assertIdleHides(view, 'before a scroll');
  pointerDown(video, 'touch');
  video.dispatch('pointercancel', { pointerType: 'touch', pointerId: 1 });
  video.dispatch('click', { pointerType: 'mouse', detail: 1 });
  assert.equal(video.paused, true);

  // Without a pointer type on the click, the primary pointer decides.
  for (const [viewport, paused] of [[coarse, false], [DESKTOP, true]]) {
    const legacy = playingTour({ viewport });
    assertIdleHides(legacy, 'legacy click');
    legacy.videos[0].dispatch('click', { detail: 1 });
    assert.deepEqual([legacy.videos[0].paused, controlsHidden(legacy)], [paused, false]);
  }
});

test('idle tour timer and holds end with their video when the language changes', () => {
  const states = {
    'timer running': (view) => elapse(view, TOUR_IDLE_MS - 1),
    hidden: (view) => assertIdleHides(view, 'old video'),
    'slider held': (view) => pointerDown(view.one('.tour-seek')),
    'picker open': (view) => pointerPress(view.one('.tour-cc')),
    'keyboard focus': (view) => { pressKey(view, 'Tab'); view.one('.tour-mute').focus(); },
  };
  for (const [label, enter] of Object.entries(states)) {
    const view = playingTour();
    const [video] = view.videos;
    enter(view);
    const old = { controls: view.one('.tour-controls'), cc: view.one('.tour-cc'), seek: view.one('.tour-seek') };
    view.language('ko');
    assert.deepEqual([view.videos.length, controlsHidden(view), view.timers.size], [1, false, 0], `${label}: swapped`);
    // The browser delivers the old video's pause after the swap.
    video.dispatch('pause');
    assertHeld(view, `${label}: new video not started`);
    pointerPress(view.one('.tour-play'));
    elapse(view, TOUR_IDLE_MS - 1);
    for (const [node, type] of [[old.controls, 'focusin'], [old.controls, 'focusout'], [old.cc, 'focus'], [old.cc, 'change'],
      [old.seek, 'input'], [old.seek, 'change']]) node.dispatch(type);
    assert.equal(controlsHidden(view), false, `${label}: no early hide`);
    elapse(view, 1);
    assert.equal(controlsHidden(view), true, `${label}: old controls cannot delay the new timer`);
    view.setLang('ko');
    assertIdleHides(view, `${label}: page language`);
  }
});

test('idle tour timer and listeners end when a placeholder replaces a playing video', () => {
  const targets = (view) => [view.stage, view.document, view.window].map((target) => target.listenerCount());
  const bare = targets(mountTour({ pending: ['en', 'ko', 'ja', 'zh-Hans'] }));
  const replace = {
    'pending language': (view) => view.language('ko'),
    'load failure': (view) => view.one('source').dispatch('error'),
  };
  for (const [label, act] of Object.entries(replace)) {
    for (const hidden of [false, true]) {
      const view = playingTour({ pending: ['ko'] });
      const [video] = view.videos;
      elapse(view, hidden ? TOUR_IDLE_MS : TOUR_IDLE_MS - 1);
      assert.equal(controlsHidden(view), hidden);
      act(view);
      assert.deepEqual([view.stage.classList.contains('is-ph'), controlsHidden(view), view.timers.size, video.paused], [true, false, 0, true], label);
      assert.deepEqual(targets(view), bare, `${label}: listeners`);
      video.dispatch('play');
      pointerMove(view.stage);
      pressKey(view, 'Tab');
      view.window.dispatch('blur');
      assert.equal(view.timers.size, 0, `${label}: late events start no timer`);
      view.language('ja');
      pointerPress(view.one('.tour-play'));
      assertIdleHides(view, `${label}: next video`);
    }
  }
});

test('idle tour controls also hide in container fullscreen', async () => {
  const view = playingTour({ container: true });
  const [video] = view.videos;
  const button = view.one('.tour-fullscreen');
  view.tracks().en.cue('Hello');
  pointerPress(button);
  await settle();
  assert.equal(view.document.fullscreenElement, view.stage);
  assertIdleHides(view, 'fullscreen');
  assert.equal(view.caption(), 'Hello', 'captions stay without the bar');
  pointerMove(video);
  pointerPress(button);
  await settle();
  assert.equal(view.document.fullscreenElement, null);
  assertIdleHides(view, 'inline again');
  pointerMove(video);
  pointerPress(button);
  await settle();
  assertIdleHides(view, 'fullscreen again');
  view.one('source').dispatch('error');
  await settle();
  assert.deepEqual([view.document.fullscreenElement, controlsHidden(view), view.timers.size], [null, false, 0], 'a failure leaves fullscreen');
});

test('idle tour controls leave the native fullscreen caption handoff alone', () => {
  const view = playingTour({ ios: true });
  const [video] = view.videos;
  const { en } = view.tracks();
  const button = view.one('.tour-fullscreen');
  en.cue('Hello');
  const native = () => assert.deepEqual([view.modes(), view.caption()], [enModes('en', 'showing'), null]);
  const overlay = (text) => assert.deepEqual([view.modes(), view.caption()], [enModes('en'), text]);
  assertIdleHides(view, 'inline');
  overlay('Hello');
  pointerPress(video, 'touch');
  pointerPress(button, 'touch');
  native();
  assertIdleHides(view, 'the page behind native fullscreen');
  native();
  en.cue('Next');
  native();
  video.dispatch('webkitendfullscreen');
  overlay('Next');
  assert.equal(video.paused, false);
  pointerPress(video, 'touch');
  assert.equal(video.paused, false, 'the first tap after native fullscreen only reveals');
  overlay('Next');
  assertIdleHides(view, 'inline again');
  // The native controls can pause the video while the page bar is hidden.
  video.dispatch('webkitbeginfullscreen');
  native();
  video.pause();
  video.dispatch('webkitendfullscreen');
  overlay('Next');
  assertHeld(view, 'paused in native fullscreen');
});

test('switching the page language keeps the playing tour and its captions', () => {
  const view = mountTour();
  const [video] = view.videos;
  view.one('.tour-play').click();
  video.currentTime = 42;
  view.choose('ja');
  view.tracks().ja.cue('字幕');
  const loads = video.loads;
  view.setLang('ko');
  assert.equal(view.stage.firstChild, video);
  assert.deepEqual([video.loads, video.paused, video.currentTime, view.one('.tour-cc').value, view.caption()], [loads, false, 42, 'ja', '字幕']);
  assert.equal(view.one('.tour-play').getAttribute('aria-label'), '일시 정지');
  assert.equal(view.one('.tour-cc').children.at(-1).textContent, '끄기');
  assertRenderedUi(view, 'ko player');
  // Before a tour language is chosen, the page language decides.
  const korean = mountTour({ lang: 'ko' });
  assert.equal(korean.videos[0].querySelector('source').src, 'https://media.test/ko.mp4');
});

test('pending and broken tour videos fall back to the release link', () => {
  const pending = mountTour({ pending: ['en', 'ko', 'ja', 'zh-Hans'] });
  assert.equal(pending.videos.length, 0);
  assert.equal(pending.stage.querySelector('a').href, LATEST);
  assert.equal(pending.stage.classList.contains('is-ph'), true);
  assertRenderedUi(pending, 'pending tour');
  for (const fail of [(video) => video.querySelector('source').dispatch('error'),
    (video) => { video.error = { code: 4 }; video.dispatch('error'); }]) {
    const view = mountTour();
    const [video] = view.videos;
    video.dispatch('error');
    assert.ok(video.isConnected, 'an error event without a media error is not fatal');
    fail(video);
    assert.equal(video.isConnected, false);
    assert.equal(view.stage.querySelector('a').href, LATEST);
    assert.match(view.stage.textContent, /could not be loaded/);
    view.language('ja');
    assert.ok(view.videos.at(-1).isConnected, 'other languages still play');
    view.language('en');
    assert.match(view.stage.textContent, /could not be loaded/, 'a failed video is not retried');
  }
  const unknown = mountTour({ edit: (tour) => { for (const l of tour.languages) l.durationSec = null; } });
  assert.equal(unknown.document.querySelectorAll('.dur').length, 0);
  assert.equal(unknown.one('.tour-time').textContent, '0:00 / 0:00');
  assert.equal(unknown.$('tour-meta').textContent, 'English');
});

test('tour controller validation turns missing or invalid media into placeholders', () => {
  const normalize = (media) => JSON.parse(JSON.stringify(tourNormalize()(media)));
  for (const media of [undefined, null, 42, {}, { tour: { languages: 'nope' } }]) {
    assert.deepEqual(normalize(media), { fallbackUrl: LATEST, defaultLang: '', languages: [] });
  }
  const mixed = normalize({ tour: { fallbackUrl: 'http://insecure.test/', defaultLang: 'fr', languages: [
    { key: 'fr', label: 'Français', src: 'https://example.test/fr.mp4' },
    { key: 'en', label: 'English', src: 'http://example.test/en.mp4', poster: '../escape.png' },
    { key: 'ko', label: '한국어', src: 'javascript:alert(1)' },
    { key: 'ja', label: '日本語', src: 'https://example.test/ja.mp4', type: 'text/html', durationSec: -3,
      poster: './tour/ja.jpg', tracks: [
        { src: './tour/ja.vtt', srclang: 'ja', label: '日本語', kind: 'captions', default: true },
        { src: './tour/en.vtt', srclang: 'en', label: 'English', kind: 'bogus', default: true },
        { src: 'http://example.test/x.vtt', srclang: 'en' },
        { src: './tour/zz.vtt', srclang: '!!' },
      ] },
    { key: 'ja', label: 'duplicate', src: 'https://example.test/dup.mp4' },
  ] } });
  assert.equal(mixed.fallbackUrl, LATEST);
  assert.equal(mixed.defaultLang, 'en');
  assert.deepEqual(mixed.languages.map((l) => [l.key, l.src]), [['en', ''], ['ko', ''], ['ja', 'https://example.test/ja.mp4']]);
  const ja = mixed.languages[2];
  assert.equal(mixed.languages[0].poster, '');
  assert.deepEqual([ja.type, ja.durationSec, ja.poster], ['video/mp4', 0, './tour/ja.jpg']);
  assert.deepEqual(ja.tracks, [
    { src: './tour/ja.vtt', srclang: 'ja', label: '日本語', kind: 'captions', isDefault: true },
    { src: './tour/en.vtt', srclang: 'en', label: 'English', kind: 'subtitles', isDefault: false },
  ]);
});
