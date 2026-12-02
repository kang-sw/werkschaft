import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import test from "node:test";
import { translator } from "./ui-strings.ts";

test("every UI translation key has a nonempty English fallback, including conditional keys", () => {
  const keys = new Set<string>();
  const directory = new URL("./", import.meta.url);
  for (const file of readdirSync(directory).filter((name) => name.endsWith(".ts") && !name.endsWith(".test.ts"))) {
    const source = readFileSync(new URL(file, directory), "utf8");
    // Scan all Korean string literals, including both branches of conditional keys.
    // This also catches a newly added label that bypasses the translator.
    for (const match of source.matchAll(/(["'])([^"'\n]*[\uac00-\ud7af][^"'\n]*)\1/gu)) keys.add(match[2]!);
  }
  assert.ok(keys.size > 80, "scan must cover all UI modules");
  for (const locale of ["en", "en-US", "en-GB"]) {
    const t = translator({ locale });
    for (const key of keys) {
      assert.ok(t(key).trim(), `${locale}: empty translation for ${key}`);
      assert.doesNotMatch(t(key), /[\uac00-\ud7af]/u, `${locale}: missing English translation for ${key}`);
    }
  }
});

test("caller overrides take precedence and untranslated locales retain source keys", () => {
  assert.equal(translator({ locale: "en", strings: { "채팅": "Rooms" } })("채팅"), "Rooms");
  assert.equal(translator({ locale: "en", strings: { "채팅": "" } })("채팅"), "");
  assert.equal(translator({ locale: "ko" })("채팅"), "채팅");
  assert.equal(translator({})("채팅"), "채팅");
  assert.equal(translator({ locale: "en" })("Unknown extension label"), "Unknown extension label");
  assert.equal(translator({ locale: "en" })("길게 눌러 연결 해제 (1.5s)"), "Hold to unpair (1.5s)");
});
