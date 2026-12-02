// Viewpoint candidates for the docked companion lift. Every value is a plain
// number so the table ports 1:1 into the live TypeScript scene:
//   shaft    world x/z of the lift (cabin centre); baseY = ground there
//   psiRef   view yaw (deg, 0 = north/-Z, 90 = east/+X) at dock yaw 0;
//            lift heading = -psiRef - 0.58 rad (anchor rotY) so the docked
//            lens looks along psiRef
//   keys     scroll s in [0, 1] -> cabin floor y (m), view yaw psi (deg),
//            tilt (deg, + looks up; live dock pitch = -tilt) and vfov (deg);
//            monotone-cubic interpolated
//   cascade  sun-shadow cascade-0 centre/radius covering this vista
//            (null keeps the default ring cascade: centre (0, 8, 12), r 128)
// Docked camera (live controller formula): anchor-local point
//   (sin(yaw)cos(p)*dist, h + sin(p)*dist, cos(yaw)cos(p)*dist) looking at
//   (0, h, 0), dist 1.7, h 1.38, yaw = rad(psiRef - psi), p = -rad(tilt).
// Composition rules every candidate obeys (docked 240x256 slot): the head,
// torso and laptop hide the centre and lower-left, so the vista lives in the
// top band and the flanks; tilt + vfov/2 <= 24 keeps the cabin roof out of
// frame; psiRef - psi stays inside [-3, 22] deg so the rear mast never shows.
// Golden hour (sun yaw -40, elevation 7) lights only the outer facade from
// west through north; the inner bowl sits in the intact north wall's shadow.
import { MULLIONS_OPEN } from './elevator.mjs';

export const DOCK = { dist: 1.7, height: 1.38, aspect: 240 / 256 };

export const VIEWPOINTS = [
  {
    id: 'A', key: 'rim', name: 'Grand Rim Panorama', short: 'Grand Rim',
    shaft: { x: 60, z: -200 }, psiRef: 200,
    keys: {
      y: [[0, 15], [0.45, 40], [1, 58]],
      psi: [[0, 200], [1, 198]],
      tilt: [[0, 6], [0.5, 1], [1, -8]],
      fov: [[0, 32], [1, 34]],
    },
    cascade: { center: [20, 8, -110], radius: 130 },
    en: 'Hovering 15 m over the northern piazza, the sunlit four-storey arcades of the intact ring sweep across the frame under a cumulus sky; past the 48 m attic cornice the shadowed bowl, the Arch of Constantine and the Palatine pines open toward the hills.',
    ko: '북쪽 광장 15m 상공에서 햇살 받은 4층 아케이드가 적운 하늘 아래 화면을 가로지르고, 48m 아틱 코니스를 넘으면 그늘진 원형 객석과 콘스탄티누스 개선문, 팔라티노 언덕의 우산소나무가 구릉까지 펼쳐집니다.',
  },
  {
    id: 'B', key: 'sunbeam', name: 'Inner Bowl Sunbeam Diagonal', short: 'Sunbeam Diagonal',
    shaft: { x: 35, z: 20 }, psiRef: -58,
    keys: {
      y: [[0, 15], [0.5, 34], [1, 52]],
      psi: [[0, -58], [1, -61]],
      tilt: [[0, 9], [0.6, 5], [1, 0]],
      fov: [[0, 30], [1, 34]],
    },
    cascade: null,
    en: 'From the podium of the eastern cavea the lens cuts diagonally across the tiers toward the backlit northern crown, sun shafts slanting through its arcades under towering cumulus; the climb crests the rim as the low sun breaks out on the right.',
    ko: '동쪽 관람석 포디움에서 층층 객석을 대각선으로 가로질러 역광의 북쪽 왕관 벽을 바라봅니다. 아케이드 사이로 햇살이 비스듬히 쏟아지고 거대한 적운이 솟아 있으며, 림을 넘는 순간 오른쪽에서 낮은 해가 터져 나옵니다.',
  },
  {
    id: 'C', key: 'portal', name: 'Monumental Arch Portal Reveal', short: 'Arch Portal',
    shaft: { x: -140.4, z: 75.7 }, psiRef: 160,
    keys: {
      y: [[0, 4], [0.2, 9], [0.5, 25], [1, 34]],
      psi: [[0, 160], [1, 160]],
      tilt: [[0, 1], [0.3, 1], [0.6, -3], [1, -4]],
      fov: [[0, 28], [1, 32]],
    },
    cascade: { center: [-125, 8, 100], radius: 110 },
    en: 'Forty-five metres up the via, the sunlit travertine of the Arch of Constantine frames the head in its central fornix like a film poster; the lift climbs past the keystone, the statues and the inscription attic to an open belvedere over the pine avenue.',
    ko: '45m 떨어진 길 위에서 햇살 받은 콘스탄티누스 개선문의 중앙 아치가 영화 포스터처럼 머리를 감싸고, 키스톤과 조각상, 명문 아틱을 지나 소나무 가로수길 위 전망대로 오릅니다.',
  },
  {
    id: 'D', key: 'facade', name: 'Exterior Facade Cantilever', short: 'Facade Cantilever',
    shaft: { x: -200, z: -54 }, psiRef: 106,
    keys: {
      y: [[0, 10], [0.5, 32], [1, 58]],
      psi: [[0, 104], [1, 108]],
      tilt: [[0, 6], [0.5, 2], [1, -6]],
      fov: [[0, 36], [1, 38]],
    },
    cascade: { center: [-130, 10, -20], radius: 125 },
    en: 'West of the ring, clear of the Temple of Venus and Roma, the golden four-storey facade curves across the upper frame with the broken southern edge glowing on the right; the lift soars past the upper arcades and the attic to look over the bowl to the eastern hills.',
    ko: '베누스와 로마 신전을 비켜난 서쪽에서 황금빛 4층 외벽이 화면 위쪽을 휘감고 오른쪽에는 무너진 남쪽 단면이 빛납니다. 상층 아케이드와 아틱을 지나 솟아오르면 원형 객석 너머 동쪽 구릉이 보입니다.',
  },
  {
    id: 'E', key: 'crown', name: 'Sky-Crown High Belvedere', short: 'Sky-Crown',
    shaft: { x: -130, z: -20 }, psiRef: -58,
    keys: {
      y: [[0, 21], [0.5, 34], [1, 46]],
      psi: [[0, -58], [1, -62]],
      tilt: [[0, 6], [0.6, 1], [1, -5]],
      fov: [[0, 36], [1, 40]],
    },
    cascade: { center: [-180, 8, -90], radius: 130 },
    en: 'Already 21 m up on the Velia, a wide lens tilts into sunset cumulus and god rays over the Temple of Venus and Roma and the Forum; the climb ends in a golden aerial over the city.',
    ko: '벨리아 언덕 21m 높이에서 넓은 렌즈로 베누스와 로마 신전, 포로 로마노 위 노을 적운과 빛내림을 올려다보고, 도시 위 황금빛 항공 피날레로 끝납니다.',
  },
];

// Fritsch-Carlson monotone cubic through [[s, v], ...] (no overshoot, so the
// cabin never dips while scrolling one way).
export function curve(keys, s) {
  const n = keys.length;
  if (n === 1 || s <= keys[0][0]) return keys[0][1];
  if (s >= keys[n - 1][0]) return keys[n - 1][1];
  const d = []; const m = new Array(n);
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

export function sample(vp, s) {
  return { y: curve(vp.keys.y, s), psi: curve(vp.keys.psi, s), tilt: curve(vp.keys.tilt, s), fov: curve(vp.keys.fov, s) };
}

export function liftDef(vp) {
  const ys = vp.keys.y.map((k) => k[1]);
  const y0 = Math.min(...ys), y1 = Math.max(...ys);
  return {
    id: vp.id, x: vp.shaft.x, z: vp.shaft.z,
    heading: -(vp.psiRef * Math.PI) / 180 - 0.58,
    levels: [y0, (y0 + y1) / 2, y1], top: y1 + 6,
    mullions: vp.mullions || MULLIONS_OPEN, cascade: vp.cascade,
  };
}
