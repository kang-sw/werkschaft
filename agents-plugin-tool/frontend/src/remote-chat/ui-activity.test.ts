import assert from "node:assert/strict";
import { test } from "node:test";
import { mountDesktopDrawer } from "../remote-chat.ts";
import { RemoteChatBroker } from "./broker.ts";
import { entry, MockAdapter } from "./broker-fixture.test.ts";
import { MemoryStore } from "./storage.ts";
import type { HostRecord } from "./types.ts";
import { translator } from "./ui-strings.ts";
import { all, documentFixture, drain, find, labeled } from "./ui-fixture.test.ts";
import type { FixtureNode } from "./ui-fixture.test.ts";

const locales = ["ko", "en", "de", "es", "fr", "it", "ja", "pt-br", "ru", "zh-hans", "zh-hant"] as const;

function badgeFor(root: FixtureNode, kind: "subagents" | "bgtasks"): FixtureNode | undefined {
  return root.querySelectorAll(".rc-activity-badge").find((node) => node.dataset.kind === kind);
}

async function mountWithBroker(locale = "ko") {
  const dom = documentFixture(true, false);
  const store = new MemoryStore();
  const host: HostRecord = {
    host_id: "h1", host_name: "Desk", relay_url: "", is_local: true,
    status: "local", last_seq: 0, updated_at: "",
  };
  await store.putHost(host);
  const broker = new RemoteChatBroker({ store });
  await broker.ready;
  const adapter = new MockAdapter("h1", true);
  await broker.addAdapter(adapter);
  await adapter.emit({
    v: 1, type: "directory_snapshot", ts: "2026-01-01T00:00:00Z",
    entries: [
      entry("a", { session_label: "Alpha", subagent_count: 2, background_task_count: 1 }),
      entry("b", { session_label: "Beta", subagent_count: 3, background_task_count: 4 }),
      entry("c", { session_label: "Gamma", status: "stopped", turn_state: "stopped", subagent_count: 9, background_task_count: 9 }),
      entry("d", { session_label: "IdleZero", subagent_count: 0, background_task_count: 0 }),
    ],
  });
  await store.putConversation({
    conv_id: "dm-a", conv_kind: "dm", room_title: "",
    members: [{ host_id: "h1", session_reply_id: "a" }],
    hop_count: 0, hop_budget: 4, hop_paused: false, muted: false, auto_flush: false,
    pending_flush_event_ids: [], created_at: "", updated_at: "",
  });
  await store.putConversation({
    conv_id: "group-mix", conv_kind: "group", room_title: "Group Mix",
    members: [
      { host_id: "h1", session_reply_id: "a" },
      { host_id: "h1", session_reply_id: "b" },
      { host_id: "h1", session_reply_id: "c" },
    ],
    hop_count: 0, hop_budget: 4, hop_paused: false, muted: false, auto_flush: false,
    pending_flush_event_ids: [], created_at: "", updated_at: "",
  });
  await store.putConversation({
    conv_id: "dm-zero", conv_kind: "dm", room_title: "",
    members: [{ host_id: "h1", session_reply_id: "d" }],
    hop_count: 0, hop_budget: 4, hop_paused: false, muted: false, auto_flush: false,
    pending_flush_event_ids: [], created_at: "", updated_at: "",
  });
  await broker.reloadFromStore();
  const root = dom.raw.createElement("main");
  dom.raw.body.append(root);
  const view = mountDesktopDrawer(root as unknown as HTMLElement, { broker, locale });
  await drain(broker);
  return { ...dom, root, view, broker, adapter };
}

test("rail items, active header, and address book render compact activity badges and sum group counts", async (t) => {
  const m = await mountWithBroker("en");
  t.after(() => { m.view.destroy(); m.broker.close(); });

  const convItems = m.root.querySelectorAll(".rc-conv-item");
  const dmItem = convItems.find((n) => n.textContent.includes("Alpha"))!;
  const groupItem = convItems.find((n) => n.textContent.includes("Group Mix"))!;
  const zeroItem = convItems.find((n) => n.textContent.includes("IdleZero"))!;

  // Rail DM item shows 2 subagents and 1 background task, while preserving .rc-badge host color.
  const dmSub = badgeFor(dmItem, "subagents")!;
  const dmBg = badgeFor(dmItem, "bgtasks")!;
  assert.equal(dmSub.hidden, false);
  assert.equal(dmSub.textContent, "2");
  assert.equal(dmSub.title, "2 subagents");
  assert.equal(dmSub.getAttribute("aria-label"), "2 subagents");
  assert.equal(dmBg.hidden, false);
  assert.equal(dmBg.textContent, "1");
  assert.equal(dmBg.title, "1 background task");
  assert.ok(dmItem.querySelector(".rc-badge"));

  // Rail Group sums active members (Alpha 2+1 + Beta 3+4 = 5+5) and ignores stopped Gamma (9+9).
  assert.equal(badgeFor(groupItem, "subagents")!.textContent, "5");
  assert.equal(badgeFor(groupItem, "bgtasks")!.textContent, "5");

  // Zero-activity conversation hides activity container and both pills.
  assert.equal(find(zeroItem, ".rc-activity-badges").hidden, true);
  assert.equal(badgeFor(zeroItem, "subagents")!.hidden, true);
  assert.equal(badgeFor(zeroItem, "bgtasks")!.hidden, true);

  // Active header (currently group-mix or first selected) and switching to DM / zero room.
  groupItem.click();
  await drain(m.broker);
  const header = find(m.root, ".rc-chat-header");
  assert.equal(all(header).some((n) => n.className === "rc-row"), false);
  assert.equal(badgeFor(header, "subagents")!.textContent, "5");
  assert.equal(badgeFor(header, "bgtasks")!.textContent, "5");

  dmItem.click();
  await drain(m.broker);
  assert.equal(badgeFor(header, "subagents")!.textContent, "2");
  assert.equal(badgeFor(header, "bgtasks")!.textContent, "1");

  zeroItem.click();
  await drain(m.broker);
  assert.equal(find(header, ".rc-activity-badges").hidden, true);

  // Address book tab shows compact badges on Alpha/Beta and hides them on stopped Gamma / zero IdleZero.
  labeled(m.root, "Address book").click();
  await drain(m.broker);
  const abRows = m.root.querySelectorAll(".rc-ab-session-row");
  const abAlpha = abRows.find((r) => r.textContent.includes("Alpha"))!;
  const abGamma = abRows.find((r) => r.textContent.includes("Gamma"))!;
  const abZero = abRows.find((r) => r.textContent.includes("IdleZero"))!;
  assert.equal(badgeFor(abAlpha, "subagents")!.textContent, "2");
  assert.equal(badgeFor(abAlpha, "bgtasks")!.textContent, "1");
  assert.equal(find(abGamma, ".rc-activity-badges").hidden, true);
  assert.equal(find(abZero, ".rc-activity-badges").hidden, true);
});

test("live turn_status and directory_delta update header and rail badges dynamically", async (t) => {
  const m = await mountWithBroker("en");
  t.after(() => { m.view.destroy(); m.broker.close(); });

  const dmItem = m.root.querySelectorAll(".rc-conv-item").find((n) => n.textContent.includes("Alpha"))!;
  dmItem.click();
  await drain(m.broker);
  const header = find(m.root, ".rc-chat-header");

  // turn_status omitting background_task_count keeps 1 while updating subagent_count to 6.
  await m.adapter.emit({
    v: 1, type: "turn_status", event_id: "live-1", conv_id: "", session_reply_id: "a",
    status: "turn_busy", subagent_count: 6, ts: "2026-01-01T00:00:10Z",
  });
  await drain(m.broker);
  assert.equal(badgeFor(header, "subagents")!.textContent, "6");
  assert.equal(badgeFor(header, "bgtasks")!.textContent, "1");
  assert.equal(badgeFor(dmItem, "subagents")!.textContent, "6");

  // Clearing subagent_count via turn_status hides subagents while keeping background_task_count.
  await m.adapter.emit({
    v: 1, type: "turn_status", event_id: "live-2", conv_id: "", session_reply_id: "a",
    status: "turn_idle", subagent_count: 0, ts: "2026-01-01T00:00:11Z",
  });
  await drain(m.broker);
  assert.equal(badgeFor(header, "subagents")!.hidden, true);
  assert.equal(badgeFor(header, "bgtasks")!.hidden, false);
  assert.equal(badgeFor(header, "bgtasks")!.textContent, "1");

  // Clearing remaining counts via directory_delta hides the badge container cleanly.
  await m.adapter.emit({
    v: 1, type: "directory_delta", ts: "2026-01-01T00:00:12Z",
    upsert: [entry("a", { session_label: "Alpha" })], remove: [],
  });
  await drain(m.broker);
  assert.equal(find(header, ".rc-activity-badges").hidden, true);
  assert.equal(find(dmItem, ".rc-activity-badges").hidden, true);
});

test("all 11 locales render localized singular and plural activity labels cleanly", async () => {
  const expected: Record<(typeof locales)[number], [string, string, string, string]> = {
    ko: ["서브에이전트 1개", "서브에이전트 3개", "백그라운드 작업 1개", "백그라운드 작업 3개"],
    en: ["1 subagent", "3 subagents", "1 background task", "3 background tasks"],
    de: ["1 Subagent", "3 Subagenten", "1 Hintergrundaufgabe", "3 Hintergrundaufgaben"],
    es: ["1 subagente", "3 subagentes", "1 tarea en segundo plano", "3 tareas en segundo plano"],
    fr: ["1 sous-agent", "3 sous-agents", "1 tâche en arrière-plan", "3 tâches en arrière-plan"],
    it: ["1 subagente", "3 subagenti", "1 attività in background", "3 attività in background"],
    ja: ["サブエージェント 1 件", "サブエージェント 3 件", "バックグラウンドタスク 1 件", "バックグラウンドタスク 3 件"],
    "pt-br": ["1 subagente", "3 subagentes", "1 tarefa em segundo plano", "3 tarefas em segundo plano"],
    ru: ["1 субагент", "субагентов: 3", "1 фоновая задача", "фоновых задач: 3"],
    "zh-hans": ["1 个子智能体", "3 个子智能体", "1 个后台任务", "3 个后台任务"],
    "zh-hant": ["1 個子代理程式", "3 個子代理程式", "1 個背景工作", "3 個背景工作"],
  };

  for (const locale of locales) {
    const t = translator({ locale });
    const [sub1, sub3, bg1, bg3] = expected[locale];
    assert.equal(t("서브에이전트 1개"), sub1, locale);
    assert.equal(t("서브에이전트 {0}개").replace("{0}", "3"), sub3, locale);
    assert.equal(t("백그라운드 작업 1개"), bg1, locale);
    assert.equal(t("백그라운드 작업 {0}개").replace("{0}", "3"), bg3, locale);
    for (const value of [sub1, sub3, bg1, bg3]) {
      assert.equal(value.includes("{0}"), false, `${locale}: ${value}`);
      if (locale !== "ko") assert.equal(/[\uac00-\ud7af]/u.test(value), false, `${locale} leaked Hangul: ${value}`);
    }

    // Verify rendered header pills carry the exact locale labels in title and aria-label.
    const m = await mountWithBroker(locale);
    const dmItem = m.root.querySelectorAll(".rc-conv-item").find((n) => n.textContent.includes("Alpha"))!;
    dmItem.click();
    await drain(m.broker);
    const header = find(m.root, ".rc-chat-header");
    assert.equal(badgeFor(header, "bgtasks")!.title, bg1);
    assert.equal(badgeFor(header, "bgtasks")!.getAttribute("aria-label"), bg1);
    await m.adapter.emit({
      v: 1, type: "turn_status", event_id: `loc-${locale}`, conv_id: "", session_reply_id: "a",
      status: "turn_busy", subagent_count: 3, background_task_count: 3, ts: "2026-01-01T00:00:15Z",
    });
    await drain(m.broker);
    assert.equal(badgeFor(header, "subagents")!.title, sub3);
    assert.equal(badgeFor(header, "subagents")!.getAttribute("aria-label"), sub3);
    assert.equal(badgeFor(header, "bgtasks")!.title, bg3);
    assert.equal(badgeFor(header, "bgtasks")!.getAttribute("aria-label"), bg3);
    m.view.destroy();
    m.broker.close();
  }
});
