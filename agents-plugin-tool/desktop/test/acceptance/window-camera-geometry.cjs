'use strict';
// Pure, test-only derivation of the window-camera step-4 secondary-display
// zoom/crop expectations (window-camera.electron.cjs applySecondary()).
// Inputs are native metrics only (each window's getContentBounds() in DIP,
// its display's scaleFactor and work area, the requested content size) and
// the applied page zoom; never the renderer-measured viewport or rect under
// assertion. The crop pipeline below mirrors frontend/src/preview-region-
// capture.ts (imageContentRect "contain", intrinsicCrop, captureScale,
// outwardInt) as used by frontend/src/lib/window-camera-overlay.ts.
//
// Tolerance: exact when every input is integer at the scale (DIP * scaleFactor
// and DIP / zoom; e.g. macOS scaleFactor 2), else at most 1 CSS px from the
// derived value to absorb fractional device-px rounding (Windows 125%).

// Secondary CSS px region over the fixture: its corner lies on the green field
// and its centre on the blue #native-hover target the harness hovers.
const TARGET = Object.freeze({ x: 40, y: 96, width: 128, height: 64 });
const EPSILON = 1e-6;

const integral = v => Math.abs(v - Math.round(v)) < EPSILON;
// Snap float noise (e.g. 151.99999999) before floor/ceil, as layout would.
const snap = v => (integral(v) ? Math.round(v) : v);
function outwardInt(r) {
  const x = Math.floor(snap(r.x)), y = Math.floor(snap(r.y));
  return { x, y, width: Math.ceil(snap(r.x + r.width)) - x, height: Math.ceil(snap(r.y + r.height)) - y };
}
function intersect(a, b) {
  const x = Math.max(a.x, b.x), y = Math.max(a.y, b.y);
  const right = Math.min(a.x + a.width, b.x + b.width), bottom = Math.min(a.y + a.height, b.y + b.height);
  return right > x && bottom > y ? { x, y, width: right - x, height: bottom - y } : null;
}
function contain(box, natural) {
  const scale = Math.min(box.width / natural.width, box.height / natural.height);
  const width = natural.width * scale, height = natural.height * scale;
  return { x: box.x + (box.width - width) / 2, y: box.y + (box.height - height) / 2, width, height, scale };
}

function windowMetrics(name, win, zoom) {
  const { contentBounds, scaleFactor, workArea, requested } = win || {};
  for (const [key, value] of [['contentBounds.width', contentBounds?.width], ['contentBounds.height', contentBounds?.height], ['scaleFactor', scaleFactor]]) {
    if (!(Number.isFinite(value) && value > 0)) throw new TypeError(`${name}.${key} must be a positive number, got ${value}`);
  }
  const { width, height } = contentBounds;
  // A work-area clamp shrinks the content below the requested size; the
  // expectation follows the clamped bounds and reports the clamp.
  const clamped = !!requested && (width < requested.width - EPSILON || height < requested.height - EPSILON);
  return {
    contentBounds: { ...contentBounds }, scaleFactor, workArea: workArea ? { ...workArea } : null,
    requested: requested ? { ...requested } : null, clamped,
    viewport: { width: width / zoom, height: height / zoom },
    device: { width: width * scaleFactor, height: height * scaleFactor },
    exact: [width, height].every(v => integral(v * scaleFactor) && integral(v / zoom)),
  };
}

// deriveSecondaryCrop({ main, secondary, zoom, target? }) -> expectations.
// main/secondary: { contentBounds: {width,height} DIP, scaleFactor, workArea?, requested?: {width,height} }.
function deriveSecondaryCrop({ main, secondary, zoom, target = TARGET }) {
  if (!(Number.isFinite(zoom) && zoom > 0)) throw new TypeError(`zoom must be a positive number, got ${zoom}`);
  const m = windowMetrics('main', main, zoom), s = windowMetrics('secondary', secondary, zoom);
  const exact = m.exact && s.exact;
  const tolerance = exact ? 0 : 1;
  // Renderer-reported integer viewports (innerWidth/innerHeight round the CSS
  // viewport) and the native capture's pixel size, both derived.
  const reported = v => ({ width: Math.round(v.width), height: Math.round(v.height) });
  const mainReported = reported(m.viewport), secondaryReported = reported(s.viewport);
  const natural = { width: Math.round(s.device.width), height: Math.round(s.device.height) };
  const density = s.scaleFactor * zoom; // secondary devicePixelRatio at this zoom
  const content = contain({ x: 0, y: 0, ...mainReported }, natural);
  // Fixture CSS px -> native capture px -> main overlay client CSS px, then
  // quantize to the DIP grid drag() sends (Math.round(css * zoom)).
  const toClient = (x, y) => ({ x: content.x + x * density * content.scale, y: content.y + y * density * content.scale });
  const quantize = p => ({ x: Math.round(snap(p.x * zoom)) / zoom, y: Math.round(snap(p.y * zoom)) / zoom });
  const from = quantize(toClient(target.x, target.y));
  const to = quantize(toClient(target.x + target.width, target.y + target.height));
  const drag = [from.x, from.y, to.x, to.y];
  // Product crop pipeline over the quantized drag.
  const clip = intersect({ x: Math.min(from.x, to.x), y: Math.min(from.y, to.y), width: Math.abs(to.x - from.x), height: Math.abs(to.y - from.y) }, content);
  if (!clip) throw new Error('derived drag misses the preview content: ' + JSON.stringify({ drag, content }));
  const k = natural.width / content.width;
  const crop = intersect(outwardInt({ x: (clip.x - content.x) * k, y: (clip.y - content.y) * k, width: clip.width * k, height: clip.height * k }),
    { x: 0, y: 0, ...natural });
  const sx = natural.width / secondaryReported.width, sy = natural.height / secondaryReported.height;
  const rect = outwardInt({ x: crop.x / sx, y: crop.y / sy, width: crop.width / sx, height: crop.height / sy });
  return {
    zoom, exact, tolerance, target: { ...target },
    main: m, secondary: s, density,
    mainViewport: [m.viewport.width, m.viewport.height],
    secondaryViewport: { ...s.viewport },
    natural, content: { x: content.x, y: content.y, width: content.width, height: content.height },
    drag, rect, size: [crop.width, crop.height],
    // One CSS px of the secondary capture, in capture px.
    sizeTolerance: exact ? 0 : density,
  };
}

// Returns a list of human-readable mismatches (empty when the measurement
// matches the derivation within its tolerance).
// measured: { secondaryViewport: {width,height}, mainViewport: [w,h], rect: {x,y,width,height}, size: [w,h] }.
function compareSecondaryCrop(derived, measured) {
  const problems = [];
  const near = (label, got, want, tol) => {
    if (!(Number.isFinite(got) && Math.abs(got - want) <= tol + EPSILON)) problems.push(`${label}: got ${got}, want ${want} ±${tol}`);
  };
  const tol = derived.tolerance;
  near('secondary viewport width', measured.secondaryViewport?.width, derived.secondaryViewport.width, tol);
  near('secondary viewport height', measured.secondaryViewport?.height, derived.secondaryViewport.height, tol);
  near('main viewport width', measured.mainViewport?.[0], derived.mainViewport[0], tol);
  near('main viewport height', measured.mainViewport?.[1], derived.mainViewport[1], tol);
  const r = measured.rect || {}, d = derived.rect;
  near('rect left', r.x, d.x, tol);
  near('rect top', r.y, d.y, tol);
  near('rect right', r.x + r.width, d.x + d.width, tol);
  near('rect bottom', r.y + r.height, d.y + d.height, tol);
  near('crop image width', measured.size?.[0], derived.size[0], derived.sizeTolerance);
  near('crop image height', measured.size?.[1], derived.size[1], derived.sizeTolerance);
  return problems;
}

module.exports = { TARGET, deriveSecondaryCrop, compareSecondaryCrop };
