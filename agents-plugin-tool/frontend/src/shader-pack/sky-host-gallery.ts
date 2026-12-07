import type { createSkyBase } from "../scenery/sky-base.ts";
import { precipitationActive } from "../companion-stage/sky-adapter.ts";
import type { ShaderPackSkyHost, ShaderPackSkySpec } from "./engine-types.ts";
import { createSkyCamera, updateSkyCamera } from "./sky-camera.ts";

export type GallerySky = Pick<ReturnType<typeof createSkyBase>, "getEnvironmentFrame" | "isTransitioning"
  | "bindSamplers" | "getPackNoiseTexture" | "drawSkyBackdrop" | "drawPrecipitation">;

/** The gallery owns the instance's immutable profile/layers and steps its bakes
 * before ground rendering. Selection enables pack slots only: it cannot
 * replace that profile or enable layers absent from the existing instance.
 * Context restoration also belongs to the gallery, which replaces this host. */
export function createGallerySkyHost(sky: GallerySky, gl: WebGL2RenderingContext): ShaderPackSkyHost {
  let selected: ShaderPackSkySpec | null = null;
  const camera = createSkyCamera();
  const binding = { bindSamplers: (program: WebGLProgram, firstUnit = 0, prevUnit?: number) => sky.bindSamplers(gl, program, firstUnit, prevUnit),
    getNoiseTexture: () => sky.getPackNoiseTexture() };
  return {
    select(spec) { selected = spec; },
    update() { return selected ? sky.getEnvironmentFrame() : null; },
    binding: () => selected ? binding : null,
    drawBackdrop(view) { if (selected?.sky) sky.drawSkyBackdrop(updateSkyCamera(camera, view)); },
    drawPrecipitation(view) {
      if (!selected?.precip || !precipitationActive(view.environment)) return false;
      return sky.drawPrecipitation(updateSkyCamera(camera, view), true) > 0;
    },
    precipitationActive: () => !!selected?.precip && precipitationActive(sky.getEnvironmentFrame()),
    busy: () => !!selected && sky.isTransitioning(),
  };
}
