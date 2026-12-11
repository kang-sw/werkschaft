import assert from "node:assert/strict";
import test from "node:test";
import { all, drain, find, fixture, labeled } from "./ui-fixture.test.ts";

test("group controls expose persisted Unlimited HOP and forwarding-only Stop/Resume on both layouts", async t => {
  for (const wide of [false, true]) {
    const f = await fixture(t, "mobile", wide);
    const contacts = f.broker.listContacts();
    await f.store.putContact({ ...contacts[0]!, session_reply_id: "peer", session_label: "Peer" });
    await f.broker.reloadFromStore();
    const room = await f.broker.createConversation(f.broker.listContacts(), "Group");
    f.view.focusLatestUnread(); await drain(f.broker);
    const controls = find(f.element, ".rc-forward-controls");
    assert.equal(controls.hidden, false);
    const unlimited = labeled(controls, "무제한 HOP");
    unlimited.click(); await drain(f.broker);
    assert.equal(f.broker.getConversation(room.conv_id)!.hop_unlimited, true);
    assert.equal(f.broker.getConversation(room.conv_id)!.auto_flush, true);
    assert.equal(unlimited.getAttribute("aria-pressed"), "true");
    const stop = labeled(controls, "전달 중지");
    stop.click(); await drain(f.broker);
    assert.equal(f.broker.getConversation(room.conv_id)!.forwarding_stopped, true);
    assert.equal(stop.textContent, "전달 재개"); assert.equal(stop.getAttribute("aria-pressed"), "true");
    stop.click(); await drain(f.broker);
    assert.equal(f.broker.getConversation(room.conv_id)!.forwarding_stopped, false);
    assert.equal(stop.textContent, "전달 중지");
  }
});

test("visibility, online, pageshow and focus trigger retry only while mounted", async t => {
  const f = await fixture(t, "mobile"); let retries = 0;
  f.broker.retryForwarding = async () => { retries++; };
  const view = f.doc.defaultView!;
  for (const event of ["online", "pageshow", "focus"]) view.dispatchEvent(new Event(event));
  await drain(f.broker); assert.equal(retries, 3);
  f.raw.hidden = true; f.doc.dispatchEvent(new Event("visibilitychange")); await drain(f.broker);
  assert.equal(retries, 3);
  f.raw.hidden = false; f.doc.dispatchEvent(new Event("visibilitychange")); await drain(f.broker);
  assert.equal(retries, 4);
  f.view.destroy();
  for (const event of ["online", "pageshow", "focus"]) view.dispatchEvent(new Event(event));
  f.doc.dispatchEvent(new Event("visibilitychange")); await drain(f.broker);
  assert.equal(retries, 4);
});

test("custom host color updates DM list avatar, badge, header, sender label and address-book group", async t => {
  const f = await fixture(t, "mobile"); f.view.focusLatestUnread();
  const room = f.broker.listConversations()[0]!;
  await f.broker.receive("pc", { v: 1, type: "reply", event_id: "colored-reply", conv_id: room.conv_id,
    session_reply_id: "agent", handle: "", text: "hello", ts: "" });
  await f.broker.setHostColor("pc", "#abcdef"); await drain(f.broker);
  const colored = all(f.element).filter(node => node.dataset.hostColored === "true");
  for (const cls of ["rc-badge", "rc-msg-row", "rc-ab-host"]) {
    const matches = colored.filter(node => node.className.split(" ").includes(cls));
    assert.ok(matches.length, cls);
    matches.forEach(node => assert.equal((node.style as unknown as Record<string, string>)["--rc-host-color"], "#abcdef"));
  }
  const svgs = all(f.element).filter(node => node.className === "rc-av-svg");
  assert.equal(svgs.length, 3); // list, header and address-book session avatars
  svgs.forEach(node => assert.equal(node.dataset.avatarColor, "#abcdef", String(node.parent?.className) + "/" + String(node.parent?.parent?.className)));
  await f.broker.setHostColor("pc"); await drain(f.broker);
  all(f.element).filter(node => node.className === "rc-av-svg").forEach(node => assert.notEqual(node.dataset.avatarColor, "#abcdef"));
});
