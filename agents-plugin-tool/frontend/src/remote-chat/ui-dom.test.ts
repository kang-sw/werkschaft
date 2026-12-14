import assert from "node:assert/strict";
import test from "node:test";
import { icon } from "./ui-icons.ts";
import { inlineScanStepCount, markdown, needsMarkdown, reconcileKeyedChildren } from "./ui-dom.ts";
import { documentFixture } from "./ui-fixture.test.ts";
import type { FixtureNode } from "./ui-fixture.test.ts";
import { createChat, createTimeline, receiptText } from "./ui-chat.ts";
import type { ConversationView, RemoteChatBroker } from "./broker.ts";
import { memberContext, memberSessionPath, metadata, roomTitle, translator } from "./ui-strings.ts";
import type { ChatMessage, ContactSession, ConversationRecord, HostRecord } from "./types.ts";

class StubNode {
  children: StubNode[] = [];
  parent: StubNode | null = null;
  className = "";
  textContent = "";
  dataset: Record<string, string> = {};
  attributes: Record<string, string> = {};
  updates = 0;
  removals = 0;
  moves = 0;
  listeners = new Map<string, ((event: unknown) => void)[]>();
  hidden = false;
  disabled = false;
  type = "";
  value = "";
  title = "";
  style = { setProperty(_name: string, _value: string) {} };
  rows = 0;
  placeholder = "";
  get firstChild(): StubNode | null { return this.children[0] ?? null; }
  get nextSibling(): StubNode | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] ?? null; }
  append(...nodes: (StubNode | string)[]): void {
    for (const node of nodes) if (typeof node !== "string") this.insertBefore(node, null);
  }
  addEventListener(event: string, listener: (e: unknown) => void): void {
    const list = this.listeners.get(event) ?? [];
    list.push(listener);
    this.listeners.set(event, list);
  }
  click(): void {
    for (const listener of this.listeners.get("click") ?? []) listener({});
  }
  insertBefore(node: StubNode, cursor: StubNode | null): void {
    if (node === cursor) return;
    if (node.parent) { const old = node.parent.children; old.splice(old.indexOf(node), 1); this.moves++; }
    const index = cursor ? this.children.indexOf(cursor) : this.children.length;
    assert.ok(index >= 0); this.children.splice(index, 0, node); node.parent = this;
  }
  removeChild(node: StubNode): void {
    const index = this.children.indexOf(node); assert.ok(index >= 0); this.children.splice(index, 1); node.parent = null; this.removals++;
  }
  setAttribute(name: string, value: string): void { this.attributes[name] = value; this.updates++; }
}
/** A StubNode with the classList every real HTMLElement has (icon fallbacks still test without it). */
class StubElement extends StubNode {
  classList = {
    add: (name: string) => { if (!this.classList.contains(name)) this.className = (this.className + " " + name).trim(); },
    remove: (name: string) => { this.className = this.className.split(" ").filter((c) => c && c !== name).join(" "); },
    toggle: (name: string, force?: boolean) => { const next = force ?? !this.classList.contains(name); if (next) this.classList.add(name); else this.classList.remove(name); return next; },
    contains: (name: string) => this.className.split(" ").includes(name),
  };
}
function asNode(node: StubNode): Node { return node as unknown as Node; }
function patch(parent: StubNode, records: { id: string; text: string }[], updates: string[]) {
  reconcileKeyedChildren(asNode(parent), records, (r) => r.id, () => asNode(new StubNode()), (node, record) => {
    node.textContent = record.text; updates.push(record.id);
  });
}

test("keyed cards reorder and remove without replacing retained nodes or updating unchanged records", () => {
  const parent = new StubNode(); const updates: string[] = [];
  const records = ["a", "b", "c"].map((id) => ({ id, text: id }));
  patch(parent, records, updates); const [a, b, c] = parent.children;
  updates.length = 0;
  patch(parent, [records[2]!, records[0]!], updates);
  assert.deepEqual(parent.children, [c, a]); assert.equal(parent.children[0], c); assert.equal(parent.children[1], a);
  assert.equal(b?.parent, null); assert.equal(parent.removals, 1); assert.deepEqual(updates, []);
  assert.throws(() => patch(parent, [records[0]!, records[0]!], updates), /Duplicate DOM key/);
  assert.equal(parent.removals, 1);
});

const t = translator({ locale: "ko" });
const contact: ContactSession = { host_id: "desk", session_reply_id: "a", session_label: "Display name unrelated to metadata", dir_name: "explicit-dir", branch_name: "explicit-branch",
  harness: "codex", hosted: true, binding_mode: "local_only", delivery_mode: "manual-poll", turn_state: "idle", status: "active", updated_at: "2026-01-01" };
const host: HostRecord = { host_id: "desk", host_name: "Office", is_local: true, status: "local", last_seq: 0, relay_url: "", updated_at: "2026-01-01" };
const room: ConversationRecord = { conv_id: "room", conv_kind: "dm", room_title: "", members: [{ host_id: "desk", session_reply_id: "a" }], hop_count: 0, hop_budget: 4,
  hop_paused: false, muted: false, auto_flush: false, pending_flush_event_ids: [], created_at: "", updated_at: "" };
function message(index: number): ChatMessage {
  return { event_id: `event-${index}`, conv_id: "room", role: "human", text: `<img src=x onerror=alert(1)> ${index}`, ts: `${index}`, updated_at: "1",
    receipts: [{ host_id: "desk", session_reply_id: "a", status: "queued", updated_at: "1" }] };
}

test("real timeline appending one message creates exactly one element, removes zero and preserves all 50 identities; a receipt patches only its row", () => {
  let created = 0;
  const doc = { documentElement: { dataset: {} }, createElement() { created++; return new StubElement(); } } as unknown as Document;
  const timeline = createTimeline(doc, t); const container = timeline.element as unknown as StubNode;
  const records = Array.from({ length: 50 }, (_, index) => message(index));
  const data = { contacts: [contact], hosts: [host] };
  timeline.update(records, room, data); const nodes = [...container.children]; const before = created;
  nodes.forEach((node) => { node.updates = 0; });
  records.push(message(50)); timeline.update(records, room, data);
  // One message = article + head, path, meta, bubble and receipt nodes.
  assert.equal(created - before, 6); assert.equal(container.removals, 0); assert.equal(container.moves, 0);
  nodes.forEach((node, index) => { assert.equal(container.children[index], node); assert.equal(node.updates, 0); });
  assert.equal(nodes[0]?.children[1]?.textContent, records[0]?.text);
  container.children.forEach((node) => { node.updates = 0; });
  const receipt = records[23]!.receipts[0]!; receipt.status = "consumed_by_cli"; receipt.updated_at = "2"; records[23]!.updated_at = "2";
  timeline.update(records, room, data);
  assert.equal(created - before, 6); assert.equal(container.removals, 0);
  container.children.forEach((node, index) => assert.equal(node.updates, index === 23 ? 1 : 0));
  assert.equal(container.children[23]?.dataset.receipt, "CLI 수신 확인");
});

test("explicit directory fields drive jargon-free local, remote, group and message metadata", () => {
  const member = room.members[0]!; const remote = { ...host, is_local: false };
  const outputs = [metadata(contact), memberContext(member, [contact], [host]), memberContext(member, [contact], [remote]),
    memberContext(member, [contact], [remote], true), roomTitle(room, [contact], t), roomTitle({ ...room, conv_kind: "group", room_title: "Release" }, [contact], t)];
  assert.equal(outputs[0], "explicit-dir · explicit-branch");
  assert.equal(outputs[2], "Office · explicit-dir / explicit-branch"); assert.equal(outputs[3], "Office · explicit-dir");
  for (const value of outputs) for (const banned of ["1:1", "1:N", "로컬", "Host #0", "(Hosted)", "(수동 폴링)"]) assert.equal(value.includes(banned), false);
  assert.equal(translator({ locale: "en" })("응답 없이 작업이 완료되었습니다"), "The turn completed without a reply");
  assert.equal(translator({ strings: { "채팅": "Rooms" } })("채팅"), "Rooms");
});

test("memberSessionPath builds machine / root folder / branch with worktree dirs", () => {
  const member = room.members[0]!; const remote = { ...host, is_local: false };
  const root = { ...contact, workspace_name: "devenv", dir_name: "devenv", branch_name: "develop", is_root: true };
  assert.equal(memberSessionPath(member, [root], [remote]), "Office / devenv / develop");
  assert.equal(memberSessionPath(member, [root], [host]), "Office / devenv / develop");
  const wt = { ...contact, workspace_name: "devenv", dir_name: "agent-zesty", branch_name: "impl/wave2c", is_root: false };
  assert.equal(memberSessionPath(member, [wt], [host]), "Office / devenv / impl/wave2c (agent-zesty)");
  assert.equal(memberSessionPath(member, [{ ...wt, branch_name: " " }], [host]), "Office / devenv / agent-zesty");
  assert.equal(memberSessionPath(member, [{ ...contact, dir_name: "notes", branch_name: "" }], [host]), "Office / notes");
  assert.equal(memberSessionPath(member, [], [host]), "Office");
  assert.equal(memberSessionPath(member, [], []), "");
  assert.equal(memberSessionPath(undefined, [root], [host]), "");
});

test("manual-poll receipts distinguish pending, CLI-consumed, and rejected delivery", () => {
  const m = message(0); assert.equal(receiptText(m, [contact], t), "대기열 보관 · 미수신");
  m.receipts[0]!.status = "delivered_to_mailbox"; assert.equal(receiptText(m, [contact], t), "대기열 보관 · 미수신");
  m.receipts[0]!.status = "consumed_by_cli"; assert.equal(receiptText(m, [contact], t), "CLI 수신 확인");
  m.receipts[0]!.status = "rejected"; assert.equal(receiptText(m, [contact], t), "전달 거부됨");
});

test("neutral turn-end notices remain absent in group timelines", () => {
  const doc = { documentElement: { dataset: {} }, createElement() { return new StubElement(); } } as unknown as Document;
  const timeline = createTimeline(doc, t);
  const divider = { ...message(0), role: "divider" as const, text: "turn_ended_no_reply" };
  timeline.update([divider], { ...room, conv_kind: "group" }, { contacts: [contact], hosts: [host] });
  assert.equal((timeline.element as unknown as StubNode).children.length, 0);
  timeline.update([divider], room, { contacts: [contact], hosts: [host] });
  assert.equal((timeline.element as unknown as StubNode).children[0]?.textContent, "응답 없이 작업이 완료되었습니다");
});


test("timeline headers show local HH:MM, retain the exact timestamp tooltip and fall back for invalid dates", () => {
  const doc = { documentElement: { dataset: {} }, createElement() { return new StubElement(); } } as unknown as Document;
  const timeline = createTimeline(doc, t);
  const iso = "2026-12-02T20:26:33.719685Z", date = new Date(iso);
  const expected = `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
  const valid = { ...message(0), ts: iso }, invalid = { ...message(1), ts: "unparseable timestamp" };
  timeline.update([valid, invalid], room, { contacts: [contact], hosts: [host] });
  const rows = timeline.element.children;
  assert.equal((rows[0] as HTMLElement).dataset.meta, `나 · ${expected}`);
  assert.equal((rows[0] as HTMLElement).title, iso);
  assert.equal((rows[1] as HTMLElement).dataset.meta, "나 · unparseable timestamp");
});

test("switching between groups that share a member removes from the currently selected group", () => {
  const doc = { documentElement: { dataset: {} }, createElement() { return new StubElement(); } } as unknown as Document;
  const removed: { convId: string; member: string }[] = [];
  const broker = {
    getRoomFanoutEligibility: () => ({ eligible: false, reason: "host_unsupported" as const, hosts: ["desk"] }),
    removeMemberFromConversation: async (convId: string, member: { host_id: string; session_reply_id: string }) => {
      removed.push({ convId, member: `${member.host_id}::${member.session_reply_id}` });
    },
  } as unknown as RemoteChatBroker;
  const chat = createChat(doc, broker, t, {
    back() {},
    add() {},
    run(task) { void task(); },
  });
  const secondContact: ContactSession = { ...contact, session_reply_id: "b", session_label: "Peer B" };
  const shared = { host_id: "desk", session_reply_id: "a" };
  const other = { host_id: "desk", session_reply_id: "b" };
  const groupA: ConversationView = { ...room, conv_id: "group-a", conv_kind: "group", room_title: "Group A", members: [shared, other], read_only: false, section: "active" };
  const groupB: ConversationView = { ...room, conv_id: "group-b", conv_kind: "group", room_title: "Group B", members: [shared, other], read_only: false, section: "active" };
  const data = { contacts: [contact, secondContact], hosts: [host] };

  chat.update(groupA, [], data);
  chat.update(groupB, [], data);

  const findAll = (node: StubNode, cls: string): StubNode[] => [
    ...(node.className.split(" ").includes(cls) ? [node] : []),
    ...node.children.flatMap((child) => findAll(child, cls)),
  ];
  const removeButtons = findAll(chat.element as unknown as StubNode, "rc-member-remove");
  assert.equal(removeButtons.length, 2);
  removeButtons[0]!.click();
  assert.deepEqual(removed, [{ convId: "group-b", member: "desk::a" }]);
});

test("SVG icon fallback works without SVG, classList, style or other optional DOM methods", () => {
  let tag = "";
  const doc = { documentElement: { dataset: {} }, createElement(value: string) { tag = value; return new StubNode(); } } as unknown as Document;
  const fallback = icon(doc, "chat") as unknown as StubNode;
  assert.equal(tag, "span"); assert.equal(fallback.className, "rc-icon-fallback");
  assert.equal(fallback.attributes["aria-hidden"], "true");
  assert.equal(fallback.children.length, 0);
});

test("rejected receipts explain every known cause in every supported locale", () => {
  const expected: Record<string, string[]> = {
  "ko": [
    "전달 거부됨",
    "세션 미연결",
    "세션 종료됨",
    "지원되지 않는 세션",
    "잘못된 요청",
    "상대 연결 불가",
    "메시 일시정지",
    "메시 비활성화",
    "메시 반복 차단",
    "원격 연결 미설정",
    "알 수 없는 세션",
    "세션 사용 불가",
    "반복 차단"
  ],
  "en": [
    "Delivery rejected",
    "session not bound",
    "session stopped",
    "session ineligible",
    "invalid request",
    "peer unavailable",
    "mesh paused",
    "mesh disabled",
    "mesh loop blocked",
    "not remote bound",
    "unknown session",
    "session unavailable",
    "loop blocked"
  ],
  "de": [
    "Zustellung abgelehnt",
    "Sitzung nicht verbunden",
    "Sitzung beendet",
    "Sitzung nicht geeignet",
    "ungültige Anfrage",
    "Gegenstelle nicht verfügbar",
    "Mesh pausiert",
    "Mesh deaktiviert",
    "Mesh-Schleife blockiert",
    "keine Remote-Bindung",
    "unbekannte Sitzung",
    "Sitzung nicht verfügbar",
    "Schleife blockiert"
  ],
  "es": [
    "Entrega rechazada",
    "sesión sin vincular",
    "sesión detenida",
    "sesión no apta",
    "solicitud no válida",
    "destinatario no disponible",
    "malla en pausa",
    "malla desactivada",
    "bucle de malla bloqueado",
    "sin vínculo remoto",
    "sesión desconocida",
    "sesión no disponible",
    "bucle bloqueado"
  ],
  "fr": [
    "Livraison refusée",
    "session non liée",
    "session arrêtée",
    "session non admissible",
    "requête invalide",
    "destinataire indisponible",
    "maillage en pause",
    "maillage désactivé",
    "boucle de maillage bloquée",
    "liaison distante absente",
    "session inconnue",
    "session indisponible",
    "boucle bloquée"
  ],
  "it": [
    "Consegna rifiutata",
    "sessione non associata",
    "sessione arrestata",
    "sessione non idonea",
    "richiesta non valida",
    "destinatario non disponibile",
    "mesh in pausa",
    "mesh disattivata",
    "ciclo mesh bloccato",
    "associazione remota assente",
    "sessione sconosciuta",
    "sessione non disponibile",
    "ciclo bloccato"
  ],
  "ja": [
    "配信拒否",
    "セッション未接続",
    "セッション停止",
    "対象外のセッション",
    "無効なリクエスト",
    "相手が利用不可",
    "メッシュ一時停止",
    "メッシュ無効",
    "メッシュループを遮断",
    "リモート接続未設定",
    "不明なセッション",
    "セッション利用不可",
    "ループを遮断"
  ],
  "pt-br": [
    "Entrega rejeitada",
    "sessão não vinculada",
    "sessão parada",
    "sessão inelegível",
    "solicitação inválida",
    "destinatário indisponível",
    "malha pausada",
    "malha desativada",
    "ciclo de malha bloqueado",
    "sem vínculo remoto",
    "sessão desconhecida",
    "sessão indisponível",
    "ciclo bloqueado"
  ],
  "ru": [
    "Доставка отклонена",
    "сеанс не привязан",
    "сеанс остановлен",
    "сеанс не подходит",
    "недопустимый запрос",
    "получатель недоступен",
    "сеть приостановлена",
    "сеть отключена",
    "цикл сети заблокирован",
    "нет удалённой привязки",
    "неизвестный сеанс",
    "сеанс недоступен",
    "цикл заблокирован"
  ],
  "zh-hans": [
    "投递被拒绝",
    "会话未绑定",
    "会话已停止",
    "会话不符合条件",
    "无效请求",
    "对端不可用",
    "网格已暂停",
    "网格已禁用",
    "网格循环已阻止",
    "未绑定远程连接",
    "未知会话",
    "会话不可用",
    "循环已阻止"
  ],
  "zh-hant": [
    "投遞遭拒",
    "工作階段未綁定",
    "工作階段已停止",
    "工作階段不符合條件",
    "無效請求",
    "對端無法使用",
    "網格已暫停",
    "網格已停用",
    "網格循環已阻止",
    "未綁定遠端連線",
    "未知工作階段",
    "工作階段無法使用",
    "循環已阻止"
  ]
};
  const codes = ["session_not_bound", "session_stopped", "session_ineligible", "invalid_request", "peer_unavailable", "mesh_paused", "mesh_disabled", "mesh_loop_breaker", "not_remote_bound", "unknown_session", "session_unavailable", "loop_breaker"];
  const m = message(0); m.receipts[0]!.status = "rejected";
  for (const [locale, labels] of Object.entries(expected)) {
    const translate = translator({ locale });
    const base = locale === "ko" ? "전달 거부됨" : "Delivery rejected";
    for (const [i, reason] of codes.entries()) {
      m.receipts[0]!.reason = reason;
      assert.equal(receiptText(m, [contact], translate), `${base} (${labels[i + 1]})`, `${locale}: ${reason}`);
    }
  }
});

test("rejected receipts preserve transport hints and safely display future reasons", () => {
  const m = message(0); m.receipts[0]!.status = "rejected";
  for (const [locale, base, transport] of [
    ["ko", "전달 거부됨", "전달 거부됨 · 연결 끊김 · 다시 시도"],
    ["en", "Delivery rejected", "Delivery rejected · Disconnected · Try again"],
  ]) {
    const translate = translator({ locale });
    for (const reason of [undefined, "", "   "]) {
      m.receipts[0]!.reason = reason;
      assert.equal(receiptText(m, [contact], translate), base);
    }
    m.receipts[0]!.reason = "transport_unavailable";
    assert.equal(receiptText(m, [contact], translate), transport);
    for (const reason of ["future_reason", "<img src=x onerror=alert(1)>", "constructor", "__proto__"]) {
      m.receipts[0]!.reason = `  ${reason}  `;
      assert.equal(receiptText(m, [contact], translate), `${base} (${reason})`);
      const doc = { documentElement: { dataset: {} }, createElement() { return new StubElement(); } } as unknown as Document;
      const timeline = createTimeline(doc, translate);
      timeline.update([m], room, { contacts: [contact], hosts: [host] });
      const row = (timeline.element as unknown as StubNode).children[0]!;
      assert.equal(row.dataset.receipt, `${base} (${reason})`);
      assert.ok(row.attributes["aria-label"]!.includes(`${base} (${reason})`));
      const [head, bubble, receipt] = row.children;
      assert.equal(row.children.length, 3);
      assert.equal(receipt!.textContent, `${base} (${reason})`);
      for (const node of [bubble!, receipt!]) assert.equal(node.children.length, 0, "reason text is never parsed as markup");
      assert.equal(head!.children.length, 2);
    }
  }
});

test("needsMarkdown detects widened markdown triggers while leaving plain text and snake_case alone", () => {
  for (const yes of [
    "# Heading",
    "#### Subheading",
    "> quoted line",
    "---",
    "***",
    "___",
    "+ plus item",
    "1) paren item",
    "_italic_",
    "hello _world_!",
    "__bold__",
    "~~~ts",
    "`code`",
    "*em*",
    "[link](https://example.com)",
    "line1\nline2",
  ]) {
    assert.equal(needsMarkdown(yes), true, `expected true for ${JSON.stringify(yes)}`);
  }
  for (const no of [
    "plain message",
    "<img src=x onerror=alert(1)> 0",
    "snake_case_identifier",
    "future_reason and another_id",
    "#hashtag",
    ">100ms",
    "a + b = c",
    "1)no space",
    "foo--bar",
  ]) {
    assert.equal(needsMarkdown(no), false, `expected false for ${JSON.stringify(no)}`);
  }
});

test("markdown renders headings h1-h4, horizontal rules, paragraphs, and blockquotes with bounded depth", () => {
  const { doc } = documentFixture();
  const root = markdown(doc, [
    "# H1 **bold**",
    "## H2",
    "### H3 `code`",
    "#### H4 ###",
    "##### H5 clamped",
    "###### C#",
    "Paragraph line 1",
    "Paragraph line 2",
    "---",
    "***",
    "___",
    "> Quote line 1",
    "> Quote line 2",
    "> - quoted item",
    "> > > > > Deeply nested",
  ].join("\n")) as unknown as FixtureNode;

  const h1 = root.querySelector("h1")!;
  assert.equal(h1.textContent, "H1 bold");
  assert.equal(h1.querySelectorAll("strong").length, 1);
  assert.equal(root.querySelector("h2")?.textContent, "H2");
  assert.equal(root.querySelector("h3")?.querySelector("code")?.textContent, "code");
  const h4s = root.querySelectorAll("h4");
  assert.equal(h4s.length, 3);
  assert.equal(h4s[0]!.textContent, "H4");
  assert.equal(h4s[1]!.textContent, "H5 clamped");
  assert.equal(h4s[2]!.textContent, "C#");

  const p = root.children.find((n) => n.localName === "p")!;
  assert.equal(p.querySelectorAll("br").length, 1);
  assert.equal(p.textContent, "Paragraph line 1Paragraph line 2");
  assert.equal(root.querySelectorAll("hr").length, 3);

  const outerQuote = root.querySelector("blockquote")!;
  assert.equal(outerQuote.querySelector("li")?.textContent, "quoted item");
  // Blockquotes are bounded to depth 4 (no 5th nested blockquote created).
  let q: FixtureNode | null = outerQuote;
  let depth = 0;
  while (q) {
    depth++;
    q = q.children.find((c) => c.localName === "blockquote") ?? null;
  }
  assert.equal(depth, 4);
  assert.ok(outerQuote.textContent.includes("> Deeply nested"));
});

test("markdown renders nested lists, start numbers, mixed ul/ol, continuations, and fenced blocks inside items", () => {
  const { doc } = documentFixture();
  const root = markdown(doc, [
    "- item A",
    "  continued line",
    "  ---",
    "  + nested B",
    "    1) nested C",
    "  * still nested",
    "3. ordered start",
    "4) ordered paren",
    "- fenced item",
    "  ```ts",
    "  const x = 1;",
    "  ```",
  ].join("\n")) as unknown as FixtureNode;

  const topChildren = root.children;
  assert.equal(topChildren[0]!.localName, "ul");
  const firstLi = topChildren[0]!.children[0]!;
  assert.ok(firstLi.textContent.startsWith("item A continued line ---"));
  assert.equal(firstLi.querySelectorAll("hr").length, 0);

  const nestedUl = firstLi.children.find((c) => c.localName === "ul")!;
  assert.equal(nestedUl.children.length, 2);
  const nestedOl = nestedUl.children[0]!.querySelector("ol")!;
  assert.equal(nestedOl.children[0]!.textContent, "nested C");

  assert.equal(topChildren[1]!.localName, "ol");
  assert.equal(topChildren[1]!.getAttribute("start"), "3");
  assert.equal(topChildren[1]!.children.length, 2);

  assert.equal(topChildren[2]!.localName, "ul");
  const fencedCode = topChildren[2]!.querySelector("pre")!.querySelector("code")!;
  assert.equal(fencedCode.className, "language-ts");
  assert.equal(fencedCode.textContent, "const x = 1;\n");
});

test("markdown handles backtick/tilde fences and validates language info strings", () => {
  const { doc } = documentFixture();
  const root = markdown(doc, [
    "````c++",
    "~~~",
    "not closed yet",
    "````",
    "~~~bad<script>",
    "echo ok",
    "~~~~",
  ].join("\n")) as unknown as FixtureNode;

  const pres = root.querySelectorAll("pre");
  assert.equal(pres.length, 2);
  assert.equal(pres[0]!.querySelector("code")!.className, "language-c++");
  assert.equal(pres[0]!.querySelector("code")!.textContent, "~~~\nnot closed yet\n");
  assert.equal(pres[1]!.querySelector("code")!.className, "");
  assert.equal(pres[1]!.querySelector("code")!.textContent, "echo ok\n");
});

test("markdown supports nested inline tokens, multi-backtick code spans, and snake_case word boundaries", () => {
  const { doc } = documentFixture();
  const root = markdown(doc, [
    "``a ` b`` and **`x`** and **bold *it*** and **[link](https://example.com/a_(b))**",
    "keep snake_case_name and __bold__ and _italic_ and a * b * c",
  ].join("\n")) as unknown as FixtureNode;

  const codes = root.querySelectorAll("code");
  assert.equal(codes[0]!.textContent, "a ` b");
  assert.equal(codes[1]!.textContent, "x");

  const strongs = root.querySelectorAll("strong");
  assert.equal(strongs[0]!.querySelector("code")?.textContent, "x");
  assert.equal(strongs[1]!.querySelector("em")?.textContent, "it");
  const linkInStrong = strongs[2]!.querySelector("a")!;
  assert.equal(linkInStrong.getAttribute("href"), "https://example.com/a_(b)");
  assert.equal(linkInStrong.getAttribute("target"), "_blank");
  assert.equal(linkInStrong.getAttribute("rel"), "noopener noreferrer");
  assert.equal(strongs[3]!.textContent, "bold");

  const ems = root.querySelectorAll("em");
  assert.equal(ems.map((e) => e.textContent).join(","), "it,italic");
  assert.ok(root.textContent.includes("snake_case_name"));
  assert.ok(root.textContent.includes("a * b * c"));
});

test("markdown keeps raw HTML and unsafe links as literal text and handles repeated delimiters linearly", () => {
  const { doc } = documentFixture();
  const xss = '<script>alert(1)</script><img src=x onerror=alert(1)> [bad](javascript:alert(1)) [data](data:text/html,hi)';
  const root = markdown(doc, xss) as unknown as FixtureNode;
  assert.equal(root.querySelectorAll("script,img,a").length, 0);
  assert.equal(root.textContent, xss);

  const pathological = "**a ".repeat(500) + "_a ".repeat(500) + "[a](".repeat(500);
  const stress = markdown(doc, pathological) as unknown as FixtureNode;
  assert.equal(stress.textContent, pathological);
});

// Scan work is an operation count, not wall time: a quadratic scan of these
// ~40-60 KB inputs would visit 10^8+ characters, a linear one a small multiple of n.
function scanStepsFor(run: () => void): number {
  const before = inlineScanStepCount();
  run();
  return inlineScanStepCount() - before;
}

test("needsMarkdown underscore detection stays linear on adversarial unclosed openers", () => {
  for (const text of ["_a ".repeat(20000), "__a ".repeat(15000), "_a __a ".repeat(8000)]) {
    let result = true;
    const steps = scanStepsFor(() => { result = needsMarkdown(text); });
    assert.equal(result, false, text.slice(0, 12));
    assert.ok(steps <= 4 * text.length, `${text.slice(0, 12)}: ${steps} steps for ${text.length} chars`);
  }
  // A real closer after many unclosed openers is still found.
  assert.equal(needsMarkdown("_a ".repeat(5000) + "_b_"), true);
});

test("markdown inline scans stay linear on unmatched backtick runs and brackets", () => {
  const { doc } = documentFixture();
  let distinctRuns = "";
  for (let len = 1; distinctRuns.length < 40000; len++) distinctRuns += "`".repeat(len) + "x ";
  let bracketRuns = "";
  for (let len = 1; bracketRuns.length < 40000; len++) bracketRuns += "[" + "`".repeat(len) + "a ";
  const emphasisRuns = "*a `" + "_b [".repeat(10000);
  for (const text of [distinctRuns, bracketRuns, emphasisRuns]) {
    let root: FixtureNode | undefined;
    const steps = scanStepsFor(() => { root = markdown(doc, text) as unknown as FixtureNode; });
    assert.equal(root!.textContent, text);
    assert.equal(root!.querySelectorAll("code,a,em,strong").length, 0);
    // Each `[` may walk up to five bracket segments of its bounded link window
    // once (memoized), so the linear constant is ~8; quadratic would be >100.
    assert.ok(steps <= 16 * text.length, `${text.slice(0, 12)}: ${steps} steps for ${text.length} chars`);
  }
});

test("code spans still pair with the next run of equal length after memoized lookups", () => {
  const { doc } = documentFixture();
  const root = markdown(doc, "[`` a `b` c `` x](https://e.test) ``` y `` z ``` and `q` _[`u`]_") as unknown as FixtureNode;
  const codes = root.querySelectorAll("code").map((c) => c.textContent);
  assert.deepEqual(codes, ["a `b` c", "y `` z", "q", "u"]);
  assert.equal(root.querySelector("a")?.getAttribute("href"), "https://e.test/");
  assert.equal(root.querySelector("em")?.textContent, "[u]");
});
