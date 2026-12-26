import assert from 'node:assert/strict';
import test, { mock } from 'node:test';
import { mount } from './scenery-host.ts';
import { packHostFixture } from './testing/pack-host-fixture.ts';
import { galleryPack } from '../shader-pack/testing/gallery-fixture.ts';

test('gallery canvas hook reaches renderFrame watchdog and clearQuarantine resumes the pack', async () => {
  mock.method(performance, 'now', () => 1000);
  const f = packHostFixture(), h = mount(f.options);
  try {
    h.setPresentation({ visible: true, width: 320, height: 180 }); f.frame(0);
    await h.setShaderPack(galleryPack());
    const canvas = f.canvas as unknown as { __wsShaderPackFrameCost(ms: number): void };
    const descriptor = Object.getOwnPropertyDescriptor(canvas, '__wsShaderPackFrameCost')!;
    assert.equal(descriptor.enumerable, false); assert.equal(descriptor.configurable, true);
    const events: string[] = []; h.onShaderPackEvent(event => events.push(event.type));
    canvas.__wsShaderPackFrameCost(250);
    for (const time of [34, 68, 102]) f.frame(time);
    assert.ok(events.includes('quarantine')); assert.equal(h.getStats().pack, null);
    canvas.__wsShaderPackFrameCost(0); h.clearQuarantine(); f.frame(136);
    assert.equal(h.getStats().pack?.id, 'pasture');
  } finally { h.dispose(); mock.restoreAll(); }
});
