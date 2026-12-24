// ShaderPack v1 transport, feed, and GLSL ABI contract.
//
// Daemon routes (internal/wsdashboard/scenery_pack_routes.go) produce the
// catalog and event payloads below; the classic feed
// (assets/dashboard-shader-pack-feed.js, `window.WsShaderPackFeed`, shared
// through `window.top`) consumes them and hands ShaderPackSource values to the
// fetch-free runtime through `setShaderPack(source | null)`.

import type { ShaderPackManifest, SlotId } from "./manifest-types.ts";

export type PackLayer = "dev" | "installed" | "official";

// ---------------------------------------------------------------------------
// HTTP routes (all additive; JSON bodies use these exact member names)
//
//   GET    /api/scenery/packs                         -> SceneryPackCatalog
//   POST   /api/scenery/packs/reload                  -> SceneryPackCatalog   (TrustedWrite)
//   GET    /api/scenery/packs/{id}/shader-pack.json[?rev=R]   manifest bytes
//   GET    /api/scenery/packs/{id}/files/{file}[?rev=R]       file bytes
//          GLSL "text/plain; charset=utf-8", .json "application/json",
//          .png "image/png", .webp "image/webp"; nosniff; sandbox CSP.
//          With ?rev= matching: immutable caching. Mismatch: 409 plus the
//          X-Scenery-Pack-Rev header naming the current rev. ETag = rev.
//   GET    /api/scenery/packs/dev                     -> SceneryPackDevList
//   POST   /api/scenery/packs/dev    {path}           -> SceneryPackDevList   (TrustedWrite)
//   DELETE /api/scenery/packs/dev    {path}           -> SceneryPackDevList   (TrustedWrite)
//   GET    /api/scenery/packs/events                  SSE (events below), or a
//          WebSocket upgrade on the same route (the page's transport): one
//          text frame {"event": name, "data": json} per event; the page
//          answers {"event":"ping"} with {"event":"pong"}.
//
// Errors: non-2xx with {"error": "<message>"}; Dev path errors name a
// "shader pack folder".
// ---------------------------------------------------------------------------

export interface SceneryPackEntry {
  id: string;
  name: string;
  layer: PackLayer;
  /** Content hash of every pack file (16 lowercase hex). */
  rev: string;
  slots: SlotId[];
  /** Lower layers holding a valid pack with the same id. */
  shadows: PackLayer[];
  /** Every file in the pack, sorted, including "shader-pack.json". */
  files: string[];
}

export interface SceneryPackError {
  id?: string;
  layer: PackLayer;
  /** Dev layer only: the registered folder. */
  path?: string;
  file?: string;
  /** ValidationCode or a store-level code ("io", "duplicate_id", "symlink", "irregular"). */
  code: string;
  message: string;
}

export interface SceneryPackCatalog {
  /** Changes whenever any entry, error, or the Dev registry changes. */
  rev: string;
  packs: SceneryPackEntry[];
  errors: SceneryPackError[];
  /** Number of registered Dev folders; the feed opens the event stream only when > 0. */
  devFolders: number;
}

export interface SceneryPackDevFolder {
  path: string;
  /** Pack id the folder currently serves, when valid. */
  id?: string;
  error?: string;
}
export interface SceneryPackDevList { folders: SceneryPackDevFolder[] }

// Events on /api/scenery/packs/events (SSE: one JSON object per `data:` line;
// WebSocket: the same bytes as the frame's `data`):
export interface SceneryPackRevisionEvent {     // event: scenery-pack
  id: string; layer: PackLayer; rev: string; previousRev: string;
  /** Files whose bytes changed. */
  files: string[];
}
export interface SceneryPackErrorEvent {        // event: scenery-pack-error
  id: string; file?: string; message: string;
}
export interface SceneryPackCatalogEvent {      // event: scenery-pack-catalog
  rev: string;
}

// ---------------------------------------------------------------------------
// Feed -> runtime
// ---------------------------------------------------------------------------

/** One resolved pack revision, fully loaded. */
export interface ShaderPackSource {
  id: string;
  layer: PackLayer;
  rev: string;
  manifest: ShaderPackManifest;
  /** Raw manifest text (validators re-check size and JSON). */
  manifestText: string;
  /** .glsl and .json file text by file name. */
  text: Record<string, string>;
  /** Decoded .png/.webp images by file name. */
  images: Record<string, ImageBitmap | HTMLImageElement>;
}

export type FeedEvent =
  | { type: "catalog"; catalog: SceneryPackCatalog }
  | { type: "revision"; event: SceneryPackRevisionEvent }
  | { type: "error"; event: SceneryPackErrorEvent };

/** `window.WsShaderPackFeed` (classic script; one instance per top window). */
export interface WsShaderPackFeed {
  /** undefined until the first catalog resolves; null when no pack serves `scene` in `slot`. */
  resolve(slot: SlotId, scene: string): SceneryPackEntry | null | undefined;
  /** Loads every file of the entry at its rev (rev-tagged, cached per rev). */
  load(entry: SceneryPackEntry): Promise<ShaderPackSource>;
  /** Re-fetches the catalog; resolves after listeners ran. */
  refresh(): Promise<SceneryPackCatalog>;
  /** Listener for catalog/revision/error events; returns unsubscribe. */
  subscribe(listener: (event: FeedEvent) => void): () => void;
  /** Slots mounting a pack call acquire/release so the event stream runs only while one is mounted. */
  acquire(): () => void;
  catalog(): SceneryPackCatalog | null;
}

// ---------------------------------------------------------------------------
// GLSL ABI
//
// Pack GLSL never writes `#version`; the engine prepends `#version 300 es`.
// Includes: `#include <ws/env.glsl>`, `#include <ws/stage-compat.glsl>`, and
// pack-local `#include "file.glsl"` (depth <= 4, no cycles). Each include
// expands at most once per program. env.glsl and stage-compat.glsl are
// mutually exclusive within one program (including both is a compile error at
// the second include's line).
//
// <ws/env.glsl> declares and the engine binds:
//   uniform float uTime, uDt, uFrame, uTimeOfDay, uSeason;   // season 0 spring .. 3 winter
//   uniform vec3  uSunDir, uSunColor, uMoonDir, uMoonColor, uKeyDir, uKeyColor;
//   uniform vec4  uWeather;     // rain, snow, wetness, lightning
//   uniform vec4  uAtmos;       // cloudCover, fog, visibility, exposure
//   uniform vec2  uWind;
//   uniform vec2  uResolution;  uniform float uDpr;  uniform float uQuality;
//   uniform vec4  uPointer;     // x, y (0..1, bottom-left), active, dragging
//   uniform vec4  uScroll;      // progress, screens, velocity, offsetPx
//   uniform float uAltitude, uAltitudeVel;
//   uniform vec3  uCamPos, uCamForward;
//   uniform float uCamYaw, uCamPitch, uFovY;                  // radians
//   uniform mat4  uViewProj, uInvViewProj;
//   uniform vec4  uWin;         // stage window vector; packs always see uWin.z = 0
//   uniform sampler2D uWsSkyAtlas, uWsCloudShadow, uWsBlueNoise;
//   Raw uWsSkyAtlas / uCloudLayer0 exposes the current target. It holds cirrus
//   strand guide fields (along, strand, slope, 1 - thickness), not colour;
//   sampleWsSky / cloudLayerFetch return finished, crossfaded colour.
//   uniform highp sampler3D uWsNoise3D;
//   vec3 sampleWsSky(vec3 dir);  // black when the pack declares no ws-sky
//   uniform <type> uParam_<name>;  // one per declared param
//
// <ws/stage-compat.glsl> expands the production companion-stage chunks
// (common header, fragment helpers incl. finish(), terrestrial sky header and
// helpers) and binds the stage uniforms (uRes, uDpr, uTime, uWin, uProjection,
// uZen, uHor, uGlow, uAmb, uMisc, stage sun/moon/key, stage weather) from the
// same frame data as env.glsl, plus the non-colliding ABI: uScroll,
// uAltitude, uAltitudeVel, uQuality, uFrame, uDt, uParam_<name>.
//
// Sim uniforms (SIM_PRESETS[*].uniforms) bind in any program that declares them.
// ---------------------------------------------------------------------------
