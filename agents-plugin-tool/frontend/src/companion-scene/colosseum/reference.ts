// @ts-nocheck verbatim approved mockup math, kept unmodified so it stays comparable to the source.
// Frozen approved Colosseum references (copied from the 261202 viewpoint mockup so tests do not read mockup sources).
import { smoothstep, fbm, ridged, createNoise2D } from "../geom.ts";

export type Keys = [number, number][];
export interface MockView {
  shaft: { x: number; z: number }; psiRef: number;
  keys: { y: Keys; psi: Keys; tilt: Keys; fov: Keys };
  cascade: { center: [number, number, number]; radius: number } | null;
}

export const VIEWPOINTS: MockView[] = [
 {
  "shaft": {
   "x": 60,
   "z": -200
  },
  "psiRef": 200,
  "keys": {
   "y": [
    [
     0,
     15
    ],
    [
     0.45,
     40
    ],
    [
     1,
     58
    ]
   ],
   "psi": [
    [
     0,
     200
    ],
    [
     1,
     198
    ]
   ],
   "tilt": [
    [
     0,
     6
    ],
    [
     0.5,
     1
    ],
    [
     1,
     -8
    ]
   ],
   "fov": [
    [
     0,
     32
    ],
    [
     1,
     34
    ]
   ]
  },
  "cascade": {
   "center": [
    20,
    8,
    -110
   ],
   "radius": 130
  }
 },
 {
  "shaft": {
   "x": 35,
   "z": 20
  },
  "psiRef": -58,
  "keys": {
   "y": [
    [
     0,
     15
    ],
    [
     0.5,
     34
    ],
    [
     1,
     52
    ]
   ],
   "psi": [
    [
     0,
     -58
    ],
    [
     1,
     -61
    ]
   ],
   "tilt": [
    [
     0,
     9
    ],
    [
     0.6,
     5
    ],
    [
     1,
     0
    ]
   ],
   "fov": [
    [
     0,
     30
    ],
    [
     1,
     34
    ]
   ]
  },
  "cascade": null
 },
 {
  "shaft": {
   "x": -140.4,
   "z": 75.7
  },
  "psiRef": 160,
  "keys": {
   "y": [
    [
     0,
     4
    ],
    [
     0.2,
     9
    ],
    [
     0.5,
     25
    ],
    [
     1,
     34
    ]
   ],
   "psi": [
    [
     0,
     160
    ],
    [
     1,
     160
    ]
   ],
   "tilt": [
    [
     0,
     1
    ],
    [
     0.3,
     1
    ],
    [
     0.6,
     -3
    ],
    [
     1,
     -4
    ]
   ],
   "fov": [
    [
     0,
     28
    ],
    [
     1,
     32
    ]
   ]
  },
  "cascade": {
   "center": [
    -125,
    8,
    100
   ],
   "radius": 110
  }
 },
 {
  "shaft": {
   "x": -200,
   "z": -54
  },
  "psiRef": 106,
  "keys": {
   "y": [
    [
     0,
     10
    ],
    [
     0.5,
     32
    ],
    [
     1,
     58
    ]
   ],
   "psi": [
    [
     0,
     104
    ],
    [
     1,
     108
    ]
   ],
   "tilt": [
    [
     0,
     6
    ],
    [
     0.5,
     2
    ],
    [
     1,
     -6
    ]
   ],
   "fov": [
    [
     0,
     36
    ],
    [
     1,
     38
    ]
   ]
  },
  "cascade": {
   "center": [
    -130,
    10,
    -20
   ],
   "radius": 125
  }
 },
 {
  "shaft": {
   "x": -130,
   "z": -20
  },
  "psiRef": -58,
  "keys": {
   "y": [
    [
     0,
     21
    ],
    [
     0.5,
     34
    ],
    [
     1,
     46
    ]
   ],
   "psi": [
    [
     0,
     -58
    ],
    [
     1,
     -62
    ]
   ],
   "tilt": [
    [
     0,
     6
    ],
    [
     0.6,
     1
    ],
    [
     1,
     -5
    ]
   ],
   "fov": [
    [
     0,
     36
    ],
    [
     1,
     40
    ]
   ]
  },
  "cascade": {
   "center": [
    -180,
    8,
    -90
   ],
   "radius": 130
  }
 }
];

export function curve(keys: Keys, s: number): number {
  const n = keys.length;
  if (n === 1 || s <= keys[0][0]) return keys[0][1];
  if (s >= keys[n - 1][0]) return keys[n - 1][1];
  const d: number[] = []; const m: number[] = new Array(n);
  for (let i = 0; i < n - 1; i++) d.push((keys[i + 1][1] - keys[i][1]) / (keys[i + 1][0] - keys[i][0]));
  m[0] = d[0]; m[n - 1] = d[n - 2];
  for (let i = 1; i < n - 1; i++) m[i] = d[i - 1] * d[i] <= 0 ? 0 : (d[i - 1] + d[i]) / 2;
  for (let i = 0; i < n - 1; i++) {
    if (d[i] === 0) { m[i] = 0; m[i + 1] = 0; continue; }
    const a = m[i] / d[i], b = m[i + 1] / d[i]; const h = a * a + b * b;
    if (h > 9) { const t = 3 / Math.sqrt(h); m[i] = t * a * d[i]; m[i + 1] = t * b * d[i]; }
  }
  let i = 0; while (s > keys[i + 1][0]) i++;
  const [s0, v0] = keys[i]; const [s1, v1] = keys[i + 1]; const hh = s1 - s0; const t = (s - s0) / hh;
  const t2 = t * t, t3 = t2 * t;
  return (2 * t3 - 3 * t2 + 1) * v0 + (t3 - 2 * t2 + t) * hh * m[i] + (-2 * t3 + 3 * t2) * v1 + (t3 - t2) * hh * m[i + 1];
}

const noise = createNoise2D(1771);
export function groundHeight(x: number, z: number): number {
  const r = Math.hypot(x, z);
  if (r < 150) return 0;
  let h = 28 * Math.exp(-(((x + 300) ** 2 + (z - 280) ** 2) / (2 * 170 ** 2)));
  h += 22 * Math.exp(-(((x - 320) ** 2 + (z - 330) ** 2) / (2 * 190 ** 2)));
  h += 18 * Math.exp(-(((x - 260) ** 2 + (z + 330) ** 2) / (2 * 170 ** 2)));
  h += fbm(noise, x * 0.0012, z * 0.0012, 4) * 30 * smoothstep(400, 1800, r);
  h += ridged(noise, x * 0.00026 + 3.1, z * 0.00026 - 1.7, 6) * 430 * smoothstep(4300, 7200, r);
  return h * smoothstep(150, 270, r);
}

export const GLARE_SNIPPET = "  // Front-lit docked views put the sun behind the lens: the curved front pane\n  // then mirrors it as a full-height vertical smear across the vista. Keep the\n  // glint for side/back light, fade it (and the sun-side sky reflection) when\n  // the sun sits behind the viewer.\n  float retro = smoothstep(0.05, 0.6, dot(uSunDir, v));\n  glint *= 1.0 - retro;\n  // the reflected ray then points back into the HDR sun glow: cap its luminance\n  float eL = dot(env, vec3(0.2126, 0.7152, 0.0722));\n  env *= mix(1.0, min(1.0, 0.35 / max(eL, 1e-3)), retro);\n  vec3 c = env * F * (1.0 - 0.5 * retro) + uSunColor * glint * sh * (1.0 - uNight * 0.8);\n";
