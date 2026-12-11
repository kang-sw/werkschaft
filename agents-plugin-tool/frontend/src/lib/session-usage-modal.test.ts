import assert from "node:assert/strict";
import { test } from "node:test";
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
