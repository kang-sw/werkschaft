import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { test } from "node:test";
import { waitUntil } from "../../../internal/wstestutil/js/testwait.mjs";
import type { SessionUsagePayload } from "./session-usage-modal-model.ts";
import { mount } from "./session-usage-modal.ts";
import { TestDocument, TestElement } from "../ws-view/test-dom.ts";

class ModalElement extends TestElement {
  override get classList() {
    const base = super.classList;
    return {
      ...base,
      add: (name: string) => { this.className += " " + name; },
      toggle: (name: string, force: boolean) => {
        base.remove(name);
        if (force) this.className += " " + name;
        return force;
      },
    };
  }
  focus() {}
}

test("session tree ranges paint the shared cost breakdown and distinguish missing and free", async t => {
  const require = createRequire(import.meta.url);
  const { makeEnv } = require("../../../internal/wsdashboard/testdata/usage-token-env.cjs");
  const { costFixture } = require("../../../internal/wsdashboard/testdata/usage-token-fixture.cjs");
  const { session }: { session: SessionUsagePayload } = costFixture(Date.UTC(2026, 11, 1));
  // Mount the actual View D kit and translations from the classic usage scripts.
  const { window } = makeEnv();
  for (const key of ["WsUsage", "wsT"]) {
    const old = Object.getOwnPropertyDescriptor(globalThis, key);
    Object.defineProperty(globalThis, key, { value: window[key], configurable: true });
    t.after(() => {
      if (old) Object.defineProperty(globalThis, key, old);
      else Reflect.deleteProperty(globalThis, key);
    });
  }
  const doc = new TestDocument();
  doc.createElement = tag => new ModalElement(tag, doc);
  const requests: string[] = [];
  Object.assign(doc, {
    documentElement: { lang: "en" },
    defaultView: {
      Node: TestElement, HTMLElement: TestElement,
      fetch: async (url: string) => {
        requests.push(url);
        return Response.json(session);
      },
    },
  });
  const modal = mount(doc.doc);
  t.after(() => modal.close());
  const loaded = () => waitUntil("session usage rendered", () =>
    doc.querySelector(".ssu-back")?.getAttribute("data-state") === "data");
  modal.open("livesession");
  await loaded();
  const content = doc.querySelector(".ssu-content")!;
  assert.equal(content.hidden, false);
  const kpi = content.querySelector(".ssu-kpi-usd")!;
  assert.equal(kpi.querySelector("span")!.textContent, "Combined cost ($)");
  const range = (key: string) => doc.querySelector(`[data-range="${key}"]`)!.emit("click");
  const summary = () => kpi.querySelector(".d-price-value")!.textContent;
  const rows = () => content.querySelector(".d-price-breakdown")!.querySelectorAll(".d-price-row");
  const values = (selector: string) => rows().map(row => row.querySelector(selector)!.textContent);
  const titleOf = (el: TestElement) => (el as unknown as { title?: string }).title ?? "";
  const titles = () => rows().map(row => titleOf(row.querySelector(".d-price-amount")!));
  assert.deepEqual(rows().map(row => row.getAttribute("data-source")),
    ["provider_actual", "pi_estimate", "pricing_catalog_estimate", "unmatched"]);
  assert.deepEqual(values(".d-price-label"), ["Provider actual", "Pi estimate", "Pricing-catalog estimate", "Unmatched · Tokens"]);
  assert.equal(summary(), "$0.525 · Partial");
  assert.ok(titleOf(kpi.querySelector(".d-price-value")!).includes("$0.525011261234 · Partial"));
  assert.equal(kpi.querySelector("small")!.textContent, "cover 60.0%");
  assert.deepEqual(values(".d-price-amount"), ["<$0.001", "$0.025", "$0.50", "4,000"]);
  assert.deepEqual(titles(), ["$0.000011261234", "$0.025", "$0.50", ""]);
  assert.deepEqual(values(".d-price-rate"), ["10.0%", "20.0%", "30.0%", "40.0%"]);
  range("5h");
  assert.equal(summary(), "$0.00");
  assert.equal(kpi.querySelector("small")!.textContent, "cover —");
  assert.deepEqual(values(".d-price-amount"), ["$0.00", "—", "—", "0"]);
  assert.deepEqual(titles(), ["$0.00", "", "", ""]);
  assert.deepEqual(values(".d-price-rate"), ["—", "—", "—", "—"]);
  range("24h");
  assert.equal(summary(), "$0.025");
  assert.ok(titleOf(kpi.querySelector(".d-price-value")!).includes("$0.025011261234"));
  assert.deepEqual(titles(), ["$0.000011261234", "$0.025", "", ""]);
  assert.deepEqual(values(".d-price-rate"), ["33.3%", "66.6%", "0.0%", "0.0%"]);
  range("all");
  assert.equal(summary(), "$0.525 · Partial");
  assert.deepEqual(titles(), ["$0.000011261234", "$0.025", "$0.50", ""]);
  assert.deepEqual(requests, ["/s/livesession/usage"]);

  // Refresh with a pre-split response and then a wholly unpriced one.
  delete session.treeMatrix.harnesses["pi-rpc"];
  const legacy = session.treeMatrix.harnesses["claude"]!.totalsAll;
  delete legacy.costSources;
  doc.querySelector(".ssu-refresh")!.emit("click");
  await loaded();
  assert.deepEqual(values(".d-price-amount"), ["—", "—", "$0.50", "4,000"]);
  assert.deepEqual(titles(), ["", "", "$0.50", ""]);
  Object.assign(legacy, { pricedTokens: 0, pricedUSD: 0, unpricedTokens: 7000 });
  doc.querySelector(".ssu-refresh")!.emit("click");
  await loaded();
  assert.equal(summary(), "—");
  assert.deepEqual(values(".d-price-amount"), ["—", "—", "—", "7,000"]);
  assert.deepEqual(titles(), ["", "", "", ""]);
  assert.deepEqual(values(".d-price-rate"), ["0.0%", "0.0%", "0.0%", "100.0%"]);
});

test("session reset closes usage and rejects late A response after B opens", async () => {
  const doc = new TestDocument();
  doc.createElement = (tag: string) => new ModalElement(tag, doc);
  const requests: Array<(r: Response) => void> = [];
  Object.assign(doc, {
    defaultView: {
      Node: TestElement, HTMLElement: TestElement,
      fetch: () => new Promise<Response>(resolve => requests.push(resolve)),
    },
  });
  const modal = mount(doc.doc);
  modal.open("A");
  assert.equal(modal.isOpen(), true);
  doc.emit("ws-session-reset");
  assert.equal(modal.isOpen(), false);
  const back = doc.querySelector(".ssu-back")!;
  assert.equal(back.hasAttribute("inert"), true);
  modal.open("B");
  requests[1]!(new Response("", { status: 404 }));
  await new Promise<void>(resolve => setImmediate(resolve));
  assert.equal(back.getAttribute("data-state"), "unavailable");
  requests[0]!(new Response("", { status: 500 }));
  await new Promise<void>(resolve => setImmediate(resolve));
  assert.equal(back.getAttribute("data-state"), "unavailable");
  assert.equal(modal.isOpen(), true);
  modal.close();
});
