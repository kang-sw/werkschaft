import { pack } from './engine-fixtures.ts';
import type { ShaderPackManifest } from '../manifest-types.ts';

/** In-memory gallery-only pack; no browser transport or durable files. */
export function galleryPack(manifest: Partial<ShaderPackManifest> = {}) {
  return pack({
    id: 'pasture', name: 'Gallery fixture', slots: ['gallery'],
    camera: { gallery: { eye: [7, 8, 9], yawDeg: 20, pitchDeg: -10, fovYDeg: 65 } },
    cadence: { activeWhen: '0', activeFps: 30, idleFps: 6 },
    ...manifest,
  }, { 'out.glsl': '#include <ws/env.glsl>\nout vec4 o; void main(){o=vec4(uPointer.xy,uCamYaw,uCamPitch);}' });
}
