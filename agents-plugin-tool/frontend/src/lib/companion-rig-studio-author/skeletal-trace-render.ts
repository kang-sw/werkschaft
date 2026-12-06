import { resolveTraceIntervals, selectTraceBones, sampleTrace, traceViewportRect, projectTracePoint,
  detectTraceReversals, traceBoneSide, TRACE_DEFAULT_STEPS, TRACE_MIN_STEPS, TRACE_MAX_STEPS } from "./skeletal-trace.ts";
import type { TraceCamera, TraceInterval, TracePlan, TraceSamples, TraceSelection } from "./skeletal-trace.ts";
import type { QuadCaptureInputs } from "./quad-capture.ts";
import type { SequenceEvaluator, SequenceRequest } from "./sequence-capture.ts";

export const TRACE_GHOST_ALPHA = .22;
export const TRACE_COLORS = { left: "#7dd3fc", right: "#fbbf24", center: "#f1f5f9", jitter: "#ff2bd6" } as const;
export const TRACE_HALO = "rgba(8,10,14,.75)";
const FINGER = /Thumb|Index|Middle|Ring|Little/;
const PALETTES = {
  dark: { f1: "#f1f5f9", f2: "#a9b6c7", edge: "rgba(6,8,12,.9)", halo: TRACE_HALO, fill: "#0e1116", ink: "#dfe5ec", pin: "#f8fafc",
    rim: TRACE_COLORS, tr: { left: "#34d399", right: "#fb7185", center: "#fbbf24" } },
  light: { f1: "#6b7a90", f2: "#374457", edge: "rgba(255,255,255,.95)", halo: "rgba(255,255,255,.85)", fill: "#ffffff", ink: "#273142", pin: "#1e293b",
    rim: { left: "#0284c7", right: "#b45309", center: "#334155" }, tr: { left: "#059669", right: "#e11d48", center: "#b45309" } },
};
type Palette = typeof PALETTES.dark | typeof PALETTES.light;

export function traceStepCount(value: unknown): number {
  return typeof value === "number" && Number.isInteger(value) && value >= TRACE_MIN_STEPS && value <= TRACE_MAX_STEPS ? value : TRACE_DEFAULT_STEPS;
}
export function traceIntervalText(interval: TraceInterval) {
  return interval.start.toFixed(2) + "s → " + interval.end.toFixed(2) + "s";
}
export function traceTileLabel(frame: number, interval: TraceInterval, view: string) {
  return "#" + String(frame + 1).padStart(2, "0") + "  " + traceIntervalText(interval) + " · " + view;
}

/** One planned trace: every sample() call runs inside the caller's begin()/restore transaction. */
export interface TraceRun {
  plan: TracePlan; steps: number; selection: TraceSelection;
  begin(): () => void;
  sample(index: number): TraceSamples;
}
/** Returns the run, or the Decision 7 skip note. The daemon suppresses its own
 * "overlay not rendered" note only when the upload note contains "skeletal_trace skipped". */
export function planTraceRun(input: QuadCaptureInputs, options: SequenceRequest & { playheadS?: number; evaluator?: SequenceEvaluator },
  evaluate: (time: number) => void): TraceRun | string {
  const { evaluator } = options, humanoid = input.humanoid;
  if (!evaluator) return "skeletal_trace skipped: no evaluable clip selected";
  if (!humanoid) return "skeletal_trace skipped: humanoid unavailable";
  const selection = selectTraceBones(name => !!humanoid.getNormalizedBoneNode(name), options.traceBones === "full" ? "full" : "key");
  if (!selection.bones.length) return "skeletal_trace skipped: humanoid unavailable";
  const plan = resolveTraceIntervals({ ...options, ...evaluator, currentSec: options.playheadS ?? 0 });
  const steps = traceStepCount(options.traceSteps);
  return { plan, steps, selection, begin: () => evaluator.begin(),
    sample: index => sampleTrace({ THREE: input.THREE, humanoid, evaluate, interval: plan.intervals[index]!, steps, selection }) };
}

type Point = ReturnType<typeof projectTracePoint>;
type XY = { x: number; y: number };
function ring(ctx: CanvasRenderingContext2D, p: XY, r: number, color: string, width: number, alpha = 1) {
  ctx.globalAlpha = alpha; ctx.strokeStyle = color; ctx.lineWidth = width;
  ctx.beginPath(); ctx.arc(p.x, p.y, r, 0, Math.PI * 2); ctx.stroke();
}
function disc(ctx: CanvasRenderingContext2D, p: XY, r: number, color: string, alpha = 1) {
  ctx.globalAlpha = alpha; ctx.fillStyle = color;
  ctx.beginPath(); ctx.arc(p.x, p.y, r, 0, Math.PI * 2); ctx.fill();
}
function wedge(ctx: CanvasRenderingContext2D, a: XY, b: XY, hw: number, P: Palette, scale: number) {
  const dx = b.x-a.x, dy = b.y-a.y, len = Math.hypot(dx,dy);
  if (len < .5 * scale) return;
  const w = Math.min(hw, len * .35), mx = a.x + dx * .2, my = a.y + dy * .2;
  const L = { x: mx-dy/len*w, y: my+dx/len*w }, R = { x: mx+dy/len*w, y: my-dx/len*w };
  ctx.globalAlpha = 1;
  for (const [q, color] of [[L,P.f1], [R,P.f2]] as const) {
    ctx.fillStyle = color; ctx.beginPath(); ctx.moveTo(a.x,a.y); ctx.lineTo(q.x,q.y); ctx.lineTo(b.x,b.y); ctx.closePath(); ctx.fill();
  }
  ctx.strokeStyle = P.edge; ctx.lineWidth = 1.3 * scale;
  ctx.beginPath(); ctx.moveTo(a.x,a.y); ctx.lineTo(L.x,L.y); ctx.lineTo(b.x,b.y); ctx.lineTo(R.x,R.y); ctx.closePath(); ctx.stroke();
}
function arrow(ctx: CanvasRenderingContext2D, p: XY, dir: XY, size: number, color: string, P: Palette, scale: number) {
  ctx.beginPath(); ctx.moveTo(p.x+dir.x*size*.6,p.y+dir.y*size*.6);
  for (const sign of [1,-1]) ctx.lineTo(p.x-dir.x*size*.7-dir.y*size*.6*sign,p.y-dir.y*size*.7+dir.x*size*.6*sign);
  ctx.closePath(); ctx.globalAlpha = .9; ctx.strokeStyle = P.halo; ctx.lineWidth = 3*scale; ctx.stroke();
  ctx.globalAlpha = 1; ctx.fillStyle = color; ctx.fill();
}
function drawRibbon(ctx: CanvasRenderingContext2D, points: readonly Point[], color: string, P: Palette, scale: number, finger: boolean, tileSize: number) {
  const mini = finger ? .55 : 1, ta = .9 * (finger ? .6 : 1);
  let reversals = 0;
  const drawRun = (pts: Point[]) => {
    if (pts.length < 2) return;
    let length = 0;
    for (let i=1;i<pts.length;i++) length += Math.hypot(pts[i]!.x-pts[i-1]!.x,pts[i]!.y-pts[i-1]!.y);
    if (length < 6*scale) return;
    ctx.setLineDash([1.5*scale,4*scale]);
    for (const [stroke,width,alpha] of [[P.halo,3.2,ta*.5],[color,1.5,ta*.9]] as const) {
      ctx.strokeStyle=stroke; ctx.lineWidth=width*scale; ctx.globalAlpha=alpha; ctx.beginPath();
      ctx.moveTo(pts[0]!.x,pts[0]!.y); for (const p of pts.slice(1)) ctx.lineTo(p.x,p.y); ctx.stroke();
    }
    ctx.setLineDash([]);
    for (let i=1;i<pts.length;i++) {
      const u=i/(pts.length-1), r=(1.6+1.9*u)*scale*mini;
      disc(ctx,pts[i]!,r+1.1*scale*mini,P.halo,ta*(.35+.5*u)); disc(ctx,pts[i]!,r,color,ta*(.4+.6*u));
    }
    ring(ctx,pts[0]!,5*scale*mini,P.halo,3.4*scale*mini,ta); ring(ctx,pts[0]!,5*scale*mini,color,1.6*scale*mini,ta);
    const clearance=(5.5*mini+8)*scale, end=pts.at(-1)!;
    // Search backward for the first point outside the socket's exclusion disc.
    // Arc length alone is insufficient when a path bends back toward the socket.
    for (let i=pts.length-1;i>0;i--) {
      const b=pts[i]!, a=pts[i-1]!, dx=b.x-a.x, dy=b.y-a.y, len=Math.hypot(dx,dy);
      if (!len || Math.hypot(a.x-end.x,a.y-end.y) < clearance) continue;
      let low=0, high=1;
      for (let k=0;k<20;k++) {
        const u=(low+high)/2, distance=Math.hypot(b.x-dx*u-end.x,b.y-dy*u-end.y);
        if (distance < clearance) low=u; else high=u;
      }
      const tip = {x:b.x-dx*high,y:b.y-dy*high};
      if (Math.hypot(tip.x-pts[0]!.x,tip.y-pts[0]!.y) > 12*scale*mini)
        arrow(ctx,tip,{x:dx/len,y:dy/len},6.5*scale*mini,color,P,scale*mini);
      break;
    }
    for (const i of detectTraceReversals(pts, tileSize)) {
      ring(ctx,pts[i]!,6*scale*mini,P.halo,4.2*scale*mini);
      ring(ctx,pts[i]!,6*scale*mini,TRACE_COLORS.jitter,2*scale*mini); reversals++;
    }
  };
  let run: Point[]=[];
  for (const p of points) { if (p.visible) run.push(p); else { drawRun(run); run=[]; } }
  drawRun(run); return reversals;
}
function legend(ctx: CanvasRenderingContext2D, tile: TraceTile, P: Palette, scale: number) {
  const labels = ["Bone","Socket","Path","t0","t1","Rev"], widths=[64,74,64,48,48,56];
  const width=354*scale, x=tile.x+(tile.width-width)/2, y=tile.y+tile.height-20*scale;
  ctx.globalAlpha=.78; ctx.fillStyle=P.fill === "#ffffff" ? "#ffffff" : "#0d0f13";
  ctx.beginPath(); ctx.roundRect(x,y-12*scale,width,24*scale,12*scale); ctx.fill();
  ctx.font="600 "+10.5*scale+"px system-ui"; ctx.textBaseline="middle"; ctx.textAlign="left";
  let cursor=x+9*scale;
  labels.forEach((label,i)=>{
    const p={x:cursor+8*scale,y};
    if (i===0) wedge(ctx,{x:p.x-8*scale,y},{x:p.x+8*scale,y},3.4*scale,P,scale);
    if (i===1) { disc(ctx,p,5.2*scale,P.fill); ring(ctx,p,4.2*scale,P.rim.left,2*scale); disc(ctx,p,1.4*scale,P.pin); }
    if (i===2) for(let k=0;k<4;k++) disc(ctx,{x:p.x+(-8+k*5.3)*scale,y},(1.4+k*.6)*scale,P.tr.left);
    if (i===3) ring(ctx,p,4*scale,P.tr.right,1.6*scale);
    if (i===4) arrow(ctx,p,{x:1,y:0},6*scale,P.tr.center,P,scale);
    if (i===5) ring(ctx,p,5*scale,TRACE_COLORS.jitter,2*scale);
    ctx.globalAlpha=1; ctx.fillStyle=P.ink; ctx.fillText(label,cursor+20*scale,y+.5*scale);
    cursor+=widths[i]!*scale;
  });
}

export interface TraceTile {
  /** The tile's transparent avatar render (the ghost). */
  image: CanvasImageSource;
  x: number; y: number; width: number; height: number;
  /** Capture angle: 0 is the letterboxed perspective sub-viewport. */
  index: number; aspect?: number;
  light?: boolean;
  camera: TraceCamera; samples: TraceSamples;
}
/** Ghost, ribbons and the sharp t_k skeleton for one tile and angle, clipped to the tile image. */
export function drawTraceTile(ctx: CanvasRenderingContext2D, tile: TraceTile): { reversals: number } {
  const { x, y, width, height, camera, samples } = tile, { selection } = samples;
  const local = traceViewportRect(tile.index, width, height, tile.aspect);
  const rect = { x: x + local.x, y: y + local.y, width: local.width, height: local.height };
  const projected: Record<string, Point[]> = Object.fromEntries(selection.bones.map(name =>
    [name, samples.points[name]!.map(p => projectTracePoint(camera, p, rect))]));
  const end = (name: string) => projected[name]!.at(-1)!;
  ctx.globalAlpha = TRACE_GHOST_ALPHA; ctx.drawImage(tile.image, x, y); ctx.globalAlpha = 1;
  let reversals = 0;
  ctx.save();
  try {
    ctx.beginPath(); ctx.rect(x, y, width, height); ctx.clip();
    ctx.lineCap = "round"; ctx.lineJoin = "round";
    // Painter order far -> near (stable sort keeps selection order on ties): in side views of
    // symmetric poses, left/right limbs project onto the same pixels and the near side must win.
    const farFirst = <T extends { depth: number }>(items: T[]) => items.sort((a, b) => b.depth - a.depth);
    const scale = Math.min(width / 512, height / 456), P = tile.light ? PALETTES.light : PALETTES.dark;
    const sticks = selection.edges.filter(([child,parent]) => end(child).visible && end(parent).visible).map(([child,parent]) => ({
      depth:(end(child).depth+end(parent).depth)/2,
      draw() { wedge(ctx,end(parent),end(child),3.9*scale*(FINGER.test(child) ? .5 : 1),P,scale); },
    }));
    for (const item of farFirst(sticks)) item.draw();
    for (const { name } of farFirst(selection.ribbons.map(name=>({name,depth:end(name).depth}))))
      reversals += drawRibbon(ctx,projected[name]!,P.tr[traceBoneSide(name)],P,scale,FINGER.test(name),512*scale);
    for (const { name } of farFirst(selection.bones.filter(name=> !/Eye|jaw/.test(name) && end(name).visible).map(name=>({name,depth:end(name).depth})))) {
      const p=end(name), finger=FINGER.test(name), r=5.5*scale*(finger ? .55 : 1);
      disc(ctx,p,r+1.6*scale,P.halo); disc(ctx,p,r,P.fill);
      ring(ctx,p,r-scale,P.rim[traceBoneSide(name)],(finger ? 1.3 : 2.2)*scale);
      disc(ctx,p,(finger ? 1 : Math.max(1.3,5.5*.26))*scale,P.pin);
    }
    legend(ctx,tile,P,scale);
  } finally {
    ctx.globalAlpha = 1; ctx.restore();
  }
  return { reversals };
}
