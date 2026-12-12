import assert from "node:assert/strict";
import test from "node:test";

import {
  buildHarnessInstructionEditBody,
  formatHarnessInstructionError,
  levelHasOverride,
  levelStateKind,
  mergeUpdatedHarness,
  mountHarnessInstructionsSettings,
  normalizeHarnessItem,
  normalizeLevel,
  sortedModelEntries,
  validateExactModelID,
  type HarnessInstructionsItem,
} from "./settings-harness-instructions.ts";

test("validateExactModelID enforces backend exact model ID rules", () => {
  assert.equal(validateExactModelID("vendor/model-1.0"), "");
  assert.equal(validateExactModelID("exact:model@v2"), "");
  assert.equal(validateExactModelID(""), "empty");
  assert.equal(validateExactModelID(" leading"), "invalid");
  assert.equal(validateExactModelID("trailing "), "invalid");
  assert.equal(validateExactModelID("bad\nline"), "invalid");
  assert.equal(validateExactModelID("bad\tchar"), "invalid");
  assert.equal(validateExactModelID("a".repeat(256)), "");
  assert.equal(validateExactModelID("a".repeat(257)), "invalid");
  // Multi-byte UTF-8 counts bytes, not code units.
  assert.equal(validateExactModelID("가".repeat(86)), "invalid");
});

test("buildHarnessInstructionEditBody emits field-level payloads only", () => {
  assert.deepEqual(
    buildHarnessInstructionEditBody("codex", undefined, "set", "custom base"),
    { harness: "codex", action: "set", text: "custom base" },
  );
  assert.deepEqual(
    buildHarnessInstructionEditBody("codex", undefined, "disable", "ignored"),
    { harness: "codex", action: "disable" },
  );
  assert.deepEqual(
    buildHarnessInstructionEditBody("codex", undefined, "enable"),
    { harness: "codex", action: "enable" },
  );
  assert.deepEqual(
    buildHarnessInstructionEditBody("codex", undefined, "reset"),
    { harness: "codex", action: "reset" },
  );
  assert.deepEqual(
    buildHarnessInstructionEditBody("codex", "exact/model-1", "set", "model text"),
    { harness: "codex", model: "exact/model-1", action: "set", text: "model text" },
  );
  assert.deepEqual(
    buildHarnessInstructionEditBody("codex", "exact/model-1", "reset", "ignored"),
    { harness: "codex", model: "exact/model-1", action: "reset" },
  );
});

test("levelStateKind and levelHasOverride distinguish shipped, custom, disabled, and empty", () => {
  const shipped = normalizeLevel({ shipped: "shipped text", effective: "shipped text" });
  assert.equal(levelStateKind(shipped), "shipped");
  assert.equal(levelHasOverride(shipped), false);

  const custom = normalizeLevel({ shipped: "shipped text", text: "my text", has_text: true, effective: "my text" });
  assert.equal(levelStateKind(custom), "custom");
  assert.equal(levelHasOverride(custom), true);

  const customEmpty = normalizeLevel({ shipped: "shipped text", text: "", has_text: true, effective: "" });
  assert.equal(levelStateKind(customEmpty), "custom");
  assert.equal(levelHasOverride(customEmpty), true);

  const disabled = normalizeLevel({ shipped: "shipped text", text: "kept", has_text: true, disabled: true, effective: "" });
  assert.equal(levelStateKind(disabled), "disabled");
  assert.equal(levelHasOverride(disabled), true);

  const empty = normalizeLevel({ effective: "" });
  assert.equal(levelStateKind(empty), "empty");
  assert.equal(levelHasOverride(empty), false);
});

test("mergeUpdatedHarness replaces one harness while preserving siblings", () => {
  const initial: HarnessInstructionsItem[] = [
    normalizeHarnessItem({ harness: "claude", level: normalizeLevel({ effective: "claude-base", text: "claude-base", has_text: true }) }),
    normalizeHarnessItem({
      harness: "codex",
      level: normalizeLevel({ effective: "shipped", shipped: "shipped" }),
      models: { "m/a": normalizeLevel({ effective: "A", text: "A", has_text: true }) },
    }),
  ];
  const updated = normalizeHarnessItem({
    harness: "codex",
    level: normalizeLevel({ effective: "", shipped: "shipped", disabled: true }),
    models: {
      "m/a": normalizeLevel({ effective: "A", text: "A", has_text: true }),
      "m/b": normalizeLevel({ effective: "B", text: "B", has_text: true }),
    },
  });
  const merged = mergeUpdatedHarness(initial, updated);
  assert.equal(merged.length, 2);
  assert.equal(merged[0]?.harness, "claude");
  assert.equal(merged[0]?.level.effective, "claude-base");
  assert.equal(merged[1]?.harness, "codex");
  assert.equal(merged[1]?.level.disabled, true);
  assert.deepEqual(sortedModelEntries(merged[1]?.models).map(([id]) => id), ["m/a", "m/b"]);
});

test("formatHarnessInstructionError maps 403/400/500 error codes cleanly", () => {
  const statusText = (code: string): string => {
    if (code === "forbidden") return "Read-only: local access required";
    if (code === "invalid_request") return "Invalid request";
    return "";
  };
  assert.equal(formatHarnessInstructionError({ code: "forbidden" }, statusText, "fallback"), "Read-only: local access required");
  assert.equal(formatHarnessInstructionError({ code: "invalid_request" }, statusText, "fallback"), "Invalid request");
  assert.equal(formatHarnessInstructionError({ message: "Server error" }, statusText, "fallback"), "Server error");
  assert.equal(formatHarnessInstructionError(null, statusText, "fallback"), "fallback");
});

// Minimal DOM harness for verifying mountHarnessInstructionsSettings behavior.
class FakeClassList {
  #set = new Set<string>();
  add(...names: string[]): void { for (const n of names) this.#set.add(n); }
  remove(...names: string[]): void { for (const n of names) this.#set.delete(n); }
  contains(name: string): boolean { return this.#set.has(name); }
  toString(): string { return [...this.#set].join(" "); }
  reset(raw: string): void {
    this.#set = new Set(raw.split(/\s+/).filter(Boolean));
  }
}

class FakeEl {
  tagName: string;
  #classList = new FakeClassList();
  textContent = "";
  value = "";
  placeholder = "";
  autocomplete = "";
  spellcheck = true;
  rows = 2;
  hidden = false;
  disabled = false;
  readOnly = false;
  type = "";
  dataset: Record<string, string> = {};
  attrs: Record<string, string> = {};
  children: FakeEl[] = [];
  parent: FakeEl | null = null;
  listeners: Record<string, Array<(ev: { preventDefault: () => void }) => void>> = {};
  ownerDocument: FakeDoc;

  constructor(tag: string, doc: FakeDoc) {
    this.tagName = tag.toUpperCase();
    this.ownerDocument = doc;
  }

  get className(): string { return this.#classList.toString(); }
  set className(v: string) { this.#classList.reset(v); }
  get classList(): FakeClassList { return this.#classList; }
  get isConnected(): boolean { return this.parent !== null || this === this.ownerDocument.root; }

  setAttribute(k: string, v: string): void {
    this.attrs[k] = v;
    if (k.startsWith("data-")) {
      const camel = k.slice(5).replace(/-([a-z])/g, (_, ch: string) => ch.toUpperCase());
      this.dataset[camel] = v;
    }
  }
  removeAttribute(k: string): void { delete this.attrs[k]; }
  getAttribute(k: string): string | null { return this.attrs[k] ?? null; }

  append(...nodes: FakeEl[]): void {
    for (const node of nodes) {
      node.parent = this;
      this.children.push(node);
    }
  }
  replaceChildren(...nodes: FakeEl[]): void {
    for (const child of this.children) child.parent = null;
    this.children = [];
    this.append(...nodes);
  }
  replaceWith(next: FakeEl): void {
    if (!this.parent) return;
    const idx = this.parent.children.indexOf(this);
    if (idx >= 0) {
      next.parent = this.parent;
      this.parent.children[idx] = next;
      this.parent = null;
    }
  }
  addEventListener(type: string, fn: (ev: { preventDefault: () => void }) => void): void {
    (this.listeners[type] ??= []).push(fn);
  }
  dispatch(type: string): void {
    for (const fn of this.listeners[type] ?? []) fn({ preventDefault: () => {} });
  }
  click(): void {
    if (this.disabled) return;
    this.dispatch("click");
  }
  findAll(pred: (el: FakeEl) => boolean): FakeEl[] {
    const out: FakeEl[] = [];
    if (pred(this)) out.push(this);
    for (const child of this.children) out.push(...child.findAll(pred));
    return out;
  }
}

class FakeDoc {
  root: FakeEl;
  constructor() { this.root = new FakeEl("div", this); }
  createElement(tag: string): FakeEl { return new FakeEl(tag, this); }
}

const flush = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 0));

test("mountHarnessInstructionsSettings sends field-level edits, preserves siblings, and shows 403 in-row", async () => {
  const doc = new FakeDoc();
  const host = doc.root;
  const posts: Array<Record<string, unknown>> = [];
  let failNextForbidden = false;

  let codexState: HarnessInstructionsItem = normalizeHarnessItem({
    harness: "codex",
    level: normalizeLevel({ effective: "shipped default", shipped: "shipped default" }),
    models: {
      "model/keep": normalizeLevel({ effective: "keep me", text: "keep me", has_text: true }),
    },
  });

  const request = async (path: string, body?: Record<string, unknown>): Promise<unknown> => {
    if (!body) {
      assert.equal(path, "/api/config/harness-instructions");
      return { harnesses: [codexState] };
    }
    posts.push(body);
    if (failNextForbidden) {
      failNextForbidden = false;
      throw { code: "forbidden", message: "forbidden" };
    }
    if (body.action === "set" && !body.model) {
      codexState = normalizeHarnessItem({
        ...codexState,
        level: normalizeLevel({ shipped: "shipped default", text: String(body.text), has_text: true, effective: String(body.text) }),
      });
    } else if (body.action === "disable" && !body.model) {
      codexState = normalizeHarnessItem({
        ...codexState,
        level: { ...codexState.level, disabled: true, effective: "" },
      });
    }
    return codexState;
  };

  const handle = mountHarnessInstructionsSettings({
    host: host as unknown as HTMLElement,
    scope: "global",
    tr: (k) => k,
    request,
    statusText: (c) => `err:${c}`,
  });

  await flush();

  // Verify harness textarea edit + save sends only harness set payload.
  const harnessBlock = host.findAll((el) => el.dataset.hiLevel === "harness" && el.dataset.hiHarness === "codex")[0];
  assert.ok(harnessBlock);
  const textarea = harnessBlock.findAll((el) => el.dataset.hiTextarea === "1")[0];
  assert.ok(textarea);
  textarea.value = "new harness text";
  textarea.dispatch("input");
  assert.equal(handle.hasDrafts(), true);

  const saveBtn = harnessBlock.findAll((el) => el.dataset.hiAction === "set")[0];
  assert.ok(saveBtn);
  saveBtn.click();
  await flush();

  assert.deepEqual(posts[0], { harness: "codex", action: "set", text: "new harness text" });
  assert.equal(handle.hasDrafts(), false);

  // Sibling model entry must still be present after harness update.
  const sibling = host.findAll((el) => el.dataset.hiModel === "model/keep")[0];
  assert.ok(sibling);

  // 403 error renders in-row without dropping unsaved draft.
  const updatedHarness = host.findAll((el) => el.dataset.hiLevel === "harness" && el.dataset.hiHarness === "codex")[0];
  assert.ok(updatedHarness);
  const ta2 = updatedHarness.findAll((el) => el.dataset.hiTextarea === "1")[0];
  assert.ok(ta2);
  ta2.value = "draft during 403";
  ta2.dispatch("input");
  failNextForbidden = true;
  const saveBtn2 = updatedHarness.findAll((el) => el.dataset.hiAction === "set")[0];
  assert.ok(saveBtn2);
  saveBtn2.click();
  await flush();

  const status = updatedHarness.findAll((el) => el.dataset.hiStatus === "1")[0];
  assert.ok(status);
  assert.equal(status.textContent, "err:forbidden");
  assert.equal(ta2.value, "draft during 403");
  handle.destroy();
});

test("mountHarnessInstructionsSettings renders read-only with Edit in Global outside global scope", async () => {
  const doc = new FakeDoc();
  const host = doc.root;
  let switchedToGlobal = 0;

  const handle = mountHarnessInstructionsSettings({
    host: host as unknown as HTMLElement,
    scope: "project",
    tr: (k) => k,
    request: async () => ({
      harnesses: [{ harness: "codex", level: { effective: "shipped", shipped: "shipped" }, models: {} }],
    }),
    statusText: (c) => c,
    onEditGlobal: () => { switchedToGlobal++; },
  });

  await flush();

  const editGlobalBtn = host.findAll((el) => el.dataset.hiEditGlobal === "1")[0];
  assert.ok(editGlobalBtn);
  editGlobalBtn.click();
  assert.equal(switchedToGlobal, 1);

  const actionBtns = host.findAll((el) => Boolean(el.dataset.hiAction));
  assert.equal(actionBtns.length, 0);
  const addForms = host.findAll((el) => Boolean(el.dataset.hiAddModel));
  assert.equal(addForms.length, 0);
  handle.destroy();
});

test("prototype-named model IDs survive normalization and editor controls", async () => {
  const item = normalizeHarnessItem({
    harness: "codex",
    models: JSON.parse('{"__proto__":{"text":"proto","has_text":true},"constructor":{"text":"ctor","has_text":true}}'),
  });
  assert.deepEqual(sortedModelEntries(item.models).map(([id]) => id), ["__proto__", "constructor"]);
  const doc = new FakeDoc();
  const posts: unknown[] = [];
  const handle = mountHarnessInstructionsSettings({
    host: doc.root as unknown as HTMLElement,
    scope: "global",
    tr: (k) => k,
    statusText: (c) => c,
    request: async (_path, body) => {
      if (body) { posts.push(body); return item; }
      return { harnesses: [item] };
    },
  });
  await flush();
  for (const id of ["__proto__", "constructor"]) {
    const block = doc.root.findAll((el) => el.dataset.hiModel === id)[0];
    assert.ok(block);
    const textarea = block.findAll((el) => el.dataset.hiTextarea === "1")[0];
    assert.ok(textarea);
    assert.equal(textarea.value, id === "__proto__" ? "proto" : "ctor");
    textarea.value = `edited ${id}`;
    textarea.dispatch("input");
    assert.equal(handle.hasDrafts(), true);
    const save = block.findAll((el) => el.dataset.hiAction === "set")[0];
    assert.ok(save);
    save.click();
    await flush();
    assert.deepEqual(posts.at(-1), { harness: "codex", model: id, action: "set", text: `edited ${id}` });
  }
  handle.destroy();
});

for (const first of ["harness", "model"] as const) {
  test(`overlapping sibling saves preserve pending state and newer drafts (${first} response first)`, async () => {
    const doc = new FakeDoc();
    const initial = normalizeHarnessItem({
      harness: "codex",
      level: normalizeLevel({ text: "base", has_text: true }),
      models: { m: normalizeLevel({ text: "model", has_text: true }) },
    });
    const responses = new Map<string, (value: unknown) => void>();
    const handle = mountHarnessInstructionsSettings({
      host: doc.root as unknown as HTMLElement,
      scope: "global", tr: (k) => k, statusText: (c) => c,
      request: (_path, body) => {
        if (!body) return Promise.resolve({ harnesses: [initial] });
        return new Promise((resolve) => responses.set(body.model ? "model" : "harness", resolve));
      },
    });
    // These requests return native promises: one microtask completes each response handler.
    await Promise.resolve();
    const row = (kind: string): FakeEl => {
      const found = doc.root.findAll((el) => el.dataset.hiLevel === kind)[0];
      assert.ok(found);
      return found;
    };
    const field = (kind: string): FakeEl => {
      const found = row(kind).findAll((el) => el.dataset.hiTextarea === "1")[0];
      assert.ok(found);
      return found;
    };
    const button = (kind: string): FakeEl => {
      const found = row(kind).findAll((el) => el.dataset.hiAction === "set")[0];
      assert.ok(found);
      return found;
    };
    for (const kind of ["model", "harness"]) {
      field(kind).value = `saved ${kind}`;
      field(kind).dispatch("input");
      button(kind).click();
    }
    assert.equal(responses.size, 2);
    const snapshots = {
      model: { ...initial, models: { m: normalizeLevel({ text: "saved model", has_text: true }) } },
      harness: { ...initial, level: normalizeLevel({ text: "saved harness", has_text: true, disabled: true }) },
    };
    responses.get(first)!(snapshots[first]);
    await Promise.resolve();
    const last = first === "harness" ? "model" : "harness";
    assert.equal(field(first).value, `saved ${first}`);
    assert.equal(row(last).getAttribute("aria-busy"), "true");
    assert.equal(field(last).readOnly, true);
    assert.equal(button(last).disabled, true);
    // Simulate a late input event/programmatic edit despite the read-only UI.
    field(last).value = "newer draft";
    field(last).dispatch("input");
    responses.get(last)!(snapshots[last]);
    await Promise.resolve();
    assert.equal(field(last).value, "newer draft");
    assert.equal(handle.hasDrafts(), true);
    assert.equal(button(last).disabled, false);
    assert.equal(row(last).getAttribute("aria-busy"), null);
    assert.equal(row(last).findAll((el) => el.dataset.hiStatus === "1")[0]?.textContent,
      "js.settings.harness_instructions.unsaved");
    assert.equal(field(first).value, `saved ${first}`);
    assert.equal(row("harness").findAll((el) => el.dataset.hiLevelState === "disabled").length, 1);
    assert.equal(row("model").findAll((el) => el.className === "hi-code-preview" && el.textContent === "saved model").length, 1);
    handle.destroy();
  });
}

for (const outcome of ["success", "rejection"] as const) {
  test(`overlapping add-model and harness saves preserve current form on ${outcome}`, async () => {
    const doc = new FakeDoc();
    const initial = normalizeHarnessItem({ harness: "codex", level: normalizeLevel({ text: "base", has_text: true }) });
    let resolveAdd!: (value: unknown) => void;
    let rejectAdd!: (err: unknown) => void;
    let resolveHarness!: (value: unknown) => void;
    const handle = mountHarnessInstructionsSettings({
      host: doc.root as unknown as HTMLElement,
      scope: "global", tr: (k) => k, statusText: (c) => `err:${c}`,
      request: (_path, body) => {
        if (!body) return Promise.resolve({ harnesses: [initial] });
        return new Promise((resolve, reject) => {
          if (body.model) { resolveAdd = resolve; rejectAdd = reject; }
          else resolveHarness = resolve;
        });
      },
    });
    await Promise.resolve();
    const find = (key: string): FakeEl => {
      const node = doc.root.findAll((el) => Boolean(el.dataset[key]))[0];
      assert.ok(node, key);
      return node;
    };
    find("hiAddModelInput").value = "added";
    find("hiAddModelInput").dispatch("input");
    find("hiAddModelText").value = "submitted";
    find("hiAddModelText").dispatch("input");
    const originalForm = find("hiAddModel");
    originalForm.dispatch("submit");
    const harness = doc.root.findAll((el) => el.dataset.hiLevel === "harness")[0]!;
    const textarea = harness.findAll((el) => el.dataset.hiTextarea === "1")[0]!;
    textarea.value = "new base";
    textarea.dispatch("input");
    harness.findAll((el) => el.dataset.hiAction === "set")[0]!.click();
    assert.equal(typeof resolveAdd, "function");
    assert.equal(typeof resolveHarness, "function");
    resolveHarness({ ...initial, level: normalizeLevel({ text: "new base", has_text: true }) });
    await Promise.resolve();
    const currentForm = find("hiAddModel");
    assert.notEqual(currentForm, originalForm);
    assert.equal(currentForm.getAttribute("aria-busy"), "true");
    assert.equal(find("hiAddModelInput").readOnly, true);
    assert.equal(find("hiAddModelText").readOnly, true);
    assert.equal(find("hiAddModelSubmit").disabled, true);
    // A late input event must survive even while the normal UI is read-only.
    find("hiAddModelInput").value = "next";
    find("hiAddModelInput").dispatch("input");
    find("hiAddModelText").value = "newer draft";
    find("hiAddModelText").dispatch("input");
    if (outcome === "success") {
      resolveAdd({ ...initial, models: { added: normalizeLevel({ text: "submitted", has_text: true }) } });
    } else {
      rejectAdd({ code: "forbidden" });
    }
    // Success uses then; rejection flows through then into catch.
    await Promise.resolve();
    await Promise.resolve();
    assert.equal(find("hiAddModelInput").value, "next");
    assert.equal(find("hiAddModelText").value, "newer draft");
    assert.equal(handle.hasDrafts(), true);
    assert.equal(find("hiAddModel").getAttribute("aria-busy"), null);
    assert.equal(find("hiAddModelSubmit").disabled, false);
    const savedHarness = doc.root.findAll((el) => el.dataset.hiLevel === "harness")[0]!;
    assert.equal(savedHarness.findAll((el) => el.dataset.hiTextarea === "1")[0]?.value, "new base");
    if (outcome === "success") {
      assert.equal(doc.root.findAll((el) => el.dataset.hiModel === "added").length, 1);
    } else {
      assert.equal(find("hiAddStatus").textContent, "err:forbidden");
      find("hiAddModelText").dispatch("input");
      assert.equal(find("hiAddStatus").textContent, "");
    }
    handle.destroy();
  });
}
