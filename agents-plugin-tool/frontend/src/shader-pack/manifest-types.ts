// ShaderPack v1 manifest contract (`shader-pack.json`, schema "ws-shader-pack/v1").
//
// This file is the single authoring contract shared by the daemon validator
// (internal/wsdashboard/scenery_pack_schema.go mirrors it), the TypeScript
// validator, the runtime, and every pack. Change both validators and the
// shared conformance corpus (internal/wsdashboard/testdata/shader-pack/)
// together.
//
// Validation rules every validator applies:
// - Unknown top-level members and unknown members inside known objects are
//   ignored (forward compatibility). Unknown `type` values for passes,
//   signals, params, and unknown `sim.preset` values reject the pack.
// - Unknown enum values in known string fields reject the pack.
// - Names: pack id matches PACK_ID_PATTERN and is not reserved; pass ids
//   match PASS_ID_PATTERN; target, texture, signal, and param names match
//   NAME_PATTERN; names are unique within their collection; signal and param
//   names share one namespace and must not collide with each other, with
//   ENGINE_IDENTIFIERS, or with SIM_PRESETS[*].signals.
// - Every file reference (pass `vert`/`frag`, mesh `geometry`/`instanceData`,
//   texture `file`) names a file present in the pack with the extension its
//   role requires.
// - Every expression parses under the ExprString grammar and references only
//   declared signals (earlier ones, for a signal's own inputs), scalar params,
//   ENGINE_IDENTIFIERS, and the signals of a sim preset the pack declares.
//
// Every validator failure carries one ValidationCode so the Go and TypeScript
// validators can be compared case by case over the shared corpus.

export const SHADER_PACK_SCHEMA = "ws-shader-pack/v1";

export const PACK_ID_PATTERN = /^[a-z][a-z0-9-]{0,47}$/;
export const RESERVED_PACK_IDS: readonly string[] = ["auto", "off", "default"];
export const PASS_ID_PATTERN = /^[a-z][a-zA-Z0-9_]{0,31}$/;
export const NAME_PATTERN = /^[a-zA-Z][a-zA-Z0-9_]{0,31}$/;
// Flat directory; no path separators, no leading dot, no "..".
export const FILE_NAME_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_-]*(\.[a-zA-Z0-9_-]+)*$/;
export const MAX_FILE_NAME_LENGTH = 64;

/** Byte and count caps (validated by both sides; the daemon also enforces them on disk). */
export const PACK_LIMITS = {
  maxFiles: 64,
  maxManifestBytes: 64 * 1024,
  maxGlslBytes: 64 * 1024,
  maxJsonDataBytes: 256 * 1024,
  maxImageBytes: 1024 * 1024,
  maxPackBytes: 4 * 1024 * 1024,
  maxInstalledPacks: 32,
  maxDevFolders: 8,
  maxPasses: 8,
  // Declared targets (pingPong counts 2) plus sim-owned targets.
  maxPersistentTargets: 4,
  maxSignals: 32,
  maxParams: 32,
  maxTextures: 8,
  maxExprLength: 256,
  maxKnots: 16,
  maxFixedTargetSize: 4096,
  maxMeshVertices: 65536,
  maxMeshInstances: 16384,
} as const;

/** File roles by extension. Any other extension in the pack directory rejects the pack. */
export const FILE_EXTENSIONS = {
  manifest: "shader-pack.json",
  glsl: [".glsl"],
  data: [".json"],
  image: [".png", ".webp"],
} as const;

export type ValidationCode =
  | "json"            // manifest is not valid JSON or not an object
  | "schema"          // missing or wrong `schema`
  | "id"              // missing or malformed `id`
  | "reserved_id"     // `id` is reserved
  | "name"            // missing `name`, or a collection member name is malformed or duplicated
  | "slots"           // missing, empty, duplicated, or unknown slot
  | "params"          // malformed param
  | "camera"          // malformed camera block
  | "targets"         // malformed target
  | "textures"        // malformed texture entry
  | "signals"         // malformed signal, forward reference, or namespace collision
  | "cadence"         // malformed cadence
  | "passes"          // missing/empty/oversized `passes`, duplicate pass id, malformed pass field
  | "pass_type"       // unknown pass type
  | "sim_preset"      // unknown sim preset
  | "lifecycle"       // malformed lifecycle
  | "expr"            // expression fails to parse or names an unknown identifier
  | "reference"       // pass names an undeclared target/texture/sim output/signal
  | "budget"          // persistent target count, mesh vertex/instance cap exceeded
  | "file_missing"    // referenced file absent
  | "file_name"       // file name fails FILE_NAME_PATTERN / length, or wrong extension for its role
  | "file_type"       // file with an unsupported extension, or a subdirectory
  | "file_size"       // file over its per-type cap
  | "file_count"      // more than maxFiles files
  | "pack_size"       // total bytes over maxPackBytes
  | "data_file";      // mesh geometry/instance JSON malformed

/** A pure expression (see the grammar below), e.g. "breachActive || lensWet". */
export type ExprString = string;
// Expression grammar (both validators parse it; the runtime compiles it once):
//   expr    := or
//   or      := and ("||" and)*
//   and     := cmp ("&&" cmp)*
//   cmp     := sum (("==" | "!=" | "<" | ">" | "<=" | ">=") sum)?
//   sum     := product (("+" | "-") product)*
//   product := unary (("*" | "/") unary)*
//   unary   := ("!" | "-") unary | primary
//   primary := NUMBER | IDENT | "(" expr ")" | FUNC "(" expr ("," expr)* ")"
//   FUNC    := "abs" (1 arg) | "min" (2 args) | "max" (2 args)
//   NUMBER  := decimal literal with optional fraction and exponent
//   IDENT   := [A-Za-z_][A-Za-z0-9_]*
// No other calls, no member access, no indexing, no strings. Comparisons and
// logic yield 1 or 0; truthiness is "not 0". Division by zero and NaN
// evaluate to 0. Length <= PACK_LIMITS.maxExprLength.

/** Engine identifiers visible to expressions (booleans are 1/0). */
export const ENGINE_IDENTIFIERS: readonly string[] = [
  "time", "dt", "frame", "timeOfDay", "season",
  "uAltitude", "uAltitudeVel",
  "scrollProgress", "scrollScreens", "scrollVelocity", "scrollOffsetPx",
  "quality",          // 0 low, 1 balanced, 2 high (adaptive governor)
  "skyBusy",          // sky core animating or rebaking
  "precipActive",     // ws-precip slot has live particles
  "reducedMotion", "dragging",
  "rain", "snow", "wetness", "lightning", "cloudCover", "fog", "visibility", "night",
  "width", "height",  // backing-store pixels of the slot
];

export type SimPresetId = "lens-water-v3";
/** Trusted simulation presets: published read-only signals, textures, and uniforms. */
export const SIM_PRESETS: Readonly<Record<SimPresetId, {
  signals: readonly string[];
  outputs: readonly string[];        // sampled as InputRef "sim:<output>"
  uniforms: readonly string[];       // bound in every program that declares them
  persistentTargets: number;         // counted against maxPersistentTargets
}>> = {
  "lens-water-v3": {
    signals: ["breachActive", "lensWet", "emergeEnergy", "plungeEnergy", "camTilt"],
    outputs: ["field", "trail"],
    uniforms: ["uBreach", "uBreachT", "uWater", "uWaterTex"],
    persistentTargets: 2,
  },
};

export type SlotId = "companionStage" | "gallery";

export type ParamType = "float" | "int" | "bool" | "vec2" | "vec3" | "vec4" | "color";
/** Bound as uniform `uParam_<name>`; scalar params (float/int/bool) are expression identifiers. */
export interface ParamSpec {
  type: ParamType;
  /** number for float/int, boolean for bool, number[2|3|4] for vectors, number[3] for color (0..1). */
  default: number | boolean | number[];
  min?: number;
  max?: number;
  step?: number;
  label?: string;
}

/** Monotone cubic (Fritsch–Carlson) knots: [x, y] with strictly increasing x, 2..maxKnots entries. */
export type Knots = Array<[number, number]>;

export interface CompanionStageCamera {
  /** "screens": scrolled distance / frame height; "progress": normalized [0,1] (bottom 0). */
  source: "screens" | "progress";
  /** Input clamp upper bound, > 0; default 1. */
  clampMax?: number;
  /** Input -> uAltitude (metres). Required. */
  altitudeKnots: Knots;
  /** Input -> uCamPitch (degrees). Optional; default 0. */
  pitchKnots?: Knots;
  /** Damped pointer yaw amplitude in degrees, 0..30; default 0. */
  pointerYawDeg?: number;
}

export interface GalleryCamera {
  eye?: [number, number, number];
  yawDeg?: number;          // default 0
  pitchDeg?: number;        // default 0
  fovYDeg?: number;         // 10..120, default 50
  pointerYawDeg?: number;   // 0..30, default 3.0
  pointerPitchDeg?: number; // 0..30, default 1.8
  idleBobMeters?: number;   // 0..1, default 0.025; suppressed under reduced motion and drag
}

export interface CameraSpec {
  companionStage?: CompanionStageCamera;
  gallery?: GalleryCamera;
}

export type TargetSize = "full" | "half" | "quarter" | [number, number];
export type TargetFormat = "rgba8" | "rgba16f" | "r16f";
export interface TargetSpec {
  /** Viewport-relative ("full"/"half"/"quarter") or fixed [W, H] (1..maxFixedTargetSize). */
  size: TargetSize;
  /** Default "rgba8". rgba16f falls back to rgba8 when float color buffers are unavailable. */
  format?: TargetFormat;
  /** DEPTH_COMPONENT24 renderbuffer attachment. Default false. */
  depth?: boolean;
  /** Double-buffered; readable as "target:<name>:prev". Counts 2 against maxPersistentTargets. */
  pingPong?: boolean;
  /** true, false, or an expression; when truthy mipmaps regenerate after the target's last write each frame. */
  mipmap?: boolean | ExprString;
  filter?: "linear" | "nearest";   // default "linear"
  wrap?: "clamp" | "repeat";        // default "clamp"
}

export interface TextureSpec {
  file: string;                     // .png or .webp
  filter?: "linear" | "nearest";
  wrap?: "clamp" | "repeat";
  mipmap?: boolean;
}

export type SignalSpec =
  /** Pulse: 1 on the frame `input` crosses `threshold` in `direction`, else 0. Also defines `<name>_epoch` (crossing count). */
  | { name: string; type: "edge"; input: ExprString; threshold: number; direction?: "rising" | "falling" | "both" }
  /** 1 for `durationMs` (finite, > 0, <= 600000) after `trigger` turns truthy (re-arms on each rising edge), else 0. */
  | { name: string; type: "latch"; trigger: ExprString; durationMs: number }
  /** Damped follower of `target`; frequencyHz > 0, damping >= 0 (1 critical, < 1 under-damped). */
  | { name: string; type: "spring"; target: ExprString; frequencyHz: number; damping?: number }
  /** Pure expression. */
  | { name: string; type: "expr"; expr: ExprString };

export interface CadenceSpec {
  activeWhen: ExprString;
  activeFps: number;   // 1..60
  idleFps: number;     // 1..activeFps
}

export type LifecycleMode = "once" | "on-change" | "always" | "interval";
export interface LifecycleSpec {
  /** Default by pass type: init/bake/tiled "once", every other type "always". */
  mode?: LifecycleMode;
  /** Required for "interval": 16..600000. */
  intervalMs?: number;
  /** "on-change" runs when any watched identifier moves by more than epsilon (finite, >= 0, default 0). */
  watch?: Array<{ var: string; epsilon?: number }>;
  /** False means the pass issues zero draw calls and zero FBO binds this frame. */
  when?: ExprString;
  /** Minimum ms between runs for "on-change"/"interval": 0..600000. */
  cooldownMs?: number;
  /** Declared or sim-published signal names whose truthy value forces a rerun. */
  invalidateOn?: string[];
}
// "on-change" requires a non-empty `watch` or `invalidateOn`.
// Host events are implicit: a resize reruns once/on-change passes that write a
// viewport-relative target; context restore reruns every once/on-change pass.

/**
 * Sampler inputs: uniform name -> source.
 *   "target:<name>"       declared target (current/promoted texture)
 *   "target:<name>:prev"  previous frame of a pingPong target
 *   "texture:<name>"      declared texture
 *   "sim:<output>"        output of the pack's sim pass (e.g. "sim:field")
 * Uniform names match /^u[A-Z][A-Za-z0-9_]{0,31}$/ and must not start with "uWs" or "uParam_".
 */
export type InputMap = Record<string, string>;

export type BlendMode = "none" | "alpha" | "additive" | "max";
export type DepthMode = "off" | "always" | "less" | "lequal";

/** Shared fields of every drawing pass (init/bake/tiled/buffer/mesh/composite). */
export interface DrawFields {
  /** Declared target name or "screen". composite always writes "screen" and may omit it. */
  target?: string;
  /** Vertex shader file (.glsl). Optional except for mesh; default is the engine fullscreen triangle
   *  (`layout(location = 0) in vec2 aPos;`, no varyings). */
  vert?: string;
  /** Fragment shader file (.glsl). Required. */
  frag: string;
  inputs?: InputMap;
  /** Cleared before drawing; `depth: true` requires a depth target. */
  clear?: { color?: [number, number, number, number]; depth?: boolean };
  /** Default "off". Anything but "off" requires a declared target with `depth: true` ("screen" has no depth). */
  depth?: DepthMode;
  /** Default true when depth is not "off". */
  depthWrite?: boolean;
  /** Default true. */
  colorWrite?: boolean;
  /** Default "none". */
  blend?: BlendMode;
  /** Default "none". */
  cull?: "none" | "back" | "front";
}

export type MeshTopology =
  | "grid" | "blade" | "ribbon" | "billboard" | "box" | "sphere" | "cylinder" | "points" | "indexed";

export interface PassCommon {
  /** Unique, PASS_ID_PATTERN. */
  id: string;
  lifecycle?: LifecycleSpec;
}

export type PassSpec =
  /** One-time bake (zero per-frame cost after it completes). "init" and "bake" are synonyms. */
  | (PassCommon & DrawFields & { type: "init" | "bake" })
  /** Amortized N x M scissor tiles into the back buffer of a pingPong target, promoted when complete. */
  | (PassCommon & DrawFields & {
      type: "tiled";
      tiles: [number, number];   // 1..16 each
      budgetMs?: number;         // per-frame budget, 0.25..8, default 2
      reproject?: boolean;       // bind uTiledPrevViewProj (the promoted bake's view-projection)
    })
  /** Shadertoy-style fullscreen (or custom-vertex) pass into a persistent or ping-pong target. */
  | (PassCommon & DrawFields & { type: "buffer" })
  /** Procedural geometry or a data-only indexed mesh, optionally instanced. */
  | (PassCommon & DrawFields & {
      type: "mesh";
      topology: MeshTopology;
      /** grid: { cells: [x, y] } 1..255 each; blade/ribbon: { segments } 1..64 (optional, default 1); sphere: { segments: [lon 3..128, lat 2..64] };
       *  cylinder: { segments 3..128, caps?: boolean }; points: { count 1..maxMeshInstances }; box/billboard/indexed: none.
       *  These ranges are the canonical vertex cap: validators compute no topology vertex counts. Out-of-range or
       *  missing required members -> "passes". "budget" covers only indexed vertex count > maxMeshVertices,
       *  instance count (field or instanceData) > maxMeshInstances, and the persistent-target cap. */
      topologyParams?: Record<string, unknown>;
      /** Instance count 1..maxMeshInstances (default 1; for indexed with instanceData, the data's count). */
      instances?: number;
      /** indexed only, required: MeshGeometryFile JSON. */
      geometry?: string;
      /** indexed only, optional: MeshInstanceFile JSON. */
      instanceData?: string;
    })
  /** Trusted simulation preset; at most one sim pass per pack. */
  | (PassCommon & { type: "sim"; preset: SimPresetId; params?: Record<string, number> })
  /** Werkschaft sky/cloud core; at most one per pack; omit for underwater/space packs.
   *  Binds the shared sky samplers for every later pass; draws the backdrop only when `draw` is true. */
  | (PassCommon & {
      type: "ws-sky";
      profile: "rail-compact" | "full";
      layers: "ground" | "cirrus";
      draw?: boolean;
      target?: string;            // required when draw is true: declared target or "screen"
    })
  /** Werkschaft precipitation particles; requires an earlier ws-sky pass. */
  | (PassCommon & {
      type: "ws-precip";
      target: string;             // declared target or "screen"
      /** Depth-test particles against the target's depth (requires a depth target). Default false. */
      depth?: boolean;
      /** Companion stage only: precipitation camera [x, y, z] in metres; each entry a number or expression. */
      camera?: [number | ExprString, number | ExprString, number | ExprString];
      /** Companion stage only: [tilt (number|expr), near, far]. */
      lens?: [number | ExprString, number, number];
    })
  /** Final output into "screen"; honours the slot's partial-row clip. */
  | (PassCommon & DrawFields & { type: "composite" });

export type PassType = PassSpec["type"];
export const PASS_TYPES: readonly PassType[] =
  ["init", "bake", "tiled", "buffer", "mesh", "sim", "ws-sky", "ws-precip", "composite"];

/**
 * indexed mesh geometry JSON. Attribute k (location k) has widths[k] floats,
 * interleaved per vertex in `data`. Vertex count = data.length / sum(widths)
 * (an integer, <= maxMeshVertices). `indices` are uint16 triangles: length a
 * multiple of 3, each < vertex count.
 */
export interface MeshGeometryFile { widths: number[]; data: number[]; indices: number[] }
/**
 * indexed mesh per-instance JSON (divisor 1). Attributes follow the geometry's
 * locations. Instance count = data.length / sum(widths) (an integer, <= maxMeshInstances).
 */
export interface MeshInstanceFile { widths: number[]; data: number[] }
// widths entries are 1..4; at most 8 attributes per file.

export interface ShaderPackManifest {
  schema: typeof SHADER_PACK_SCHEMA;
  id: string;
  name: string;                     // 1..64 characters
  slots: SlotId[];
  params?: Record<string, ParamSpec>;
  camera?: CameraSpec;              // optional; absent derivations hold uAltitude/uCamPitch at 0 and gallery defaults
  targets?: Record<string, TargetSpec>;
  textures?: Record<string, TextureSpec>;
  signals?: SignalSpec[];           // evaluated in order; a signal may reference only earlier ones
  cadence?: CadenceSpec;
  passes: PassSpec[];               // 1..maxPasses; at least one pass writes "screen"
}
