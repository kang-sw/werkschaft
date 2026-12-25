import { createNoise2D } from './math-utils.ts';

const noise = createNoise2D(28162);
const square = (x: number) => x * x;
const bell = (x: number) => Math.exp(-square(x));

// A snow dome with glacial cirques eroded into the near face. The glacier
// heads stop below the divide, keeping the skyline smooth even where the
// ravines steepen. The second, more distant divide sits beyond the saddle.
function elevation(x: number, z: number) {
  const u = x - .18 * (z - 8600) + 235 * noise(x / 854, z / 1410) + 87 * noise(x / 286, z / 554);
  const front = 8620 + 420 * Math.sin(x / 1530) + 250 * noise(x / 960, z / 1570);
  const v = z - front;
  const dome = 372 * bell((x + 2190) / 2140) + 157 * bell((x + 4300) / 2540)
    + 126 * bell((x - 260) / 1240) + 114 * bell((x + 6740) / 920);
  const shoulder = 69 + 67 * bell((x - 3610) / 1440) + 89 * bell((x - 6400) / 1250);
  const crest = Math.max(dome, shoulder) + 65 * noise(x / 981, z / 760);
  const divide = crest * bell(v / 1720);
  const rear = (133 + 162 * bell((x - 3410) / 2000) + 99 * bell((x - 6580) / 2540)
    + 83 * noise(x / 1080, z / 1010)) * bell((z - 12820) / 1840);
  let a = u / 608, b = z / 1650, r = 0, weight = 1;
  for (let i = 0; i < 6; i++) {
    const rib = 1 - Math.abs(2 * noise(a, b) - 1);
    r += weight * (rib * rib - .45);
    weight *= .49;
    [a, b] = [1.95 * a + .65 * b + 7.1, 1.95 * b - .65 * a + 4.5];
  }
  const wall = bell((v + 980) / 636);
  const ravine = square(noise(u / 367, z / 1880)) * wall;
  const fan = noise(u / 681, z / 1400);
  const apron = (69 + 68 * fan) * bell((v + 2160) / 910) * (.48 + fan + .15 * r);
  const spurs = 53 * bell((v + 2860) / 611) * (noise(u / 748, z / 640) + .43 * r);
  const shore = 5000 + 910 * noise(x / 1730, z / 1360) - 490 * Math.cos(x / 1140);
  const toe = Math.max(-1, Math.min(1, (z - shore) / 690));
  const main = divide * (1 + (.038 + .27 * wall) * r - .51 * ravine);
  return Math.max(main + apron + spurs, rear * (1 + .115 * r)) * Math.min(1, Math.max(0, toe + .58)) + 9 * toe + 21 * Math.min(0, toe);
}

export function buildShore() {
  // 12 m across the face, around a pixel in the nearest foothills.
  const nx = 2240, nz = 592, stride = nx + 1;
  const vertices = new Float32Array(stride * (nz + 1) * 6);
  const indices = new Uint32Array(nx * nz * 6);
  for (let j = 0; j <= nz; j++) {
    const z = 3460 + 20 * j;
    for (let i = 0; i <= nx; i++) {
      const x = 12 * (i - nx / 2);
      const k = (j * stride + i) * 6;
      vertices[k] = x;
      vertices[k + 1] = elevation(x, z);
      vertices[k + 2] = z;
    }
  }
  let n = 0;
  for (let j = 0; j <= nz; j++) for (let i = 0; i <= nx; i++) {
    const p = j * stride + i, k = p * 6 + 1;
    const dx = (vertices[i ? k - 6 : k]! - vertices[i === nx ? k : k + 6]!) / 24;
    const dz = (vertices[j ? k - 6 * stride : k]! - vertices[j === nz ? k : k + 6 * stride]!) / 40;
    const inv = 1 / Math.sqrt(1 + dx * dx + dz * dz);
    vertices[k + 2] = dx * inv;
    vertices[k + 3] = inv;
    vertices[k + 4] = dz * inv;
    if (i && j) {
      indices[n++] = p - stride - 1; indices[n++] = p - 1; indices[n++] = p;
      indices[n++] = p; indices[n++] = p - stride; indices[n++] = p - stride - 1;
    }
  }
  return { vertices, indices };
}
