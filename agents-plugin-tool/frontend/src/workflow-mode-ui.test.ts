import test from "node:test";
import assert from "node:assert/strict";
import {
  chapterLabelKey,
  effectiveMode,
  fallbackBadge,
  globalConfiguredMode,
  hasModeMetadata,
  hiddenTutorialChapters,
  isNonSWCopy,
  isPlainFolderFallback,
  localizedModeTitle,
  modeAccent,
  modeMetaById,
  modeSignature,
  projectSnapshotUrl,
  renderModeBar,
  renderPage0,
  shouldShowPage0,
  sortedModes,
  visibleTutorialChapters,
  type WorkflowModeSnapshot,
} from "./workflow-mode-ui.ts";

class FakeNode {
  tagName: string;
  className = "";
  id = "";
  type = "";
  disabled = false;
  _text = "";
  children: FakeNode[] = [];
  attrs = new Map<string, string>();
  listeners = new Map<string, Array<(ev: { preventDefault(): void }) => void>>();
  ownerDocument: FakeDoc;

  constructor(doc: FakeDoc, tag: string) {
    this.ownerDocument = doc;
    this.tagName = tag.toUpperCase();
  }

  get textContent(): string {
    return this._text + this.children.map((c) => c.textContent).join("");
  }

  set textContent(v: string) {
    this.children = [];
    this._text = v == null ? "" : String(v);
  }

  setAttribute(k: string, v: string): void {
    this.attrs.set(k, String(v));
  }

  getAttribute(k: string): string | null {
    return this.attrs.has(k) ? (this.attrs.get(k) ?? null) : null;
  }

  appendChild<T extends FakeNode>(child: T): T {
    this.children.push(child);
    return child;
  }

  addEventListener(type: string, fn: (ev: { preventDefault(): void }) => void): void {
    const list = this.listeners.get(type) ?? [];
    list.push(fn);
    this.listeners.set(type, list);
  }

  click(): void {
    if (this.disabled) return;
    const list = this.listeners.get("click") ?? [];
    for (const fn of list) fn({ preventDefault() {} });
  }

  descendants(): FakeNode[] {
    const out: FakeNode[] = [];
    for (const child of this.children) {
      out.push(child, ...child.descendants());
    }
    return out;
  }

  findAttr(attr: string, value?: string): FakeNode[] {
    return this.descendants().filter((n) => {
      const got = n.getAttribute(attr);
      return got !== null && (value === undefined || got === value);
    });
  }

  allText(): string {
    return this.textContent + this.children.map((c) => c.allText()).join(" ");
  }
}

class FakeDoc {
  createElement(tag: string): FakeNode {
    return new FakeNode(this, tag);
  }
}

const SAMPLE_MODES: NonNullable<WorkflowModeSnapshot["modes"]> = [
  {
    id: "wsflow",
    display_order: 20,
    title_key: "js.workflow.mode.wsflow.title",
    summary_key: "js.workflow.mode.wsflow.summary",
    badge_key: "js.workflow.mode.wsflow.badge",
    hidden_tutorial_chapters: [],
    non_sw_onboarding_copy: false,
  },
  {
    id: "vanilla",
    display_order: 10,
    title_key: "js.workflow.mode.vanilla.title",
    summary_key: "js.workflow.mode.vanilla.summary",
    badge_key: "js.workflow.mode.vanilla.badge",
    hidden_tutorial_chapters: ["worktree", "review-gates"],
    non_sw_onboarding_copy: true,
  },
];

const t = (key: string): string => `T:${key}`;

test("effectiveMode resolves workspace effective > workspace configured > global configured > wsflow", () => {
  assert.equal(effectiveMode(null), "wsflow");
  assert.equal(effectiveMode({}), "wsflow");
  assert.equal(
    effectiveMode({
      global_workflow_mode: { configured_mode: "vanilla", source_scope: "global" },
    }),
    "vanilla",
  );
  assert.equal(
    effectiveMode({
      global_workflow_mode: { configured_mode: "wsflow", source_scope: "global" },
      workspace_workflow_mode: {
        configured_mode: "wsflow",
        effective_mode: "vanilla",
        source_scope: "global",
        fallback: true,
        fallback_reason: "non_git_workspace",
      },
    }),
    "vanilla",
  );
});

test("fallbackBadge renders only when fallback===true && fallback_reason===non_git_workspace", () => {
  const doc = new FakeDoc() as unknown as Document;

  const activeSnap: WorkflowModeSnapshot = {
    workspace_workflow_mode: {
      configured_mode: "wsflow",
      effective_mode: "vanilla",
      source_scope: "builtin",
      fallback: true,
      fallback_reason: "non_git_workspace",
    },
  };
  assert.equal(isPlainFolderFallback(activeSnap), true);
  const badge = fallbackBadge(activeSnap, t, doc) as unknown as FakeNode;
  assert.ok(badge);
  assert.equal(badge.className, "workflow-mode-fallback");
  assert.equal(badge.getAttribute("data-workflow-mode-fallback"), "non_git_workspace");
  assert.equal(badge.textContent, "T:js.workflow.mode.fallback");
  assert.equal(badge.getAttribute("title"), "T:js.workflow.mode.fallback_hint");
  assert.equal(badge.getAttribute("aria-label"), "T:js.workflow.mode.fallback_hint");

  // Non-matching cases must return null.
  assert.equal(fallbackBadge(null, t, doc), null);
  assert.equal(
    fallbackBadge(
      {
        workspace_workflow_mode: {
          configured_mode: "vanilla",
          effective_mode: "vanilla",
          source_scope: "global",
          fallback: false,
          fallback_reason: "",
        },
      },
      t,
      doc,
    ),
    null,
  );
  assert.equal(
    fallbackBadge(
      {
        workspace_workflow_mode: {
          configured_mode: "wsflow",
          effective_mode: "vanilla",
          source_scope: "builtin",
          fallback: true,
          fallback_reason: "other_reason",
        },
      },
      t,
      doc,
    ),
    null,
  );
  assert.equal(
    fallbackBadge(
      {
        workspace_workflow_mode: {
          configured_mode: "wsflow",
          effective_mode: "vanilla",
          source_scope: "builtin",
          fallback: false,
          fallback_reason: "non_git_workspace",
        },
      },
      t,
      doc,
    ),
    null,
  );
});

test("sortedModes respects display_order and chapter/copy helpers degrade gracefully without metadata", () => {
  const snap: WorkflowModeSnapshot = {
    workspace_workflow_mode: {
      configured_mode: "vanilla",
      effective_mode: "vanilla",
      source_scope: "global",
      fallback: false,
      fallback_reason: "",
    },
    modes: SAMPLE_MODES,
  };
  assert.equal(hasModeMetadata(snap), true);
  assert.deepEqual(
    sortedModes(snap).map((m) => m.id),
    ["vanilla", "wsflow"],
  );
  assert.equal(modeMetaById(snap)?.id, "vanilla");
  assert.equal(isNonSWCopy(snap), true);
  assert.equal(isNonSWCopy(snap, "wsflow"), false);
  assert.deepEqual(hiddenTutorialChapters(snap), ["worktree", "review-gates"]);
  assert.deepEqual(hiddenTutorialChapters(snap, "wsflow"), []);
  assert.equal(localizedModeTitle(snap, t), "T:js.workflow.mode.vanilla.title");
  assert.equal(modeAccent("vanilla"), "ok");
  assert.equal(modeAccent("wsflow"), "primary");
  assert.equal(modeAccent("custom-mode"), "warn");

  const allChapters = [
    { id: "harness" },
    { id: "workflow" },
    { id: "vrm" },
    { id: "tier-routing" },
    { id: "compaction" },
    { id: "worktree" },
    { id: "review-gates" },
  ];
  assert.deepEqual(
    visibleTutorialChapters(allChapters, snap).map((c) => c.id),
    ["harness", "workflow", "vrm", "tier-routing", "compaction"],
  );
  assert.deepEqual(
    visibleTutorialChapters(allChapters, snap, "wsflow").map((c) => c.id),
    allChapters.map((c) => c.id),
  );

  // Absent metadata degrades to all chapters visible and SW copy preserved.
  assert.equal(hasModeMetadata(null), false);
  assert.equal(isNonSWCopy(null), false);
  assert.deepEqual(visibleTutorialChapters(allChapters, null), allChapters);
});

test("shouldShowPage0 gates strictly on !completed && metadata present && global source_scope === builtin", () => {
  const builtinSnap: WorkflowModeSnapshot = {
    global_workflow_mode: { configured_mode: "wsflow", source_scope: "builtin" },
    modes: SAMPLE_MODES,
  };
  const explicitSnap: WorkflowModeSnapshot = {
    global_workflow_mode: { configured_mode: "wsflow", source_scope: "global" },
    modes: SAMPLE_MODES,
  };
  assert.equal(shouldShowPage0(builtinSnap, false), true);
  assert.equal(shouldShowPage0(builtinSnap, true), false);
  assert.equal(shouldShowPage0(explicitSnap, false), false);
  assert.equal(shouldShowPage0({ global_workflow_mode: { configured_mode: "wsflow", source_scope: "builtin" } }, false), false);
  assert.equal(shouldShowPage0(null, false), false);
  assert.deepEqual(globalConfiguredMode(builtinSnap), { mode: "wsflow", explicit: false, sourceScope: "builtin" });
  assert.deepEqual(globalConfiguredMode(explicitSnap), { mode: "wsflow", explicit: true, sourceScope: "global" });
});

test("renderPage0 renders display_order cards with selectors, handles busy/error/back/settings link", async () => {
  const doc = new FakeDoc();
  const host = doc.createElement("div");
  const selectedCalls: string[] = [];
  const settingsCalls: string[] = [];
  let backCalls = 0;

  let resolveSave: ((res: { ok: boolean; error?: string }) => void) | null = null;
  const snap: WorkflowModeSnapshot = {
    global_workflow_mode: { configured_mode: "wsflow", source_scope: "builtin" },
    modes: SAMPLE_MODES,
  };

  const handle = renderPage0({
    container: host as unknown as HTMLElement,
    snapshot: snap,
    t,
    doc: doc as unknown as Document,
    onSelect: (modeId) => {
      selectedCalls.push(modeId);
      return new Promise((resolve) => {
        resolveSave = resolve;
      });
    },
    onBack: () => {
      backCalls++;
    },
    onOpenSettings: (href) => {
      settingsCalls.push(href);
    },
  });

  const cards = host.findAttr("data-workflow-mode-card");
  assert.deepEqual(
    cards.map((c) => c.getAttribute("data-workflow-mode-card")),
    ["vanilla", "wsflow"],
    "cards follow display_order ascending",
  );
  assert.equal(cards[0]?.getAttribute("data-accent"), "ok");
  assert.equal(cards[1]?.getAttribute("data-accent"), "primary");
  assert.match(cards[0]?.allText() ?? "", /T:js\.workflow\.mode\.vanilla\.title/);
  assert.match(cards[0]?.allText() ?? "", /T:js\.workflow\.mode\.vanilla\.summary/);
  assert.match(cards[0]?.allText() ?? "", /T:js\.workflow\.mode\.vanilla\.badge/);
  assert.match(cards[0]?.allText() ?? "", /T:js\.onboarding\.page0\.card\.vanilla\.h1/);
  assert.equal(host.findAttr("data-workflow-mode-back").length, 0, "no back button before explicit choice");

  // Settings link uses real workflow settings route.
  const scopesBtn = host.findAttr("data-workflow-mode-scopes-link")[0];
  assert.ok(scopesBtn);
  scopesBtn.click();
  assert.deepEqual(settingsCalls, ["/settings?section=workflow"]);

  // Clicking a card enters busy state and disables all cards to prevent double submission.
  cards[0]?.click();
  assert.deepEqual(selectedCalls, ["vanilla"]);
  const busyCards = host.findAttr("data-workflow-mode-card");
  assert.equal(busyCards[0]?.disabled, true);
  assert.equal(busyCards[1]?.disabled, true);
  busyCards[1]?.click();
  assert.deepEqual(selectedCalls, ["vanilla"], "double-click ignored while saving");

  // Failure re-enables cards and renders an alert error keeping Page 0 open.
  resolveSave!({ ok: false, error: "write blocked" });
  await Promise.resolve();
  await Promise.resolve();
  const errNode = host.findAttr("data-workflow-mode-error")[0];
  assert.ok(errNode);
  assert.equal(errNode.getAttribute("role"), "alert");
  assert.equal(errNode.textContent, "write blocked");
  assert.equal(host.findAttr("data-workflow-mode-card")[0]?.disabled, false);

  // Updating with explicit global mode shows selected badge and back button.
  handle.update(
    {
      global_workflow_mode: { configured_mode: "vanilla", source_scope: "global" },
      modes: SAMPLE_MODES,
    },
    { canReturn: true },
  );
  const backBtn = host.findAttr("data-workflow-mode-back")[0];
  assert.ok(backBtn);
  backBtn.click();
  assert.equal(backCalls, 1);
  assert.equal(host.findAttr("data-workflow-mode-card", "vanilla")[0]?.getAttribute("data-selected"), "true");

  // Dispose clears host and ignores late async resolutions.
  host.findAttr("data-workflow-mode-card", "wsflow")[0]?.click();
  handle.dispose();
  assert.equal(host.children.length, 0);
  resolveSave!({ ok: false, error: "late" });
  await Promise.resolve();
  assert.equal(host.children.length, 0);
});

test("renderModeBar renders mode pill, non-git fallback badge, and switch button; hides without metadata", () => {
  const doc = new FakeDoc();
  const host = doc.createElement("div") as unknown as HTMLElement & { hidden?: boolean };
  let switched = 0;

  assert.equal(
    renderModeBar({ container: host, snapshot: null, t, doc: doc as unknown as Document, onSwitch: () => { switched++; } }),
    false,
  );
  assert.equal(host.hidden, true);

  const fallbackSnap: WorkflowModeSnapshot = {
    workspace_workflow_mode: {
      configured_mode: "wsflow",
      effective_mode: "vanilla",
      source_scope: "builtin",
      fallback: true,
      fallback_reason: "non_git_workspace",
    },
    modes: SAMPLE_MODES,
  };
  assert.equal(
    renderModeBar({ container: host, snapshot: fallbackSnap, t, doc: doc as unknown as Document, onSwitch: () => { switched++; } }),
    true,
  );
  assert.equal(host.hidden, false);
  const fakeHost = host as unknown as FakeNode;
  assert.equal(fakeHost.findAttr("data-workflow-mode-pill", "vanilla").length, 1);
  assert.equal(fakeHost.findAttr("data-workflow-mode-fallback", "non_git_workspace").length, 1);
  const swBtn = fakeHost.findAttr("data-workflow-mode-switch", "1")[0];
  assert.ok(swBtn);
  swBtn.click();
  assert.equal(switched, 1);
  assert.equal(chapterLabelKey({ id: "workflow", label: "js.onboarding.step.workflow" }, true), "js.onboarding.step.workflow_non_sw");
  assert.equal(chapterLabelKey({ id: "tier-routing", label: "js.onboarding.step.tier_routing" }, true), "js.onboarding.step.tier_routing_non_sw");
  assert.equal(chapterLabelKey({ id: "workflow", label: "js.onboarding.step.workflow" }, false), "js.onboarding.step.workflow");
  assert.notEqual(modeSignature(fallbackSnap), modeSignature(null));
  assert.equal(projectSnapshotUrl({ target: "ws-1", worktree: "wt-1", session: "s-1" }), "/api/config/snapshot?scope=project&target=ws-1&worktree=wt-1&session=s-1");
  assert.equal(projectSnapshotUrl({ target: "" }), "");
});
