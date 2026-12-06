// Mock adapter for the gallery scenery settings + environment feed.
// Production: the dashboard pushes a WeatherStatePayload into the scenery host
// (applyWeatherState) and the host derives the sky from the local Date; the
// scenery variant is a gallery setting persisted per user. Here both come from
// fixtures behind the same { ok, data } / { ok: false, error } envelope so the
// UI keeps its loading and error paths.

// GET /gallery/scenery/variants
const SCENES = [
  { id: "drone-peaks", label: "드론 산맥", kind: "tiled", note: "능선·설선·운해" },
  { id: "seoul-river", label: "서울 한강", kind: "tiled", note: "한강·남산타워·아치교" },
  { id: "canyon-gorge", label: "그랜드 캐니언", kind: "tiled", note: "지층·메사·협곡 강" },
  { id: "meadow", label: "초원 호수", kind: "reference", note: "현행 프로덕션 (비교용)" },
];

// Lighting & weather presets shared by every variant.
const PRESETS = [
  { id: "day", label: "맑은 낮", hour: 13, weather: "clear" },
  { id: "sunset", label: "노을", hour: 18.6, weather: "partly_cloudy" },
  { id: "night", label: "밤·달빛", hour: 23, weather: "clear" },
  { id: "storm", label: "비·폭풍", hour: 15, weather: "thunderstorm" },
];

const FIXTURE_SEED = 20261206;
const FIXTURE_DAY = [2026, 6, 15]; // 2026-07-15: summer tint, no snow cover

const ok = (data) => Promise.resolve({ ok: true, data });
const fail = (error) => Promise.resolve({ ok: false, error });

export function listScenes() {
  return ok(SCENES.map((s) => ({ ...s })));
}

export function listPresets() {
  return ok(PRESETS.map(({ id, label, hour, weather }) => ({ id, label, hour, weather })));
}

// PUT /gallery/scenery { variant } -> echoes the persisted setting.
export function saveSceneSetting({ variant }) {
  if (!SCENES.some((s) => s.id === variant)) return fail(`unknown scenery variant: ${variant}`);
  return ok({ variant, savedAt: new Date(FIXTURE_DAY[0], FIXTURE_DAY[1], FIXTURE_DAY[2], 12, 0, 0).toISOString() });
}

// GET /gallery/scenery/environment?preset=&seed=
export function getEnvironment({ preset, seed = FIXTURE_SEED }) {
  const p = PRESETS.find((x) => x.id === preset);
  if (!p) return fail(`unknown preset: ${preset}`);
  const minutes = Math.round(Math.min(p.hour, 23.999) * 60);
  const date = new Date(FIXTURE_DAY[0], FIXTURE_DAY[1], FIXTURE_DAY[2], Math.floor(minutes / 60), minutes % 60, 0, 0);
  return ok({ date, payload: { weather: p.weather, seed }, key: `${p.id}|${seed}` });
}
