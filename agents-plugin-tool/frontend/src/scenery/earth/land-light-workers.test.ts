import assert from 'node:assert/strict';
import { resolveObjectURL } from 'node:buffer';
import test from 'node:test';
import type { TestContext } from 'node:test';
import { fileURLToPath } from 'node:url';
import { setFlagsFromString } from 'node:v8';
import { runInNewContext } from 'node:vm';
import { Worker as Thread } from 'node:worker_threads';
import { buildSync } from 'esbuild';
import { waitUntil } from '../../../../internal/wstestutil/js/testwait.mjs';
import { serveLandLight } from './land-light-helper.ts';
import type { HelperScope } from './land-light-helper.ts';
import { heldBytes } from './land-light-strips.ts';
import type { HelperMessage, HelperReply } from './land-light-strips.ts';
import { runLandLightWorkers } from './land-light-workers.ts';
import type { LandLightPhase, LandLightRun } from './land-light-workers.ts';
import { landLight, landLightWorkers, workOutLandLight } from './land-light.ts';
import type { LandLightGrid, LandLightInput, Levels } from './land-light.ts';

const noData = -32768, source = 'the script of a helper';

type Shape = readonly [width: number, height: number, spacing: number, u0: number, v0: number];
type Sample = (u: number, v: number, i: number, j: number) => number;
const place = (shapes: Levels<Shape>, sample: Sample): LandLightInput => ({
  grids: shapes.map(([width, height, spacing, u0, v0]): LandLightGrid => ({
    width, height, spacing, u0, v0, noData,
    samples: Float32Array.from({ length: width * height }, (_, k) => { const i = k % width, j = Math.floor(k / width); return sample(u0 + (i + 0.5) * spacing, v0 + (j + 0.5) * spacing, i, j); }),
    water: Uint8Array.from({ length: width * height }, (_, k) => k % 5 === 0 ? 255 : 0),
  })) as unknown as Levels<LandLightGrid>,
  eyeY: 100, snowy: 60, curve: 7.4e6, yaw: 0.4, sun: [-0.5, 0.3, -0.5],
});
const hills: Sample = (u, v) => 160 * Math.sin(u / 310) * Math.cos(v / 270) + 60 * Math.sin((u + 2 * v) / 90) + 7 * Math.sin(u / 13 + v / 17);
const holed: Sample = (u, v, i, j) => (i * 7 + j * 11) % 37 < 3 ? noData : hills(u, v, i, j);
// Unequal grids that stick out of each other, with 27, 38, 40 and 33 rows of light cells.
const crooked: Levels<Shape> = [[70, 54, 37.3, -1300.7, -900.1], [66, 76, 21.7, -1500.3, -300.9], [62, 80, 9.1, -100.1, -500.7], [98, 66, 3.3, 20.9, -170.3]];
const square: Shape = [40, 40, 8, -160, -160], squares: Levels<Shape> = [square, square, square, square];
const smallest: Levels<Shape> = [[2, 2, 40, -40, -40], [2, 2, 30, -30, -20], [2, 4, 20, -20, -40], [4, 2, 10, -20, -10]];

/** What a test changes about the helpers. `n` counts them from 1 on over the whole test. */
type Plan = {
  make?: (n: number) => void; // May throw.
  isDead?: (n: number) => boolean; // Never runs its script.
  post?: (n: number, message: HelperMessage) => HelperMessage | null; // May throw. Null: the message is lost.
  answer?: (n: number, reply: HelperReply, helper: FakeWorker) => unknown[]; // What arrives instead.
};

/** A dedicated worker that runs the real helper on this thread. Messages are copied, move their buffers and arrive later. */
class FakeWorker {
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onmessageerror: (() => void) | null = null;
  onerror: ((event: { message?: string; preventDefault: () => void }) => void) | null = null;
  isEnded = false;
  scope: HelperScope | null = null;
  readonly n: number;
  readonly url: string;
  private readonly plan: Plan;

  constructor(n: number, url: string, plan: Plan) {
    this.n = n;
    this.url = url;
    this.plan = plan;
    plan.make?.(n);
    const scope: HelperScope = {
      onmessage: null, onmessageerror: null,
      postMessage: (reply, transfer) => {
        const copy = structuredClone(reply, { transfer });
        for (const data of plan.answer ? plan.answer(n, copy, this) : [copy]) this.arrive(data);
      },
    };
    setImmediate(() => {
      if (this.isEnded || plan.isDead?.(n)) return;
      this.scope = scope;
      serveLandLight(scope);
    });
  }
  /** To the worker of the caller. */
  arrive(data: unknown): void { setImmediate(() => this.onmessage?.({ data })); }
  crash(message?: string): void { this.onerror?.({ ...message === undefined ? {} : { message }, preventDefault: () => {} }); }
  postMessage(message: HelperMessage, transfer: ArrayBuffer[]): void {
    const sent = this.plan.post ? this.plan.post(this.n, message) : message;
    if (sent === null) return;
    const data = structuredClone(sent, { transfer });
    setImmediate(() => this.scope?.onmessage?.({ data }));
  }
  terminate(): void { this.isEnded = true; this.scope = null; }
}

/** Puts fake workers in place for one test. `assertClean` tells whether nothing of any call is left. */
function setUp(t: TestContext, plan: Plan = {}) {
  const helpers: FakeWorker[] = [], urls = new Set<string>(), timers = new Set<unknown>(), ports = new Set<MessagePort>();
  const { Worker: worker, MessageChannel: channel } = globalThis, create = URL.createObjectURL, revoke = URL.revokeObjectURL, set = globalThis.setInterval, clear = globalThis.clearInterval;
  t.after(() => Object.assign(globalThis, { Worker: worker, MessageChannel: channel }));
  Object.assign(globalThis, {
    Worker: class extends FakeWorker { constructor(url: string) { super(helpers.length + 1, url, plan); helpers.push(this); } },
    MessageChannel: class extends channel {
      constructor() {
        super();
        for (const port of [this.port1, this.port2]) {
          const close = port.close.bind(port);
          ports.add(port);
          port.close = () => { ports.delete(port); close(); };
        }
      }
    },
  });
  t.mock.method(URL, 'createObjectURL', (blob: Blob) => { const url = create.call(URL, blob); urls.add(url); return url; });
  t.mock.method(URL, 'revokeObjectURL', (url: string) => { urls.delete(url); revoke.call(URL, url); });
  t.mock.method(globalThis, 'setInterval', (run: () => void, ms: number) => { const timer = set(run, ms); timers.add(timer); return timer; });
  t.mock.method(globalThis, 'clearInterval', (timer: ReturnType<typeof setInterval>) => { timers.delete(timer); clear(timer); });
  const assertClean = (count: number) => {
    assert.equal(helpers.length, count);
    for (const { n, isEnded, onmessage, onmessageerror, onerror } of helpers) assert.deepEqual([isEnded, onmessage, onmessageerror, onerror], [true, null, null, null], `helper ${n}`);
    assert.deepEqual([urls.size, timers.size, ports.size], [0, 0, 0], 'URLs, timers and ports');
  };
  return { helpers, assertClean };
}
const expectedOf = (input: LandLightInput) => workOutLandLight(input).result;

for (const [name, shapes, sample] of [
  ['unequal grids', crooked, hills], ['unequal grids with missing heights', crooked, holed], ['equal grids', squares, hills],
  ['the smallest grids', smallest, () => 0], ['no known height', squares, () => noData],
] as const) test(`three workers give the bytes of one: ${name}`, async t => {
  const { assertClean } = setUp(t), input = place(shapes, sample), before = structuredClone(input), expected = expectedOf(input);
  const result = await landLight(input, landLightWorkers(source));
  assert.deepEqual(result, expected);
  assertClean(2);
  // The grids are still there and as they were, and the result owns its buffers.
  assert.deepEqual(input, before);
  result.forEach(part => assert.equal(part.buffer.byteLength, part.length));
  assert.equal(new Set(result.map(part => part.buffer)).size, 4);
});

test('strips, their order and the kept sources change no byte', async t => {
  const { helpers, assertClean } = setUp(t), input = place(crooked, holed), expected = expectedOf(input);
  const runs: LandLightRun[] = [{ stripRows: 2 }, { stripRows: 6, isReversed: true }, { stripRows: 16, isReversed: true }, { stripRows: 1000 }, { cacheEntries: 1 }, { cacheEntries: 64, isReversed: true }];
  for (const run of runs) assert.deepEqual(await runLandLightWorkers(input, source, run), expected, JSON.stringify(run));
  assertClean(2 * runs.length);
  for (const stripRows of [0, 1, 3, -2, 2.5, NaN]) await assert.rejects(runLandLightWorkers(input, source, { stripRows }), RangeError);
  assert.equal(helpers.length, 2 * runs.length);
});

test('calls side by side share nothing', async t => {
  const { helpers, assertClean } = setUp(t), one = place(crooked, hills), other = place(squares, holed), call = landLightWorkers(source);
  const results = await Promise.all([call(one), call(other), call(one)]);
  assert.deepEqual(results, [expectedOf(one), expectedOf(other), expectedOf(one)]);
  assertClean(6);
  assert.equal(new Set(helpers.map(({ url }) => url)).size, 3);
});

test('an input that makes no sense is refused and leaves no helper', async t => {
  const { assertClean } = setUp(t), input = place(squares, hills);
  await assert.rejects(landLight({ ...input, curve: 0 }, landLightWorkers(source)), RangeError);
  await assert.rejects(landLight({ ...input, sun: [0, 0, 0] }, landLightWorkers(source)), RangeError);
  assertClean(4);
});

test('the phases tell strips and bytes, those of idle helpers too', async t => {
  setUp(t);
  const phases: LandLightPhase[] = [], input = place(crooked, holed), rows = [27, 38, 40, 33], widths = [35, 33, 31, 49], strips = rows.reduce((sum, ny) => sum + Math.ceil(ny / 16), 0);
  await runLandLightWorkers(input, source, { onPhase: phase => phases.push(phase) });
  assert.deepEqual(phases.map(({ name }) => name), ['start', 'prepare', 'sun', 'copies', 'gather', 'fill']);
  const [start, prepare, sun, copies, gather, fill] = phases as [LandLightPhase, LandLightPhase, LandLightPhase, LandLightPhase, LandLightPhase, LandLightPhase];
  assert.deepEqual(phases.map(phase => phase.strips.reduce((a, b) => a + b)), [0, 0, strips, 0, strips, 0]);
  for (const { strips: each, ms } of [sun, gather]) assert.ok(each.length === 3 && each.every(count => count > 0) && ms > 0, `${each}`);
  const tables = heldBytes([]), heights = input.grids.map(({ samples }) => samples.length), sum = (values: number[]) => values.reduce((a, b) => a + b);
  const packed = sum(heights.map(count => 2 * count + 4 * Math.ceil(count / 32) + Math.ceil(count / 16))), suns = sum(heights);
  assert.deepEqual(start.working, { primary: tables, helpers: [tables, tables], transport: 0, short: 0 });
  assert.deepEqual(prepare.working.helpers, [tables + packed, tables + packed]);
  assert.ok(prepare.working.short > 0 && fill.working.short > 0);
  // One line of the sun came to it, then the finished sun.
  const line = 4 * Math.max(...widths);
  assert.deepEqual(sun.working.helpers, [tables + packed + line, tables + packed + line]);
  assert.deepEqual(copies.working.helpers, [tables + packed + line + suns, tables + packed + line + suns]);
  // Nothing goes away before the end, also not where a helper has nothing to do.
  assert.deepEqual(fill.working.helpers, gather.working.helpers);
  gather.working.helpers.forEach((bytes, n) => assert.ok(bytes >= copies.working.helpers[n]! + 3 * suns / heights.length));
  assert.ok(gather.working.primary >= copies.working.primary && copies.working.primary > prepare.working.primary && prepare.working.primary > start.working.primary);
  // Two helpers with three buffers each for 16 rows of five bytes a cell.
  for (const phase of [prepare, sun, copies, gather, fill]) assert.equal(phase.working.transport, 2 * 3 * 4 * Math.ceil(5 * 16 * 49 / 4));
});

const isStrip = (message: HelperMessage, kind: string) => message.type === 'strip' && message.strip.kind === kind;
/** Runs `change` on the first thing of helper 2 that `fits`, and leaves the rest alone. */
const once = <T, R>(fits: (value: T) => boolean, change: (value: T) => R) => {
  let isDone = false;
  return (n: number, value: T): R | T => { if (isDone || n !== 2 || !fits(value)) return value; isDone = true; return change(value); };
};
const refuse = (): never => { throw new Error('refused'); };
const answering = (change: (reply: HelperReply & { type: 'done' }) => unknown[]): Plan => {
  const changed = once<HelperReply, unknown[]>(({ type }) => type === 'done', reply => change(reply as HelperReply & { type: 'done' }));
  return { answer: (n, reply) => { const got = changed(n, reply); return Array.isArray(got) ? got : [got]; } };
};
const failures: Record<string, { plan: Plan; why: RegExp; started?: number }> = {
  'the first helper cannot be made': { plan: { make: n => { if (n === 1) refuse(); } }, why: /refused/, started: 0 },
  'the second helper cannot be made': { plan: { make: n => { if (n === 2) refuse(); } }, why: /refused/, started: 1 },
  'the heights cannot be sent': { plan: { post: once(({ type }) => type === 'start', refuse) }, why: /helper 2: a message could not be sent/ },
  'a strip cannot be sent': { plan: { post: once(message => isStrip(message, 'sun'), refuse) }, why: /helper 2: a message could not be sent/ },
  'the finished sun cannot be sent': { plan: { post: once(({ type }) => type === 'sun', refuse) }, why: /helper 2: a message could not be sent/ },
  'the heights are lost': { plan: { post: once<HelperMessage, null>(({ type }) => type === 'start', () => null) }, why: /helper 2: the heights are missing/ },
  'the finished sun is lost': { plan: { post: once<HelperMessage, null>(({ type }) => type === 'sun', () => null) }, why: /helper 2: the finished sun is missing/ },
  'a helper gets rows that are no strip': { plan: { post: once<HelperMessage, HelperMessage>(message => isStrip(message, 'light'), message => message.type === 'strip' ? { ...message, strip: { ...message.strip, from: message.strip.from + 1 } } : message) }, why: /helper 2: .*are no rows/ },
  'an answer is no message of a helper': { plan: answering(() => ['hello']), why: /helper 2: an answer that nobody asked for/ },
  'an answer is null': { plan: answering(() => [null]), why: /helper 2: an answer that nobody asked for/ },
  'an answer has no buffer': { plan: answering(({ id }) => [{ type: 'done', id, held: 1 }]), why: /helper 2: an answer that nobody asked for/ },
  'an answer has a short buffer': { plan: answering(reply => [{ ...reply, buffer: new ArrayBuffer(8) }]), why: /helper 2: an answer that nobody asked for/ },
  ...Object.fromEntries([NaN, Infinity, -1, 0.5, '8', undefined].map(held => [`an answer counts ${typeof held} ${held} as its bytes`, { plan: answering(reply => [{ ...reply, held }]), why: /helper 2: an answer that nobody asked for/ }])),
  'an answer is an old one': { plan: answering(reply => [{ ...reply, id: reply.id - 1 }]), why: /helper 2: an answer that nobody asked for/ },
  'an answer comes twice': { plan: answering(reply => [reply, structuredClone(reply)]), why: /helper 2: an answer that nobody asked for/ },
  'a helper starts twice': { plan: answering(reply => [{ type: 'ready' }, reply]), why: /helper 2: an answer that nobody asked for/ },
};
for (const [name, { plan, why, started = 2 }] of Object.entries(failures)) test(`the call rejects and cleans up: ${name}`, async t => {
  // One plan may change one thing only once, so the next call is a good one.
  const { helpers, assertClean } = setUp(t, plan), input = place(squares, hills), before = structuredClone(input), call = landLightWorkers(source);
  await assert.rejects(call(input), why);
  assertClean(started);
  assert.deepEqual(input, before);
  // A constructor that threw is not in the list, so the failing numbers come again.
  if (started < 2) delete plan.make;
  assert.deepEqual(await call(input), expectedOf(input));
  assertClean(helpers.length);
  assert.equal(helpers.length, started + 2);
});

/** Lets helper 2 do something at its first answer to a strip, or at its start. */
const at = (type: HelperReply['type'], act: (helper: FakeWorker) => void): Plan => {
  const changed = once<HelperReply, null>(reply => reply.type === type, () => null);
  return { answer: (n, reply, helper) => { if (changed(n, reply) === null) { act(helper); return []; } return [reply]; } };
};
for (const [name, plan, why] of [
  ['its script fails at the start', at('ready', helper => helper.crash('no such thing')), /helper 2: no such thing/],
  ['its script cannot be loaded', at('ready', helper => helper.crash()), /helper 2: the script failed/],
  ['it crashes at work', at('done', helper => helper.crash('out of memory')), /helper 2: out of memory/],
  ['its answer cannot be read', at('done', helper => helper.onmessageerror?.()), /helper 2: an answer could not be read/],
  ['it cannot read a message', at('done', helper => helper.scope?.onmessageerror?.()), /helper 2: a message could not be read/],
] as const) test(`the call rejects and cleans up when a helper fails: ${name}`, async t => {
  const { assertClean } = setUp(t, plan), input = place(squares, hills), call = landLightWorkers(source);
  await assert.rejects(call(input), why);
  assertClean(2);
  assert.deepEqual(await call(input), expectedOf(input));
  assertClean(4);
});

test('no URL for the script: the call rejects without a helper', async t => {
  const { assertClean } = setUp(t), input = place(squares, hills);
  t.mock.method(URL, 'createObjectURL', refuse);
  await assert.rejects(landLight(input, landLightWorkers(source)), /refused/);
  assertClean(0);
});

/** The watch of the calls, moved on by hand. */
const watch = (t: TestContext) => {
  const runs = new Map<object, () => void>();
  t.mock.method(globalThis, 'setInterval', (run: () => void) => { const key = {}; runs.set(key, run); return key; });
  t.mock.method(globalThis, 'clearInterval', (key: object) => { runs.delete(key); });
  return { runs, tick: () => runs.forEach(run => run()) };
};

test('a helper that never starts or never answers ends the call', async t => {
  let silent = 'ready';
  // Helper 1 goes silent. The other one of a call works on.
  const { helpers, assertClean } = setUp(t, { answer: (n, reply) => n % 2 === 1 && reply.type === silent ? [] : [reply] }), { runs, tick } = watch(t), input = place(squares, hills), call = landLightWorkers(source);
  for (const type of ['ready', 'done']) {
    silent = type;
    const before = helpers.length, rejected = assert.rejects(call(input), /helper 1: no answer for 20 s/);
    await waitUntil('the watch runs', () => runs.size === 1 && helpers.length === before + 2);
    tick(); tick(); tick();
    await rejected;
    assert.equal(runs.size, 0);
    assertClean(helpers.length);
  }
  silent = '';
  assert.deepEqual(await call(input), expectedOf(input));
  assert.equal(runs.size, 0);
  assertClean(6);
});

test('a helper that is only slow does not end the call', async t => {
  const late: (() => void)[] = [], { assertClean } = setUp(t, { answer: (n, reply, helper) => { if (n === 1 && reply.type === 'done') { late.push(() => helper.arrive(reply)); return []; } return [reply]; } });
  const { tick } = watch(t), input = place(squares, hills), called = landLight(input, landLightWorkers(source));
  let result: Awaited<typeof called> | null = null, slow = 0;
  void called.then(light => { result = light; }, () => {});
  await waitUntil('the light', () => {
    // Two ticks of silence before each answer.
    if (late.length > 0) { tick(); tick(); slow++; late.shift()!(); }
    return result !== null;
  }, { intervalMs: 1 });
  assert.deepEqual(result, expectedOf(input));
  assert.ok(slow > 2);
  assertClean(2);
});

test('after the result the same helpers walk again without bounce', async t => {
  const { helpers, assertClean } = setUp(t), input = place(crooked, holed), expected = expectedOf(input), phases: LandLightPhase[] = [];
  let kept = async () => {}, given: unknown = null;
  const result = await runLandLightWorkers(input, source, {
    onPhase: phase => phases.push(phase),
    afterResult: async (light, runSkyOnly) => {
      given = light;
      kept = runSkyOnly;
      assert.deepEqual(light, expected);
      assert.ok(helpers.every(({ isEnded }) => !isEnded));
      await runSkyOnly();
      await runSkyOnly();
      assert.ok(helpers.every(({ isEnded }) => !isEnded));
    },
  });
  assert.equal(result, given);
  assert.deepEqual(result, expected);
  assert.deepEqual(phases.map(({ name }) => name), ['start', 'prepare', 'sun', 'copies', 'gather', 'fill', 'sky', 'sky']);
  const gather = phases[4]!, count = ({ strips }: LandLightPhase) => strips.reduce((a, b) => a + b);
  // Besides the arrays of the gather there is one strip of bytes that are thrown away.
  for (const sky of phases.slice(6)) {
    assert.equal(count(sky), count(gather));
    assert.equal(sky.working.primary, gather.working.primary + sky.working.transport / 6);
    assert.deepEqual(sky.working.helpers, gather.working.helpers);
  }
  assertClean(2);
  await assert.rejects(kept(), /the call has ended/);
});

test('a failure after the result still rejects and cleans up', async t => {
  const { helpers, assertClean } = setUp(t), input = place(squares, hills), never = new Promise<void>(() => {});
  await assert.rejects(runLandLightWorkers(input, source, { afterResult: () => refuse() }), /refused/);
  await assert.rejects(runLandLightWorkers(input, source, { afterResult: async () => refuse() }), /refused/);
  // A helper dies while nothing is asked of it.
  await assert.rejects(runLandLightWorkers(input, source, { afterResult: () => { helpers.at(-1)!.crash('gone'); return never; } }), /helper 2: gone/);
  await assert.rejects(runLandLightWorkers(input, source, { afterResult: () => { setImmediate(() => helpers.at(-1)!.crash('gone')); return never; } }), /helper 2: gone/);
  assertClean(8);
  // A walk that nobody waited for ends with the call.
  let left: Promise<void> = never;
  await runLandLightWorkers(input, source, { afterResult: (_light, runSkyOnly) => { left = assert.rejects(runSkyOnly(), /the call has ended/); } });
  await left;
  assertClean(10);
});

test('nothing of the working memory outlives a call, also if its caller lives on', async t => {
  setFlagsFromString('--expose_gc');
  const collect = runInNewContext('gc') as () => void, made: WeakRef<ArrayBuffer>[] = [], buffers = globalThis.ArrayBuffer;
  t.after(() => { globalThis.ArrayBuffer = buffers; });
  const plan: Plan = {}, { assertClean } = setUp(t, plan), input = place(squares, hills), kept: (() => Promise<void>)[] = [];
  globalThis.ArrayBuffer = new Proxy(buffers, { construct: (target, args) => { const buffer = Reflect.construct(target, args) as ArrayBuffer; made.push(new WeakRef(buffer)); return buffer; } });
  const released = async (what: string) => {
    // The arena and the six buffers of the strips at least.
    assert.ok(made.length >= 7, `${made.length} buffers`);
    await waitUntil(`the buffers are gone after ${what}`, () => { collect(); return made.every(buffer => buffer.deref() === undefined); });
    made.length = 0;
  };
  const result = await runLandLightWorkers(input, source, { afterResult: (_light, runSkyOnly) => { kept.push(runSkyOnly); } });
  await released('a good call');
  plan.answer = (_n, reply) => reply.type === 'done' ? [null] : [reply];
  await assert.rejects(runLandLightWorkers(input, source), /nobody asked for/);
  await released('a failed call');
  assertClean(4);
  assert.equal(kept.length, 1);
  assert.equal(result.length, 4);
});

test('the bundled script gives the same bytes on real threads', async t => {
  const { outputFiles, warnings } = buildSync({ entryPoints: [fileURLToPath(new URL('land-light-helper-main.ts', import.meta.url))], bundle: true, write: false, format: 'iife', target: 'es2022' });
  assert.deepEqual(warnings, []);
  // The message handlers of a dedicated worker on top of a thread of Node.
  const scope = `const { parentPort } = require('node:worker_threads');
    globalThis.postMessage = (message, transfer) => parentPort.postMessage(message, transfer);
    parentPort.on('message', data => globalThis.onmessage?.({ data }));\n`;
  const { Worker: worker } = globalThis, exits: Promise<unknown>[] = [];
  t.after(() => { globalThis.Worker = worker; });
  class ThreadWorker {
    onmessage: ((event: { data: unknown }) => void) | null = null;
    onmessageerror: (() => void) | null = null;
    onerror: ((event: { message: string; preventDefault: () => void }) => void) | null = null;
    private isEnded = false;
    private readonly thread: Promise<Thread | null>;
    constructor(url: string) {
      // Read at once: the URL is gone after the call.
      const text = resolveObjectURL(url)!.text();
      this.thread = text.then(code => {
        if (this.isEnded) return null;
        const thread = new Thread(scope + code, { eval: true });
        thread.on('message', data => this.onmessage?.({ data }));
        thread.on('messageerror', () => this.onmessageerror?.());
        thread.on('error', error => this.onerror?.({ message: String(error), preventDefault: () => {} }));
        return thread;
      });
    }
    postMessage(message: unknown, transfer: ArrayBuffer[]): void {
      const data = structuredClone(message, { transfer });
      void this.thread.then(thread => thread?.postMessage(data));
    }
    terminate(): void {
      this.isEnded = true;
      exits.push(this.thread.then(thread => thread?.terminate()));
    }
  }
  globalThis.Worker = ThreadWorker as unknown as typeof Worker;
  const input = place(crooked, holed), phases: LandLightPhase[] = [];
  assert.deepEqual(await runLandLightWorkers(input, outputFiles[0]!.text, { stripRows: 2, onPhase: phase => phases.push(phase) }), expectedOf(input));
  assert.ok(phases.find(({ name }) => name === 'gather')!.strips.slice(1).every(count => count > 0));
  // A script that is none ends the call.
  await assert.rejects(runLandLightWorkers(input, 'throw new Error("broken")'), /helper [12]: .*broken/);
  await Promise.all(exits);
  assert.equal(exits.length, 4);
});
