import { runInitSync, runInitAsync, trackInitResources, withInitGeometry } from './init-tasks.ts';
import type { InitTasks } from './init-tasks.ts';
import { compileProgramSteps } from './math-utils.ts';
import type { GroundAdapter, GroundCameraDefaults, GroundLayerToggles, QualityId, SkyCameraState, SkyBaseGroundView } from './types.ts';
import { MEADOW_EYE_HEIGHT, GRASS_COUNTS, RIBBON_COUNTS, createAlpineHeightfield, MIRROR_UNIT, buildTerrainMeshSteps, buildShoreStones, buildLakeMesh, buildMirrorTexture, buildBirdFlock, buildBladeTemplate, buildMeadowRibbonTemplate, buildSpruceTemplate, buildGrassInstances, buildRibbonInstances, paintMirrorTrees } from './ground-meadow-terrain.ts';
import { TERRAIN_VS, TERRAIN_FS, GRASS_VS, GRASS_FS } from './ground-meadow-shaders.ts';
import { RIBBON_VS, RIBBON_FS, LAKE_VS, LAKE_FS, BIRDS_VS, BIRDS_FS } from './ground-meadow-shaders-extra.ts';
export function createMeadowGround(gl: WebGL2RenderingContext, options: { quality?: QualityId } = {}): GroundAdapter {
  return runInitSync(createMeadowGroundSteps(gl, options));
}
export function createMeadowGroundAsync(gl: WebGL2RenderingContext, options: { quality?: QualityId } = {}, tasks: InitTasks = {}): Promise<GroundAdapter> {
  return runInitAsync(createMeadowGroundSteps(gl, options, tasks), tasks);
}
function* createMeadowGroundSteps(gl: WebGL2RenderingContext, options: { quality?: QualityId }, tasks: InitTasks = {}): Generator<string, GroundAdapter, void> {
  const resources = trackInitResources(gl), buildGL = resources.gl;
  const staged = !!tasks.signal;
  let complete = false;
  try {
    const hf = createAlpineHeightfield();
    const eyeGroundY = hf.H(0, 0);

    yield 'meadow heightfield';
    const terrainProg = yield* compileProgramSteps(buildGL, TERRAIN_VS, TERRAIN_FS, 'meadow-terrain', tasks.parallelCompile);
    const grassProg = yield* compileProgramSteps(buildGL, GRASS_VS, GRASS_FS, 'meadow-grass', tasks.parallelCompile);
    const ribbonProg = yield* compileProgramSteps(buildGL, RIBBON_VS, RIBBON_FS, 'meadow-ribbons', tasks.parallelCompile);
    const lakeProg = yield* compileProgramSteps(buildGL, LAKE_VS, LAKE_FS, 'meadow-lake', tasks.parallelCompile);
    const birdProg = yield* compileProgramSteps(buildGL, BIRDS_VS, BIRDS_FS, 'meadow-birds', tasks.parallelCompile);

    const { mirror, crests, ...terrain } = yield* buildTerrainMeshSteps(buildGL, hf, staged);
    yield 'meadow terrain mesh';
    const stones = withInitGeometry(buildGL, staged, () => buildShoreStones(buildGL, hf));
    yield 'meadow shore stones';
    const { lake, birds, mainTpl, accentTpl, ribbonTpl, spruceTpl, coniferTpl } = withInitGeometry(buildGL, staged, () => {
      const lake = buildLakeMesh(buildGL);
      const birds = buildBirdFlock(buildGL, 28);
      // Both meshes leave the default VAO bound. Templates upload indices
      // through that VAO, whose element binding survives a VAO switch.
      const element = staged ? gl.getParameter(gl.ELEMENT_ARRAY_BUFFER_BINDING) : null;
      try {
        const mainTpl = buildBladeTemplate(buildGL, 3);
        const accentTpl = buildBladeTemplate(buildGL, 1);
        const ribbonTpl = buildMeadowRibbonTemplate(buildGL);
        const spruceTpl = buildSpruceTemplate(buildGL);
        const coniferTpl = buildSpruceTemplate(buildGL, 6);
        return { lake, birds, mainTpl, accentTpl, ribbonTpl, spruceTpl, coniferTpl };
      } finally {
        if (staged && !gl.isContextLost()) gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, element);
      }
    });
    yield 'meadow lake birds templates';

    let currentQuality: QualityId | null = null;
    let grass: ReturnType<typeof buildGrassInstances> | null = null;
    let ribbons: ReturnType<typeof buildRibbonInstances> | null = null;
    let disposed = false;

    function disposeFoliage() {
      if (grass) {
        gl.deleteVertexArray(grass.main.vao);
        for (const b of grass.main.buffers) gl.deleteBuffer(b);
        gl.deleteVertexArray(grass.accent.vao);
        for (const b of grass.accent.buffers) gl.deleteBuffer(b);
        grass = null;
      }
      if (ribbons) {
        for (const b of ribbons.batches) gl.deleteVertexArray(b.vao);
        for (const b of ribbons.buffers) gl.deleteBuffer(b);
        ribbons = null;
      }
    }

    function setQuality(quality: QualityId) {
      const q = GRASS_COUNTS[quality] ? quality : 'balanced';
      if (q === currentQuality && grass && ribbons) return;
      disposeFoliage();
      currentQuality = q;
      grass = buildGrassInstances(gl, hf, GRASS_COUNTS[q], mainTpl, accentTpl);
      ribbons = buildRibbonInstances(gl, hf, RIBBON_COUNTS[q], ribbonTpl, spruceTpl, coniferTpl, crests);
    }

    const quality = options.quality || 'balanced';
    const initialQuality = GRASS_COUNTS[quality] ? quality : 'balanced';
    currentQuality = initialQuality;
    grass = withInitGeometry(buildGL, staged, () =>
      buildGrassInstances(buildGL, hf, GRASS_COUNTS[initialQuality], mainTpl, accentTpl));
    yield 'meadow grass instances';
    ribbons = withInitGeometry(buildGL, staged, () =>
      buildRibbonInstances(buildGL, hf, RIBBON_COUNTS[initialQuality], ribbonTpl, spruceTpl, coniferTpl, crests));
    yield 'meadow ribbon instances';
    // Trees keep their places in every quality, so one bake serves them all.
    paintMirrorTrees(mirror, ribbons.placement);
    const mirrorTexture = buildMirrorTexture(buildGL, mirror);
    yield 'meadow mirror texture';

    function getCameraDefaults(): GroundCameraDefaults {
      return {
        eye: [0, eyeGroundY + MEADOW_EYE_HEIGHT, 0],
        yaw: 0,
        pitch: 0.035,
        fovYDeg: 52,
      };
    }

    function render(camera: SkyCameraState, skyBase: SkyBaseGroundView, layers: GroundLayerToggles = {}) {
      if (disposed || gl.isContextLost()) return { drawCalls: 0, grassInstances: 0, heroInstances: 0, ribbonInstances: 0 };
      const env = skyBase.getEnvironmentState();
      let drawCalls = 0;
      let grassDrawn = 0;
      let ribbonDrawn = 0;

      gl.enable(gl.DEPTH_TEST);
      gl.depthMask(true);
      gl.depthFunc(gl.LESS);
      gl.disable(gl.BLEND);

      // Blades, trees and stones go first. They hide ground whose pixels cost
      // more to shade than their own.
      if (layers.grass !== false && grass) {
        gl.disable(gl.CULL_FACE);
        gl.useProgram(grassProg.program);
        skyBase.bindSamplers(gl, grassProg.program, 0);
        gl.uniformMatrix4fv(grassProg.u.uViewProj ?? null, false, camera.viewProj);
        gl.uniform3fv(grassProg.u.uCamPos ?? null, camera.eye);
        gl.uniform3fv(grassProg.u.uSunColor ?? null, env.sunColor);
        gl.uniform3fv(grassProg.u.uAmbientColor ?? null, env.ambientColor);

        gl.uniform1f(grassProg.u.uKind ?? null, 0.0);
        gl.bindVertexArray(grass.main.vao);
        gl.drawElementsInstanced(gl.TRIANGLES, grass.main.indexCount, gl.UNSIGNED_SHORT, 0, grass.main.count);
        drawCalls++;
        grassDrawn += grass.main.count;

        gl.uniform1f(grassProg.u.uKind ?? null, 1.0);
        gl.bindVertexArray(grass.accent.vao);
        gl.drawElementsInstanced(gl.TRIANGLES, grass.accent.indexCount, gl.UNSIGNED_SHORT, 0, grass.accent.count);
        drawCalls++;
        grassDrawn += grass.accent.count;
      }

      if (layers.ribbons !== false && ribbons) {
        gl.disable(gl.CULL_FACE);
        gl.useProgram(ribbonProg.program);
        skyBase.bindSamplers(gl, ribbonProg.program, 0);
        gl.uniformMatrix4fv(ribbonProg.u.uViewProj ?? null, false, camera.viewProj);
        gl.uniform3fv(ribbonProg.u.uCamPos ?? null, camera.eye);
        gl.uniform3fv(ribbonProg.u.uSunColor ?? null, env.sunColor);
        gl.uniform3fv(ribbonProg.u.uAmbientColor ?? null, env.ambientColor);
        for (const batch of ribbons.batches) {
          gl.bindVertexArray(batch.vao);
          gl.drawElementsInstanced(gl.TRIANGLES, batch.indexCount, gl.UNSIGNED_SHORT, 0, batch.count);
          drawCalls++;
        }
        ribbonDrawn = ribbons.count;
      }

      if (layers.terrain !== false) {
        gl.enable(gl.CULL_FACE);
        gl.cullFace(gl.BACK);
        gl.useProgram(terrainProg.program);
        skyBase.bindSamplers(gl, terrainProg.program, 0);
        gl.uniformMatrix4fv(terrainProg.u.uViewProj ?? null, false, camera.viewProj);
        gl.uniform3fv(terrainProg.u.uCamPos ?? null, camera.eye);
        gl.uniform3fv(terrainProg.u.uSunColor ?? null, env.sunColor);
        gl.uniform3fv(terrainProg.u.uAmbientColor ?? null, env.ambientColor);
        gl.bindVertexArray(stones.vao);
        gl.drawElements(gl.TRIANGLES, stones.count, gl.UNSIGNED_INT, 0);
        gl.bindVertexArray(terrain.vao);
        const range = terrain.visibleRange(camera);
        gl.drawElements(gl.TRIANGLES, range.count, gl.UNSIGNED_INT, range.offset);
        drawCalls += 2;
      }

      if (layers.lake !== false) {
        gl.disable(gl.CULL_FACE);
        gl.useProgram(lakeProg.program);
        skyBase.bindSamplers(gl, lakeProg.program, 0);
        gl.uniformMatrix4fv(lakeProg.u.uViewProj ?? null, false, camera.viewProj);
        gl.uniform3fv(lakeProg.u.uCamPos ?? null, camera.eye);
        gl.uniform3fv(lakeProg.u.uSunColor ?? null, env.sunColor);
        gl.uniform3fv(lakeProg.u.uAmbientColor ?? null, env.ambientColor);
        const active = gl.getParameter(gl.ACTIVE_TEXTURE);
        gl.activeTexture(gl.TEXTURE0 + MIRROR_UNIT);
        gl.bindTexture(gl.TEXTURE_2D, mirrorTexture);
        gl.activeTexture(active);
        gl.uniform1i(lakeProg.u.uMirror ?? null, MIRROR_UNIT);
        // The terrain already holds the lit bed and water column. Lay the
        // reflection over it, and leave depth to the surface for the birds.
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
        gl.bindVertexArray(lake.vao);
        gl.drawElements(gl.TRIANGLES, lake.count, gl.UNSIGNED_SHORT, 0);
        gl.disable(gl.BLEND);
        drawCalls++;
      }

      if (layers.birds !== false && env.nightFactor < 0.8 && env.precipIntensity < 0.5 && env.fogBoost < 0.65) {
        gl.disable(gl.CULL_FACE);
        gl.useProgram(birdProg.program);
        skyBase.bindSamplers(gl, birdProg.program, 0);
        gl.uniformMatrix4fv(birdProg.u.uViewProj ?? null, false, camera.viewProj);
        gl.uniform3fv(birdProg.u.uCamPos ?? null, camera.eye);
        gl.uniform3fv(birdProg.u.uSunColor ?? null, env.sunColor);
        gl.uniform3fv(birdProg.u.uAmbientColor ?? null, env.ambientColor);
        gl.bindVertexArray(birds.vao);
        gl.drawArraysInstanced(gl.TRIANGLES, 0, birds.vertCount, birds.instanceCount);
        drawCalls++;
      }

      gl.bindVertexArray(null);
      return {
        drawCalls,
        grassInstances: grassDrawn + ribbonDrawn,
        heroInstances: grassDrawn,
        ribbonInstances: ribbonDrawn,
      };
    }

    function dispose() {
      if (disposed) return;
      disposed = true;
      if (!gl.isContextLost()) {
        disposeFoliage();
        for (const b of [
          mainTpl.vboVert, mainTpl.vboSub, mainTpl.ibo,
          accentTpl.vboVert, accentTpl.vboSub, accentTpl.ibo,
          ribbonTpl.vboVert, ribbonTpl.ibo,
          spruceTpl.vboVert, spruceTpl.ibo,
          coniferTpl.vboVert, coniferTpl.ibo,
        ]) {
          gl.deleteBuffer(b);
        }
        gl.deleteVertexArray(terrain.vao);
        for (const b of terrain.buffers) gl.deleteBuffer(b);
        gl.deleteVertexArray(stones.vao);
        for (const b of stones.buffers) gl.deleteBuffer(b);
        gl.deleteTexture(mirrorTexture);
        gl.deleteVertexArray(lake.vao);
        for (const b of lake.buffers) gl.deleteBuffer(b);
        gl.deleteVertexArray(birds.vao);
        for (const b of birds.buffers) gl.deleteBuffer(b);
        for (const p of [terrainProg, grassProg, ribbonProg, lakeProg, birdProg]) gl.deleteProgram(p.program);
      }
    }

    complete = true;
    return {
      id: 'meadow',
      label: '고산 초원',
      setQuality,
      getCameraDefaults,
      getGrassCount: () => (grass ? grass.totalInstances : 0) + (ribbons ? ribbons.count : 0),
      render,
      dispose,
    };
  } finally {
    if (complete) resources.release(); else resources.dispose();
  }
}
