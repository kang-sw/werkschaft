import { hostColor } from "./host-colors.ts";
import type { HostColors } from "./host-colors.ts";
import { memberKey } from "./ui-strings.ts";

// Deterministic 2-axis session avatar: colour follows the PC (host_id), while
// silhouette x frame style x motif follow the session identity. Geometry is
// the owner-approved 36x36 preview set (10 silhouettes x 2 styles x 24 motifs).
const SVG_NS = "http://www.w3.org/2000/svg";

export const avatarShapes = ["circle", "squircle", "hexagon", "diamond", "shield", "arch", "ticket", "scallop", "octagon", "teardrop"] as const;
export const avatarStyles = ["solid", "ring"] as const;
export const avatarMotifs = ["flower", "wrench", "bolt", "compass", "rocket", "key", "leaf", "anchor", "star", "crown", "flame", "hourglass",
  "umbrella", "paper-plane", "gem", "moon", "bell", "mug", "butterfly", "sprout", "gear", "eye", "paw", "flag"] as const;
export type AvatarShape = typeof avatarShapes[number];
export type AvatarStyle = typeof avatarStyles[number];
export type AvatarMotif = typeof avatarMotifs[number];
export interface SessionAvatarSpec { shape: AvatarShape; style: AvatarStyle; motif: AvatarMotif; color: string }
export interface SessionAvatarInput { hostId?: string; sessionReplyId?: string; convId?: string; colors?: HostColors }

function fnv1a(text: string): number {
  let hash = 2166136261;
  for (let i = 0; i < text.length; i++) hash = Math.imul(hash ^ text.charCodeAt(i), 16777619);
  return hash >>> 0;
}

// Murmur3 fmix32 avalanche: FNV-1a's low bits are weakly mixed, so without it
// the modulo decode below would leave most (shape, style, motif) tuples unreachable.
function fmix32(value: number): number {
  let h = value >>> 0;
  h ^= h >>> 16; h = Math.imul(h, 0x85ebca6b); h ^= h >>> 13; h = Math.imul(h, 0xc2b2ae35); h ^= h >>> 16;
  return h >>> 0;
}

/** Canonical session identity; falls back when a component is absent. */
export function sessionAvatarKey(input: SessionAvatarInput): string {
  if (input.hostId && input.sessionReplyId) return memberKey({ host_id: input.hostId, session_reply_id: input.sessionReplyId });
  return input.sessionReplyId || input.convId || input.hostId || "";
}

export function sessionAvatarSpec(input: SessionAvatarInput): SessionAvatarSpec {
  // One mixed hash decoded mixed-radix, so all 480 tuples are reachable and uniform.
  const combo = fmix32(fnv1a(sessionAvatarKey(input))) % (avatarShapes.length * avatarStyles.length * avatarMotifs.length);
  return {
    shape: avatarShapes[combo % avatarShapes.length]!,
    style: avatarStyles[Math.floor(combo / avatarShapes.length) % avatarStyles.length]!,
    motif: avatarMotifs[Math.floor(combo / (avatarShapes.length * avatarStyles.length))]!,
    color: input.hostId ? hostColor(input.hostId, input.colors) : "var(--wb-muted-fg)",
  };
}

// ---- geometry -------------------------------------------------------------

type Point = [number, number];
const f2 = (n: number) => n.toFixed(2);

function roundedPolygonPath(pts: Point[], radius: number): string {
  const n = pts.length;
  let d = "";
  for (let i = 0; i < n; i++) {
    const prev = pts[(i - 1 + n) % n]!, curr = pts[i]!, next = pts[(i + 1) % n]!;
    const v1x = prev[0] - curr[0], v1y = prev[1] - curr[1], v2x = next[0] - curr[0], v2y = next[1] - curr[1];
    const len1 = Math.hypot(v1x, v1y), len2 = Math.hypot(v2x, v2y);
    const r = Math.min(radius, len1 * 0.4, len2 * 0.4);
    d += `${i === 0 ? "M" : "L"}${f2(curr[0] + (v1x / len1) * r)},${f2(curr[1] + (v1y / len1) * r)} `;
    d += `Q${f2(curr[0])},${f2(curr[1])} ${f2(curr[0] + (v2x / len2) * r)},${f2(curr[1] + (v2y / len2) * r)} `;
  }
  return d + "Z";
}

function scallopPath(cx: number, cy: number, rOuter: number, rInner: number, lobes: number): string {
  const steps = lobes * 2;
  const pts: Point[] = [];
  for (let i = 0; i < steps; i++) {
    const angle = (i * Math.PI) / lobes - Math.PI / 2, r = i % 2 === 0 ? rOuter : rInner;
    pts.push([cx + Math.cos(angle) * r, cy + Math.sin(angle) * r]);
  }
  let d = "";
  for (let i = 0; i < steps; i++) {
    const curr = pts[i]!, next = pts[(i + 1) % steps]!;
    if (i === 0) { const prev = pts[steps - 1]!; d += `M${f2((prev[0] + curr[0]) / 2)},${f2((prev[1] + curr[1]) / 2)} `; }
    d += `Q${f2(curr[0])},${f2(curr[1])} ${f2((curr[0] + next[0]) / 2)},${f2((curr[1] + next[1]) / 2)} `;
  }
  return d + "Z";
}

const hexPts: Point[] = Array.from({ length: 6 }, (_, i) => {
  const a = (i * Math.PI) / 3 - Math.PI / 2;
  return [18 + 15.8 * Math.cos(a), 18 + 15.8 * Math.sin(a)];
});
const diamondPts: Point[] = [[18, 1.8], [34.2, 18], [18, 34.2], [1.8, 18]];
const octPts: Point[] = [[11.8, 2.5], [24.2, 2.5], [33.5, 11.8], [33.5, 24.2], [24.2, 33.5], [11.8, 33.5], [2.5, 24.2], [2.5, 11.8]];

const shapeMarkup: Record<AvatarShape, (attrs: string) => string> = {
  circle: (a) => `<circle cx="18" cy="18" r="15.5" ${a}/>`,
  squircle: (a) => `<rect x="3" y="3" width="30" height="30" rx="8.8" ry="8.8" ${a}/>`,
  hexagon: (a) => `<path d="${roundedPolygonPath(hexPts, 2.5)}" ${a}/>`,
  diamond: (a) => `<path d="${roundedPolygonPath(diamondPts, 4.2)}" ${a}/>`,
  shield: (a) => `<path d="M18,2.6 C23.2,2.6 28.4,4.0 30.8,5.1 C31.7,5.5 32.2,6.3 32.2,7.3 L32.2,16.5 C32.2,24.8 25.8,30.7 19.3,33.3 C18.5,33.6 17.5,33.6 16.7,33.3 C10.2,30.7 3.8,24.8 3.8,16.5 L3.8,7.3 C3.8,6.3 4.3,5.5 5.2,5.1 C7.6,4.0 12.8,2.6 18,2.6 Z" ${a}/>`,
  arch: (a) => `<path d="M4.2,17.2 A13.8,13.8 0 0,1 31.8,17.2 L31.8,29.2 Q31.8,33 28.0,33 L8.0,33 Q4.2,33 4.2,29.2 Z" ${a}/>`,
  ticket: (a) => `<path d="M7.5,4.8 L28.5,4.8 Q33,4.8 33,9.3 L33,14.2 A3.8,3.8 0 0,0 33,21.8 L33,26.7 Q33,31.2 28.5,31.2 L7.5,31.2 Q3,31.2 3,26.7 L3,21.8 A3.8,3.8 0 0,0 3,14.2 L3,9.3 Q3,4.8 7.5,4.8 Z" ${a}/>`,
  scallop: (a) => `<path d="${scallopPath(18, 18, 16.1, 13.6, 8)}" ${a}/>`,
  octagon: (a) => `<path d="${roundedPolygonPath(octPts, 2.0)}" ${a}/>`,
  teardrop: (a) => `<path d="M18,2.5 A12.6,12.6 0 0,1 30.6,15.1 C30.6,22.2 24.4,28.8 19.3,33.0 C18.5,33.6 17.5,33.6 16.7,33.0 C11.6,28.8 5.4,22.2 5.4,15.1 A12.6,12.6 0 0,1 18,2.5 Z" ${a}/>`,
};

function polar(cx: number, cy: number, r: number, deg: number): Point {
  const a = (deg * Math.PI) / 180;
  return [cx + r * Math.cos(a), cy + r * Math.sin(a)];
}
function starPath(cx: number, cy: number, rOuter: number, rInner: number, points: number, startDeg: number): string {
  let d = "";
  for (let i = 0; i < points * 2; i++) {
    const [x, y] = polar(cx, cy, i % 2 === 0 ? rOuter : rInner, startDeg + (i * 180) / points);
    d += `${i === 0 ? "M" : "L"}${f2(x)},${f2(y)} `;
  }
  return d + "Z";
}
function gearPath(cx: number, cy: number): string {
  const teeth = 8, rOut = 7.2, rRoot = 5.1;
  let d = "";
  for (let i = 0; i < teeth; i++) {
    const base = i * (360 / teeth) - 90;
    const pts = [polar(cx, cy, rRoot, base - 14), polar(cx, cy, rOut, base - 8), polar(cx, cy, rOut, base + 8), polar(cx, cy, rRoot, base + 14)];
    d += pts.map(([x, y], j) => `${i === 0 && j === 0 ? "M" : "L"}${f2(x)},${f2(y)} `).join("");
  }
  return `${d}Z M${cx + 2.3},${cy} A2.3,2.3 0 1,0 ${cx - 2.3},${cy} A2.3,2.3 0 1,0 ${cx + 2.3},${cy} Z`;
}

// Motifs live in a 16x16 box. `c` is the ink colour, `cut` the cutout colour.
const motifMarkup: Record<AvatarMotif, (c: string, cut: string) => string> = {
  flower: (c, cut) => Array.from({ length: 5 }, (_, i) => {
    const [px, py] = polar(8, 8, 3.85, -90 + i * 72);
    return `<circle cx="${f2(px)}" cy="${f2(py)}" r="2.85" fill="${c}"/>`;
  }).join("") + `<circle cx="8" cy="8" r="2.1" fill="${cut}"/>`,
  wrench: (c) => `<path d="M14.1,4.8 C14.4,6.4 13.6,8.0 12.1,8.7 C11.4,9.0 10.6,9.0 9.9,8.7 L5.6,13.0 C4.8,13.8 3.6,13.8 2.9,13.0 C2.2,12.3 2.2,11.1 2.9,10.3 L7.2,6.0 C6.9,5.3 7.0,4.5 7.3,3.8 C8.0,2.3 9.7,1.5 11.3,1.9 L9.4,3.8 L10.3,5.6 L12.1,6.5 L14.1,4.8 Z" fill="${c}"/>`,
  bolt: (c) => `<path d="M9.4,1.2 L3.1,8.9 L7.6,8.9 L6.4,14.8 L12.9,7.0 L8.3,7.0 Z" fill="${c}" stroke="${c}" stroke-width="0.6" stroke-linejoin="round"/>`,
  compass: (c, cut) => `<path d="M8,0.9 L10.1,5.9 L15.1,8 L10.1,10.1 L8,15.1 L5.9,10.1 L0.9,8 L5.9,5.9 Z" fill="${c}"/><circle cx="8" cy="8" r="1.75" fill="${cut}"/>`,
  rocket: (c, cut) => `<path d="M8,1.1 C10.6,3.2 11.4,6.4 11.1,9.7 L13.4,11.6 L12.6,13.4 L10.1,12.2 L9.3,13.2 L6.7,13.2 L5.9,12.2 L3.4,13.4 L2.6,11.6 L4.9,9.7 C4.6,6.4 5.4,3.2 8,1.1 Z" fill="${c}"/><circle cx="8" cy="6.6" r="1.55" fill="${cut}"/><path d="M6.8,13.8 L8,15.6 L9.2,13.8 Z" fill="${c}"/>`,
  key: (c) => `<path fill-rule="evenodd" d="M4.8,3.6 A4.1,4.1 0 1,0 8.6,9.5 L14.8,9.5 L14.8,12.7 L12.7,12.7 L12.7,11.0 L11.1,11.0 L11.1,12.7 L9.1,12.7 L9.1,9.5 L8.6,9.5 A4.1,4.1 0 0,0 4.8,3.6 Z M4.8,6.1 A1.65,1.65 0 1,1 4.8,9.4 A1.65,1.65 0 1,1 4.8,6.1 Z" fill="${c}"/>`,
  leaf: (c, cut) => `<path d="M13.8,2.2 C8.2,2.1 3.7,5.2 3.5,10.6 C3.4,11.5 3.6,12.2 4.0,12.9 L2.2,14.5 L3.3,15.5 L5.0,13.8 C5.7,14.1 6.5,14.2 7.4,14.1 C12.0,13.6 14.1,8.8 13.8,2.2 Z" fill="${c}"/><path d="M5.2,11.8 Q8.2,8.4 11.4,4.8" fill="none" stroke="${cut}" stroke-width="1.35" stroke-linecap="round"/>`,
  anchor: (c) => `<circle cx="8" cy="3.1" r="1.8" fill="none" stroke="${c}" stroke-width="1.5"/><line x1="8" y1="4.9" x2="8" y2="13.9" stroke="${c}" stroke-width="1.7" stroke-linecap="round"/><line x1="5.0" y1="7.2" x2="11.0" y2="7.2" stroke="${c}" stroke-width="1.6" stroke-linecap="round"/><path d="M2.6,10.2 C2.9,13.0 5.3,14.4 8,14.4 C10.7,14.4 13.1,13.0 13.4,10.2" fill="none" stroke="${c}" stroke-width="1.7" stroke-linecap="round"/><path d="M1.4,10.8 L2.9,8.7 L4.4,10.7 Z M11.6,10.7 L13.1,8.7 L14.6,10.8 Z" fill="${c}"/>`,
  star: (c) => `<path d="${starPath(8, 8.3, 6.8, 2.95, 5, -90)}" fill="${c}" stroke="${c}" stroke-width="0.7" stroke-linejoin="round"/>`,
  crown: (c) => `<path d="M2.0,12.2 L1.6,5.4 L5.2,8.4 L8.0,3.2 L10.8,8.4 L14.4,5.4 L14.0,12.2 Z" fill="${c}" stroke="${c}" stroke-width="0.7" stroke-linejoin="round"/><rect x="2.2" y="13.2" width="11.6" height="1.6" rx="0.8" fill="${c}"/><circle cx="8" cy="2.6" r="1.0" fill="${c}"/><circle cx="1.6" cy="4.7" r="0.9" fill="${c}"/><circle cx="14.4" cy="4.7" r="0.9" fill="${c}"/>`,
  flame: (c, cut) => `<path d="M8.6,1.2 C9.0,3.8 11.7,5.2 12.6,8.0 C13.5,11.0 11.6,14.6 8.0,14.6 C4.4,14.6 2.5,11.4 3.4,8.2 C3.9,6.4 5.1,5.3 5.7,4.2 C5.8,5.6 6.7,6.3 7.2,6.5 C6.9,4.5 7.4,2.6 8.6,1.2 Z" fill="${c}"/><path d="M8.0,9.0 C9.2,10.2 9.8,11.4 9.3,12.6 C8.9,13.4 7.1,13.4 6.7,12.5 C6.2,11.4 7.0,10.1 8.0,9.0 Z" fill="${cut}"/>`,
  hourglass: (c) => `<rect x="3.1" y="1.7" width="9.8" height="1.7" rx="0.8" fill="${c}"/><rect x="3.1" y="12.6" width="9.8" height="1.7" rx="0.8" fill="${c}"/><path fill-rule="evenodd" d="M4.2,3.4 L11.8,3.4 L11.8,5.3 C11.8,6.7 9.4,7.8 9.4,8.0 C9.4,8.2 11.8,9.3 11.8,10.7 L11.8,12.6 L4.2,12.6 L4.2,10.7 C4.2,9.3 6.6,8.2 6.6,8.0 C6.6,7.8 4.2,6.7 4.2,5.3 Z M5.7,4.7 L10.3,4.7 C10.3,5.6 8.9,6.6 8.0,7.1 C7.1,6.6 5.7,5.6 5.7,4.7 Z" fill="${c}"/>`,
  umbrella: (c) => `<path d="M8,1.5 L8,2.5 A6.6,6.3 0 0,1 14.5,8.6 C13.5,8.0 12.3,8.0 11.3,8.6 C10.2,7.9 9.1,7.9 8.0,8.6 C6.9,7.9 5.8,7.9 4.7,8.6 C3.7,8.0 2.5,8.0 1.5,8.6 A6.6,6.3 0 0,1 8,2.5" fill="${c}"/><path d="M8,8.1 L8,12.7 A1.6,1.6 0 0,0 11.2,12.7" fill="none" stroke="${c}" stroke-width="1.65" stroke-linecap="round"/>`,
  "paper-plane": (c, cut) => `<path d="M14.6,2.0 L1.5,7.3 L6.2,9.4 L12.4,4.4 L7.7,10.3 L11.9,13.6 Z" fill="${c}" stroke="${c}" stroke-width="0.6" stroke-linejoin="round"/><path d="M6.4,10.4 L6.4,13.9 L8.4,11.6 Z" fill="${c}"/><line x1="6.3" y1="9.6" x2="12.6" y2="4.2" stroke="${cut}" stroke-width="0.9"/>`,
  gem: (c, cut) => `<path d="M4.2,2.8 L11.8,2.8 L14.6,6.5 L8.0,14.2 L1.4,6.5 Z" fill="${c}" stroke="${c}" stroke-width="0.6" stroke-linejoin="round"/><path d="M1.8,6.5 L14.2,6.5 M5.0,2.9 L6.1,6.5 L8.0,13.8 L9.9,6.5 L11.0,2.9" fill="none" stroke="${cut}" stroke-width="0.95" stroke-linejoin="round"/>`,
  moon: (c) => `<path d="M10.7,2.1 A6.2,6.2 0 1,0 13.9,11.3 A5.1,5.1 0 0,1 10.7,2.1 Z" fill="${c}"/><path d="${starPath(12.3, 4.4, 2.0, 0.7, 4, -90)}" fill="${c}"/>`,
  bell: (c) => `<path d="M8,1.5 A0.9,0.9 0 0,1 8.9,2.4 L8.9,2.7 C11.1,3.1 12.5,5.0 12.5,7.6 L12.5,10.1 L14.0,11.8 L2.0,11.8 L3.5,10.1 L3.5,7.6 C3.5,5.0 4.9,3.1 7.1,2.7 L7.1,2.4 A0.9,0.9 0 0,1 8,1.5 Z" fill="${c}"/><path d="M6.2,12.6 A1.8,1.8 0 0,0 9.8,12.6 Z" fill="${c}"/>`,
  mug: (c) => `<path d="M2.4,5.7 L10.8,5.7 L10.8,10.7 C10.8,12.6 9.3,14.0 7.4,14.0 L5.8,14.0 C3.9,14.0 2.4,12.6 2.4,10.7 Z" fill="${c}"/><path d="M10.8,6.7 L12.3,6.7 C13.4,6.7 14.1,7.4 14.1,8.5 L14.1,9.3 C14.1,10.4 13.4,11.1 12.3,11.1 L10.8,11.1" fill="none" stroke="${c}" stroke-width="1.5"/><path d="M4.8,4.0 C4.5,3.2 5.3,2.5 5.0,1.7 M8.0,4.0 C7.7,3.2 8.5,2.5 8.2,1.7" fill="none" stroke="${c}" stroke-width="1.45" stroke-linecap="round"/>`,
  butterfly: (c) => `<path d="M7.1,6.4 C5.6,2.8 1.5,2.3 1.4,5.8 C1.3,7.7 3.3,9.0 6.5,8.7 C3.5,9.3 2.4,11.3 3.5,12.9 C4.7,14.5 6.8,13.4 7.3,10.3 Z" fill="${c}"/><path d="M8.9,6.4 C10.4,2.8 14.5,2.3 14.6,5.8 C14.7,7.7 12.7,9.0 9.5,8.7 C12.5,9.3 13.6,11.3 12.5,12.9 C11.3,14.5 9.2,13.4 8.7,10.3 Z" fill="${c}"/><rect x="7.1" y="4.5" width="1.8" height="8.2" rx="0.9" fill="${c}"/>`,
  sprout: (c) => `<path d="M8,14.2 L8,6.2" fill="none" stroke="${c}" stroke-width="1.6" stroke-linecap="round"/><path d="M4.6,14.2 L11.4,14.2" fill="none" stroke="${c}" stroke-width="1.6" stroke-linecap="round"/><path d="M8,8.5 C4.2,8.5 2.0,6.2 2.2,2.6 C5.8,2.4 8.0,4.8 8,8.5 Z" fill="${c}"/><path d="M8,6.8 C8.1,3.5 10.3,1.5 13.8,1.8 C13.9,5.3 11.7,7.0 8,6.8 Z" fill="${c}"/>`,
  gear: (c) => `<path fill-rule="evenodd" d="${gearPath(8, 8)}" fill="${c}"/>`,
  eye: (c) => `<path fill-rule="evenodd" d="M1.1,8.0 C3.0,4.3 5.4,3.1 8.0,3.1 C10.6,3.1 13.0,4.3 14.9,8.0 C13.0,11.7 10.6,12.9 8.0,12.9 C5.4,12.9 3.0,11.7 1.1,8.0 Z M8.0,4.8 A3.2,3.2 0 1,0 8.0,11.2 A3.2,3.2 0 1,0 8.0,4.8 Z" fill="${c}"/><circle cx="8" cy="8" r="1.75" fill="${c}"/>`,
  paw: (c) => `<ellipse cx="3.1" cy="6.6" rx="1.45" ry="1.9" transform="rotate(-20 3.1 6.6)" fill="${c}"/><ellipse cx="6.2" cy="3.9" rx="1.4" ry="1.95" transform="rotate(-7 6.2 3.9)" fill="${c}"/><ellipse cx="9.8" cy="3.9" rx="1.4" ry="1.95" transform="rotate(7 9.8 3.9)" fill="${c}"/><ellipse cx="12.9" cy="6.6" rx="1.45" ry="1.9" transform="rotate(20 12.9 6.6)" fill="${c}"/><path d="M8,7.3 C9.9,7.3 12.0,9.4 11.8,11.5 C11.6,13.0 10.2,13.6 8.9,13.1 C8.3,12.9 7.7,12.9 7.1,13.1 C5.8,13.6 4.4,13.0 4.2,11.5 C4.0,9.4 6.1,7.3 8,7.3 Z" fill="${c}"/>`,
  flag: (c) => `<line x1="3.4" y1="2.2" x2="3.4" y2="14.3" stroke="${c}" stroke-width="1.65" stroke-linecap="round"/><circle cx="3.4" cy="2.1" r="1.15" fill="${c}"/><path d="M4.0,2.9 C6.4,2.0 8.6,3.8 11.0,2.8 L13.8,2.2 L12.2,5.8 L13.8,9.2 L10.8,9.6 C8.4,10.2 6.4,8.6 4.0,9.4 Z" fill="${c}" stroke="${c}" stroke-width="0.5" stroke-linejoin="round"/>`,
};

// ---- DOM ------------------------------------------------------------------

// Motif/shape markup above is static, trusted source text. Only attribute
// values interpolated from the host colour are dynamic and never contain `"`
// or `<`, and nothing is ever handed to innerHTML: every node is created with
// createElementNS and attributes are set one by one.
const TAG = /<([a-z]+)\s([^>]*?)\/>/g;
const ATTR = /([a-z-]+)="([^"]*)"/g;
const PAINT = new Set(["fill", "stroke"]);

// Base presentation value used when the browser rejects the CSS-function paint.
function fallbackPaint(value: string): string {
  const mixed = /^color-mix\(in srgb,\s*(\S+)\s/.exec(value);
  if (mixed) return fallbackPaint(mixed[1]!);
  if (/^#[0-9a-f]{6}$/i.test(value)) return value;
  if (value === "var(--wb-avatar-cutout)") return "#111216";
  if (value === "var(--wb-avatar-ring-cutout)") return "#1e2024";
  if (value === "var(--wb-muted-fg)") return "#a2a6ad";
  return "currentColor";
}

function appendMarkup(doc: Document, parent: Element, markup: string): void {
  for (const tag of markup.matchAll(TAG)) {
    const node = doc.createElementNS(SVG_NS, tag[1]!);
    for (const attr of tag[2]!.matchAll(ATTR)) {
      const name = attr[1]!, value = attr[2]!;
      // CSS functions (var/color-mix) are not valid in presentation attributes.
      if (PAINT.has(name) && /^(var|color-mix)\(/.test(value)) {
        node.setAttribute(name, fallbackPaint(value)); // survives a dropped style rule
        (node as SVGElement).style.setProperty(name, value);
      } else node.setAttribute(name, value);
    }
    parent.append(node);
  }
}

export function createSessionAvatar(doc: Document, input: SessionAvatarInput, size: number): SVGSVGElement {
  const spec = sessionAvatarSpec(input);
  const svg = doc.createElementNS(SVG_NS, "svg") as SVGSVGElement;
  svg.setAttribute("class", "rc-av-svg"); svg.setAttribute("viewBox", "0 0 36 36");
  svg.setAttribute("width", String(size)); svg.setAttribute("height", String(size)); svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("focusable", "false");
  svg.dataset.avatarShape = spec.shape; svg.dataset.avatarStyle = spec.style; svg.dataset.avatarMotif = spec.motif; svg.dataset.avatarColor = spec.color;
  const ring = spec.style === "ring";
  const frame = ring
    ? `fill="${spec.color}" fill-opacity="0.16" stroke="${spec.color}" stroke-width="2" stroke-linejoin="round"`
    : `fill="${spec.color}"`;
  const ink = ring ? `color-mix(in srgb, ${spec.color} 76%, var(--wb-avatar-ring-mix))` : "var(--wb-avatar-cutout)";
  const cut = ring ? "var(--wb-avatar-ring-cutout)" : spec.color;
  appendMarkup(doc, svg, shapeMarkup[spec.shape](frame));
  const motif = doc.createElementNS(SVG_NS, "g");
  motif.setAttribute("transform", "translate(10.48,10.48) scale(0.94)");
  appendMarkup(doc, motif, motifMarkup[spec.motif](ink, cut));
  svg.append(motif);
  return svg;
}

/** Fills `host` with the avatar, re-rendering only when the signature changed. */
export function renderSessionAvatar(doc: Document, host: HTMLElement, input: SessionAvatarInput, size: number): void {
  const spec = sessionAvatarSpec(input);
  const signature = `${spec.shape}|${spec.style}|${spec.motif}|${spec.color}|${size}`;
  if (host.dataset.avatarSig === signature && host.children.length) return;
  for (const child of Array.from(host.children)) child.remove();
  host.textContent = ""; host.dataset.avatarSig = signature;
  host.append(createSessionAvatar(doc, input, size));
}

/** Drops a previously rendered avatar so the host can show plain text again. */
export function clearSessionAvatar(host: HTMLElement): void {
  if (host.dataset.avatarSig === undefined) return;
  for (const child of Array.from(host.children)) child.remove();
  delete host.dataset.avatarSig;
}
