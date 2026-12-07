import assert from "node:assert/strict";
import { test } from "node:test";
import { sanitizeEvent } from "../companion-state-machine/dto.ts";
import { QUICK_PRESET_IDS } from "./sm-panel.ts";
import { clockAtHour, explainEvent, parseCustomEvent, presetEvent, SIM_GROUP_LABELS, SIM_PRESETS } from "./sm-presets.ts";

const NOW = new Date(2026, 5, 3, 12, 30).getTime();

test("every event preset maps to an event the allowlist accepts unchanged", () => {
  const ids = new Set<string>();
  for (const preset of SIM_PRESETS) {
    assert.ok(!ids.has(preset.id), "unique id " + preset.id);
    ids.add(preset.id);
    if (!preset.literalLabel) assert.match(preset.label, /^js\.companion\.rig_studio\.author\.sim\.preset_/);
    assert.ok(SIM_GROUP_LABELS[preset.group]);
    if (preset.clockHour !== undefined) {
      assert.equal(presetEvent(preset, NOW), null, preset.id + " is a clock preset");
      continue;
    }
    const raw = presetEvent(preset, NOW);
    assert.ok(raw, preset.id);
    const clean = sanitizeEvent(raw);
    assert.ok(clean, preset.id + " sanitizes");
    assert.equal(clean.kind, preset.event!.kind);
    assert.equal(clean.atMs, NOW);
    for (const [key, value] of Object.entries(preset.event!.payload)) {
      assert.deepEqual((clean.payload as Record<string, unknown>)[key], key === "lastTypedMs" ? NOW : value, preset.id + "." + key + " survives sanitizing");
    }
  }
  const required = ["lead_thinking", "lead_tool", "lead_replying", "lead_idle", "approval", "error", "turn_done",
    "subagent_spawn", "subagent_return", "unread_mail", "other_done", "scroll", "hover", "window_mode",
    "morning", "afternoon", "evening", "night", "voice_on", "voice_transcribing", "voice_off", "typing_on", "typing_off",
    "brain_working", "brain_waiting_subagent", "brain_bg_job", "brain_idle",
    "alert_fired", "alert_dismissed", "alarm_state", "messenger_open", "messenger_close", "messenger_read",
    "route_change", "focus_change", "session_compacted", "session_streaming", "mail_sent", "daemon_reloaded",
    "message_send", "brain_state", "session_switch", "clip_mark",
    "poke_knock_startle", "poke_wakeup_jolt", "poke_annoyed_tap"];
  assert.deepEqual([...ids].sort(), required.sort());
});

test("clock presets move ctx to their local hour on the same day", () => {
  const hours = SIM_PRESETS.filter(preset => preset.clockHour !== undefined).map(preset => preset.clockHour);
  assert.deepEqual(hours, [8, 14, 19, 23]);
  const at = new Date(clockAtHour(NOW, 19));
  assert.equal(at.getHours(), 19);
  assert.equal(at.getMinutes(), 0);
  assert.equal(at.getDate(), new Date(NOW).getDate());
});

test("custom events: accepted events are stamped and report stripped keys", () => {
  const ok = parseCustomEvent(JSON.stringify({ kind: "ui:scroll", payload: { scrollVelocity: 12, secret: "x" } }), NOW);
  assert.ok(ok.ok);
  assert.equal(ok.event.atMs, NOW, "a missing atMs is stamped");
  assert.deepEqual(ok.event.payload, { scrollVelocity: 12 });
  assert.deepEqual(ok.stripped, ["secret"]);
  const explicit = explainEvent({ kind: "lead:turn_done", atMs: 5, payload: { phase: "idle" } }, NOW);
  assert.ok(explicit.ok);
  assert.equal(explicit.event.atMs, 5);
});

test("custom events: each rejection names its reason", () => {
  const reasonOf = (text: string) => {
    const checked = parseCustomEvent(text, NOW);
    assert.equal(checked.ok, false, text);
    return checked.ok ? null : checked.reason;
  };
  assert.equal(reasonOf("{nope")!.key, "js.companion.rig_studio.author.sim.reject_json");
  assert.ok(reasonOf("{nope")!.args[0]);
  assert.deepEqual(reasonOf("[1]"), { key: "js.companion.rig_studio.author.sim.reject_shape", args: [] });
  assert.deepEqual(reasonOf("null"), { key: "js.companion.rig_studio.author.sim.reject_shape", args: [] });
  assert.deepEqual(reasonOf(JSON.stringify({ kind: "lead:dance" })), { key: "js.companion.rig_studio.author.sim.reject_kind", args: ["lead:dance"] });
  assert.deepEqual(reasonOf(JSON.stringify({ kind: "ui:scroll", atMs: "soon" })), { key: "js.companion.rig_studio.author.sim.reject_at", args: [] });
  assert.deepEqual(reasonOf(JSON.stringify({ kind: "ui:scroll", payload: [1] })), { key: "js.companion.rig_studio.author.sim.reject_payload", args: [] });
  assert.deepEqual(reasonOf(JSON.stringify({ kind: "lead:state_change", payload: { phase: "dancing" } })),
    { key: "js.companion.rig_studio.author.sim.reject_field", args: ["phase", "lead:state_change"] });
  assert.deepEqual(reasonOf(JSON.stringify({ kind: "ui:scroll", payload: { scrollVelocity: "fast" } })),
    { key: "js.companion.rig_studio.author.sim.reject_field", args: ["scrollVelocity", "ui:scroll"] });
});


test("input presets dispatch bounded events with matching context", () => {
  for (const id of ["voice_on", "voice_transcribing", "voice_off", "typing_on", "typing_off"]) {
    const preset = SIM_PRESETS.find(p => p.id === id)!;
    const event = presetEvent(preset, NOW)!;
    assert.deepEqual(sanitizeEvent(event), event);
    const channel = id.startsWith("voice") ? "voice" : "typing";
    assert.deepEqual({ ...preset.ctx?.input?.[channel] as object, ...(channel === "typing" ? { lastTypedMs: NOW } : {}) }, event.payload);
  }
});

test("brain presets dispatch brain:phase with matching ctx.brain, leave ctx.lead untouched, and appear in quick presets", () => {
  const expected: Record<string, { prev: string; next: string; runningSubagents: number; runningExecJobs: number }> = {
    brain_working: { prev: "idle", next: "working", runningSubagents: 0, runningExecJobs: 0 },
    brain_waiting_subagent: { prev: "working", next: "waiting_subagent", runningSubagents: 1, runningExecJobs: 0 },
    brain_bg_job: { prev: "working", next: "bg_job", runningSubagents: 0, runningExecJobs: 1 },
    brain_idle: { prev: "working", next: "idle", runningSubagents: 0, runningExecJobs: 0 },
  };
  for (const [id, payload] of Object.entries(expected)) {
    const preset = SIM_PRESETS.find(p => p.id === id)!;
    assert.equal(preset.literalLabel, true);
    assert.equal(preset.group, "signals");
    assert.equal(preset.ctx?.lead, undefined);
    assert.ok(QUICK_PRESET_IDS.includes(id), id + " is in QUICK_PRESET_IDS");
    const event = presetEvent(preset, NOW)!;
    assert.deepEqual(sanitizeEvent(event), event);
    assert.deepEqual(event.payload, payload);
    assert.deepEqual(preset.ctx?.brain, {
      phase: payload.next,
      runningSubagents: payload.runningSubagents,
      runningExecJobs: payload.runningExecJobs,
    });
  }
  for (const id of QUICK_PRESET_IDS) {
    assert.ok(SIM_PRESETS.some(p => p.id === id), id + " exists in SIM_PRESETS");
  }
  const checked = explainEvent({
    kind: "brain:phase",
    payload: { prev: "idle", next: "working", runningSubagents: 0, runningExecJobs: 0, secret: "x" },
  }, NOW);
  assert.ok(checked.ok);
  assert.deepEqual(checked.stripped, ["secret"]);
  const bad = explainEvent({ kind: "brain:phase", payload: { prev: "thinking", next: "working" } }, NOW);
  assert.deepEqual(bad, { ok: false, reason: { key: "js.companion.rig_studio.author.sim.reject_field", args: ["prev", "brain:phase"] } });
});
