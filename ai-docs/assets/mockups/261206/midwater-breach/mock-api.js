// Mock adapter for the companion-stage environment feed. In production the
// dashboard pushes a WeatherStatePayload into companionStageWindow
// .applyWeatherState(payload) and the window derives the local Date itself;
// here the same contract is produced from fixture presets. Responses use the
// { ok, data } / { ok: false, error } envelope so the UI keeps loading/error paths.

// Lighting & weather presets: one call feeds sky, clouds, sun/moon, ocean
// reflections, Snell's window and the underwater light simultaneously.
const PRESETS = [
  { id: "day", label: "맑은 낮", hour: 13, weather: "clear" },
  { id: "sunset", label: "노을", hour: 18.6, weather: "partly_cloudy" },
  { id: "night", label: "밤·달빛", hour: 23, weather: "clear" },
  { id: "storm", label: "비·폭풍", hour: 15, weather: "thunderstorm" },
];

// Fixed seed so Before/After and captures resolve the same cloud archetype.
const FIXTURE_SEED = 20261206;
const FIXTURE_DAY = [2026, 6, 15]; // mid-July: summer tint, no snow cover

const ok = (data) => Promise.resolve({ ok: true, data });
const fail = (error) => Promise.resolve({ ok: false, error });

export function listPresets() {
  return ok(PRESETS.map(({ id, label, hour, weather }) => ({ id, label, hour, weather })));
}

// GET /companion/stage/environment?preset=&seed=
export function getStageEnvironment({ preset, seed = FIXTURE_SEED }) {
  const p = PRESETS.find((x) => x.id === preset);
  if (!p) return fail(`unknown preset: ${preset}`);
  const minutes = Math.round(Math.min(p.hour, 23.999) * 60);
  const date = new Date(FIXTURE_DAY[0], FIXTURE_DAY[1], FIXTURE_DAY[2], Math.floor(minutes / 60), minutes % 60, 0, 0);
  return ok({ date, payload: { weather: p.weather, seed }, key: `${p.id}|${seed}` });
}
