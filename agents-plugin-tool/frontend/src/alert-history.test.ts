import assert from "node:assert/strict";
import { test } from "node:test";
import { mountAlertHistory } from "./alert-history.ts";
import { TestDocument, TestElement } from "./ws-view/test-dom.ts";

// Adapt the existing deterministic DOM fixture for this module's focus and
// keyed replacement operations. No browser globals or timers are needed.
class Element extends TestElement {
  append(...children: TestElement[]): void { for (const child of children) this.appendChild(child); }
  focus(): void {}
  remove(): void { this.parentNode?.removeChild(this); }
  replaceChildren(...children: TestElement[]): void {
    this.textContent = "";
    for (const child of children) this.appendChild(child);
  }
  override matches(selector: string): boolean {
    if (selector.startsWith("#")) return this.id === selector.slice(1);
    return super.matches(selector);
  }
}
class Doc extends TestDocument {
  defaultView = { innerWidth: 1200, addEventListener() {}, removeEventListener() {} };
  documentElement = { clientWidth: 1200 };
  activeElement = null;
  constructor() {
    super();
    this.removeChild(this.body);
    this.body = new Element("body", this);
    this.appendChild(this.body);
  }
  override createElement(tag: string): Element { return new Element(tag, this); }
}

test("a membership revision updates a retained row: click reads and hints without navigation", async () => {
  const doc = new Doc();
  const button = doc.createElement("button");
  doc.body.appendChild(button);
  let available = true;
  const writes: unknown[] = [];
  const navigations: string[] = [];
  const handle = mountAlertHistory({
    doc: doc.doc,
    button: button.dom as HTMLButtonElement,
    navigate: id => navigations.push(id),
    fetch: (async (_input: unknown, init?: RequestInit) => {
      if (init?.method === "POST") {
        writes.push(JSON.parse(String(init.body)));
        return { ok: true, status: 200, json: async () => ({ ok: true }) };
      }
      return { ok: true, status: 200, json: async () => ({
        rev: available ? 1 : 2, total_unread: 1, alarm_unread: 0, armed: [],
        entries: [{ alert_id: "retained", kind: "call_user", reply_id: "removed", urgency: "normal", created_at: "2026-12-07T00:00:00Z", session_available: available }],
      }) };
    }) as typeof fetch,
  });
  try {
    await handle.wake(1);
    handle.open();
    available = false;
    await handle.wake(2);
    const list = doc.querySelector(".ah-list");
    const row = doc.querySelector(".ah-it");
    assert.ok(list && row);
    list.emit("click", { target: row });
    assert.deepEqual(writes, [{ id: "retained" }]);
    assert.deepEqual(navigations, []);
    assert.equal(handle.isOpen(), true);
    assert.equal(doc.querySelector(".ah-hint")?.textContent, "js.alerthist.session_unavailable");
    assert.equal(doc.querySelector(".ah-it")?.getAttribute("data-unread"), "0");
  } finally { handle.destroy(); }
});
