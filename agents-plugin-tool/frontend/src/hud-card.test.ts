import test from "node:test";
import assert from "node:assert/strict";
import { cardModel, chipsModel, compactionText, contextModel, fill, tierText } from "./hud-card.ts";
import type { CardDeps, CardNode } from "./hud-card.ts";
import { TestDocument, TestElement } from "./ws-view/test-dom.ts";

const t = (key: string, ...args: (string | number)[]) => (args.length ? key + "(" + args.join(",") + ")" : key);
const deps: CardDeps = {
  t,
  lead: "Main",
  state: (st, shell) => (shell ? "shell:" : "") + st,
};
const node = (over: Partial<CardNode> = {}): CardNode => ({ label: "Agent", state: "thinking", ...over });

test("chips: omitted without playbook, role or authority", () => {
  assert.equal(chipsModel(node(), t), null);
});

test("chips: a playbook worker carries all three; authority reads its localized short label", () => {
  const c = chipsModel(node({ playbook: "ticket-worker", role: "worker", authority: "workdir-write" }), t);
  assert.deepEqual(c, { playbook: "ticket-worker", role: "worker", authority: "workdir-write", authLabel: "js.hud.auth.write", authIcon: "pencil" });
});

test("chips: a hosted worker without a playbook keeps role and authority", () => {
  const c = chipsModel(node({ role: "worker", authority: "read-only" }), t);
  assert.equal(c?.playbook, "");
  assert.equal(c?.authLabel, "js.hud.auth.readonly");
  assert.equal(c?.authIcon, "eye");
});

test("chips: full authority is the shield; an unknown level shows the raw value", () => {
  assert.equal(chipsModel(node({ authority: "full" }), t)?.authIcon, "shield");
  const odd = chipsModel(node({ authority: "custom-level" }), t);
  assert.equal(odd?.authLabel, "custom-level");
  assert.equal(odd?.authIcon, "shield");
});

test("tier: source first, then rank, then ?", () => {
  assert.equal(tierText(node({ tierSource: "agy.small", tierRank: "small" })), "agy.small");
  assert.equal(tierText(node({ tierRank: "large" })), "large");
  assert.equal(tierText(node({ tierRank: "unknown" })), "?");
  assert.equal(tierText(node()), "?");
});

test("context: none without tokens, bare tokens without a window, percent and soft tick otherwise", () => {
  assert.equal(contextModel(node()), null);
  assert.deepEqual(contextModel(node({ contextTokens: 5000, contextText: "5.0k" })), { unknown: true, level: "", pct: 0, raw: 0, soft: 0, text: "5.0k" });
  const c = contextModel(node({ contextTokens: 168000, contextWindow: 200000, contextSoft: 160000, contextLevel: "crit", contextText: "168k / 200k" }));
  assert.equal(c?.pct, 84);
  assert.equal(c?.soft, 80);
  assert.equal(c?.level, "crit");
  assert.equal(contextModel(node({ contextTokens: 10, contextWindow: 100, contextSoft: 100 }))?.soft, 0);
});

test("compaction: count with the latest origin", () => {
  assert.equal(compactionText(node(), t), "");
  assert.equal(compactionText(node({ compactions: 2, compactOrigin: "auto" }), t), "js.hud.compactions(2) · js.hud.compactorigin.auto");
  assert.equal(compactionText(node({ compactions: 1 }), t), "js.hud.compactions(1)");
});

test("lineage: lead then ancestors, never the row itself", () => {
  const m = cardModel(node({ label: "Self", chain: ["Wave 2d"] }), deps);
  assert.deepEqual(m.parents, ["Main", "Wave 2d"]);
  assert.deepEqual(cardModel(node(), { ...deps, lead: "" }).parents, []);
});

test("footer: open hint for linked rows without the session slug; details otherwise", () => {
  assert.equal(cardModel(node({ linked: true, replyId: "abc" }), deps).open, "js.hud.card.open");
  assert.equal(cardModel(node({ linked: true }), deps).open, "js.hud.hint.details");
  assert.equal(cardModel(node(), deps).open, "js.hud.hint.details");
});

test("footer: worktree chip joins dir and branch; omitted without either", () => {
  assert.deepEqual(cardModel(node({ dir: "alabaster-fall", branch: "impl/x" }), deps).worktree, { name: "alabaster-fall", branch: "impl/x" });
  assert.deepEqual(cardModel(node({ branch: "impl/x" }), deps).worktree, { name: "impl/x", branch: "" });
  assert.equal(cardModel(node(), deps).worktree, null);
});

test("model: state text, stats and overflow", () => {
  const m = cardModel(node({ state: "holding", holdingShell: true, done: 3, failed: 1, outputTps: 41.6, overflow: 2 }), deps);
  assert.equal(m.stateText, "shell:holding");
  assert.equal(m.tps, 42);
  assert.equal(m.overflow, "js.hud.deeper(2)");
  assert.equal(m.done, 3);
  assert.equal(m.failed, 1);
});

test("usage line: native rows omit it, non-native rows keep a dash slot until usage arrives", () => {
  assert.equal(cardModel(node({ native: true, usage: { input: 1, output: 1, cacheRead: 0, cacheWrite: 0, cacheHitPct: 0, usd: 0.1, priced: true } }), deps).usage, null);
  const absent = cardModel(node(), deps).usage;
  assert.deepEqual([absent?.tokens, absent?.usd], ["\u2191 \u2014 / \u2193 \u2014", "\u2014"]);
  const have = cardModel(node({ usage: { input: 12300, output: 4100, cacheRead: 35000, cacheWrite: 5000, cacheHitPct: 71.2, usd: 0.42, priced: false } }), deps).usage;
  assert.deepEqual([have?.tokens, have?.cache, have?.usd], ["\u2191 12.3K / \u2193 4.1K", "js.agentusage.cache(71)", "~$0.42+"]);
});

test("compacting card overrides idle and holding state labels", () => {
  for (const state of ["idle", "holding", "thinking"]) {
    const m = cardModel(node({ state, compacting: true, holdingShell: true }), deps);
    assert.equal(m.state, "compacting");
    assert.equal(m.stateText, "js.hud.compacting");
  }
});

class CardElement extends TestElement {
  append(...nodes: Array<TestElement | string>): void {
    for (const n of nodes) {
      if (typeof n === "string") {
        const text = new CardElement("#text", this.ownerDocument);
        text.textContent = n;
        this.appendChild(text);
      } else {
        this.appendChild(n);
      }
    }
  }
  insertAdjacentHTML(_position: string, html: string): void {
    const tmp = new CardElement("div", this.ownerDocument);
    tmp.innerHTML = html;
    for (const child of [...tmp.children]) this.appendChild(child);
  }
}

class CardDoc extends TestDocument {
  override createElement(tag: string): CardElement {
    return new CardElement(tag, this);
  }
  createElementNS(_ns: string, tag: string): CardElement {
    return new CardElement(tag, this);
  }
  createTextNode(text: string): CardElement {
    const el = new CardElement("#text", this);
    el.textContent = text;
    return el;
  }
}

test("wakeup timestamp: cardModel keeps positive hosted timestamps across states and omits native/absent", () => {
  for (const state of ["thinking", "tool", "holding", "idle", "permission", "failed"]) {
    assert.equal(cardModel(node({ state, lastTurnStartedAtMs: 1700000123000 }), deps).lastTurnStartedAtMs, 1700000123000);
  }
  assert.equal(cardModel(node({ native: true, lastTurnStartedAtMs: 1700000123000 }), deps).lastTurnStartedAtMs, 0);
  assert.equal(cardModel(node({ lastTurnStartedAtMs: 0 }), deps).lastTurnStartedAtMs, 0);
  assert.equal(cardModel(node({ lastTurnStartedAtMs: -5 }), deps).lastTurnStartedAtMs, 0);
  assert.equal(cardModel(node(), deps).lastTurnStartedAtMs, 0);
});

test("wakeup timestamp: fill renders right-aligned caption in v-ident for chips and timestamp-only hosted rows, preserves duration, omits for native or missing", () => {
  const fmtCalls: Array<{ ms: string | null; f: string | null; now: number }> = [];
  const fullDeps: CardDeps = {
    ...deps,
    t: (key, ...args) => (key === "js.hud.card.wakeup" ? `${args[0]} 착수` : t(key, ...args)),
    now: () => 1700000423000,
    dur: ms => `${Math.round(ms / 1000)}s`,
    fmtTime: (el, now) => {
      fmtCalls.push({ ms: el.getAttribute("data-ms"), f: el.getAttribute("data-f"), now });
      el.textContent = "5분 전";
      (el as HTMLElement).title = "15:40";
    },
  };

  // Hosted failed row with chips + wakeup timestamp keeps chips, wakeup caption, tooltip, and cumulative duration.
  const doc = new CardDoc();
  const tt = doc.createElement("div");
  fill(doc.doc, tt.dom, node({
    state: "failed",
    playbook: "ticket-worker",
    role: "worker",
    authority: "workdir-write",
    elapsedMs: 120_000,
    lastTurnStartedAtMs: 1700000123000,
  }), fullDeps);
  const ident = tt.querySelector(".v-ident");
  assert.ok(ident);
  assert.equal(ident.querySelectorAll(".v-chip").length, 3);
  const wake = ident.querySelector(".v-wakeup");
  assert.ok(wake);
  assert.equal(wake.textContent, "5분 전 착수");
  assert.equal((wake as unknown as { title?: string }).title, "15:40");
  const tm = wake.querySelector("time");
  assert.ok(tm);
  assert.equal(tm.getAttribute("data-f"), "relago");
  assert.equal(tm.getAttribute("data-ms"), "1700000123000");
  assert.deepEqual(fmtCalls, [{ ms: "1700000123000", f: "relago", now: 1700000423000 }]);
  assert.equal(tt.querySelector(".v-stats")?.textContent, "120s");

  // Timestamp-only hosted row (no chips) still renders .v-ident with .v-wakeup.
  const ttBare = doc.createElement("div");
  fill(doc.doc, ttBare.dom, node({ state: "idle", lastTurnStartedAtMs: 1700000123000 }), fullDeps);
  const bareIdent = ttBare.querySelector(".v-ident");
  assert.ok(bareIdent);
  assert.equal(bareIdent.querySelectorAll(".v-chip").length, 0);
  assert.equal(bareIdent.querySelector(".v-wakeup")?.textContent, "5분 전 착수");

  // Missing timestamp without chips omits .v-ident completely.
  const ttEmpty = doc.createElement("div");
  fill(doc.doc, ttEmpty.dom, node({ state: "failed" }), fullDeps);
  assert.equal(ttEmpty.querySelector(".v-ident"), null);

  // Native row omits .v-wakeup and .v-ident even if lastTurnStartedAtMs is provided.
  const ttNative = doc.createElement("div");
  fill(doc.doc, ttNative.dom, node({ native: true, state: "thinking", lastTurnStartedAtMs: 1700000123000 }), fullDeps);
  assert.equal(ttNative.querySelector(".v-ident"), null);
  assert.equal(ttNative.querySelector(".v-wakeup"), null);
});
