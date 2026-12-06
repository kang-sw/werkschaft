import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import type { AccountStatusResponse, SharedDeployView } from "./adapters-account.ts";
import { RemoteRequestError } from "./adapters.ts";
import { createModals } from "./ui-modals.ts";
import { createServe, exposureGroups, safePairingSVG } from "./ui-serve.ts";
import type { CFDeployStatus, ContactSession, MountOptions, ServeStatusView } from "./types.ts";

const ns = "http://www.w3.org/2000/svg";
class NodeFixture extends EventTarget {
  children: NodeFixture[] = [];
  parent: NodeFixture | null = null;
  attributes: Record<string, string> = {};
  className = "";
  textContent = "";
  hidden = false;
  disabled = false;
  value = "";
  href = "";
  ownerDocument!: Document;
  localName: string;
  namespaceURI: string;
  constructor(localName = "div", namespaceURI = ns) { super(); this.localName = localName; this.namespaceURI = namespaceURI; }
  get firstChild(): NodeFixture | null { return this.children[0] ?? null; }
  get nextSibling(): NodeFixture | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] ?? null; }
  setAttribute(name: string, value: string) { this.attributes[name] = value; }
  getAttribute(name: string) { return this.attributes[name] ?? null; }
  append(...nodes: NodeFixture[]) { for (const node of nodes) this.insertBefore(node, null); }
  insertBefore(node: NodeFixture, cursor: NodeFixture | null) {
    node.remove(); node.parent = this;
    this.children.splice(cursor ? this.children.indexOf(cursor) : this.children.length, 0, node);
    return node;
  }
  removeChild(node: NodeFixture) { this.children.splice(this.children.indexOf(node), 1); node.parent = null; return node; }
  remove() { this.parent?.removeChild(this); }
  querySelectorAll(selector: string): NodeFixture[] {
    return this.children.flatMap((node) => [
      ...(selector.startsWith(".") ? node.className.split(" ").includes(selector.slice(1)) : node.localName === selector) ? [node] : [],
      ...node.querySelectorAll(selector),
    ]);
  }
  focus() {}
  click() { if (!this.disabled) this.dispatchEvent(new Event("click")); }
}
function node(tag: string, attributes: Record<string, string> = {}, children: NodeFixture[] = [], namespace = ns) {
  const result = new NodeFixture(tag, namespace); result.attributes = attributes; result.append(...children); return result;
}
function documentFixture() {
  const doc = Object.assign(new EventTarget(), {
    hidden: false,
    createElement: (tag: string) => node(tag),
    createElementNS: (namespace: string, tag: string) => node(tag, {}, [], namespace),
  });
  return doc as unknown as Document;
}
// Node has no XML DOM. Supply parsed trees at the parser boundary; these tests
// exercise the production sanitizer, not a second XML parser implementation.
function installParser(t: TestContext, source: () => NodeFixture, parserError = false) {
  const previous = Object.getOwnPropertyDescriptor(globalThis, "DOMParser");
  Object.defineProperty(globalThis, "DOMParser", { configurable: true, value: class {
    parseFromString(_raw: string, mime: string) {
      assert.equal(mime, "image/svg+xml");
      return { documentElement: source(), querySelector: () => parserError ? node("parsererror") : null };
    }
  } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, "DOMParser", previous); else Reflect.deleteProperty(globalThis, "DOMParser"); });
}
const validQR = () => node("svg", { viewBox: "0 0 29 29", "shape-rendering": "crispEdges" }, [
  node("rect", { width: "29", height: "29", fill: "#e7e7e4" }),
  node("path", { fill: "#141518", d: "M4 4h7v7h-7z M5 5L10 5V10H5Z" }),
]);

test("safePairingSVG rebuilds valid QR geometry and drops active/unknown attributes", (t) => {
  const source = validQR();
  source.attributes.onload = "alert(1)";
  source.attributes.style = "background:url(https://evil.example)";
  source.children[1]!.attributes["xlink:href"] = "javascript:alert(1)";
  source.children[1]!.attributes.onclick = "alert(1)";
  installParser(t, () => source);
  const result = safePairingSVG(documentFixture(), "QR fixture") as unknown as NodeFixture;
  assert.notEqual(result, source);
  assert.deepEqual(result.attributes, { viewBox: "0 0 29 29", "shape-rendering": "crispEdges", role: "img", "aria-label": "Pairing QR" });
  assert.deepEqual(result.children.map((child) => child.attributes), [
    { width: "29", height: "29", fill: "#e7e7e4" },
    { d: source.children[1]!.attributes.d, fill: "#141518" },
  ]);
});

for (const tag of ["script", "foreignObject", "image", "use", "animate", "style", "g"]) {
  test(`safePairingSVG rejects ${tag}`, (t) => {
    installParser(t, () => node("svg", {}, [node(tag)]));
    assert.throws(() => safePairingSVG(documentFixture(), "fixture"), /Unsupported QR element/);
  });
}
for (const [label, source, error] of [
  ["non-SVG root", node("html"), /Invalid pairing QR/],
  ["foreign root namespace", node("svg", {}, [], "urn:evil"), /Invalid pairing QR/],
  ["foreign child namespace", node("svg", {}, [node("path", {}, [], "urn:evil")]), /Unsupported QR element/],
  ["parser error", validQR(), /Invalid pairing QR/],
] as const) {
  test(`safePairingSVG rejects ${label}`, (t) => {
    installParser(t, () => source, label === "parser error");
    assert.throws(() => safePairingSVG(documentFixture(), "fixture"), error);
  });
}
for (const [attribute, value] of [
  ["d", "M0 0C1 2 3 4 5 6"], ["d", "javascript:alert(1)"],
  ["fill", "url(https://evil.example/paint)"], ["fill", "red;stroke:url(x)"], ["width", "100%"],
]) {
  test(`safePairingSVG rejects invalid ${attribute}: ${value}`, (t) => {
    installParser(t, () => node("svg", {}, [node(attribute === "width" ? "rect" : "path", { [attribute!]: value! })]));
    assert.throws(() => safePairingSVG(documentFixture(), "fixture"), /Invalid QR attribute/);
  });
}

function serveFixture(t: TestContext, initialStatus: Partial<ServeStatusView> = {}, pwaPairURL?: string, withAccount = false) {
  const doc = documentFixture();
  const root = node("div"); root.ownerDocument = doc;
  let listener: (change: unknown) => void = () => {};
  let current: CFDeployStatus = { job_id: "job", state: "idle", step: "" };
  const starts: string[] = []; const statuses: ServeStatusView[] = []; const tasks: Promise<unknown>[] = [];
  let verifyCalls = 0; let disconnectCalls = 0; let pairingCalls = 0;
  const teardownCalls: (string | undefined)[] = [];
  let reads = 0;
  let status: ServeStatusView = {
    transport_kind: "cf_oauth",
    host_id: "desk",
    host_name: "Desk",
    relay_url: "https://relay.example",
    has_host_token: true,
    connection_state: "connected",
    last_error: "",
    paired_count: 0,
    worker_name: "ws-remote-relay-1234abcd",
    has_staged_cf_worker: true,
    can_verify_only: false,
    ...initialStatus,
  };
  let onDisconnect: () => Promise<ServeStatusView> = async () => {
    status = { ...status, transport_kind: "local_only", relay_url: "", has_host_token: false, connection_state: "disconnected", can_verify_only: true, has_staged_cf_worker: true };
    current = { job_id: "job", state: "idle", step: "", worker_name: status.worker_name, worker_url: "https://ws-remote-relay-1234abcd.example.workers.dev", can_verify_only: true };
    return status;
  };
  let onTeardown: (accountId?: string) => Promise<ServeStatusView> = async () => {
    status = { ...status, transport_kind: "local_only", relay_url: "", has_host_token: false, connection_state: "disconnected", paired_count: 0, has_staged_cf_worker: false, can_verify_only: false };
    current = { job_id: "", state: "idle", step: "", can_verify_only: false };
    return status;
  };
  let accountStatus: AccountStatusResponse = { state: "none", account_id: "", relay_url: "", subjects: [], auth_lost: false, last_error: "", shared_deploy: { job_id: "", state: "idle", step: "" } };
  const api = {
    account: withAccount ? {
      status: async () => accountStatus,
      enrollments: async () => ({ enrollments: [] }),
      join: async () => accountStatus,
      sync: async () => accountStatus,
      startDeploy: async () => ({ job_id: "shared", state: "running" }),
    } : undefined,
    startCFDeploy: async (id: string) => { starts.push(id); },
    verifyPendingCFDeploy: async () => { verifyCalls++; return { job_id: "verify-job", state: "running" }; },
    disconnectRemote: async () => { disconnectCalls++; return onDisconnect(); },
    teardownCFWorker: async (accountId?: string) => { teardownCalls.push(accountId); return onTeardown(accountId); },
    cfDeployStatus: async () => current,
    serveStatus: async () => { reads++; return status; },
    listDevices: async () => ({ devices: [] }),
    listSessions: async () => ({ entries: [] }),
    createPairing: async () => { pairingCalls++; return { pair_uri: "ws-pair://v1?code=one-time", pwa_pair_url: pwaPairURL, qr_svg: "QR fixture", expires_at: new Date(Date.now() + 300_000).toISOString() }; },
  };
  let contacts: ContactSession[] = [];
  const bindings: string[] = [];
  const options = { localAdapter: { hostId: "desk", api, setSessionBinding: async (id: string, mode: ContactSession["binding_mode"]) => {
    bindings.push(mode); const next = { ...contacts.find(c => c.session_reply_id === id)!, binding_mode: mode };
    contacts = contacts.map(c => c.session_reply_id === id ? next : c); return next;
  } }, broker: {
    store: { listConversations: async () => [] },
    subscribe: (fn: typeof listener) => { listener = fn; return () => {}; },
    receive: async () => {}, listContacts: () => contacts,
  } } as unknown as MountOptions;
  const serve = createServe(root as unknown as HTMLElement, options, (text) => text,
    (task) => { tasks.push(task()); }, (value) => statuses.push(value));
  t.after(() => serve.destroy());
  const element = serve.element as unknown as NodeFixture;
  function find(selector: string, scope: NodeFixture = element) { const found = scope.querySelectorAll(selector)[0]; assert.ok(found, selector); return found; }
  function button(text: string, scope: NodeFixture = element) { const found = scope.querySelectorAll("button").find((btn) => btn.textContent === text); assert.ok(found, text); return found; }
  return { serve, doc, root, element, find, button, starts, statuses, teardownCalls, bindings,
    setAccount(next: Partial<AccountStatusResponse>) { accountStatus = { ...accountStatus, ...next }; },
    setContacts(next: ContactSession[]) { contacts = next; },
    reads: () => reads, verifyCalls: () => verifyCalls, disconnectCalls: () => disconnectCalls, pairingCalls: () => pairingCalls,
    setStatus(next: Partial<ServeStatusView>) { status = { ...status, ...next }; },
    setDeploy(next: CFDeployStatus) { current = next; },
    setOnDisconnect(fn: () => Promise<ServeStatusView>) { onDisconnect = fn; },
    setOnTeardown(fn: (accountId?: string) => Promise<ServeStatusView>) { onTeardown = fn; },
    async flush() { while (tasks.length) await tasks.shift(); },
    sharedProgress(value: SharedDeployView) { listener({ type: "adapter", hostId: "desk", event: { type: "cf_deploy_progress", ...value } }); },
    progress(value: CFDeployStatus) { current = value; listener({ type: "adapter", hostId: "desk", event: { type: "cf_deploy_progress", ...value } }); },
  };
}

test("OAuth offers HTTPS login and succeeded progress refreshes serve status", async (t) => {
  const f = serveFixture(t);
  f.progress({ job_id: "job", state: "running", step: "oauth", oauth_url: "https://dash.cloudflare.com/oauth?token=opaque" });
  assert.equal(f.find("a").hidden, false);
  assert.equal(f.find("a").href, "https://dash.cloudflare.com/oauth?token=opaque");
  assert.equal(f.button("로그인 URL 복사").hidden, false);
  assert.equal(f.button("취소").hidden, false);
  assert.equal(f.button("Cloudflare로 로그인 & 자동 연결").disabled, true);
  for (const oauth_url of ["javascript:alert(1)", "http://insecure.example", "invalid"]) {
    f.progress({ job_id: "job", state: "running", step: "oauth", oauth_url });
    assert.equal(f.find("a").hidden, true);
    assert.equal(f.button("로그인 URL 복사").hidden, true);
  }
  f.progress({ job_id: "job", state: "succeeded", step: "connect" });
  await f.flush();
  assert.equal(f.reads(), 1);
  assert.equal(f.statuses[0]?.relay_url, "https://relay.example");
  assert.equal(f.button("취소").hidden, true);
  assert.equal(f.button("Cloudflare로 로그인 & 자동 연결").disabled, false);
});

test("multiple_accounts_select retries deployment with selected account ID and removes stale choices", async (t) => {
  const f = serveFixture(t);
  f.progress({ job_id: "job", state: "failed", step: "preflight", error: {
    step: "preflight", code: "multiple_accounts_select", message: "", accounts: [{ id: "account-1", name: "Work" }, { id: "account-2", name: "Personal" }],
  } });
  assert.match(f.find(".rc-modal-error").textContent, /계정을 선택/);
  assert.equal(f.button("다시 시도").hidden, false);
  f.button("Personal").click(); await f.flush();
  assert.deepEqual(f.starts, ["account-2"]);
  f.progress({ job_id: "job", state: "running", step: "deploy" });
  assert.equal((f.serve.element as unknown as NodeFixture).querySelectorAll("button").some((btn) => btn.textContent === "Personal"), false);
});

for (const [code, guidance] of [
  ["missing_node_toolchain", "Node.js와 npx를 설치"],
  ["subdomain_required", "workers.dev 하위 도메인을 설정"],
  ["oauth_timeout", "로그인 시간이 만료"],
  ["deploy_failed", "계정 권한과 네트워크"],
  ["cancelled", "취소됨"],
] as const) {
  test(`deployment ${code} provides recovery guidance and retry`, (t) => {
    const f = serveFixture(t);
    f.progress({ job_id: "job", state: code === "cancelled" ? "cancelled" : "failed", step: "oauth", error: { code, step: "oauth", message: "diagnostic detail" } });
    assert.ok(f.find(".rc-modal-error").textContent.includes(guidance));
    assert.ok(f.find(".rc-modal-error").textContent.includes("diagnostic detail"));
    assert.equal(f.button("다시 시도").hidden, false);
    f.progress({ job_id: "job", state: "running", step: "preflight" });
    assert.equal(f.find(".rc-modal-error").textContent, "");
    assert.equal(f.button("다시 시도").hidden, true);
  });
}

test("pairing QR counts down five minutes then hides QR, URI and copy; reissue restores them", async (t) => {
  t.mock.timers.enable({ apis: ["Date", "setTimeout"], now: Date.parse("2026-12-01T00:00:00Z") });
  installParser(t, validQR);
  const f = serveFixture(t);
  await f.serve.refresh();
  f.serve.setVisible(true);
  f.button("QR 발급 / 재발급").click(); await f.flush();
  const qr = f.find(".rc-serve-qr"); const countdown = qr.parent!.querySelectorAll(".rc-badge")[0]!; const uri = f.find(".rc-serve-uri"); const copy = f.button("URI 복사");
  assert.equal(countdown.textContent, "05:00");
  assert.equal(qr.children.length, 1);
  assert.equal(uri.value, "ws-pair://v1?code=one-time");
  assert.deepEqual([qr.hidden, uri.hidden, copy.hidden], [false, false, false]);
  t.mock.timers.tick(299_000);
  assert.equal(countdown.textContent, "00:01");
  assert.equal(qr.hidden, false);
  t.mock.timers.tick(1000);
  assert.equal(countdown.textContent, "00:00");
  assert.deepEqual([qr.hidden, uri.hidden, copy.hidden], [true, true, true]);
  f.button("QR 발급 / 재발급").click(); await f.flush();
  assert.equal(countdown.textContent, "05:00");
  assert.equal(qr.children.length, 1);
  assert.deepEqual([qr.hidden, uri.hidden, copy.hidden], [false, false, false]);
});

test("OAuth links and copy stay hidden outside running OAuth even with a stale HTTPS URL", async (t) => {
  const f = serveFixture(t);
  const oauth_url = "https://dash.cloudflare.com/oauth?token=stale";
  const statuses: CFDeployStatus[] = [
    ...(["preflight", "deploy", "secret", "verify", "connect", ""] as const).map((step) => ({
      job_id: "job", state: "running" as const, step, oauth_url,
    })),
    ...(["idle", "failed", "cancelled", "succeeded"] as const).map((state) => ({
      job_id: "job", state, step: "oauth" as const, oauth_url,
    })),
  ];
  for (const status of statuses) {
    f.progress({ job_id: "job", state: "running", step: "oauth", oauth_url });
    assert.equal(f.find("a").hidden, false);
    assert.equal(f.button("로그인 URL 복사").hidden, false);
    f.progress(status);
    assert.equal(f.find("a").hidden, true, status.state + "/" + status.step + " link");
    assert.equal(f.button("로그인 URL 복사").hidden, true, status.state + "/" + status.step + " copy");
  }
  await f.flush();
});

test("QR issuance stays disabled with inline hint until relay is configured with URL and host token", async (t) => {
  const cases: [string, Partial<ServeStatusView>][] = [
    ["local_only", { transport_kind: "local_only", relay_url: "", has_host_token: false }],
    ["missing relay_url", { transport_kind: "cf_oauth", relay_url: "", has_host_token: true }],
    ["missing host token", { transport_kind: "direct_relay_ws", relay_url: "https://relay.example", has_host_token: false }],
  ];
  for (const [label, unconfigured] of cases) {
    const f = serveFixture(t, unconfigured);
    assert.equal(f.button("QR 발급 / 재발급").disabled, true, `${label}: initial`);
    assert.equal(f.find(".rc-serve-hint").hidden, false, `${label}: initial hint`);
    await f.serve.refresh();
    assert.equal(f.button("QR 발급 / 재발급").disabled, true, `${label}: after refresh`);
    assert.equal(f.find(".rc-serve-hint").hidden, false, `${label}: hint visible`);
    assert.equal(f.find(".rc-serve-hint").textContent, "먼저 Cloudflare 자동 연결 또는 직접 연결을 완료하세요");
    f.button("QR 발급 / 재발급").click(); await f.flush();
    assert.equal(f.pairingCalls(), 0, `${label}: disabled click must not invoke createPairing`);
  }
  const f = serveFixture(t, { transport_kind: "local_only", relay_url: "", has_host_token: false });
  await f.serve.refresh();
  assert.equal(f.button("QR 발급 / 재발급").disabled, true);
  f.setStatus({ transport_kind: "cf_oauth", relay_url: "https://relay.example", has_host_token: true });
  await f.serve.refresh();
  assert.equal(f.button("QR 발급 / 재발급").disabled, false);
  assert.equal(f.find(".rc-serve-hint").hidden, true);
});

test("worker_url and last_probe_detail render safely and can_verify_only offers verify-only retry alongside full redeploy", async (t) => {
  const f = serveFixture(t, { transport_kind: "local_only", relay_url: "", has_host_token: false, can_verify_only: false, has_staged_cf_worker: false });
  f.progress({
    job_id: "job",
    state: "failed",
    step: "verify",
    worker_name: "ws-remote-relay-1234abcd",
    worker_url: "https://ws-remote-relay-1234abcd.example.workers.dev",
    can_verify_only: true,
    last_probe_detail: "DNS lookup failed; waiting for workers.dev propagation",
    error: { step: "verify", code: "deploy_failed", message: "Relay verification failed" },
  });
  const urlWrap = f.find(".rc-serve-worker-url");
  const urlLink = f.find(".rc-serve-worker-link");
  assert.equal(urlWrap.hidden, false);
  assert.equal(urlLink.href, "https://ws-remote-relay-1234abcd.example.workers.dev/");
  assert.equal(urlLink.textContent, "https://ws-remote-relay-1234abcd.example.workers.dev");
  assert.equal(f.find(".rc-serve-probe-detail").hidden, false);
  assert.equal(f.find(".rc-serve-probe-detail").textContent, "DNS lookup failed; waiting for workers.dev propagation");
  assert.equal(f.button("검증·연결만 다시 시도").hidden, false);
  assert.equal(f.button("전체 재배포").hidden, false);
  assert.equal(f.button("다시 시도").hidden, true);
  f.button("검증·연결만 다시 시도").click(); await f.flush();
  assert.equal(f.verifyCalls(), 1);
  f.button("전체 재배포").click(); await f.flush();
  assert.deepEqual(f.starts, [""]);
  // Unsafe worker URLs remain hidden.
  f.progress({ job_id: "job", state: "failed", step: "verify", worker_url: "javascript:alert(1)", can_verify_only: true });
  assert.equal(urlWrap.hidden, true);
  // Succeeded clears can_verify_only and probe detail.
  f.setStatus({ transport_kind: "cf_oauth", relay_url: "https://ws-remote-relay-1234abcd.example.workers.dev", has_host_token: true, can_verify_only: false });
  f.progress({ job_id: "job", state: "succeeded", step: "connect", last_probe_detail: "stale detail" });
  await f.flush();
  assert.equal(f.button("검증·연결만 다시 시도").hidden, true);
  assert.equal(f.button("전체 재배포").hidden, true);
  assert.equal(f.find(".rc-serve-probe-detail").hidden, true);
});

test("disconnect keeps Worker, clears active QR, and surfaces one-click verify-only reconnect", async (t) => {
  installParser(t, validQR);
  const f = serveFixture(t);
  await f.serve.refresh();
  f.serve.setVisible(true);
  assert.equal(f.button("원격 연결 끊기 (Worker 유지)").hidden, false);
  assert.equal(f.button("원격 연결 끊기 (Worker 유지)").disabled, false);
  f.button("QR 발급 / 재발급").click(); await f.flush();
  assert.equal(f.find(".rc-serve-qr").hidden, false);
  // Disabled while deploy is running.
  f.progress({ job_id: "job", state: "running", step: "verify" });
  assert.equal(f.button("원격 연결 끊기 (Worker 유지)").disabled, true);
  assert.equal(f.button("Cloudflare Worker 삭제").disabled, true);
  f.progress({ job_id: "job", state: "idle", step: "" });
  assert.equal(f.button("원격 연결 끊기 (Worker 유지)").disabled, false);
  f.button("원격 연결 끊기 (Worker 유지)").click(); await f.flush();
  assert.equal(f.disconnectCalls(), 1);
  assert.equal(f.statuses.at(-1)?.transport_kind, "local_only");
  assert.equal(f.find(".rc-serve-qr").hidden, true);
  assert.equal(f.find(".rc-serve-uri").hidden, true);
  assert.equal(f.button("원격 연결 끊기 (Worker 유지)").hidden, true);
  assert.equal(f.button("QR 발급 / 재발급").disabled, true);
  assert.equal(f.find(".rc-serve-hint").hidden, false);
  assert.equal(f.button("검증·연결만 다시 시도").hidden, false);
  assert.equal(f.button("Cloudflare Worker 삭제").hidden, false);
});

test("Cloudflare Worker teardown modal confirms, handles auth/failure/multi-account retry, and refreshes on success", async (t) => {
  installParser(t, validQR);
  const f = serveFixture(t);
  await f.serve.refresh();
  f.serve.setVisible(true);
  f.button("QR 발급 / 재발급").click(); await f.flush();
  assert.equal(f.find(".rc-serve-qr").hidden, false);

  // Open modal and dismiss with Escape without calling API.
  f.button("Cloudflare Worker 삭제").click();
  let dialog = f.find(".rc-modal-card", f.root);
  assert.equal(dialog.getAttribute("role"), "dialog");
  assert.equal(dialog.getAttribute("aria-modal"), "true");
  assert.equal(f.find(".rc-serve-worker-pill", dialog).textContent, "ws-remote-relay-1234abcd");
  assert.match(f.find(".rc-modal-notice", dialog).textContent, /에이전트 세션 기록은 그대로 유지/);
  dialog.dispatchEvent(Object.assign(new Event("keydown"), { key: "Escape" }));
  assert.equal(f.root.querySelectorAll(".rc-modal-backdrop").length, 0);
  assert.deepEqual(f.teardownCalls, []);

  // Reopen and verify auth_required + teardown_failed stay open with localized error.
  f.button("Cloudflare Worker 삭제").click();
  dialog = f.find(".rc-modal-card", f.root);
  f.setOnTeardown(async () => { throw new RemoteRequestError(401, "auth_required", { serverMessage: "Cloudflare authentication is required" }); });
  f.button("Worker 삭제 확인", dialog).click(); await f.flush();
  assert.equal(f.root.querySelectorAll(".rc-modal-backdrop").length, 1);
  assert.equal(f.find(".rc-modal-error", dialog).textContent, "Cloudflare 인증이 필요합니다. 먼저 로그인한 뒤 다시 시도하세요");

  f.setOnTeardown(async () => { throw new RemoteRequestError(502, "teardown_failed"); });
  f.button("Worker 삭제 확인", dialog).click(); await f.flush();
  assert.equal(f.root.querySelectorAll(".rc-modal-backdrop").length, 1);
  assert.equal(f.find(".rc-modal-error", dialog).textContent, "Cloudflare Worker 삭제에 실패했습니다. 잠시 후 다시 시도하세요");

  // multiple_accounts_select renders account buttons inside the modal and retries with account_id.
  f.setOnTeardown(async (accountId) => {
    if (!accountId) {
      throw new RemoteRequestError(409, "multiple_accounts_select", {
        serverMessage: "select a Cloudflare account",
        accounts: [{ id: "acc-1", name: "Work" }, { id: "acc-2", name: "Personal" }],
      });
    }
    const next: ServeStatusView = {
      transport_kind: "local_only", host_id: "desk", host_name: "Desk", relay_url: "", has_host_token: false,
      connection_state: "disconnected", last_error: "", paired_count: 0, worker_name: "", has_staged_cf_worker: false, can_verify_only: false,
    };
    f.setStatus(next);
    f.setDeploy({ job_id: "", state: "idle", step: "", can_verify_only: false });
    return next;
  });
  const readsBefore = f.reads();
  f.button("Worker 삭제 확인", dialog).click(); await f.flush();
  assert.equal(f.root.querySelectorAll(".rc-modal-backdrop").length, 1);
  assert.equal(f.find(".rc-modal-error", dialog).textContent, "Worker가 속한 Cloudflare 계정을 선택하세요");
  f.button("Personal", dialog).click(); await f.flush();
  assert.deepEqual(f.teardownCalls, [undefined, undefined, undefined, "acc-2"]);
  assert.equal(f.root.querySelectorAll(".rc-modal-backdrop").length, 0);
  assert.equal(f.find(".rc-serve-qr").hidden, true);
  assert.equal(f.button("Cloudflare Worker 삭제").hidden, true);
  assert.equal(f.button("원격 연결 끊기 (Worker 유지)").hidden, true);
  assert.equal(f.button("QR 발급 / 재발급").disabled, true);
  assert.ok(f.reads() > readsBefore, "teardown success must refresh serve status and devices");
});

test("Scan-to-Open is the primary copy URI while legacy copy expires alongside it", async (t) => {
  t.mock.timers.enable({ apis: ["Date", "setTimeout"], now: Date.parse("2026-12-01T00:00:00Z") });
  installParser(t, validQR);
  const pwa = "https://pwa.example/remote/#pair=opaque";
  const f = serveFixture(t, {}, pwa);
  const copied: string[] = [];
  Object.assign(f.doc, { defaultView: { navigator: { clipboard: { writeText: async (value: string) => { copied.push(value); } } } } });
  await f.serve.refresh(); f.serve.setVisible(true);
  f.button("QR 발급 / 재발급").click(); await f.flush();
  assert.equal(f.find(".rc-serve-uri").value, pwa);
  f.button("URI 복사").click(); await f.flush();
  f.button("레거시 URI 복사").click(); await f.flush();
  assert.deepEqual(copied, [pwa, "ws-pair://v1?code=one-time"]);
  t.mock.timers.tick(300_000);
  assert.equal(f.button("URI 복사").hidden, true);
  assert.equal(f.button("레거시 URI 복사").hidden, true);
});

function contact(id: string, extra: Partial<ContactSession> = {}): ContactSession {
  return { host_id: "desk", session_reply_id: id, session_label: "Agent", dir_name: "Repo", branch_name: "main",
    harness: "codex", hosted: true, binding_mode: "unbound", delivery_mode: "auto-wake", turn_state: "idle",
    status: "active", updated_at: "", ...extra };
}
test("exposure grouping falls back for legacy metadata and sorts keys, roots and sessions deterministically", () => {
  const entries = [contact("b"), contact("a"), contact("z", { workspace_key: "other", workspace_name: "Alpha" }),
    contact("c", { worktree_key: "linked", branch_name: "aaa" }),
    contact("d", { worktree_key: "root", branch_name: "zzz", is_root: true })];
  const groups = exposureGroups(entries);
  assert.deepEqual(groups.map(g => g.name), ["Alpha", "Repo"]);
  assert.deepEqual(groups[1]!.worktrees.map(w => w.name), ["zzz", "aaa", "main"]);
  assert.deepEqual(groups[1]!.worktrees[2]!.entries.map(c => c.session_reply_id), ["a", "b"]);
  assert.deepEqual(exposureGroups([...entries].reverse()), groups);
});
test("single worktree keeps compact rows, toggles and collapse through refresh; multi tree adds branch level", async (t) => {
  const f = serveFixture(t);
  const side = f.serve.sidebarElement as unknown as NodeFixture;
  const all = (css: string) => side.querySelectorAll(css);
  f.setContacts([contact("a"), contact("b", { binding_mode: "remote_bound" }), contact("stopped", { turn_state: "stopped" })]);
  f.serve.updateSessions();
  assert.equal(all(".rc-serve-workspace").length, 1);
  assert.equal(all(".rc-serve-worktree").length, 0);
  assert.equal(all(".rc-serve-session").length, 2);
  assert.equal(all(".rc-serve-count")[0]!.textContent, "1/2");
  assert.equal(all(".rc-serve-meta").length, 0);
  const row = all(".rc-serve-session")[0]!;
  const header = all(".rc-serve-workspace-header")[0]!;
  header.click();
  assert.equal(all(".rc-serve-workspace-children")[0]!.hidden, true);
  f.setContacts([contact("a"), contact("b")]); f.serve.updateSessions();
  assert.equal(all(".rc-serve-session")[0], row);
  assert.equal(header.getAttribute("aria-expanded"), "false");
  const toggle = row.querySelectorAll("input")[0]! as NodeFixture & { checked: boolean };
  toggle.checked = true; toggle.dispatchEvent(new Event("change")); await f.flush();
  assert.deepEqual(f.bindings, ["remote_bound"]);
  f.serve.updateSessions();
  assert.equal(all(".rc-serve-count")[0]!.textContent, "1/2");
  f.setContacts([contact("a", { is_root: true }), contact("linked", { branch_name: "feature" })]);
  f.serve.updateSessions();
  assert.equal(all(".rc-serve-worktree").length, 2);
  assert.match(all(".rc-serve-group-title")[1]!.textContent, /main · 루트/);
  all(".rc-serve-worktree-header")[0]!.click();
  f.setContacts([contact("a", { is_root: true }), contact("linked", { branch_name: "feature", binding_mode: "remote_bound" })]);
  f.serve.updateSessions();
  assert.equal(all(".rc-serve-worktree-children")[0]!.hidden, true);
  f.setContacts([contact("folder", { is_plain_folder: true })]); f.serve.updateSessions();
  assert.equal(all(".rc-serve-worktree").length, 0);
  assert.equal(all(".rc-serve-group-title")[0]!.textContent, "▱ Repo");
});

test("workspace key and worktree directory break display-name ties independently of input order", () => {
  const entries = [
    contact("1", { workspace_key: "z", workspace_name: "Same" }),
    contact("2", { workspace_key: "a", workspace_name: "Same", dir_name: "Zdir", worktree_key: "a" }),
    contact("3", { workspace_key: "a", workspace_name: "Same", dir_name: "Adir", worktree_key: "z" }),
  ];
  const groups = exposureGroups(entries);
  assert.deepEqual(groups.map(g => g.key), ["a", "z"]);
  assert.deepEqual(groups[0]!.worktrees.map(w => w.dir), ["Adir", "Zdir"]);
  assert.deepEqual(exposureGroups([...entries].reverse()), groups);
});


test("worktree representative prefers branch metadata over a first-sorted subfolder session", (t) => {
  const members = [
    contact("a", { workspace_key: "repo", workspace_name: "Repo", worktree_key: "linked", dir_name: "src", branch_name: "" }),
    contact("b", { workspace_key: "repo", workspace_name: "Repo", worktree_key: "linked", dir_name: "Linked", branch_name: "feature" }),
  ];
  const group = exposureGroups(members)[0]!;
  assert.equal(group.worktrees[0]!.name, "feature");
  assert.equal(group.worktrees[0]!.dir, "Linked");
  assert.deepEqual(exposureGroups([...members].reverse()), [group]);
  const f = serveFixture(t);
  const side = f.serve.sidebarElement as unknown as NodeFixture;
  f.setContacts(members); f.serve.updateSessions();
  assert.equal(side.querySelectorAll(".rc-serve-group-title")[0]!.textContent, "▣ Repo · feature");
  f.setContacts([...members, contact("root", { workspace_key: "repo", workspace_name: "Repo", worktree_key: "root", is_root: true })]);
  f.serve.updateSessions();
  assert.equal(side.querySelectorAll(".rc-serve-group-title")[2]!.textContent, "⎇ feature");
});

test("conflicting representative metadata resolves by values before session IDs", () => {
  const members = [
    contact("a", { workspace_key: "repo", workspace_name: "", worktree_key: "linked", dir_name: "Zdir", branch_name: "zulu" }),
    contact("b", { workspace_key: "repo", workspace_name: "Repo", worktree_key: "linked", dir_name: "Zdir", branch_name: "feature" }),
    contact("c", { workspace_key: "repo", workspace_name: "Repo", worktree_key: "linked", dir_name: "Adir", branch_name: "feature", is_root: true }),
  ];
  const group = exposureGroups(members)[0]!;
  assert.equal(group.name, "Repo");
  assert.equal(group.worktrees[0]!.name, "feature");
  assert.equal(group.worktrees[0]!.dir, "Adir");
  assert.equal(group.worktrees[0]!.root, true);
  assert.deepEqual(exposureGroups(members.map((c, i) => ({ ...c, session_reply_id: String(9 - i) }))).map(g => ({
    name: g.name, trees: g.worktrees.map(w => ({ name: w.name, dir: w.dir, root: w.root })),
  })), [{ name: "Repo", trees: [{ name: "feature", dir: "Adir", root: true }] }]);
});

test("remote-wakeable stopped sessions remain exposed while ordinary stopped sessions are omitted", (t) => {
  const f = serveFixture(t);
  f.setContacts([
    contact("wake", { status: "stopped", turn_state: "stopped", remote_wakeable: true }),
    contact("ordinary", { status: "stopped" }),
    contact("explicit-false", { turn_state: "stopped", remote_wakeable: false }),
    contact("delivery-stopped", { delivery_mode: "stopped" }),
  ]);
  f.serve.updateSessions();
  const side = f.serve.sidebarElement as unknown as NodeFixture;
  assert.equal(side.querySelectorAll(".rc-serve-session").length, 1);
  const toggle = side.querySelectorAll("input")[0]! as NodeFixture & { checked: boolean };
  assert.equal(toggle.disabled, false);
});


test("group picker allows wakeable stopped sessions and keeps host, membership and eligibility filters", (t) => {
  const root = node("div"); root.ownerDocument = documentFixture();
  const contacts = [
    contact("wake", { remote_wakeable: true, status: "stopped", turn_state: "stopped" }),
    contact("active"),
    contact("ordinary", { status: "stopped" }),
    contact("false", { remote_wakeable: false, delivery_mode: "stopped" }),
    contact("ineligible", { remote_wakeable: true, delivery_mode: "ineligible" }),
    contact("existing", { remote_wakeable: true, status: "stopped" }),
    contact("remote-wake", { host_id: "remote", remote_wakeable: true, status: "stopped", binding_mode: "remote_bound" }),
    contact("remote-unbound", { host_id: "remote", remote_wakeable: true, status: "stopped" }),
    contact("unpaired", { host_id: "unpaired", remote_wakeable: true, status: "stopped", binding_mode: "remote_bound" }),
  ].map(c => ({ ...c, session_label: c.session_reply_id }));
  const options = { broker: {
    listHosts: () => [
      { host_id: "desk", is_local: true, status: "local" },
      { host_id: "remote", host_name: "Remote", status: "paired" },
      { host_id: "unpaired", status: "unpaired" },
    ],
    listContacts: () => contacts,
    getConversation: () => ({ members: [{ host_id: "desk", session_reply_id: "existing" }] }),
  } } as unknown as MountOptions;
  const modals = createModals(root as unknown as HTMLElement, options, "desktop", text => text, () => {});
  t.after(() => modals.close());
  modals.picker("group");
  assert.deepEqual(root.querySelectorAll(".rc-ab-label").map(n => n.textContent), ["wake", "active", "remote-wake"]);
});

for (const activation of ["deploy", "join", "sync"]) {
  test(`account ${activation} activation refreshes pairing without manual refresh`, async (t) => {
    const f = serveFixture(t, { transport_kind: "local_only", has_host_token: false, relay_url: "", connection_state: "disconnected" }, undefined, true);
    if (activation === "sync") f.setAccount({ state: "enrolling" });
    await f.serve.refresh(); await f.flush();
    assert.equal(f.button("QR 발급 / 재발급").disabled, true);
    f.setStatus({ transport_kind: "direct_relay_ws", has_host_token: true, relay_url: "https://shared.example", connection_state: "connected" });
    f.setAccount({ state: "member", relay_url: "https://shared.example" });
    if (activation === "deploy") {
      f.sharedProgress({ job_id: "shared", state: "succeeded", step: "bootstrap" });
    } else if (activation === "join") {
      const url = f.element.querySelectorAll("input").find(n => n.attributes["aria-label"] === "릴레이 URL")!;
      url.value = "https://shared.example"; url.dispatchEvent(new Event("input"));
      f.button("계정에 참여 (v2)").click();
    } else f.button("상태 새로고침").click();
    await f.flush();
    assert.equal(f.button("QR 발급 / 재발급").disabled, false);
    assert.equal(f.statuses.at(-1)!.connection_state, "connected");
    assert.equal(f.button("원격 연결 끊기 (Worker 유지)").hidden, true);
    assert.equal(f.button("Cloudflare로 로그인 & 자동 연결").disabled, true);
  });
}

test("enrollment hides legacy controls and a stale Disconnect refusal explains Leave", async (t) => {
  const f = serveFixture(t, {}, undefined, true);
  await f.serve.refresh(); await f.flush();
  f.setOnDisconnect(async () => { throw new RemoteRequestError(409, "account_member"); });
  f.button("원격 연결 끊기 (Worker 유지)").click(); await f.flush();
  assert.ok(f.element.querySelectorAll(".rc-modal-error").some(n => /계정.*나가기/.test(n.textContent)));
  f.setAccount({ state: "enrolling" }); await f.serve.refresh(); await f.flush();
  assert.equal(f.button("Cloudflare로 로그인 & 자동 연결").parent!.hidden, true);
  assert.equal(f.button("원격 연결 끊기 (Worker 유지)").hidden, true);
});
