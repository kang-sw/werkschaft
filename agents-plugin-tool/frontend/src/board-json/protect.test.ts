import assert from "node:assert/strict";
import test from "node:test";
import { TestDocument, TestElement } from "../ws-view/test-dom.ts";
import {
  CONFLICT_CLASS,
  CONFLICT_DISMISS_CLASS,
  CONFLICT_KEY_ATTR,
  CONFLICT_KIND_ATTR,
  createCompositionTracker,
  defaultIsProtected,
  ensureConflictIndicator,
  hasPressedChoice,
  localDraftText,
  removeConflictIndicator,
} from "./protect.ts";

function protectDocument(): TestDocument {
  const doc = new TestDocument(), rawCreate = doc.createElement.bind(doc);
  const adapted = new WeakSet<TestElement>();
  function adapt(el: TestElement): TestElement {
    if (adapted.has(el)) return el;
    adapted.add(el);
    const compound = (node: TestElement, selector: string): boolean => {
      let s = selector.trim();
      const id = /#([\w-]+)/.exec(s);
      if (id) {
        if (node.id !== id[1]) return false;
        s = s.replace(/#[\w-]+/, "");
      }
      return TestElement.prototype.matches.call(node, s);
    };
    const matchesSelector = (node: TestElement, selector: string): boolean =>
      selector.split(",").some(raw => {
        const parts = raw.trim().split(/\s+/);
        if (!compound(node, parts[parts.length - 1]!)) return false;
        let ancestor = node.parentNode;
        for (let i = parts.length - 2; i >= 0; i--) {
          while (ancestor && !compound(ancestor, parts[i]!)) ancestor = ancestor.parentNode;
          if (!ancestor) return false;
          ancestor = ancestor.parentNode;
        }
        return true;
      });
    el.matches = (selector: string): boolean => matchesSelector(el, selector);
    el.querySelectorAll = (selector: string): TestElement[] => {
      const out: TestElement[] = [];
      for (const raw of selector.split(",")) {
        let s = raw.trim();
        const direct = s.startsWith(":scope > ");
        if (direct) s = s.slice(9);
        const walk = (parent: TestElement, depth: number): void => {
          for (const child of parent.children) {
            if (matchesSelector(child, s) && (!direct || depth === 0)) out.push(child);
            if (!direct) walk(child, depth + 1);
          }
        };
        walk(el, 0);
      }
      return [...new Set(out)];
    };
    Object.defineProperty(el, "remove", { configurable: true, value: () => { el.parentNode?.removeChild(el); } });
    return el;
  }
  doc.createElement = (tag: string): TestElement => adapt(rawCreate(tag));
  return doc;
}

function addChild(doc: TestDocument, parent: TestElement, tag: string, setup?: (el: TestElement) => void): TestElement {
  const el = doc.createElement(tag);
  setup?.(el);
  parent.appendChild(el);
  return el;
}

function setActive(doc: TestDocument, active: TestElement | null): void {
  Object.defineProperty(doc, "activeElement", { configurable: true, writable: true, value: active });
}

function setField(
  field: TestElement,
  opts: { value?: string; defaultValue?: string; type?: string; checked?: boolean; defaultChecked?: boolean; disabled?: boolean } = {},
): void {
  Object.defineProperties(field, {
    value: { configurable: true, writable: true, value: opts.value ?? "" },
    defaultValue: { configurable: true, writable: true, value: opts.defaultValue ?? "" },
    type: { configurable: true, writable: true, value: opts.type ?? "text" },
    checked: { configurable: true, writable: true, value: opts.checked ?? false },
    defaultChecked: { configurable: true, writable: true, value: opts.defaultChecked ?? false },
    disabled: { configurable: true, writable: true, value: opts.disabled ?? false },
  });
}

function setSelection(doc: TestDocument, selected: TestElement | null): { collapse(): void } {
  const state = { isCollapsed: false, rangeCount: 1 };
  Object.defineProperty(doc, "defaultView", {
    configurable: true,
    value: {
      getSelection: () => ({
        get isCollapsed() { return state.isCollapsed; },
        get rangeCount() { return state.rangeCount; },
        getRangeAt: () => ({
          collapsed: state.isCollapsed,
          intersectsNode: (node: unknown) => {
            const el = node as TestElement;
            return !!selected && (el === selected || el.contains(selected) || selected.contains(el));
          },
        }),
      }),
    },
  });
  return { collapse() { state.isCollapsed = true; } };
}

test("default protection scopes focus, IME, selections and transient UI to their cards", () => {
  const doc = protectDocument();
  const a = addChild(doc, doc.body, "article"), b = addChild(doc, doc.body, "article");
  const aSpan = addChild(doc, a, "span"), aFrame = addChild(doc, a, "iframe");
  const aField = addChild(doc, a, "textarea"), bField = addChild(doc, b, "textarea");
  setField(aField);
  setField(bField);

  // Focus protects the enclosing card, but frame hosts defer to external selection ownership.
  setActive(doc, aSpan);
  assert.equal(defaultIsProtected(a.dom), true);
  assert.equal(defaultIsProtected(b.dom), false);
  setActive(doc, aFrame);
  assert.equal(defaultIsProtected(a.dom), false);
  setActive(doc, doc.body);
  assert.equal(defaultIsProtected(a.dom), false);

  // IME guard tracks its composing target even after focus leaves; legacy zero-arg predicates are ignored.
  assert.equal(defaultIsProtected(a.dom, () => true), false);
  const tracker = createCompositionTracker(aField.dom);
  aField.emit("compositionstart");
  assert.equal(defaultIsProtected(a.dom, tracker.isComposing), true);
  assert.equal(defaultIsProtected(b.dom, tracker.isComposing), false);
  aField.emit("compositionend");
  assert.equal(defaultIsProtected(a.dom, tracker.isComposing), false);
  aField.emit("compositionstart");
  tracker.dispose();
  assert.equal(defaultIsProtected(a.dom, tracker.isComposing), false);

  // Non-collapsed selection range intersection protects only its card; collapsed selection is transient.
  const aText = addChild(doc, a, "p"), bText = addChild(doc, b, "p");
  const selection = setSelection(doc, aText);
  assert.equal(defaultIsProtected(a.dom), true);
  assert.equal(defaultIsProtected(b.dom), false);
  selection.collapse();
  assert.equal(defaultIsProtected(a.dom), false);
  setSelection(doc, null);

  // Real drafts are distinct from transient open/focus UI.
  const draftCard = addChild(doc, doc.body, "article");
  const pressed = addChild(doc, draftCard, "button", el => {
    el.className = "opt";
    el.setAttribute("data-opt", "A");
    el.setAttribute("aria-pressed", "true");
  });
  void pressed;
  const textarea = addChild(doc, draftCard, "textarea");
  setField(textarea, { value: "typed answer", defaultValue: "" });
  const checkbox = addChild(doc, draftCard, "input", el => { el.setAttribute("value", "checked-val"); });
  setField(checkbox, { type: "checkbox", checked: true, defaultChecked: false, value: "checked-val" });
  assert.equal(defaultIsProtected(draftCard.dom), true);
  assert.equal(localDraftText(draftCard.dom), "A\ntyped answer\nchecked-val");
  const disabled = addChild(doc, doc.body, "article");
  const disabledInput = addChild(doc, disabled, "input");
  setField(disabledInput, { value: "dirty", defaultValue: "", disabled: true });
  assert.equal(defaultIsProtected(disabled.dom), false);
  const unchecked = addChild(doc, doc.body, "article");
  const uncheck = addChild(doc, unchecked, "input");
  setField(uncheck, { type: "checkbox", checked: false, defaultChecked: true });
  assert.equal(localDraftText(unchecked.dom), "no");
  const noCard = addChild(doc, doc.body, "article");
  noCard.setAttribute("data-no", "1");
  assert.equal(defaultIsProtected(noCard.dom), false, "a no choice alone is transient, not a blocking draft");
  assert.equal(localDraftText(noCard.dom), "no");
  const nestedNo = addChild(doc, doc.body, "article");
  const nestedNoControl = addChild(doc, nestedNo, "button");
  nestedNoControl.setAttribute("data-no", "1");
  assert.equal(hasPressedChoice(nestedNo.dom), true, "nested live-only no state is still a choice");
  assert.equal(defaultIsProtected(nestedNo.dom), false);

  const transient = addChild(doc, doc.body, "article");
  const trigger = addChild(doc, transient, "button");
  trigger.setAttribute("data-bpc-trigger", "1");
  trigger.setAttribute("aria-expanded", "true");
  assert.equal(defaultIsProtected(transient.dom), true);
  assert.equal(localDraftText(transient.dom), null);
  const pillCard = addChild(doc, doc.body, "article");
  const slot = addChild(doc, pillCard, "div");
  slot.className = "bpc-pill-slot";
  const pill = addChild(doc, slot, "span");
  pill.className = "bpc-pending-pill";
  assert.equal(defaultIsProtected(pillCard.dom), true);
  assert.equal(localDraftText(pillCard.dom), null);
  const reply = addChild(doc, doc.body, "article");
  const treply = addChild(doc, reply, "div");
  treply.className = "wb-treply";
  treply.setAttribute("data-treply-open", "1");
  treply.setAttribute("data-treply-has-draft", "0");
  assert.equal(defaultIsProtected(reply.dom), true);
  assert.equal(localDraftText(reply.dom), null);
  treply.setAttribute("data-treply-open", "0");
  treply.setAttribute("data-treply-has-draft", "1");
  assert.equal(defaultIsProtected(reply.dom), true);
});

function translate(key: string): string {
  return ({
    "js.wb.copy": "Copy",
    "js.delivery.discard": "Discard",
    "js.xhud.pk.copyfail": "Copy failed",
    "js.wb.diff.modified": "Modified remotely",
    "wb.csr.conflict_settled": "Settled remotely",
    "wb.csr.conflict_deleted": "Deleted remotely",
  } as Record<string, string>)[key] ?? key;
}

function indicatorFixture(local = "local draft", external: string | null = "external draft") {
  const doc = protectDocument();
  const card = addChild(doc, doc.body, "article");
  const field = addChild(doc, card, "textarea");
  setField(field, { value: local, defaultValue: "" });
  const state = {
    external,
    current: true,
    release: true as boolean,
    releases: [] as Array<{ card: Element; expected: string | null }>,
    dismissed: [] as string[],
  };
  const actions = () => ({
    draftOwner: {
      text: () => state.external,
      release: (target: Element, expected: string | null) => {
        state.releases.push({ card: target, expected });
        return state.release;
      },
    },
    isCurrent: () => state.current,
    onDismissConflict: (key: string) => { state.dismissed.push(key); },
  });
  ensureConflictIndicator(card.dom, "item-1", "changed", translate, actions());
  const bar = card.querySelector("." + CONFLICT_CLASS)!;
  return { doc, card, field, bar, state, actions };
}

function setClipboard(doc: TestDocument, write: (text: string) => Promise<void>) {
  const calls: string[] = [];
  Object.defineProperty(doc, "defaultView", {
    configurable: true,
    value: { navigator: { clipboard: { writeText: (text: string) => { calls.push(text); return write(text); } } } },
  });
  return calls;
}

function deferredWrite() {
  const gate: { resolve?: () => void; reject?: (reason?: unknown) => void } = {};
  const promise = new Promise<void>((resolve, reject) => { gate.resolve = resolve; gate.reject = reject; });
  return { promise, resolve: () => gate.resolve!(), reject: (reason?: unknown) => gate.reject!(reason) };
}

async function flushMicrotasks(): Promise<void> {
  await Promise.resolve();
  await Promise.resolve();
}

test("conflict indicator keeps one bounded notice and updates its kind/key", () => {
  const doc = protectDocument();
  const card = addChild(doc, doc.body, "article");
  const actions = { draftOwner: { text: () => null, release: () => true } };
  assert.equal(ensureConflictIndicator(card.dom, "k1", "changed", translate, actions), true);
  const bar = card.querySelector("." + CONFLICT_CLASS)!;
  assert.equal(bar.getAttribute("role"), "status");
  assert.equal(bar.getAttribute(CONFLICT_KEY_ATTR), "k1");
  assert.equal(bar.getAttribute(CONFLICT_KIND_ATTR), "changed");
  assert.equal(bar.querySelector(".wb-csr-conflict-text")!.textContent, "Modified remotely");
  assert.equal(ensureConflictIndicator(card.dom, "k1", "changed", translate, actions), false);
  assert.equal(card.querySelectorAll("." + CONFLICT_CLASS).length, 1);
  assert.equal(ensureConflictIndicator(card.dom, "k1", "settled", translate, actions), true);
  assert.equal(bar.getAttribute(CONFLICT_KIND_ATTR), "settled");
  assert.equal(bar.querySelector(".wb-csr-conflict-text")!.textContent, "Settled remotely");
  assert.equal(ensureConflictIndicator(card.dom, "k2", "deleted", translate, actions), true);
  assert.equal(card.querySelectorAll("." + CONFLICT_CLASS).length, 1);
  const replaced = card.querySelector("." + CONFLICT_CLASS)!;
  assert.equal(replaced.getAttribute(CONFLICT_KEY_ATTR), "k2");
  assert.equal(replaced.getAttribute(CONFLICT_KIND_ATTR), "deleted");
  assert.equal(removeConflictIndicator(card.dom), true);
  assert.equal(card.querySelectorAll("." + CONFLICT_CLASS).length, 0);
  assert.equal(removeConflictIndicator(card.dom), false);
});

test("conflict copy and discard release only the unchanged current draft owner", async () => {
  // Successful copy sends both local and external draft text and releases the exact expected draft.
  {
    const f = indicatorFixture();
    const gate = deferredWrite();
    const copied = setClipboard(f.doc, () => gate.promise);
    f.bar.querySelector(".wb-csr-conflict-copy")!.emit("click");
    assert.deepEqual(copied, ["local draft\nexternal draft"]);
    assert.equal(f.state.releases.length, 0, "release waits for clipboard permission");
    gate.resolve();
    await flushMicrotasks();
    assert.deepEqual(f.state.releases.map(r => r.expected), ["external draft"]);
    assert.equal(f.state.releases[0]!.card, f.card.dom);
    assert.deepEqual(f.state.dismissed, ["item-1"]);
  }
  // Explicit discard also reads the owner at action time and releases it.
  {
    const f = indicatorFixture("", "old external");
    const copied = setClipboard(f.doc, () => Promise.resolve());
    f.state.external = "new external";
    f.bar.querySelector("." + CONFLICT_DISMISS_CLASS)!.emit("click");
    assert.deepEqual(copied, []);
    assert.deepEqual(f.state.releases.map(r => r.expected), ["new external"]);
    assert.deepEqual(f.state.dismissed, ["item-1"]);
  }
  // A changed draft vetoes release; the notice remains until a valid action.
  {
    const f = indicatorFixture();
    f.state.release = false;
    f.bar.querySelector("." + CONFLICT_DISMISS_CLASS)!.emit("click");
    assert.equal(f.state.releases.length, 1);
    assert.deepEqual(f.state.dismissed, []);
    assert.ok(f.card.querySelector("." + CONFLICT_CLASS));
  }
  // Clipboard failure reports copy failure without releasing the draft.
  {
    const f = indicatorFixture();
    setClipboard(f.doc, () => Promise.reject(new Error("denied")));
    f.bar.querySelector(".wb-csr-conflict-copy")!.emit("click");
    await flushMicrotasks();
    assert.equal(f.bar.querySelector(".wb-csr-conflict-error")!.textContent, "Copy failed");
    assert.equal(f.state.releases.length, 0);
    assert.deepEqual(f.state.dismissed, []);
  }
});

test("stale, changed or non-current conflict actions never release", async () => {
  // Local text changes while the clipboard permission prompt is pending.
  {
    const f = indicatorFixture();
    const gate = deferredWrite();
    setClipboard(f.doc, () => gate.promise);
    f.bar.querySelector(".wb-csr-conflict-copy")!.emit("click");
    setField(f.field, { value: "changed while copying", defaultValue: "" });
    gate.resolve();
    await flushMicrotasks();
    assert.equal(f.state.releases.length, 0);
    assert.deepEqual(f.state.dismissed, []);
  }
  // Editing events invalidate the pending action even when text ends up equal.
  {
    const f = indicatorFixture();
    const gate = deferredWrite();
    setClipboard(f.doc, () => gate.promise);
    f.bar.querySelector(".wb-csr-conflict-copy")!.emit("click");
    f.card.emit("input");
    gate.resolve();
    await flushMicrotasks();
    assert.equal(f.state.releases.length, 0);
  }
  // External draft text changes while permission is pending.
  {
    const f = indicatorFixture();
    const gate = deferredWrite();
    setClipboard(f.doc, () => gate.promise);
    f.bar.querySelector(".wb-csr-conflict-copy")!.emit("click");
    f.state.external = "external changed";
    gate.resolve();
    await flushMicrotasks();
    assert.equal(f.state.releases.length, 0);
  }
  // Notice loses current ownership, disconnects, or is removed before resolution.
  for (const stale of ["not-current", "disconnected", "removed"] as const) {
    const f = indicatorFixture();
    const gate = deferredWrite();
    setClipboard(f.doc, () => gate.promise);
    f.bar.querySelector(".wb-csr-conflict-copy")!.emit("click");
    if (stale === "not-current") f.state.current = false;
    else if (stale === "disconnected") f.card.isConnected = false;
    else removeConflictIndicator(f.card.dom);
    gate.resolve();
    await flushMicrotasks();
    assert.equal(f.state.releases.length, 0, stale);
    assert.deepEqual(f.state.dismissed, [], stale);
  }
  // Non-current and disconnected cards also ignore immediate discard.
  {
    const f = indicatorFixture();
    f.state.current = false;
    f.bar.querySelector("." + CONFLICT_DISMISS_CLASS)!.emit("click");
    assert.equal(f.state.releases.length, 0);
    const g = indicatorFixture();
    g.card.isConnected = false;
    g.bar.querySelector("." + CONFLICT_DISMISS_CLASS)!.emit("click");
    assert.equal(g.state.releases.length, 0);
  }
});
