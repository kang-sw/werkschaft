// Local Lead only. The stream sends opaque invalidations, never Q&A content.
// Keep the server's bounded snapshot for one session, with no browser storage.
import { layoutSchedulerFor } from "./lib/layout-scheduler.ts";

type Card = {
  id: string;
  route: string;
  route_reason?: string;
  agent: string;
  query: string;
  sent_at: number;
  status: "running" | "done" | "failed" | "interrupted";
  dismissed?: boolean;
  answer?: string;
  // answer_html is the server's sanitized render, each <ws:view> in its own
  // sandboxed doc-frame placeholder. answer stays the plain fallback.
  answer_html?: string;
  citations?: string[];
  // Live Explore-to-Lead escalation: "sending", "sent" or "failed". Absent
  // when none was claimed or the daemon predates it; unknown values show no badge.
  escalation_state?: string;
};
type RuntimeFailure = {
  id: string;
  reason: string;
  sub_reason?: string;
};
type Snapshot = {
  generation: string;
  revision: number;
  cards: Card[];
  runtime_failure?: RuntimeFailure;
};
type Update = { generation: string; id: string; dismissed: boolean };
type WarnAction = { label: string; run(): void };
type WarnOptions = { onClick?: () => void; actions?: WarnAction[] };
type Bridge = {
  rid: string;
  hidden(): boolean;
  t(key: string, ...args: (string | number)[]): string;
  pin(): void;
  warn(message: string, options?: WarnOptions): void;
  openSettings?(href: string): void;
  prefill(prefix: string): boolean;
  // handoff leaves a compact card capsule that sends router_card_id with
  // direct_lead; gist is the localized text a capsule-less composer takes.
  handoff?(ref: HandoffRef): boolean;
  // frames mounts a card's answer views through the main frame pipeline and
  // releases them; the stack calls release before it drops or refills a body.
  frames?: FrameHost;
};
export type FrameHost = { mount(scope: HTMLElement): void; release(scope: HTMLElement): void };
export type HandoffRef = { id: string; label: string; title: string; gist: string };
// A client-owned "Routing session…" card shown while a router-eligible
// composer POST is in flight. The composer outbox stays the transport,
// watchdog, retry and cancel authority; the stack only renders the slot.
// setProvisional(slot) upserts by id; clearProvisional(id) is idempotent.
// Slots survive snapshot refreshes and generation changes; reset() and
// dispose() drop them all and notify each slot's dropped().
export type ProvisionalRouteSlot = {
  id: string; // outbox provisional id captured when the slot is set
  summary: string; // message preview rendered as textContent; "" shows the label only
  startedAt: number; // client timestamp for newest-first ordering
  cancel?: () => void; // composer-bound outboxCancel(m); omitted => no cancel button
  // Invoked once when reset()/dispose() drop the slot; never on clearProvisional
  // or the card's own cancel click. The owner uses it to restore its own row.
  dropped?: () => void;
};

const TIER_ROUTING_HREF = "/settings?section=tier_routing";
const TIER_CLASSIFIER_REASONS = new Set([
  "classifier_acquire_failed",
  "classifier_execute_failed",
]);
const TIER_SPEC_REASONS = new Set([
  "explore_spec_failed",
  "board_spec_failed",
]);
const TIER_RESOLUTION_SUB_REASON = "tier_resolution";
const ROUTER_FAILURE_ID_MAX = 256;
const ROUTER_FAILURE_REASON_MAX = 128;
const SEEN_FAILURE_CAP = 256;

function validRuntimeFailure(value: unknown): value is RuntimeFailure {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const f = value as Record<string, unknown>;
  const validSubReason = f.sub_reason === undefined ||
    (typeof f.sub_reason === "string" && f.sub_reason.length > 0 && f.sub_reason.length <= ROUTER_FAILURE_REASON_MAX);
  return typeof f.id === "string" && f.id.length > 0 && f.id.length <= ROUTER_FAILURE_ID_MAX &&
    typeof f.reason === "string" && f.reason.length > 0 && f.reason.length <= ROUTER_FAILURE_REASON_MAX &&
    validSubReason;
}

function isTierRoutingFailure(failure: RuntimeFailure): boolean {
  return TIER_CLASSIFIER_REASONS.has(failure.reason) ||
    (TIER_SPEC_REASONS.has(failure.reason) && failure.sub_reason === TIER_RESOLUTION_SUB_REASON);
}

export function validSnapshot(value: unknown): value is Snapshot {
  const s = value as Snapshot;
  if (!s || typeof s !== "object" || Array.isArray(s) ||
      typeof s.generation !== "string" || !s.generation ||
      !Number.isSafeInteger(s.revision) || s.revision < 0 || !Array.isArray(s.cards) ||
      (s.runtime_failure !== undefined && !validRuntimeFailure(s.runtime_failure))) return false;
  const seen = new Set<string>();
  for (const c of s.cards) {
    if (!c || !c.id || typeof c.id !== "string" || seen.has(c.id) ||
        typeof c.agent !== "string" || typeof c.route !== "string" || typeof c.query !== "string" ||
        (c.route_reason !== undefined && typeof c.route_reason !== "string") ||
        !Number.isFinite(new Date(c.sent_at).valueOf()) || typeof c.sent_at !== "number" || !["running", "done", "failed", "interrupted"].includes(c.status) ||
        (c.dismissed !== undefined && typeof c.dismissed !== "boolean") ||
        (c.answer !== undefined && typeof c.answer !== "string") ||
        (c.answer_html !== undefined && typeof c.answer_html !== "string") ||
        (c.escalation_state !== undefined && typeof c.escalation_state !== "string") ||
        (c.citations !== undefined && (!Array.isArray(c.citations) || c.citations.some(v => typeof v !== "string")))) return false;
    seen.add(c.id);
  }
  return true;
}

const glyphs = {
  explore: "M4 3.2v9.6M4 5.5h5a2.5 2.5 0 0 1 2.5 2.5v4.5m-1.8-1.8 1.8 1.8 1.8-1.8",
  star: "M8 2.2 9.4 6l3.8 1.4-3.8 1.4L8 12.6 6.6 8.8 2.8 7.4 6.6 6z",
  sidecar: "M4 2.6h8q2 0 2 2v6.8q0 2-2 2H4q-2 0-2-2V4.6q0-2 2-2ZM9.4 2.6v10.8",
  arrow: "M3 8h9.5m-3.7-3.8 3.7 3.8-3.7 3.8",
  restore: "M3.5 7.5A4.8 4.8 0 1 1 5 11.2M3.2 4.2v3.3h3.3",
  chevron: "m4.2 6.2 3.8 3.8 3.8-3.8",
  dismiss: "M4.5 4.5 11.5 11.5M11.5 4.5 4.5 11.5",
  cite: "M6 4H3v9h9v-3M9 2h5v5M14 2 7 9",
  check: "M3.4 8.4 6.5 11.4 12.6 4.6",
  warn: "M8 2.4 14.2 13.2H1.8ZM8 6.4v3.1M8 11.4v.1",
};
function icon(kind: keyof typeof glyphs) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("aria-hidden", "true");
  svg.classList.add("i");
  const path = document.createElementNS(ns, "path");
  path.setAttribute("d", glyphs[kind]);
  svg.append(path);
  return svg;
}

function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text?: string) {
  const node = document.createElement(tag);
  node.className = cls;
  if (text) node.textContent = text;
  return node;
}
function text(node: HTMLElement, value: string) {
  if (node.textContent !== value) node.textContent = value;
}
function button(cls: string, id: string, action: string, glyph: keyof typeof glyphs, label?: string) {
  const btn = el("button", cls);
  btn.type = "button";
  btn.dataset.id = id;
  btn.dataset[cls.startsWith("hact") ? "hact" : "act"] = action;
  btn.append(icon(glyph));
  if (label) btn.append(el("span", "", label));
  return btn;
}
function spinner() {
  const node = el("span", "spin");
  node.setAttribute("aria-hidden", "true");
  return node;
}
function sidecar(c: Card) {
  return c.route.startsWith("sidecar-");
}
const escalationKeys: Record<string, string> = {
  sending: "js.router.escalation_sending",
  sent: "js.router.escalation_sent",
  failed: "js.router.escalation_failed",
};
// Each state keeps a distinct shape, not only a color, for the icon-only compact badge.
const escalationGlyphs: Record<string, keyof typeof glyphs> = { sent: "check", failed: "warn" };
// Known escalation state, or "" for none and forward-compatible unknowns.
function escalation(c: Card) {
  const s = c.escalation_state;
  return s && Object.hasOwn(escalationKeys, s) ? s : "";
}
// View DSL is frame content, never summary text.
function prose(value: string) {
  return value.replace(/<ws:view\b[\s\S]*?(?:<\/ws:view>|$)/g, " ");
}
function gist(value: string, limit = 240) {
  const excerpt = value.slice(0, limit).replace(/\s+/g, " ").trim();
  return value.length > limit ? excerpt + "…" : excerpt;
}

// Snapshots are in send order. Insert new slots newest first, leaving
// unchanged siblings (including focused controls and text selection) alone.
function reconcile(root: HTMLElement, nodes: HTMLElement[]) {
  const keep = new Set(nodes);
  for (const child of Array.from(root.children)) {
    if (!keep.has(child as HTMLElement)) child.remove();
  }
  let next = root.firstElementChild;
  for (const node of nodes) {
    if (node === next) next = next.nextElementSibling;
    else root.insertBefore(node, next);
  }
}

type Row = { node: HTMLElement; card: Card; toggle: HTMLButtonElement; body: HTMLElement; reason?: HTMLElement; expanded: boolean; rich: boolean };

export function mount(bridge: Bridge) {
  const byId = (id: string) => document.getElementById(id);
  const dock = byId("erouter-dock"), scroll = byId("erouter-scroll"), badge = byId("scbadge");
  const pop = byId("sidecar-hist-pop"), list = byId("spop-list"), close = byId("spop-close");
  const count = byId("scbadge-cnt"), activeCount = byId("stack-active-cnt"), stats = byId("spop-stats");
  const convo = byId("convo"), shell = byId("convo-shell"), composer = byId("composer");
  const scheduler = layoutSchedulerFor(window);
  if (!bridge.rid || !dock || !scroll || !badge || !pop || !list || !close || !count || !activeCount ||
      !stats || !convo || !shell || !composer || !byId("ctext") || !scheduler ||
      !window.ResizeObserver || !window.AbortController || !window.WebSocket || !window.fetch) return null;

  const owner = "router-stack";
  const life = new AbortController();
  const opts = { signal: life.signal };
  const t = (key: string, ...args: (string | number)[]) => bridge.t(key, ...args);
  const statusKeys: Record<Card["status"], string> = {
    running: "js.router.running",
    done: "js.router.done",
    failed: "js.router.failed",
    interrupted: "js.router.interrupted",
  };
  const path = "/s/" + encodeURIComponent(bridge.rid) + "/router";
  const rows = new Map<string, Row>(), history = new Map<string, Row>();
  const slots = new Map<string, number>();
  // Client-owned routing placeholders; independent of snapshot, rows and slots.
  const provisional = new Map<string, { slot: ProvisionalRouteSlot; node: HTMLElement }>();
  const expanded = new Set<string>(), previews = new Set<string>();
  const pending = new Map<string, Update>();
  const seenFailedCards = new Set<string>(), seenFailureIDs = new Set<string>();
  const tabs = Array.from(pop.querySelectorAll<HTMLButtonElement>("[data-filter]"));
  const clock = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  let snapshot: Snapshot | undefined, filter = "all";
  let wanted = "", fetched = "", readPending = false;
  let baselined = false, rebaselineNext = false, transportErrorActive = false;
  let streamEpoch = 0;
  let request: AbortController | undefined, requestUpdate: Update | undefined;
  let observing = false;
  const visible = () => !life.signal.aborted && !bridge.hidden();
  const write = (key: string, fn: () => void) => scheduler.writePhase(fn, { owner, key });
  const remember = (set: Set<string>, id: string) => {
    if (set.has(id)) return false;
    if (set.size >= SEEN_FAILURE_CAP) {
      const oldest = set.values().next().value;
      if (oldest !== undefined) set.delete(oldest);
    }
    set.add(id);
    return true;
  };
  const openTierRouting = () => {
    if (bridge.openSettings) {
      bridge.openSettings(TIER_ROUTING_HREF);
      return;
    }
    const win = window as Window & { wsOpenSettings?: (href: string) => void };
    if (typeof win.wsOpenSettings === "function") {
      win.wsOpenSettings(TIER_ROUTING_HREF);
      return;
    }
    location.href = TIER_ROUTING_HREF;
  };
  const warnFailure = (message: string, tierRouting: boolean) => {
    if (!tierRouting) {
      bridge.warn(message);
      return;
    }
    let opened = false;
    const open = () => {
      if (opened) return;
      opened = true;
      openTierRouting();
    };
    bridge.warn(message, {
      onClick: open,
      actions: [{ label: t("js.router.open_tier_routing"), run: open }],
    });
  };
  const observeFailures = (next: Snapshot, baseline: boolean, clearRebaseline: boolean) => {
    const silent = !baselined || baseline;
    let newlyFailedCard = false;
    for (const c of next.cards) {
      if (c.status !== "failed") continue;
      if (remember(seenFailedCards, c.id) && !silent) newlyFailedCard = true;
    }
    const freshMarker = next.runtime_failure && remember(seenFailureIDs, next.runtime_failure.id) && !silent
      ? next.runtime_failure
      : undefined;
    baselined = true;
    if (clearRebaseline) rebaselineNext = false;
    if (!freshMarker && !newlyFailedCard) return;
    if (freshMarker && isTierRoutingFailure(freshMarker)) {
      warnFailure(t("js.router.failure_toast"), true);
    } else {
      warnFailure(t("js.router.runtime_failure_toast"), false);
    }
  };

  const setOffset = (height: number) => {
    const offset = height ? Math.ceil(height + 34) + "px" : "";
    if (convo.style.paddingBottom === offset) return;
    convo.style.paddingBottom = offset;
    shell.style.setProperty("--router-offset", offset);
    bridge.pin();
  };
  const observer = new ResizeObserver(entries => {
    if (!observing || !visible()) return;
    for (const entry of entries) {
      if (entry.target === dock) {
        const height = entry.borderBoxSize?.[0]?.blockSize ?? entry.contentRect.height + 24;
        write("offset", () => { if (observing && visible() && !dock.hidden) setOffset(height); });
      } else {
        const height = entry.borderBoxSize?.[0]?.blockSize ?? entry.contentRect.height;
        write("menu", () => {
          if (observing && visible()) composer.style.setProperty("--router-room", Math.max(0, height - 18) + "px");
        });
      }
    }
  });
  const observe = (on: boolean) => {
    if (on === observing) return;
    observing = on;
    if (!on) observer.disconnect();
    else {
      observer.observe(dock, { box: "border-box" });
      observer.observe(convo, { box: "border-box" });
    }
  };

  const label = (c: Card) => {
    if (sidecar(c)) return t("js.router.board");
    const index = slots.get(c.agent) ?? 0;
    return t(c.route.startsWith("explore_reuse(") ? "js.router.reuse" : "js.router.new", String.fromCharCode(65 + index % 26) + (index >= 26 ? Math.floor(index / 26) + 1 : ""));
  };
  const route = (c: Card, node: HTMLElement) => {
    const slot = slots.get(c.agent) ?? 0;
    const kind = sidecar(c) ? "sidecar" : slot % 2 ? "star" : "explore";
    node.dataset.route = kind === "sidecar" ? "sidecar" : kind === "star" ? "explore-b" : "explore-a";
    node.dataset.agent = c.agent;
    const chip = el("span", "route-badge");
    chip.append(icon(kind), el("span", "", label(c)));
    return chip;
  };
  // Keep the caption outside the answer so a reason update never reloads a frame.
  const syncReason = (row: Row, c: Card) => {
    const reason = c.route_reason?.trim();
    const caption = reason ? t("js.router.reason", reason) : "";
    const chip = row.node.querySelector<HTMLElement>(".route-badge")!;
    chip.title = c.agent + " · " + c.route + (caption ? "\n" + caption : "");
    if (!caption) {
      row.reason?.remove();
      row.reason = undefined;
      return;
    }
    if (!row.reason) row.reason = row.node.insertBefore(el("div", "route-reason"), row.body);
    text(row.reason, caption);
    row.reason.title = caption;
  };
  const state = (c: Card, archive: boolean) => {
    const running = c.status === "running";
    const node = el("span", running ? "ecard-state state-t1" : archive ? "hrow-time" : "ecard-state state-t2-quiet");
    node.title = t(statusKeys[c.status]);
    node.setAttribute("aria-label", node.title);
    if (running) node.append(spinner(), el("span", "router-working", node.title));
    else {
      const dot = el("span", "t2-dot");
      if (c.status !== "done") dot.classList.add("is-error");
      node.append(dot);
    }
    if (archive || !running) node.append(el("time", "", clock.format(c.sent_at)));
    return node;
  };

  const frames = bridge.frames;
  const summary = (c: Card) => gist(prose(c.answer || "")) || t(statusKeys[c.status]);
  // Frames mount only once their card is connected, expanded and visible.
  const mounts = new Set<HTMLElement>();
  const mountViews = () => {
    if (!frames || !visible()) return;
    for (const answer of mounts) {
      if (!answer.isConnected) continue;
      mounts.delete(answer);
      frames.mount(answer);
    }
  };
  const release = (row: Row) => {
    if (!row.rich) return;
    row.rich = false;
    const answer = row.body.querySelector<HTMLElement>(".ecard-answer");
    if (answer) {
      mounts.delete(answer);
      frames!.release(answer);
    }
  };
  const handoffButton = (c: Card) => button("lead-handoff-btn", c.id, "handoff", "arrow", t("js.router.handoff"));
  const fillBody = (body: HTMLElement, c: Card, archive: boolean) => {
    if (c.status === "running") {
      const loading = el("div", "ecard-loading-box");
      loading.append(spinner(), el("span", "", t("js.router.loading", label(c))));
      body.append(loading);
      return;
    }
    if (c.status !== "done") body.append(el("strong", "router-error", t(statusKeys[c.status])));
    const rich = !archive && !!frames && !!c.answer_html;
    const answer = el("div", rich ? "ecard-answer is-rich" : "ecard-answer", rich ? undefined : c.answer);
    if (rich) {
      answer.innerHTML = c.answer_html!;
      mounts.add(answer);
    }
    body.append(answer);
    const foot = el("div", "ecard-foot");
    if (c.citations?.length) {
      const chips = el("div", "cite-chips");
      for (const citation of c.citations) {
        const chip = el("span", "cite-chip");
        chip.append(icon("cite"), el("span", "", citation));
        chips.append(chip);
      }
      foot.append(chips);
    }
    // A sent escalation already reached the Lead; the manual handoff would duplicate it.
    if (!archive && escalation(c) !== "sent") foot.append(handoffButton(c));
    body.append(foot);
    return rich;
  };
  // Escalation advances independently of settlement (sending while running),
  // so the badge sits in the header beside the state and is patched in place.
  const syncEscalation = (node: HTMLElement, c: Card, archive: boolean) => {
    const head = node.querySelector<HTMLElement>(archive ? ".hrow-top" : ".ecard-bar")!;
    const old = head.querySelector<HTMLElement>(".esc-badge");
    const s = escalation(c);
    if (!s) {
      old?.remove();
      return;
    }
    const title = t(escalationKeys[s]!);
    const badge = el("span", "esc-badge is-" + s);
    badge.title = title;
    badge.setAttribute("aria-label", title);
    badge.append(s === "sending" ? spinner() : icon(escalationGlyphs[s]!), el("span", "esc-label", title));
    if (old) old.replaceWith(badge);
    else head.insertBefore(badge, head.querySelector(".ecard-state, .hrow-time"));
  };
  // Toggle only the handoff control of an already-filled body, keeping
  // mounted answer frames, citations and focus elsewhere untouched.
  const syncHandoff = (body: HTMLElement, c: Card) => {
    const foot = body.querySelector<HTMLElement>(".ecard-foot");
    if (!foot) return;
    const btn = foot.querySelector(".lead-handoff-btn");
    const want = escalation(c) !== "sent";
    if (want && !btn) foot.append(handoffButton(c));
    else if (!want && btn) btn.remove();
  };

  const makeRow = (c: Card, archive: boolean): Row => {
    const node = el("article", archive ? "hrow" : "ecard is-entering");
    node.dataset.id = c.id;
    const head = el("div", archive ? "hrow-top" : "ecard-bar");
    head.append(route(c, node));
    const body = el("div", archive ? "hrow-preview" : "ecard-body");
    const acts = el("div", archive ? "hrow-acts" : "ecard-acts");
    const toggle = archive ? button("hact-btn", c.id, "preview", "chevron") :
      button("eact-btn is-toggle", c.id, "toggle", "chevron");
    acts.append(toggle);
    node.append(head);
    if (archive) {
      head.append(el("span", "hrow-status"), state(c, true));
      node.append(el("div", "hrow-q", c.query), el("div", "hrow-gist"), body, acts);
    } else {
      const summary = el("div", "ecard-summary-text");
      const query = el("span", "ecard-query", c.query);
      query.title = c.query;
      summary.append(query, el("span", "ecard-gist"));
      const dismiss = button("eact-btn is-dismiss", c.id, "dismiss", "dismiss");
      dismiss.title = t("js.router.dismiss");
      dismiss.setAttribute("aria-label", dismiss.title);
      acts.append(dismiss);
      head.append(summary, state(c, false), acts);
      node.append(body);
    }
    return { node, toggle, body, card: c, expanded: false, rich: false };
  };

  const patch = (c: Card, archive: boolean) => {
    const map = archive ? history : rows;
    const open = (archive ? previews : expanded).has(c.id);
    const old = map.get(c.id);
    const row = old ?? makeRow(c, archive);
    const { node, toggle, body } = row;
    if (!old || old.card.route_reason !== c.route_reason) syncReason(row, c);
    // Router slots have immutable identity, route, query and sent time.
    // Only settlement can change the answer, citations and terminal state.
    const settled = !old || old.card.status !== c.status;
    if (settled) {
      if (old) node.querySelector(".ecard-state, .hrow-time")!.replaceWith(state(c, archive));
      text(node.querySelector<HTMLElement>(archive ? ".hrow-gist" : ".ecard-gist")!, summary(c));
    }
    const escalated = !old || escalation(old.card) !== escalation(c);
    if (escalated) syncEscalation(node, c, archive);
    if (archive && (!old || !!old.card.dismissed !== !!c.dismissed)) {
      const status = node.querySelector<HTMLElement>(".hrow-status")!;
      status.className = "hrow-status " + (c.dismissed ? "is-archived" : "is-pinned");
      text(status, t(c.dismissed ? "js.router.archived" : "js.router.pinned"));
      const action = c.dismissed ? button("hact-btn is-restore", c.id, "restore", "restore", t("js.router.restore")) :
        button("hact-btn", c.id, "focus", "arrow", t("js.router.focus"));
      const acts = node.querySelector(".hrow-acts")!;
      acts.querySelector("[data-hact=focus], [data-hact=restore]")?.remove();
      acts.append(action);
    }
    if (!old || row.expanded !== open) {
      toggle.setAttribute("aria-expanded", String(open));
      toggle.title = t(archive ? open ? "js.router.fold" : "js.router.preview" : open ? "js.router.collapse" : "js.router.expand");
      if (archive) toggle.replaceChildren(icon("chevron"), el("span", "", toggle.title));
      else toggle.setAttribute("aria-label", toggle.title);
      node.classList.toggle("is-collapsed", !archive && !open);
      body.hidden = !open;
    }
    // A settled render is cached server-side; refill only when it changes.
    if (settled || row.expanded !== open || (!archive && old?.card.answer_html !== c.answer_html)) {
      release(row);
      body.replaceChildren();
      if (open) row.rich = !!fillBody(body, c, archive);
    } else if (escalated && open && !archive) syncHandoff(body, c);
    row.expanded = open;
    row.card = c;
    map.set(c.id, row);
    return node;
  };

  const makeProvisional = (slot: ProvisionalRouteSlot) => {
    const node = el("article", "ecard ecard--provisional is-entering");
    node.dataset.provisional = slot.id;
    node.setAttribute("role", "status");
    node.setAttribute("aria-live", "polite");
    const labelText = t("js.router.routing_session");
    node.setAttribute("aria-label", labelText);
    const head = el("div", "ecard-bar");
    const chip = el("span", "route-badge");
    chip.append(spinner(), el("span", "", labelText));
    head.append(chip);
    if (slot.summary) {
      const wrap = el("div", "ecard-summary-text");
      const query = el("span", "ecard-query", slot.summary);
      query.title = slot.summary;
      wrap.append(query);
      head.append(wrap);
    }
    if (slot.cancel) {
      const acts = el("div", "ecard-acts");
      const cancel = el("button", "eact-btn is-routing-cancel");
      cancel.type = "button";
      cancel.dataset.act = "routing-cancel";
      cancel.append(icon("dismiss"));
      cancel.title = t("js.router.routing_cancel");
      cancel.setAttribute("aria-label", cancel.title);
      acts.append(cancel);
      head.append(acts);
    }
    node.append(head);
    return node;
  };
  const provisionalNodes = () => Array.from(provisional.values())
    .sort((a, b) => b.slot.startedAt - a.slot.startedAt)
    .map(p => p.node);

  const newestFirst = () => snapshot?.cards.slice().reverse() ?? [];
  const renderHistory = () => {
    if (pop.hidden) return;
    const nodes: HTMLElement[] = [];
    for (const c of newestFirst()) {
      if (filter === "all" || filter === (sidecar(c) ? "sidecar" : "explore")) nodes.push(patch(c, true));
      else history.delete(c.id);
    }
    if (!nodes.length) nodes.push(el("div", "spop-empty", t("js.router.empty")));
    reconcile(list, nodes);
  };
  const setOpen = (open: boolean, returnFocus = true) => {
    pop.hidden = !open;
    badge.setAttribute("aria-expanded", String(open));
    if (open) {
      renderHistory();
      list.scrollTop = 0;
      tabs.find(tab => tab.dataset.filter === filter)?.focus();
    } else {
      history.clear();
      list.replaceChildren();
      if (returnFocus) badge.focus();
    }
  };
  const render = () => {
    const cards = newestFirst();
    const active = cards.filter(c => !c.dismissed);
    const board = cards.filter(sidecar).length;
    const counts = { all: cards.length, explore: cards.length - board, sidecar: board };
    text(stats, t("js.router.stats", cards.length, cards.length - active.length));
    text(activeCount, t("js.router.count", active.length + provisional.size));
    text(count, active.length + "/" + cards.length);
    const title = t("js.router.badge", active.length, cards.length);
    if (badge.title !== title) {
      badge.title = title;
      badge.setAttribute("aria-label", title);
    }
    for (const tab of tabs) {
      const key = tab.dataset.filter as keyof typeof counts;
      text(tab.querySelector<HTMLElement>(".cnt")!, String(counts[key]));
      const pressed = String(filter === key);
      if (tab.getAttribute("aria-pressed") !== pressed) tab.setAttribute("aria-pressed", pressed);
    }
    badge.hidden = !cards.length;
    badge.classList.toggle("is-empty", !active.length);
    dock.hidden = !(active.length || provisional.size);
    if (badge.hidden && !pop.hidden) setOpen(false, false);
    reconcile(scroll, [...provisionalNodes(), ...active.map(c => patch(c, false))]);
    mountViews();
    renderHistory();
    observe((cards.length > 0 || provisional.size > 0) && visible());
    if (dock.hidden) setOffset(0);
  };
  const clear = () => {
    snapshot = undefined;
    baselined = false;
    rebaselineNext = false;
    seenFailedCards.clear();
    seenFailureIDs.clear();
    pending.clear();
    for (const row of rows.values()) release(row);
    mounts.clear();
    rows.clear();
    slots.clear();
    expanded.clear();
    previews.clear();
    filter = "all";
    setOpen(false, false);
    badge.hidden = true;
    composer.style.removeProperty("--router-room");
    // Provisional slots outlive server state: render keeps them and the dock.
    if (provisional.size) {
      render();
      return;
    }
    scroll.replaceChildren();
    dock.hidden = true;
    observe(false);
    setOffset(0);
  };
  const dropProvisional = () => {
    const dropped = Array.from(provisional.values());
    for (const p of dropped) p.node.remove();
    provisional.clear();
    for (const p of dropped) {
      try { p.slot.dropped?.(); } catch { /* owner callback must not break reset */ }
    }
  };
  const setProvisional = (slot: ProvisionalRouteSlot) => {
    if (life.signal.aborted) return;
    provisional.get(slot.id)?.node.remove();
    provisional.set(slot.id, { slot, node: makeProvisional(slot) });
    render();
  };
  const clearProvisional = (id: string) => {
    const entry = provisional.get(id);
    if (!entry) return;
    provisional.delete(id);
    entry.node.remove();
    render();
  };
  const focusCard = (id: string) => {
    if (!rows.has(id)) return;
    setOpen(false, false);
    expanded.clear();
    expanded.add(id);
    render();
    const row = rows.get(id)!;
    row.toggle.focus({ preventScroll: true });
    row.node.scrollIntoView({ block: "nearest", inline: "nearest" });
  };

  const apply = (next: Snapshot, update?: Update, baseline = false, clearRebaseline = true) => {
    if (snapshot && snapshot.generation !== next.generation) clear();
    if (snapshot && next.revision < snapshot.revision) return false;
    if (snapshot?.revision !== next.revision) {
      const previous = newestFirst().find(c => !c.dismissed);
      const previousIDs = new Set((snapshot?.cards ?? []).map((card) => card.id));
      const ids = new Set(next.cards.map(c => c.id));
      const active = next.cards.filter(c => !c.dismissed);
      const activeIDs = new Set(active.map(c => c.id));
      const agents = new Set(next.cards.filter(c => !sidecar(c)).map(c => c.agent));
      for (const agent of slots.keys()) if (!agents.has(agent)) slots.delete(agent);
      const taken = new Set(slots.values());
      let free = 0;
      for (const agent of agents) {
        if (slots.has(agent)) continue;
        while (taken.has(free)) free++;
        slots.set(agent, free++);
      }
      for (const id of rows.keys()) {
        if (!activeIDs.has(id)) {
          expanded.delete(id);
          release(rows.get(id)!);
          rows.delete(id);
        }
      }
      for (const id of history.keys()) if (!ids.has(id)) history.delete(id);
      for (const id of previews) if (!ids.has(id)) previews.delete(id);
      const newest = active.at(-1);
      // A server push that only uncovers an older card (auto-dismiss above it,
      // or another tab) leaves it as it was; a user action or a new card opens it.
      if (newest && newest.id !== previous?.id && (update || !previousIDs.has(newest.id))) {
        expanded.clear();
        expanded.add(newest.id);
        scroll.scrollTop = 0;
      }
      const lostFocus = scroll.contains(document.activeElement);
      snapshot = next;
      render();
      if (lostFocus && document.activeElement === document.body) badge.focus();
    }
    observeFailures(next, baseline, clearRebaseline);
    if (update?.generation === next.generation) {
      if (!update.dismissed && !pop.hidden) focusCard(update.id);
      if (update.dismissed) badge.classList.add("is-bumped");
    }
    return true;
  };

  // Serialize reads and writes so a delayed GET cannot undo a dismissal.
  // Coalesce wake bursts per frame, and remember a wake only after success.
  const schedule = () => {
    if (!request && visible() && (readPending || pending.size)) write("request", pump);
  };
  async function pump() {
    if (request || !visible()) return;
    const update = pending.values().next().value;
    if (!update && !readPending) return;
    const rev = wanted;
    const epoch = streamEpoch;
    const baseline = !baselined || rebaselineNext;
    if (!update) readPending = false;
    const ctl = request = new AbortController();
    requestUpdate = update;
    try {
      const response = await fetch(path, {
        credentials: "same-origin", cache: "no-store", signal: ctl.signal,
        ...(update ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(update) } : {}),
      });
      if (ctl.signal.aborted || (!update && epoch !== streamEpoch)) return;
      if (response.status === 404 || response.status === 409) {
        fetched = "";
        transportErrorActive = false;
        if (response.status === 404) clear();
        else readPending = true;
        return;
      }
      if (!response.ok) throw new Error();
      const result: unknown = await response.json();
      if (ctl.signal.aborted || (!update && (rev !== wanted || epoch !== streamEpoch))) return;
      if (!validSnapshot(result) || !apply(result, update, baseline, epoch === streamEpoch)) throw new Error();
      transportErrorActive = false;
      if (!update) fetched = rev;
    } catch {
      if (!ctl.signal.aborted && (update || epoch === streamEpoch)) {
        if (update) readPending = true;
        if (!transportErrorActive) {
          transportErrorActive = true;
          warnFailure(t("js.router.error"), false);
        }
      }
    } finally {
      if (request === ctl) {
        request = undefined;
        requestUpdate = undefined;
        if (update) pending.delete(update.id);
        schedule();
      }
    }
  }
  const mutate = (id: string, dismissed: boolean) => {
    if (!snapshot || pending.has(id)) return;
    pending.set(id, { generation: snapshot.generation, id, dismissed });
    schedule();
  };
  const suspend = () => {
    scheduler.cancelOwner(owner);
    observe(false);
    if (request || pending.size) {
      request?.abort();
      request = undefined;
      requestUpdate = undefined;
      pending.clear();
      fetched = "";
      readPending = true;
    }
  };
  const reset = () => {
    suspend();
    streamEpoch++;
    wanted = fetched = "";
    readPending = false;
    transportErrorActive = false;
    dropProvisional();
    clear();
  };
  const reconnect = () => {
    if (life.signal.aborted) return;
    streamEpoch++;
    rebaselineNext = true;
    if (request && !requestUpdate) {
      request.abort();
      request = undefined;
      requestUpdate = undefined;
    }
  };
  const visibility = () => {
    if (!visible()) suspend();
    else {
      observe(!!snapshot?.cards.length || provisional.size > 0);
      for (const row of rows.values()) {
        const answer = row.rich && row.expanded && row.body.querySelector<HTMLElement>(".ecard-answer");
        if (answer) mounts.add(answer);
      }
      mountViews();
      schedule();
    }
  };
  document.addEventListener("visibilitychange", visibility, opts);
  document.addEventListener("ws-page-visibility", visibility, opts);
  window.addEventListener("pagehide", suspend, opts);
  window.addEventListener("pageshow", visibility, opts);

  scroll.addEventListener("click", event => {
    const target = event.target;
    if (!(target instanceof Element)) return;
    const pcard = target.closest<HTMLElement>(".ecard--provisional");
    if (pcard) {
      if (!target.closest("[data-act=routing-cancel]")) return;
      const pid = pcard.dataset.provisional;
      const entry = pid === undefined ? undefined : provisional.get(pid);
      if (!entry) return;
      clearProvisional(entry.slot.id);
      try { entry.slot.cancel?.(); } catch { /* the card is already gone */ }
      return;
    }
    const id = target.closest<HTMLElement>(".ecard")?.dataset.id;
    const row = id && rows.get(id);
    if (!row || !id) return;
    const action = target.closest<HTMLElement>("[data-act]")?.dataset.act;
    if (action === "dismiss") mutate(id, true);
    else if (action === "handoff") {
      const c = row.card;
      // A control rendered before the escalation landed must not hand off again.
      if (escalation(c) === "sent") return;
      const text = t("js.router.prompt", label(c), gist(c.query), summary(c));
      const short = gist(c.query, 40);
      const ref: HandoffRef = { id: c.id, label: short ? label(c) + " · " + short : label(c), title: text, gist: text + " " };
      const ok = bridge.handoff ? bridge.handoff(ref) : bridge.prefill(ref.gist);
      if (!ok) bridge.warn(t("js.router.draft"));
    } else if (target.closest(".ecard-bar")) {
      if (expanded.has(id)) expanded.delete(id);
      else expanded.add(id);
      patch(row.card, false);
      mountViews();
    }
  }, opts);
  badge.addEventListener("click", () => setOpen(!!pop.hidden), opts);
  badge.addEventListener("animationend", () => badge.classList.remove("is-bumped"), opts);
  close.addEventListener("click", () => setOpen(false), opts);
  const select = (tab: HTMLButtonElement) => {
    filter = tab.dataset.filter!;
    list.scrollTop = 0;
    render();
    tab.focus();
  };
  pop.addEventListener("click", event => {
    if (!(event.target instanceof Element)) return;
    const btn = event.target.closest("button");
    if (!btn) return;
    if (btn.dataset.filter) return select(btn);
    const id = btn.dataset.id;
    if (!id) return;
    if (btn.dataset.hact === "restore") mutate(id, false);
    else if (btn.dataset.hact === "focus") focusCard(id);
    else if (btn.dataset.hact === "preview") {
      if (previews.has(id)) previews.delete(id);
      else previews.add(id);
      renderHistory();
    }
  }, opts);
  document.addEventListener("click", event => {
    const path = event.composedPath();
    if (!pop.hidden && !path.includes(pop) && !path.includes(badge)) setOpen(false, false);
  }, opts);
  document.addEventListener("keydown", event => {
    if (pop.hidden || event.isComposing || event.defaultPrevented) return;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      return;
    }
    const index = tabs.indexOf(document.activeElement as HTMLButtonElement);
    if (index < 0) return;
    const next = event.key === "ArrowLeft" ? index - 1 : event.key === "ArrowRight" ? index + 1 :
      event.key === "Home" ? 0 : event.key === "End" ? tabs.length - 1 : undefined;
    if (next !== undefined) {
      event.preventDefault();
      select(tabs[(next + tabs.length) % tabs.length]!);
    }
  }, { ...opts, capture: true });

  return {
    available: (rid: string) => rid === bridge.rid && !life.signal.aborted && dock.isConnected &&
      badge.isConnected && pop.isConnected && composer.isConnected,
    wake(rev: unknown) {
      if (typeof rev !== "string" || !rev || life.signal.aborted) return;
      if (request && !requestUpdate && rev === wanted) return;
      wanted = rev;
      if (wanted === fetched) {
        readPending = false;
        if (request && !requestUpdate) {
          request.abort();
          request = undefined;
        }
        rebaselineNext = false;
        return;
      }
      readPending = true;
      schedule();
    },
    setProvisional,
    clearProvisional,
    reconnect,
    reset,
    dispose() {
      life.abort();
      reset();
    },
  };
}
