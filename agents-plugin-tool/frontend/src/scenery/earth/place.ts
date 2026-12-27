// Coordinates in a file are metres east, then north, of the eye. The plane is
// spherical Mercator scaled by cos(eye latitude), with continuous longitude
// across the date line. Geographic inputs use named fields in decimal degrees.
// Bearings run clockwise from north. Distances and absolute elevations are metres.
export type Point = { lat: number; lon: number };
export type View = {
  eye: Point;
  altitude: number;
  bearing: number;
  pitch: number;
  halfAngle: number;
  near: number;
  far: number;
  nearRound: number;
  farRound: number;
};

export type Look = { generation: number; point: Point; view?: View };

// Sample centres start at (west, north). Rows run south, columns east.
// Valid samples include zero and negative heights. noData is a finite sentinel
// outside the valid range. Sample across adjacent grids at the finest complete
// resolution first, then fall back to coarser coverage or return undefined.
export type HeightGrid = {
  west: number;
  north: number;
  spacing: number;
  width: number;
  height: number;
  noData: number;
  samples: Float32Array;
};

// A path stores alternating east/north ordinates. Rings repeat the first pair
// at the end. Each outline has one outer ring and zero or more excluded holes.
export type Path = number[];
export type Outline = { outer: Path; holes: Path[] };

// Equal node numbers within a network denote a connection. Intersecting
// lines at different grades can share coordinates without sharing a node.
export type Line = {
  path: Path;
  nodes: number[];
  crossing: 'ground' | 'bridge' | 'tunnel';
  level: number;
};

export const roadKinds = ['motorway', 'trunk', 'primary', 'secondary', 'tertiary', 'minor',
  'service', 'track', 'path', 'pedestrian', 'footway', 'cycleway', 'steps'] as const;
export const railKinds = ['rail', 'light', 'subway', 'tram', 'narrow', 'monorail', 'other'] as const;
export const flowKinds = ['river', 'stream', 'canal', 'drain', 'ditch'] as const;
export const waterKinds = ['sea', 'river', 'lake', 'reservoir', 'pond', 'canal', 'other'] as const;
export const landKinds = ['sand', 'rock', 'ice', 'wetland', 'wood', 'grass', 'farmland',
  'orchard', 'residential', 'commercial', 'industrial', 'other'] as const;
export const placeKinds = ['city', 'town', 'village', 'hamlet', 'district', 'locality', 'other'] as const;

export type Road = Line & { kind: typeof roadKinds[number]; ramp: boolean };
export type Railway = Line & { kind: typeof railKinds[number] };
export type WaterLine = Line & { kind: typeof flowKinds[number]; intermittent: boolean };
export type WaterArea = Outline & { kind: typeof waterKinds[number]; intermittent: boolean };
export type Land = Outline & { kind: typeof landKinds[number] };
export type Building = Outline & { height?: number; colour?: string };
export type PlacePoint = { east: number; north: number; kind: typeof placeKinds[number]; name?: string };

export type Network = {
  roads: Road[];
  railways: Railway[];
  waterLines: WaterLine[];
  waterAreas: WaterArea[];
};
export type Detail = { buildings: Building[]; land: Land[]; places: PlacePoint[] };
export type Shapes = Network & Detail;

// Retrieval timestamps are UTC ISO instants, data dates are optional YYYY-MM-DD.
// No source-specific identifiers or properties cross this boundary.
export type Credit = { text: string; retrieved: string; date?: string };
export type Coverage = {
  version: 1;
  generation: number;
  point: Point;
  view: View;
  credits: { shapes: Credit; heights: Credit };
  grids: HeightGrid[];
};

export type Sketch = Coverage & Network & { stage: 'sketch' };
export type Place = Coverage & Shapes & { stage: 'complete' };
