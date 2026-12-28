import type { LandLightGrid, LandLightInput, Levels } from './land-light-types.ts';

// The small made-up terrain of the tests, from the text of fixtures/land-light.json
// and fixtures/land-light-t9ab.json. It reads no file, so it has no use for Node.
type Terrain = { sun: [number, number, number]; yaw: number; snowy: number; levels: { nx: number; ny: number; dx: number; u0: number; v0: number; kept: string; use: string }[] };
type Native = { levels: { expected: string }[] };

export type LandLightFixture = {
  readonly input: LandLightInput;
  readonly use: readonly [Uint8Array, Uint8Array]; // Weights to write over those of prepareLandLight().
  readonly expected: Levels<Uint8Array>; // Five bytes per light cell from the native reference.
};

const bytes = (text: string): Uint8Array => Uint8Array.from(atob(text), letter => letter.charCodeAt(0));

export function readLandLightFixture(terrainText: string, nativeText: string): LandLightFixture {
  const { sun, yaw, snowy, levels } = JSON.parse(terrainText) as Terrain, native = JSON.parse(nativeText) as Native;
  const grids = levels.map(({ nx, ny, dx, u0, v0, kept }): LandLightGrid => {
    const codes = bytes(kept);
    const samples = Float32Array.from({ length: nx * ny }, (_, k) => (codes[2 * k]! + 256 * codes[2 * k + 1]!) / 8 - 3000);
    return { width: nx, height: ny, spacing: dx, u0, v0, noData: -32768, samples };
  });
  return {
    // The heights are finished, so the Earth is as good as flat.
    input: { grids: grids as unknown as Levels<LandLightGrid>, eyeY: 100, snowy, curve: 1e12, yaw, sun },
    use: [bytes(levels[2]!.use), bytes(levels[3]!.use)],
    expected: native.levels.map(({ expected }) => bytes(expected)) as unknown as Levels<Uint8Array>,
  };
}
