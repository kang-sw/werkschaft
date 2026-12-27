import { limits } from './check.ts';
import { flowKinds, landKinds, waterKinds } from './place.ts';
import type { Building, Land, Line, PlacePoint, Railway, Road, WaterArea } from './place.ts';
import type { Fragments } from './tiles.ts';
import { readTile } from './vector.ts';
import type { Feature, Tags } from './vector.ts';

// The only file that knows the layers, classes and tags of the map service
// (OpenMapTiles schema). What has no neutral kind is left out or named 'other'.

const layers = new Map<string, readonly string[]>([
  ['transportation', ['class', 'subclass', 'brunnel', 'layer', 'ramp']],
  ['waterway', ['class', 'brunnel', 'layer', 'intermittent']],
  ['water', ['class', 'brunnel', 'intermittent']],
  ['landcover', ['class', 'subclass']],
  ['landuse', ['class']],
  ['place', ['class', 'name']],
]);
const detailLayers = new Map(layers).set('building', ['render_height', 'colour', 'hide_3d']);

const roads = new Map<unknown, Road['kind']>([
  ['motorway', 'motorway'], ['trunk', 'trunk'], ['primary', 'primary'], ['secondary', 'secondary'], ['tertiary', 'tertiary'],
  ['minor', 'minor'], ['service', 'service'], ['track', 'track'], ['busway', 'service'], ['bus_guideway', 'service'],
]);
const paths = new Map<unknown, Road['kind']>([['pedestrian', 'pedestrian'], ['footway', 'footway'], ['cycleway', 'cycleway'], ['steps', 'steps']]);
const noPaths = new Set<unknown>(['corridor', 'platform']);
const railways = new Map<unknown, Railway['kind']>([
  ['rail', 'rail'], ['preserved', 'rail'], ['narrow_gauge', 'narrow'], ['light_rail', 'light'], ['subway', 'subway'], ['tram', 'tram'], ['monorail', 'monorail'],
]);
const uses = new Map<unknown, Land['kind']>([
  ['suburb', 'residential'], ['quarter', 'residential'], ['neighbourhood', 'residential'], ['retail', 'commercial'], ['park', 'grass'],
]);
const places = new Map<unknown, PlacePoint['kind']>([
  ['city', 'city'], ['town', 'town'], ['village', 'village'], ['hamlet', 'hamlet'], ['locality', 'locality'],
  ['borough', 'district'], ['suburb', 'district'], ['quarter', 'district'], ['neighbourhood', 'district'],
]);
// Labels of large areas stand far from anything they name.
const regions = new Set<unknown>(['continent', 'country', 'state', 'province', 'aboriginal_lands']);

// Mappers write common colours by name, as in CSS.
const colours = new Map<unknown, string>(Object.entries({
  white: '#ffffff', silver: '#c0c0c0', grey: '#808080', gray: '#808080', black: '#000000', red: '#ff0000', maroon: '#800000',
  yellow: '#ffff00', olive: '#808000', lime: '#00ff00', green: '#008000', aqua: '#00ffff', teal: '#008080', blue: '#0000ff',
  navy: '#000080', fuchsia: '#ff00ff', purple: '#800080', orange: '#ffa500', brown: '#a52a2a', beige: '#f5f5dc', pink: '#ffc0cb',
  gold: '#ffd700', khaki: '#f0e68c', tan: '#d2b48c', ivory: '#fffff0',
}));

/** The service writes this for a building whose height nobody mapped. */
const heightFiller = 5;

/** Reads one expanded map tile. Without detail the buildings are left out, all else stays. */
export function decodeShapes(bytes: Uint8Array, detail: boolean): Fragments {
  const out: Fragments = { roads: [], railways: [], waterLines: [], waterAreas: [], land: [], buildings: [], places: [] };
  readTile(bytes, detail ? detailLayers : layers, (layer, feature) => {
    if (layer === 'transportation') addWay(out, feature);
    else if (layer === 'waterway') addFlow(out, feature);
    else if (layer === 'water') addWater(out, feature);
    else if (layer === 'landcover') addCover(out, feature);
    else if (layer === 'landuse') addUse(out, feature);
    else if (layer === 'place') addPlace(out, feature);
    else addBuilding(out, feature);
  });
  return out;
}

function addWay(out: Fragments, feature: Feature): void {
  // Squares, piers and bridge decks also come as areas, which no road can hold.
  if (feature.type !== 'line') return;
  const { tags, lines } = feature, { class: name, subclass } = tags;
  if (name === 'rail' || name === 'transit') {
    const kind = railways.get(subclass ?? name) ?? 'other';
    for (const path of lines) out.railways.push({ path, ...grade(tags), kind });
    return;
  }
  // Ferries, race tracks, piers, cable cars and roads still being built are none.
  const kind = name !== 'path' ? roads.get(name) : noPaths.has(subclass) ? undefined : paths.get(subclass) ?? 'path';
  // On steps the same tag marks a strip for wheels, not a slip road.
  const ramp = tags.ramp === 1 && name !== 'path';
  if (kind) for (const path of lines) out.roads.push({ path, ...grade(tags), kind, ramp });
}

function addFlow(out: Fragments, feature: Feature): void {
  const kind = known(flowKinds, feature.tags.class);
  if (feature.type !== 'line' || !kind) return;
  for (const path of feature.lines) out.waterLines.push({ path, ...grade(feature.tags), kind, intermittent: feature.tags.intermittent === 1 });
}

function addWater(out: Fragments, feature: Feature): void {
  const { class: name, brunnel, intermittent } = feature.tags;
  // Pools are often inside a building, and covered water is out of sight.
  if (feature.type !== 'area' || name === 'swimming_pool' || brunnel === 'tunnel') return;
  const kind: WaterArea['kind'] = name === 'ocean' ? 'sea' : known(waterKinds, name) ?? 'other';
  for (const area of feature.areas) out.waterAreas.push({ ...area, kind, intermittent: intermittent === 1 });
}

function addCover(out: Fragments, feature: Feature): void {
  const { class: name, subclass } = feature.tags;
  addLand(out, feature, subclass === 'orchard' ? 'orchard' : known(landKinds, name) ?? 'other');
}

function addUse(out: Fragments, feature: Feature): void {
  const name = feature.tags.class;
  addLand(out, feature, uses.get(name) ?? known(landKinds, name) ?? 'other');
}

function addLand(out: Fragments, feature: Feature, kind: Land['kind']): void {
  if (feature.type === 'area') for (const area of feature.areas) out.land.push({ ...area, kind });
}

/** Labels stand in every tile near them. Only the tile they lie in keeps them. */
function addPlace(out: Fragments, feature: Feature): void {
  const { class: name, name: label } = feature.tags;
  if (feature.type !== 'point' || regions.has(name)) return;
  const text = typeof label === 'string' ? label.trim() : '', { points } = feature;
  for (let i = 0; i < points.length; i += 2) {
    const x = points[i]!, y = points[i + 1]!;
    if (!(x >= 0 && x < 1 && y >= 0 && y < 1)) continue;
    const spot: Fragments['places'][number] = { x, y, kind: places.get(name) ?? 'other' };
    if (text !== '' && text.length <= limits.name) spot.name = text;
    out.places.push(spot);
  }
}

function addBuilding(out: Fragments, feature: Feature): void {
  const { render_height: height, colour, hide_3d: hidden } = feature.tags;
  // A hidden outline comes again as the parts it is made of.
  if (feature.type !== 'area' || hidden === true) return;
  const paint = colourOf(colour);
  for (const area of feature.areas) {
    const building: Building = area;
    // 5 m can be real or the filler, and nothing in the tile tells which.
    if (typeof height === 'number' && height > 0 && height <= 2000 && height !== heightFiller) building.height = height;
    if (paint) building.colour = paint;
    out.buildings.push(building);
  }
}

/** Colour as #rrggbb, or undefined if it is not written in a known way. */
function colourOf(value: Tags[string] | undefined): string | undefined {
  if (typeof value !== 'string') return undefined;
  const written = value.trim().toLowerCase();
  if (/^#[0-9a-f]{6}$/.test(written)) return written;
  if (/^#[0-9a-f]{3}$/.test(written)) return written.replace(/[0-9a-f]/g, digit => digit + digit);
  return colours.get(written);
}

function grade(tags: Tags): Pick<Line, 'crossing' | 'level'> {
  const { brunnel, layer } = tags;
  const level = typeof layer === 'number' && Number.isInteger(layer) ? Math.max(-100, Math.min(100, layer)) : 0;
  return { crossing: brunnel === 'bridge' || brunnel === 'tunnel' ? brunnel : 'ground', level };
}

function known<T extends string>(kinds: readonly T[], name: Tags[string] | undefined): T | undefined {
  return kinds.find(kind => kind === name);
}
