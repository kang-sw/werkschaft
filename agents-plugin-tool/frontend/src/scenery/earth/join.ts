import { joinLines } from './join-lines.ts';
import { joinOutlines } from './join-outlines.ts';
import { Budget, layOut, newBox } from './join-parts.ts';
import type { Part } from './join-parts.ts';
import type { PlacePoint, Point, Shapes } from './place.ts';
import type { MapTile } from './tiles.ts';

/**
 * Puts map tiles together and projects them into metres around the eye. Near
 * tiles replace the far ones under them, also where they are empty. The tiles
 * stay as they are and can be joined again. Throws if the result would pass
 * the ceilings of a place.
 */
export function joinShapes(near: readonly MapTile[], far: readonly MapTile[], eye: Point): Shapes {
  const parts = layOut(near, far, eye), budget = new Budget();
  return {
    roads: joinLines(parts, shapes => shapes.roads, road => road.ramp, budget),
    railways: joinLines(parts, shapes => shapes.railways, () => false, budget),
    waterLines: joinLines(parts, shapes => shapes.waterLines, flow => flow.intermittent, budget),
    waterAreas: joinOutlines(parts, shapes => shapes.waterAreas, area => `${area.kind} ${area.intermittent}`, budget),
    buildings: joinOutlines(parts, shapes => shapes.buildings, building => `${building.height} ${building.colour}`, budget),
    land: joinOutlines(parts, shapes => shapes.land, land => land.kind, budget),
    places: joinPlaces(parts, budget),
  };
}

function joinPlaces(parts: readonly Part[], budget: Budget): PlacePoint[] {
  const out: PlacePoint[] = [], box = newBox();
  for (const { shapes, pieces, project } of parts) {
    for (const { x, y, ...rest } of shapes.places) {
      if (!(x >= 0 && x < 1 && y >= 0 && y < 1)) continue;
      const [east, north] = project([x, y], box) as [number, number];
      budget.work(pieces.length);
      if (!pieces.some(piece => east >= piece.west && east <= piece.east && north >= piece.south && north <= piece.north)) continue;
      budget.keep(1, 0);
      out.push({ ...rest, east, north });
    }
  }
  return out;
}
