import assert from "node:assert/strict";
import test from "node:test";
import type { TestContext } from "node:test";
import { createServe, safePairingSVG } from "./ui-serve.ts";
import type { CFDeployStatus, MountOptions, ServeStatusView } from "./types.ts";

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

function serveFixture(t: TestContext) {
  const doc = documentFixture();
  const root = node("div"); root.ownerDocument = doc;
  let listener: (change: unknown) => void = () => {};
  let current: CFDeployStatus = { job_id: "job", state: "idle", step: "" };
  const starts: string[] = []; const statuses: ServeStatusView[] = []; const tasks: Promise<unknown>[] = [];
  let reads = 0;
  const status = { host_id: "desk", host_name: "Desk", relay_url: "https://relay.example" } as ServeStatusView;
  const api = {
    startCFDeploy: async (id: string) => { starts.push(id); },
    cfDeployStatus: async () => current,
    serveStatus: async () => { reads++; return status; },
    listDevices: async () => ({ devices: [] }),
    listSessions: async () => ({ entries: [] }),
    createPairing: async () => ({ pair_uri: "ws-pair://v1?code=one-time", qr_svg: "QR fixture", expires_at: new Date(Date.now() + 300_000).toISOString() }),
  };
  const options = { localAdapter: { hostId: "desk", api }, broker: {
    subscribe: (fn: typeof listener) => { listener = fn; return () => {}; },
    receive: async () => {}, listContacts: () => [],
  } } as unknown as MountOptions;
  const serve = createServe(root as unknown as HTMLElement, options, (text) => text,
    (task) => { tasks.push(task()); }, (value) => statuses.push(value));
  t.after(() => serve.destroy());
  const element = serve.element as unknown as NodeFixture;
  function find(selector: string) { const found = element.querySelectorAll(selector)[0]; assert.ok(found, selector); return found; }
  function button(text: string) { const found = element.querySelectorAll("button").find((btn) => btn.textContent === text); assert.ok(found, text); return found; }
  return { serve, find, button, starts, statuses, reads: () => reads,
    async flush() { while (tasks.length) await tasks.shift(); },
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
