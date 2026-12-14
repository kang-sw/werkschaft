import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import test from "node:test";
import { RemoteRequestError } from "./adapters.ts";
import { classifyBootstrapError, formatRemoteError, translator } from "./ui-strings.ts";

test("every UI translation key has a nonempty English fallback, including conditional keys", () => {
  const keys = new Set<string>();
  const directory = new URL("./", import.meta.url);
  // view-fallbacks.ts carries its own ko/en table for text rendered inside sandboxed <ws:view> frames, chosen by frame lang.
  for (const file of readdirSync(directory).filter((name) => name.endsWith(".ts") && !name.endsWith(".test.ts") && name !== "view-fallbacks.ts")) {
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

test("caller overrides take precedence and Korean locales retain source keys", () => {
  assert.equal(translator({ locale: "en", strings: { "채팅": "Rooms" } })("채팅"), "Rooms");
  assert.equal(translator({ locale: "en", strings: { "채팅": "" } })("채팅"), "");
  assert.equal(translator({ locale: "ko" })("채팅"), "채팅");
  assert.equal(translator({})("채팅"), "채팅");
  assert.equal(translator({ locale: "en" })("Unknown extension label"), "Unknown extension label");
  assert.equal(translator({ locale: "en" })("길게 눌러 연결 해제 (1.5s)"), "Hold to unpair (1.5s)");
});

test("formatRemoteError maps known codes to localized strings and respects trusted vs untrusted messages", () => {
  const ko = translator({ locale: "ko" });
  const en = translator({ locale: "en" });
  const cases: [string, string, string][] = [
    ["relay_not_configured", "먼저 Cloudflare 자동 연결 또는 직접 연결을 완료하세요", "Complete Cloudflare automatic setup or direct connection first"],
    ["deploy_running", "Cloudflare 배포 또는 작업이 이미 진행 중입니다", "A Cloudflare deployment or operation is already in progress"],
    ["no_pending_deploy", "다시 검증할 대기 중인 배포가 없습니다", "There is no pending deployment to verify again"],
    ["invalid_pending_deploy", "대기 중인 배포 정보가 올바르지 않습니다. 전체 재배포를 진행하세요", "Pending deployment details are invalid. Run a full redeploy"],
    ["auth_required", "Cloudflare 인증이 필요합니다. 먼저 로그인한 뒤 다시 시도하세요", "Cloudflare authentication is required. Sign in first and try again"],
    ["multiple_accounts_select", "Worker가 속한 Cloudflare 계정을 선택하세요", "Select the Cloudflare account that owns the Worker"],
    ["teardown_failed", "Cloudflare Worker 삭제에 실패했습니다. 잠시 후 다시 시도하세요", "Failed to delete the Cloudflare Worker. Try again shortly"],
  ];
  for (const [code, wantKo, wantEn] of cases) {
    const err = new RemoteRequestError(409, code, { serverMessage: "raw local detail" });
    assert.equal(formatRemoteError(err, ko), wantKo);
    assert.equal(formatRemoteError(err, en), wantEn);
  }
  const trustedUnknown = new RemoteRequestError(500, "disconnect_failed", { serverMessage: "remote connection could not be disconnected" });
  assert.equal(formatRemoteError(trustedUnknown, en), "remote connection could not be disconnected");
  const untrustedUnknown = new RemoteRequestError(410, "expired");
  assert.equal(formatRemoteError(untrustedUnknown, en), "Remote request failed (HTTP 410)");
  assert.equal(formatRemoteError(new Error("boom"), en), "boom");
});

test("all non-Korean locales use English and overrides include empty strings", () => {
  for (const locale of ["en", "en-US", "ja", "fr", "de", "zh-Hans"]) {
    assert.equal(translator({ locale })("채팅"), "Chats");
    assert.equal(translator({ locale, strings: { "채팅": "" } })("채팅"), "");
    assert.equal(translator({ locale, strings: { "채팅": "Rooms" } })("채팅"), "Rooms");
  }
  for (const locale of [undefined, "ko", "ko-KR", "KO"]) assert.equal(translator({ locale })("채팅"), "채팅");
});

test("bootstrap failures distinguish storage, network and initialization", () => {
  for (const name of ["QuotaExceededError", "SecurityError", "InvalidStateError"]) {
    assert.equal(classifyBootstrapError(new DOMException("failure", name)), "storage");
  }
  for (const text of ["IndexedDB unavailable", "storage denied", "database failed"]) {
    assert.equal(classifyBootstrapError(new Error(text), { offline: true }), "storage");
  }
  for (const text of ["Failed to fetch", "dynamically imported module failed", "ERR_NETWORK",
    "ERR_INTERNET_DISCONNECTED", "offline", "timeout", "dynamic-import failure"]) {
    assert.equal(classifyBootstrapError(new TypeError(text)), "network");
  }
  assert.equal(classifyBootstrapError(new DOMException("failure", "NetworkError")), "network");
  assert.equal(classifyBootstrapError(null, { offline: true }), "network");
  for (const cause of [undefined, null, {}, 7, new Error("boom"), new TypeError("bad argument")]) {
    assert.equal(classifyBootstrapError(cause), "init");
  }
});
