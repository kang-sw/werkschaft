export const focalLength = 1.2;
export const horizon = 0.46;

export function projection(width: number, height: number, apertureWidth: number, apertureHeight: number, distance: number): [number, number, number, number] {
  const scale = 2 * focalLength * apertureHeight;
  return [scale / width, scale / height, apertureWidth / width - 1, 2 * (horizon * apertureHeight + distance) / height - 1];
}

export function scrollLock(scrollHeight: number, clientHeight: number, scrollTop: number, apertureHeight: number) {
  const distance = Math.max(0, Math.max(0, scrollHeight - clientHeight) - scrollTop);
  return { distance, elevation: apertureHeight > 0 ? Math.min(1, distance / apertureHeight) : 0 };
}
