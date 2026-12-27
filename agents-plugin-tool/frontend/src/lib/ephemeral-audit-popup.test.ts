import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import {
  buildCodeBody,
  encodedPayloadRanges,
  getTabCopyPayload,
  renderAuditPopup,
  type EncodedRange,
} from "./ephemeral-audit-popup.ts";
import { buildAuditWindowDom } from "./ephemeral-audit-dom.ts";
import type { EphemeralAuditTab, EphemeralBody, EphemeralCallDetail } from "./ephemeral-audit-logic.ts";

const vectors = (
  JSON.parse(
    readFileSync(new URL("../../../internal/wsdashboard/testdata/audit-encoded-payload-vectors.json", import.meta.url), "utf8"),
  ) as { cases: Array<{ name: string; input: string; ranges: EncodedRange[] }> }
).cases;
const run = vectors.find((c) => c.name === "bare run of 1024 chars")?.input ?? "";

// Just the DOM surface used by the audit popup and code body.
class Node_ {
  style = {};
  children: Node_[] = [];
  parentNode: Node_ | null = null;
  attrs = new Map<string, string>();
  listeners = new Map<string, (e: { target: Node_ }) => void>();
  className = "";
  type = "";
  hidden = false;
  private text = "";
  get textContent(): string {
    return this.text + this.children.map((c) => c.textContent).join("");
  }
  set textContent(v: string) {
    this.children = [];
    this.text = v;
  }
  appendChild(c: Node_): Node_ {
    c.parentNode = this;
    this.children.push(c);
    return c;
  }
  append(...kids: Node_[]): void {
    for (const k of kids) this.appendChild(k);
  }
  get nextSibling(): Node_ | null {
    const kids = this.parentNode?.children ?? [];
    return kids[kids.indexOf(this) + 1] ?? null;
  }
  setAttribute(k: string, v: string): void {
    this.attrs.set(k, v);
  }
  getAttribute(k: string): string | null {
    return this.attrs.get(k) ?? null;
  }
  addEventListener(type: string, fn: (e: { target: Node_ }) => void): void {
    this.listeners.set(type, fn);
  }
  closest(): Node_ | null {
    return this.attrs.has("data-au-b64-toggle") ? this : null;
  }
  byClass(name: string): Node_[] {
    const own: Node_[] = this.className.split(" ").includes(name) ? [this] : [];
    return [...own, ...this.children.flatMap((c) => c.byClass(name))];
  }
}

const doc = {
  createElement: () => new Node_(),
  createDocumentFragment: () => new Node_(),
  createTextNode: (text: string) => {
    const n = new Node_();
    n.textContent = text;
    return n;
  },
} as unknown as Document;

const t = (key: string, ...args: Array<string | number>): string => [key, ...args].join(":");

function render(text: string, redactions: number): Node_ {
  const body = { text, redactions, truncated: false } as EphemeralBody;
  return buildCodeBody(doc, t, body, false, true) as unknown as Node_;
}

function renderRouterCall(
  verdict?: EphemeralCallDetail["router_verdict"],
  tab: EphemeralAuditTab = "output",
  rejected = false,
) {
  const raw = '{"route":"explore_new","reason":"raw only"}';
  const detail: EphemeralCallDetail = {
    id: "call1", seq: 1, status: rejected ? "failed" : "succeeded", role: "user-message-router",
    tier: "tiny", session: "s", harness: "h", model: "m", effort: "low", mode: "pure_one_shot",
    created_at: 1, started_at: 2, ended_at: 3, usage: null, error_code: null,
    flags: { redacted: false, truncated: false, rejected },
    system_prompt: null, prompt: null, error: null,
    output: { text: raw, original_bytes: raw.length, redactions: 0, truncated: false },
    router_verdict: verdict,
  };
  const popupDoc = Object.assign({}, doc, { body: new Node_() });
  const dom = buildAuditWindowDom(popupDoc, t);
  renderAuditPopup({
    doc: popupDoc, dom, t, win: {} as Window, popEl: dom.auWin,
    isNarrow: () => true, currentFiltered: () => [detail], isAuditOpen: () => true,
    getSelectedId: () => detail.id, getAuditDetail: () => detail, getAuditError: () => "",
    isAuditEvicted: () => false, getAuditTab: () => tab, getWrapLines: () => true,
    getDragPos: () => null, setMetaDurValueEl() {}, syncDurationTimer() {},
  });
  return { panel: dom.auPanel as unknown as Node_, detail, raw };
}

test("Output shows the accepted classifier verdict as text and keeps raw output and Copy intact", () => {
  const reason = '<img src=x onerror="boom()"> 읽기 전용';
  for (const route of ["lead", "explore_new", "explore_reuse(a)", "sidecar-pre", "sidecar-direct"]) {
    const { panel, detail, raw } = renderRouterCall({ route, confidence: "high", mixed: false, route_reason: reason });
    const summary = panel.byClass("ep-au-router")[0]!;
    assert.equal(summary.byClass("ep-au-router-route")[0]!.textContent, t("js.ep.au.router.route", route));
    assert.equal(summary.byClass("ep-au-router-confidence")[0]!.textContent, t("js.ep.au.router.confidence", "high"));
    assert.equal(summary.byClass("ep-au-router-mixed")[0]!.textContent, t("js.ep.au.router.mixed.no"));
    assert.equal(summary.byClass("ep-au-router-override").length, 0);
    const caption = summary.byClass("ep-au-router-reason")[0]!;
    assert.equal(caption.textContent, t("js.ep.au.router.reason", reason));
    assert.equal(caption.children.length, 0);
    assert.equal(panel.byClass("au-ltxt")[0]!.textContent, raw);
    assert.equal(getTabCopyPayload(detail, "output"), raw);
  }
});

test("Output localizes each explicit Lead override, including both causes, and distinguishes a missing reason", () => {
  const mixed = t("js.ep.au.router.override.mixed");
  const confidence = t("js.ep.au.router.override.non_high_confidence");
  for (const [codes, labels] of [
    [["mixed"], [mixed]],
    [["non_high_confidence"], [confidence]],
    [["mixed", "non_high_confidence"], [mixed, confidence]],
  ] as const) {
    const { panel } = renderRouterCall({
      route: "lead", confidence: labels.includes(confidence) ? "medium" : "high",
      mixed: labels.includes(mixed), override_reason: [...codes],
    });
    const summary = panel.byClass("ep-au-router")[0]!;
    assert.equal(summary.byClass("ep-au-router-override")[0]!.textContent, t("js.ep.au.router.override", labels.join(" · ")));
    assert.equal(summary.byClass("ep-au-router-reason")[0]!.textContent, t("js.ep.au.router.no_reason"));
    assert.equal(summary.byClass("ep-au-router-mixed")[0]!.textContent,
      labels.includes(mixed) ? t("js.ep.au.router.mixed.yes") : t("js.ep.au.router.mixed.no"));
  }
});

test("the popup never infers a verdict from raw output or shows it on other tabs", () => {
  for (const rejected of [false, true]) {
    const { panel, raw } = renderRouterCall(undefined, "output", rejected);
    assert.equal(panel.byClass("ep-au-router").length, 0);
    assert.equal(panel.textContent.includes(t("js.ep.au.router.no_reason")), false);
    assert.equal(panel.byClass("au-ltxt")[0]!.textContent, raw);
  }
  for (const tab of ["prompt", "system", "meta"] as const) {
    const { panel } = renderRouterCall({ route: "lead", confidence: "high", mixed: false }, tab);
    assert.equal(panel.byClass("ep-au-router").length, 0);
  }
});

test("encoded ranges match the shared vectors", () => {
  assert.ok(vectors.length >= 25);
  for (const c of vectors) assert.deepEqual(encodedPayloadRanges(c.input), c.ranges, c.name);
});

test("code body keeps redaction chips and collapses runs beside them", () => {
  const code = render(`a *** ${run} [REDACTED:key]\nplain`, 2);
  assert.deepEqual(code.byClass("au-b64-chip").map((n) => n.textContent), ["base64 · 1.0 KB · show"]);
  assert.deepEqual(
    code.byClass("au-red").filter((n) => !n.className.includes("au-b64-chip")).map((n) => n.textContent),
    ["***", "[REDACTED:key]"],
  );
  const raw = code.byClass("au-b64-raw")[0];
  assert.equal(raw?.hidden, true);
  assert.equal(raw?.textContent, run);
  assert.equal(code.byClass("au-ltxt")[1]?.textContent, "plain");
});

test("one delegated listener toggles the chip and Copy stays unmutated", () => {
  const text = `data:image/png;base64,${run}`;
  const code = render(text, 0);
  const btn = code.byClass("au-b64-chip")[0]!;
  const raw = code.byClass("au-b64-raw")[0]!;
  const click = code.listeners.get("click")!;
  click({ target: btn });
  assert.equal(raw.hidden, false);
  assert.equal(btn.getAttribute("aria-expanded"), "true");
  assert.equal(btn.textContent, "base64 · 1.0 KB · hide");
  assert.equal(btn.parentNode?.getAttribute("data-au-b64"), "expanded");
  click({ target: btn });
  assert.equal(raw.hidden, true);
  assert.equal(btn.textContent, "base64 · 1.0 KB · show");
  click({ target: raw });
  assert.equal(raw.hidden, true);

  const detail = { prompt: { text, redactions: 0, truncated: false } } as unknown as EphemeralCallDetail;
  assert.equal(getTabCopyPayload(detail, "prompt"), text);
});

test("large and malformed data-URL headers stay lossless with exact ranges", () => {
  const payload = "QUJDREVG".repeat(262144); // 2 MiB, single case: no bare run
  const mixed = "aB3d".repeat(524288);
  const short = "QUJD".repeat(64);
  const long = `data:image/png;${"k=v;".repeat(80)}base64,`;
  const cases: Array<[string, string, Array<[number, number, EncodedRange["kind"]]>]> = [
    ["valid header", `data:image/png;base64,${payload}`, [[22, payload.length, "data"]]],
    ["missing comma", `data:image/png;base64 ${short}`, []],
    ["missing ;base64", `data:image/png,${short}`, []],
    ["bad MIME", `data:imagepng;base64,${short}`, []],
    ["header over 256 chars", long + short, []],
    ["dense data: prefixes", "data:".repeat(400000), []],
    ["bare run after malformed header", `data:image/png;base64 ${mixed}`, [[22, mixed.length, "bare"]]],
  ];
  for (const [name, input, want] of cases) {
    const ranges = encodedPayloadRanges(input);
    assert.deepEqual(ranges, want.map(([start, len, kind]) => ({ start, end: start + len, kind })), name);
    let at = 0;
    let joined = "";
    for (const r of ranges) {
      joined += input.slice(at, r.start) + input.slice(r.start, r.end);
      at = r.end;
    }
    assert.ok(joined + input.slice(at) === input, name);
  }
});
