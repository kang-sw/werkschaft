import { heldBytes, replyOf } from './land-light-strips.ts';
import type { HelperMessage, Strip } from './land-light-strips.ts';

/** Strip buffers of a helper. One travels with each strip, so finished ones never pile up. */
const buffersEach = 3;
/** A helper that owes an answer and sends nothing for so many ticks of the watch has stalled: after 20 to 30 s. Several, because a computer that slept or a caller that was busy is no stall. */
const tickMs = 10_000, silentTicks = 3;

type Helper = {
  readonly name: string;
  readonly worker: Worker;
  readonly jobs: { readonly id: number; readonly strip: Strip }[]; // On the way, the oldest first.
  readonly free: ArrayBuffer[];
  isReady: boolean;
  silent: number; // Ticks without an answer.
};
type Land = (strip: Strip, buffer: ArrayBuffer) => void;

/**
 * The helpers of one call: starts them, shares strips between them and the
 * worker of the caller, and ends them. The first failure of any of them makes
 * whatever is awaited here reject. close() has to follow in every case.
 */
export class LandLightCrew {
  /** Bytes in each helper, as far as this side knows: its last count and what was handed over since. */
  readonly held: number[] = [];
  /** Bytes of all strip buffers, wherever they are. */
  transportBytes = 0;
  /** Strips worked out since takeCounts(), those of the caller first. */
  private counts: number[] = [0];
  private helpers: Helper[] = [];
  private queue: Strip[] = [];
  private land: Land | null = null;
  private failure: Error | null = null;
  private wake: (() => void) | null = null;
  private alarm: (() => void) | null = null; // Of guard(), which waits beside a run.
  private url: string | null = null;
  private watch: ReturnType<typeof setInterval> | null = null;
  private breath: MessageChannel | null = null;
  private breathed: (() => void) | null = null;
  private bufferBytes = 0;
  private lastId = 0;

  /** Resolves when all helpers have run their script. */
  async start(source: string, size: number): Promise<void> {
    this.url = URL.createObjectURL(new Blob([source], { type: 'text/javascript' }));
    for (let n = 1; n <= size; n++) {
      const name = `land light helper ${n}`, worker = new Worker(this.url, { name }), helper: Helper = { name, worker, jobs: [], free: [], isReady: false, silent: 0 };
      this.helpers.push(helper);
      this.held.push(heldBytes([]));
      this.counts.push(0);
      worker.onmessage = ({ data }: MessageEvent<unknown>) => this.receive(n - 1, data);
      worker.onmessageerror = () => this.fail(new Error(`${name}: an answer could not be read`));
      worker.onerror = event => {
        event.preventDefault();
        this.fail(new Error(`${name}: ${event.message || 'the script failed'}`));
      };
    }
    this.breath = new MessageChannel();
    this.watch = setInterval(() => this.look(), tickMs);
    while (this.helpers.some(({ isReady }) => !isReady)) await this.news();
  }

  /** Makes the strip buffers. */
  supply(bufferBytes: number): void {
    this.bufferBytes = bufferBytes;
    for (const { free } of this.helpers) for (let n = 0; n < buffersEach; n++) free.push(new ArrayBuffer(bufferBytes));
    this.transportBytes = bufferBytes * buffersEach * this.helpers.length;
  }

  /** Gives the arrays with their whole buffers to a helper. They are gone here. */
  hand(n: number, message: HelperMessage, arrays: readonly ArrayBufferView[]): void {
    const buffers = [...new Set(arrays.map(({ buffer }) => buffer as ArrayBuffer))];
    this.held[n]! += buffers.reduce((sum, { byteLength }) => sum + byteLength, 0);
    this.post(this.helpers[n]!, message, buffers);
  }

  /**
   * Works out all strips, given out in their order. This worker takes part with
   * `own`, one strip after the other, and reads messages in between. `land` gets
   * what the helpers did and may keep nothing of the buffer.
   */
  async run(strips: readonly Strip[], own: (strip: Strip) => void, land: Land): Promise<void> {
    if (this.land !== null) throw new Error('land light: the helpers are still at work');
    this.check();
    this.queue = [...strips];
    this.land = land;
    this.feed();
    for (;;) {
      const strip = this.queue.shift();
      if (strip) {
        own(strip);
        this.counts[0]!++;
        await this.breathe();
      } else if (this.helpers.some(({ jobs }) => jobs.length > 0)) await this.news();
      else break;
    }
    this.land = null;
  }

  /** Rejects when a helper fails, also while nothing is asked of it, or at close(). Never resolves, so race it. */
  async guard(): Promise<never> {
    this.check();
    await new Promise<void>(resolve => { this.alarm = resolve; });
    throw this.failure!;
  }

  takeCounts(): number[] {
    const { counts } = this;
    this.counts = counts.map(() => 0);
    return counts;
  }

  /** Ends the helpers and lets go of everything. Can be called at any time and again. */
  close(): void {
    this.failure ??= new Error('land light: the call has ended');
    if (this.watch !== null) clearInterval(this.watch);
    for (const { worker } of this.helpers) {
      worker.onmessage = worker.onmessageerror = worker.onerror = null;
      worker.terminate();
    }
    if (this.breath) {
      this.breath.port1.onmessage = null;
      this.breath.port1.close();
      this.breath.port2.close();
    }
    if (this.url !== null) URL.revokeObjectURL(this.url);
    this.helpers = [];
    this.queue = [];
    this.watch = this.breath = this.url = this.land = null;
    this.wake?.();
    this.alarm?.();
    this.breathed?.(); // A closed port sends nothing more.
    this.wake = this.alarm = this.breathed = null;
  }

  /** Near the end of the queue a helper holds fewer strips, so that none waits for the last of another. */
  private feed(): void {
    for (let depth = 1; depth <= buffersEach; depth++) for (const helper of this.helpers) {
      if (depth > Math.ceil(this.queue.length / (this.helpers.length + 1))) return;
      if (helper.jobs.length >= depth) continue;
      const strip = this.queue.shift()!, buffer = helper.free.pop()!, id = ++this.lastId;
      helper.jobs.push({ id, strip });
      this.post(helper, { type: 'strip', id, strip, buffer }, [buffer]);
    }
  }

  private post({ name, worker }: Helper, message: HelperMessage, transfer: ArrayBuffer[]): void {
    try { worker.postMessage(message, transfer); } catch (error) { throw new Error(`${name}: a message could not be sent`, { cause: error }); }
  }

  private receive(n: number, data: unknown): void {
    if (this.failure !== null) return;
    const helper = this.helpers[n]!, reply = replyOf(data), { name, jobs, free } = helper;
    helper.silent = 0;
    try {
      if (reply?.type === 'failed') throw new Error(`${name}: ${reply.why}`);
      if (reply?.type === 'ready' && !helper.isReady) helper.isReady = true;
      else {
        // Answers come in the order of the strips. A buffer that was sent on has no bytes left.
        const job = jobs[0];
        if (reply?.type !== 'done' || !job || !this.land || reply.id !== job.id || reply.buffer.byteLength !== this.bufferBytes) throw new Error(`${name}: an answer that nobody asked for`);
        this.land(job.strip, reply.buffer);
        jobs.shift();
        free.push(reply.buffer);
        this.held[n] = reply.held;
        this.counts[n + 1]!++;
        this.feed();
      }
      this.wake?.();
    } catch (error) { this.fail(error as Error); }
  }

  private look(): void {
    for (const helper of this.helpers) {
      if (helper.isReady && helper.jobs.length === 0) helper.silent = 0;
      else if (++helper.silent >= silentTicks) this.fail(new Error(`${helper.name}: no answer for ${(silentTicks - 1) * tickMs / 1000} s`));
    }
  }

  private fail(error: Error): void {
    this.failure ??= error;
    this.wake?.();
    this.alarm?.();
  }

  private check(): void {
    if (this.failure !== null) throw this.failure;
  }

  /** The next answer or failure. */
  private async news(): Promise<void> {
    this.check();
    await new Promise<void>(resolve => { this.wake = resolve; });
    this.wake = null;
    this.check();
  }

  /** Lets the messages that are waiting in. */
  private async breathe(): Promise<void> {
    const { port1, port2 } = this.breath!;
    await new Promise<void>(resolve => {
      this.breathed = resolve;
      port1.onmessage = () => resolve();
      port2.postMessage(null);
    });
    this.check();
  }
}
