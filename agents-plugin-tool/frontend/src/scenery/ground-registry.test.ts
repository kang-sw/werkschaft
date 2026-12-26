import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createGroundRegistry, createDefaultGroundRegistry, defaultGroundRegistry, DEFAULT_GROUND_ID } from './ground-registry.ts';
import type { GroundAdapter } from './types.ts';

test('default registry registers meadow as Scenario #1 and neutral fallback', () => {
  assert.equal(DEFAULT_GROUND_ID, 'meadow');
  assert.equal(defaultGroundRegistry.has(DEFAULT_GROUND_ID), true);
  assert.deepEqual(defaultGroundRegistry.list(), ['meadow', 'neutral', 'pasture', 'gyeonghoeru', 'alps', 'thaw', 'granada', 'namsan', 'alhambra', 'gwangalli']);
  assert.notEqual(createDefaultGroundRegistry(), defaultGroundRegistry);
});

test('custom registration forwards context and returns adapter', () => {
  const gl = {} as WebGL2RenderingContext;
  const adapter = { id: 'custom' } as GroundAdapter;
  const registry = createGroundRegistry({ initial: () => adapter });
  registry.register('custom', context => {
    assert.equal(context, gl);
    return adapter;
  });
  assert.equal(registry.has('custom'), true);
  assert.equal(registry.has('missing'), false);
  assert.equal(registry.create('custom', gl), adapter);
  assert.deepEqual(registry.list(), ['initial', 'custom']);
  const snapshot = registry.list();
  registry.register('later', () => adapter);
  assert.deepEqual(snapshot, ['initial', 'custom']);
});

test('duplicate and invalid registrations and unknown creation are descriptive errors', () => {
  const registry = createGroundRegistry({ custom: () => ({ id: 'custom' } as GroundAdapter) });
  assert.throws(() => registry.register('custom', () => ({} as GroundAdapter)), /already registered: custom/);
  for (const id of ['', ' ', 'Bad', 'bad id', '../bad']) {
    assert.throws(() => registry.register(id, () => ({} as GroundAdapter)), /Invalid ground id/);
  }
  assert.throws(() => registry.create('missing', {} as WebGL2RenderingContext), /Unknown ground id: missing/);
  assert.deepEqual(createGroundRegistry().list(), []);
});
