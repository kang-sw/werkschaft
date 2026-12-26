import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createGroundRegistry, createDefaultGroundRegistry, defaultGroundRegistry, DEFAULT_GROUND_ID, resolveGroundId } from './ground-registry.ts';
import type { GroundAdapter } from './types.ts';

test('default registry opens on pasture and keeps the neutral fallback', () => {
  assert.equal(DEFAULT_GROUND_ID, 'pasture');
  assert.equal(defaultGroundRegistry.has(DEFAULT_GROUND_ID), true);
  assert.deepEqual(defaultGroundRegistry.list(), ['neutral', 'pasture', 'gyeonghoeru', 'alps', 'thaw', 'granada', 'namsan', 'alhambra', 'gwangalli']);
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

test('an unknown or absent ground id resolves to the default ground', () => {
  assert.equal(resolveGroundId(defaultGroundRegistry, 'alps'), 'alps');
  assert.equal(resolveGroundId(defaultGroundRegistry, 'retired-ground'), DEFAULT_GROUND_ID);
  assert.equal(resolveGroundId(defaultGroundRegistry, undefined), DEFAULT_GROUND_ID);
});

test('a registry without the default keeps the requested id so creation still rejects it', () => {
  const registry = createGroundRegistry({ custom: () => ({ id: 'custom' } as GroundAdapter) });
  const id = resolveGroundId(registry, 'retired-ground');
  assert.equal(id, 'retired-ground');
  assert.throws(() => registry.create(id, {} as WebGL2RenderingContext), /Unknown ground id: retired-ground/);
});
