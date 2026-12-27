import test, { beforeEach, afterEach, mock } from 'node:test';
import assert from 'node:assert/strict';
import { mount } from './scenery-host.ts';
import { packHostFixture } from './testing/pack-host-fixture.ts';
import { galleryPack } from '../shader-pack/testing/gallery-fixture.ts';

beforeEach(() => { mock.method(performance, 'now', () => 1000); });
afterEach(() => { mock.restoreAll(); });

test('a failed quarantine rebuild keeps the safe ground; a later rebuild leaves it', async () => {
  const f = packHostFixture(), h = mount({ ...f.options, reduced: false });
  assert.equal(h.isReady(), true, JSON.stringify(h.getInitStats()));
  h.setPresentation({ visible: true, width: 320, height: 180 }); f.frame(0);
  f.sky.isTransitioning = () => false;
  const events: string[] = []; h.onShaderPackEvent(e => events.push(e.type));
  const source = galleryPack();
  source.text['out.glsl'] = source.text['out.glsl']!.replace('void main(){', 'void main(){float q=0.123457;');
  assert.equal((await h.setShaderPack(source))?.ok, true); f.frame(34);
  for (let i = 0; i < 2; i++) {
    f.canvas.dispatchEvent(new Event('webglcontextlost', { cancelable: true }));
    f.canvas.dispatchEvent(new Event('webglcontextrestored')); f.frame(68 + i * 34);
  }
  assert.ok(events.includes('quarantine'));
  f.r.options.failCompile = '0.123457'; events.length = 0;
  h.clearQuarantine(); f.order.length = 0; f.frame(150);
  assert.deepEqual(events, ['error']);
  assert.equal(h.getStats().pack, null);
  assert.ok(f.order.includes('ground'), 'a failed rebuild keeps drawing the safe ground');
  f.r.options.failCompile = undefined; events.length = 0;
  h.clearQuarantine(); f.order.length = 0; f.frame(184);
  assert.deepEqual(events, ['committed']);
  assert.equal(h.getStats().pack?.id, 'pasture');
  assert.equal(f.order.includes('ground'), false, 'the committed rebuild replaces the safe ground');
  h.dispose();
});
