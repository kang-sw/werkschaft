import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildSeededComposition } from './sky-composition.ts';
import { CONCRETE_ARCHETYPES, WEATHER_ARCHETYPE_POOLS, resolveArchetype, archetypeTraits } from './sky-presets.ts';
import type { ConcreteSkyArchetypeId } from './types.ts';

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
