// In-memory stand-in for the dashboard companion-scene API. It mirrors the
// production contract shape so the UI can be ported with minimal churn:
//   every call resolves to { ok: true, data } | { ok: false, error: { code, message, ... } }
//   mutable resources carry a monotonically increasing `rev` (optimistic concurrency)
//   calls have simulated latency so loading states are exercised
// The sandbox iframe has an opaque origin, so nothing touches localStorage or the
// network; state lives only for the lifetime of the page.

const LATENCY_MS = [35, 110];
const MAX_VRM_BYTES = 64 * 1024 * 1024;

const catalog = Object.freeze({
  scenes: [
    { id: 'colosseum', label: 'Colosseum · Glass Elevator', default: true, features: ['elevator'], cameraPresets: ['cabin', 'down', 'exterior'] },
    { id: 'moraine', label: 'Moraine Lake · Outlook', default: false, features: [], cameraPresets: ['outlook', 'shore', 'wide'] },
  ],
  timesOfDay: [
    { id: 'day', label: 'Daylight' },
    { id: 'golden', label: 'Golden Hour' },
    { id: 'blue', label: 'Blue Hour' },
  ],
  layouts: [
    { id: 'wide', label: 'Wide Cinematic' },
    { id: 'docked', label: 'Docked Slot', width: 240, height: 280 },
  ],
  companionModes: ['auto', 'on', 'off'],
  elevator: { levels: [{ id: 'L1', label: 'Arena' }, { id: 'L2', label: 'Second tier' }, { id: 'L3', label: 'Terrace' }] },
});

const DEFAULT_PREFS = Object.freeze({
  scene: 'colosseum',
  tod: 'golden',
  stylize: 0.25,          // 0 = full anime film look, 1 = realism
  layout: 'wide',
  companion: 'auto',      // auto => on in docked layout, off in wide
  autoRide: true,
  elevation: 0,           // 0..1 along the shaft (L1..L3)
  cameraPreset: null,     // null => scene default
  parallax: 0.6,
  hudOpen: true,
});

let state = { rev: 1, prefs: { ...DEFAULT_PREFS } };
let models = [];
let failNext = null;

const sleep = () => new Promise((r) => setTimeout(r, LATENCY_MS[0] + Math.random() * (LATENCY_MS[1] - LATENCY_MS[0])));
const clone = (v) => JSON.parse(JSON.stringify(v));
const ok = (data) => ({ ok: true, data });
const err = (code, message, extra = {}) => ({ ok: false, error: { code, message, ...extra } });

function takeInjectedFailure(op) {
  if (failNext && (failNext.op === '*' || failNext.op === op)) {
    const f = failNext; failNext = null;
    return err(f.code || 'unavailable', f.message || `Injected failure for ${op}`);
  }
  return null;
}

function validatePatch(patch) {
  const p = {};
  const sceneIds = catalog.scenes.map((s) => s.id);
  const todIds = catalog.timesOfDay.map((t) => t.id);
  for (const [k, v] of Object.entries(patch || {})) {
    switch (k) {
      case 'scene': if (!sceneIds.includes(v)) return { error: `unknown scene "${v}"` }; p[k] = v; break;
      case 'tod': if (!todIds.includes(v)) return { error: `unknown time of day "${v}"` }; p[k] = v; break;
      case 'layout': if (!['wide', 'docked'].includes(v)) return { error: `unknown layout "${v}"` }; p[k] = v; break;
      case 'companion': if (!catalog.companionModes.includes(v)) return { error: `unknown companion mode "${v}"` }; p[k] = v; break;
      case 'stylize': case 'elevation': case 'parallax':
        if (typeof v !== 'number' || !Number.isFinite(v)) return { error: `${k} must be a number` };
        p[k] = Math.min(1, Math.max(0, v)); break;
      case 'autoRide': case 'hudOpen': p[k] = !!v; break;
      case 'cameraPreset': p[k] = v == null ? null : String(v); break;
      default: return { error: `unknown field "${k}"` };
    }
  }
  return { patch: p };
}

export async function getCatalog() {
  await sleep();
  return takeInjectedFailure('getCatalog') || ok(clone(catalog));
}

export async function getPrefs() {
  await sleep();
  return takeInjectedFailure('getPrefs') || ok({ rev: state.rev, prefs: clone(state.prefs) });
}

// PATCH semantics with optimistic concurrency: pass the rev you last saw.
// A stale rev answers { ok:false, error:{ code:'conflict', rev, prefs } }.
export async function putPrefs(patch, { rev } = {}) {
  await sleep();
  const injected = takeInjectedFailure('putPrefs');
  if (injected) return injected;
  if (rev !== undefined && rev !== state.rev) return err('conflict', 'Preferences changed elsewhere', { rev: state.rev, prefs: clone(state.prefs) });
  const v = validatePatch(patch);
  if (v.error) return err('invalid', v.error);
  state = { rev: state.rev + 1, prefs: { ...state.prefs, ...v.patch } };
  return ok({ rev: state.rev, prefs: clone(state.prefs) });
}

// Register a locally loaded VRM (metadata only; the bytes never leave the page).
export async function registerCompanionModel({ name, size }) {
  await sleep();
  const injected = takeInjectedFailure('registerCompanionModel');
  if (injected) return injected;
  if (!/\.vrm$/i.test(name || '')) return err('invalid', 'Only .vrm files are supported');
  if (!(size > 0) || size > MAX_VRM_BYTES) return err('too_large', `VRM must be under ${MAX_VRM_BYTES / 1048576} MiB`);
  const model = { id: `vrm-${models.length + 1}`, name, size, loadedAt: new Date().toISOString() };
  models = [model, ...models].slice(0, 5);
  return ok({ model, recent: clone(models) });
}

export async function listCompanionModels() {
  await sleep();
  return takeInjectedFailure('listCompanionModels') || ok({ models: clone(models) });
}

// Test hook: make the next matching call fail ('*' for any).
export function injectFailure(op = '*', code = 'unavailable', message) {
  failNext = { op, code, message };
}

export function resetMock() {
  state = { rev: 1, prefs: { ...DEFAULT_PREFS } };
  models = [];
  failNext = null;
}
