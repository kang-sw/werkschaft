export const focalLength = 1.2;
export const horizon = 0.46;

// "bottom" keeps the window inline at the end of the scrolling list; the other
// modes pin it inside the list's panel, where it never scrolls out of view.
export type WindowMode = "bottom" | "scene-front" | "menu-slot" | "menu-full";
export const isFixedWindowMode = (m: unknown): boolean => m === "scene-front" || m === "menu-slot" || m === "menu-full";
export const toWindowMode = (m: unknown): WindowMode => isFixedWindowMode(m) ? m as WindowMode : "bottom";

// Shader scenes are framed for a landscape dock and size everything by the
// pane height. A pinned panel narrower than this aspect keeps the horizontal
// span of a PANORAMA_ASPECT dock instead, so a tall panel widens the view
// rather than magnifying it. The scale is uniform in x and y.
export const PANORAMA_ASPECT = 1.25;
export function frameHeight(width: number, height: number, fixed: boolean): number {
  return fixed && width > 0 && height > 0 && width / height < PANORAMA_ASPECT ? width / PANORAMA_ASPECT : height;
}

export interface ScrollElevation { distance: number; offset: number; elevation: number }

export function projection(width: number, height: number, apertureWidth: number, apertureHeight: number, distance: number): [number, number, number, number] {
  const scale = 2 * focalLength * apertureHeight;
  return [scale / width, scale / height, apertureWidth / width - 1, 2 * (horizon * apertureHeight + distance) / height - 1];
}

export function scrollLock(scrollHeight: number, clientHeight: number, scrollTop: number, apertureHeight: number) {
  const distance = Math.max(0, Math.max(0, scrollHeight - clientHeight) - scrollTop);
  return { distance, elevation: apertureHeight > 0 ? Math.min(1, distance / apertureHeight) : 0 };
}

// Inline (fullScroll=false): the horizon slides with the window and elevation
// saturates one aperture above the bottom, exactly as scrollLock. Pinned
// (fullScroll=true): the horizon stays framed (offset 0) and elevation spans the
// whole scroll range. Pass `out` to reuse a result object on hot paths.
export function scrollElevation(scrollHeight: number, clientHeight: number, scrollTop: number, apertureHeight: number,
  fullScroll: boolean, out: ScrollElevation = { distance: 0, offset: 0, elevation: 0 }): ScrollElevation {
  const maxScroll = Math.max(0, scrollHeight - clientHeight);
  if (fullScroll) {
    const distance = Math.max(0, maxScroll - Math.min(maxScroll, Math.max(0, scrollTop)));
    out.distance = distance;
    out.offset = 0;
    out.elevation = maxScroll > 0 ? Math.min(1, Math.max(0, distance / maxScroll)) : 0;
  } else {
    // Unclamped scrollTop keeps elastic overscroll bit-identical to scrollLock.
    const distance = Math.max(0, maxScroll - scrollTop);
    out.distance = distance;
    out.offset = distance;
    out.elevation = apertureHeight > 0 ? Math.min(1, distance / apertureHeight) : 0;
  }
  return out;
}
