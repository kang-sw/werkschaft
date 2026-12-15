import test from "node:test";
import assert from "node:assert/strict";
import {
  DOCUMENT_MUTATION_HUB_GLOBAL,
  DOCUMENT_MUTATION_HUB_VERSION,
  createDocumentMutationHub,
  getDocumentMutationHub,
  type DocumentMutationHubHost,
  type DocumentMutationNode,
  type DocumentMutationObserverLike,
  type DocumentMutationRecord,
} from "./document-mutation-hub.ts";

interface FakeNode extends DocumentMutationNode {
  name: string;
  parentNode: FakeNode | null;
  children: FakeNode[];
  contains(other: DocumentMutationNode | null): boolean;
}

function makeNode(name: string, parent: FakeNode | null = null): FakeNode {
  const node: FakeNode = {
    name,
    parentNode: parent,
    children: [],
    contains(other: DocumentMutationNode | null): boolean {
      for (let cur = other ?? null; cur; cur = cur.parentNode ?? cur.parentElement ?? null) {
        if (cur === node) return true;
      }
      return false;
    },
  };
  if (parent) parent.children.push(node);
  return node;
}

interface ObserveCall {
  target: unknown;
  options: MutationObserverInit | undefined;
}

class FakeMutationObserver implements DocumentMutationObserverLike {
  static instances: FakeMutationObserver[] = [];
  readonly callback: (records: DocumentMutationRecord[], observer: DocumentMutationObserverLike) => void;
  readonly observeCalls: ObserveCall[] = [];
  readonly activeObservations = new Map<unknown, MutationObserverInit | undefined>();
  queuedRecords: DocumentMutationRecord[] = [];
  disconnectCount = 0;

  constructor(callback: (records: DocumentMutationRecord[], observer: DocumentMutationObserverLike) => void) {
    this.callback = callback;
    FakeMutationObserver.instances.push(this);
  }

  observe(target: unknown, options?: MutationObserverInit): void {
    this.observeCalls.push({ target, options });
    this.activeObservations.set(target, options);
  }

  disconnect(): void {
    this.disconnectCount++;
    this.activeObservations.clear();
    this.queuedRecords = [];
  }

  takeRecords(): DocumentMutationRecord[] {
    const out = this.queuedRecords;
    this.queuedRecords = [];
    return out;
  }

  queueRecords(records: DocumentMutationRecord[]): void {
    this.queuedRecords.push(...records);
  }

  flush(): void {
    const pending = this.takeRecords();
    if (pending.length) this.emit(pending);
  }

  emit(records: DocumentMutationRecord[]): void {
    this.callback(records, this);
  }

  static reset(): void {
    FakeMutationObserver.instances = [];
  }
}

test("getDocumentMutationHub is idempotent across simulated bundles and shares one observer across 3 subscribers", async () => {
  FakeMutationObserver.reset();
  const win: DocumentMutationHubHost = { MutationObserver: FakeMutationObserver };
  const bundleBSpec: string = "./document-mutation-hub.ts?simulated-bundle=2";
  const bundleB = (await import(bundleBSpec)) as typeof import("./document-mutation-hub.ts");

  const hubA = getDocumentMutationHub(win);
  const hubB = bundleB.getDocumentMutationHub(win);
  assert.equal(hubA, hubB);
  assert.equal(hubA.version, DOCUMENT_MUTATION_HUB_VERSION);
  assert.equal(win[DOCUMENT_MUTATION_HUB_GLOBAL], hubA);
  assert.equal(FakeMutationObserver.instances.length, 1);

  const docEl = makeNode("html");
  const body = makeNode("body", docEl);
  const card = makeNode("card", body);
  const text = makeNode("#text", card);

  const brokerBatches: DocumentMutationRecord[][] = [];
  const maxBatches: DocumentMutationRecord[][] = [];
  const wrefBatches: DocumentMutationRecord[][] = [];

  const unsubBroker = hubA.subscribe({
    root: docEl,
    options: { childList: true, subtree: true },
    callback: records => brokerBatches.push(records),
  });
  const unsubMax = hubA.subscribe({
    root: body,
    options: { childList: true, subtree: true, attributes: true, attributeFilter: ["data-max", "data-float", "hidden"] },
    callback: records => maxBatches.push(records),
  });
  const unsubWref = hubB.subscribe({
    root: docEl,
    options: { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ["data-rid", "data-th"] },
    callback: records => wrefBatches.push(records),
  });

  assert.equal(FakeMutationObserver.instances.length, 1);
  assert.equal(hubA.size, 3);

  const observer = FakeMutationObserver.instances[0]!;
  // Separate roots = separate observe entries on the same observer, with merged options per root.
  assert.deepEqual(observer.activeObservations.get(body), {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ["data-max", "data-float", "hidden"],
  });
  assert.deepEqual(observer.activeObservations.get(docEl), {
    childList: true,
    subtree: true,
    characterData: true,
    attributes: true,
    attributeFilter: ["data-rid", "data-th"],
  });

  // Deliver a mixed batch:
  // - data-rid on docEl -> wref only
  // - data-max on card -> maximize only
  // - class on card -> none
  // - characterData on text -> wref only
  // - childList on card -> all 3, in one callback per subscriber
  const rAttrRid: DocumentMutationRecord = { type: "attributes", target: docEl, attributeName: "data-rid" };
  const rAttrMax: DocumentMutationRecord = { type: "attributes", target: card, attributeName: "data-max" };
  const rAttrClass: DocumentMutationRecord = { type: "attributes", target: card, attributeName: "class" };
  const rChar: DocumentMutationRecord = { type: "characterData", target: text };
  const rChild: DocumentMutationRecord = { type: "childList", target: card };

  observer.emit([rAttrRid, rAttrMax, rAttrClass, rChar, rChild]);

  assert.equal(brokerBatches.length, 1);
  assert.deepEqual(brokerBatches[0], [rChild]);
  assert.equal(maxBatches.length, 1);
  assert.deepEqual(maxBatches[0], [rAttrMax, rChild]);
  assert.equal(wrefBatches.length, 1);
  assert.deepEqual(wrefBatches[0], [rAttrRid, rChar, rChild]);

  unsubWref();
  unsubMax();
  unsubBroker();
  assert.equal(hubA.size, 0);
  assert.equal(observer.activeObservations.size, 0);
});

test("merged options re-observe on join and disconnect+re-observe on leave until empty", () => {
  FakeMutationObserver.reset();
  const hub = createDocumentMutationHub(FakeMutationObserver);
  const observer = FakeMutationObserver.instances[0]!;
  const root = makeNode("root");
  const other = makeNode("other");

  const u1 = hub.subscribe({
    root,
    options: { childList: true, subtree: false },
    callback: () => {},
  });
  assert.deepEqual(observer.observeCalls.at(-1), {
    target: root,
    options: { childList: true },
  });

  const u2 = hub.subscribe({
    root,
    options: { attributes: true, attributeFilter: ["data-a", "data-b"], subtree: true },
    callback: () => {},
  });
  assert.deepEqual(observer.observeCalls.at(-1), {
    target: root,
    options: { childList: true, subtree: true, attributes: true, attributeFilter: ["data-a", "data-b"] },
  });

  // Unfiltered attributes on the same root drops attributeFilter from the merged observation.
  const u3 = hub.subscribe({
    root,
    options: { attributes: true, characterData: true },
    callback: () => {},
  });
  assert.deepEqual(observer.observeCalls.at(-1), {
    target: root,
    options: { childList: true, subtree: true, characterData: true, attributes: true },
  });

  const uOther = hub.subscribe({
    root: other,
    options: { childList: true },
    callback: () => {},
  });
  assert.equal(observer.activeObservations.size, 2);

  // Leaving disconnects and re-observes remaining merged sets.
  const disconnectsBefore = observer.disconnectCount;
  u3();
  assert.equal(observer.disconnectCount, disconnectsBefore + 1);
  assert.deepEqual(observer.activeObservations.get(root), {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ["data-a", "data-b"],
  });
  assert.deepEqual(observer.activeObservations.get(other), { childList: true });

  // Double unsubscribe is a no-op.
  u3();
  assert.equal(observer.disconnectCount, disconnectsBefore + 1);

  u2();
  assert.deepEqual(observer.activeObservations.get(root), { childList: true });

  u1();
  assert.equal(observer.activeObservations.has(root), false);
  assert.deepEqual(observer.activeObservations.get(other), { childList: true });

  // Last subscriber leaving disconnects and leaves zero active observations.
  uOther();
  assert.equal(hub.size, 0);
  assert.equal(observer.activeObservations.size, 0);

  // Resubscribing reuses the same single MutationObserver instance.
  const u4 = hub.subscribe({ root, options: { childList: true }, callback: () => {} });
  assert.equal(FakeMutationObserver.instances.length, 1);
  assert.deepEqual(observer.activeObservations.get(root), { childList: true });
  u4();
});

test("routing honors root containment, subtree:false direct-root rule, attributeFilter, characterData, and skips zero-match batches", () => {
  FakeMutationObserver.reset();
  const hub = createDocumentMutationHub(FakeMutationObserver);
  const observer = FakeMutationObserver.instances[0]!;

  const html = makeNode("html");
  const head = makeNode("head", html);
  const body = makeNode("body", html);
  const child = makeNode("div", body);
  // Node without .contains() exercises parentNode fallback containment check.
  const parentOnlyRoot: DocumentMutationNode = {};
  const parentOnlyChild: DocumentMutationNode = { parentNode: parentOnlyRoot };

  let directCalls = 0;
  const directRecords: DocumentMutationRecord[] = [];
  let headCalls = 0;
  let allAttrCalls = 0;
  let parentOnlyCalls = 0;

  const uDirect = hub.subscribe({
    root: body,
    options: { childList: true, subtree: false },
    callback: records => {
      directCalls++;
      directRecords.push(...records);
    },
  });
  const uHead = hub.subscribe({
    root: head,
    options: { childList: true, subtree: true },
    callback: () => {
      headCalls++;
    },
  });
  const uAllAttr = hub.subscribe({
    root: body,
    options: { attributes: true, subtree: true },
    callback: () => {
      allAttrCalls++;
    },
  });
  const uParentOnly = hub.subscribe({
    root: parentOnlyRoot,
    options: { characterData: true, subtree: true },
    callback: () => {
      parentOnlyCalls++;
    },
  });

  // Child mutation under body does NOT match subtree:false on body or sibling head.
  const childAdded: DocumentMutationRecord = { type: "childList", target: child };
  observer.emit([childAdded]);
  assert.equal(directCalls, 0);
  assert.equal(headCalls, 0);
  assert.equal(allAttrCalls, 0);
  assert.equal(parentOnlyCalls, 0);

  // Direct mutation on body matches subtree:false.
  const bodyAdded: DocumentMutationRecord = { type: "childList", target: body };
  observer.emit([bodyAdded]);
  assert.equal(directCalls, 1);
  assert.deepEqual(directRecords, [bodyAdded]);

  // Attribute mutation on child inside body matches unfiltered attributes subscriber.
  observer.emit([{ type: "attributes", target: child, attributeName: "data-anything" }]);
  assert.equal(allAttrCalls, 1);
  assert.equal(directCalls, 1);

  // CharacterData on parentNode-only descendant reaches uParentOnly.
  observer.emit([{ type: "characterData", target: parentOnlyChild }]);
  assert.equal(parentOnlyCalls, 1);

  // After unsubscribe, subscriber receives no further batches.
  uDirect();
  observer.emit([bodyAdded]);
  assert.equal(directCalls, 1);

  uHead();
  uAllAttr();
  uParentOnly();
});

test("incompatible version tag or malformed global yields a private hub without overwriting window global", () => {
  FakeMutationObserver.reset();
  const staleHub = { version: DOCUMENT_MUTATION_HUB_VERSION + 1, subscribe: () => () => {} };
  const winStale: DocumentMutationHubHost = {
    [DOCUMENT_MUTATION_HUB_GLOBAL]: staleHub,
    MutationObserver: FakeMutationObserver,
  };

  const private1 = getDocumentMutationHub(winStale);
  const private2 = getDocumentMutationHub(winStale);
  assert.notEqual(private1, staleHub);
  assert.equal(private1, private2);
  assert.equal(winStale[DOCUMENT_MUTATION_HUB_GLOBAL], staleHub);
  assert.equal(FakeMutationObserver.instances.length, 1);

  const root = makeNode("html");
  let seen = 0;
  const unsub = private1.subscribe({
    root,
    options: { childList: true },
    callback: () => { seen++; },
  });
  FakeMutationObserver.instances[0]!.emit([{ type: "childList", target: root }]);
  assert.equal(seen, 1);
  unsub();

  for (const malformed of [null, "bad", 42, {}, { version: DOCUMENT_MUTATION_HUB_VERSION }]) {
    FakeMutationObserver.reset();
    const winBad: DocumentMutationHubHost = {
      [DOCUMENT_MUTATION_HUB_GLOBAL]: malformed,
      MutationObserver: FakeMutationObserver,
    };
    const priv = getDocumentMutationHub(winBad);
    assert.equal(priv.version, DOCUMENT_MUTATION_HUB_VERSION);
    assert.equal(winBad[DOCUMENT_MUTATION_HUB_GLOBAL], malformed);
    assert.equal(FakeMutationObserver.instances.length, 1);
  }
});

test("joining drains only the pre-join batch and leaves callback mutations for both subscribers", () => {
  FakeMutationObserver.reset();
  const hub = createDocumentMutationHub(FakeMutationObserver);
  const observer = FakeMutationObserver.instances[0]!;
  const root = makeNode("html");
  const body = makeNode("body", root);
  const before: DocumentMutationRecord = { type: "childList", target: body };
  const during: DocumentMutationRecord = { type: "attributes", target: body, attributeName: "data-rid" };
  const after: DocumentMutationRecord = { type: "childList", target: root };
  const early: DocumentMutationRecord[][] = [], late: DocumentMutationRecord[][] = [];
  const options = { childList: true, subtree: true, attributeFilter: ["data-rid"] };
  const leaveEarly = hub.subscribe<FakeNode, DocumentMutationRecord>({
    root, options,
    callback(records) {
      early.push(records);
      if (records.includes(before)) {
        assert.equal(hub.size, 2, "the join is effective before dispatching the old batch");
        assert.ok(observer.activeObservations.get(root)?.characterData, "merged observation is installed");
        observer.queueRecords([during]);
      }
    },
  });

  observer.queueRecords([before]);
  const leaveLate = hub.subscribe({
    root, options: { ...options, characterData: true },
    callback: records => late.push(records),
  });
  assert.deepEqual(early, [[before]]);
  assert.deepEqual(late, []);
  assert.deepEqual(observer.queuedRecords, [during], "subscribe takes just one snapshot");

  observer.queueRecords([after]);
  observer.flush();
  observer.flush();
  assert.deepEqual(early, [[before], [during, after]]);
  assert.deepEqual(late, [[during, after]]);
  leaveLate();
  leaveEarly();
});

test("a detached card's queued data-max change is filtered while its parent's removal is delivered", () => {
  FakeMutationObserver.reset();
  const hub = createDocumentMutationHub(FakeMutationObserver);
  const observer = FakeMutationObserver.instances[0]!;
  const root = makeNode("body");
  const card = makeNode("card", root);
  const batches: DocumentMutationRecord[][] = [];
  const unsubscribe = hub.subscribe({
    root, options: { childList: true, subtree: true, attributeFilter: ["data-max"] },
    callback: records => batches.push(records),
  });
  const attr = { type: "attributes", target: card, attributeName: "data-max" };
  observer.queueRecords([attr]);
  observer.flush();
  assert.deepEqual(batches, [[attr]], "the same target matches while attached");

  observer.queueRecords([attr]);
  root.children.pop();
  card.parentNode = null;
  const removal = { type: "childList", target: root, removedNodes: [card] };
  observer.queueRecords([removal]);
  observer.flush();
  assert.deepEqual(batches, [[attr], [removal]]);
  unsubscribe();
});

test("unsubscribe drains pending observer records before disconnect and dispatches only to remaining subscribers", () => {
  FakeMutationObserver.reset();
  const hub = createDocumentMutationHub(FakeMutationObserver);
  const observer = FakeMutationObserver.instances[0]!;
  const root = makeNode("html");
  const child = makeNode("div", root);

  const leavingBatches: DocumentMutationRecord[][] = [];
  const activeBatches: DocumentMutationRecord[][] = [];
  let activeObservationsAtDispatch = 0;

  const unsubLeaving = hub.subscribe({
    root,
    options: { childList: true, subtree: true },
    callback: records => leavingBatches.push(records),
  });
  const unsubActive = hub.subscribe({
    root,
    options: { childList: true, attributes: true, attributeFilter: ["data-rid"], subtree: true },
    callback: records => {
      activeObservationsAtDispatch = observer.activeObservations.size;
      activeBatches.push(records);
    },
  });

  const pendingChild: DocumentMutationRecord = { type: "childList", target: child };
  const pendingAttr: DocumentMutationRecord = { type: "attributes", target: root, attributeName: "data-rid" };
  observer.queueRecords([pendingChild, pendingAttr]);

  // Unsubscribing drains queued records before disconnect() clears them,
  // re-observes remaining subscribers first, and delivers to active ones only.
  unsubLeaving();
  assert.equal(leavingBatches.length, 0);
  assert.equal(activeBatches.length, 1);
  assert.deepEqual(activeBatches[0], [pendingChild, pendingAttr]);
  assert.equal(activeObservationsAtDispatch, 1);
  assert.equal(observer.queuedRecords.length, 0);

  unsubActive();
});

test("matchesSubscription filters type, flags, and attributeFilter before calling root.contains", () => {
  FakeMutationObserver.reset();
  const hub = createDocumentMutationHub(FakeMutationObserver);
  const observer = FakeMutationObserver.instances[0]!;

  let containsCalls = 0;
  const root: DocumentMutationNode = {
    contains() {
      containsCalls++;
      return true;
    },
  };
  const other: DocumentMutationNode = { parentNode: root };
  const seen: DocumentMutationRecord[] = [];

  const unsub = hub.subscribe({
    root,
    options: { attributes: true, attributeFilter: ["data-ok"], subtree: true },
    callback: records => seen.push(...records),
  });

  observer.emit([
    { type: "childList", target: other },
    { type: "characterData", target: other },
    { type: "attributes", target: other, attributeName: "class" },
  ]);
  assert.equal(containsCalls, 0);
  assert.equal(seen.length, 0);

  const matching: DocumentMutationRecord = { type: "attributes", target: other, attributeName: "data-ok" };
  observer.emit([matching]);
  assert.equal(containsCalls, 1);
  assert.deepEqual(seen, [matching]);

  unsub();
});
