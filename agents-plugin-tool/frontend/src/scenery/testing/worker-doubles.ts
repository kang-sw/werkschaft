// Node doubles for the scenery worker proxy and selector tests: a minimal DOM
// (elements, document, window), Worker, OffscreenCanvas transfer, Blob URLs,
// matchMedia, the layout scheduler and the activity-lease registry.
import type { SceneryWorkerCommand, SceneryWorkerReply, SceneryWorkerSnapshot } from '../worker-protocol.ts';

export class FakeElement extends EventTarget {
  tagName: string;
  className = '';
  hidden = false;
  disabled = false;
  attrs = new Map<string, string>();
  children: FakeElement[] = [];
  parentNode: FakeElement | null = null;
  ownerDocument!: FakeDocument;
  attributeWrites = 0;
  transferred = false;
  failTransfer = false;
  constructor(tag: string) { super(); this.tagName = tag.toUpperCase(); }
  setAttribute(key: string, value: string) { this.attributeWrites++; this.attrs.set(key, String(value)); }
  getAttribute(key: string) { return this.attrs.get(key) ?? null; }
  hasAttribute(key: string) { return this.attrs.has(key); }
  appendChild(child: FakeElement) { child.remove(); this.children.push(child); child.parentNode = this; return child; }
  append(...children: FakeElement[]) { for (const child of children) this.appendChild(child); }
  replaceChildren(...children: FakeElement[]) {
    for (const child of [...this.children]) child.remove();
    this.append(...children);
  }
  replaceChild(next: FakeElement, previous: FakeElement) {
    const index = this.children.indexOf(previous);
    next.remove(); this.children[index] = next; next.parentNode = this; previous.parentNode = null;
    return previous;
  }
  remove() {
    if (!this.parentNode) return;
    this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1); this.parentNode = null;
  }
  querySelector(selector: string): FakeElement | null {
    for (const child of this.children) {
      if (child.tagName.toLowerCase() === selector) return child;
      const nested = child.querySelector(selector);
      if (nested) return nested;
    }
    return null;
  }
  cloneNode(): FakeElement {
    const copy = this.ownerDocument.createElement(this.tagName.toLowerCase());
    copy.className = this.className;
    for (const [key, value] of this.attrs) copy.attrs.set(key, value);
    return copy;
  }
  transferControlToOffscreen(): FakeOffscreenCanvas {
    if (this.failTransfer || this.transferred) throw new Error('InvalidStateError');
    this.transferred = true;
    return new FakeOffscreenCanvas();
  }
}

export class FakeOffscreenCanvas { width = 300; height = 150; }

export class FakeDocument extends EventTarget {
  hidden = false;
  defaultView!: FakeWindow;
  documentElement: FakeElement;
  created: FakeElement[] = [];
  constructor() { super(); this.documentElement = this.createElement('html'); }
  createElement(tag: string): FakeElement {
    const element = new FakeElement(tag); element.ownerDocument = this; this.created.push(element); return element;
  }
}

export class FakeMediaQuery extends EventTarget {
  media: string;
  matches: boolean;
  constructor(media: string, matches: boolean) { super(); this.media = media; this.matches = matches; }
  flip(matches = !this.matches) { this.matches = matches; this.dispatchEvent(new Event('change')); }
  listenerCount = 0;
  override addEventListener(type: string, fn: EventListenerOrEventListenerObject | null) { this.listenerCount++; super.addEventListener(type, fn); }
  override removeEventListener(type: string, fn: EventListenerOrEventListenerObject | null) { this.listenerCount--; super.removeEventListener(type, fn); }
}

export class FakeWorker extends EventTarget {
  url: string;
  options: WorkerOptions | undefined;
  posted: { message: SceneryWorkerCommand; transfer?: unknown[] }[] = [];
  terminated = 0;
  throwOnPost: ((message: SceneryWorkerCommand) => boolean) | null = null;
  constructor(url: string, options?: WorkerOptions) { super(); this.url = url; this.options = options; }
  postMessage(message: SceneryWorkerCommand, transfer?: unknown[]) {
    if (this.throwOnPost?.(message)) throw new Error('DataCloneError');
    this.posted.push(transfer ? { message, transfer } : { message });
  }
  terminate() { this.terminated++; }
  reply(data: SceneryWorkerReply) { this.dispatchEvent(new MessageEvent('message', { data })); }
  fail() { this.dispatchEvent(new Event('error', { cancelable: true })); }
  messages(type?: SceneryWorkerCommand['type']) { return this.posted.map(entry => entry.message).filter(message => !type || message.type === type); }
}

export interface FakeSchedulerJob { fn: () => void; owner: string; key: string; cancelled: boolean }
export function fakeScheduler() {
  const jobs: FakeSchedulerJob[] = [];
  return {
    jobs,
    version: 1,
    readPhase(fn: () => void, job: { owner: string; key: string }) { return this.writePhase(fn, job); },
    writePhase(fn: () => void, job: { owner: string; key: string }) {
      const entry = { fn, owner: job.owner, key: job.key, cancelled: false };
      jobs.push(entry);
      return { queued: true, cancel() { entry.cancelled = true; } };
    },
    cancelOwner() {},
    phase: () => '' as const,
    flush() { const pending = jobs.splice(0); for (const job of pending) if (!job.cancelled) job.fn(); },
  };
}

export function fakeLeaseRegistry() {
  const leases: { spec: Record<string, unknown> & { isActive?: () => boolean }; resources: { raf?: number }[]; syncs: number; disposed: number }[] = [];
  return {
    leases,
    version: 1,
    register(spec: Record<string, unknown> & { isActive?: () => boolean }) {
      const record = { spec, resources: [] as { raf?: number }[], syncs: 0, disposed: 0 };
      leases.push(record);
      return {
        setResources(counts: { raf?: number }) { record.resources.push({ ...counts }); },
        sync() { record.syncs++; return true; },
        dispose() { record.disposed++; },
      };
    },
    snapshot() { return {}; },
  };
}

export interface FakeWindowOptions {
  worker?: boolean; blob?: boolean; createObjectURL?: boolean; offscreen?: boolean; transfer?: boolean;
  workerThrows?: boolean; dpr?: number; reduced?: boolean;
}

export class FakeWindow {
  [key: string]: unknown;
  document: FakeDocument;
  devicePixelRatio: number;
  workers: FakeWorker[] = [];
  urls: string[] = [];
  revoked: string[] = [];
  queries = new Map<string, FakeMediaQuery>();
  timers = new Map<number, { fn: () => void; delay: number }>();
  private serial = 0;
  constructor(options: FakeWindowOptions = {}) {
    this.document = new FakeDocument();
    this.document.defaultView = this;
    this.devicePixelRatio = options.dpr ?? 1;
    const win = this;
    if (options.worker !== false) {
      this.Worker = class extends FakeWorker {
        constructor(url: string, workerOptions?: WorkerOptions) {
          if (options.workerThrows) throw new Error('SecurityError');
          super(url, workerOptions); win.workers.push(this);
        }
      };
    }
    if (options.blob !== false) this.Blob = Blob;
    this.URL = options.createObjectURL === false ? {} : {
      createObjectURL: () => { const url = `blob:fake/${++this.serial}`; this.urls.push(url); return url; },
      revokeObjectURL: (url: string) => { this.revoked.push(url); },
    };
    if (options.offscreen !== false) this.OffscreenCanvas = FakeOffscreenCanvas;
    this.HTMLCanvasElement = { prototype: options.transfer === false ? {} : { transferControlToOffscreen() {} } };
    this.Event = Event;
    this.matchMedia = (query: string) => {
      let media = this.queries.get(query);
      if (!media) {
        media = new FakeMediaQuery(query, query.includes('reduced-motion') ? !!options.reduced : true);
        this.queries.set(query, media);
      }
      return media;
    };
  }
  setTimeout(fn: () => void, delay: number) { this.timers.set(++this.serial, { fn, delay }); return this.serial; }
  clearTimeout(id: number) { this.timers.delete(id); }
  runTimers() { const pending = [...this.timers.values()]; this.timers.clear(); for (const timer of pending) timer.fn(); }
  get worker(): FakeWorker { return this.workers.at(-1)!; }
}

/** A host <div> attached to a fresh fake window. */
export function fakeHost(options: FakeWindowOptions & { canvas?: boolean } = {}) {
  const win = new FakeWindow(options);
  const host = win.document.createElement('div');
  win.document.documentElement.appendChild(host);
  let canvas: FakeElement | null = null;
  if (options.canvas) {
    canvas = win.document.createElement('canvas');
    canvas.className = 'gl-scenery-canvas'; canvas.setAttribute('aria-hidden', 'true'); canvas.setAttribute('data-owner', 'manager');
    host.appendChild(canvas);
  }
  return { win, doc: win.document, host, canvas };
}

export function snapshotOf(partial: Partial<Omit<SceneryWorkerSnapshot, 'stats'>> & { stats?: Partial<SceneryWorkerSnapshot['stats']> } = {}): SceneryWorkerSnapshot {
  const { stats, ...rest } = partial;
  return {
    stats: { frames: 0, fpsMode: 0, idle: false, seed: 1, archetype: 'mega_anvil', width: 0, height: 0, pack: null, ...stats },
    initStats: { ready: false, failed: false, contextLost: false, parallelCompile: false, taskCount: 0, maxTaskMs: 0, totalInitMs: 0, stages: [] },
    ready: false, contextLost: false, elapsed: 0, looping: false, seed: '', archetype: '',
    ...rest,
  };
}
