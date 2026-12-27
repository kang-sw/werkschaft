import table from '../../../../internal/wsdashboard/scenery_place_services.json' with { type: 'json' };
import type { Building, Land, PlacePoint, Railway, Road, WaterArea, WaterLine } from './place.ts';

export const services = table;
export type Tile = { service: 'map' | 'height'; z: number; x: number; y: number };

// x stays continuous through the date line for planning and geometry. Only
// canonical coordinates cross this boundary. Bytes here are already expanded.
// Only a verified empty map payload can carry empty:true with a zero-length array.
export type TileData = { bytes: Uint8Array | null; empty?: true; retrieved: string; date?: string };
export type TileReader = (tiles: readonly Tile[], signal: AbortSignal) => Promise<TileData[]>;

// Intermediate paths are in units of one tile (right, down). They may extend
// into a neighbour's buffer. Joins assign nodes and project into eye metres.
// Keep source fields and layer names private to their adapters.
export type Fragments = {
  roads: Omit<Road, 'nodes'>[];
  railways: Omit<Railway, 'nodes'>[];
  waterLines: Omit<WaterLine, 'nodes'>[];
  waterAreas: WaterArea[];
  land: Land[];
  buildings: Building[];
  places: (Omit<PlacePoint, 'east' | 'north'> & { x: number; y: number })[];
};
export type MapTile = { z: number; x: number; y: number; shapes: Fragments };
export type Samples = { samples: Float32Array; width: number; height: number; noData: number };
export type Adapters = {
  shapes: (bytes: Uint8Array, detail: boolean) => Fragments;
  heights: (bytes: Uint8Array, signal: AbortSignal) => Promise<Samples>;
  credits: { shapes: string; heights: string };
};
