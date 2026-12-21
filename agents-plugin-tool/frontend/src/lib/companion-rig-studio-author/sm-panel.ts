// Rig Studio Mode D Inline State Machine Simulator: DOM over a SimSession.
//
// Mounted inline inside Pane ③ Mode D (#studioSim). Standard labels use
// js.companion.rig_studio.author.sim.* keys; input and brain presets use technical labels. The root carries data-status /
// data-script / data-busy / data-etag / data-playback for tests and styling.

import { mountClipMarkControls } from "./sm-clip-mark-controls.ts";
import type { StudioClipMarks } from "./sm-clip-mark-controls.ts";
import { mountSimEventControls } from "./sm-event-controls.ts";
import { createSandboxHost } from "../companion-state-machine/host.ts";
import type { BuiltinScenarioTable } from "../companion-state-machine/types.ts";
import { studioButton, studioNode, studioText } from "./inspector.ts";
import { SIM_GROUP_LABELS, SIM_PRESETS } from "./sm-presets.ts";
import type { SimPresetGroup } from "./sm-presets.ts";
import { createSimSession, STATE_MACHINE_CHANNEL, studioCatalog } from "./sm-session.ts";
import type { SimDeps, SimLogEntry, SimPack, SimSession, SimView } from "./sm-session.ts";

export type StudioSimulator = {
  session: SimSession;
  pack(info: SimPack | null): void;
  /** SSE state-machine-updated with the raw revision. */
  updated(etag: string): void;
  /** SSE state-machine-error, with the pack revision it carried. */
  error(message: string, etag?: string): void;
  /** Cancels simulator playback on the stage (tab switch, drawer close). */
  stop(): void;
  /** Mode D panel visibility: enables the live 20 Hz update loop only while active. */
  setActive(on: boolean): void;
  /** Highlights a matching event preset chip (Phase 3A navigation hook). */
  focusEvent(eventId?: string, stateLabel?: string): void;
  /** Current compact status badge string ("active"|"builtin"|"fallback"|"idle"|"loading"). */
  getStatus(): string;
  /** Subscribe to status badge changes (e.g. for Deck card badge). */
  onStatusChange(fn: () => void): void;
};

/** The real page: fetch, a sandboxed host, the stage channel, and the Studio's loaded globals. */
export function browserSimDeps(): SimDeps {
  let channel: BroadcastChannel | null = null;
  const globals = window as unknown as {
    WsCompanionBuiltins?: { scenarios?: BuiltinScenarioTable };
    WsCompanion?: { clipV2?: { catalog?(manifest: unknown): unknown } };
  };
  return {
    fetch: (url, init) => fetch(url, init),
    createHost: () => createSandboxHost(),
    broadcast(message) {
      try {
        channel ??= new BroadcastChannel(STATE_MACHINE_CHANNEL);
        channel.postMessage(message);
      } catch {
        // No channel: the docked stage reloads on its next pack load instead.
      }
    },
    now: () => Date.now(),
    builtins: () => globals.WsCompanionBuiltins?.scenarios ?? {},
    catalogOf: (manifest, table) => studioCatalog(globals.WsCompanion?.clipV2?.catalog?.(manifest), manifest, table),
  };
}

export type StudioSimDeps = SimDeps & {
  layeredCapture?: () => void;
  layeredBusy?: () => boolean;
};

const text = (key: string, ...args: (string | number)[]) => studioText(key, ...args);

const STATUS_KEYS: { [status: string]: string } = {
  idle: "js.companion.rig_studio.author.sim.status_idle",
  loading: "js.companion.rig_studio.author.sim.status_loading",
  active: "js.companion.rig_studio.author.sim.status_active",
  fallback: "js.companion.rig_studio.author.sim.status_fallback",
  builtin: "js.companion.rig_studio.author.sim.status_builtin",
};

export const QUICK_PRESET_IDS: readonly string[] = [
  "approval", "lead_replying", "turn_done", "error", "unread_mail",
  "voice_on", "voice_transcribing", "voice_off", "typing_on", "typing_off",
  "brain_working", "brain_waiting_subagent", "brain_bg_job", "brain_idle",
];
const CUSTOM_EXAMPLE = JSON.stringify({ kind: "lead:state_change", payload: { phase: "replying" } }, null, 2);

function section(titleKey: string, cls: string): { node: HTMLElement; body: HTMLElement } {
  const node = studioNode("section", "rsa-sim-section " + cls);
  node.append(studioNode("h3", "rsa-sim-title", text(titleKey)));
  const body = studioNode("div", "rsa-sim-body");
  node.append(body);
  return { node, body };
}

function logLine(entry: SimLogEntry): HTMLElement {
  const line = studioNode("li", "rsa-sim-log-" + entry.kind, entry.literal ? entry.key : text(entry.key, ...entry.args));
  line.dataset.kind = entry.kind;
  return line;
}

export function mountStudioSimulator(deps: StudioSimDeps = browserSimDeps(), clipMarks?: StudioClipMarks): StudioSimulator {
  const session = createSimSession(deps);
  const root = document.getElementById("studioSim");
  let currentStatus = "idle";
  const statusListeners: (() => void)[] = [];
  const allPresetButtons: HTMLButtonElement[] = [];
  let markControls: ReturnType<typeof mountClipMarkControls> | undefined;

  function focusEvent(eventId?: string, _stateLabel?: string): void {
    markControls?.sync();
    const wanted = String(eventId || "").trim().toLowerCase();
    for (const btn of allPresetButtons) {
      const id = String(btn.dataset.simPreset || "").toLowerCase();
      const match = !!wanted && (id === wanted || id.includes(wanted) || wanted.includes(id));
      btn.classList.toggle("rsa-sim-focused", match);
      if (match) btn.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    }
  }

  const simulator: StudioSimulator = {
    session,
    pack: info => void session.pack(info),
    updated: etag => void session.scriptUpdated(etag),
    error: (message, etag) => session.scriptError(message, etag),
    stop: () => session.stopPlayback(),
    setActive: on => { if (on) markControls?.sync(); session.setActive(on); },
    focusEvent,
    getStatus: () => currentStatus,
    onStatusChange(fn) { statusListeners.push(fn); },
  };
  if (!root) return simulator;

  markControls = mountClipMarkControls(session, clipMarks);
  allPresetButtons.push(markControls.button);

  // ── Inline Mode D Top Status & Primary Controls ──
  const top = studioNode("div", "rsa-sim-top");
  const status = studioNode("span", "rsa-sim-status");
  const engineText = studioNode("span", "rsa-sim-engine-text");
  const retry = studioButton(text("js.companion.rig_studio.author.sim.retry"), () => void session.retry());
  retry.dataset.simAction = "retry";
  const builtin = studioButton(text("js.companion.rig_studio.author.sim.start_builtin"), () => void session.startFromBuiltin(), "rs-tbtn rs-primary");
  builtin.dataset.simAction = "start-builtin";
  const run = studioButton("▶ " + text("js.companion.rig_studio.author.sim.run_sequence"), () => void session.sequence(), "rs-tbtn rs-primary");
  run.dataset.simAction = "sequence";
  const stop = studioButton(text("js.companion.rig_studio.author.sim.stop"), () => session.stopPlayback());
  stop.dataset.simAction = "stop";
  stop.hidden = true;
  const layered = studioButton(text("js.companion.rig_studio.author.sim.layered_capture"), () => deps.layeredCapture?.(), "rs-tbtn rs-primary");
  layered.dataset.simAction = "layered-capture";
  const verdict = studioNode("span", "rsa-sim-verdict");
  const playing = studioNode("span", "rsa-sim-playing");
  playing.setAttribute("role", "status");
  const skipNote = studioNode("span", "rsa-sim-flag");
  skipNote.setAttribute("role", "status");
  const summary = studioNode("span", "rsa-sim-summary");
  top.append(status, engineText, builtin, retry, run, stop, layered, verdict, playing, skipNote, summary);

  // ── Quick Canonical Event Chips ──
  const quickRow = studioNode("div", "rsa-sim-quick");
  for (const id of QUICK_PRESET_IDS) {
    const preset = SIM_PRESETS.find(p => p.id === id);
    if (!preset) continue;
    const btn = studioButton(preset.literalLabel ? preset.label : text(preset.label), () => void session.preset(preset), "rs-tbtn rsa-sim-chip");
    btn.dataset.simPreset = preset.id;
    allPresetButtons.push(btn);
    quickRow.append(btn);
  }

  // ── Left Column: Sequence Table & Last Intent Result ──
  const seqSec = section("js.companion.rig_studio.author.sim.sequence", "rsa-sim-sequence");
  const table = studioNode("table", "rsa-sim-table");
  const headRow = studioNode("tr");
  for (const key of [
    "js.companion.rig_studio.author.sim.col_step",
    "js.companion.rig_studio.author.sim.col_event",
    "js.companion.rig_studio.author.sim.col_intent",
    "js.companion.rig_studio.author.sim.col_ms",
    "js.companion.rig_studio.author.sim.col_fallback",
  ]) headRow.append(studioNode("th", "", text(key)));
  const thead = studioNode("thead");
  thead.append(headRow);
  const tbody = studioNode("tbody");
  table.append(thead, tbody);
  seqSec.body.append(table);

  const replay = (event: Event) => {
    const row = (event.target as HTMLElement).closest?.<HTMLElement>("tr[data-playable='true']");
    if (row && session.playRow(Number(row.dataset.index))) event.preventDefault();
  };
  tbody.addEventListener("click", replay);
  tbody.addEventListener("keydown", event => { if (event.key === "Enter" || event.key === " ") replay(event); });

  const result = section("js.companion.rig_studio.author.sim.result", "rsa-sim-result");
  const meta = studioNode("div", "rsa-sim-meta");
  const intent = studioNode("pre", "rsa-sim-pre");
  intent.id = "studioSimIntent";
  const warnings = studioNode("ul", "rsa-sim-warnings");
  result.body.append(meta, intent, warnings);

  const leftCol = studioNode("div", "rsa-sim-body");
  leftCol.append(seqSec.node, result.node);

  // ── Right Column: Expandable All Presets, Custom JSON, Context, Log ──
  const allPresetsDetails = studioNode("details", "rsa-sim-details");
  allPresetsDetails.append(studioNode("summary", "", text("js.companion.rig_studio.author.sim.presets")));
  const presetsWrap = studioNode("div", "rsa-sim-body");
  const groups = new Map<SimPresetGroup, HTMLElement>();
  for (const preset of SIM_PRESETS.filter(p => p.id !== "clip_mark")) {
    let row = groups.get(preset.group);
    if (!row) {
      const group = studioNode("div", "rsa-sim-group");
      group.append(studioNode("span", "rsa-sim-group-label", text(SIM_GROUP_LABELS[preset.group])));
      row = studioNode("div", "rsa-sim-chips");
      group.append(row);
      presetsWrap.append(group);
      groups.set(preset.group, row);
    }
    const button = studioButton(preset.literalLabel ? preset.label : text(preset.label), () => void session.preset(preset), "rs-tbtn rsa-sim-chip");
    button.dataset.simPreset = preset.id;
    allPresetButtons.push(button);
    row.append(button);
  }
  allPresetsDetails.append(presetsWrap);

  const customDetails = studioNode("details", "rsa-sim-details");
  customDetails.append(studioNode("summary", "", text("js.companion.rig_studio.author.sim.custom")));
  const json = studioNode("textarea", "rsa-sim-json");
  json.id = "studioSimJson";
  json.spellcheck = false;
  json.value = CUSTOM_EXAMPLE;
  json.setAttribute("aria-label", text("js.companion.rig_studio.author.sim.custom"));
  const reject = studioNode("p", "rsa-sim-reject");
  reject.setAttribute("role", "alert");
  const dispatch = studioButton(text("js.companion.rig_studio.author.sim.dispatch"), () => void session.custom(json.value));
  dispatch.dataset.simAction = "dispatch";
  customDetails.append(json, reject, dispatch);

  const ctxBox = studioNode("details", "rsa-sim-details");
  const ctxPre = studioNode("pre", "rsa-sim-pre");
  ctxBox.append(studioNode("summary", "", text("js.companion.rig_studio.author.sim.ctx")), ctxPre);

  const logBox = studioNode("details", "rsa-sim-details");
  const logList = studioNode("ol", "rsa-sim-log");
  logList.id = "studioSimLog";
  logBox.append(studioNode("summary", "", text("js.companion.rig_studio.author.sim.log")), logList);

  const rightCol = studioNode("div", "rsa-sim-body");
  rightCol.append(markControls.node, allPresetsDetails, mountSimEventControls(session), customDetails, ctxBox, logBox);

  const grid = studioNode("div", "rsa-sim-grid");
  grid.append(leftCol, rightCol);

  root.replaceChildren(top, quickRow, grid);

  let shownLog: SimLogEntry | undefined;
  function render(view: SimView): void {
    const state = view.state.status;
    const shown = view.pack && view.hasScript === false ? "builtin" : state;
    const statusChanged = shown !== currentStatus;
    currentStatus = shown;
    root!.dataset.status = shown;
    root!.dataset.script = view.hasScript === null ? "unknown" : view.hasScript ? "yes" : "no";
    root!.dataset.busy = String(view.busy);
    root!.dataset.etag = view.etag;
    root!.dataset.contract = view.contract ?? "";
    root!.dataset.pendingSwap = String(view.pendingLaptopSwap);
    status.textContent = text(STATUS_KEYS[shown] ?? STATUS_KEYS["idle"]!);
    status.dataset.status = shown;
    engineText.textContent = !view.pack ? ""
      : view.hasScript ? text("js.companion.rig_studio.author.sim.engine_script")
      : view.hasScript === false ? text(view.pack.editable ? "js.companion.rig_studio.author.sim.engine_builtin"
        : "js.companion.rig_studio.author.sim.engine_builtin_fork") : "";
    builtin.hidden = !(view.pack?.editable && view.hasScript === false);
    retry.hidden = state !== "fallback";
    for (const button of [builtin, retry, run, dispatch, ...allPresetButtons.filter(b => b !== markControls?.button)]) {
      button.disabled = view.busy || !view.pack;
    }
    const layeredBaseDisabled = view.busy || !view.pack || !deps.layeredCapture;
    layered.dataset.baseDisabled = String(layeredBaseDisabled);
    layered.disabled = layeredBaseDisabled || !!deps.layeredBusy?.();

    reject.hidden = !view.rejection;
    reject.textContent = view.rejection ? text("js.companion.rig_studio.author.sim.rejected", text(view.rejection.key, ...view.rejection.args)) : "";

    const last = view.last;
    meta.replaceChildren();
    if (last) {
      meta.append(studioNode("span", "rsa-sim-source", last.source),
        studioNode("span", "", text("js.companion.rig_studio.author.sim.duration", last.durationMs.toFixed(2))));
      if (last.fallback) meta.append(studioNode("span", "rsa-sim-flag", text("js.companion.rig_studio.author.sim.fallback_flag")));
    }
    const payload = last?.intent ?? last?.mixer ?? null;
    intent.textContent = !last ? "" : payload ? JSON.stringify(payload, null, 2) : text("js.companion.rig_studio.author.sim.no_intent");
    intent.dataset.empty = String(!payload);
    warnings.replaceChildren(...(last?.warnings ?? []).map(warning => studioNode("li", "", warning)));
    ctxPre.textContent = JSON.stringify(view.ctx, null, 2);

    const report = view.sequence;
    verdict.textContent = !report ? "" : report.ok ? text("js.companion.rig_studio.author.sim.sequence_ok", report.rows.length)
      : text("js.companion.rig_studio.author.sim.sequence_failed", report.errors.length);
    verdict.dataset.ok = report ? String(report.ok) : "";
    const play = view.playback;
    const isPlayable = (row: { intent: unknown; mixer?: unknown }) =>
      Boolean(row.intent || (row.mixer && typeof row.mixer === "object" && !("fallback" in row.mixer)));
    const produced = report?.rows.filter(isPlayable).length ?? 0;
    summary.textContent = report ? text("js.companion.rig_studio.author.sim.sequence_intents", produced, report.rows.length) : "";
    stop.hidden = play.mode === "idle";
    playing.textContent = play.mode === "sequence" ? text("js.companion.rig_studio.author.sim.playing_step", play.step, play.total)
      : (play.mode === "intent" || play.mode === "update") ? text("js.companion.rig_studio.author.sim.playing_intent") : "";
    root!.dataset.playback = play.mode;
    const noClip = (count: number) => text("js.companion.rig_studio.author.sim.no_clip", count);
    const skipOf = (row: number | null) => view.skips.find(skip => skip.row === row)?.count ?? 0;
    skipNote.hidden = !skipOf(null);
    skipNote.textContent = skipOf(null) ? noClip(skipOf(null)) : "";
    tbody.replaceChildren(...(report?.rows ?? []).map(row => {
      const tr = studioNode("tr", row.fallback ? "rsa-sim-row-fallback" : "");
      tr.dataset.kind = row.kind;
      tr.dataset.index = String(row.index);
      tr.dataset.active = String(play.mode !== "idle" && play.row === row.index);
      const playable = isPlayable(row);
      if (playable) {
        tr.dataset.playable = "true";
        tr.tabIndex = 0;
      }
      const unplayed = skipOf(row.index);
      if (unplayed) tr.dataset.skipped = "true";
      const notes = [playable ? text("js.companion.rig_studio.author.sim.row_replay") : "", unplayed ? noClip(unplayed) : "", row.warnings.join("\n")].filter(Boolean);
      if (notes.length) {
        tr.title = notes.join(" — ");
        if (playable) tr.setAttribute("aria-label", tr.title);
      }
      tr.append(studioNode("td", "", String(row.index)), studioNode("td", "", row.kind),
        studioNode("td", "", (row.summary || "—") + (unplayed ? " ⚠" : "")), studioNode("td", "", row.durationMs.toFixed(2)),
        studioNode("td", "", row.fallback ? "✕" : ""));
      return tr;
    }));

    const tail = view.log.at(-1);
    if (tail !== shownLog || logList.childElementCount !== view.log.length) {
      logList.replaceChildren(...view.log.map(logLine));
      shownLog = tail;
      logList.scrollTop = logList.scrollHeight;
    }
    if (statusChanged) {
      for (const fn of statusListeners) fn();
    }
  }
  session.onChange(render);
  render(session.view());
  return simulator;
}
