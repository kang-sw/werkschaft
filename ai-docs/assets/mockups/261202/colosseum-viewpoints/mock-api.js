// Mock companion-scene API. Mirrors the envelope the dashboard daemon uses:
//   { ok: true, data } | { ok: false, error: { code, message, rev? } }
// State lives in memory only: the whiteboard iframe is an opaque-origin
// sandbox (no same-origin storage), and the live port swaps this module for
// fetch() calls against the real prefs endpoint without touching the views.

const LATENCY = [40, 110];
const wait = () => new Promise((r) => setTimeout(r, LATENCY[0] + Math.random() * (LATENCY[1] - LATENCY[0])));
const clone = (v) => JSON.parse(JSON.stringify(v));

const CATALOG = {
  tods: [
    { id: 'day', label: 'Day', detail: 'Daylight · 13:20' },
    { id: 'golden', label: 'Golden', detail: 'Golden hour · 19:06' },
    { id: 'blue', label: 'Blue', detail: 'Blue hour · 20:41' },
  ],
  viewports: [
    { id: 'docked', label: 'Docked 240×256', w: 240, h: 256 },
    { id: 'docked2', label: 'Docked 2×', w: 480, h: 512 },
    { id: 'wide', label: 'Wide · cinema' },
  ],
  overlays: [
    { id: 'solid', label: 'Solid' },
    { id: 'translucent', label: 'Translucent' },
    { id: 'off', label: 'Off' },
  ],
  directions: [
    { id: 'ascend', label: 'Ascend' },
    { id: 'descend', label: 'Descend' },
  ],
  // live docked rail ratios the occlusion silhouette is drawn from
  dock: { typingHeadroom: 0.125, keyboardSlotRatio: 0.98 },
};

const ALLOWED = {
  vp: ['A', 'B', 'C', 'D', 'E'],
  tod: CATALOG.tods.map((t) => t.id),
  viewport: CATALOG.viewports.map((v) => v.id),
  overlay: CATALOG.overlays.map((o) => o.id),
  direction: CATALOG.directions.map((d) => d.id),
  guides: [true, false],
};

const store = { rev: 1, prefs: {} };

export async function getCatalog() {
  await wait();
  return { ok: true, data: clone(CATALOG) };
}

export async function getPrefs() {
  await wait();
  return { ok: true, data: { rev: store.rev, prefs: clone(store.prefs) } };
}

export async function putPrefs(patch, { rev } = {}) {
  await wait();
  if (rev !== undefined && rev !== store.rev) {
    return { ok: false, error: { code: 'conflict', message: 'Preferences changed since they were read', rev: store.rev } };
  }
  for (const [k, v] of Object.entries(patch || {})) {
    if (!(k in ALLOWED)) return { ok: false, error: { code: 'invalid', message: `Unknown preference "${k}"` } };
    if (!ALLOWED[k].includes(v)) return { ok: false, error: { code: 'invalid', message: `Invalid value for "${k}"` } };
  }
  Object.assign(store.prefs, patch);
  store.rev += 1;
  return { ok: true, data: { rev: store.rev, prefs: clone(store.prefs) } };
}
