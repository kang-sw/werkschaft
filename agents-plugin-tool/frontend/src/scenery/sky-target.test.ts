import test from 'node:test';
import assert from 'node:assert/strict';
import {fakeGL} from './testing/sky-fixture.ts';
import {createUnitTargets} from './sky-tier.ts';
import {resolveSkyProfile} from './sky-profile.ts';

for (const extension of [null, 'EXT_color_buffer_float', 'EXT_color_buffer_half_float']) {
  for (const failAt of (extension ? [0, 1, 2, 3] : [0])) {
    test(`cloud targets extension=${extension} incomplete=${failAt}`, () => {
      const fixture = fakeGL();
      let checks = 0;
      const gl = new Proxy(fixture.gl, {
        get(target, key) {
          if (key === 'getExtension') return (name: string) => name === extension ? {} : null;
          if (key === 'checkFramebufferStatus') return () => ++checks === failAt ? 0 : target.FRAMEBUFFER_COMPLETE;
          return Reflect.get(target, key);
        },
      });
      const unit = createUnitTargets(gl, resolveSkyProfile(), 1);
      const half = fixture.calls.filter(c => c.name === 'texImage2D');
      const byte = fixture.calls.filter(c => c.name === 'texStorage2D');
      if (extension && !failAt) {
        assert.equal(half.length, 3);
        assert.equal(byte.length, 0);
        for (const call of half) {
          assert.equal(call.args[2], gl.RGBA16F);
          assert.equal(call.args[7], gl.HALF_FLOAT);
        }
      } else {
        assert.equal(byte.length, 3);
        assert.equal(half.length, extension ? failAt : 0);
        for (const call of byte) assert.equal(call.args[2], gl.RGBA8);
      }
      const deletedTextures = fixture.calls.filter(c => c.name === 'deleteTexture').map(c => c.args[0]);
      const deletedFramebuffers = fixture.calls.filter(c => c.name === 'deleteFramebuffer').map(c => c.args[0]);
      assert.equal(new Set(deletedTextures).size, extension ? failAt : 0);
      assert.equal(new Set(deletedFramebuffers).size, extension ? failAt : 0);
      if (failAt) {
        assert.deepEqual(new Set(deletedTextures), new Set(half.map(c => c.texture)));
        const attached = fixture.calls.filter(c => c.name === 'framebufferTexture2D');
        assert.deepEqual(new Set(deletedFramebuffers), new Set(attached.slice(0, failAt).map(c => c.framebuffer)));
      }
      for (const t of [unit.A, unit.B, unit.S]) {
        assert.ok(!deletedTextures.includes(t.tex));
        assert.ok(!deletedFramebuffers.includes(t.fbo));
      }
    });
  }
}
