// Snap only rendered offsets; camera state keeps its full logical precision.
export function cameraTransform(tx: number, ty: number, scale: number, dpr: number): string {
  const ratio = dpr || 1;
  const snap = (value: number) => Math.round(value * ratio) / ratio;
  // A 3D translation forces a composited SVG bitmap that may survive zoom.
  return `translate(${snap(tx)}px, ${snap(ty)}px) scale(${scale})`;
}

interface FallbackTransition { active: boolean; pending: boolean; scheduled: boolean }
const fallbackTransitions = new WeakMap<HTMLElement, FallbackTransition>();

function fallbackState(world: HTMLElement): FallbackTransition {
  let state = fallbackTransitions.get(world);
  if (!state) {
    state = { active: false, pending: false, scheduled: false };
    fallbackTransitions.set(world, state);
    const tracked = state;
    world.addEventListener("transitionrun", event => {
      if (event.target === world && event.propertyName === "transform") tracked.active = true;
    });
  }
  return state;
}

function checkFallbackAfterPaint(world: HTMLElement, state: FallbackTransition): void {
  if (state.scheduled) return;
  state.scheduled = true;
  // The first frame allows style resolution to generate transition events.
  // The second observes the replacement run after an obsolete cancel event.
  const view = world.ownerDocument.defaultView!;
  view.requestAnimationFrame(() => view.requestAnimationFrame(() => {
    state.scheduled = false;
    state.pending = false;
    if (!state.active) world.classList.remove("wsv-cam-anim");
  }));
}

function hasCameraTransition(world: HTMLElement): boolean {
  if (typeof world.getAnimations !== "function") {
    const state = fallbackState(world);
    return state.active || state.pending;
  }
  return world.getAnimations().some(animation =>
    "transitionProperty" in animation && animation.transitionProperty === "transform" &&
    (animation.playState === "running" || animation.pending));
}

export function applyCameraTransform(world: HTMLElement, transform: string, animate: boolean): void {
  if (world.style.transform === transform) {
    // No transition event will arrive for a snapped no-op. Preserve an already
    // running movement to this destination, otherwise release eligibility now.
    if (!animate || !hasCameraTransition(world)) world.classList.remove("wsv-cam-anim");
    return;
  }
  if (animate && typeof world.getAnimations !== "function") {
    const state = fallbackState(world);
    state.pending = true;
    checkFallbackAfterPaint(world, state);
  }
  world.classList.toggle("wsv-cam-anim", animate);
  world.style.transform = transform;
}

export function settleCamera(world: HTMLElement, target: EventTarget | null, property: string): void {
  // A superseded transition's cancel event can arrive after its replacement
  // has started. Only release the layer once no camera transition remains.
  if (target !== world || property !== "transform") return;
  if (typeof world.getAnimations !== "function") {
    const state = fallbackState(world);
    state.active = false;
    checkFallbackAfterPaint(world, state);
    return;
  }
  if (!hasCameraTransition(world)) {
    world.classList.remove("wsv-cam-anim");
  }
}

export function cleanPreviewRasterHints(root: HTMLElement): void {
  for (const el of [root, ...root.querySelectorAll<HTMLElement | SVGElement>("*")]) {
    el.style.removeProperty("will-change");
    el.classList.remove("wsv-cam-anim");
  }
}
