import assert from "node:assert/strict";
import test from "node:test";
import { TestDocument, TestElement } from "../ws-view/test-dom.ts";
import { richInsertion } from "./rich.ts";
import type { FragmentLookup } from "./state.ts";
import type { TopicProjection } from "./types.ts";

test("equal-content bodies keep their host identity through pair, unpair and re-pair", () => {
  const doc = new TestDocument();
  const create = doc.createElement.bind(doc);
  // The shared deterministic fixture models elements; add the template and
  // removal operations used by the insertion boundary, without browser globals.
  doc.createElement = (tag: string): TestElement => {
    const el = create(tag);
    if (tag === "template") {
      const content = doc.createDocumentFragment();
      Object.defineProperty(el, "content", { value: content });
      Object.defineProperty(el, "innerHTML", { set(html: string) {
        content.innerHTML = html;
        for (const node of content.querySelectorAll("*")) Object.defineProperty(node, "remove", { value() {
          node.parentNode?.removeChild(node);
        } });
      } });
    }
    return el;
  };
  const body = '<wb-frag data-ref="same"></wb-frag>';
  const reply = (id: string) => '<article data-entry="' + id + '" id="' + id + '"><div class="wb-rbody">' + body + '</div></article>';
  const pair = '<section><div class="entry-panel" id="p1"><div class="wb-pair-reply" data-entry="e1" id="e1"><div class="wb-rbody">' + body +
    '</div></div><div class="entry-body"><wb-frag data-ref="panel"></wb-frag></div></div>' + reply("e2") + '</section>';
  const unpair = '<section><div class="entry-panel" id="p1"><div class="entry-body"><wb-frag data-ref="panel"></wb-frag></div></div>' + reply("e2") + reply("e1") + '</section>';
  const fragments = new Map([
    ["paired", { kind: "entry", html: pair }],
    ["unpaired", { kind: "entry", html: unpair }],
    ["same", { kind: "reply", html: "<strong>same</strong>" }],
    ["panel", { kind: "panel", html: "<em>panel</em>" }],
  ]);
  const dict = fragments as unknown as FragmentLookup;
  const wrapper = create("div");
  wrapper.innerHTML = pair.replaceAll(body, "").replace('<wb-frag data-ref="panel"></wb-frag>', "");
  const root = wrapper.firstElementChild!;
  doc.body.appendChild(root);
  const owners = ["e1", "e2", "p1"];
  const original = new Map<string, TestElement>();
  for (const id of owners) {
    const host = root.querySelectorAll("*").find(el => el.id === id)!;
    const slot = host.querySelector(id === "p1" ? ".entry-body" : ".wb-rbody")!;
    const rendered = create("strong");
    rendered.setAttribute("data-rendered", "1");
    slot.appendChild(rendered);
    original.set(id, rendered);
  }
  let live = root, previous = "paired", hydrated = 0;
  for (const target of ["unpaired", "paired", "unpaired", "paired"]) {
    const projection = { nodes: { root: { ref: previous, slots: ["same", "panel"] } } } as unknown as TopicProjection;
    const insertion = richInsertion(projection, new Map([["root", live.dom]]), dict, [live.dom]);
    const template = doc.createElement("template");
    template.innerHTML = fragments.get(target)!.html;
    const next = (template as unknown as { content: TestElement }).content.firstElementChild!;
    doc.body.appendChild(next);
    insertion.prepare([next.dom], live.dom);
    doc.body.removeChild(live);
    live = next; previous = target;
    const anchors = live.querySelectorAll("[id]").map(el => el.id);
    assert.equal(new Set(anchors).size, anchors.length, "anchors remain unique");
    for (const id of owners) {
      const host = live.querySelectorAll("*").find(el => el.id === id)!;
      const slot = host.querySelector(id === "p1" ? ".entry-body" : ".wb-rbody")!;
      assert.equal(slot.firstElementChild, original.get(id), id + " retains its exact body");
      for (const element of slot.children) if (!element.hasAttribute("data-rendered")) hydrated++;
    }
  }
  assert.equal(hydrated, 0, "retained body roots need no second hydration");
});
