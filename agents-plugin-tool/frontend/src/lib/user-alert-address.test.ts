import assert from "node:assert/strict";
import { test } from "node:test";
import { normalizeUserAlert } from "../user-alert.ts";
import { alertLocale, alertNotificationBody, formatAlertAddress, relativeAlertTime } from "./user-alert-address.ts";

test("address metadata survives normalization and prefixes OS notification body", () => {
  const alert = normalizeUserAlert({ alert_id: "a", message: "Ready", workspace: "repo", worktree: "worker", branch: "impl/long/branch", session_label: "Lead", harness: "codex" });
  assert.ok(alert);
  assert.equal(formatAlertAddress(alert), "repo [worker] / impl/long/branch · Lead");
  assert.equal(alertNotificationBody(alert), "repo [worker] / impl/long/branch · Lead\nReady");
  assert.equal(alert.harness, "codex");
  assert.equal(formatAlertAddress({ session_label: "Lead" }), "Lead");
  assert.equal(formatAlertAddress({ branch: "develop" }), "develop");
  assert.equal(alertNotificationBody({ message: "Legacy" }), "Legacy");
  assert.equal(formatAlertAddress({}), "");
});

test("relative timestamps use locale data and tolerate absent or invalid dates", () => {
  const now = Date.parse("2026-12-06T06:00:00Z");
  assert.equal(relativeAlertTime("2026-12-06T05:58:00Z", "ko", now), "2분 전");
  assert.equal(relativeAlertTime("2026-12-06T05:58:00Z", "en", now), "2 minutes ago");
  assert.equal(relativeAlertTime("invalid", "en", now), "");
});


test("locale precedence supports HTML lang, root data-lang, body data-lang and English", () => {
  const doc = { documentElement: { lang: "en", getAttribute: () => "ko" },
    body: { getAttribute: () => "ja" } };
  assert.equal(alertLocale(doc as unknown as Document), "en");
  doc.documentElement.lang = "";
  assert.equal(alertLocale(doc as unknown as Document), "ko");
  doc.documentElement.getAttribute = () => "";
  assert.equal(alertLocale(doc as unknown as Document), "ja");
  doc.body.getAttribute = () => "";
  assert.equal(alertLocale(doc as unknown as Document), "en");
});
