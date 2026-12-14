export type Rect = { x: number; y: number; width: number; height: number };
export type Size = { width: number; height: number };
export type Handle = "n" | "s" | "e" | "w" | "ne" | "nw" | "se" | "sw" | "move";
export type Lineage = { chain: string[]; target: string; text: string };
// Status-bar window camera: this entry also carries the
// shell controller, frozen overlay, context and held recovery UI.
export {
  CAPTURE_CONTEXT_CAP, CAPTURE_WINDOW_CAP, CHROME_SELECTOR, COLLECT_DEADLINE_MS, CONTEXT_MAX_HITS, CONTEXT_MAX_NODES,
  cameraAvailability, collectFrozenDOM, decodePng, freezeShortcut, isCaptureResponder, isWindowCamera, mountShellCamera, newCaptureId,
  openFrozenOverlay, registerCaptureResponder, regionContext, validFrozen, validSize, validSnapshot,
} from "./lib/window-camera.ts";
export type {
  CameraAvailability, CameraPin, CameraState, CaptureSpec, CollectGuards, FrozenDelivery, FrozenOverlay, ShellCamera, ShellCameraHost,
} from "./lib/window-camera.ts";
export { RECOVERY_HOLD_MS, renderHeldRecovery, splitShared } from "./lib/capture-recovery-ui.ts";
export type { HeldRecoveryOptions, HeldRecoveryView } from "./lib/capture-recovery-ui.ts";
export const CAPTURE_DEADLINE_MS = 2000;
export const MIN_SELECTION = 4;
import {
  LINEAGE_MAX_SEGMENTS, LINEAGE_SEGMENT_MAX, LINEAGE_TEXT_MAX, LINEAGE_MAX_CLASSES, safeCaptureText,
} from "./lib/capture-context.ts";
export {
  LINEAGE_MAX_SEGMENTS, LINEAGE_SEGMENT_MAX, LINEAGE_TEXT_MAX, LINEAGE_MAX_CLASSES, previewFrame, registerPreviewSnapshotOwner, validFrameContext,
} from "./lib/capture-context.ts";

const clamp = (v: number, lo: number, hi: number): number => Math.max(lo, Math.min(hi, v));
export function rectFromPoints(x0: number, y0: number, x1: number, y1: number): Rect {
  return { x: Math.min(x0, x1), y: Math.min(y0, y1), width: Math.abs(x1-x0), height: Math.abs(y1-y0) };
}
export function intersectRect(a: Rect, ...clips: Rect[]): Rect | null {
  let x = a.x, y = a.y, right = x+a.width, bottom = y+a.height;
  for (const c of clips) {
    x = Math.max(x,c.x); y = Math.max(y,c.y);
    right = Math.min(right,c.x+c.width); bottom = Math.min(bottom,c.y+c.height);
  }
  return right > x && bottom > y ? {x,y,width:right-x,height:bottom-y} : null;
}
export function adjustRect(r: Rect, handle: Handle, dx: number, dy: number, bounds: Rect, min = MIN_SELECTION): Rect {
  if (handle === "move") return {...r, x:clamp(r.x+dx,bounds.x,bounds.x+bounds.width-r.width), y:clamp(r.y+dy,bounds.y,bounds.y+bounds.height-r.height)};
  let x=r.x, y=r.y, right=x+r.width, bottom=y+r.height;
  // A smaller bounds axis takes precedence when the requested minimum cannot fit.
  const mw=Math.min(min,bounds.width), mh=Math.min(min,bounds.height);
  if(handle.includes("w")) x=clamp(x+dx,bounds.x,right-mw);
  if(handle.includes("e")) right=clamp(right+dx,x+mw,bounds.x+bounds.width);
  if(handle.includes("n")) y=clamp(y+dy,bounds.y,bottom-mh);
  if(handle.includes("s")) bottom=clamp(bottom+dy,y+mh,bounds.y+bounds.height);
  return {x,y,width:right-x,height:bottom-y};
}
export function outwardInt(r: Rect): Rect {
  const x=Math.floor(r.x), y=Math.floor(r.y);
  return {x,y,width:Math.ceil(r.x+r.width)-x,height:Math.ceil(r.y+r.height)-y};
}
export function imageContentRect(box: Rect, natural: Size, objectFit: string): Rect {
  if(objectFit === "fill" || natural.width<=0 || natural.height<=0) return {...box};
  let scale=1;
  if(objectFit === "contain" || objectFit === "scale-down") {
    scale=Math.min(box.width/natural.width,box.height/natural.height);
    if(objectFit === "scale-down") scale=Math.min(1,scale);
  } else if(objectFit === "cover") scale=Math.max(box.width/natural.width,box.height/natural.height);
  else if(objectFit !== "none") return {...box};
  const width=natural.width*scale,height=natural.height*scale;
  return {x:box.x+(box.width-width)/2,y:box.y+(box.height-height)/2,width,height};
}
export function intrinsicCrop(sel: Rect, content: Rect, natural: Size): Rect | null {
  if (![content.width,content.height,natural.width,natural.height].every(v=>Number.isFinite(v)&&v>0)) return null;
  const clipped=intersectRect(sel,content);
  if(!clipped) return null;
  const sx=natural.width/content.width, sy=natural.height/content.height;
  return intersectRect(outwardInt({x:(clipped.x-content.x)*sx,y:(clipped.y-content.y)*sy,width:clipped.width*sx,height:clipped.height*sy}),{x:0,y:0,...natural});
}
export function captureScale(requested: Size, png: Size): {sx:number;sy:number} {
  const ratio=(a:number,b:number):number=> a>0 && b>0 && Number.isFinite(a) && Number.isFinite(b) && Number.isFinite(a/b) ? a/b : 1;
  return {sx:ratio(png.width,requested.width),sy:ratio(png.height,requested.height)};
}
export function toFrameRect(sel: Rect, frameBox: Rect, zoom: number): Rect {
  const z=Number.isFinite(zoom)&&zoom>0?zoom:1;
  const x=clamp((sel.x-frameBox.x)/z,0,frameBox.width/z);
  const y=clamp((sel.y-frameBox.y)/z,0,frameBox.height/z);
  const right=clamp((sel.x+sel.width-frameBox.x)/z,0,frameBox.width/z);
  const bottom=clamp((sel.y+sel.height-frameBox.y)/z,0,frameBox.height/z);
  return {x,y,width:Math.max(0,right-x),height:Math.max(0,bottom-y)};
}
function object(raw: unknown): raw is Record<string,unknown> {
  return typeof raw === "object" && raw !== null && !Array.isArray(raw);
}
function compact(raw: string, cap: number): string {
  if (raw.length > 2048) return "";
  const text = raw.replace(/[\s\x00-\x1f\x7f-\x9f]+/g," ").trim();
  return safeCaptureText(text) ? Array.from(text).slice(0,cap).join("") : "";
}
// segment re-applies the frame-side caps: whitespace/control collapse, at most
// LINEAGE_MAX_CLASSES ".class" parts after "tag#id", then the length cap. A dot
// inside an id counts as a class boundary, which only ever drops more classes.
function segment(raw: string): string {
  const parts=compact(raw,Infinity).split(".");
  return parts.slice(0,1+LINEAGE_MAX_CLASSES).join(".").slice(0,LINEAGE_SEGMENT_MAX);
}
export function sanitizeLineage(raw: unknown): Lineage | null {
  if(!object(raw) || typeof raw.target !== "string") return null;
  const target=segment(raw.target);
  if(!target) return null;
  const chain=Array.isArray(raw.chain)?raw.chain.slice(-64).filter((v):v is string=>typeof v==="string").map(segment).filter(Boolean).slice(-LINEAGE_MAX_SEGMENTS):[];
  return {target,chain,text:typeof raw.text==="string"?compact(raw.text,LINEAGE_TEXT_MAX):""};
}
export function parseLineageResponse(data: unknown): {id:number;ok:boolean;lineage:Lineage|null} | null {
  if(!object(data) || !object(data.wsPreviewLineage)) return null;
  const raw=data.wsPreviewLineage;
  if(typeof raw.id!=="number" || !Number.isSafeInteger(raw.id) || raw.id<=0) return null;
  const lineage=raw.ok===true?sanitizeLineage(raw):null;
  return {id:raw.id,ok:raw.ok===true && lineage!==null,lineage};
}

export { boundedCaptureContext, boundedWindowCapture, captureJSON, windowCaptureBlock, returnedWindowCaptureSlots } from "./lib/capture-serialization.ts";

export { classifyCaptureRecovery, captureKeys, removeCaptureVersions, mergeCaptureDraft, exactCaptureEvidence } from "./lib/capture-recovery.ts";

export { CAPTURE_DOM_BUDGET, escapeCaptureText, escapeCaptureAttr, serializeCaptureDOM, fitCaptureProjection, validCaptureProjection, projectCaptureContext, legacyLineageProjection, captureLineageState } from "./lib/capture-projection.ts";
export type { CaptureProjection } from "./lib/capture-projection.ts";

export {
  ANNOTATION_COLORS, ANNOTATION_HISTORY_CAP, ANNOTATION_WIDTHS, DEFAULT_ANNOTATION_COLOR, DEFAULT_ANNOTATION_WIDTH,
  ERASER_BASE_TOLERANCE_PX, clampPointToRect, clampToolbarPosition, clientToSource, compositeStrokesOnBlob,
  compositeStrokesOnCanvas, createAnnotationEngine, hitTestStroke, pointInRect, pointToSegmentDistance,
  renderOverlayCanvas, renderStrokes, segmentToSegmentDistance, segmentsIntersect, sourceScale, sourceToClient,
} from "./lib/capture-annotation.ts";
export type {
  AnnotationColor, AnnotationEngine, AnnotationMode, AnnotationTool, AnnotationWidth, ContentViewport,
  OverlayRenderMapping, Point, Stroke, ToolbarPlacement, ToolbarPosition,
} from "./lib/capture-annotation.ts";
export { createAnnotationOverlay } from "./lib/capture-annotation-ui.ts";
export type {
  AnnotationLayoutSnapshot, AnnotationOverlayController, AnnotationOverlayOptions, AnnotationStep,
} from "./lib/capture-annotation-ui.ts";
