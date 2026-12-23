import {finite, smoothstep} from './math-utils.ts';
import {LAYER_COUNT, SNIPPET_UNIFORMS, } from './sky-shaders.ts';

import {seedOffsetsFor, PRESET_DATA, SHADOW_UNIT, LAYER_TINTS} from './sky-presets.ts';

import type {SkyCameraState} from './types.ts';
import type {SkyDrawContext} from './sky-engine-types.ts';
// Keep the residual small across a 360-degree wrap. `turn` is a full turn in
// atlas widths: 2 for the mirrored half turns, more for a narrower forward window.
export function phaseDelta(display: number, baked: number, turn = 1) {
  const delta = display - baked;
  return delta - turn * Math.round(delta / turn);
}

const TURN = 2 * Math.PI;

export function createSkyDraw(gl: WebGL2RenderingContext, ctx: SkyDrawContext) {
  const shadowRotation = new Float32Array(16);
  function displayTexture(index: number, previous = false): WebGLTexture | null {
    if (!ctx.res || ctx.contextDirty || ctx.disposed) return null;
    if (!ctx.ready) return index === SHADOW_UNIT ? ctx.res.fallbackShadow : ctx.res.fallbackLayer;
    if (index === 2) return ctx.res.air.view.tex;
    const unit = ctx.res.units[index];
    if (!unit) return index === SHADOW_UNIT ? ctx.res.fallbackShadow : ctx.res.fallbackLayer;
    return previous ? unit.A.tex : unit.B.tex;
  }

  function bindSamplers(glArg: WebGL2RenderingContext, program: WebGLProgram | {program: WebGLProgram}, firstTextureUnit = 0, prevTextureUnit = firstTextureUnit + 5) {
    const g = glArg || gl;
    const prog = 'program' in program ? program.program : program;
    const first = Math.max(0, Math.floor(finite(Number(firstTextureUnit), 0)));
    const prev = Math.max(0, Math.floor(finite(Number(prevTextureUnit), first + 5)));
    const end = Math.max(first + 5, prev + 4);
    if (!prog || !g || g.isContextLost()) return end;
    let loc = ctx.locCache.get(prog);
    if (!loc) {
      loc = {};
      for (const name of SNIPPET_UNIFORMS) loc[name] = g.getUniformLocation(prog, name);
      ctx.locCache.set(prog, loc);
    }
    const active = g.getParameter(g.ACTIVE_TEXTURE);
    g.useProgram(prog);
    for (let k = 0; k < 5; k++) {
      g.activeTexture(g.TEXTURE0 + first + k);
      g.bindTexture(g.TEXTURE_2D, displayTexture(k));
    }
    const previousIndices = [0, 1, 3, SHADOW_UNIT];
    for (let k = 0; k < previousIndices.length; k++) {
      g.activeTexture(g.TEXTURE0 + prev + k);
      g.bindTexture(g.TEXTURE_2D, displayTexture(previousIndices[k]!, true));
    }
    g.activeTexture(active);
    ['uCloudPrev0', 'uCloudPrev1', 'uCloudPrev3', 'uCloudShadowPrev'].forEach((name, k) => {
      if (loc[name] != null) g.uniform1i(loc[name]!, prev + k);
    });
    if (loc.uCloudFade != null) {
      const fade = (index: number) => smoothstep(0, 1, ctx.ready && !ctx.contextDirty ? ctx.res?.units[index]?.fade ?? 1 : 1);
      g.uniform4f(loc.uCloudFade, fade(0), fade(1), fade(3), fade(SHADOW_UNIT));
    }
    ['uCloudLayer0', 'uCloudLayer1', 'uCloudLayer2', 'uCloudLayer3', 'uCloudShadowMap'].forEach((name, k) => {
      if (loc[name]! != null) g.uniform1i(loc[name]!, first + k);
    });

    const P = PRESET_DATA[ctx.params.preset]! || PRESET_DATA.summer!;
    const env = ctx.shown, pal = env.palette;
    const rainInt = env.precipType === 1 ? env.precipIntensity : 0.0;
    const units = ctx.res?.units;
    const shift = (i: number, bank: 'A' | 'B') =>
      phaseDelta(ctx.layerShift(i), units?.[i]?.[bank].snapshot?.bakedPhase ?? 0, TURN / ctx.profile.layers[i]!.period);
    if (loc.uLayerShift) g.uniform4f(loc.uLayerShift, shift(0,'B'), shift(1,'B'), 0, shift(3,'B'));
    if (loc.uLayerPeriod) g.uniform4f(loc.uLayerPeriod, ...ctx.profile.layers.map(layer => layer.period) as [number, number, number, number]);
    if (loc.uPreviousShift) g.uniform4f(loc.uPreviousShift, shift(0,'A'), shift(1,'A'), 0, shift(3,'A'));
    if (loc.uEncodedBanks) {
      const encoded = (i: number) => units?.[i]?.B.halfFloat ? 0 : 1;
      g.uniform4f(loc.uEncodedBanks, encoded(0), encoded(1), ctx.res?.air.view.halfFloat ? 0 : 1, encoded(3));
    }
    // Every camera here sees about 0.9 radians top to bottom, so the backing height gives the pixel.
    if (loc.uPixelAngle) g.uniform1f(loc.uPixelAngle, 0.9 / Math.max(240, finite(g.drawingBufferHeight, 900)));
    if (loc.uMoonDir != null) g.uniform3fv(loc.uMoonDir, ctx.moonDir);
    if (loc.uMoonColor != null) g.uniform3fv(loc.uMoonColor, ctx.moonColor);
    if (loc.uSunDir! != null) g.uniform3fv(loc.uSunDir!, env.sunW);
    if (loc.uWindVec! != null) g.uniform4f(loc.uWindVec!, ctx.windVec[0]!, ctx.windVec[1]!, ctx.effectiveWindSpeed(), ctx.simTime);
    if (loc.uGroundFog! != null) g.uniform4f(loc.uGroundFog!, pal.hazeColor[0]!, pal.hazeColor[1]!, pal.hazeColor[2]!, pal.fogDensity);
    if (loc.uSkyTint! != null) g.uniform4f(loc.uSkyTint!, pal.ambientSky[0]!, pal.ambientSky[1]!, pal.ambientSky[2]!, pal.exposure);
    if (loc.uHaze! != null) g.uniform1f(loc.uHaze!, env.haze);
    if (loc.uStyleWeights! != null) g.uniform3fv(loc.uStyleWeights!, ctx.styleWeights);
    if (loc.uCloudsEnabled! != null) g.uniform1f(loc.uCloudsEnabled!, ctx.params.cloudsEnabled ? 1.0 : 0.0);
    const hasLowClouds = !!(ctx.profile.enabledMask[1] || ctx.profile.enabledMask[2] || ctx.profile.enabledMask[3]);
    if (loc.uCloudDeckEnabled != null) g.uniform1f(loc.uCloudDeckEnabled, hasLowClouds ? 1.0 : 0.0);
    if (loc.uWeatherEnv! != null) g.uniform4f(loc.uWeatherEnv!, env.wetness, env.snowCover, rainInt, ctx.lightning);
    if (loc.uAtmosphereExt! != null) g.uniform4f(loc.uAtmosphereExt!, env.fogBoost, env.overcast, env.nightFactor, env.precipType);
    if (loc.uSeasonTint! != null) g.uniform4f(loc.uSeasonTint!, env.tint[0], env.tint[1], env.tint[2], env.seasonNumId);
    if (loc.uCloudMacro! != null) {
      const sOff = seedOffsetsFor(ctx.params.seed);
      g.uniform4f(loc.uCloudMacro!, env.coverage, env.deckBoost, sOff.macroPhase[0]!, sOff.macroPhase[1]!);
    }

    for (const [name, value] of [
      ['uCloudZenith', pal.zenith], ['uCloudMid', pal.mid], ['uCloudHorizon', pal.horizon],
      ['uCloudHaze', pal.hazeColor], ['uCloudSunColor', pal.cloudSun], ['uCloudAmbTop', pal.ambTop],
      ['uCloudAmbBottom', pal.ambBottom], ['uCloudBounce', pal.bounce], ['uCloudSunGlow', pal.sunGlow],
    ] as const) {
      if (loc[name]! != null) g.uniform3fv(loc[name]!, value);
    }
    if (loc.uCloudLook! != null) g.uniform4f(loc.uCloudLook!, P.silver, P.shafts, P.mist, pal.sunDisk);
    if (loc.uShadowRotation) {
      // Rotate the two projected shadows about the light's intersection
      // with each layer's representative height. Each map has its own origin.
      const extent = ctx.profile.shadowExtentM;
      for (let k = 0; k < 4; k++) {
        const snap = units?.[SHADOW_UNIT]?.[k < 2 ? 'B' : 'A'].snapshot;
        const near = k % 2 === 1;
        const layer = near ? 3 : 1;
        const phase = phaseDelta(ctx.layerShift(layer) * ctx.profile.layers[layer]!.period / TURN, snap?.shadowPhases[k % 2] ?? 0);
        const c = Math.cos(phase * TURN), s = Math.sin(phase * TURN);
        const h = snap ? (snap.base + (near ? 520 : 1800)) / (extent * Math.max(0.035,snap.light[1])) : 0;
        const x = (snap?.light[0] ?? 0) * h, z = (snap?.light[2] ?? 0) * h;
        shadowRotation[4*k] = c;
        shadowRotation[4*k+1] = s;
        shadowRotation[4*k+2] = (c-1)*x - s*z;
        shadowRotation[4*k+3] = s*x + (c-1)*z;
      }
      g.uniform4fv(loc.uShadowRotation, shadowRotation);
      g.uniform1f(loc.uShadowScale!, 1 / extent);
    }
    return end;
  }

  // Draws full-viewport sky backdrop at far depth (z = 1.0) with depthFunc(LEQUAL)
  // so hardware Early-Z skips all foreground occluded pixels.
  function drawSkyBackdrop(camera: SkyCameraState) {
    if (!ctx.res || ctx.disposed || gl.isContextLost()) return 0;
    const prog = ctx.res.backdrop;
    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(gl.LEQUAL);
    gl.depthMask(false);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.BLEND);
    gl.useProgram(prog.program);
    gl.bindVertexArray(ctx.res.vao);
    bindSamplers(gl, prog.program, 0);
    gl.uniform3fv(prog.u.uCamForward!, camera.forward);
    gl.uniform3fv(prog.u.uCamRight!, camera.right);
    gl.uniform3fv(prog.u.uCamUp!, camera.up);
    gl.uniform2f(prog.u.uCamTan!, camera.tanHalfX, camera.tanHalfY);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
    gl.depthMask(true);
    gl.depthFunc(gl.LESS);
    return 1;
  }

  // Ultra-lightweight instanced 3D rain/snow pass (1 DC when raining/snowing, 0 DC when dry or disabled).
  function drawPrecipitation(camera: SkyCameraState, enabled = ctx.params.precipEnabled) {
    if (ctx.precipCount <= 0 || !enabled || !ctx.res || ctx.disposed || gl.isContextLost()) return 0;
    const env = ctx.shown;
    if (env.precipType < 0.5 || env.precipIntensity <= 0.01) return 0;
    const prog = ctx.res.precip;
    const u = prog.u;
    const pal = env.palette;
    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(gl.LESS);
    gl.depthMask(false);
    gl.disable(gl.CULL_FACE);
    gl.enable(gl.BLEND);
    gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
    gl.useProgram(prog.program);
    gl.bindVertexArray(ctx.res.precipVao);
    if (u.uViewProj!) gl.uniformMatrix4fv(u.uViewProj!, false, camera.viewProj);
    if (u.uCamPos!) gl.uniform3fv(u.uCamPos!, camera.eye);
    if (u.uCamRight!) gl.uniform3fv(u.uCamRight!, camera.right);
    if (u.uCamUp!) gl.uniform3fv(u.uCamUp!, camera.up);
    if (u.uWindVec!) gl.uniform4f(u.uWindVec!, ctx.windVec[0]!, ctx.windVec[1]!, ctx.effectiveWindSpeed(), ctx.simTime);
    if (u.uPrecipParams!) gl.uniform4f(u.uPrecipParams!, env.precipType, env.precipIntensity, ctx.lightning, env.nightFactor);
    if (u.uSkyTintRGB!) gl.uniform3fv(u.uSkyTintRGB!, pal.ambientSky);
    if (u.uSunColor!) gl.uniform3fv(u.uSunColor!, pal.sunColor);
    gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, ctx.precipCount);
    gl.disable(gl.BLEND);
    gl.depthMask(true);
    gl.bindVertexArray(null);
    return 1;
  }

  // Draws the 4 cloud layer alpha strips + 3-channel parallax shadow map in screen space.
  function drawLayerMapsDebug(layout: {layers: [number, number, number, number][]; shadow?: [number, number, number, number]}, timeSec = ctx.simTime) {
    if (!ctx.res || ctx.disposed || gl.isContextLost() || !layout) return 0;
    const prog = ctx.res.debug;
    const du = prog.u;
    const info = ctx.getDebugInfo();
    const prevVp = gl.getParameter(gl.VIEWPORT);
    let draws = 0;

    gl.disable(gl.DEPTH_TEST);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.BLEND);
    gl.useProgram(prog.program);
    gl.bindVertexArray(ctx.res.vao);
    gl.activeTexture(gl.TEXTURE0);
    gl.uniform1i(du.uDTex!, 0);
    gl.uniform1f(du.uDTime!, timeSec);
    const textures = info.layerTextures || [];
    const shifts = info.layerShifts || [];
    const progress = info.tileCount ? Math.min(1, (info.tilesDone || 0) / info.tileCount) : 0;

    for (let i = 0; i < Math.min(LAYER_COUNT, layout.layers.length); i++) {
      if (i === 2) continue;
      const tex = textures[i]!;
      if (!tex) continue;
      const [x, y, w, h] = layout.layers[i]!;
      gl.viewport(x, y, w, h);
      gl.bindTexture(gl.TEXTURE_2D, tex);
      gl.uniform1i(du.uDMode!, 0);
      gl.uniform2f(du.uDSize!, w, h);
      gl.uniform1f(du.uDCursor!, Number(shifts[i]!) || 0);
      gl.uniform1f(du.uDActive!, info.activeBakeLayer === i ? 1 : 0);
      gl.uniform1f(du.uDProgress!, progress);
      gl.uniform3fv(du.uDTint!, LAYER_TINTS[i % LAYER_TINTS.length]!);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      draws++;
    }
    if (info.shadowTexture && layout.shadow) {
      const [x, y, w, h] = layout.shadow;
      gl.viewport(x, y, w, h);
      gl.bindTexture(gl.TEXTURE_2D, info.shadowTexture);
      gl.uniform1i(du.uDMode!, 1);
      gl.uniform2f(du.uDSize!, w, h);
      gl.uniform1f(du.uDActive!, 0);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      draws++;
    }
    gl.bindTexture(gl.TEXTURE_2D, null);
    if (prevVp) gl.viewport(prevVp[0]!, prevVp[1]!, prevVp[2]!, prevVp[3]!);
    return draws;
  }


return {displayTexture, bindSamplers, drawSkyBackdrop, drawPrecipitation, drawLayerMapsDebug};
}
