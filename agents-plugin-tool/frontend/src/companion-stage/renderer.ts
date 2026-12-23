import { createStageSky, stageWeatherBinder, stageLighting, precipitationActive } from "./sky-adapter.ts";
import { createStagePrecip } from "./sky-precip.ts";
import type { SkyEnvironmentFrame } from "../scenery/types.ts";
import type { palette } from "./palette.ts";
import * as geometry from "./geometry.ts";
import * as woods from "./geometry-forest.ts";
import { FS_QUAD_VERT } from "./shader-common.ts";
import { FRAG_CLOUD, FRAG_OCEAN } from "./shader-sky.ts";
import * as meadow from "./shader-meadow.ts";
import * as downtown from "./geometry-city.ts";
import * as city from "./shader-city.ts";
import * as forest from "./shader-forest.ts";
import * as earth from "./shader-earth.ts";

export type Preset = "ocean" | "meadow" | "city" | "cloud" | "forest" | "earth";
export interface Frame {
  w: number;
  h: number;
  dpr: number;
  y: number;
  rows: number;
  win: [number, number, number, number];
  projection: [number, number, number, number];
  time: number;
  timeOfDay: number;
  tp: ReturnType<typeof palette>;
}

type Draw = (frame: Frame) => void;
type Attribute = [Float32Array, number[], number?];

function compile(gl: WebGL2RenderingContext, type: number, source: string) {
  const shader = gl.createShader(type);
  if (!shader) throw new Error("Stage shader allocation failed");
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const log = gl.getShaderInfoLog(shader);
    gl.deleteShader(shader);
    throw new Error(log ?? "Stage shader compilation failed");
  }
  return shader;
}

const triangle = new Float32Array([-1, -1, 3, -1, -1, 3]);
const quad = new Float32Array([-1, -1, 1, -1, 1, 1, -1, -1, 1, 1, -1, 1]);

export function createRenderer(gl: WebGL2RenderingContext) {
  const buffers = new Map<Float32Array | Uint16Array, WebGLBuffer>();
  const arrays: WebGLVertexArrayObject[] = [];
  const programs: WebGLProgram[] = [];
  const scenes = new Map<Preset, Draw>();
  const sky = createStageSky(gl);
  let environment: SkyEnvironmentFrame | null = null;
  let lighting: Frame["tp"] | null = null;
  let precip: ReturnType<typeof createStagePrecip> | null = null;

  function bind(target: number, data: Float32Array | Uint16Array) {
    const existing = buffers.get(data);
    if (existing) {
      gl.bindBuffer(target, existing);
      return;
    }
    const buffer = gl.createBuffer();
    if (!buffer) throw new Error("Stage buffer allocation failed");
    buffers.set(data, buffer);
    gl.bindBuffer(target, buffer);
    gl.bufferData(target, data, gl.STATIC_DRAW);
  }

  function program(vertex: string, fragment: string) {
    const p = gl.createProgram();
    if (!p) throw new Error("Stage program allocation failed");
    programs.push(p);
    const vs = compile(gl, gl.VERTEX_SHADER, vertex);
    try {
      const fs = compile(gl, gl.FRAGMENT_SHADER, fragment);
      gl.attachShader(p, vs);
      gl.attachShader(p, fs);
      gl.deleteShader(fs);
      gl.linkProgram(p);
    } finally {
      gl.deleteShader(vs);
    }
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) {
      throw new Error(gl.getProgramInfoLog(p) ?? "Stage program link failed");
    }
    return p;
  }

  function pass(vertex: string, fragment: string, attributes: Attribute[], count: number,
    instances = 0, indices?: Uint16Array, moteCamera?: [number, number, number, number, number, number?]) {
    const p = program(vertex, fragment);
    const vao = gl.createVertexArray();
    if (!vao) throw new Error("Stage vertex array allocation failed");
    arrays.push(vao);
    gl.bindVertexArray(vao);
    let index = 0;
    for (const [data, widths, divisor = 0] of attributes) {
      bind(gl.ARRAY_BUFFER, data);
      const stride = widths.reduce((sum, width) => sum + width, 0) * 4;
      let offset = 0;
      for (const width of widths) {
        gl.enableVertexAttribArray(index);
        gl.vertexAttribPointer(index, width, gl.FLOAT, false, stride, offset);
        gl.vertexAttribDivisor(index, divisor);
        index++;
        offset += width * 4;
      }
    }
    if (indices) bind(gl.ELEMENT_ARRAY_BUFFER, indices);
    gl.bindVertexArray(null);

    const bakedSky = fragment.includes("vec4 sampleBakedSkyRGBA");
    const weather = stageWeatherBinder(gl, p);
    const uniform = (name: string) => gl.getUniformLocation(p, name);
    const res = uniform("uRes"), dpr = uniform("uDpr"), time = uniform("uTime"), win = uniform("uWin");
    const proj = uniform("uProjection");
    const sunDir = uniform("uSunDir"), sunCol = uniform("uSunCol"), moonDir = uniform("uMoonDir"), moonCol = uniform("uMoonCol");
    const keyDir = uniform("uKeyDir"), keyCol = uniform("uKeyCol"), zen = uniform("uZen"), hor = uniform("uHor");
    const glow = uniform("uGlow"), amb = uniform("uAmb"), misc = uniform("uMisc");
    const camera = uniform("uCamPos"), tilt = uniform("uTilt"), far = uniform("uZFar");

    return (frame: Frame) => {
      const tp = lighting ?? frame.tp;
      gl.useProgram(p);
      if (bakedSky) sky.bind(p);
      if (environment) weather(environment);
      gl.uniform2f(res, frame.w, frame.h);
      gl.uniform1f(dpr, frame.dpr);
      gl.uniform1f(time, frame.time);
      gl.uniform4f(win, ...frame.win);
      gl.uniform4f(proj, ...frame.projection);
      if (!bakedSky) gl.uniform3f(sunDir, tp.sunDir[0]!, tp.sunDir[1]!, tp.sunDir[2]!);
      gl.uniform3f(sunCol, tp.sunCol[0]!, tp.sunCol[1]!, tp.sunCol[2]!);
      if (!bakedSky) gl.uniform3f(moonDir, tp.moonDir[0]!, tp.moonDir[1]!, tp.moonDir[2]!);
      gl.uniform3f(moonCol, tp.moonCol[0]!, tp.moonCol[1]!, tp.moonCol[2]!);
      gl.uniform3f(keyDir, tp.keyDir[0]!, tp.keyDir[1]!, tp.keyDir[2]!);
      gl.uniform3f(keyCol, tp.keyCol[0]!, tp.keyCol[1]!, tp.keyCol[2]!);
      gl.uniform3f(zen, tp.zen[0]!, tp.zen[1]!, tp.zen[2]!);
      gl.uniform3f(hor, tp.hor[0]!, tp.hor[1]!, tp.hor[2]!);
      gl.uniform3f(glow, tp.glow[0]!, tp.glow[1]!, tp.glow[2]!);
      gl.uniform3f(amb, tp.amb[0]!, tp.amb[1]!, tp.amb[2]!);
      gl.uniform4f(misc, tp.stars, tp.night, frame.timeOfDay, tp.mist);
      if (moteCamera) {
        const [x, y, rise, pitch, zFar, level = 0.02] = moteCamera;
        gl.uniform3f(camera, x, y + rise * frame.win[3], 0);
        gl.uniform1f(tilt, level + pitch * frame.win[3]);
        gl.uniform1f(far, zFar);
      }
      gl.bindVertexArray(vao);
      if (indices) gl.drawElementsInstanced(gl.TRIANGLES, indices.length, gl.UNSIGNED_SHORT, 0, instances);
      else if (instances) gl.drawArraysInstanced(gl.TRIANGLES, 0, count, instances);
      else gl.drawArrays(gl.TRIANGLES, 0, count);
    };
  }

  const base = (fragment: string) => pass(FS_QUAD_VERT, fragment, [[triangle, [2]]], 3);
  const billboard = (vs: string, fs: string, pos: Float32Array, vars: Float32Array, count: number,
    camera?: [number, number, number, number, number, number?]) =>
    pass(vs, fs, [[quad, [2]], [pos, [4], 1], [vars, [4], 1]], 6, count, undefined, camera);
  const mesh = (vs: string, fs: string, data: Float32Array, widths: number[], idx: Uint16Array,
    count: number, ...instanceData: Float32Array[]) =>
    pass(vs, fs, [[data, widths], ...instanceData.map((a): Attribute => [a, [4], 1])], 0, count, idx);

  function layered(background: Draw, solids: Draw[], particles?: Draw, cull = false, shadows?: Draw): Draw {
    return (frame) => {
      background(frame);
      gl.depthFunc(gl.LEQUAL);
      if (shadows) {
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ZERO, gl.SRC_COLOR);
        shadows(frame);
        gl.disable(gl.BLEND);
        gl.depthMask(true);
      }
      if (cull) gl.enable(gl.CULL_FACE);
      for (const draw of solids) draw(frame);
      gl.disable(gl.CULL_FACE);
      if (particles) {
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ONE, gl.ONE);
        particles(frame);
        gl.disable(gl.BLEND);
      }
    };
  }

  function build(preset: Preset): Draw {
    switch (preset) {
      case "ocean": return base(FRAG_OCEAN);
      case "cloud": return base(FRAG_CLOUD);
      case "meadow": {
        const d = geometry.generateMeadowInstances(), view = geometry.MEADOW_CAMERA;
        const grass = geometry.buildGrassBladeMesh(), flower = geometry.buildFlowerMesh(), cypress = geometry.buildCypressMesh();
        return layered(pass(meadow.MEADOW_BASE_VERT, meadow.MEADOW_BASE_FRAG, [[triangle, [2]]], 3), [
          mesh(meadow.MEADOW_GRASS_VERT, meadow.MEADOW_GRASS_FRAG, grass.verts, [3], grass.idx, d.grassN, d.gPos, d.gVar),
          mesh(meadow.MEADOW_CYPRESS_VERT, meadow.MEADOW_CYPRESS_FRAG, cypress.verts, [3], cypress.idx, d.treeN, d.tPos, d.tVar),
          mesh(meadow.MEADOW_FLOWER_VERT, meadow.MEADOW_FLOWER_FRAG, flower.verts, [3], flower.idx, d.flowerN, d.fPos, d.fVar),
        ], billboard(meadow.MOTE_VERT, meadow.MOTE_FRAG, d.mPos, d.mVar, d.moteN, [0, view.eye, view.climb, view.pitch, view.far, view.tilt]), false,
        billboard(meadow.MEADOW_SHADOW_VERT, meadow.MEADOW_SHADOW_FRAG, d.tPos, d.tVar, d.treeN));
      }
      case "city": {
        const d = downtown.generateCityInstances(), block = downtown.buildCityBlockMesh(), dome = downtown.buildCityDomeMesh();
        // Towers go first, so the sky, harbour and streets are only shaded where no tower stands.
        return layered(() => {}, [
          mesh(city.CITY_BLDG_VERT, city.CITY_BLDG_FRAG, block.data, [4, 3], block.idx, d.blockN, d.pos, d.dims, d.form, d.plant, d.shade),
          mesh(city.CITY_DOME_VERT, city.CITY_DOME_FRAG, dome.data, [4, 3], dome.idx, 1, d.domePos),
          base(city.CITY_BASE_FRAG),
        ], billboard(city.CITY_LIGHT_VERT, city.CITY_LIGHT_FRAG, d.lPos, d.lVar, d.lightN), true);
      }
      case "forest": {
        const d = woods.generateForestInstances(), ground = woods.buildFloorMesh(), bark = woods.buildBarkMesh(), frond = woods.buildFrondMesh();
        const screen = (vs: string, fs: string) => pass(vs, fs, [[triangle, [2]]], 3);
        const trunks = mesh(forest.FOREST_TRUNK_VERT, forest.FOREST_TRUNK_FRAG, bark.verts, [2], bark.idx, d.trunkN, d.tPos, d.tVar);
        const floor = mesh(forest.FOREST_FLOOR_VERT, forest.FOREST_FLOOR_FRAG, ground.verts, [2], ground.idx, 1);
        const shade = billboard(forest.FOREST_SHADE_VERT, forest.FOREST_SHADE_FRAG, d.tPos, d.tVar, d.trunkN);
        const beyond = screen(forest.FOREST_BASE_VERT, forest.FOREST_BASE_FRAG);
        const foliage = mesh(forest.FOREST_FROND_VERT, forest.FOREST_FROND_FRAG, frond.verts, [2], frond.idx, d.frondN, d.fPos, d.fShape, d.fLook);
        const shafts = screen(forest.FOREST_SHAFT_VERT, forest.FOREST_SHAFT_FRAG);
        const motes = billboard(forest.FOREST_MOTE_VERT, forest.FOREST_MOTE_FRAG, d.mPos, d.mVar, d.moteN);
        // Solids first, so the background is only shaded where nothing stands in front of it;
        // the floor takes its contact shade while it is alone, untested, so its curve cannot cut into it.
        return (frame) => {
          floor(frame);
          gl.depthMask(false);
          gl.enable(gl.BLEND);
          gl.blendFunc(gl.ZERO, gl.SRC_COLOR);
          shade(frame);
          gl.disable(gl.BLEND);
          gl.depthMask(true);
          gl.depthFunc(gl.LEQUAL);
          trunks(frame);
          gl.depthMask(false);
          beyond(frame);
          gl.enable(gl.BLEND);
          gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
          foliage(frame);
          gl.blendFunc(gl.ONE, gl.ONE);
          shafts(frame);
          motes(frame);
          gl.disable(gl.BLEND);
        };
      }
      case "earth": {
        const d = geometry.generateEarthOrbitInstances();
        return layered(base(earth.EARTH_FRAG), [], billboard(earth.EARTH_ORBIT_VERT, earth.EARTH_ORBIT_FRAG, d.pos, d.v, d.count));
      }
    }
  }

  return {
    setPreset: sky.setPreset,
    applyWeatherState: sky.applyWeatherState,
    setRuntimeBlend: sky.setRuntimeBlend,
    setAmbientPaused: sky.setAmbientPaused,
    needsActiveCadence: sky.needsActiveCadence,
    isTransitioning: sky.isTransitioning,
    getProfileKey: sky.getProfileKey,
    render(preset: Preset, frame: Frame) {
      sky.setPreset(preset);
      environment = sky.update(frame.time);
      lighting = environment ? stageLighting(environment) : null;
      let draw = scenes.get(preset);
      if (!draw) {
        draw = build(preset);
        scenes.set(preset, draw);
      }
      // Baking restores GL state; establish the Left pass state explicitly.
      if (environment) {
        gl.bindFramebuffer(gl.FRAMEBUFFER, null);
        gl.disable(gl.BLEND);
        gl.disable(gl.CULL_FACE);
      }
      gl.enable(gl.SCISSOR_TEST);
      gl.viewport(0, 0, frame.w, frame.h);
      gl.scissor(0, frame.y, frame.w, frame.rows);
      gl.enable(gl.DEPTH_TEST);
      gl.depthMask(true);
      gl.depthFunc(gl.ALWAYS);
      gl.clear(gl.DEPTH_BUFFER_BIT);
      draw(frame);
      if (sky.getProfileKey() === "ground" && precipitationActive(environment)) {
        precip ??= createStagePrecip(gl);
        const elev = frame.win[3];
        let camera: [number, number, number] = [0, 1.3 + 3.7 * elev, 0];
        let lens: [number, number, number] = [0.02 + 0.12 * elev, 0.15, 90];
        if (preset === "meadow") {
          const view = geometry.MEADOW_CAMERA;
          camera = [0, view.eye + view.climb * elev, 0];
          lens = [view.tilt + view.pitch * elev, 0.15, view.far];
        } else if (preset === "city") {
          ({ camera, lens } = city.cityPrecipView(frame));
        } else if (preset === "forest") {
          const view = woods.FOREST_CAMERA;
          camera = [0, view.eye + view.climb * elev, 0];
          lens = [view.tilt + view.pitch * elev, view.near, view.far];
        }
        precip.render(frame, environment!, sky.getPrecipCount(), preset !== "ocean", camera, lens);
      }
      gl.bindVertexArray(null);
      gl.depthMask(true);
      gl.disable(gl.DEPTH_TEST);
      gl.disable(gl.SCISSOR_TEST);
    },
    dispose() {
      sky.dispose();
      precip?.dispose();
      precip = null;
      gl.useProgram(null);
      for (const vao of arrays) gl.deleteVertexArray(vao);
      for (const buffer of buffers.values()) gl.deleteBuffer(buffer);
      for (const p of programs) gl.deleteProgram(p);
      scenes.clear();
      arrays.length = programs.length = 0;
      buffers.clear();
    },
  };
}
