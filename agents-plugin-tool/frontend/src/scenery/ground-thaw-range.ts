import { createNoise2D } from './math-utils.ts';

const noise = createNoise2D(28162);
const square = (x: number) => x * x;
const bell = (x: number) => Math.exp(-square(x));

// Glaciated massif above an apron of deposit fans. Distort both horizontal
// axes before cutting the snow gullies so they descend with the same folds.
function elevation(x: number, z: number) {
  const bend = 420 * noise(x / 920, z / 1350) + 105 * noise(x / 330, z / 520);
  const u = x + bend - .22 * z;
  const v = z + 550 * noise(x / 1150, z / 1950);
  const line = 9160 + 640 * Math.sin(x / 1380) + 270 * Math.sin(x / 620);
  const crest = 276 + 483 * bell((x + 3100) / 2110) + 255 * bell((x - 3150) / 1780)
    + 230 * bell((x - 7200) / 1500) + 195 * bell((x + 7900) / 1180);
  const mass = crest * bell((v - line) / 1780);
  const rear = (340 + 420 * noise(x * .0008, v * .0007)) * bell((v - 12800) / 1470);
  let a = u / 790, b = v / 1430, r = 0, weight = 1;
  for (let i = 0; i < 7; i++) {
    const rib = 1 - Math.abs(2 * noise(a, b) - 1);
    r += weight * (rib * rib - .45);
    weight *= .53;
    [a, b] = [1.86 * a + .87 * b + 7.1, 1.86 * b - .87 * a + 4.5];
  }
  const apron = 142 * bell((v - 6650) / 721) * (.38 + noise(x / 1070, z / 600));
  const h = Math.max(mass, rear, apron);
  const shore = 4610 + 1300 * noise(x / 2280, z / 1740) - 470 * Math.cos(x / 1000);
  const toe = Math.max(-1, Math.min(1, (z - shore) / 610));
  return h * (.77 + .265 * r) + toe * (19 + 27 * r) + 28 * Math.min(0, toe);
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
