export type AuditStatus = "idle" | "running" | "clean" | "proposals" | "error";
export interface Proposal {
  topic: string;
  kind: string;
  item_id: string;
  evidence_entries: string[];
  reason: string;
  suggested_action: string;
}
export interface AuditState {
  status: AuditStatus;
  topic: string;
  started_at: string;
  completed_at: string;
  proposals: Proposal[];
  error_message: string;
}
const idle = (): AuditState => ({ status: "idle", topic: "", started_at: "", completed_at: "", proposals: [], error_message: "" });
const str = (v: unknown): string => typeof v === "string" ? v : "";
export function readState(value: unknown): AuditState | null {
  if (!value || typeof value !== "object") return null;
  const v = value as Record<string, unknown>;
  if (!["idle", "running", "clean", "proposals", "error"].includes(str(v.status))) return null;
  const proposals = Array.isArray(v.proposals) ? v.proposals.flatMap((p: unknown) => {
    if (!p || typeof p !== "object") return [];
    const q = p as Record<string, unknown>;
    return [{ topic: str(q.topic), kind: str(q.kind), item_id: typeof q.item_id === "number" && q.item_id > 0 ? String(q.item_id) : str(q.item_id),
      evidence_entries: Array.isArray(q.evidence_entries) ? q.evidence_entries.filter((x): x is string => typeof x === "string") : [],
      reason: str(q.reason), suggested_action: str(q.suggested_action) }];
  }) : [];
  return { status: v.status as AuditStatus, topic: str(v.topic), started_at: str(v.started_at),
    completed_at: str(v.completed_at), error_message: str(v.error_message), proposals };
}
export function elapsed(start: string, now: number): string {
  const seconds = Math.max(0, Math.floor((now - (Date.parse(start) || now)) / 1000));
  return Math.floor(seconds / 60) + ":" + String(seconds % 60).padStart(2, "0");
}
export interface AuditRuntime {
  now(): number;
  every(tick: () => void): unknown;
  cancel(timer: unknown): void;
  post(topic: string, signal: AbortSignal): Promise<unknown>;
  changed(state: AuditState, clockOnly: boolean): void;
}
// The stream is authoritative if it advances while a POST is in flight.
export function createController(runtime: AuditRuntime) {
  let state = idle(), timer: unknown = null, revision = 0, alive = true, visible = true;
  let cleanUntil = 0, request: AbortController | null = null;
  function stop() { if (timer !== null) runtime.cancel(timer); timer = null; }
  function tick() {
    if (state.status === "clean" && runtime.now() >= cleanUntil) { set(idle()); return; }
    runtime.changed(state, true);
  }
  function schedule() {
    stop();
    if (visible && (state.status === "running" || state.status === "clean")) timer = runtime.every(tick);
  }
  function set(next: AuditState) {
    state = next;
    cleanUntil = (Date.parse(next.completed_at) || runtime.now()) + 4000;
    if (state.status === "clean" && runtime.now() >= cleanUntil) state = idle();
    schedule();
    runtime.changed(state, false);
  }
  return {
    state: () => state,
    cleanSeconds: () => Math.max(0, Math.ceil((cleanUntil - runtime.now()) / 1000)),
    update(value: unknown) { const next = readState(value); if (!alive || !next) return; revision++; set(next); },
    dismiss() { if (!alive || state.status === "running") return; revision++; set(idle()); },
    visible(on: boolean) { visible = on; if (on) tick(); schedule(); },
    async run(topic = "") {
      if (!alive || state.status === "running") return;
      const current = ++revision;
      request?.abort();
      request = new AbortController();
      set({ ...idle(), status: "running", topic, started_at: new Date(runtime.now()).toISOString() });
      try {
        const next = readState(await runtime.post(topic, request.signal));
        if (!next) throw new Error("invalid audit response");
        if (alive && revision === current) set(next);
      } catch {
        if (alive && revision === current) set({ ...state, status: "error" });
      }
    },
    dispose() { alive = false; revision++; request?.abort(); stop(); },
  };
}

interface MountOptions {
  slot: HTMLElement;
  rid: string;
  t(key: string, ...values: (string | number)[]): string;
  changed(): void;
}
export function mount(options: MountOptions) {
  const { slot, rid, t } = options, doc = slot.ownerDocument, win = doc.defaultView!;
  const off = new AbortController(), signal = off.signal;
  function node<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text = "") {
    const n = doc.createElement(tag); n.className = cls; n.textContent = text; return n;
  }
  function button(cls: string, label: string, click: () => void) {
    const b = node("button", cls); b.type = "button"; b.title = label; b.setAttribute("aria-label", label);
    b.addEventListener("click", click, { signal }); return b;
  }
  const labels: Record<string, string> = {
    "start": "js.board.audit.start",
    "running": "js.board.audit.running",
    "topic_running": "js.board.audit.topic_running",
    "clean": "js.board.audit.clean",
    "proposals": "js.board.audit.proposals",
    "retry": "js.board.audit.retry",
    "seconds": "js.board.audit.seconds",
    "results": "js.board.audit.results",
    "close": "js.board.audit.close",
    "rerun": "js.board.audit.rerun",
    "dismiss": "js.board.audit.dismiss",
    "delivered": "js.board.audit.delivered",
    "all": "js.board.audit.all",
    "item": "js.board.audit.item",
    "evidence": "js.board.audit.evidence",
    "suggestion": "js.board.audit.suggestion",
    "kind.stale_item": "js.board.audit.kind.stale_item",
    "kind.stale_state": "js.board.audit.kind.stale_state",
    "kind.close_candidate": "js.board.audit.kind.close_candidate",
    "kind.duplicate_item": "js.board.audit.kind.duplicate_item",
    "kind.missing_follow_up": "js.board.audit.kind.missing_follow_up",
    "kind.needs_lead_verification": "js.board.audit.kind.needs_lead_verification",
  };
  const label = (key: string, ...args: (string | number)[]) => t(labels[key]!, ...args);
  const trigger = button("board-action board-audit", label("start"), () => {
    const s = controller.state();
    if (s.status === "proposals") showPopover(!!pop.hidden);
    else if (s.status !== "running") void controller.run(s.status === "error" ? s.topic : "");
  });
  const icon = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
  icon.setAttribute("class", "li"); icon.setAttribute("aria-hidden", "true");
  const use = doc.createElementNS("http://www.w3.org/2000/svg", "use"); icon.append(use);
  const topic = node("span", "board-audit-topic"), text = node("span", "board-audit-label"), clock = node("span", "board-audit-clock");
  text.setAttribute("aria-live", "polite");
  trigger.append(icon, topic, text, clock);
  const dismiss = button("board-audit-dismiss", label("dismiss"), () => controller.dismiss()); dismiss.textContent = "×";
  const pop = node("section", "board-audit-pop"); pop.hidden = true;
  pop.setAttribute("role", "dialog"); pop.setAttribute("aria-label", label("results"));
  const header = node("div", "board-audit-head"), heading = node("strong", ""), scope = node("div", "board-audit-scope");
  const close = button("board-audit-close", label("close"), () => showPopover(false, true)); close.textContent = "×";
  header.append(heading, close);
  const list = node("div", "board-audit-list"), footer = node("div", "board-audit-footer");
  const rerun = button("btn mini", label("rerun"), () => { showPopover(false); void controller.run(controller.state().topic); });
  rerun.textContent = label("rerun");
  const done = button("btn mini", label("dismiss"), () => { controller.dismiss(); trigger.focus(); }); done.textContent = label("dismiss");
  footer.append(node("span", "board-audit-delivered", label("delivered")), rerun, done);
  pop.append(header, scope, list, footer); doc.body.append(pop);
  slot.replaceChildren(trigger, dismiss); slot.hidden = false;
  function showPopover(on: boolean, focus = false) {
    pop.hidden = !on; trigger.setAttribute("aria-expanded", String(on));
    if (on) { place(); close.focus({ preventScroll: true }); }
    else if (focus) trigger.focus({ preventScroll: true });
  }
  function place() {
    if (pop.hidden) return;
    const r = trigger.getBoundingClientRect(), width = Math.max(0, Math.min(410, win.innerWidth - 16));
    const below = win.innerHeight - r.bottom - 16, above = r.top - 16;
    const height = Math.min(480, Math.max(below, above, 80));
    pop.style.width = width + "px";
    pop.style.left = Math.max(8, Math.min(r.left, win.innerWidth - width - 8)) + "px";
    pop.style.maxHeight = Math.min(height, win.innerHeight - 16) + "px";
    pop.style.top = (below >= Math.min(240, above) ? Math.min(r.bottom + 8, win.innerHeight - 88) : Math.max(8, r.top - height - 8)) + "px";
  }
  function decorate(root: ParentNode = doc) {
    const s = controller.state();
    root.querySelectorAll<HTMLButtonElement>(".wb-topic-audit").forEach(b => {
      const section = b.closest("section.topic[data-topic]");
      const active = s.status === "running" && !!s.topic && section?.getAttribute("data-topic") === s.topic;
      b.hidden = false;
      if (b.disabled !== (s.status === "running")) b.disabled = s.status === "running";
      if (b.hasAttribute("data-active") !== active) b.toggleAttribute("data-active", active);
    });
  }
  function render(s: AuditState, clockOnly: boolean) {
    const time = s.status === "running" ? elapsed(s.started_at, Date.now()) : s.status === "clean" ? label("seconds", controller.cleanSeconds()) : "";
    if (clock.textContent !== time) clock.textContent = time;
    if (clockOnly) return;
    const running = s.status === "running";
    trigger.dataset.state = s.status; trigger.disabled = running;
    const title = s.status === "proposals" ? label("results") : s.status === "error" ? label("retry") : label("start");
    trigger.title = title; trigger.setAttribute("aria-label", title);
    const status = s.status === "idle" ? "" : s.status === "running" ? label(s.topic ? "topic_running" : "running") : s.status === "proposals" ? label("proposals", s.proposals.length) : label(s.status === "error" ? "retry" : "clean");
    text.textContent = status; topic.textContent = running ? s.topic : ""; topic.title = s.topic;
    topic.hidden = !running || !s.topic; text.hidden = !status; clock.hidden = !time;
    dismiss.hidden = s.status !== "clean";
    slot.dataset.state = s.status;
    use.setAttribute("href", s.status === "error" ? "#l-info" : "#i-" + (s.status === "clean" ? "check" : s.status === "proposals" ? "mail" : "reload"));
    showPopover(false);
    if (s.status === "proposals") {
      trigger.setAttribute("aria-haspopup", "dialog");
      heading.textContent = label("proposals", s.proposals.length); scope.textContent = s.topic || label("all");
      list.replaceChildren(...s.proposals.map(p => {
        const article = node("article", "board-audit-finding"), meta = node("div", "board-audit-meta");
        meta.append(node("span", "board-audit-finding-topic", p.topic));
        if (["stale_item", "stale_state", "close_candidate", "duplicate_item", "missing_follow_up", "needs_lead_verification"].includes(p.kind)) {
          meta.append(node("span", "board-audit-kind", label("kind." + p.kind)));
        }
        if (p.item_id) meta.append(node("span", "board-audit-item", label("item", p.item_id)));
        article.append(meta);
        if (p.evidence_entries.length) article.append(node("div", "board-audit-evidence", label("evidence", p.evidence_entries.join(", "))));
        article.append(node("p", "board-audit-reason", p.reason), node("p", "board-audit-suggestion", label("suggestion", p.suggested_action)));
        return article;
      }));
    } else { trigger.removeAttribute("aria-haspopup"); trigger.removeAttribute("aria-expanded"); }
    decorate(); options.changed();
  }
  const controller = createController({
    now: Date.now,
    every: tick => win.setInterval(tick, 1000), cancel: timer => win.clearInterval(timer as number),
    async post(topic, signal) {
      const response = await win.fetch("/s/" + encodeURIComponent(rid) + "/board/audit", {
        method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" },
        body: JSON.stringify(topic ? { topic } : {}), signal,
      });
      // A 409 can carry the run another tab started; show that shared state.
      if (!response.ok && response.status !== 409) throw new Error();
      return response.json();
    }, changed: render,
  });
  doc.addEventListener("click", e => {
    const target = e.target instanceof win.Element ? e.target : null;
    const b = target?.closest<HTMLButtonElement>(".wb-topic-audit");
    if (b && !b.disabled) { e.preventDefault(); e.stopPropagation(); void controller.run(b.closest("[data-topic]")?.getAttribute("data-topic") || ""); }
    else if (target && !slot.contains(target) && !pop.contains(target)) showPopover(false);
  }, { signal });
  pop.addEventListener("keydown", e => {
    if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); showPopover(false, true); }
    if (e.key === "Tab") {
      const buttons = [close, rerun, done], i = buttons.indexOf(doc.activeElement as HTMLButtonElement);
      if (e.shiftKey && i === 0) { e.preventDefault(); done.focus(); }
      else if (!e.shiftKey && i === buttons.length - 1) { e.preventDefault(); close.focus(); }
    }
  }, { signal });
  doc.addEventListener("scroll", place, { capture: true, passive: true, signal });
  win.addEventListener("resize", place, { signal });
  function visibility() {
    doc.documentElement.toggleAttribute("data-board-audit-paused", doc.hidden);
    controller.visible(!doc.hidden);
  }
  doc.addEventListener("visibilitychange", visibility, { signal });
  visibility(); render(controller.state(), false);
  return {
    update: controller.update, decorate,
    dispose() { controller.dispose(); off.abort(); pop.remove(); slot.hidden = true; slot.replaceChildren(); doc.documentElement.removeAttribute("data-board-audit-paused"); },
  };
}
