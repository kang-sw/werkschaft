// Dynamic waterline-breach state machine — portable drop-in module.
//
// Pure JS, no DOM and no GL: production imports it as
// companion-stage/midwater-breach-state.ts (types are trivially addable).
//
//   const breach = createBreachState();
//   // per drawn frame, with uWin.w (0 = chat bottom, 1 = scrolled up one aperture)
//   const u = breach.update(elevation, dtSeconds);
//   gl.uniform4f(uBreach,  ...u.breach);   // [camY, emergeEnergy, plungeEnergy, signedVel]
//   gl.uniform4f(uBreachT, ...u.timers);   // [emergeAge s, plungeAge s, emergeSeed, plungeSeed]
//   gl.uniform4f(uCam,     ...u.camera);   // [pitch rad, fovScale, offAxisTilt, lensHalfHeight m]
//   activeFPS = breach.isActive() ? 30 : (idle ? 6 : 30);   // companion-stage-window cadence hook
//
// World: the mean sea surface is y = 0 (metres, +y up). Scrolling UP raises the
// camera, so the lens waterline sweeps DOWN the frame (legacy midwater moved it up).

// Lens (dome-port) half-height in metres: the waterline crosses the whole frame
// while camY spans [-R, +R].
export const LENS_R = 0.5;
export const EMERGE_DECAY = 2.2;  // s, upward breach: sheet runoff + droplets
export const PLUNGE_DECAY = 1.8;  // s, downward breach: bubble burst + shockwave
export const ACTIVE_EPS = 0.001;

// Elevation -> camera height knots. 0..0.08 shallow water, 0.08..0.28 the lens is
// half-submerged (meniscus), 0.30..1 above-water ocean rising to the production
// FRAG_OCEAN altitude (ro.y = 5.0 at elev 1).
export const ZONES = Object.freeze({ underwater: [0, 0.08], meniscus: [0.08, 0.28], ocean: [0.3, 1] });
const KNOTS = [[0, -1.6], [0.08, -LENS_R], [0.28, LENS_R], [0.45, 1.5], [1, 5.0]];

// Fritsch–Carlson monotone cubic: C1, never overshoots, so camY is strictly
// increasing in elevation and every crossing is a real scroll direction change.
const SLOPES = (() => {
  const n = KNOTS.length, d = [], m = new Array(n).fill(0);
  for (let i = 0; i < n - 1; i++) d.push((KNOTS[i + 1][1] - KNOTS[i][1]) / (KNOTS[i + 1][0] - KNOTS[i][0]));
  m[0] = d[0]; m[n - 1] = d[n - 2];
  for (let i = 1; i < n - 1; i++) m[i] = d[i - 1] * d[i] <= 0 ? 0 : (d[i - 1] + d[i]) / 2;
  for (let i = 0; i < n - 1; i++) {
    if (d[i] === 0) { m[i] = m[i + 1] = 0; continue; }
    const a = m[i] / d[i], b = m[i + 1] / d[i], s = a * a + b * b;
    if (s > 9) { const t = 3 / Math.sqrt(s); m[i] = t * a * d[i]; m[i + 1] = t * b * d[i]; }
  }
  return m;
})();

export function camYFromElevation(elevation) {
  const e = Math.min(1, Math.max(0, Number(elevation) || 0));
  let i = 0;
  while (i < KNOTS.length - 2 && e > KNOTS[i + 1][0]) i++;
  const [x0, y0] = KNOTS[i], [x1, y1] = KNOTS[i + 1], h = x1 - x0, t = (e - x0) / h;
  const t2 = t * t, t3 = t2 * t;
  return (2 * t3 - 3 * t2 + 1) * y0 + (t3 - 2 * t2 + t) * h * SLOPES[i] + (-2 * t3 + 3 * t2) * y1 + (t3 - t2) * h * SLOPES[i + 1];
}

export function zoneOf(camY) {
  return camY < -LENS_R ? "underwater" : camY <= LENS_R ? "meniscus" : "ocean";
}

const ss = (a, b, x) => { const t = Math.min(1, Math.max(0, (x - a) / (b - a))); return t * t * (3 - 2 * t); };

// Camera framing per height. Underwater the dome port pitches up (Snell's window
// enters the top of the frame) and widens slightly; it levels out before the
// lens meets the surface, and above water it follows FRAG_OCEAN's off-axis tilt.
export function cameraFor(camY) {
  const deep = ss(0.0, 1.6, -camY);
  const pitch = 0.42 * ss(0.12, 1.0, deep);
  const fov = 1 + 0.25 * deep;
  const tilt = 0.14 * ss(LENS_R, 5.0, camY);
  return [pitch, fov, tilt, LENS_R];
}

// Energy envelope: flat start (the sheet/burst reads fully), smooth zero at T.
const envelope = (age, T) => 1 - ss(0, T, age);

export function createBreachState(options = {}) {
  const emergeDecay = options.emergeDecay ?? EMERGE_DECAY;
  const plungeDecay = options.plungeDecay ?? PLUNGE_DECAY;
  const s = {
    elevation: 0, camY: camYFromElevation(0), vel: 0,
    emergeAge: Infinity, emergeAmp: 0, emergeSeed: 0,
    plungeAge: Infinity, plungeAmp: 0, plungeSeed: 0,
    events: 0, primed: false,
  };
  const out = { breach: [0, 0, 0, 0], timers: [0, 0, 0, 0], camera: [0, 1, 0, LENS_R], zone: "underwater", camY: 0, elevation: 0 };

  const energy = (age, amp, T) => (Number.isFinite(age) ? amp * envelope(age, T) : 0);
  const emergeEnergy = () => energy(s.emergeAge, s.emergeAmp, emergeDecay);
  const plungeEnergy = () => energy(s.plungeAge, s.plungeAmp, plungeDecay);
  // Faster crossings throw more water; a slow creep still reads clearly.
  const amplitude = (v) => Math.min(1, 0.62 + 0.38 * Math.min(1, Math.abs(v) / 4));

  function trigger(kind, v) {
    s.events++;
    if (kind === "emerge") {
      s.emergeAmp = Math.max(emergeEnergy(), amplitude(v));
      s.emergeAge = 0;
      s.emergeSeed = (s.emergeSeed + 0.618034) % 1;
      s.plungeAmp *= 0.35; // lens left the water: the burst behind it thins fast
    } else {
      s.plungeAmp = Math.max(plungeEnergy(), amplitude(v));
      s.plungeAge = 0;
      s.plungeSeed = (s.plungeSeed + 0.381966) % 1;
      s.emergeAmp = 0; // re-submerged: lens droplets wash off instantly
    }
  }

  function snapshot() {
    const e = emergeEnergy(), p = plungeEnergy();
    out.breach[0] = s.camY; out.breach[1] = e; out.breach[2] = p; out.breach[3] = s.vel;
    out.timers[0] = Number.isFinite(s.emergeAge) ? s.emergeAge : 1e3;
    out.timers[1] = Number.isFinite(s.plungeAge) ? s.plungeAge : 1e3;
    out.timers[2] = s.emergeSeed; out.timers[3] = s.plungeSeed;
    out.camera = cameraFor(s.camY);
    out.zone = zoneOf(s.camY);
    out.camY = s.camY;
    out.elevation = s.elevation;
    return out;
  }

  return {
    // Advance by dt seconds toward the given elevation. Returns a reused object.
    update(elevation, dt) {
      const step = Math.min(0.25, Math.max(0, Number(dt) || 0));
      const y = camYFromElevation(elevation);
      if (s.primed && step > 0) {
        const v = (y - s.camY) / step;
        s.vel += (v - s.vel) * (1 - Math.exp(-step / 0.08));
        if (s.camY < 0 && y >= 0) trigger("emerge", v);
        else if (s.camY > 0 && y <= 0) trigger("plunge", v);
      } else if (s.primed && y !== s.camY) {
        // dt = 0 (paused clock): still honour the crossing, with no velocity.
        if (s.camY < 0 && y >= 0) trigger("emerge", 0);
        else if (s.camY > 0 && y <= 0) trigger("plunge", 0);
      }
      if (Number.isFinite(s.emergeAge)) s.emergeAge += step;
      if (Number.isFinite(s.plungeAge)) s.plungeAge += step;
      if (step > 0 && Math.abs(y - s.camY) < 1e-9) s.vel *= Math.exp(-step / 0.08);
      s.camY = y;
      s.elevation = Math.min(1, Math.max(0, Number(elevation) || 0));
      s.primed = true;
      return snapshot();
    },
    // Deterministic pose for captures and tests: place the camera and age the
    // last breach without replaying the scroll.
    pose({ elevation = s.elevation, emergeAge, plungeAge, emergeAmp = 1, plungeAmp = 1, vel = 0 } = {}) {
      s.elevation = Math.min(1, Math.max(0, elevation));
      s.camY = camYFromElevation(s.elevation);
      s.vel = vel;
      s.primed = true;
      s.emergeAge = emergeAge ?? Infinity; s.emergeAmp = emergeAge === undefined ? 0 : emergeAmp;
      s.plungeAge = plungeAge ?? Infinity; s.plungeAmp = plungeAge === undefined ? 0 : plungeAmp;
      return snapshot();
    },
    reset(elevation = 0) {
      Object.assign(s, { elevation, camY: camYFromElevation(elevation), vel: 0, emergeAge: Infinity, emergeAmp: 0, plungeAge: Infinity, plungeAmp: 0, primed: false });
      return snapshot();
    },
    isActive: () => emergeEnergy() > ACTIVE_EPS || plungeEnergy() > ACTIVE_EPS,
    get events() { return s.events; },
    snapshot,
  };
}
