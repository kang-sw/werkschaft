// Shared per-window MutationObserver hub.
//
// Multiple independently loaded bundles (e.g. eager ws-overlay-broker-classic
// and lazy wref-hover) resolve the same hub through `window.__wsDocMutationHub`
// when their version tags match, collapsing overlapping whole-document
// observers into a single MutationObserver instance.

export const DOCUMENT_MUTATION_HUB_VERSION = 1;
export const DOCUMENT_MUTATION_HUB_GLOBAL = "__wsDocMutationHub";

/** Minimal node surface needed for root-containment checks in browsers and Node tests. */
export interface DocumentMutationNode {
  contains?(other: DocumentMutationNode | null): boolean;
  readonly parentNode?: DocumentMutationNode | null | undefined;
  readonly parentElement?: DocumentMutationNode | null | undefined;
}

/** Minimal record shape routed by the hub; compatible with DOM MutationRecord. */
export interface DocumentMutationRecord {
  readonly type: string;
  readonly target: DocumentMutationNode;
  readonly attributeName?: string | null | undefined;
}

/** Subscription options (MutationObserverInit subset; old-value flags omitted). */
export interface DocumentMutationOptions {
  readonly childList?: boolean;
  readonly subtree?: boolean;
  readonly attributes?: boolean;
  readonly attributeFilter?: readonly string[];
  readonly characterData?: boolean;
}

export type DocumentMutationCallback<R extends DocumentMutationRecord = DocumentMutationRecord> = (
  records: R[],
) => void;

export interface DocumentMutationSubscription<
  N extends DocumentMutationNode = DocumentMutationNode,
  R extends DocumentMutationRecord = DocumentMutationRecord,
> {
  readonly root: N;
  readonly options: DocumentMutationOptions;
  readonly callback: DocumentMutationCallback<R>;
}

export interface DocumentMutationHub {
  readonly version: number;
  readonly size: number;
  subscribe<N extends DocumentMutationNode = Node, R extends DocumentMutationRecord = MutationRecord>(
    subscription: DocumentMutationSubscription<N, R>,
  ): () => void;
}

export interface DocumentMutationObserverLike {
  observe(target: any, options?: MutationObserverInit): void;
  disconnect(): void;
  takeRecords?(): DocumentMutationRecord[];
}

export type DocumentMutationObserverCtor = new (
  callback: (records: DocumentMutationRecord[], observer: DocumentMutationObserverLike) => void,
) => DocumentMutationObserverLike;

export interface DocumentMutationHubHost {
  __wsDocMutationHub?: unknown;
  MutationObserver?: DocumentMutationObserverCtor;
}

declare global {
  interface Window {
    __wsDocMutationHub?: DocumentMutationHub;
  }
}

interface ActiveSubscription {
  readonly root: DocumentMutationNode;
  readonly options: DocumentMutationOptions;
  readonly wantsAttributes: boolean;
  readonly attributeFilterSet: ReadonlySet<string> | null;
  readonly callback: (records: DocumentMutationRecord[]) => void;
}

const privateHubs = new WeakMap<object, DocumentMutationHub>();

function nodeContains(root: DocumentMutationNode, target: DocumentMutationNode): boolean {
  if (root === target) return true;
  if (typeof root.contains === "function") return root.contains(target);
  for (let cur = target.parentNode ?? target.parentElement; cur; cur = cur.parentNode ?? cur.parentElement) {
    if (cur === root) return true;
  }
  return false;
}

function wantsAttributes(options: DocumentMutationOptions): boolean {
  if (options.attributes === false) return false;
  return Boolean(options.attributes || options.attributeFilter !== undefined);
}

function matchesSubscription(record: DocumentMutationRecord, sub: ActiveSubscription): boolean {
  switch (record.type) {
    case "childList":
      if (!sub.options.childList) return false;
      break;
    case "characterData":
      if (!sub.options.characterData) return false;
      break;
    case "attributes":
      if (!sub.wantsAttributes) return false;
      if (
        sub.attributeFilterSet &&
        (typeof record.attributeName !== "string" || !sub.attributeFilterSet.has(record.attributeName))
      ) {
        return false;
      }
      break;
    default:
      return false;
  }
  const target = record.target;
  if (!target) return false;
  return sub.options.subtree ? nodeContains(sub.root, target) : target === sub.root;
}

function mergeOptions(subs: Iterable<ActiveSubscription>): MutationObserverInit | null {
  let childList = false;
  let subtree = false;
  let characterData = false;
  let allAttributes = false;
  let hasFilteredAttributes = false;
  const filter = new Set<string>();

  for (const sub of subs) {
    if (sub.options.childList) childList = true;
    if (sub.options.subtree) subtree = true;
    if (sub.options.characterData) characterData = true;
    if (sub.wantsAttributes) {
      if (sub.attributeFilterSet === null) {
        allAttributes = true;
      } else {
        hasFilteredAttributes = true;
        for (const name of sub.attributeFilterSet) filter.add(name);
      }
    }
  }

  const attributes = allAttributes || hasFilteredAttributes;
  if (!childList && !attributes && !characterData) return null;

  const merged: MutationObserverInit = {};
  if (childList) merged.childList = true;
  if (subtree) merged.subtree = true;
  if (characterData) merged.characterData = true;
  if (attributes) {
    merged.attributes = true;
    if (!allAttributes) merged.attributeFilter = [...filter];
  }
  return merged;
}

function isCompatibleHub(value: unknown): value is DocumentMutationHub {
  if (!value || typeof value !== "object") return false;
  const candidate = value as Partial<DocumentMutationHub>;
  return candidate.version === DOCUMENT_MUTATION_HUB_VERSION && typeof candidate.subscribe === "function";
}

function createNoopHub(): DocumentMutationHub {
  return {
    version: DOCUMENT_MUTATION_HUB_VERSION,
    get size() {
      return 0;
    },
    subscribe() {
      return () => {};
    },
  };
}

/** Create an isolated hub backed by a single `MutationObserver` instance. */
export function createDocumentMutationHub(ObserverCtor: DocumentMutationObserverCtor): DocumentMutationHub {
  const active = new Set<ActiveSubscription>();

  const dispatch = (records: DocumentMutationRecord[], snapshot = [...active]): void => {
    if (records.length === 0 || active.size === 0) return;
    let firstErr: unknown;
    let hasErr = false;
    for (const sub of snapshot) {
      if (!active.has(sub)) continue;
      const matched: DocumentMutationRecord[] = [];
      for (const record of records) {
        if (matchesSubscription(record, sub)) matched.push(record);
      }
      if (matched.length === 0) continue;
      try {
        sub.callback(matched);
      } catch (err) {
        if (!hasErr) {
          hasErr = true;
          firstErr = err;
        }
      }
    }
    if (hasErr) throw firstErr;
  };

  const observer = new ObserverCtor(records => dispatch(records));

  const observeRoot = (root: DocumentMutationNode): void => {
    const forRoot: ActiveSubscription[] = [];
    for (const sub of active) {
      if (sub.root === root) forRoot.push(sub);
    }
    const merged = mergeOptions(forRoot);
    if (merged) observer.observe(root, merged);
  };

  const reobserveAll = (): void => {
    const pending = active.size > 0 ? observer.takeRecords?.() : undefined;
    observer.disconnect();
    if (active.size === 0) return;
    const byRoot = new Map<DocumentMutationNode, ActiveSubscription[]>();
    for (const sub of active) {
      let list = byRoot.get(sub.root);
      if (!list) {
        list = [];
        byRoot.set(sub.root, list);
      }
      list.push(sub);
    }
    for (const [root, list] of byRoot) {
      const merged = mergeOptions(list);
      if (merged) observer.observe(root, merged);
    }
    if (pending && pending.length > 0) dispatch(pending);
  };

  return {
    version: DOCUMENT_MUTATION_HUB_VERSION,
    get size() {
      return active.size;
    },
    subscribe<N extends DocumentMutationNode = Node, R extends DocumentMutationRecord = MutationRecord>(
      subscription: DocumentMutationSubscription<N, R>,
    ): () => void {
      const attrRequested = wantsAttributes(subscription.options);
      const entry: ActiveSubscription = {
        root: subscription.root,
        options: subscription.options,
        wantsAttributes: attrRequested,
        attributeFilterSet:
          attrRequested && subscription.options.attributeFilter !== undefined
            ? new Set(subscription.options.attributeFilter)
            : null,
        callback: subscription.callback as (records: DocumentMutationRecord[]) => void,
      };
      // Queued records belong only to the audience that existed before joining.
      // Dispatch after observing so callback mutations are post-join records.
      const audience = [...active];
      const pending = observer.takeRecords?.();
      active.add(entry);

      let removed = false;
      const unsubscribe = () => {
        if (removed) return;
        removed = true;
        if (!active.delete(entry)) return;
        reobserveAll();
      };
      try {
        observeRoot(entry.root);
        if (pending?.length) dispatch(pending, audience);
      } catch (err) {
        // A failed subscribe must not leave an entry without its cleanup handle.
        try { unsubscribe(); } finally { throw err; }
      }
      return unsubscribe;
    },
  };
}

/**
 * Get or create the shared per-window hub on `window.__wsDocMutationHub`.
 * If an incompatible version or malformed global is already present, returns a
 * bundle-private hub without overwriting the foreign global.
 */
export function getDocumentMutationHub(
  win: DocumentMutationHubHost | Window | null | undefined = typeof window !== "undefined" ? window : undefined,
): DocumentMutationHub {
  let existing: unknown;
  let readable = false;
  if (win) {
    try {
      existing = (win as DocumentMutationHubHost)[DOCUMENT_MUTATION_HUB_GLOBAL];
      readable = true;
    } catch {
      readable = false;
    }
  }

  if (readable && existing !== undefined) {
    if (isCompatibleHub(existing)) return existing;
    const cached = privateHubs.get(win as object);
    if (cached) return cached;
  }

  const Ctor =
    (readable ? (win as DocumentMutationHubHost).MutationObserver : undefined) ??
    (typeof MutationObserver === "function" ? MutationObserver : undefined);
  if (!Ctor) return createNoopHub();

  const hub = createDocumentMutationHub(Ctor);
  if (win && readable) {
    if (existing === undefined) {
      try {
        (win as Record<string, unknown>)[DOCUMENT_MUTATION_HUB_GLOBAL] = hub;
      } catch {
        privateHubs.set(win as object, hub);
      }
    } else {
      privateHubs.set(win as object, hub);
    }
  }
  return hub;
}
