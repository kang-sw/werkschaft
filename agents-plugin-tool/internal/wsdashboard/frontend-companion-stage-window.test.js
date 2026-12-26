const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");

const flush = () => new Promise(resolve => setImmediate(resolve));
function deferred() {
  let resolve, reject;
  const promise = new Promise((a, b) => { resolve = a; reject = b; });
  return { promise, resolve, reject };
}

function overlaySignal(initial = false) {
  const listeners = new Set();
  const signal = {
    value: !!initial,
    current: () => signal.value,
    subscribe(listener) { listeners.add(listener); listener(signal.value); return () => listeners.delete(listener); },
    set(next) { next = !!next; if (next === signal.value) return; signal.value = next; for (const fn of [...listeners]) fn(next); },
    get count() { return listeners.size; }
  };
  return signal;
}

function fixture({ urls = { engine: "engine", colosseum: "colosseum", moraine: "moraine" }, mount, importer, weatherFeed, shaderFeed, overlay, overlaySignal: signal } = {}) {
  let windowMode = "bottom";
  let preset = "off", tod = "auto", quality = "balanced", view = "", paints = 0, contexts = 0, runtimes = 0;
  const imports = [], mounts = [], lighting = [];
  const doc = { createElement: tag => element(tag) };
  function element(tag) {
    return {
      tag, ownerDocument: doc, children: [], dataset: {}, clientWidth: 240, clientHeight: 280,
      style: { getPropertyValue: () => "280px" }, setAttribute() {},
      append(child) { child.remove(); this.children.push(child); child.parent = this; },
      after(next) { next.remove(); const siblings = this.parent.children; siblings.splice(siblings.indexOf(this) + 1, 0, next); next.parent = this.parent; },
      get nextSibling() { return this.parent ? this.parent.children[this.parent.children.indexOf(this) + 1] ?? null : null; },
      remove() {
        if (this.parent) this.parent.children.splice(this.parent.children.indexOf(this), 1);
        this.parent = null;
      },
      replaceWith(next) {
        const parent = this.parent, index = parent.children.indexOf(this);
        this.parent = null; next.parent = parent; parent.children[index] = next;
      },
      getContext(type) {
        contexts++;
        assert.equal(type, "2d");
        return { createLinearGradient: () => ({ addColorStop() {} }), fillRect() { paints++; } };
      }
    };
  }
  const rail = element("rail"), list = element("list");
  rail.dataset.companionDock = "rail-slot";
  rail.querySelector = () => list;
  const THREE = {};
  const makeHandle = () => ({
    binds: [], presets: [], options: [], weather: [], packs: [], packListeners: new Set(), overlayYields: [], disposed: 0,
    setOverlayYield(value) { this.overlayYields.push(!!value); },
    async setShaderPack(source) { this.packs.push(source); return { ok: true }; },
    onShaderPackEvent(listener) { this.packListeners.add(listener); return () => this.packListeners.delete(listener); },
    applyWeatherState(payload) { this.weather.push(payload); },
    bind(list) { this.binds.push(list); },
    setPreset(id) { this.presets.push(id); },
    setOptions(o) { this.options.push({ ...o }); },
    dispose() { this.disposed++; },
    debugState() { return { ready: true, frames: 17 }; }
  });
  async function defaultMount(args, options) {
    const handle = makeHandle();
    mounts.push({ args, options, handle });
    if (args.loadScene) await args.loadScene(options.scene);
    return mount ? mount(args, options, handle) : handle;
  }
  const C = {
    stageWindowImport: async url => {
      imports.push(url);
      if (importer) return importer(url, defaultMount);
      return url === "legacy" || url === "engine" ? { mount: defaultMount } : {};
    },
    vrmExprInternals: { loadVrmRuntime: async () => { runtimes++; return { THREE }; } }
  };
  vm.runInNewContext(fs.readFileSync(__dirname + "/assets/dashboard-companion-stage-window.js", "utf8"), {
    window: { WsCompanion: C, wsCompanionStageWindow: "legacy", wsCompanionSceneModules: urls, WsWeatherFeed: weatherFeed, WsShaderPackFeed: shaderFeed, WsShaderPackOverlay: overlay, wsOverlayYield: signal },
    MutationObserver: class { observe() {} disconnect() {} }
  });
  const stage = C.stageWindow(rail, () => preset, () => false, () => {}, {
    windowMode: () => windowMode, tod: () => tod, quality: () => quality, view: () => view, setLighting: snap => lighting.push(snap)
  });
  return {
    stage, rail, list, imports, mounts, lighting, THREE, doc,
    mode(next) { windowMode = next; stage.sync(); },
    select(next) { preset = next; stage.sync(); },
    options(t, q, v = view) { tod = t; quality = q; view = v; stage.sync(); },
    get canvas() { return list.children[0]?.children[0]; },
    get paints() { return paints; }, get contexts() { return contexts; }, get runtimes() { return runtimes; }
  };
}

test("off and invalid selectors allocate no bay, context, runtime or imports", async () => {
  const f = fixture();
  f.select("off"); f.select("unknown");
  await flush();
  assert.equal(f.list.children.length, 0);
  assert.deepEqual(f.imports, []);
  assert.equal(f.runtimes, 0);
  assert.equal(f.contexts, 0);
  assert.equal(f.stage.debugState().backend, "off");
  f.stage.dispose();
  assert.equal(f.lighting.at(-1), null);
});

test("legacy imports only its module, and legacy/3D switches replace the context canvas", async () => {
  const f = fixture();
  f.select("ocean"); await flush();
  const first = f.canvas, legacy = f.mounts[0].handle;
  assert.deepEqual(f.imports, ["legacy"]);
  assert.equal(f.stage.debugState().backend, "legacy");
  f.select("forest");
  assert.deepEqual(legacy.presets, ["forest"]);
  f.select("colosseum"); await flush();
  assert.equal(legacy.disposed, 1);
  assert.notEqual(f.canvas, first);
  assert.equal(first.parent, null);
  assert.deepEqual(f.imports, ["legacy", "engine", "colosseum"]);
  const second = f.canvas, world = f.mounts[1];
  assert.equal(world.args.THREE, f.THREE);
  assert.equal(world.args.onLighting({ value: 1 }), undefined);
  assert.deepEqual(f.lighting.at(-1), { value: 1 });
  assert.equal(f.stage.debugState().frames, 17);
  f.options("golden", "high");
  assert.deepEqual(world.handle.options.at(-1), { tod: "golden", quality: "high", view: "", mode: "bottom" });
  f.select("moraine");
  assert.equal(f.canvas, second);
  assert.equal(world.handle.disposed, 0);
  assert.deepEqual(world.handle.presets, ["moraine"]);
  f.select("meadow"); await flush();
  assert.equal(world.handle.disposed, 1);
  assert.notEqual(f.canvas, second);
  assert.equal(f.stage.debugState().canvasSwaps, 2);
  const third = f.canvas;
  f.select("off");
  assert.equal(f.mounts[2].handle.disposed, 1);
  assert.equal(f.list.children.length, 0);
  assert.equal(f.lighting.at(-1), null);
  f.select("ocean"); await flush();
  assert.notEqual(f.canvas, third);
  f.stage.dispose();
});

for (const scene of ["colosseum", "moraine"]) test(scene + " imports engine + selected scene only", async () => {
  const f = fixture();
  f.select(scene); await flush();
  assert.deepEqual(f.imports, ["engine", scene]);
  assert.equal(f.runtimes, 1);
  assert.equal(f.stage.debugState().scene, scene);
  assert.equal(f.stage.debugState().backend, "3d");
  f.stage.dispose();
});

test("stale async mount is disposed and cannot bind or clear newer lighting", async () => {
  const gate = deferred();
  const f = fixture({ mount: (args, opts, handle) => opts.scene === "colosseum" ? gate.promise : handle });
  f.select("colosseum"); await flush();
  const old = f.mounts[0];
  assert.equal(f.stage.debugState().pending, true);
  f.select("ocean"); await flush();
  const current = f.mounts[1].handle;
  const count = f.lighting.length;
  gate.resolve(old.handle); await flush();
  old.args.onLighting(null);
  old.args.fallback(true);
  assert.equal(old.handle.disposed, 1);
  assert.equal(old.handle.binds.length, 0);
  assert.equal(current.disposed, 0);
  assert.equal(f.lighting.length, count);
  assert.equal(f.paints, 0);
  f.stage.dispose();
});

test("pending mount receives the latest preset/options before binding", async () => {
  const gate = deferred();
  const f = fixture({ mount: () => gate.promise });
  f.select("colosseum"); await flush();
  f.select("moraine"); f.options("blue", "low");
  gate.resolve(f.mounts[0].handle); await flush();
  const handle = f.mounts[0].handle;
  assert.deepEqual(handle.presets, ["moraine"]);
  assert.deepEqual(handle.options.at(-1), { tod: "blue", quality: "low", view: "", mode: "bottom" });
  assert.equal(handle.binds.length, 1);
  f.stage.dispose();
});

for (const urls of [{}, { engine: "engine" }, { colosseum: "colosseum" }]) test("missing URLs paint a Canvas2D fallback without imports", () => {
  const f = fixture({ urls });
  f.select("colosseum");
  assert.deepEqual(f.imports, []);
  assert.equal(f.runtimes, 0);
  assert.equal(f.paints, 1);
  assert.equal(f.contexts, 1);
  f.select("moraine");
  assert.equal(f.paints, 2);
  f.select("off");
  assert.equal(f.lighting.at(-1), null);
  f.stage.dispose();
});

for (const failure of ["import", "mount"]) test(failure + " failure paints fallback on a fresh canvas", async () => {
  const f = fixture(failure === "mount" ? { mount: () => { throw Error("mount"); } } : {
    importer: async () => { throw Error("import"); }
  });
  f.select("colosseum");
  const canvas = f.canvas;
  await flush();
  assert.equal(f.paints, 1);
  assert.notEqual(f.canvas, canvas);
  assert.equal(f.stage.debugState().pending, false);
  assert.equal(f.lighting.at(-1), null);
  f.stage.dispose();
});

test("a superseded engine import never mounts", async () => {
  const gate = deferred();
  let mounts = 0;
  const f = fixture({ importer: async (url, mount) => {
    if (url === "engine") return gate.promise;
    return {};
  } });
  f.select("colosseum");
  f.select("off");
  gate.resolve({ mount() { mounts++; } });
  await flush();
  assert.equal(mounts, 0);
  assert.deepEqual(f.imports, ["engine"]);
  assert.equal(f.stage.debugState().pending, false);
  f.stage.dispose();
});

test("the scene selected before engine import resolves is the only scene loaded", async () => {
  const gate = deferred();
  const f = fixture({ importer: async (url, mount) => url === "engine" ? gate.promise.then(() => ({ mount })) : {} });
  f.select("colosseum");
  f.select("moraine");
  gate.resolve(); await flush();
  assert.deepEqual(f.imports, ["engine", "moraine"]);
  assert.equal(f.mounts[0].options.scene, "moraine");
  const handle = f.mounts[0].handle;
  assert.equal(handle.options.length, 0, "initial mount already has current options");
  f.options("auto", "balanced");
  assert.equal(handle.options.length, 0, "unchanged options do not update the engine");
  f.stage.dispose();
});

test("switching a live 3D scene to a missing scene URL disposes it and paints fallback", async () => {
  const f = fixture({ urls: { engine: "engine", colosseum: "colosseum" } });
  f.select("colosseum"); await flush();
  const canvas = f.canvas, old = f.mounts[0];
  f.select("moraine");
  assert.equal(old.handle.disposed, 1);
  assert.notEqual(f.canvas, canvas);
  assert.equal(f.paints, 1);
  assert.deepEqual(f.imports, ["engine", "colosseum"]);
  assert.equal(f.lighting.at(-1), null);
  f.stage.dispose();
});

test("a synchronous import error clears pending and leaves a painted fallback", async () => {
  const f = fixture();
  f.stage.dispose();
  // Use a raw classic-script seam to exercise a synchronous throw, before the
  // async fixture importer has created a promise.
  const C = {
    stageWindowImport() { throw Error("sync import"); },
    vrmExprInternals: { loadVrmRuntime: async () => ({ THREE: {} }) }
  };
  vm.runInNewContext(fs.readFileSync(__dirname + "/assets/dashboard-companion-stage-window.js", "utf8"), {
    window: { WsCompanion: C, wsCompanionSceneModules: { engine: "engine", colosseum: "colosseum" } },
    MutationObserver: class { observe() {} disconnect() {} }
  });
  const stage = C.stageWindow(f.rail, () => "colosseum", () => false, () => {});
  stage.sync();
  assert.equal(stage.debugState().pending, false);
  assert.equal(f.paints, 1);
  stage.dispose();
});

test("view is mounted, changed alone, and unchanged values are ignored", async () => {
  const f = fixture();
  f.options("auto", "balanced", "grand-rim");
  f.select("colosseum"); await flush();
  assert.equal(f.mounts[0].options.view, "grand-rim");
  f.options("auto", "balanced", "sunbeam");
  assert.deepEqual(f.mounts[0].handle.options, [{ tod: "auto", quality: "balanced", view: "sunbeam", mode: "bottom" }]);
  f.options("auto", "balanced", "sunbeam");
  assert.equal(f.mounts[0].handle.options.length, 1);
  f.stage.dispose();
});
test("view changed during mount is forwarded before binding", async () => {
  const gate = deferred(), f = fixture({ mount: () => gate.promise });
  f.select("colosseum"); await flush();
  f.options("auto", "balanced", "facade");
  gate.resolve(f.mounts[0].handle); await flush();
  assert.deepEqual(f.mounts[0].handle.options, [{ tod: "auto", quality: "balanced", view: "facade", mode: "bottom" }]);
  f.stage.dispose();
});

test("rail window mode follows active bay guards and normalizes unknown modes", () => {
  const f = fixture();
  f.mode("menu-full");
  assert.equal(f.rail.dataset.companionWindowMode, undefined);
  f.select("ocean");
  for (const mode of ["bottom", "scene-front", "menu-slot", "menu-full"]) {
    f.mode(mode);
    assert.equal(f.rail.dataset.companionWindowMode, mode);
  }
  f.mode("future-mode");
  assert.equal(f.rail.dataset.companionWindowMode, "bottom");
  f.select("off");
  assert.equal(f.rail.dataset.companionWindowMode, undefined);
  f.select("ocean");
  f.rail.dataset.companionDock = "free"; f.stage.sync();
  assert.equal(f.rail.dataset.companionWindowMode, undefined);
  f.rail.dataset.companionDock = "rail-slot"; f.stage.sync();
  f.rail.style.getPropertyValue = () => "0px"; f.stage.sync();
  assert.equal(f.rail.dataset.companionWindowMode, undefined);
  f.stage.dispose();
});


function mockWeatherFeed() {
  const listeners = new Set();
  return {
    subscribe(fn) { listeners.add(fn); return () => listeners.delete(fn); },
    emit(snap) { for (const listener of listeners) listener(snap); },
    count: () => listeners.size
  };
}

test("Left subscribes on terrestrial scenes and weather packs, releasing on excluded scenes, off and dock-off", async () => {
  const feed = mockWeatherFeed(), packs = mockShaderFeed();
  packs.publish([packEntry("midwater")]);
  const f = fixture({ weatherFeed: feed, shaderFeed: packs });
  for (const preset of ["cloud", "ocean", "meadow", "city", "forest"]) {
    f.select(preset);
    await flush();
    assert.equal(feed.count(), 1, preset);
    const handle = f.mounts.at(-1).handle;
    const payload = { weather: "snow", season: "winter" };
    feed.emit({ adapted: payload });
    assert.equal(handle.weather.at(-1), payload);
  }
  f.select("midwater"); await flush();
  assert.equal(feed.count(), 1, "midwater pack declares ws-sky");
  for (const preset of ["earth", "colosseum", "moraine", "off"]) {
    f.select("ocean"); await flush();
    assert.equal(feed.count(), 1);
    f.select(preset);
    assert.equal(feed.count(), 0, preset + " releases synchronously");
    await flush();
    assert.equal(feed.count(), 0);
  }
  f.select("forest"); await flush();
  f.rail.dataset.companionDock = "off";
  f.stage.sync();
  assert.equal(feed.count(), 0, "dock-off clears the mounted stage");
  f.rail.dataset.companionDock = "rail-slot";
  f.select("meadow"); await flush();
  assert.equal(feed.count(), 1);
  f.stage.dispose();
  assert.equal(feed.count(), 0);
});

test("pending mounts never subscribe; stale mounts and import fallback retain no feed subscription", async () => {
  const feed = mockWeatherFeed(), gate = deferred();
  const f = fixture({ weatherFeed: feed, mount: () => gate.promise });
  f.select("ocean");
  await flush();
  assert.equal(feed.count(), 0);
  f.select("off");
  gate.resolve({ dispose() {} });
  await flush();
  assert.equal(feed.count(), 0);
  f.stage.dispose();
});

test("disabled, missing and error weather snapshots restore the zero-network calendar fallback", async () => {
  const feed = mockWeatherFeed(), f = fixture({ weatherFeed: feed });
  f.select("meadow"); await flush();
  const handle = f.mounts[0].handle;
  assert.equal(handle.weather.at(-1), null, "fallback before the first snapshot");
  for (const snap of [null, { raw: { enabled: false }, adapted: null }, { raw: null, adapted: null }, { raw: null, adapted: null, error: true }]) {
    feed.emit({ adapted: { weather: "rain" } });
    feed.emit(snap);
    assert.equal(handle.weather.at(-1), null);
  }
  f.stage.dispose();
  const missing = fixture();
  missing.select("ocean"); await flush();
  assert.equal(missing.mounts[0].handle.weather.at(-1), null);
  missing.stage.dispose();
});

test("Left and a Right Gallery weather bridge share one GET /api/weather/state flight", async () => {
  let requests = 0;
  const rightWeather = [];
  const doc = {
    documentElement: { hasAttribute: k => k === "data-sysopen" },
    addEventListener() {},
    createElement() { throw new Error("no hint expected"); }
  };
  const W = {
    document: doc,
    addEventListener() {}, removeEventListener() {},
    fetch: async url => {
      assert.match(url, /^\/api\/weather\/state(?:\?tz=)?/);
      requests++;
      return { ok: true, json: async () => ({ enabled: true, weather: "rain", season: "summer" }) };
    }
  };
  W.top = W;
  const context = vm.createContext({ window: W, document: doc });
  for (const file of ["dashboard-frontend-capture.js", "dashboard-weather-feed.js", "gal-launch-weather.js"]) {
    vm.runInContext(fs.readFileSync(__dirname + "/assets/" + file, "utf8"), context);
  }
  const right = W.WsGalLaunchWeather.attach({ host: { classList: { contains: () => true } }, bar: {}, t: key => key });
  const left = fixture({ weatherFeed: W.WsWeatherFeed });
  left.select("ocean");
  right.sync(true, { applyWeatherState: p => rightWeather.push(p) });
  await flush();
  assert.equal(requests, 1);
  assert.equal(W.WsWeatherFeed.subscriberCount(), 2);
  assert.equal(rightWeather.at(-1).weather, "rain");
  assert.equal(left.mounts[0].handle.weather.at(-1).weather, "rain");
  left.stage.dispose();
  assert.equal(W.WsWeatherFeed.subscriberCount(), 1);
  right.dispose();
  assert.equal(W.WsWeatherFeed.subscriberCount(), 0);
});

test("Left unsubscribes from WsWeatherFeed when bay scrolls offscreen or narrow rail collapses, making zero fetches on config invalidation", async () => {
  let requests = 0;
  const events = new Map();
  const doc = { documentElement: { hasAttribute: k => k === "data-sysopen" }, addEventListener() {} };
  const W = {
    document: doc,
    addEventListener: (k, fn) => events.set(k, fn),
    removeEventListener: k => events.delete(k),
    fetch: async () => {
      requests++;
      return { ok: true, json: async () => ({ enabled: true, weather: "rain", season: "autumn" }) };
    }
  };
  W.top = W;
  const context = vm.createContext({ window: W, document: doc, Intl });
  vm.runInContext(fs.readFileSync(__dirname + "/assets/dashboard-frontend-capture.js", "utf8"), context);
  vm.runInContext(fs.readFileSync(__dirname + "/assets/dashboard-weather-feed.js", "utf8"), context);

  let notifyVisibility = null;
  let visibleNow = false;
  const applied = [];
  const f = fixture({
    weatherFeed: W.WsWeatherFeed,
    mount: options => {
      notifyVisibility = options.onVisibility;
      return {
        bind() { notifyVisibility?.(visibleNow); },
        setPreset() {},
        setOptions() {},
        isVisible: () => visibleNow,
        applyWeatherState: payload => applied.push(payload),
        dispose() { visibleNow = false; notifyVisibility?.(false); }
      };
    }
  });

  // Mounted while rail is collapsed / bay is offscreen: zero subscriptions and zero fetches.
  f.select("ocean");
  await flush();
  assert.equal(W.WsWeatherFeed.subscriberCount(), 0);
  assert.equal(requests, 0);
  await W.WsWeatherFeed.refresh();
  assert.equal(requests, 0);

  // Bay scrolls into view / rail opens -> subscribes and fetches once.
  visibleNow = true;
  notifyVisibility(true);
  await flush();
  assert.equal(W.WsWeatherFeed.subscriberCount(), 1);
  assert.equal(requests, 1);
  assert.equal(applied.at(-1).weather, "rain");

  // Bay scrolls offscreen or rail collapses -> unsubscribes immediately; config invalidation triggers zero fetches.
  visibleNow = false;
  notifyVisibility(false);
  assert.equal(W.WsWeatherFeed.subscriberCount(), 0);
  await W.WsWeatherFeed.refresh();
  assert.equal(requests, 1);

  // Re-entering view re-subscribes cleanly.
  visibleNow = true;
  notifyVisibility(true);
  await flush();
  assert.equal(W.WsWeatherFeed.subscriberCount(), 1);
  assert.equal(requests, 2);

  f.stage.dispose();
  assert.equal(W.WsWeatherFeed.subscriberCount(), 0);
});

test("WsWeatherFeed makes zero /api/weather/state fetches for a non-local viewer without data-sysopen", async () => {
  let requests = 0;
  const events = new Map();
  const doc = { documentElement: { hasAttribute: () => false }, addEventListener() {} };
  const W = {
    document: doc,
    addEventListener: (k, fn) => events.set(k, fn),
    removeEventListener: k => events.delete(k),
    fetch: async () => {
      requests++;
      return { ok: true, json: async () => ({ enabled: true, weather: "rain" }) };
    }
  };
  W.top = W;
  const context = vm.createContext({ window: W, document: doc, Intl });
  vm.runInContext(fs.readFileSync(__dirname + "/assets/dashboard-frontend-capture.js", "utf8"), context);
  vm.runInContext(fs.readFileSync(__dirname + "/assets/dashboard-weather-feed.js", "utf8"), context);
  const f = fixture({ weatherFeed: W.WsWeatherFeed });
  f.select("ocean");
  await flush();
  await W.WsWeatherFeed.refresh();
  assert.equal(requests, 0, "non-local page must not fetch /api/weather/state");
  assert.equal(events.has("storage"), false, "non-local page registers no weather storage listener");
  f.stage.dispose();
});

function packEntry(id, rev = "r1", layer = "official") {
  return { id, rev, layer, slots: ["companionStage"], files: ["shader-pack.json"] };
}
function mockShaderFeed() {
  let entries, subscriptions = 0, resolves = 0, acquired = 0;
  const listeners = new Set(), loads = [];
  const feed = {
    resolve(slot, scene) { resolves++; return entries?.find(entry => entry.id === scene && entry.slots.includes(slot)) ?? (entries ? null : undefined); },
    subscribe(listener) { subscriptions++; listeners.add(listener); return () => listeners.delete(listener); },
    acquire() { acquired++; return () => acquired--; },
    async load(entry) {
      loads.push({ ...entry });
      return { ...entry, manifest: { passes: [{ type: "ws-sky" }] }, text: {}, images: {} };
    },
    publish(next) { entries = next; for (const fn of listeners) fn({ type: "catalog" }); },
    emit(event) { for (const fn of listeners) fn(event); },
    revision(rev) { entries[0].rev = rev; for (const fn of listeners) fn({ type: "revision", event: entries[0] }); },
    get count() { return listeners.size; }, get subscriptions() { return subscriptions; },
    get resolves() { return resolves; }, get acquired() { return acquired; }, loads
  };
  return feed;
}

test("pre-catalog midwater paints tints without importing; first catalog mounts a pack host", async () => {
  const feed = mockShaderFeed(), f = fixture({ shaderFeed: feed });
  f.select("midwater"); await flush();
  assert.equal(f.paints, 1);
  assert.deepEqual(f.imports, []);
  assert.equal(f.mounts.length, 0);
  assert.equal(feed.acquired, 0);
  assert.equal(feed.count, 1);
  feed.publish([packEntry("midwater")]);
  assert.equal(feed.acquired, 1, "held during mount");
  await flush();
  assert.deepEqual(f.imports, ["legacy"]);
  assert.equal(f.mounts[0].options, null);
  assert.equal(f.mounts[0].handle.packs[0].id, "midwater");
  assert.equal(f.stage.debugState().pack.rev, "r1");
  assert.equal(feed.acquired, 1);
  f.stage.dispose();
  assert.equal(feed.acquired, 0);
  assert.equal(feed.count, 0);
});

test("catalog shadowing remounts a legacy scene into a pack and back; layers are identities", async () => {
  const feed = mockShaderFeed(), f = fixture({ shaderFeed: feed });
  f.select("ocean"); await flush();
  const legacy = f.mounts[0].handle;
  feed.publish([packEntry("ocean")]); await flush();
  assert.equal(legacy.disposed, 1);
  assert.equal(f.mounts[1].options, null);
  assert.equal(feed.acquired, 1);
  feed.publish([packEntry("ocean", "r1", "dev")]); await flush();
  assert.equal(f.mounts[1].handle.disposed, 1);
  assert.equal(f.stage.debugState().pack.layer, "dev");
  feed.publish([]); await flush();
  assert.equal(f.mounts[2].handle.disposed, 1);
  assert.equal(f.mounts[3].options, "ocean");
  assert.equal(f.stage.debugState().pack, null);
  assert.equal(feed.acquired, 0);
  f.stage.dispose();
});

test("a colosseum pack uses the legacy module and clears 3D lighting", async () => {
  const feed = mockShaderFeed(), f = fixture({ shaderFeed: feed });
  feed.publish([packEntry("colosseum")]);
  f.select("colosseum"); await flush();
  assert.deepEqual(f.imports, ["legacy"]);
  assert.equal(f.runtimes, 0);
  assert.equal(f.mounts[0].options, null);
  assert.equal(f.lighting.at(-1), null);
  f.stage.dispose();
});

test("catalog and revision changes reload in place and ignore stale revision loads", async () => {
  const feed = mockShaderFeed(), f = fixture({ shaderFeed: feed });
  feed.publish([packEntry("midwater")]);
  f.select("midwater"); await flush();
  const canvas = f.canvas, handle = f.mounts[0].handle;
  const gate = deferred(), load = feed.load;
  feed.load = entry => entry.rev === "r2" ? gate.promise : load(entry);
  feed.revision("r2");
  feed.publish([packEntry("midwater", "r3")]); await flush();
  gate.resolve({ id: "midwater", rev: "r2" }); await flush();
  assert.deepEqual(handle.packs.map(source => source.rev), ["r1", "r3"]);
  assert.equal(f.mounts.length, 1);
  assert.equal(f.canvas, canvas);
  assert.equal(f.stage.debugState().pack.rev, "r3");
  assert.equal(feed.acquired, 1);
  f.stage.dispose();
  assert.equal(handle.packListeners.size, 0);
});

test("off, dock-off and empty slots never resolve or subscribe to the pack feed", async () => {
  const feed = mockShaderFeed(), f = fixture({ shaderFeed: feed });
  f.select("off");
  f.rail.dataset.companionDock = "off"; f.select("midwater");
  f.rail.dataset.companionDock = "rail-slot";
  f.rail.style.getPropertyValue = () => "0px"; f.stage.sync();
  assert.equal(feed.resolves, 0);
  assert.equal(feed.subscriptions, 0);
  f.rail.style.getPropertyValue = () => "280px"; f.stage.sync();
  assert.equal(feed.count, 1);
  f.select("off");
  assert.equal(feed.count, 0);
  assert.equal(feed.acquired, 0);
  f.stage.dispose();
});

test("pack load starts alongside import and stale generations never apply it or paint fallback", async () => {
  const feed = mockShaderFeed(), sourceGate = deferred(), importGate = deferred();
  feed.publish([packEntry("midwater")]);
  let loadStarted = false;
  feed.load = () => { loadStarted = true; return sourceGate.promise; };
  const f = fixture({ shaderFeed: feed, importer: (url, mount) => {
    assert.equal(loadStarted, true, "pack fetch starts before waiting on the module import");
    return importGate.promise.then(() => ({ mount }));
  } });
  f.select("midwater");
  assert.equal(feed.acquired, 1);
  f.select("off");
  assert.equal(feed.acquired, 0);
  sourceGate.reject(Error("stale")); importGate.resolve(); await flush();
  assert.equal(f.mounts.length, 0);
  assert.equal(f.paints, 0);
  f.stage.dispose();
});

for (const failure of ["load", "first outcome"]) test("pack " + failure + " paints fallback without resetting the stage", async () => {
  const feed = mockShaderFeed(); feed.publish([packEntry("midwater")]);
  if (failure === "load") feed.load = async () => { throw Error("load"); };
  const f = fixture({ shaderFeed: feed, mount: (args, opts, handle) => {
    if (failure !== "load") handle.setShaderPack = async () => ({ ok: false });
    return handle;
  } });
  f.select("midwater"); const canvas = f.canvas; await flush();
  assert.equal(f.paints, 1);
  assert.equal(f.canvas, canvas);
  assert.equal(f.mounts[0].handle.disposed, 0);
  assert.equal(f.stage.debugState().pending, false);
  f.stage.dispose();
});

test("a pre-catalog retired scene disposes a live legacy renderer instead of setting an invalid preset", async () => {
  const feed = mockShaderFeed(), f = fixture({ shaderFeed: feed });
  f.select("ocean"); await flush();
  const handle = f.mounts[0].handle;
  f.select("midwater"); await flush();
  assert.equal(handle.disposed, 1);
  assert.deepEqual(handle.presets, []);
  assert.equal(f.mounts.length, 1);
  assert.equal(f.paints, 1);
  f.stage.dispose();
});

test("pack weather follows committed manifests and remains released while invisible", async () => {
  const feed = mockShaderFeed(), weather = mockWeatherFeed();
  feed.publish([packEntry("ocean")]);
  const load = feed.load;
  feed.load = async entry => {
    const source = await load(entry);
    source.manifest.passes = entry.rev === "r1" ? [] : [{ type: "ws-precip" }];
    return source;
  };
  const f = fixture({ shaderFeed: feed, weatherFeed: weather });
  f.select("ocean"); await flush();
  assert.equal(weather.count(), 0, "a shadowing pack does not inherit the legacy weather profile");
  feed.revision("r2"); await flush();
  assert.equal(weather.count(), 1);
  f.mounts[0].args.onVisibility(false);
  assert.equal(weather.count(), 0, "invisible packs release synchronously");
  f.mounts[0].args.onVisibility(true);
  assert.equal(weather.count(), 1);
  feed.publish([]); await flush();
  assert.equal(weather.count(), 1, "legacy ocean restores its terrestrial profile");
  f.stage.dispose();
  assert.equal(weather.count(), 0);
});

test("stale pack loads after mount cannot apply or paint over the next scene", async () => {
  const feed = mockShaderFeed(), gate = deferred();
  feed.publish([packEntry("midwater")]);
  feed.load = () => gate.promise;
  const f = fixture({ shaderFeed: feed });
  f.select("midwater"); await flush();
  const old = f.mounts[0].handle;
  f.select("earth"); await flush();
  gate.resolve({ id: "midwater", rev: "r1" }); await flush();
  assert.equal(old.disposed, 1);
  assert.deepEqual(old.packs, []);
  assert.equal(f.paints, 0);
  assert.equal(feed.acquired, 0);
  assert.equal(f.stage.debugState().pack, null);
  f.stage.dispose();
});

test("a failed reload keeps the committed pack weather and canvas", async () => {
  const feed = mockShaderFeed(), weather = mockWeatherFeed();
  feed.publish([packEntry("midwater")]);
  const f = fixture({ shaderFeed: feed, weatherFeed: weather });
  f.select("midwater"); await flush();
  const canvas = f.canvas, handle = f.mounts[0].handle;
  handle.setShaderPack = async () => ({ ok: false });
  feed.revision("r2"); await flush();
  assert.equal(f.canvas, canvas);
  assert.equal(handle.disposed, 0);
  assert.equal(f.paints, 0);
  assert.equal(weather.count(), 1);
  assert.equal(f.stage.debugState().pack.rev, "r1");
  f.stage.dispose();
});

function overlayStub() {
  const log = { created: [], track: [], source: [], events: [], disposed: 0, element: null };
  return { log, api: { create(options) {
    const element = options.document.createElement("overlay");
    log.created.push(options); log.element = element;
    return { element, track: id => log.track.push(id && `${id.id}:${id.layer}:${id.rev}`), source: s => log.source.push(s.rev),
      event: e => log.events.push(e), dispose() { log.disposed++; element.remove(); } };
  } } };
}

test("the pack status overlay follows the aria-hidden bay as its sibling and receives every pack event", async () => {
  const feed = mockShaderFeed(), { log, api } = overlayStub();
  feed.publish([packEntry("midwater", "r1", "dev")]);
  const f = fixture({ shaderFeed: feed, overlay: api });
  f.select("midwater"); await flush();
  const bay = f.list.children[0], handle = f.mounts[0].handle;
  assert.equal(log.created.length, 1);
  assert.equal(log.created[0].className, "rail-companion-overlay");
  assert.equal(bay.nextSibling, log.element, "bottom mode keeps the overlay right after the bay in #rlist");
  assert.equal(bay.children.includes(log.element), false, "never inside the aria-hidden bay");
  assert.deepEqual(log.track, ["midwater:dev:r1"]);
  assert.deepEqual(log.source, ["r1"]);
  for (const fn of handle.packListeners) fn({ type: "error", id: "midwater", layer: "dev", rev: "r1", issues: [] });
  feed.emit({ type: "error", event: { id: "midwater", file: "out.glsl", message: "bad" } });
  assert.deepEqual(log.events.map(e => e.type), ["error", "error"]);
  assert.equal(log.events[1].event.file, "out.glsl");
  let cleared = 0;
  handle.clearQuarantine = () => { cleared++; };
  log.created[0].reload();
  assert.equal(cleared, 1, "the banner reload clears the mounted stage's quarantine");
  assert.equal(log.created[0].quarantined(), false);
  f.canvas.__wsCompanionStageStats = { shaderPack: { quarantined: true } };
  assert.equal(log.created[0].quarantined(), true);
  feed.revision("r2"); await flush();
  assert.deepEqual(log.track, ["midwater:dev:r1", "midwater:dev:r2"]);
  assert.deepEqual(log.source, ["r1", "r2"]);
  f.select("off"); await flush();
  assert.equal(log.disposed, 1);
  assert.equal(f.list.children.length, 0, "unmount removes the overlay with the bay");
  f.stage.dispose();
});

test("pinned window modes move the overlay with the bay onto the session panel and back", async () => {
  const feed = mockShaderFeed(), { log, api } = overlayStub();
  feed.publish([packEntry("midwater")]);
  const f = fixture({ shaderFeed: feed, overlay: api });
  const panel = f.doc.createElement("panel");
  panel.append(f.list);
  f.list.closest = selector => selector === ".rail-session-panel" ? panel : null;
  f.select("midwater"); await flush();
  const bay = f.list.children[0];
  for (const mode of ["scene-front", "menu-slot", "menu-full"]) {
    f.mode(mode);
    assert.equal(bay.parent, panel, mode);
    assert.equal(bay.nextSibling, log.element, `${mode} keeps the overlay right after the bay`);
  }
  f.mode("bottom");
  assert.equal(bay.parent, f.list);
  assert.equal(bay.nextSibling, log.element);
  assert.equal(panel.children.includes(log.element), false);
  f.stage.dispose();
});

test("a pack load failure reaches the overlay and a pack change re-tracks the identity", async () => {
  const feed = mockShaderFeed(), { log, api } = overlayStub();
  feed.publish([packEntry("midwater", "r1", "dev"), packEntry("ocean", "r1", "dev")]);
  const failure = new Error("transport");
  feed.load = async () => { throw failure; };
  const f = fixture({ shaderFeed: feed, overlay: api });
  f.select("midwater"); await flush();
  assert.equal(log.events.at(-1), failure);
  assert.deepEqual(log.source, [], "a source that never loaded is not recorded");
  f.select("ocean"); await flush();
  assert.deepEqual(log.track, ["midwater:dev:r1", "ocean:dev:r1"]);
  f.stage.dispose();
  assert.equal(log.disposed, 1);
});

test("stage window subscribes to overlay yield before mounting, gates weather and restores on close", async () => {
  const feed = mockWeatherFeed(), signal = overlaySignal(true);
  const f = fixture({ weatherFeed: feed, overlaySignal: signal });
  f.select("ocean"); await flush();
  const handle = f.mounts[0].handle;
  assert.deepEqual(handle.overlayYields, [true], "initial yield reaches the mounted stage before bind");
  assert.equal(f.stage.debugState().overlayYielded, true);
  assert.equal(feed.count(), 0, "initial overlay yield makes no weather subscription");
  signal.set(false);
  assert.deepEqual(handle.overlayYields, [true, false]);
  assert.equal(f.stage.debugState().overlayYielded, false);
  assert.equal(feed.count(), 1, "closing the overlay resumes the weather feed");
  signal.set(true);
  assert.deepEqual(handle.overlayYields, [true, false, true]);
  assert.equal(feed.count(), 0, "opening an overlay unsubscribes from WsWeatherFeed immediately");
  signal.set(false);
  assert.equal(feed.count(), 1);
  const seen = handle.overlayYields.length;
  f.stage.dispose();
  assert.equal(feed.count(), 0);
  assert.equal(signal.count, 0, "dispose releases the shared overlay subscription");
  signal.set(true);
  assert.equal(handle.overlayYields.length, seen, "disposed stage ignores later overlay changes");
});

test("overlay close applies null then a synchronously replayed cached weather snapshot through one subscription", async () => {
  let requests = 0;
  const doc = { documentElement: { hasAttribute: k => k === "data-sysopen" }, addEventListener() {} };
  const W = {
    document: doc,
    addEventListener() {}, removeEventListener() {},
    fetch: async () => {
      requests++;
      return { ok: true, json: async () => ({ enabled: true, weather: "rain", season: "summer" }) };
    }
  };
  W.top = W;
  const context = vm.createContext({ window: W, document: doc, Intl });
  vm.runInContext(fs.readFileSync(__dirname + "/assets/dashboard-frontend-capture.js", "utf8"), context);
  vm.runInContext(fs.readFileSync(__dirname + "/assets/dashboard-weather-feed.js", "utf8"), context);
  const signal = overlaySignal(false);
  let onVisibility = null, yielded = false;
  const f = fixture({
    weatherFeed: W.WsWeatherFeed,
    overlaySignal: signal,
    mount: (args, options, handle) => {
      onVisibility = args.onVisibility;
      const baseSetOverlayYield = handle.setOverlayYield.bind(handle);
      handle.setOverlayYield = value => {
        const next = !!value;
        baseSetOverlayYield(next);
        if (next !== yielded) { yielded = next; onVisibility?.(!next); }
      };
      return handle;
    }
  });
  f.select("ocean"); await flush();
  const handle = f.mounts[0].handle;
  assert.equal(requests, 1);
  assert.equal(W.WsWeatherFeed.subscriberCount(), 1);
  assert.equal(handle.weather.length, 2);
  assert.equal(handle.weather[0], null);
  assert.equal(handle.weather[1].weather, "rain");
  signal.set(true);
  assert.equal(W.WsWeatherFeed.subscriberCount(), 0, "overlay yield releases the weather feed");
  const resumedAt = handle.weather.length;
  signal.set(false);
  assert.equal(W.WsWeatherFeed.subscriberCount(), 1, "one resumed weather subscription");
  assert.equal(requests, 1, "the cached snapshot replays without a new fetch");
  assert.equal(handle.weather.length, resumedAt + 2, "resume applies null then the cached snapshot exactly once");
  assert.equal(handle.weather[resumedAt], null);
  assert.equal(handle.weather[resumedAt + 1].weather, "rain");
  assert.equal(handle.weather[resumedAt + 1].season, "summer");
  f.stage.dispose();
  assert.equal(W.WsWeatherFeed.subscriberCount(), 0);
});

test("WsWeatherFeed makes zero /api/weather/state fetches for a non-local viewer without data-sysopen", async () => {
  let requests = 0;
  const events = new Map();
  const doc = { documentElement: { hasAttribute: () => false }, addEventListener() {} };
  const W = {
    document: doc,
    addEventListener: (k, fn) => events.set(k, fn),
    removeEventListener: k => events.delete(k),
    fetch: async () => {
      requests++;
      return { ok: true, json: async () => ({ enabled: true, weather: "rain" }) };
    }
  };
  W.top = W;
  const context = vm.createContext({ window: W, document: doc, Intl });
  vm.runInContext(fs.readFileSync(__dirname + "/assets/dashboard-frontend-capture.js", "utf8"), context);
  vm.runInContext(fs.readFileSync(__dirname + "/assets/dashboard-weather-feed.js", "utf8"), context);
  const f = fixture({ weatherFeed: W.WsWeatherFeed });
  f.select("ocean");
  await flush();
  await W.WsWeatherFeed.refresh();
  assert.equal(requests, 0, "non-local page must not fetch /api/weather/state");
  assert.equal(events.has("storage"), false, "non-local page registers no weather storage listener");
  f.stage.dispose();
});
