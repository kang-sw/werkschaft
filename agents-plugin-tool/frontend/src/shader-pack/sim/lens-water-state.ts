/** Breach dynamics consume the camera height supplied by the engine. */
export interface BreachPose {
  camY?: number;
  emergeAge?: number;
  plungeAge?: number;
  emergeAmp?: number;
  plungeAmp?: number;
  vel?: number;
}
export interface BreachSavedState {
  camY: number; vel: number;
  emergeAge: number; emergeAmp: number; emergeSeed: number;
  plungeAge: number; plungeAmp: number; plungeSeed: number;
  events: number; primed: boolean;
}
export interface BreachOutput {
  breach: [number, number, number, number];
  timers: [number, number, number, number];
  camera: [number, number, number, number];
  zone: "underwater" | "meniscus" | "ocean";
  camY: number;
}

export const LENS_R = 0.5;
export const EMERGE_DECAY = 2.2;  // s, upward breach: sheet runoff + droplets
export const PLUNGE_DECAY = 1.8;  // s, downward breach: bubble burst + shockwave
export const ACTIVE_EPS = 0.001;
export const ZONES = Object.freeze({ underwater: [0, 0.08], meniscus: [0.08, 0.28], ocean: [0.3, 1] });

export function zoneOf(camY: number): "underwater" | "meniscus" | "ocean" {
  return camY < -LENS_R ? "underwater" : camY <= LENS_R ? "meniscus" : "ocean";
}

const ss = (a: number, b: number, x: number) => { const t = Math.min(1, Math.max(0, (x - a) / (b - a))); return t * t * (3 - 2 * t); };

// Camera framing per height. Underwater the dome port pitches up (Snell's window
// enters the top of the frame) and widens slightly; it levels out before the
// lens meets the surface, and above water it follows FRAG_OCEAN's off-axis tilt.
function cameraInto(camY: number, out: number[]): void {
  const deep = ss(0.0, 1.6, -camY);
  const pitch = 0.42 * ss(0.12, 1.0, deep);
  const fov = 1 + 0.25 * deep;
  const tilt = 0.14 * ss(LENS_R, 5.0, camY);
  out[0] = pitch; out[1] = fov; out[2] = tilt; out[3] = LENS_R;
}

// Energy envelope: flat start (the sheet/burst reads fully), smooth zero at T.
const envelope = (age: number, T: number) => 1 - ss(0, T, age);

export function createBreachState(options: { emergeDecay?: number; plungeDecay?: number } = {}) {
  const emergeDecay = options.emergeDecay ?? EMERGE_DECAY;
  const plungeDecay = options.plungeDecay ?? PLUNGE_DECAY;
  const s = {
    camY: -1.6, vel: 0,
    emergeAge: Infinity, emergeAmp: 0, emergeSeed: 0,
    plungeAge: Infinity, plungeAmp: 0, plungeSeed: 0,
    events: 0, primed: false,
  };
  const out: BreachOutput = { breach: [0, 0, 0, 0], timers: [0, 0, 0, 0], camera: [0, 1, 0, LENS_R], zone: "underwater", camY: 0 };

  const energy = (age: number, amp: number, T: number) => (Number.isFinite(age) ? amp * envelope(age, T) : 0);
  const emergeEnergy = () => energy(s.emergeAge, s.emergeAmp, emergeDecay);
  const plungeEnergy = () => energy(s.plungeAge, s.plungeAmp, plungeDecay);
  // Faster crossings throw more water; a slow creep still reads clearly.
  const amplitude = (v: number) => Math.min(1, 0.62 + 0.38 * Math.min(1, Math.abs(v) / 4));

  function trigger(kind: "emerge" | "plunge", v: number) {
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
    cameraInto(s.camY, out.camera);
    out.zone = zoneOf(s.camY);
    out.camY = s.camY;
    return out;
  }

  return {
    // Advance by dt seconds toward the engine-derived camera height. Returns a reused object.
    update(camY: number, dt: number) {
      const step = Math.min(0.25, Math.max(0, Number(dt) || 0));
      const y = camY;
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
      s.primed = true;
      return snapshot();
    },
    // Deterministic pose for captures and tests: place the camera and age the
    // last breach without replaying the scroll.
    pose({ camY = s.camY, emergeAge, plungeAge, emergeAmp = 1, plungeAmp = 1, vel = 0 }: BreachPose = {}) {
      s.camY = camY;
      // Capture poses must not inherit random seeds from preceding live crossings.
      s.emergeSeed = s.plungeSeed = 0;
      s.vel = vel;
      s.primed = true;
      s.emergeAge = emergeAge ?? Infinity; s.emergeAmp = emergeAge === undefined ? 0 : emergeAmp;
      s.plungeAge = plungeAge ?? Infinity; s.plungeAmp = plungeAge === undefined ? 0 : plungeAmp;
      return snapshot();
    },
    reset(camY = -1.6) {
      Object.assign(s, { camY, vel: 0, emergeAge: Infinity, emergeAmp: 0, plungeAge: Infinity, plungeAmp: 0, primed: false });
      return snapshot();
    },
    isActive: () => emergeEnergy() > ACTIVE_EPS || plungeEnergy() > ACTIVE_EPS,
    get events() { return s.events; },
    snapshot,
    save: (): BreachSavedState => ({ ...s }),
    restore(saved: BreachSavedState) { Object.assign(s, saved); return snapshot(); },
  };
}

export function cameraFor(camY: number): [number, number, number, number] {
  const out: [number, number, number, number] = [0, 1, 0, LENS_R];
  cameraInto(camY, out);
  return out;
}
