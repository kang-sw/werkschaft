// Metres, +Z south. Heights are relative to the avenues in the basin.
import { createNoise2D, fbm2D, lerp, mulberry32, normalize3, smoothstep, TAU } from './math-utils.ts';
import type { Vec3 } from './types.ts';

export const EYE = 145, LENS = 1200, SUMMIT = [110, 4550] as const;

const noise = createNoise2D(725);
const bell = (x: number) => Math.exp(-x * x);

export function hill(x: number, z: number) {
  // The western shoulder and the double crest run across a set of
  // subordinate ridges descending towards the old city.
  const u = x + 59 * Math.sin(z / 184);
  const ridge = (dx: number, dz: number, w: number, d: number) => bell(dx/w)*bell(dz/d);
  const high = 266 * ridge(x-110,z-4550,575,495);
  const shoulder = 237 * ridge(u+242,z-4530,498,451);
  // Skew the lower ridges across the slope. Each has its own saddle and
  // terminus so the forest reads as overlapping hills from the basin.
  const toe = 4380 - z;
  const relief = Math.max(high, shoulder,
    178 * ridge(u-503,z-4370,367,424),
    155 * ridge(u+722,z-4350,367,591),
    116 * ridge(u+987,z-3970,216,342),
    159 * ridge(x+262+toe*.48,z-4075,312,502),
    165 * ridge(x-55+toe*.42,z-4160,204,521),
    124 * ridge(u-276-toe*.56,z-3980,188,456),
    103 * ridge(u-815,z-4170,372,529));
  const rough = 36 * fbm2D(noise,(x+z*.39)/143,z/328,5) + 12 * (noise(x/19,z/21)-.5);
  return 3 + smoothstep(3380, 3670, z) * Math.max(0, relief + rough * smoothstep(0, 60, relief)
    * smoothstep(26, 167, Math.hypot(x - SUMMIT[0], z - SUMMIT[1])));
}

// Samples of the enceinte on the hillside, west to east. Signed distances
// reserve a continuous public path through the lots and tree plantings.
const bends = [
  [-182, 404], [-121, 478], [-68, 556], [-26, 571], [5, 614],
  [46, 642], [105, 675], [138, 721], [153, 775], [177, 824], [240, 904], [350, 948],
] as const;
const wall: [number, number][] = [];
for (let i = 1; i < bends.length - 2; i++) {
  const a = bends[i - 1]!, b = bends[i]!, c = bends[i + 1]!, d = bends[i + 2]!;
  const steps = Math.ceil(Math.hypot(c[0] - b[0], c[1] - b[1]) / 3.8);
  for (let j = 0; j < steps; j++) {
    const t = j / steps;
    const at = (k: 0 | 1) => lerp(b[k], c[k], t*t*(3-2*t))
      + .5*t*(1-t)*((1-t)*(c[k]-a[k])-t*(d[k]-b[k]));
    wall.push([at(0), at(1)]);
  }
}

export function pathDistance(x: number, z: number) {
  // Both coordinates are monotone along the wall.
  let lo = 0, hi = wall.length - 1;
  while (lo + 1 < hi) {
    const mid = (lo + hi) >>> 1, p = wall[mid]!;
    if (p[0] + p[1] < x + z) lo = mid;
    else hi = mid;
  }
  const a = wall[lo]!, b = wall[hi]!;
  const dx = b[0] - a[0], dz = b[1] - a[1];
  return ((x - a[0]) * dz - (z - a[1]) * dx) / Math.hypot(dx, dz);
}

export function park(x: number, z: number) {
  return bell((z - 949 - 20*Math.sin(x/38)) / 57) * bell((x - 25) / 217);
}

export function street(x: number, z: number) {
  const bank = z < 1040 ? 8 * bell((pathDistance(x,z) + 5) / 21) : 0;
  return bank + 3.8 * noise(x/74, z/68) + 4 * park(x,z);
}

// Merged terrain, wall masonry and the turned profile of N Seoul Tower.
// Material indices 0..6 are land, wooded ridge, stone, walk, metal, beacon and lamp.
export function buildLandscape() {
  const vertices: number[] = [], indices: number[] = [];
  function point(p: Vec3, n: Vec3, mat: number, value: number) {
    const i = vertices.length / 8;
    vertices.push(...p, ...n, mat, value);
    return i;
  }
  function quad(a: number, b: number, c: number, d: number) {
    indices.push(a,b,c, c,b,d);
  }
  function terrain(nx: number, nz: number, start: number, end: number, width: number,
    height: (x: number, z: number) => number, mat: number) {
    const step = width / nx;
    for (let j = 0; j <= nz; j++) {
      const z = lerp(start, end, j / nz);
      for (let i = 0; i <= nx; i++) {
        const x = width*(i/nx - .5), h = height(x,z);
        const n = normalize3([height(x-step,z)-height(x+step,z), 2*step, height(x,z-step)-height(x,z+step)]);
        const k = point([x,h,z], n, mat, mat ? 0 : park(x,z));
        if (i && j) quad(k-nx-2, k-1, k-nx-1, k);
      }
    }
  }
  terrain(136, 94, 310, 1080, 1390, street, 0);
  // Overlap the skirts below grade. Different grid resolutions must
  // never expose a strip of sky when looking down between the towers.
  terrain(46, 35, 1040, 3520, 4800, (x,z) => street(x,z)-.55, 0);
  terrain(321, 147, 3380, 5710, 3840, hill, 1);
  for (const z0 of [9300, 14000]) {
    terrain(358, 39, z0, z0+3300, z0*1.28, (x,z) => {
      const peak = (z0 === 9300 ? 169 : 224) + fbm2D(noise, x/1160, z/1100,6) * 237
        + fbm2D(noise, x/281, z/430) * 73;
      return peak * bell((z-z0-1650+415*noise(x/1360,z0))/872);
    }, 1);
  }
  function ring(x: number, z: number, y: number, r: number, sides: number,
    mat: number, value: number, previous?: number) {
    const first = vertices.length / 8;
    for (let i = 0; i <= sides; i++) {
      const c = Math.cos(TAU*i/sides), s = Math.sin(TAU*i/sides);
      const k = point([x+r*c,y,z+r*s], [c,0,s], mat, value);
      if (i && previous !== undefined) quad(previous+i-1, previous+i, k-1,k);
    }
    return first;
  }
  function post(x: number, z: number, y: number, r: number, h: number, mat: number, value: number) {
    const a = ring(x,z,y,r,6,mat,value);
    ring(x,z,y+h,r,6,mat,value,a);
  }
  const [tx,tz] = SUMMIT, base = hill(tx,tz);
  let last: number | undefined;
  // Concrete taper, collar, two projecting decks, broadcast mast and aerial.
  for (const [h,r,tone] of [
    [-9,12,.54],[6,12,.76],[9,7.8,.97],[81,5.5,1],[86,8,.43],
    [91,16,.21],[95,16,.33],[96,14,.85],[102,14,.19],[104,17,.92],
    [108,17,.17],[112,12,.27],[115,12,.85],[118,6,.32],[125,6,.35],
    [128,3.2,.95],[148,3,.28],[159,3,.92],[174,2.4,.33],[190,2.2,.91],
    [202,2,.3],[213,1.6,.88],[232,1.25,.3],[236,.5,.96],
  ] as const) {
    last = ring(tx,tz,base+h,r,20,h < 128 ? 4 : 5,tone,last);
  }
  for (const [x,z,h] of [[193,4530,94],[-126,4480,67],[35,4590,39]] as const) {
    const y = hill(x,z);
    post(x,z,y-8,1.4,h,5,.68);
    post(x,z,y+h-8,1.5,5,5,.24);
  }
  // The rampart has a battered outer face, pale coping and a walk on
  // its inside edge. Reuse identical join positions at each bend.
  let prev: number[] = [];
  for (let i = 0; i < wall.length; i++) {
    const [x,z] = wall[i]!, a = wall[Math.max(0,i-1)]!, b = wall[Math.min(i+1,wall.length-1)]!;
    const n = normalize3([b[1]-a[1],0,a[0]-b[0]]);
    const y = street(x,z) + 4.35;
    // One yeojang per span. The merlons, arrow slits and projecting
    // dark cap track the grade between the same two samples as the wall.
    if (i) {
      const dy = street(a[0],a[1])+4.35-y;
      const along = normalize3([x-a[0],0,z-a[1]]);
      const length = Math.hypot(x-a[0],z-a[1]);
      const corner = (t: number, w: number, h: number, normal: Vec3, tone: number) =>
        point([lerp(x,a[0],t)+n[0]*w,y+dy*t+h,lerp(z,a[1],t)+n[2]*w],normal,2,tone);
      const face = (start: number, end: number, w: number, low: number, high: number, tone: number) => {
        const normal: Vec3 = w >= 0 ? n : [-n[0],0,-n[2]];
        quad(corner(start,w,low,normal,tone),corner(end,w,low,normal,tone),
          corner(start,w,high,normal,tone),corner(end,w,high,normal,tone));
      };
      function parapet(inset: number, front: number, back: number, low: number, high: number, tone: number) {
        const t = inset/length, up: Vec3 = [0,1,0];
        face(t,1-t,front,low,high,tone);
        face(t,1-t,back,low,high,tone);
        for (const end of [t,1-t]) {
          const normal: Vec3 = end === t ? along : [-along[0],0,-along[2]];
          quad(corner(end,front,low,normal,tone),corner(end,back,low,normal,tone),
            corner(end,front,high,normal,tone),corner(end,back,high,normal,tone));
        }
        quad(corner(t,front,high,up,tone),corner(t,back,high,up,tone),
          corner(1-t,front,high,up,tone),corner(1-t,back,high,up,tone));
      }
      parapet(.43,.09,-.69,-.08,1.12,.94);
      parapet(.34,.2,-.81,1.12,1.34,.52);
      for (const t of [.28,.5,.72]) face(t-.035,t+.035,.11,.41,.82,.26);
    }
    const edge = (d: number, dy: number, normal: Vec3, material: number, tone: number) =>
      point([x+n[0]*d,y+dy,z+n[2]*d],normal,material,tone);
    const top: Vec3 = [0,1,0];
    const section = [
      edge(1.66,-11,n,2,.59), edge(0,0,n,2,1),
      edge(0,0,top,2,.81), edge(-1,0,top,2,.81),
      edge(-1,-.32,top,3,1), edge(-3.35,-.32,top,3,1),
      edge(-3.35,-.32,[-n[0],0,-n[2]],2,.8), edge(-3.85,-11,[-n[0],0,-n[2]],2,.64),
      edge(-1,0,[-n[0],0,-n[2]],2,.72), edge(-1,-.32,[-n[0],0,-n[2]],2,.72),
    ];
    if (i) for (let k=0;k<section.length;k+=2) quad(prev[k]!,prev[k+1]!,section[k]!,section[k+1]!);
    prev = section;
    if (i % 5 === 0) {
      const lx = x-3.12*n[0], lz = z-3.12*n[2];
      post(lx,lz,y-1,.092,3.65,4,.17);
      post(lx,lz,y+2.65,.42,.77,6,1);
    }
  }
  return { vertices: new Float32Array(vertices), indices: new Uint32Array(indices) };
}

// Branches and the deciduous crown share a single instanced mesh. At leaf
// fall the lobes contract to the branch tips, leaving the woody forks.
export function buildTree(shadow = false) {
  const vertices: number[] = [], indices: number[] = [];
  const rng = mulberry32(7240);
  function branch(a: Vec3,b: Vec3,width: number) {
    const start = vertices.length/7;
    for (const end of [0,1]) for (let i = 0; i < 3; i++) {
      const p = end ? b : a, r = end ? width*.51 : width;
      const c = Math.cos(TAU*i/3), s = Math.sin(TAU*i/3);
      vertices.push(p[0]+r*c,p[1],p[2]+r*s, c,0,s,0);
    }
    for (let i = 0; i < 3; i++) {
      const k = start+i, l = start+(i+1)%3;
      indices.push(k,l,k+3, l,l+3,k+3);
    }
  }
  function leaves(x: number, y: number, z: number, size: number) {
    const start = vertices.length/7;
    if (shadow) {
      // A crown lobe occupies only a handful of sun texels. Retain its
      // centre, spread and leaf-fall response with an octahedron. Advance
      // the same two six-point rings of jitter to keep later lobes aligned.
      for (let i = 0; i < 12; i++) rng();
      const r = size*1.21;
      for (const [a,b,c] of [[0,-1,0],[0,1,0],[1,0,0],[0,0,1],[-1,0,0],[0,0,-1]] as const) {
        vertices.push(x+a*r,y+1.2*b*r,z+c*r,a,b,c,r);
      }
      for (let i = 0; i < 4; i++) {
        const a = start+i+2, b = start+(i+1)%4+2;
        indices.push(start,a,b,start+1,b,a);
      }
      return;
    }
    for (let j = 0; j < 4; j++) {
      const h = [-1,-.37,.46,1][j]!;
      for (let i = 0; i < 6; i++) {
        const r = Math.sqrt(1-h*h), a = TAU*(i+.28*j)/6;
        const u = r*Math.cos(a), v = r*Math.sin(a);
        const d = size*(r ? .65+.76*rng() : 1);
        vertices.push(x+d*u,y+1.2*d*h,z+d*v, u,h,v,d);
        const k = start+j*6+i, l = start+j*6+(i+1)%6;
        if (j < 2) indices.push(k,l+6,k+6);
        if (j > 0 && j < 3) indices.push(k,l,l+6);
      }
    }
  }
  branch([0,0,0],[0,.54,0],.029);
  for (let i = 0; i < 8; i++) {
    const theta = i*2.4, h = .41+.051*i+.054*rng();
    const c = Math.cos(theta), s = Math.sin(theta), r = .32-.0053*i*i;
    const joint: Vec3 = [c*r*.57,h-.091,s*r*.57];
    if (!shadow) branch([0,.24+.041*i,0],joint,.012);
    if (!shadow) for (const q of [-1,1]) {
      const tip: Vec3 = [r*c-.078*s*q,h+.076+.043*q,r*s+.078*c*q];
      branch(joint,tip,.0067);
      branch(tip,[tip[0]+.053*c,tip[1]+.095,tip[2]+.053*s],.0036);
    }
    leaves(r*c,h+.04,r*s,.151+.075*rng());
    if (i%2 === 0) leaves(joint[0],h+.16,joint[2],.118+.073*rng());
  }
  return { vertices: new Float32Array(vertices), indices: new Uint16Array(indices) };
}
