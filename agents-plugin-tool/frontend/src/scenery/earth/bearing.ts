import type { Point, View } from './place.ts';
import { trialReach } from './plan.ts';

const eyeHeight = 60;
const headings = 8;
const pitch = -5;

const degree = Math.PI / 180;
// Rays every 2 degrees up to 36 to each side, sampled every 20 m from 40 m to
// 5 km. Ground nearer than 300 m counts for nothing but can hide what follows.
const ray = { side: 36, turn: 2, from: 40, counted: 300, to: 5000, step: 20 } as const;
/** Twice the radius of the earth, longer because air bends light down a little. */
const curve = 14_800_000;

/**
 * View for a point that came without one: 60 m above the ground, towards the
 * one of eight headings that shows the most ground. The first one from north
 * wins if others are equal, so the same heights always give the same view.
 */
export function provisionalView(eye: Point, height: (east: number, north: number) => number | undefined): View {
  const ground = height(0, 0);
  if (ground === undefined) throw new Error('no height at the point');
  const altitude = ground + eyeHeight;
  let bearing = 0, most = -1;
  for (let i = 0; i < headings; i++) {
    const heading = i * 360 / headings, seen = visible(height, altitude, heading);
    // Differences under a square metre are rounding.
    if (seen <= most + 1) continue;
    most = seen;
    bearing = heading;
  }
  return { eye: { ...eye }, altitude, bearing, pitch, ...trialReach };
}

/** Square metres of ground in sight around one heading. Gaps neither show nor hide anything. */
function visible(height: (east: number, north: number) => number | undefined, altitude: number, heading: number): number {
  let area = 0;
  for (let side = -ray.side; side <= ray.side; side += ray.turn) {
    const east = Math.sin((heading + side) * degree), north = Math.cos((heading + side) * degree);
    let top = -Infinity;
    for (let distance = ray.from; distance <= ray.to; distance += ray.step) {
      const ground = height(east * distance, north * distance);
      if (ground === undefined) continue;
      const slope = (ground - distance * distance / curve - altitude) / distance;
      if (slope < top) continue;
      top = slope;
      if (distance >= ray.counted) area += distance * ray.step * ray.turn * degree;
    }
  }
  return area;
}
