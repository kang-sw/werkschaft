import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { openSettingsTransfer } from "./settings-transfer.ts";
import type { SettingsTransferOptions } from "./settings-transfer.ts";

test("entry exports the agreed asynchronous mount contract without needing a DOM at import time", () => {
  const mount: (options: SettingsTransferOptions) => Promise<void> = openSettingsTransfer;
  assert.equal(typeof mount, "function");
});

test("transfer strings cover every supported locale with matching interpolation placeholders", async () => {
  const locales = ["de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"];
  const tables = await Promise.all(locales.map(async locale => JSON.parse(await readFile(
    new URL("../../internal/wsi18n/tables/" + locale + ".json", import.meta.url), "utf8",
  )) as Record<string, string>));
  const english = tables[1]!;
  const keys = Object.keys(english).filter(key => key.startsWith("js.settings.transfer."));
  assert.ok(keys.length > 50, "dialog, diagnostic, category and parent hook labels are present");
  for (const hook of ["open_export", "open_import", "shortcut", "draft_conflict", "loading", "error"]) {
    assert.ok(keys.includes("js.settings.transfer." + hook));
  }
  for (const [index, table] of tables.entries()) {
    assert.deepEqual(Object.keys(table).filter(key => key.startsWith("js.settings.transfer.")).sort(), [...keys].sort(), locales[index]);
    for (const key of keys) {
      assert.ok(table[key]?.trim(), locales[index] + ": " + key);
      assert.deepEqual(table[key]!.match(/\{\d+\}/g) ?? [], english[key]!.match(/\{\d+\}/g) ?? [], locales[index] + ": " + key);
    }
  }
});
