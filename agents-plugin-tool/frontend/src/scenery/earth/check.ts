import { heightSampler } from './heights.ts';
import { flowKinds, landKinds, placeKinds, railKinds, roadKinds, waterKinds } from './place.ts';
import type { HeightGrid, Line, Look, Place, Sketch } from './place.ts';

// Ceilings for one place. The densest of 15 sampled towns held about 92,000
// shapes and 1,040,000 ordinates. Holes count as shapes.
export const limits = {
  grids: 60,
  gridSide: 1024,
  samples: 60 * 512 * 512,
  shapes: 250_000,
  ordinates: 4_000_000,
  holeSteps: 200_000_000,
  name: 255,
  credit: 2000,
} as const;

/** Heights outside this range are never land or sea floor, so noData lies there. */
export const heightRange = { low: -12_000, high: 9_000 } as const;
export const mercatorLatitude = 85.05112877980659;

const reach = 40_075_017; // one turn of the equator, for the coarsest grids
const nodeTolerance = 0.05;
const leastArea = 1e-6;
const noGrade = 0x7fff;
const crossings = ['ground', 'bridge', 'tunnel'] as const;
const coverageKeys = ['stage', 'version', 'generation', 'point', 'view', 'credits', 'grids'];
const networkKeys = ['roads', 'railways', 'waterLines', 'waterAreas'];
const sketchKeys = [...coverageKeys, ...networkKeys];
const placeKeys = [...sketchKeys, 'buildings', 'land', 'places'];

type Fields = Record<string, unknown>;
type Count = { shapes: number; ordinates: number; holeSteps: number };

// Each check returns its input, not a copy, and throws an Error naming the bad
// field. Neither covers the footprint: the reader knows what it asked for.

export function checkLook(input: unknown): Look {
  const look = fields(input, ['generation', 'point', 'view']);
  whole(look.generation, 'generation');
  within('point', () => checkPoint(look.point, 90));
  if (look.view !== undefined) within('view', () => checkView(look.view, 90));
  return input as Look;
}

export function checkSketch(input: unknown): Sketch {
  const sketch = fields(input, sketchKeys);
  checkCoverage(sketch, 'sketch');
  checkNetwork(sketch, { shapes: 0, ordinates: 0, holeSteps: 0 });
  return input as Sketch;
}

export function checkPlace(input: unknown): Place {
  const place = fields(input, placeKeys), count = { shapes: 0, ordinates: 0, holeSteps: 0 };
  checkCoverage(place, 'complete');
  checkNetwork(place, count);
  each(place.buildings, 'buildings', count, value => {
    const building = fields(value, ['outer', 'holes', 'height', 'colour']);
    checkOutline(building, count);
    if (building.height !== undefined && !(number(building.height, 0, 2000, 'height') > 0)) fail('height is not above 0');
    if (building.colour !== undefined && !(typeof building.colour === 'string' && /^#[0-9a-f]{6}$/i.test(building.colour))) fail('colour is not #rrggbb');
  });
  each(place.land, 'land', count, value => {
    const land = fields(value, ['outer', 'holes', 'kind']);
    member(land.kind, landKinds, 'kind');
    checkOutline(land, count);
  });
  each(place.places, 'places', count, value => {
    const spot = fields(value, ['east', 'north', 'kind', 'name']);
    number(spot.east, -reach, reach, 'east');
    number(spot.north, -reach, reach, 'north');
    member(spot.kind, placeKinds, 'kind');
    if (spot.name !== undefined) text(spot.name, limits.name, 'name');
  });
  return input as Place;
}

/** Checks the number and size of the grids and returns their samples in total. */
export function countSamples(grids: unknown): number {
  if (!Array.isArray(grids) || grids.length > limits.grids) fail(`grids is not a list of at most ${limits.grids}`);
  let total = 0;
  for (const grid of grids) {
    if (typeof grid !== 'object' || grid === null) fail('grids holds something else');
    const { width, height } = grid as Fields;
    total += side(width, 'width') * side(height, 'height');
  }
  if (total > limits.samples) fail(`grids hold more than ${limits.samples} samples`);
  return total;
}

function checkCoverage(value: Fields, stage: 'sketch' | 'complete'): void {
  if (value.stage !== stage) fail(`stage is not ${stage}`);
  if (value.version !== 1) fail('version is not supported');
  whole(value.generation, 'generation');
  within('point', () => checkPoint(value.point, 90));
  const near = within('view', () => checkView(value.view, mercatorLatitude));
  if (stage === 'complete' && near === 0) fail('view: near is 0 in a complete place');
  within('credits', () => {
    const credits = fields(value.credits, ['shapes', 'heights']);
    within('shapes', () => checkCredit(credits.shapes));
    within('heights', () => checkCredit(credits.heights));
  });
  countSamples(value.grids);
  const grids = value.grids as HeightGrid[];
  eachOf(grids, 'grids', checkGrid);
  // Mapped ground can include roofs and trees, so a given eye may lie below it.
  if (heightSampler(grids)(0, 0) === undefined) fail('grids: no height at the eye');
}

function checkPoint(value: unknown, latitude: number): void {
  const point = fields(value, ['lat', 'lon']);
  number(point.lat, -latitude, latitude, 'lat');
  number(point.lon, -180, 180, 'lon');
}

function checkView(value: unknown, latitude: number): number {
  const view = fields(value, ['eye', 'altitude', 'bearing', 'pitch', 'halfAngle', 'near', 'far', 'nearRound', 'farRound']);
  within('eye', () => checkPoint(view.eye, latitude));
  number(view.altitude, heightRange.low, 100_000, 'altitude');
  if (number(view.bearing, 0, 360, 'bearing') === 360) fail('bearing is 360, not 0');
  number(view.pitch, -90, 90, 'pitch');
  if (number(view.halfAngle, 0, 180, 'halfAngle') === 0) fail('halfAngle is 0');
  const far = number(view.far, 0, 200_000, 'far');
  if (far === 0) fail('far is 0');
  const near = number(view.near, 0, far, 'near');
  const farRound = number(view.farRound, 0, far, 'farRound');
  number(view.nearRound, 0, Math.min(near, farRound), 'nearRound');
  return near;
}

function checkCredit(value: unknown): void {
  const credit = fields(value, ['text', 'retrieved', 'date']);
  text(credit.text, limits.credit, 'text');
  const { retrieved, date } = credit;
  if (typeof retrieved !== 'string' || !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{3})?Z$/.test(retrieved) || !real(retrieved, 19)) fail('retrieved is not a UTC time');
  if (date !== undefined && (typeof date !== 'string' || !/^\d{4}-\d\d-\d\d$/.test(date) || !real(date, 10))) fail('date is not a day');
}

/** Date rolls 30 February over to March, so the first characters must survive. */
function real(written: string, length: number): boolean {
  const time = new Date(written);
  return !Number.isNaN(time.getTime()) && time.toISOString().slice(0, length) === written.slice(0, length);
}

function checkGrid(value: unknown): void {
  const grid = fields(value, ['west', 'north', 'spacing', 'width', 'height', 'noData', 'samples']);
  const width = side(grid.width, 'width'), height = side(grid.height, 'height');
  const spacing = number(grid.spacing, 0.1, 100_000, 'spacing');
  number(number(grid.west, -reach, reach, 'west') + (width - 1) * spacing, -reach, reach, 'east edge');
  number(number(grid.north, -reach, reach, 'north') - (height - 1) * spacing, -reach, reach, 'south edge');
  const { noData, samples } = grid, { low, high } = heightRange;
  if (typeof noData !== 'number' || !Number.isFinite(noData) || Math.fround(noData) !== noData || (noData >= low && noData <= high)) fail('noData is not a float32 outside the height range');
  if (!(samples instanceof Float32Array) || samples.length !== width * height) fail('samples do not fill the grid');
  for (let i = 0; i < samples.length; i++) {
    const sample = samples[i]!;
    if (!(sample >= low && sample <= high) && sample !== noData) fail(`sample ${i} is out of range`);
  }
}

function checkNetwork(value: Fields, count: Count): void {
  checkLines(value.roads, 'roads', roadKinds, 'ramp', count);
  checkLines(value.railways, 'railways', railKinds, undefined, count);
  checkLines(value.waterLines, 'waterLines', flowKinds, 'intermittent', count);
  each(value.waterAreas, 'waterAreas', count, item => {
    const area = fields(item, ['outer', 'holes', 'kind', 'intermittent']);
    member(area.kind, waterKinds, 'kind');
    flag(area.intermittent, 'intermittent');
    checkOutline(area, count);
  });
}

/** Nodes are numbered from 0 without gaps in each list, one for each point. */
function checkLines(list: unknown, name: string, kinds: readonly string[], mark: 'ramp' | 'intermittent' | undefined, count: Count): void {
  const keys = ['path', 'nodes', 'crossing', 'level', 'kind'];
  if (mark) keys.push(mark);
  let points = 0, top = -1;
  each(list, name, count, value => {
    const line = fields(value, keys);
    member(line.kind, kinds, 'kind');
    if (mark) flag(line[mark], mark);
    member(line.crossing, crossings, 'crossing');
    if (!Number.isInteger(line.level)) fail('level is not a whole number');
    number(line.level, -100, 100, 'level');
    const path = checkPath(line.path, 2, count), nodes = line.nodes;
    if (!Array.isArray(nodes) || nodes.length * 2 !== path.length) fail('nodes do not match the path');
    for (let i = 0; i < nodes.length; i++) top = Math.max(top, whole(nodes[i], 'node'));
    points += nodes.length;
  });
  // Checked before the arrays below take their size from it.
  if (top >= points) fail(`${name}: nodes are not numbered from 0 without gaps`);
  checkNodes(list as Line[], name, top + 1);
}

function checkNodes(lines: readonly Line[], name: string, size: number): void {
  const spots = new Float64Array(size * 2).fill(NaN), grades = new Int16Array(size).fill(noGrade);
  let used = 0;
  eachOf(lines, name, value => {
    const { path, nodes, crossing, level } = value as Line, grade = level * 3 + crossings.indexOf(crossing);
    for (let i = 0; i < nodes.length; i++) {
      const node = nodes[i]!, east = path[i * 2]!, north = path[i * 2 + 1]!, seen = spots[node * 2]!;
      if (seen !== seen) {
        spots[node * 2] = east;
        spots[node * 2 + 1] = north;
        used++;
      } else if (Math.abs(seen - east) > nodeTolerance || Math.abs(spots[node * 2 + 1]! - north) > nodeTolerance) fail(`node ${node} lies in two spots`);
      // Lines change level only where one of them ends.
      if (i === 0 || i === nodes.length - 1) continue;
      if (grades[node] !== noGrade && grades[node] !== grade) fail(`node ${node} joins lines that pass at different levels`);
      grades[node] = grade;
    }
  });
  if (used !== size) fail(`${name}: nodes are not numbered from 0 without gaps`);
}

/** Sanity of each ring and a hole's place in its outline, not full validity. */
function checkOutline(value: Fields, count: Count): void {
  const outer = checkPath(value.outer, 4, count), area = ringArea(outer), holes = value.holes;
  if (!Array.isArray(holes)) fail('holes is not a list');
  addShapes(count, holes.length);
  for (const item of holes) {
    const hole = checkPath(item, 4, count);
    if (!(ringArea(hole) < area)) fail('a hole is larger than its outline');
    let inside = false;
    for (let i = 0; i < hole.length && !inside; i += 2) {
      count.holeSteps += outer.length;
      if (count.holeSteps > limits.holeSteps) fail('holes are too complex');
      inside = isInside(outer, hole[i]!, hole[i + 1]!);
    }
    if (!inside) fail('a hole lies outside its outline');
  }
}

function checkPath(value: unknown, least: number, count: Count): number[] {
  if (!Array.isArray(value) || value.length % 2 !== 0 || value.length < least * 2) fail(`path has fewer than ${least} points or half a point`);
  count.ordinates += value.length;
  if (count.ordinates > limits.ordinates) fail(`more than ${limits.ordinates} ordinates`);
  let lastEast = NaN, lastNorth = NaN;
  for (let i = 0; i < value.length; i += 2) {
    const east: unknown = value[i], north: unknown = value[i + 1];
    if (typeof east !== 'number' || typeof north !== 'number' || !(Math.abs(east) <= reach && Math.abs(north) <= reach)) fail(`path point ${i / 2} is out of range`);
    if (east === lastEast && north === lastNorth) fail(`path point ${i / 2} repeats the one before`);
    lastEast = east;
    lastNorth = north;
  }
  return value;
}

function ringArea(ring: number[]): number {
  const east = ring[0]!, north = ring[1]!, end = ring.length - 2;
  if (ring[end] !== east || ring[end + 1] !== north) fail('ring is not closed');
  let twice = 0;
  for (let i = 2; i < end; i += 2) twice += (ring[i]! - east) * (ring[i + 3]! - north) - (ring[i + 2]! - east) * (ring[i + 1]! - north);
  const area = Math.abs(twice) / 2;
  if (!(area > leastArea)) fail('ring has no area');
  return area;
}

function isInside(ring: number[], east: number, north: number): boolean {
  let inside = false;
  for (let i = 0; i < ring.length - 2; i += 2) {
    const aEast = ring[i]!, aNorth = ring[i + 1]!, bEast = ring[i + 2]!, bNorth = ring[i + 3]!;
    if (aNorth > north !== bNorth > north && east < aEast + (bEast - aEast) * (north - aNorth) / (bNorth - aNorth)) inside = !inside;
  }
  return inside;
}

function each(list: unknown, name: string, count: Count, check: (value: unknown) => void): void {
  if (!Array.isArray(list)) fail(`${name} is not a list`);
  addShapes(count, list.length);
  eachOf(list, name, check);
}

function eachOf(list: readonly unknown[], name: string, check: (value: unknown) => void): void {
  let i = 0;
  try {
    for (; i < list.length; i++) check(list[i]);
  } catch (error) {
    fail(`${name}[${i}]: ${(error as Error).message}`);
  }
}

function within<T>(name: string, check: () => T): T {
  try {
    return check();
  } catch (error) {
    return fail(`${name}: ${(error as Error).message}`);
  }
}

function addShapes(count: Count, more: number): void {
  count.shapes += more;
  if (count.shapes > limits.shapes) fail(`more than ${limits.shapes} shapes`);
}

function fields(value: unknown, keys: readonly string[]): Fields {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) fail('not an object');
  for (const key in value) if (!keys.includes(key)) fail(`unknown field ${key.slice(0, 40)}`);
  return value as Fields;
}

function number(value: unknown, low: number, high: number, name: string): number {
  if (typeof value !== 'number' || !(value >= low && value <= high)) fail(`${name} is not a number from ${low} to ${high}`);
  return value;
}

function whole(value: unknown, name: string): number {
  if (!Number.isSafeInteger(value) || (value as number) < 0) fail(`${name} is not a whole number from 0`);
  return value as number;
}

function side(value: unknown, name: string): number {
  if (!Number.isInteger(value)) fail(`${name} is not a whole number`);
  return number(value, 1, limits.gridSide, name);
}

function member(value: unknown, list: readonly string[], name: string): void {
  if (!(list as readonly unknown[]).includes(value)) fail(`${name} is unknown`);
}

function flag(value: unknown, name: string): void {
  if (typeof value !== 'boolean') fail(`${name} is not true or false`);
}

function text(value: unknown, most: number, name: string): void {
  if (typeof value !== 'string' || value.trim() === '' || value.length > most) fail(`${name} is empty or longer than ${most}`);
}

function fail(message: string): never {
  throw new Error(message);
}
