import test from "node:test";
import assert from "node:assert/strict";
import {
  CLAUDE_IMPORT_OPEN_EVENT,
  mount,
} from "./claude-import-picker.ts";
import type {
  ClaudeImportLaunchSpec,
  ClaudeImportOpenDetail,
  TimerLike,
} from "./claude-import-picker-model.ts";

class FakeElement {
  tagName: string;
  className = "";
  id = "";
  type = "";
  value = "";
  placeholder = "";
  title = "";
  autocomplete = "";
  spellcheck = false;
  hidden = false;
  disabled = false;
  style: Record<string, string> = {};
  parentNode: FakeElement | null = null;
  childNodes: FakeElement[] = [];
  attrs = new Map<string, string>();
  listeners = new Map<string, Set<(ev: unknown) => void>>();
  private _text = "";
  private _doc: FakeDocument;

  constructor(doc: FakeDocument, tag: string) {
    this._doc = doc;
    this.tagName = tag.toUpperCase();
  }

  get firstChild(): FakeElement | null {
    return this.childNodes[0] ?? null;
  }

  get isConnected(): boolean {
    let cur: FakeElement | null = this;
    while (cur) {
      if (cur === this._doc.body) {
        return true;
      }
      cur = cur.parentNode;
    }
    return false;
  }

  get textContent(): string {
    if (this.childNodes.length === 0) {
      return this._text;
    }
    return this.childNodes.map((c) => c.textContent).join("");
  }

  set textContent(v: string) {
    this.childNodes = [];
    this._text = String(v ?? "");
  }

  appendChild<T extends FakeElement>(child: T): T {
    child.parentNode = this;
    this.childNodes.push(child);
    return child;
  }

  removeChild<T extends FakeElement>(child: T): T {
    const idx = this.childNodes.indexOf(child);
    if (idx >= 0) {
      this.childNodes.splice(idx, 1);
      child.parentNode = null;
    }
    return child;
  }

  setAttribute(k: string, v: string): void {
    this.attrs.set(k, String(v));
  }

  getAttribute(k: string): string | null {
    return this.attrs.has(k) ? (this.attrs.get(k) ?? null) : null;
  }

  addEventListener(type: string, fn: (ev: unknown) => void): void {
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(fn);
  }

  removeEventListener(type: string, fn: (ev: unknown) => void): void {
    this.listeners.get(type)?.delete(fn);
  }

  dispatchEvent(ev: { type: string; target?: unknown; [k: string]: unknown }): boolean {
    if (!("target" in ev) || ev.target === undefined) {
      ev.target = this;
    }
    const set = this.listeners.get(ev.type);
    if (set) {
      for (const fn of [...set]) {
        fn(ev);
      }
    }
    return true;
  }

  click(): void {
    if (this.disabled) {
      return;
    }
    this.dispatchEvent({ type: "click", target: this });
  }

  focus(): void {
    this._doc.activeElement = this;
  }

  querySelectorAll(selector: string): FakeElement[] {
    const out: FakeElement[] = [];
    const matchers = selector.split(",").map((s) => s.trim());
    const matches = (node: FakeElement): boolean => {
      for (const m of matchers) {
        if (m === "button" && node.tagName === "BUTTON") return true;
        if (m === "input" && node.tagName === "INPUT") return true;
        if (m === "[tabindex]" && node.attrs.has("tabindex")) return true;
        const attr = /^\[(data-testid|data-state)="([^"]+)"\]$/.exec(m);
        if (attr && node.getAttribute(attr[1]!) === attr[2]) return true;
      }
      return false;
    };
    const walk = (node: FakeElement): void => {
      for (const child of node.childNodes) {
        if (matches(child)) {
          out.push(child);
        }
        walk(child);
      }
    };
    walk(this);
    return out;
  }

  querySelector(selector: string): FakeElement | null {
    return this.querySelectorAll(selector)[0] ?? null;
  }
}

class FakeDocument {
  body: FakeElement;
  hidden = false;
  activeElement: FakeElement | null = null;
  listeners = new Map<string, Set<(ev: unknown) => void>>();
  defaultView: { wsT: (k: string, ...a: Array<string | number>) => string; location: { assign: (u: string) => void } };

  constructor(onNavigate: (u: string) => void = () => {}) {
    this.body = new FakeElement(this, "body");
    this.defaultView = {
      wsT: (k, ...a) => (a.length ? `${k}|${a.join(",")}` : k),
      location: { assign: onNavigate },
    };
  }

  createElement(tag: string): FakeElement {
    return new FakeElement(this, tag);
  }

  addEventListener(type: string, fn: (ev: unknown) => void): void {
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(fn);
  }

  removeEventListener(type: string, fn: (ev: unknown) => void): void {
    this.listeners.get(type)?.delete(fn);
  }

  dispatchEvent(ev: { type: string; detail?: unknown }): boolean {
    const set = this.listeners.get(ev.type);
    if (set) {
      for (const fn of [...set]) {
        fn(ev);
      }
    }
    return true;
  }
}

interface FakeTimers extends TimerLike {
  flushAll(): void;
  count(): number;
  delays: number[];
}

function makeFakeTimers(): FakeTimers {
  let nextId = 1;
  const tasks = new Map<number, () => void>();
  const delays: number[] = [];
  return {
    delays,
    setTimeout(fn: () => void, ms: number) {
      delays.push(ms);
      const id = nextId++;
      tasks.set(id, fn);
      return id;
    },
    clearTimeout(id: unknown) {
      tasks.delete(id as number);
    },
    flushAll() {
      const entries = [...tasks.entries()];
      tasks.clear();
      for (const [, fn] of entries) {
        fn();
      }
    },
    count() {
      return tasks.size;
    },
  };
}

function jsonResp(status: number, body: unknown): Response {
  const text = typeof body === "string" ? body : JSON.stringify(body);
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => text,
  } as unknown as Response;
}

async function flushMicrotasks(): Promise<void> {
  for (let i = 0; i < 12; i++) {
    await Promise.resolve();
  }
}

const baseLaunch: ClaudeImportLaunchSpec = {
  root: "/work/app",
  harness: "codex",
  provider: "openai",
  model: "gpt-5",
  effort: "high",
  label: "Imported",
  permission_level: "workdir-write",
  permission_full_ack: false,
  approval_strategy: "native_auto",
  permission_mode: "",
  isolation: false,
  whiteboard_first: true,
  conversation_history: false,
  dashboard_control: false,
  tier_bundle: "",
};

function makeDetail(overrides: Partial<ClaudeImportOpenDetail> = {}): ClaudeImportOpenDetail {
  return {
    root: "/work/app",
    launch: { ...baseLaunch },
    targetLabel: "Codex · gpt-5 · high",
    ...overrides,
  };
}

test("picker opens on custom event, loads paginated list, debounces search, and aborts stale preview fetches", async () => {
  const doc = new FakeDocument();
  const timers = makeFakeTimers();
  const calls: Array<{ url: string; method: string; signal?: AbortSignal | null }> = [];
  let previewResolvers: Array<(resp: Response) => void> = [];

  const mockFetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    calls.push({ url, method, signal: init?.signal });
    if (url.startsWith("/api/claude-import/sessions")) {
      const parsed = new URL(url, "http://localhost");
      const page = Number(parsed.searchParams.get("page") ?? "1");
      const q = parsed.searchParams.get("q") ?? "";
      return jsonResp(200, {
        workspace: "/work/app",
        source_dirs: ["/home/u/.claude/projects/-work-app"],
        total: q ? 1 : 10,
        page,
        page_size: 8,
        items: [
          {
            session_id: "abcdef1234567890",
            file_path: `/home/u/p${page}-a.jsonl`,
            first_prompt: "",
            updated_at: "2026-12-13T11:55:00Z",
            size_bytes: 6 * 1024 * 1024,
            large_transcript: true,
            cwd: "/work/app",
          },
          {
            session_id: "9988776655443322",
            file_path: `/home/u/p${page}-b.jsonl`,
            first_prompt: "Refactor auth middleware",
            updated_at: "2026-12-13T11:00:00Z",
            size_bytes: 2048,
            large_transcript: false,
            cwd: "/work/app",
          },
        ],
      });
    }
    if (url.startsWith("/api/claude-import/preview")) {
      return await new Promise<Response>((resolve, reject) => {
        init?.signal?.addEventListener("abort", () => {
          const err = new Error("aborted");
          err.name = "AbortError";
          reject(err);
        });
        previewResolvers.push(resolve);
      });
    }
    return jsonResp(404, "not found");
  }) as typeof fetch;

  const handle = mount(doc as unknown as Document, {
    fetch: mockFetch,
    timers,
    now: () => Date.parse("2026-12-13T12:00:00Z"),
  });

  doc.dispatchEvent({ type: CLAUDE_IMPORT_OPEN_EVENT, detail: makeDetail() });
  await flushMicrotasks();

  const scrim = doc.body.querySelector('[data-testid="claude-import-scrim"]')!;
  assert.equal(scrim.hidden, false);

  const rows = doc.body.querySelectorAll('[data-testid="claude-import-row"]');
  assert.equal(rows.length, 2);
  assert.match(rows[0]!.textContent, /js\.claude_import\.prompt_empty/);
  assert.match(rows[0]!.textContent, /abcdef12/);
  assert.ok(rows[0]!.querySelector('[data-testid="claude-import-large-badge"]'));
  assert.equal(rows[1]!.querySelector('[data-testid="claude-import-large-badge"]'), null);

  const pagerInfo = doc.body.querySelector('[data-testid="claude-import-pager-info"]')!;
  assert.equal(pagerInfo.textContent, "js.claude_import.pager_info|1,2");

  // Rapidly switch row 0 -> row 1: first preview request is aborted.
  rows[0]!.click();
  rows[1]!.click();
  const previewCalls = calls.filter((c) => c.url.startsWith("/api/claude-import/preview"));
  assert.equal(previewCalls.length, 2);
  assert.equal(previewCalls[0]!.signal?.aborted, true);
  assert.equal(previewCalls[1]!.signal?.aborted, false);

  previewResolvers[1]!(
    jsonResp(200, {
      session_id: "9988776655443322",
      file_path: "/home/u/p1-b.jsonl",
      size_bytes: 2048,
      preview_bytes: 2048,
      truncated_head: true,
      turns: [
        { role: "user", text: "Refactor auth middleware" },
        { role: "assistant", text: "Let us inspect the routes." },
      ],
    }),
  );
  await flushMicrotasks();

  assert.ok(doc.body.querySelector('[data-testid="claude-import-preview-truncated"]'));
  const turns = doc.body.querySelector('[data-testid="claude-import-preview-turns"]')!;
  assert.match(turns.textContent, /Refactor auth middleware/);
  assert.match(turns.textContent, /Let us inspect the routes\./);

  // Debounced search coalesces multiple inputs and resets to page 1.
  const search = doc.body.querySelector('[data-testid="claude-import-search"]')!;
  search.value = "a";
  search.dispatchEvent({ type: "input" });
  search.value = "auth";
  search.dispatchEvent({ type: "input" });
  assert.equal(timers.count(), 1);
  timers.flushAll();
  await flushMicrotasks();

  const lastListCall = calls.filter((c) => c.url.startsWith("/api/claude-import/sessions")).at(-1)!;
  assert.match(lastListCall.url, /q=auth/);
  assert.match(lastListCall.url, /page=1/);

  handle.destroy();
});

test("empty-match expands manual input, validates entries, surfaces POST errors, and completes job with visibility pause", async () => {
  const doc = new FakeDocument();
  const timers = makeFakeTimers();
  let openedUrl = "";
  let openedId = "";
  let postAttempt = 0;
  let pollAttempt = 0;
  const postBodies: Array<Record<string, unknown>> = [];

  const mockFetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    if (url.startsWith("/api/claude-import/sessions")) {
      return jsonResp(200, {
        workspace: "/work/app",
        source_dirs: [],
        total: 0,
        page: 1,
        page_size: 8,
        items: [],
      });
    }
    if (url.startsWith("/api/claude-import/preview")) {
      return jsonResp(200, {
        session_id: "manual_session_01",
        file_path: "/tmp/manual.jsonl",
        size_bytes: 1200,
        preview_bytes: 1200,
        truncated_head: false,
        turns: [{ role: "user", text: "Hello manual" }],
      });
    }
    if (url === "/api/claude-import/jobs" && method === "POST") {
      postBodies.push(JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>);
      postAttempt += 1;
      if (postAttempt === 1) {
        return jsonResp(429, "too many concurrent imports");
      }
      return jsonResp(202, {
        job_id: "job-1",
        status: "running",
        step: "preprocess",
        progress_pct: 10,
      });
    }
    if (url === "/api/claude-import/jobs/job-1" && method === "GET") {
      pollAttempt += 1;
      if (pollAttempt === 1) {
        return jsonResp(200, {
          job_id: "job-1",
          status: "running",
          step: "summarize",
          progress_pct: 55,
        });
      }
      return jsonResp(200, {
        job_id: "job-1",
        status: "done",
        step: "done",
        progress_pct: 100,
        summary_preview: {
          goal_and_context: "Port legacy session",
          current_work: "Wiring picker UI",
          decisions: ["Keep A-variant split"],
          files_and_artifacts: ["frontend/src/claude-import-picker.ts"],
          open_questions_or_next_steps: ["Run browser E2E"],
        },
        snapshot_paths: ["/home/u/.cache/ws/snap-1.md"],
        session_id: "sess-99",
        session_url: "/s/sess-99",
      });
    }
    return jsonResp(404, "not found");
  }) as typeof fetch;

  const handle = mount(doc as unknown as Document, { fetch: mockFetch, timers });
  handle.open(
    makeDetail({
      onOpenSession(url, id) {
        openedUrl = url;
        openedId = id ?? "";
      },
    }),
  );
  await flushMicrotasks();

  // Empty state automatically expands the manual panel.
  const manualPanel = doc.body.querySelector('[data-testid="claude-import-manual-panel"]')!;
  assert.equal(manualPanel.hidden, false);
  assert.ok(doc.body.querySelector('[data-testid="claude-import-empty"]'));

  const submitBtn = doc.body.querySelector('[data-testid="claude-import-submit"]')!;
  assert.equal(submitBtn.disabled, true);

  // Invalid manual input shows inline validation error.
  const manualInput = doc.body.querySelector('[data-testid="claude-import-manual-input"]')!;
  const manualApply = doc.body.querySelector('[data-testid="claude-import-manual-apply"]')!;
  manualInput.value = "./relative.jsonl";
  manualApply.click();
  const manualErr = doc.body.querySelector('[data-testid="claude-import-manual-error"]')!;
  assert.equal(manualErr.hidden, false);
  assert.equal(submitBtn.disabled, true);

  // Valid manual path enables Import and loads preview.
  manualInput.value = "/tmp/manual.jsonl";
  manualApply.click();
  await flushMicrotasks();
  assert.equal(manualErr.hidden, true);
  assert.equal(submitBtn.disabled, false);

  // First POST returns 429 -> inline error banner in picker view.
  submitBtn.click();
  await flushMicrotasks();
  const postErr = doc.body.querySelector('[data-testid="claude-import-post-error"]')!;
  assert.equal(postErr.hidden, false);
  assert.equal(postErr.textContent, "too many concurrent imports");

  // Second POST returns 202 -> progress view + poll timer scheduled.
  submitBtn.click();
  await flushMicrotasks();
  assert.deepEqual(postBodies.at(-1)?.source, {
    file_path: "/tmp/manual.jsonl",
    session_id: "",
  });
  const progressView = doc.body.querySelector('[data-testid="claude-import-progress-view"]')!;
  assert.equal(progressView.hidden, false);
  assert.equal(timers.count(), 1);

  // First poll advances to summarize.
  timers.flushAll();
  await flushMicrotasks();
  const steps = doc.body.querySelectorAll('[data-testid="claude-import-step"]');
  assert.equal(steps[0]!.getAttribute("data-state"), "done");
  assert.equal(steps[1]!.getAttribute("data-state"), "active");
  assert.equal(doc.body.querySelectorAll('[data-state="active"]').length, 1);

  // Tab hidden pauses polling; tab visible resumes immediately and completes.
  doc.hidden = true;
  doc.dispatchEvent({ type: "visibilitychange" });
  assert.equal(timers.count(), 0);

  doc.hidden = false;
  doc.dispatchEvent({ type: "visibilitychange" });
  await flushMicrotasks();

  const doneView = doc.body.querySelector('[data-testid="claude-import-done-view"]')!;
  assert.equal(doneView.hidden, false);
  const summary = doc.body.querySelector('[data-testid="claude-import-summary"]')!;
  assert.match(summary.textContent, /Port legacy session/);
  const snaps = doc.body.querySelector('[data-testid="claude-import-snapshots"]')!;
  assert.match(snaps.textContent, /\/home\/u\/\.cache\/ws\/snap-1\.md/);

  // Clicking Open session closes modal and invokes callback.
  doc.body.querySelector('[data-testid="claude-import-open-session-btn"]')!.click();
  assert.equal(openedUrl, "/s/sess-99");
  assert.equal(openedId, "sess-99");
  assert.equal(doc.body.querySelector('[data-testid="claude-import-scrim"]')!.hidden, true);
  assert.equal(timers.count(), 0);

  handle.destroy();
});

test("DELETE cancel handles 409 conflict by showing notice and continuing to poll, and 200 stops polling", async () => {
  const doc = new FakeDocument();
  const timers = makeFakeTimers();
  let deleteMode: 409 | 200 = 409;
  let pollCount = 0;

  const mockFetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    if (url.startsWith("/api/claude-import/sessions")) {
      return jsonResp(200, {
        workspace: "/work/app",
        source_dirs: ["/home/u/.claude/projects/-work-app"],
        total: 1,
        page: 1,
        page_size: 8,
        items: [
          {
            session_id: "sess_12345678",
            file_path: "/home/u/s.jsonl",
            first_prompt: "Continue work",
            updated_at: "2026-12-13T11:55:00Z",
            size_bytes: 1024,
            large_transcript: false,
            cwd: "/work/app",
          },
        ],
      });
    }
    if (url.startsWith("/api/claude-import/preview")) {
      return jsonResp(200, {
        session_id: "sess_12345678",
        file_path: "/home/u/s.jsonl",
        size_bytes: 1024,
        preview_bytes: 1024,
        truncated_head: false,
        turns: [],
      });
    }
    if (url === "/api/claude-import/jobs" && method === "POST") {
      return jsonResp(202, {
        job_id: "job-cancel",
        status: "running",
        step: "summarize",
        progress_pct: 40,
      });
    }
    if (url === "/api/claude-import/jobs/job-cancel" && method === "DELETE") {
      if (deleteMode === 409) {
        return jsonResp(409, {
          job_id: "job-cancel",
          status: "running",
          step: "create_session",
        });
      }
      return jsonResp(200, { job_id: "job-cancel", status: "cancelled" });
    }
    if (url === "/api/claude-import/jobs/job-cancel" && method === "GET") {
      pollCount += 1;
      return jsonResp(200, {
        job_id: "job-cancel",
        status: pollCount === 1 ? "running" : "done",
        step: pollCount === 1 ? "create_session" : "done",
        progress_pct: 100,
        session_id: "sess-after-409",
        session_url: "/s/sess-after-409",
        snapshot_paths: [],
      });
    }
    return jsonResp(404, "not found");
  }) as typeof fetch;

  const handle = mount(doc as unknown as Document, { fetch: mockFetch, timers });
  handle.open(makeDetail());
  await flushMicrotasks();

  doc.body.querySelector('[data-testid="claude-import-row"]')!.click();
  await flushMicrotasks();
  doc.body.querySelector('[data-testid="claude-import-submit"]')!.click();
  await flushMicrotasks();

  // Case 1: 409 conflict keeps polling until done.
  const jobCancelBtn = doc.body.querySelector('[data-testid="claude-import-job-cancel"]')!;
  jobCancelBtn.click();
  await flushMicrotasks();

  const notice = doc.body.querySelector('[data-testid="claude-import-cancel-notice"]')!;
  assert.equal(notice.hidden, false);
  assert.equal(jobCancelBtn.disabled, true);
  assert.equal(timers.count(), 1);

  timers.flushAll();
  await flushMicrotasks();
  assert.equal(pollCount, 2);
  assert.equal(doc.body.querySelector('[data-testid="claude-import-done-view"]')!.hidden, false);

  // Case 2: 200 cancel stops polling and reveals Retry & Back.
  deleteMode = 200;
  doc.body.querySelector('[data-testid="claude-import-review-btn"]')!.click();
  doc.body.querySelector('[data-testid="claude-import-submit"]')!.click();
  await flushMicrotasks();
  doc.body.querySelector('[data-testid="claude-import-job-cancel"]')!.click();
  await flushMicrotasks();

  assert.equal(timers.count(), 0);
  assert.equal(doc.body.querySelector('[data-testid="claude-import-job-retry"]')!.hidden, false);
  assert.equal(doc.body.querySelector('[data-testid="claude-import-back"]')!.hidden, false);

  handle.destroy();
});

// Each lifecycle case owns its document, timers and fetch state.
async function lifecycleHarness(t: { after(fn: () => void): void }, jobFetch: typeof fetch) {
  const doc = new FakeDocument();
  const timers = makeFakeTimers();
  const handle = mount(doc as unknown as Document, {
    timers,
    fetch: (async (input, init) => {
      const url = String(input);
      if (url.startsWith("/api/claude-import/sessions")) {
        return jsonResp(200, { items: [], total: 0 });
      }
      if (url.startsWith("/api/claude-import/preview")) {
        return jsonResp(200, { turns: [] });
      }
      return jobFetch(input, init);
    }) as typeof fetch,
  });
  t.after(() => { handle.destroy(); assert.equal(timers.count(), 0); });
  const get = (id: string) => doc.body.querySelector('[data-testid="claude-import-' + id + '"]')!;
  async function select(path = "/tmp/a.jsonl") {
    await flushMicrotasks();
    get("manual-input").value = path;
    get("manual-apply").click();
    await flushMicrotasks();
  }
  handle.open(makeDetail());
  await select();
  return { doc, timers, handle, get, select };
}

const runningJob = { job_id: "job-a", status: "running", step: "summarize", progress_pct: 40 };

for (const outcome of ["success", "http-error", "network-error"]) {
  test("stale POST after close/reopen ignores " + outcome, async (t) => {
    let resolve!: (r: Response) => void;
    let reject!: (e: Error) => void;
    let posts = 0;
    let polls = 0;
    let navigations = 0;
    const h = await lifecycleHarness(t, (async (_input, init) => {
      if (init?.method === "POST") {
        posts++;
        return await new Promise<Response>((yes, no) => {
          if (posts === 1) { resolve = yes; reject = no; }
        });
      }
      polls++;
      return jsonResp(200, runningJob);
    }) as typeof fetch);
    h.get("submit").click();
    h.handle.close();
    h.handle.open(makeDetail({ root: "/work/other", launch: { ...baseLaunch, model: "other" },
      onOpenSession() { navigations++; } }));
    await h.select("/tmp/b.jsonl");
    h.get("submit").click(); // B stays pending while A finishes.
    if (outcome === "network-error") reject(new Error("old failure"));
    else resolve(jsonResp(outcome === "success" ? 202 : 500, runningJob));
    await flushMicrotasks();
    assert.equal(h.get("progress-view").hidden, true);
    assert.equal(h.get("post-error").hidden, true);
    assert.equal(h.get("submit").disabled, true);
    assert.equal(h.timers.count(), 0);
    assert.equal(polls, 0);
    assert.equal(navigations, 0);
  });
}

test("409 done refreshes complete job and opens its session", async (t) => {
  let gets = 0;
  let opened = "";
  const h = await lifecycleHarness(t, (async (_input, init) => {
    if (init?.method === "POST") return jsonResp(202, runningJob);
    if (init?.method === "DELETE") return jsonResp(409, { status: "done", step: "done" });
    gets++;
    return jsonResp(200, { ...runningJob, status: "done", step: "done",
      summary_preview: { goal_and_context: "Recovered summary" },
      snapshot_paths: ["/snap/001.jsonl"], session_url: "/s/recovered" });
  }) as typeof fetch);
  h.handle.open(makeDetail({ onOpenSession(url) { opened = url; } }));
  await h.select();
  h.get("submit").click();
  await flushMicrotasks();
  h.get("job-cancel").click();
  await flushMicrotasks();
  assert.equal(gets, 1);
  assert.equal(h.get("done-view").hidden, false);
  assert.match(h.get("summary").textContent, /Recovered summary/);
  assert.match(h.get("snapshots").textContent, /001.jsonl/);
  assert.equal(h.timers.count(), 0);
  h.get("open-session-btn").click();
  assert.equal(opened, "/s/recovered");
});

for (const status of [404, 403, 410]) {
  test("permanent poll error stops timers and spinner: " + status, async (t) => {
    let gets = 0;
    const h = await lifecycleHarness(t, (async (_input, init) => {
      if (init?.method === "POST") return jsonResp(202, runningJob);
      gets++;
      return jsonResp(status, "job unavailable");
    }) as typeof fetch);
    h.get("submit").click();
    await flushMicrotasks();
    h.timers.flushAll();
    await flushMicrotasks();
    assert.equal(h.timers.count(), 0);
    assert.match(h.get("progress-view").textContent, /job unavailable/);
    assert.equal(h.doc.body.querySelectorAll('[data-state="active"]').length, 0);
    assert.equal(h.get("back").hidden, false);
    h.doc.dispatchEvent({ type: "visibilitychange" });
    h.timers.flushAll();
    await flushMicrotasks();
    assert.equal(gets, 1);
    h.get("back").click();
    assert.equal(h.get("progress-view").hidden, true);
  });
}

test("retryable polling backs off to a cap and success resets delay", async (t) => {
  let gets = 0;
  const h = await lifecycleHarness(t, (async (_input, init) => {
    if (init?.method === "POST") return jsonResp(202, runningJob);
    gets++;
    if (gets === 2) throw new Error("offline");
    if (gets === 8) return jsonResp(200, runningJob);
    return jsonResp(gets === 3 ? 408 : gets === 4 ? 429 : 503, "retry later");
  }) as typeof fetch);
  h.get("submit").click();
  await flushMicrotasks();
  for (let i = 0; i < 9; i++) {
    h.timers.flushAll();
    await flushMicrotasks();
  }
  assert.deepEqual(h.timers.delays, [900, 1800, 3600, 7200, 14400, 15000, 15000, 15000, 900, 1800]);
});
