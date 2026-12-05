// Mock adapter for the companion-stage environment feed. In production the
// dashboard pushes a WeatherStatePayload into companionStageWindow
// .applyWeatherState(payload) and the window derives the local Date itself;
// here the same contract is produced from fixture controls. Responses use the
// { ok, data } / { ok: false, error } envelope so the UI keeps loading/error paths.

const WEATHER_MODES = [
  { id: "clear", label: "맑음", payload: { weather: "clear" } },
  { id: "partly_cloudy", label: "구름", payload: { weather: "partly_cloudy" } },
  { id: "rain", label: "비", payload: { weather: "rain" } },
  { id: "thunderstorm", label: "폭풍", payload: { weather: "thunderstorm" } },
  { id: "snow", label: "눈", payload: { weather: "snow" } },
];

const TIME_PRESETS = [
  { id: "dawn", label: "새벽 06:00", hour: 6 },
  { id: "day", label: "낮 13:00", hour: 13 },
  { id: "sunset", label: "노을 18:30", hour: 18.5 },
  { id: "night", label: "야간 23:00", hour: 23 },
];

// Fixed seed so Before/After and screenshots resolve the same cloud archetype.
const FIXTURE_SEED = 20261205;
const FIXTURE_DAY = [2026, 6, 15]; // mid-July: summer season tint, no snow cover unless snowing

const ok = (data) => Promise.resolve({ ok: true, data });
const fail = (error) => Promise.resolve({ ok: false, error });

export function listWeatherModes() {
  return ok(WEATHER_MODES.map(({ id, label }) => ({ id, label })));
}

export function listTimePresets() {
  return ok(TIME_PRESETS.map((p) => ({ ...p })));
}

// GET /companion/stage/environment?hour=&weather=&seed=
export function getStageEnvironment({ hour, weather, seed = FIXTURE_SEED }) {
  const mode = WEATHER_MODES.find((m) => m.id === weather);
  if (!mode) return fail(`unknown weather mode: ${weather}`);
  if (!(hour >= 0 && hour <= 24)) return fail(`hour out of range: ${hour}`);
  const minutes = Math.round(Math.min(hour, 23.999) * 60);
  const date = new Date(FIXTURE_DAY[0], FIXTURE_DAY[1], FIXTURE_DAY[2], Math.floor(minutes / 60), minutes % 60, 0, 0);
  const payload = { ...mode.payload, seed };
  return ok({ date, payload, key: `${weather}|${seed}` });
}

export const DEFAULT_SEED = FIXTURE_SEED;
