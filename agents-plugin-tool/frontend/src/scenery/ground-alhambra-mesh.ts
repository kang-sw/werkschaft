// The Court of the Myrtles. Metres, +Z into the portico, Y=0 at the pool.
// Reuse the pavilion's interleaved vertex format and static mesh primitives.
import { MeshBuilder, rng, scale } from './ground-gyeonghoeru-mesh.ts';
import type { RGB, V3 } from './ground-gyeonghoeru-mesh.ts';

export const material = {
  plaster: 0, relief: 1, marble: 2, cedar: 3, roof: 4, mosaic: 5, myrtle: 6,
  earth: 7, merlon: 8, screen: 9, stone: 10, moulding: 11,
};
const { plaster, relief, marble, cedar, roof, mosaic, myrtle, earth, merlon, screen, stone, moulding } = material;
const lime: RGB = [.95, .83, .66], ivory: RGB = [.99, .96, .88], clay: RGB = [.85, .59, .38];
const wood: RGB = [.47, .29, .19], shadow: RGB = [.22, .14, .1];
const floor = .14;
export const bays = [-11.6, -8.4, -5.2, -2, 2, 5.2, 8.4, 11.6] as const;

function column(m: MeshBuilder, x: number, z: number) {
  const ring = (y: number, half: number, r: number, color = ivory) =>
    m.box([x, y, z], [r, half, r], color, moulding, { bottom: true });
  ring(.21, .07, .255);
  ring(.298, .018, .23, lime);
  // Turned marble bases, taper, necking and the bell beneath the carved block.
  const profile: [number, number][] = [
    [.31, .214], [.366, .214], [.39, .18], [.44, .16], [.47, .179], [.51, .167],
    [.53, .143], [2.5, .124], [2.52, .15], [2.55, .15], [2.56, .13], [2.62, .13],
    [2.63, .158], [2.67, .16], [2.68, .132], [2.73, .132], [2.77, .173], [2.8, .17],
    [2.84, .15], [3.01, .218], [3.05, .236],
  ];
  for (let i = 1; i < profile.length; i++) {
    const [y0, r0] = profile[i - 1]!, [y1, r1] = profile[i]!;
    m.cylinder([x, y0, z], [x, y1, z], r0, r1, 24, ivory, marble, { ao0: i < 7 ? .76 : .92 });
  }
  m.box([x, 3.16, z], [.224, .165, .224], lime, relief, { bottom: true });
  // Three staggered tiers of pendant cells wrap around each capital.
  for (let row = 0; row < 3; row++) {
    const radius = .197 + row*.034, y = 2.977 + row*.126;
    for (let side = 0; side < 4; side++) {
      const a = side*Math.PI/2, c = Math.cos(a), s = Math.sin(a);
      const n = 5 + row;
      for (let k = 0; k < n; k++) {
        const t = radius*(2*(k+.5)/n-1);
        const point = (r: number, h: number): V3 => [x+c*t-s*r, h, z+s*t+c*r];
        m.cylinder(point(radius*.91, y-.114), point(radius, y+.04), .009, .062, 6, lime, moulding,
          { ao0: .57, cap: true });
      }
    }
  }
  ring(3.296, .04, .305, lime);
  ring(3.355, .025, .324);
  m.box([x, 3.69, z], [.265, .315, .309], lime, relief, { bottom:true });
  ring(3.924, .04, .322, lime);
}

// Build the filled spandrel directly above a shaped opening and wrap the
// recessed soffit with stepped archivolts. No transparency or alpha cutout.
function arch(m: MeshBuilder, x: number, z: number, depth: number, radius: number,
  spring: number, rise: number, top: number, scallops = false) {
  const at = (u: number, r: number, dz: number): V3 => {
    const a = (u-.5)*Math.PI;
    const bead = scallops && r < .133 ? .098*Math.abs(Math.sin(31*Math.PI*u)) : 0;
    const h = Math.cos(a);
    return [x+(radius+r-bead)*Math.sin(a)*(1+.039*h),
      spring+(rise+r-bead)*h*(scallops ? 1-.21*Math.abs(Math.sin(a)) : 1), z+dz];
  };
  const steps = scallops ? 186 : 64;
  const detail: [number, number, RGB][] = [
    [0, .045, ivory], [.021, -.016, ivory], [.044, -.03, lime], [.067, .012, lime],
    [.09, .01, ivory], [.116, -.021, ivory], [.133, 0, lime],
  ];
  for (let i = 0; i < steps; i++) {
    const a = i / steps, b = (i+1) / steps;
    const l = at(a, .133, 0), r = at(b, .133, 0);
    m.face(r, l, [l[0], top, z], [r[0], top, z], lime, relief);
    const p = at(a, 0, depth), q = at(b, 0, depth);
    m.face(p, q, [q[0], top, z+depth], [p[0], top, z+depth], lime, plaster);
    m.face(at(a, 0, .045), at(b, 0, .045), q, p, lime, relief, [1, 1, .59, .59]);
    for (let k = 1; k < detail.length; k++) {
      const [r0, z0] = detail[k-1]!, [r1, z1, color] = detail[k]!;
      m.face(at(b, r0, z0), at(a, r0, z0), at(a, r1, z1), at(b, r1, z1), scallops ? wood : color, moulding);
    }
  }
}

function arcade(m: MeshBuilder) {
  for (const x of bays) {
    column(m, x, 30);
    m.box([x, 5.386, 30], [.158, 1.43, .306], lime, relief);
    for (const dx of [-.099, 0, .099])
      m.box([x+dx, 5.085, 29.659], [.026, 1.147, .042], ivory, moulding, { bottom: true });
  }
  for (let i = 1; i < bays.length; i++) {
    const x = (bays[i]! + bays[i-1]!)*.5, r = (bays[i]! - bays[i-1]!)*.5;
    const height = x === 0 ? 2.16 : 1.31;
    arch(m, x, 29.69, .62, r-.27, 3.96, height, 6.8);
    for (const sign of [-1, 1]) {
      m.box([x+sign*(r-.195), 5.39, 30], [.075, 1.43, .302], lime, relief);
      for (const [y, h] of [[6.22, .038], [6.31, .022], [6.7, .061]] as const)
        m.box([x+sign*r*.5, y, 29.655], [r*.5, h, .044], lime, moulding,{ bottom: true });
      const cx = x + sign*(r-.54);
      m.cylinder([cx, 5.855, 29.7], [cx, 5.855, 29.655], .197, .15, 24, lime, moulding,{ cap: true });
      m.cylinder([cx, 5.855, 29.65], [cx, 5.855, 29.642], .129, .123, 16, lime, relief,{ cap: true });
    }
  }
}

function windowBay(m: MeshBuilder, x: number, y: number, z: number, r: number, height: number) {
  // Pierced screens set back between jambs and a projecting round head.
  m.box([x, y+height*.5, z], [r, height*.5, .018], shadow, screen);
  for (const s of [-1, 1])
    m.box([x+s*(r+.048), y+height*.5, z-.055], [.052, height*.5, .106], clay, moulding);
  m.box([x, y-.04, z-.068], [r+.157, .04, .141], lime, moulding,{ bottom: true });
  for (let j = 0; j < 24; j++) {
    const ring = (k: number, rad: number, dz: number): V3 =>
      [x+rad*Math.cos(k*Math.PI/24), y+height+rad*Math.sin(k*Math.PI/24), z+dz];
    m.face(ring(j+1, r, -.162), ring(j, r, -.162), ring(j, r+.104, -.162), ring(j+1, r+.104, -.162), clay, moulding);
    m.face(ring(j, r, -.162), ring(j+1, r, -.162), ring(j+1, r, -.02), ring(j, r, -.02), lime, plaster);
    const origin = m.vert([x, y+height, z-.02], [0, 0, -1], shadow, screen);
    const end = (k: number) => m.vert(ring(k, r, -.02), [0, 0, -1], shadow, screen);
    m.tri(origin, end(j+1), end(j));
  }
}

function hall(m: MeshBuilder) {
  // Successive thresholds of the central passage into the hall.
  arch(m, 0, 34, 1.18, 1.633, 2.754, 1.794, 7.45, true);
  for (const sign of [-1, 1]) {
    m.box([sign*1.87, 3.76, 34.59], [.246, 3.69, .59], lime, relief);
    m.box([sign*1.75, 1.456, 34.912], [.202, 1.318, .887], wood, cedar);
    m.box([sign*1.531, 1.461, 34.099], [.082, 1.325, .155], clay, moulding);
    for (const h of [.399, 2.36, 2.65])
      m.box([sign*1.531, h, 34.099], [.113, .049, .184], lime, moulding,{ bottom: true });
    m.box([sign*1.98, 2.01, 37.866], [.404, 2, 2.849], lime, plaster);
    m.box([sign*2.111, 3.74, 34.28], [.376, 3.63, .413], wood, cedar);
    for (const dx of [-.185, 0, .185])
      m.box([sign*2.12+dx, 3.45, 33.831], [.025, 3.24, .054], shadow, cedar);
    m.box([sign*7.39, 3.91, 34.58], [4.94, 3.8, .49], lime, plaster);
    m.box([sign*7.39, .879, 34.034], [4.94, .74, .06], ivory, mosaic);
    for (const y of [1.612, 1.73, 4.937, 5.014]) {
      m.box([sign*7.39, y, 33.987], [4.94, .031, .073], y<2 ? clay : lime, moulding,{ bottom: true });
    }
    m.box([sign*7.45, 5.932, 34.038], [5, .897, .066], clay, relief);
    for (let i = 0; i < 3; i++) {
      const x = sign*(3.593+i*3.24);
      m.box([x, 1.917, 34.053], [.23, .217, .041], lime, relief);
      m.box([x, 2.146, 34.066], [.111, .061, .036], lime, moulding);
    }
    arch(m, sign*.499, 39, .361, .407, 2.009, .517, 4.768);
    m.box([sign*1.328, 2.281, 39.201], [.421, 2.244, .211], lime, relief);
    // Recessed cedar leaves, pierced transoms and narrow illuminated
    // gaps beside the stiles, all behind the last pair of arches.
    const x = sign*.524;
    m.box([x, 1.699, 40.449], [.524, 1.576, .235], wood, cedar);
    m.box([x, 1.863, 40.198], [.361, .487, .027], shadow, screen);
    for (const dx of [-.361, 0, .361])
      m.box([x+dx, 1.86, 40.128], [.036, .53, .054], wood, cedar);
    for (const y of [.27, 1.379, 2.335])
      m.box([x, y, 40.124], [.479, .048, .063], wood, cedar);
    m.box([x, .818, 40.189], [.312, .423, .038], shadow, cedar);
    m.box([sign*.117, .836, 40.152], [.033, .697, .081], shadow, screen);
  }
  m.box([0, 5.893, 39.31], [2.032, 1.143, .34], clay, plaster);
  m.box([0, 5.012, 36.372], [1.6, .162, 2.946], wood, cedar,{ bottom: true });
  m.cylinder([0, .14, 39.14], [0, 2.01, 39.14], .104, .081, 16, lime, marble);
  for (const x of [-1.083, 0, 1.083]) windowBay(m, x, 5.245, 33.97, .345, .744);
  m.box([0, 7.008, 32], [12.15, .25, 2.47], wood, cedar,{ bottom: true });
}

function battlement(m: MeshBuilder, x: number, y: number, z: number, width: number, spacing: number) {
  m.box([x, y-.098, z], [width*.5, .104, .226], clay, merlon,{ bottom: true });
  m.box([x, y-.227, z], [width*.5+.055, .04, .294], lime, moulding,{ bottom: true });
  const count = Math.floor(width/spacing);
  for (let i = 0; i < count; i++) {
    const cx = x + (i+.5-count*.5)*spacing;
    for (let j = 0; j < 3; j++) {
      const r = (.377-.119*j)*spacing;
      m.box([cx, y+(.171+j*.324)*spacing, z], [r, .173*spacing, .16], clay, merlon);
    }
  }
}

function skyline(m: MeshBuilder) {
  // Comares tower, with small paired lights and the construction holes
  // left in the rammed earth. Its footprint is behind the gallery.
  m.box([0, 8.173, 54.55], [11.34, 8.173, 6.9], clay, earth);
  battlement(m, 0, 16.56, 47.775, 22.74, .513);
  for (const s of [-1, 1]) windowBay(m, s*.353, 14.821, 47.6, .261, .751);
  m.box([0, 15.94, 47.58], [.899, .063, .12], wood, cedar,{ bottom: true });
  m.box([0, 16.017, 47.578], [.936, .072, .162], clay, merlon,{ bottom: true });
  // A narrow slit on the left and a timber lintel over the wider right
  // opening flank the paired arches. Putlog holes survive in patches.
  m.box([-7.721, 15.535, 47.62], [.116, .383, .044], shadow, screen);
  m.box([7.614, 15.488, 47.62], [.339, .504, .046], shadow, screen);
  m.box([7.614, 16.02, 47.537], [.614, .068, .164], wood, cedar,{ bottom: true });
  const random = rng(1547);
  for (let j = 0; j < 2; j++) {
    for (let i = -6; i <= 6; i++) {
      if (i===0 || random()<.24) continue;
      const x = i*1.69+random()*.16;
      const y = 14.592+j*1.31+random()*.095;
      m.box([x, y, 47.624], [.056, .053+random()*.064, .045], shadow, cedar);
    }
  }
  m.box([0, 8.491, 36], [11.74, 1.612, 2.419], clay, plaster);
  battlement(m, 0, 10.312, 33.695, 23.43, .308);
  for (const s of [-1, 1]) {
    m.box([s*12.451, 9.035, 35.777], [1.84, 2.417, 3.05], clay, earth);
    battlement(m, s*12.451, 11.659, 32.82, 3.72, .335);
    windowBay(m, s*12.451, 9.587+s*.033, 32.676, .314, .716);
  }
}

function eaves(m: MeshBuilder) {
  const random = rng(1937);
  // Carved fascia, exposed rafter tails, sloping bedding and overlapping
  // half-round terracotta courses, each with a lip at its lower edge.
  m.box([0, 6.973, 29.392], [11.989, .218, .593], wood, cedar,{ bottom: true });
  for (const y of [6.753, 6.793, 7.051, 7.124])
    m.box([0, y, 28.788], [11.988, .026, .064], y<7 ? wood : clay, cedar,{ bottom: true });
  for (let j = -58; j <= 58; j++) {
    const x = j*.204;
    m.box([x, 6.856, 29.102], [.056, .164, .426], wood, cedar,{ bottom: true });
    m.box([x, 6.844, 28.66], [.047, .096, .019], clay, moulding,{ bottom: true });
    m.box([x, 6.762, 28.972], [.041, .13, .198], wood, cedar,{ bottom: true });
  }
  m.face([12, 7.137, 28.64], [-12, 7.137, 28.64], [-12, 8.777, 32.24], [12, 8.777, 32.24], wood, roof);
  m.box([0, 7.94, 32.855], [11.89, .816, .719], clay, roof);
  for (let i = -58; i <= 58; i++) {
    const x = i*.204;
    for (let j = 0; j < 8; j++) {
      const col = scale(clay, .72+random()*.234);
      const tile = (u: number, v: number): V3 => {
        const t = .45*j+.49*v;
        const rad = .101-.021*v;
        return [x+rad*Math.cos(Math.PI*u), 7.149+.4556*t+rad*Math.sin(Math.PI*u), 28.619+t];
      };
      m.patch(8, 1, tile, col, roof);
      for (let k = 0; k < 8; k++) {
        const lip = (u: number): V3 => {
          const p = tile(u, 0);
          return [x+(p[0]-x)*.74, p[1]-.027, p[2]];
        };
        m.face(tile(k/8, 0), tile((k+1)/8, 0), lip((k+1)/8), lip(k/8), clay, roof);
      }
    }
  }
}

function wings(m: MeshBuilder) {
  for (const s of [-1, 1]) {
    m.box([s*12.67, 3.64, 16], [.879, 3.6, 18.21], lime, plaster);
    m.box([s*12.155, 6.977, 14], [1.221, .24, 15.55], wood, cedar,{ bottom: true });
    m.box([s*12.155, 7.245, 14], [1.26, .102, 15.55], clay, roof);
    for (let j = 0; j < 129; j++) {
      const z = 29.356-.216*j;
      m.box([s*11.32, 6.937, z], [.55, .193, .058], wood, cedar,{ bottom: true });
      m.cylinder([s*10.814, 7.33, z], [s*12.4, 8.136, z], .109, .103, 8, clay, roof,{ cap: true });
    }
    for (const z of [26.706, 21.381, 17.129, 12.98, 8.174]) {
      m.box([s*11.763, 3.364, z], [.115, 3.28, .183], clay, plaster);
      for (const side of [-1, 1]) {
        const z0 = z+side*.917;
        m.box([s*11.732, 5.404, z0], [.071, .769, .515], shadow, screen);
        for (const y of [4.59, 6.155])
          m.box([s*11.579, y, z0], [.17, .067, .613], wood, cedar,{ bottom: true });
      }
    }
  }
}

export const poolWidth = 8.9, poolEnd = 25.83;
function garden(m: MeshBuilder) {
  const random = rng(4511);
  m.box([0, .069, 33.904], [12, .071, 8.074], ivory, stone);
  m.box([0, .044, 25.794], [11.984, .046, .082], lime, stone);
  for (const sign of [-1, 1]) {
    m.box([sign*(poolWidth*.5+4), .068, 12.8], [4, .07, 13.01], ivory, stone);
    m.box([sign*(poolWidth*.5+.1), .047, 12.818], [.147, .049, 12.99], lime, stone);
    // Clipped evergreen crown. Small variations along the inner face break
    // the straight edge and individual leaves catch highlights at its rim.
    const green: RGB = [.215, .337, .113];
    const top = (z: number) => 1.069+.025*Math.sin(z*2.04+sign)+.018*Math.sin(z*4.9);
    const edge = (z: number) => 4.943+.034*Math.sin(z*1.535+sign)+.009*Math.cos(z*7.743);
    m.box([sign*5.758, .567, 12.475], [.783, .428, 12.475], green, myrtle);
    m.patch(363, 26,(u, v)=>{
      const z = u*24.95;
      const end = Math.max(0, v-.89);
      return [sign*(edge(z)+end*end*8+.021*Math.cos(173*u+23*v)*Math.sin(121*u-41*v)), .14+(top(z)-.14)*v+.013*Math.sin(193*u+37*v), z];
    }, green, myrtle,{flip: sign < 0});
    // The eye stays below the clipped crown. Preserve every point on
    // the visible rim, with fewer subdivisions behind it across the top.
    m.patch(363, 3,(u, v)=>{
      const z = u*24.95;
      return [sign*(edge(z)+.104+v*1.43), top(z)+.022*Math.cos(191*u+37*v), z];
    }, green, myrtle,{flip: sign < 0});
    for (let i = 0; i < 14600; i++) {
      const z = 7+random()*17.95, h = random();
      const x = edge(z)-.051+random()*.109 + (h>.922 ? .058 : 0);
      const y = top(z)-h*h*.944 + random()*.091;
      const col = scale(green, .57+random()*.918);
      const n: V3 = [-.71*sign, .315+.296*random(), random()-.5];
      const leaf = (dx: number, dy: number, dz: number) => m.vert([sign*(x+dx), y+dy, z+dz], n, col, myrtle);
      m.tri(leaf(0, -.02, 0), leaf(.02, .029, random()*.111-.049), leaf(-.02, .007, .048));
    }
  }
}

export function buildCourt() {
  const m = new MeshBuilder();
  garden(m);
  arcade(m);
  eaves(m);
  wings(m);
  hall(m);
  skyline(m);
  return { vertices: new Float32Array(m.v), indices: new Uint32Array(m.i) };
}
