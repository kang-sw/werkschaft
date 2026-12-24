import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildSeededComposition } from './sky-composition.ts';
import { CONCRETE_ARCHETYPES, WEATHER_ARCHETYPE_POOLS, resolveArchetype, archetypeTraits } from './sky-presets.ts';
import type { ConcreteSkyArchetypeId } from './types.ts';

const lerpUnit = (a: number, b: number, t: number) => a + (b - a) * t;

for (const arch of CONCRETE_ARCHETYPES) {
  test(`${arch}: deterministic packed bounds never self-wrap across 240 degrees`, () => {
    for (let seed = 0; seed < 128; seed++) {
      for (const coverage of [0, 0.23, 0.24, 0.55, 0.56, 0.8, 0.81, 1]) {
        for (const base of [600, 1200, 2400]) {
          const args = [seed, arch as ConcreteSkyArchetypeId, base, coverage, { veil: 0.4 }] as const;
          const c = buildSeededComposition(...args);
          assert.deepEqual(c, buildSeededComposition(...args));
          assert.ok(c.heroCount > 0);
          for (let i = 0; i < c.heroCount; i++) {
            const j = i * 4;
            const dist = Math.hypot(c.heroA[j]!, c.heroA[j + 1]!);
            const bound = c.heroA[j + 3]!;
            assert.ok(dist >= bound * 1.25, `${arch}/${seed}/${coverage}/${base}/${i}`);
            const first = c.heroB[j]!, count = c.heroB[j + 1]!;
            for (let k = first; k < first + count; k++) {
              if (arch === 'mid_sky_towers') assert.ok(c.lobes[k * 4 + 1]! - c.lobes[k * 4 + 3]! > 2000);
              assert.ok(Math.hypot(c.lobes[k * 4]!, c.lobes[k * 4 + 2]!) + c.lobes[k * 4 + 3]! <= bound);
            }
            if (c.heroC[j + 3]) assert.ok(c.heroC[j + 1]! <= bound);
          }
        }
      }
    }
  });
}

test('close and detached heroes reach the upper viewport with elevated actual geometry', () => {
  for (let seed = 0; seed < 128; seed++) {
    for (const arch of ['close_overhang', 'mid_sky_towers'] as const) {
      for (const coverage of [0, 0.16, 0.24, 0.5, 0.56, 0.81, 1]) {
        for (const base of arch === 'mid_sky_towers' ? [600, 800, 1200, 1600, 2000] : [1200]) {
          const c = buildSeededComposition(seed, arch, base, coverage, { veil: 0.3 });
          let upper = 0;
          const primaryCount = arch === 'close_overhang' ? 1 : Math.min(5, c.heroCount);
          for (let i = 0; i < primaryCount; i++) {
            const j = i * 4;
            const dist = Math.hypot(c.heroA[j]!, c.heroA[j + 1]!);
            assert.ok(dist >= (arch === 'close_overhang' ? 9500 : 7500) - 0.01);
            assert.ok(dist <= (arch === 'close_overhang' ? 14500 : 16000) + 0.01);
            for (let k = c.heroB[j]!; k < c.heroB[j]! + c.heroB[j + 1]!; k++) {
              const y = c.lobes[k * 4 + 1]!, r = c.lobes[k * 4 + 3]!;
              upper = Math.max(upper, Math.atan2(y + r, dist));
              if (arch === 'mid_sky_towers') assert.ok(y - r > 2000);
            }
            if (c.heroC[j + 3]) upper = Math.max(upper, Math.atan2(c.heroC[j]! + c.heroC[j + 2]!, dist));
          }
          assert.ok(upper > 25 * Math.PI / 180, `${arch}/${seed}/${coverage}/${base}: ${upper}`);
        }
      }
    }
  }
});

test('no weather or seed can stack a stalk-and-cap storm tower', () => {
  for (const arch of CONCRETE_ARCHETYPES as readonly ConcreteSkyArchetypeId[]) {
    for (let seed = 0; seed < 128; seed++) {
      for (const coverage of [0.16, 0.38, 0.62, 0.88, 0.96]) {
        const c = buildSeededComposition(seed, arch, 1200, coverage, { veil: 0.4 });
        for (let i = 0; i < c.heroCount; i++) {
          const j = i * 4, floor = c.heroB[j + 3]!;
          const discs: [number, number, number][] = [];
          for (let k = c.heroB[j]!; k < c.heroB[j]! + c.heroB[j + 1]!; k++) {
            discs.push([Math.hypot(c.lobes[k * 4]!, c.lobes[k * 4 + 2]!), c.lobes[k * 4 + 1]!, c.lobes[k * 4 + 3]!]);
          }
          let top = Math.max(...discs.map(([, y, r]) => y + r));
          if (c.heroC[j + 3]) top = Math.max(top, c.heroC[j]! + c.heroC[j + 2]!);
          // Horizontal reach of the whole formation at one altitude.
          const reach = (y: number) => {
            let out = 0;
            for (const [x, cy, r] of discs) if (Math.abs(y - cy) < r) out = Math.max(out, x + Math.sqrt(r * r - (y - cy) ** 2));
            const dy = c.heroC[j + 3] ? Math.abs(y - c.heroC[j]!) / c.heroC[j + 2]! : 1;
            return dy < 1 ? Math.max(out, c.heroC[j + 1]! * Math.sqrt(1 - dy * dy)) : out;
          };
          const at = (from: number, to: number) => Math.max(...Array.from({ length: 24 }, (_, s) => reach(floor + (top - floor) * lerpUnit(from, to, s / 23))));
          const low = at(0, 0.5), high = at(0.5, 1), id = `${arch}/${seed}/${coverage}/${i}`;
          assert.ok(top - floor < 1.4 * low, `${id}: taller than a rolling bank (${top - floor} over ${low})`);
          assert.ok(high <= low * 1.02, `${id}: overhanging cap (${high} over ${low})`);
        }
      }
    }
  }
});

test('formations spread from the rim through the mid and upper sky', () => {
  const elevation = (c: ReturnType<typeof buildSeededComposition>, i: number) =>
    Math.atan2(c.heroB[i * 4 + 3]!, Math.hypot(c.heroA[i * 4]!, c.heroA[i * 4 + 1]!)) * 180 / Math.PI;
  for (const arch of CONCRETE_ARCHETYPES as readonly ConcreteSkyArchetypeId[]) {
    for (let seed = 0; seed < 128; seed++) {
      const c = buildSeededComposition(seed, arch, 1250, 0.38, { veil: 0.4 });
      const heights = Array.from({ length: c.heroCount }, (_, i) => elevation(c, i));
      const lifted = heights.filter(el => el >= 8).length;
      assert.ok(lifted * 2 >= heights.length, `${arch}/${seed}: pinned to the horizon ${heights}`);
      assert.ok(Math.max(...heights) >= 17, `${arch}/${seed}: empty upper sky ${heights}`);
      assert.ok(Math.max(...heights) - Math.min(...heights) >= 6, `${arch}/${seed}: one flat row ${heights}`);
    }
  }
});

test('weather auto pools resolve every registered archetype and preserve unknown fallback', () => {
  assert.equal(CONCRETE_ARCHETYPES.length, 9);
  for (const [weather, pool] of Object.entries(WEATHER_ARCHETYPE_POOLS)) {
    const seen = new Set<string>();
    for (let seed = 0; seed < 512; seed++) {
      const arch = resolveArchetype(seed, 'auto', weather);
      assert.ok(pool.includes(arch));
      assert.equal(resolveArchetype(seed, 'unknown-future-archetype', weather), arch);
      seen.add(arch);
    }
    assert.deepEqual(seen, new Set(pool));
  }
  for (const arch of ['close_overhang', 'mid_sky_towers']) {
    assert.equal(resolveArchetype(1, arch, 'clear'), arch);
    assert.ok(CONCRETE_ARCHETYPES.includes(resolveArchetype(1, 'auto', 'unknown-weather')));
    assert.ok(archetypeTraits(arch, 0.4, 'clear').bankScale < 1);
  }
});
