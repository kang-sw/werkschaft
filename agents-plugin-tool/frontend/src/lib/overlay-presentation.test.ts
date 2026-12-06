import { test } from "node:test";
import assert from "node:assert/strict";
import { documentAtBase } from "./overlay-presentation.ts";
test("routed sandbox keeps source-relative assets without changing same-directory documents", () => {
  const doc = '<!doctype html><html><head><base target="_blank"><script src="wb-frame.js"></script></head></html>';
  assert.equal(documentAtBase(doc, "https://ws.test/s/reply", "https://ws.test/s/other"), doc);
  const routed = documentAtBase(doc, "https://ws.test/s/reply?x=a&y=b", "https://ws.test/companion/studio");
  assert(routed.startsWith('<!doctype html><html><head><base href="https://ws.test/s/reply?x=a&amp;y=b">'));
  assert(routed.includes('<base target="_blank"><script src="wb-frame.js">'));
  assert(documentAtBase("<p>body</p>", "https://ws.test/s/reply", "https://ws.test/").startsWith('<head><base href="https://ws.test/s/reply"></head>'));
});
