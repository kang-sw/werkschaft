import assert from "node:assert/strict";
import test from "node:test";
import { hostColor, hostPalette } from "./host-colors.ts";
import { MemoryStore, IndexedDBStore, exportZeroSecretBackup, importZeroSecretBackup } from "./storage.ts";
import { indexedDBFixture } from "./account-idb-fixture.test.ts";
import { RemoteChatBroker } from "./broker.ts";
import { translator } from "./ui-strings.ts";

test("host colors hash deterministically, honor safe overrides and tolerate special host IDs", () => {
  assert.equal(hostColor("office"), hostColor("office"));
  assert.ok(hostPalette.includes(hostColor("office") as typeof hostPalette[number]));
  assert.ok(new Set(Array.from({ length: 30 }, (_, i) => hostColor(String(i)))).size > 4);
  assert.equal(hostColor("office", { office: "#abcdef" }), "#abcdef");
  assert.equal(hostColor("office", { office: "url(evil)" }), hostColor("office"));
  assert.match(hostColor("__proto__"), /^#[a-f0-9]{6}$/);
});

test("custom colors survive host snapshot writes, reopen and zero-secret backup", async () => {
  const factory = indexedDBFixture().factory;
  const store = new IndexedDBStore("colors", factory);
  const host = { host_id: "pc", host_name: "PC", relay_url: "", last_seq: 0, status: "paired" as const, is_local: false, updated_at: "" };
  await store.putHost(host);
  const broker = new RemoteChatBroker({ store }); await broker.ready;
  await broker.setHostColor("pc", "#123456");
  await store.putHost({ ...host, last_seq: 42, host_name: "New cursor snapshot" });
  await broker.reloadFromStore();
  assert.deepEqual(broker.getHostColors(), { pc: "#123456" });
  const copy = broker.getHostColors(); copy.pc = "#ffffff";
  assert.equal(broker.getHostColors().pc, "#123456");
  broker.close(); store.close();
  const reopened = new IndexedDBStore("colors", factory);
  assert.deepEqual(await reopened.getHostColors(), { pc: "#123456" });
  const backup = await exportZeroSecretBackup(reopened);
  const imported = new MemoryStore(); await importZeroSecretBackup(imported, backup);
  assert.deepEqual(await imported.getHostColors(), { pc: "#123456" });
  const restored = new RemoteChatBroker({ store: imported }); await restored.ready;
  await restored.setHostColor("pc");
  assert.deepEqual(restored.getHostColors(), {});
  await assert.rejects(restored.setHostColor("pc", "bad"), /Invalid host color/);
  restored.close(); reopened.close();
});

test("new UX strings cover every supported locale and caller overrides", () => {
  for (const locale of ["ko", "en", "de", "es", "fr", "it", "ja", "pt-br", "ru", "zh-hans", "zh-hant"]) {
    const t = translator({ locale });
    for (const key of ["PC 색상", "사용자 지정 색상", "자동 색상 복원", "작업 중", "Enter: 줄바꿈 · Ctrl/⌘+Enter: 전송", "무제한 HOP", "전달 중지", "전달 재개", "앱이 열려 있는 동안 자동 재시도"]) {
      assert.ok(t(key).trim());
      if (locale !== "ko") assert.doesNotMatch(t(key), /[가-힣]/);
    }
  }
  assert.equal(translator({ locale: "en", strings: { "작업 중": "Busy!" } })("작업 중"), "Busy!");
});
