// Inline workflow-mode mismatch banner for a hosted lead session.
//
// Each live lead session pins the effective workflow mode it launched with
// (`workflow_mode_applied`). When `workflow.mode` changes mid-session and the
// live effective mode diverges (`workflow_mode_stale === true`), this compact
// tonal `.bpcard` appears inside `#convo` immediately before `#qcbox`, offering
// a forced-rotation compaction apply (`POST /agents/<id>/apply-workflow-mode`)
// or dismissal ("Later") for the current `(applied, effective)` pair.
//
// Built as the classic global `window.WsWorkflowModeBanner`; dashboard-leads.js
// owns one controller per page, feeds it both event-driven head updates and
// `GET /agents/<id>` state updates, and resets it on session swaps. Drawing
// runs through the layout scheduler with zero polling timers.

import { COMPACTION_HOLD_MS, holdConfirm, type HoldController } from "./lib/hold-confirm.ts";
import { layoutSchedulerFor, type LayoutScheduler } from "./lib/layout-scheduler.ts";

/** Lead state fields read from GET /agents/:id or projected from #r-head. */
export interface WorkflowModeBannerState {
  id?: string;
  lead?: boolean;
  is_child?: boolean;
  status?: string;
  compacting?: boolean;
  can_control?: boolean;
  workflow_mode_applied?: string;
  workflow_mode_effective?: string;
  workflow_mode_stale?: boolean;
  workflow_mode_fallback?: boolean;
  [key: string]: unknown;
}

/** Response JSON from POST /agents/:id/apply-workflow-mode. */
export interface WorkflowModeApplyResult {
  ok?: boolean;
  status?: string;
  from_mode?: string;
  to_mode?: string;
  mode?: string;
}

export interface WorkflowModeBannerView {
  readonly sessionId: string;
  readonly applied: string;
  readonly effective: string;
  readonly fallback: boolean;
  readonly compacting: boolean;
  /** Pair identity for dismissal: holds until reverted or target changes. */
  readonly pairKey: string;
  /** Render signature covering every drawn attribute. */
  readonly sig: string;
}

export interface WorkflowModeHeadContext {
  readonly rid: string;
  readonly hosted: boolean;
  readonly handed: boolean;
  readonly isChild: boolean;
  readonly canControl: boolean;
}

export type WorkflowModeApplyDone = (
  status: number,
  value: WorkflowModeApplyResult | null,
  text: string,
) => void;

export interface WorkflowModeBannerHost {
  readonly doc: Document;
  /** Element the banner is inserted before (`#qcbox`). */
  anchor(): HTMLElement | null;
  t(key: string, ...args: string[]): string;
  /** POST /agents/<page session>/apply-workflow-mode with `{ expected_mode }`. */
  post(body: Record<string, unknown>, done: WorkflowModeApplyDone): void;
  /** Guard for the page session at call time; false once the page swapped. */
  current(): () => boolean;
  /** Re-read the authoritative lead state after apply or conflict. */
  refresh(): void;
  /** Format a non-conflict error status/text for display. */
  formatError?(status: number, text: string): string;
  error(status: number, text: string): void;
  pinned(): boolean;
  queuePin(): void;
}

export interface WorkflowModeBannerController {
  /** Update from authoritative GET /agents/:id state (or null on 404/gone). */
  draw(st: WorkflowModeBannerState | null | undefined): void;
  /** Update immediately from an event-driven #r-head swap or initial render. */
  drawHead(headState: WorkflowModeBannerState | null | undefined): void;
  /** Forget the session: cancel scheduled work, clear DOM, invalidate callbacks. */
  reset(): void;
  dispose(): void;
}

type BannerNoticeKind = "mismatch" | "busy" | "conflict" | "error";

interface BannerNotice {
  readonly kind: BannerNoticeKind;
  readonly text: string;
}

const OWNER = "workflow-mode-banner";

function trimMode(raw: unknown): string {
  return typeof raw === "string" ? raw.trim() : "";
}

/**
 * Pure projection of a lead state into the banner view, or null when the
 * banner must stay hidden.
 *
 * Go serializes false booleans with `omitempty`, so `workflow_mode_stale` is
 * omitted (undefined) when false — including for never-started / no-evidence
 * leads and plain-folder fallback sessions. Always gate strictly on
 * `workflow_mode_stale === true`; never infer staleness from `applied !== effective`.
 */
export function workflowModeBannerView(
  st: WorkflowModeBannerState | null | undefined,
): WorkflowModeBannerView | null {
  if (!st || st.lead !== true || st.is_child === true) return null;
  if (st.status === "closed" || st.status === "handed_off") return null;
  if (st.can_control !== true) return null;
  if (st.workflow_mode_stale !== true) return null;
  const applied = trimMode(st.workflow_mode_applied);
  const effective = trimMode(st.workflow_mode_effective);
  if (!applied || !effective || applied === effective) return null;
  const sessionId = typeof st.id === "string" ? st.id : "";
  const fallback = st.workflow_mode_fallback === true;
  const compacting = st.compacting === true;
  const pairKey = JSON.stringify([sessionId, applied, effective]);
  const sig = JSON.stringify([pairKey, compacting, fallback]);
  return { sessionId, applied, effective, fallback, compacting, pairKey, sig };
}

/**
 * Extracts a banner state projection from the rendered `#r-head` region.
 * Returns null when the page is not an eligible hosted controllable lead or
 * `#r-head .tph-id` is absent.
 */
export function workflowModeStateFromHead(
  doc: Document | null | undefined,
  ctx: WorkflowModeHeadContext,
): WorkflowModeBannerState | null {
  if (!doc || !ctx.hosted || ctx.handed || ctx.isChild || !ctx.canControl) return null;
  if (typeof doc.querySelector !== "function") return null;
  const headEl = doc.querySelector("#r-head .tph-id");
  if (!headEl) return null;
  const applied = trimMode(headEl.getAttribute("data-workflow-mode-applied"));
  const effective = trimMode(headEl.getAttribute("data-workflow-mode-effective"));
  const stale = headEl.getAttribute("data-workflow-mode-stale") === "1";
  const fallback = headEl.getAttribute("data-workflow-mode-fallback") === "1";
  const compacting =
    headEl.getAttribute("data-compacting") === "1" ||
    !!doc.querySelector("#r-head .phase.compacting");
  return {
    id: ctx.rid,
    lead: true,
    is_child: false,
    status: "idle",
    can_control: true,
    compacting,
    workflow_mode_applied: applied,
    workflow_mode_effective: effective,
    workflow_mode_stale: stale,
    workflow_mode_fallback: fallback,
  };
}

/** Request payload for POST /agents/<id>/apply-workflow-mode (strict decode). */
export function workflowModeApplyBody(expectedMode: string): { expected_mode: string } {
  return { expected_mode: trimMode(expectedMode) };
}

function classifyConflict(text: string): BannerNoticeKind {
  const token = text.trim();
  if (token === "expected_mode_mismatch") return "mismatch";
  if (token === "conversation_busy") return "busy";
  return "conflict";
}

function localizedModeName(host: WorkflowModeBannerHost, mode: string): string {
  const key = "js.workflow.mode." + mode + ".title";
  const label = host.t(key);
  return label && label !== key ? label : mode;
}

export function createWorkflowModeBanner(
  host: WorkflowModeBannerHost,
): WorkflowModeBannerController {
  const doc = host.doc;
  let st: WorkflowModeBannerState | null = null;
  let el: HTMLElement | null = null;
  let applyHold: HoldController | undefined;
  let drawnSig = "";
  let dismissedPair = "";
  let clearedPair = "";
  let queuedPair = "";
  let pending = false;
  let notice: BannerNotice | null = null;
  let gen = 0;
  let seq = 0;
  let disposed = false;

  function scheduler(): LayoutScheduler | null {
    return layoutSchedulerFor(doc.defaultView);
  }

  function releaseHold(): void {
    applyHold?.destroy();
    applyHold = undefined;
  }

  function remove(): void {
    releaseHold();
    if (el) el.remove();
    el = null;
    drawnSig = "";
  }

  function schedule(): void {
    if (disposed) return;
    const s = scheduler();
    if (!s) return;
    const myGen = ++gen;
    s.readPhase(() => {
      if (disposed || myGen !== gen) return;
      const view = workflowModeBannerView(st);
      const anchor = host.anchor();
      const anchorLive = !!(anchor && anchor.parentNode);
      const pin = host.pinned();
      s.writePhase(() => {
        if (disposed || myGen !== gen) return;
        render(view, anchorLive ? anchor : null, pin);
      }, { owner: OWNER, key: "card", gen: myGen });
    }, { owner: OWNER, key: "card", gen: myGen });
  }

  function reconcileState(next: WorkflowModeBannerState | null, authoritative: boolean): void {
    st = next;
    const view = workflowModeBannerView(st);
    if (!view) {
      dismissedPair = "";
      clearedPair = "";
      queuedPair = "";
      notice = null;
      return;
    }
    if (dismissedPair && dismissedPair !== view.pairKey) dismissedPair = "";
    if (clearedPair && clearedPair !== view.pairKey) clearedPair = "";
    if (queuedPair && queuedPair !== view.pairKey) queuedPair = "";
    if (queuedPair && (view.compacting || authoritative)) {
      // Once authoritative state settles (compacting true or false) or head
      // reflects compacting, let `view.compacting` own the busy indicator so a
      // failed rotation never leaves the button stuck disabled.
      queuedPair = "";
    }
    if (notice && notice.kind === "mismatch" && !pending) {
      // Clear a prior target-mismatch notice once the pair changes.
      const prevPair = noticePair;
      if (prevPair && prevPair !== view.pairKey) {
        notice = null;
        noticePair = "";
      }
    }
  }

  let noticePair = "";

  function activeActionInCard(): string {
    const active = doc.activeElement as Element | null;
    if (!active || !el || !el.contains(active)) return "";
    return active.getAttribute("data-wm-act") || "__card__";
  }

  function restoreFocus(action: string): void {
    if (!action || !el) return;
    if (action !== "__card__") {
      const btn = el.querySelector<HTMLButtonElement>(`button[data-wm-act="${action}"]`);
      if (btn && !btn.disabled) {
        btn.focus();
        return;
      }
      // Keep focus on the card container while the clicked action is temporarily
      // disabled so a second Enter never accidentally triggers "Later".
      el.focus();
      return;
    }
    const first = el.querySelector<HTMLButtonElement>("button:not(:disabled)");
    (first || el).focus();
  }

  function render(
    view: WorkflowModeBannerView | null,
    anchor: HTMLElement | null,
    pin: boolean,
  ): void {
    if (disposed) return;
    if (!view || !anchor || !anchor.parentNode || dismissedPair === view.pairKey || clearedPair === view.pairKey) {
      remove();
      return;
    }
    const busy = pending || view.compacting || queuedPair === view.pairKey;
    const sig = JSON.stringify([view.sig, busy, notice ? notice.kind + ":" + notice.text : ""]);
    if (el && el.isConnected && drawnSig === sig) {
      return;
    }

    const prevFocus = activeActionInCard();
    const appliedLabel = localizedModeName(host, view.applied);
    const effectiveLabel = localizedModeName(host, view.effective);
    const titleText = host.t("js.workflow_mode.banner.title");

    const card = doc.createElement("div");
    card.className = "bpcard wmcard" + (busy ? " is-busy" : "");
    card.setAttribute("role", "region");
    card.setAttribute("aria-label", titleText);
    card.setAttribute("data-workflow-mode-banner", "1");
    card.setAttribute("data-workflow-mode-applied", view.applied);
    card.setAttribute("data-workflow-mode-effective", view.effective);
    if (view.fallback) card.setAttribute("data-workflow-mode-fallback", "1");
    card.tabIndex = -1;

    const head = card.appendChild(doc.createElement("div"));
    head.className = "bph wmh";
    const title = head.appendChild(doc.createElement("span"));
    title.className = "wm-title";
    title.textContent = titleText;
    const pair = head.appendChild(doc.createElement("span"));
    pair.className = "wm-modes";
    pair.textContent = `${appliedLabel} → ${effectiveLabel}`;

    const body = card.appendChild(doc.createElement("div"));
    body.className = "bpb wmb";
    body.textContent = host.t("js.workflow_mode.banner.body", appliedLabel, effectiveLabel);

    if (notice) {
      const err = card.appendChild(doc.createElement("div"));
      err.className = "wm-err";
      err.setAttribute("role", "alert");
      err.setAttribute("aria-live", "polite");
      err.setAttribute("data-wm-error", notice.kind);
      err.textContent = notice.text;
    }

    const acts = card.appendChild(doc.createElement("div"));
    acts.className = "bpa wma";

    const applyBtn = acts.appendChild(doc.createElement("button"));
    applyBtn.type = "button";
    applyBtn.className = "bp-go";
    applyBtn.setAttribute("data-wm-act", "apply");
    applyBtn.textContent = host.t(
      busy ? "js.workflow_mode.banner.applying" : "js.workflow_mode.banner.apply",
    );
    // An armed hold must not outlive the card it was started on.
    releaseHold();
    const holdHint = host.t("js.hold.hint");
    applyHold = doc.defaultView ? holdConfirm(doc.defaultView)?.attach(applyBtn, {
      duration: COMPACTION_HOLD_MS,
      rejectText: holdHint,
      onConfirm: (_, held) => { if (held) confirmApply(view); },
    }) : undefined;
    // Without the hold control, applying stays off rather than firing on a click.
    applyBtn.disabled = busy || !applyHold;
    if (busy) applyBtn.setAttribute("aria-busy", "true");
    else if (applyHold) {
      applyBtn.setAttribute("title", holdHint);
      applyBtn.setAttribute("aria-description", holdHint);
    }

    const laterBtn = acts.appendChild(doc.createElement("button"));
    laterBtn.type = "button";
    laterBtn.className = "bp-later";
    laterBtn.setAttribute("data-wm-act", "later");
    laterBtn.textContent = host.t("js.workflow_mode.banner.later");

    if (el && el.isConnected) el.replaceWith(card);
    else anchor.parentNode.insertBefore(card, anchor);
    el = card;
    drawnSig = sig;
    if (prevFocus) restoreFocus(prevFocus);
    if (pin) host.queuePin();
  }

  // Submits the mode shown on the held card. A target that changed before the
  // next draw is then refused by the server instead of being applied unseen.
  function confirmApply(shown: WorkflowModeBannerView): void {
    const now = workflowModeBannerView(st);
    if (!now || now.compacting || now.sessionId !== shown.sessionId) return;
    if (dismissedPair === shown.pairKey || clearedPair === shown.pairKey) return;
    submitApply(shown);
  }

  function submitApply(view: WorkflowModeBannerView): void {
    if (disposed || pending || view.compacting || queuedPair === view.pairKey) return;
    const live = host.current();
    const mine = ++seq;
    const targetPair = view.pairKey;
    pending = true;
    notice = null;
    noticePair = "";
    schedule();

    host.post(workflowModeApplyBody(view.effective), (status, value, text) => {
      if (disposed || mine !== seq || !live()) return;
      pending = false;
      if (status === 200 && value && value.ok === true) {
        if (value.status === "already_applied") {
          clearedPair = targetPair;
          queuedPair = "";
          notice = null;
          noticePair = "";
          host.refresh();
          schedule();
          return;
        }
        if (value.status === "queued") {
          queuedPair = targetPair;
          notice = null;
          noticePair = "";
          host.refresh();
          schedule();
          return;
        }
      }
      if (status === 409) {
        const kind = classifyConflict(text || "");
        const msgKey =
          kind === "mismatch"
            ? "js.workflow_mode.banner.conflict_mismatch"
            : kind === "busy"
              ? "js.workflow_mode.banner.conflict_busy"
              : "js.workflow_mode.banner.conflict_generic";
        notice = { kind, text: host.t(msgKey) };
        noticePair = targetPair;
        host.refresh();
        schedule();
        return;
      }
      const errText =
        typeof host.formatError === "function"
          ? host.formatError(status, text || "")
          : (text || "").trim() || (status ? `HTTP ${status}` : host.t("js.workflow_mode.banner.conflict_generic"));
      notice = { kind: "error", text: errText };
      noticePair = targetPair;
      host.error(status, text || "");
      if (status === 400) host.refresh();
      schedule();
    });
  }

  function dismissCurrent(): void {
    const view = workflowModeBannerView(st);
    if (!view) return;
    dismissedPair = view.pairKey;
    notice = null;
    noticePair = "";
    schedule();
  }

  function onClick(e: Event): void {
    const t = e.target as Element | null;
    const b = t && t.closest ? t.closest<HTMLButtonElement>("button[data-wm-act]") : null;
    if (!b || b.disabled || !el || !el.contains(b)) return;
    if (b.getAttribute("data-wm-act") === "later") dismissCurrent();
  }

  function onKeyDown(e: Event): void {
    const ke = e as KeyboardEvent;
    if (ke.key !== "Escape" || ke.isComposing) return;
    const target = ke.target as Element | null;
    if (!el || !target || !el.contains(target)) return;
    ke.preventDefault();
    ke.stopPropagation();
    dismissCurrent();
  }

  doc.addEventListener("click", onClick);
  doc.addEventListener("keydown", onKeyDown);

  function reset(): void {
    seq++;
    gen++;
    st = null;
    dismissedPair = "";
    clearedPair = "";
    queuedPair = "";
    pending = false;
    notice = null;
    noticePair = "";
    scheduler()?.cancelOwner(OWNER);
    remove();
  }

  return {
    draw(next) {
      reconcileState(next || null, true);
      schedule();
    },
    drawHead(headState) {
      reconcileState(headState || null, false);
      schedule();
    },
    reset,
    dispose() {
      reset();
      disposed = true;
      doc.removeEventListener("click", onClick);
      doc.removeEventListener("keydown", onKeyDown);
    },
  };
}
