const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const PACK = path.join(__dirname, "assets/companion/default-pack");
const SOURCE = fs.readFileSync(path.join(PACK, "state-machine.js"), "utf8");
const BODY = ["holdingPhone", "slackingOnPhone", "asleep", "deepAsleep", "idleStage", "idleBreakFlip"];
const event = (kind, payload = {}) => ({ kind, payload });

function fixture(phase = "idle", initial = {}) {
  const sandbox = vm.createContext({});
  vm.runInContext(SOURCE.replace(/^export function update/m, "function update"), sandbox);
  const update = vm.runInContext("update", sandbox);
  const ctx = {
    brain: { phase }, lead: { phase: "idle" },
    ui: { clockMs: new Date(2026, 11, 7, 12).getTime() },
  };
  Object.assign(ctx, initial);
  let current;
  const emissions = [];
  const inspect = expression => JSON.parse(vm.runInContext(`JSON.stringify(${expression})`, sandbox));
  const run = code => vm.runInContext(code, sandbox);
  function tick(dt = 0, events = []) {
    ctx.ui.clockMs += dt;
    const out = update(dt, events, ctx);
    if (out) {
      current = JSON.parse(JSON.stringify(out));
      emissions.push(current);
    }
    return current;
  }
  const send = (kind, payload) => tick(0, [event(kind, payload)]);
  const idle = idleMs => send("ui:idle", { idleMs });
  function brain(next, replying = false) {
    ctx.brain.phase = next;
    ctx.brain.replying = replying;
    return send("brain:phase", { next, replying });
  }
  const body = () => Object.fromEntries(BODY.map(key => [key, inspect(`state.${key}`)]));
  tick();
  return { tick, send, idle, brain, body, inspect, run, ctx, emissions, current: () => current };
}

function phaseOptions(f, options) {
  // Exercise admission with a configured cooldown/priority. Production phase
  // edges currently have no cooldown and outrank the other event handlers.
  f.run(`const originalPhase = handleBrainPhase;
    handleBrainPhase = (...args) => {
      const candidate = originalPhase(...args);
      return candidate && Object.assign(candidate, ${JSON.stringify(options)});
    };`);
}

test("classified knocks use finite directions, retain the working base, then restore base gaze", () => {
  for (const phase of ["idle", "working"]) {
    const f = fixture(phase);
    if (phase === "idle") {
      f.ctx.lead.phase = "tool";
      f.send("lead:state_change", { next: "tool" });
    }
    const out = f.send("ui:pointer", { action: "poke", knock: {
      kind: "knock_startle", count: 1, dirX: -0.75, dirY: 0.25,
    }});
    assert.deepEqual(out.gaze, { target: "dir", x: -0.75, y: 0.25 });
    assert.equal(out.base.clip, phase === "working" ? "phone_browse" : "laptop_work");
    assert.equal(out.overlays[0].clip, "knock_startle");
    assert.notEqual(f.tick(5000).gaze?.target, "dir");
  }
  for (const coords of [{}, { dirX: 0.1 }, { dirX: NaN, dirY: 0 }, { dirX: 0, dirY: Infinity }]) {
    const f = fixture();
    assert.equal(f.send("ui:pointer", { action: "poke", knock: {
      kind: "wakeup_jolt", count: 1, ...coords,
    }}).gaze, "camera");
  }
});

test("both dedupe keys serialize directional coordinates and optional weight by value", () => {
  for (const clip of ["knock_startle", "idle"]) {
    const f = fixture();
    f.run(`state.queue = [loopStep("${clip}", { gaze: {target:"dir",x:0.2,y:-0.4} })]; state.emittedKey = "";`);
    assert.ok(f.run("buildMixerState()"));
    assert.match(f.inspect("state.emittedKey"), /\|0\.2,-0\.4,\|/);
    assert.equal(f.run("buildMixerState()"), null);
    f.run("state.queue[0].gaze.x = -0.6;");
    assert.equal(f.run("buildMixerState()").gaze.x, -0.6);
    f.run("state.queue[0].gaze.y = 0.7;");
    assert.equal(f.run("buildMixerState()").gaze.y, 0.7);
    f.run("state.queue[0].gaze.weight = 0.5;");
    assert.equal(f.run("buildMixerState()").gaze.weight, 0.5);
    assert.match(f.inspect("state.emittedKey"), /\|-0.6,0.7,0.5\|/);
    assert.equal(f.run("buildMixerState()"), null);
  }
});

test("informational subagent Brain state cannot put down a working phone over three batches", () => {
  const f = fixture("working");
  assert.equal(f.current().base.clip, "phone_browse");
  for (const events of [[event("brain:state", { state: "subagent" })], [], []]) {
    assert.equal(f.tick(50, events).base.clip, "phone_browse");
    assert.equal(f.inspect("state.brainPhase"), "working");
  }
  assert.equal(f.emissions.length, 1, "no redundant state or pickup/putdown flicker");

  const resync = fixture();
  resync.ctx.brain.phase = "working";
  assert.equal(resync.send("brain:state", { state: "subagent" }).base.clip, "phone_hold",
    "informational events do not suppress the context resync");
});

test("work_start and working phase in either batch order preserve pickup before the work loop", () => {
  for (const reverse of [false, true]) {
    const f = fixture();
    f.ctx.brain.phase = "working";
    f.ctx.brain.replying = true;
    const events = [event("brain:state", { state: "work_start" }),
      event("brain:phase", { next: "working", replying: true })];
    assert.equal(f.tick(0, reverse ? events.reverse() : events).base.clip, "phone_hold");
    assert.equal(f.inspect("state.holdingPhone"), true);
    assert.equal(f.tick(1639).base.clip, "phone_hold");
    assert.equal(f.tick(1).base.clip, "phone_typing");
  }
});

test("latest equal-priority candidate wins without committing the losing candidate's recovery", () => {
  const f = fixture();
  f.idle(210000);
  f.tick(0, [event("user:typing_activity", { active: true, surface: "companion-messenger" }),
    event("user:typing_activity", { active: true, surface: "composer" })]);
  assert.equal(f.current().base.clip, "wakeup_jolt");
  assert.equal(f.inspect("state.holdingPhone"), false, "losing messenger pickup cannot commit");
  assert.equal(f.tick(2150).base.clip, "idle");
});

test("batch-final laptop landings use latest lead facts after phone/swap acceptance", () => {
  for (const reverse of [false, true]) {
    for (const phone of [false, true]) {
      const f = fixture(phone ? "working" : "idle");
      f.ctx.brain.phase = "idle";
      f.ctx.lead.phase = "tool";
      const events = [phone ? event("brain:phase", { next: "idle" }) : event("session:switch", { changed: true }),
        event("lead:state_change", { phase: "tool" })];
      const clip = f.tick(0, reverse ? events.reverse() : events).base.clip;
      assert.ok(phone ? clip === "phone_putdown" : f.run(`isLaptopSwapClip(${JSON.stringify(clip)})`));
      assert.equal(f.tick(phone ? 1380 : f.inspect(`DUR.${clip}`)).base.clip, "laptop_work");
      assert.equal(f.inspect("state.holdingPhone"), false);
    }
  }
});

test("priority-refused idle stages retain body fields and run after the active reaction finishes", () => {
  for (const [idleMs, clip, stage] of [[35000, "idle_relaxed", 1], [75000, "coffee_sip", 2],
    [130000, "phone_hold", 3], [210000, "sleepy", 4], [300000, "sleepy_deep", 5]]) {
    const f = fixture();
    f.send("lead:permission_wait");
    f.send("lead:state_change", { phase: "idle" });
    const before = f.body();
    f.idle(idleMs);
    assert.deepEqual(f.body(), before, clip);
    assert.equal(f.current().base.clip, "clap_attention");
    assert.equal(f.tick(2050).base.clip, clip);
    assert.equal(f.inspect("state.idleStage"), stage);
    if (stage === 2) assert.equal(f.inspect("state.idleBreakFlip"), 1);
  }
});

test("coffeeWait-gated idle break downgrades to phone_glance and keeps alternation until it expires", () => {
  const f = fixture();
  assert.equal(f.idle(75000).base.clip, "coffee_sip");
  f.tick(7200);
  f.send("ui:pointer", { action: "click" });
  assert.equal(f.idle(75000).base.clip, "phone_glance");
  f.tick(3040);
  f.send("ui:pointer", { action: "click" });
  // coffeeWait gates coffee: the break downgrades to phone_glance, not refused.
  assert.ok(f.inspect("life.coffeeWait") > 0);
  assert.equal(f.idle(75000).base.clip, "phone_glance");
  assert.equal(f.inspect("state.idleBreakFlip"), 3);
  assert.equal(f.inspect("state.idleStage"), 2);
  f.tick(3040);
  f.send("ui:pointer", { action: "click" });
  assert.equal(f.idle(75000).base.clip, "phone_glance", "odd flip alternates to glance");
  assert.equal(f.inspect("state.idleBreakFlip"), 4);
  f.tick(3040);
  f.send("ui:pointer", { action: "click" });
  f.run("life.coffeeWait = 1;");
  f.tick(1);
  assert.equal(f.inspect("life.coffeeWait"), 0);
  assert.equal(f.idle(75000).base.clip, "coffee_sip", "coffee returns after coffeeWait expires");
  assert.equal(f.inspect("state.idleBreakFlip"), 5);
});

test("guarded or admission-rejected activity preserves posture while updating applicable facts", () => {
  for (const [kind, payload] of [
    ["lead:state_change", { phase: "thinking" }], ["lead:permission_wait", {}], ["lead:error", {}],
    ["lead:turn_done", {}], ["lead:tool_activity", { runningSubagents: 1 }],
    ["messenger:unread", { unreadCount: 1 }], ["rail:other_session", { completions: 1 }],
    ["user:voice_activity", { active: true }],
    ["user:typing_activity", { active: true, surface: "companion-messenger" }],
    ["user:typing_activity", { active: true, surface: "composer" }],
    ["ui:pointer", { action: "poke" }], ["ui:pointer", { action: "click" }], ["user:message_send", {}],
  ]) {
    const f = fixture();
    f.idle(300000);
    // A held urgent one-shot makes all candidates lose admission without changing posture.
    f.run('state.queue = [oneShotStep("clap_attention", 1000), loopStep("sleepy_deep")]; state.activePriority = 99;');
    const before = f.body();
    f.send(kind, payload);
    const deepPoke = kind === "ui:pointer" && payload.action === "poke";
    if (deepPoke) {
      // Deep-sleep poke is a priority-100 classified bypass, not admission-guarded.
      assert.deepEqual(f.body(), { ...before, asleep: false, deepAsleep: false, idleStage: 0 }, kind);
      assert.equal(f.inspect("state.queue[0].clip"), "sleepy_startle", kind);
    } else {
      assert.deepEqual(f.body(), before, kind);
    }
    assert.equal(f.inspect("state.idleMs"), ["rail:other_session", "messenger:unread"].includes(kind) ? 300000 : 0, kind);
    if (kind === "lead:state_change") assert.equal(f.inspect("state.leadPhase"), "thinking");
    if (kind === "user:voice_activity") assert.equal(f.inspect("state.voiceActive"), true);
    if (kind === "user:typing_activity") assert.equal(f.inspect("state.typingActive"), true);
  }
});

test("hover is ignored at every idle posture and never postpones progression", () => {
  for (const idleMs of [35000, 130000, 210000, 300000]) {
    const f = fixture();
    f.idle(idleMs);
    const before = f.body();
    const count = f.emissions.length;
    f.send("ui:pointer", { action: "hover" });
    assert.equal(f.inspect("state.idleMs"), idleMs);
    assert.deepEqual(f.body(), before);
    assert.equal(f.emissions.length, count);
  }
  const f = fixture();
  f.idle(34950);
  assert.equal(f.tick(50, [event("ui:pointer", { action: "hover" })]).base.clip, "idle_relaxed");
});

test("scroll resets idle only awake and off the slack phone, without waking", () => {
  const awake = fixture();
  awake.idle(35000);
  awake.send("ui:scroll");
  assert.equal(awake.inspect("state.idleMs"), 0);
  assert.equal(awake.idle(75000).base.clip, "coffee_sip", "new activity permits a fresh idle routine");
  for (const idleMs of [130000, 210000, 300000]) {
    const f = fixture();
    f.idle(idleMs);
    const before = f.body();
    const count = f.emissions.length;
    f.send("ui:scroll");
    assert.equal(f.inspect("state.idleMs"), idleMs);
    assert.deepEqual(f.body(), before);
    assert.equal(f.emissions.length, count);
  }
});

test("poke, click, typing and discrete message send reset idle and wake from slack or sleep", () => {
  for (const idleMs of [130000, 210000, 300000]) {
    for (const [kind, payload] of [["ui:pointer", { action: "poke" }], ["ui:pointer", { action: "click" }],
      ["user:typing_activity", { active: true, surface: "composer" }], ["user:message_send", {}]]) {
      const f = fixture();
      f.idle(idleMs);
      f.send(kind, payload);
      assert.equal(f.inspect("state.idleMs"), 0, kind);
      assert.equal(f.inspect("state.asleep"), false, kind);
      assert.equal(f.inspect("state.deepAsleep"), false, kind);
      assert.equal(f.inspect("state.slackingOnPhone"), false, kind);
      assert.equal(f.inspect("state.holdingPhone"), false, kind);
      assert.equal(f.inspect("state.idleStage"), 0, kind);
      assert.equal(Object.hasOwn(f.current(), "expression"), false, kind);
      assert.equal(f.inspect("state.typingActive"), kind === "user:typing_activity", kind);
    }
  }
  const f = fixture();
  f.send("user:message_send");
  assert.equal(f.idle(35000).base.clip, "idle_relaxed", "send does not leave an ongoing typing hold");
});

test("idle candidate built before explicit activity in its batch cannot put the companion to sleep", () => {
  const f = fixture();
  f.tick(0, [event("ui:idle", { idleMs: 210000 }), event("ui:pointer", { action: "click" })]);
  assert.equal(f.inspect("state.asleep"), false);
  assert.equal(f.inspect("state.idleStage"), 0);
  assert.equal(f.inspect("state.idleMs"), 0);
});

test("sleep expression is present exactly while asleep, including same-base dedupe transitions", () => {
  const f = fixture();
  assert.equal(Object.hasOwn(f.current(), "expression"), false);
  assert.equal(f.idle(210000).expression, "idle_doze");
  const count = f.emissions.length;
  f.tick();
  assert.equal(f.emissions.length, count, "unchanged sleep state dedupes");
  assert.equal(f.idle(300000).expression, "idle_doze");
  assert.equal(Object.hasOwn(f.send("user:message_send"), "expression"), false);

  // Face/zzz key off the sleepy queue head, not the asleep flag.
  const held = fixture();
  held.run('state.queue = [loopStep("sleepy")];');
  assert.equal(held.tick().expression, "idle_doze");
  assert.equal(held.current().base.clip, "sleepy");
  assert.deepEqual(held.current().spawns,
    [{ id: "sleep_zzz", kind: "particle", assetId: "zzz", ttlMs: 2400, scale: .62, anchor: "head#side", seq: 1 }]);
  const n = held.emissions.length;
  held.run('state.queue[0].clip = "idle";');
  const woke = held.tick();
  assert.equal(Object.hasOwn(woke, "expression"), false);
  assert.equal(woke.base.clip, "idle");
  assert.deepEqual(woke.spawns, [{ id: "sleep_zzz", action: "despawn", seq: 2 }]);
  assert.equal(held.emissions.length, n + 1);
});

test("each one-shot duration equals its authored clip; dizzy hold is explicitly one loop cycle", () => {
  const clips = new Map(fs.readdirSync(path.join(PACK, "clips-v2"))
    .filter(file => file.endsWith(".clip2.json"))
    .map(file => [file.replace(/\.clip2\.json$/, ""),
      JSON.parse(fs.readFileSync(path.join(PACK, "clips-v2", file), "utf8"))]));
  const scope = vm.createContext({});
  vm.runInContext(SOURCE.replace(/^export function update/m, "function update"), scope);
  const durations = JSON.parse(vm.runInContext("JSON.stringify(DUR)", scope));
  assert.equal(durations.phone_hold, 1640);
  assert.equal(durations.dizzy_hold, 3200);
  assert.equal(clips.get("dizzy").loop, true);
  for (const [key, duration] of Object.entries(durations)) {
    const clip = clips.get(key === "dizzy_hold" ? "dizzy" : key);
    assert.ok(clip, `authored clip exists for ${key}`);
    assert.equal(duration, Math.round(clip.dur * 1000), key);
  }
});

test("priority-refused Brain transition retries through its own entry conditions until accepted", () => {
  for (const resync of [false, true]) {
    for (const phase of ["working", "idle"]) {
      const f = fixture(phase === "idle" ? "working" : "idle");
      f.run('state.queue = [oneShotStep("clap_attention", 1000), state.queue[0]]; state.activePriority = 99;');
      const before = f.body();
      f.ctx.brain.phase = phase;
      if (resync) f.tick(); else f.brain(phase);
      assert.deepEqual(f.body(), before);
      assert.equal(f.inspect("state.brainPhase"), phase, "world fact applies immediately");
      assert.equal(f.inspect("state.pendingBrainPhase"), true);
      f.tick(999);
      assert.deepEqual(f.body(), before);
      assert.equal(f.inspect("state.pendingBrainPhase"), true);
      assert.equal(f.tick(1).base.clip, phase === "working" ? "phone_hold" : "phone_putdown");
      assert.equal(f.inspect("state.pendingBrainPhase"), false);
      assert.equal(f.tick(phase === "working" ? 1640 : 1380).base.clip,
        phase === "working" ? "phone_browse" : "idle");
    }
  }
});

test("cooldown-refused Brain candidate stays pending until its cooldown expires", () => {
  const f = fixture();
  phaseOptions(f, { cooldownMs: 1000 });
  f.run('state.cooldowns.set("brain_phone_working", state.nowMs);');
  const before = f.body();
  f.brain("working");
  assert.deepEqual(f.body(), before);
  assert.equal(f.inspect("state.pendingBrainPhase"), true);
  f.tick(999);
  assert.deepEqual(f.body(), before);
  assert.equal(f.tick(1).base.clip, "phone_hold");
  assert.equal(f.inspect("state.pendingBrainPhase"), false);
});

test("Brain candidate beaten in batch arbitration retries unless the winner settles the phone", () => {
  for (const brainFirst of [false, true]) {
    const f = fixture("working");
    // A non-settling reaction may outrank a phase edge in a configured pack.
    f.run(`handlePointer = () => ({ id: "strong_reaction", priority: 56, delta: {},
      steps: [oneShotStep("knock_startle", 1000), laptopSteadyStep()] });`);
    f.ctx.brain.phase = "idle";
    const events = [event("brain:phase", { next: "idle" }), event("ui:pointer", { action: "poke" })];
    f.tick(0, brainFirst ? events : events.reverse());
    assert.equal(f.inspect("state.holdingPhone"), true);
    assert.equal(f.inspect("state.pendingBrainPhase"), true);
    f.tick(999);
    assert.equal(f.inspect("state.pendingBrainPhase"), true);
    assert.equal(f.tick(1).base.clip, "phone_putdown");
    assert.equal(f.inspect("state.pendingBrainPhase"), false);
  }

  const settled = fixture("working");
  phaseOptions(settled, { priority: 49 });
  settled.ctx.brain.phase = "idle";
  settled.tick(0, [event("brain:phase", { next: "idle" }), event("lead:error")]);
  assert.equal(settled.inspect("state.holdingPhone"), false);
  assert.equal(settled.inspect("state.pendingBrainPhase"), false, "accepted recovery settles current phase");
  assert.equal(settled.tick(1560).base.clip, "idle");
});

test("retry clears when a new phase needs no transition; idle messenger hold never retries putdown", () => {
  const f = fixture();
  f.send("lead:permission_wait");
  f.run("state.activePriority = 99;");
  f.brain("working");
  assert.equal(f.inspect("state.pendingBrainPhase"), true);
  f.brain("idle");
  f.tick(2050);
  assert.equal(f.inspect("state.pendingBrainPhase"), false);

  const messenger = fixture();
  assert.equal(messenger.send("user:typing_activity", { active: true, surface: "companion-messenger" }).base.clip,
    "phone_hold");
  assert.equal(messenger.tick(1640).base.clip, "phone_browse");
  for (let i = 0; i < 5; i++) {
    assert.equal(messenger.tick(50).base.clip, "phone_browse");
    assert.equal(messenger.inspect("state.pendingBrainPhase"), false);
  }
  assert.equal(messenger.emissions.some(out => out.base.clip === "phone_putdown"), false);
});


test("lead phase faces persist while event faces are transient and yield to Brain work", () => {
  for (const brain of ["idle", "working"]) {
    const f = fixture(brain);
    for (const [phase, face] of [["error", "cry"], ["permission", "focused"],
      ["tool", "focused"], ["replying", "focused"], ["thinking", undefined], ["idle", undefined]]) {
      f.ctx.lead.phase = phase;
      assert.equal(f.tick().expression, face);
      assert.equal(f.tick(5000).expression, face);
      assert.equal(f.current().reflex, undefined);
    }
    assert.equal(f.send("lead:error").expression, brain === "working" ? undefined : "cry");
    assert.equal(f.inspect("state.leadPhase"), "idle");
    assert.equal(f.tick(5000).expression, undefined);
    assert.equal(f.send("lead:permission_wait").expression, brain === "working" ? undefined : "focused");
    assert.equal(f.inspect("state.leadPhase"), "idle");
    assert.equal(f.tick(5000).expression, undefined);
  }
});

test("sleep wins faces and emits sequenced bubbles only at cadence and wake", () => {
  // Sleep face/zzz key off the sleepy queue head, so drive it with that clip.
  const f = fixture();
  f.run('state.queue = [loopStep("sleepy")]; state.leadPhase = "error";');
  const out = f.tick();
  assert.equal(out.expression, "idle_doze");
  assert.deepEqual(out.reflex, { blink: "off" });
  assert.deepEqual(out.spawns,
    [{ id: "sleep_zzz", kind: "particle", assetId: "zzz", ttlMs: 2400, scale: .62, anchor: "head#side", seq: 1 }]);
  let n = f.emissions.length;
  f.tick();
  assert.equal(f.emissions.length, n);
  f.tick(4099);
  f.run('state.queue = [loopStep("sleepy_deep")];');
  f.tick();
  assert.ok(f.emissions.length > n, "force a new base emission before the next spawn cadence");
  assert.equal(f.inspect("state.sleepSpawn"), null, "spawn is consumed after its emission");
  assert.ok(f.emissions.slice(n).every(o => o.spawns === undefined),
    "later non-null states do not replay the spawn; null ticks retain the previous output");
  f.tick(1);
  assert.equal(f.current().spawns[0].seq, 2);
  n = f.emissions.length;
  f.tick();
  assert.equal(f.emissions.length, n);
  f.tick(4100);
  assert.equal(f.current().spawns[0].seq, 3);
  f.run('state.queue[0].clip = "idle";');
  assert.deepEqual(f.tick().spawns, [{ id: "sleep_zzz", action: "despawn", seq: 4 }]);
  assert.equal(f.current().expression, "cry");
  assert.equal(f.current().reflex, undefined);
});


test("coffee grab@620ms emits one anchored steam cue, none after interruption", () => {
  const f = fixture();
  assert.equal(f.idle(75000).base.clip, "coffee_sip");
  const grab = [event("clip:mark", { clip: "coffee_sip", mark: "grab" })];
  const steam = f.tick(620, grab).spawns.filter(s => s.assetId === "steam");
  assert.equal(steam.length, 1);
  assert.deepEqual(steam[0], { id: "cue_steam", kind: "particle", assetId: "steam",
    anchor: "coffee", offset: [0, .105, 0], scale: .43, ttlMs: 1560, seq: 1 });
  const count = f.emissions.length;
  f.tick(0, grab);
  assert.ok(f.emissions.slice(count).every(o => !o.spawns?.some(s => s.assetId === "steam")), "duplicate grab mark");
  const g = fixture();
  g.idle(75000);
  g.send("ui:pointer", { action: "poke", knock: { kind: "knock_startle", count: 1 } });
  const at = g.emissions.length;
  g.tick(620, grab);
  assert.ok(g.emissions.slice(at).every(o => !o.spawns?.some(s => s.assetId === "steam")), "interrupted coffee");
  assert.equal(g.inspect("state.pendingCues.length"), 0);
});

test("deep sleep wakes through pillow_rise to the desk pose and clears zzz", () => {
  const f = fixture();
  const deep = f.idle(300000);
  assert.equal(deep.base.clip, "sleepy_deep");
  assert.equal(deep.expression, "idle_doze");
  assert.equal(deep.spawns[0].assetId, "zzz");
  assert.deepEqual([f.body().asleep, f.body().deepAsleep], [true, true]);
  const out = f.send("user:typing_activity", { active: true, surface: "composer" });
  assert.equal(out.base.clip, "pillow_rise");
  assert.equal(out.base.crossfadeMs, 180);
  assert.deepEqual(f.inspect("state.queue.map(s => s.clip)"), ["pillow_rise", "idle"]);
  assert.deepEqual(out.spawns, [{ id: "sleep_zzz", action: "despawn", seq: 2 }]);
  assert.equal(Object.hasOwn(out, "expression"), false);
  assert.deepEqual([f.body().asleep, f.body().deepAsleep], [false, false]);
  assert.equal(f.tick(3680).base.clip, "idle", "pillow_rise lands on the desk pose");
});

test("fatigue brings sleepy and deep boundaries forward by up to 16s", () => {
  const f = fixture();
  f.run("traits.fatigue = 1;");
  assert.equal(f.idle(193999).base.clip, "idle_relaxed", "before shifted sleepy boundary");
  assert.equal(f.body().asleep, false);
  assert.equal(f.idle(194000).base.clip, "sleepy");
  assert.deepEqual([f.body().asleep, f.body().deepAsleep, f.body().idleStage], [true, false, 4]);
  assert.equal(f.idle(284000).base.clip, "sleepy_deep", "shifted deep boundary");
  assert.equal(f.body().deepAsleep, true);
});

test("legacy host without memory seam cold-starts cleanly and saved payload stays bounded", () => {
  const legacy = fixture();
  assert.equal("memory" in legacy.ctx, false);
  assert.equal("setMemory" in legacy.ctx, false);
  assert.equal(legacy.current().base.clip, "idle");
  assert.equal(legacy.tick(1000).base.clip, "idle");
  let saved;
  const f = fixture("idle", { setMemory: v => { saved = v; } });
  assert.equal(saved.schema, 1);
  assert.equal(saved.ttlMs, 30 * 60 * 1000);
  const bytes = Buffer.byteLength(JSON.stringify(saved.value), "utf8");
  assert.ok(bytes <= 1024, `memory payload ${bytes}B over the 1024B host cap`);
  assert.ok(Object.keys(saved.value).length <= 20, "flat scalar payload only");
});

test("rail alerts retain a fresh breakout edge across unchanged clips in every brain phase", () => {
  for (const phase of ["idle", "working", "waiting", "done"]) {
    const f = fixture(phase);
    let previous = 0;
    for (const [kind, payload] of [["lead:permission_wait", {}], ["alert:fired", { urgency: "alarm" }], ["lead:error", {}]]) {
      const before = f.emissions.length;
      const out = f.send(kind, payload);
      assert.deepEqual(out.breakout, { mode: "bleed", target: "rail-alert", reason: "rail-alert", durationMs: 2600, seq: previous + 1 });
      assert.equal(f.emissions.length, before + 1, "breakout seq defeats the unchanged-key shortcut");
      previous = out.breakout.seq;
      const emitted = f.emissions.length;
      assert.equal(f.tick().breakout.seq, previous, "retained MixerState replay keeps its edge");
      assert.equal(f.emissions.length, emitted, "no new event means no new seq or redundant emission");
    }
    assert.equal(f.inspect("state.breakoutSeq"), 3);
  }
});

test("classified pokes bypass cooldown and arbitration and retain the phase base", () => {
  for (const phase of ["idle", "working", "waiting_subagent", "bg_job"]) {
    const f = fixture(phase);
    f.run('state.asleep = true; state.deepAsleep = true');
    for (const [index, kind] of ["wakeup_jolt", "knock_startle", "annoyed_tap", "knock_startle"].entries()) {
      const out = f.send("ui:pointer", { action: "poke", knock: { kind, count: 1 } });
      // First tap from deep sleep becomes sleepy_startle; later taps keep their kind.
      const expected = index === 0 ? "sleepy_startle" : kind;
      assert.equal(out.overlays?.[0]?.clip ?? out.base.clip, expected);
      assert.equal(f.body().asleep, false);
      if (kind === "knock_startle") assert.equal(out.base.clip, phase === "working" ? "phone_browse" : "idle");
    }
    const seq = f.current().overlays[0].seq;
    f.send("ui:pointer", { action: "poke", knock: { kind: "knock_startle", count: 2 } });
    assert.notEqual(f.current().overlays[0].seq, seq);
    f.tick(10000);
    assert.equal(f.current().base.clip, phase === "working" ? "phone_browse" : "idle");
  }
  assert.equal(fixture().send("ui:pointer", { action: "poke" }).overlays[0].clip, "knock_startle");
});


test("batched classified pokes all retain their authored reaction in order", () => {
  const f = fixture("working");
  f.tick(0, ["knock_startle", "annoyed_tap", "wakeup_jolt"].map(kind =>
    event("ui:pointer", { action: "poke", knock: { kind, count: 1 } })));
  assert.deepEqual(f.inspect("state.queue.map(step => step.clip)"),
    ["knock_startle", "annoyed_tap", "knock_startle", "phone_browse"],
    "repeat wakeup taps downgrade");
});


test("notification cues survive body arbitration, drain once and honor opt-outs", () => {
  for (const phase of ["idle", "working"]) {
    const f = fixture(phase);
    for (const [kind, payload, assetId] of [
      ["lead:tool_activity", {runningSubagents: 1}, "agent_spawn"],
      ["lead:tool_activity", {runningSubagents: 0}, "agent_done"],
      ["mail:received", {}, "mail_new"], ["mail:sent", {}, "mail_sent"],
    ]) {
      const out = f.send(kind, payload);
      const cues = out.spawns.filter(s => s.id.startsWith("cue_"));
      assert.equal(cues.length, 1);
      assert.equal(cues[0].assetId, assetId);
      assert.equal(cues[0].anchor, "laptop#top");
      assert.equal(cues[0].ttlMs, 1200);
      assert.equal(cues[0].scale, 0.75);
      const count = f.emissions.length;
      f.tick(1);
      assert.ok(f.emissions.slice(count).every(s => !s.spawns?.some(e => e.id.startsWith("cue_"))));
    }
    f.send("messenger:unread", { unreadCount: 1 });
    assert.equal(f.inspect("state.pendingCues.length"), 0);
    for (const notifications of [{autoCues:false}, {disabled:["mail_new"]}]) {
      f.ctx.notifications = notifications;
      const count = f.emissions.length;
      f.send("mail:received", {});
      assert.ok(f.emissions.slice(count).every(s => !s.spawns?.some(e => e.assetId === "mail_new")));
    }
  }
});

test("pending cue survives missing base and batches respect the spawn cap", () => {
  const f = fixture();
  // Empty-queue cue survives until update refills the steady step and drains it.
  f.run('state.queue = []; queueCue("mail_sent", {});');
  assert.equal(f.inspect('state.pendingCues.length'), 1);
  const drained = f.tick();
  assert.deepEqual(drained.spawns.map(s => s.assetId), ["mail_sent"]);
  assert.equal(f.inspect('state.pendingCues.length'), 0);
  // queueCue caps pending cues at 4 and deduplicates by assetId within a batch.
  f.run('state.queue = [loopStep("idle_relaxed")]; for(let i=0;i<20;i++) queueCue("mail_new", {});');
  assert.equal(f.inspect('state.pendingCues.length'), 1, "duplicate assetId is deduplicated");
  f.run('queueCue("mail_sent", {}); queueCue("agent_spawn", {}); queueCue("steam", {}); queueCue("sparkle", {});');
  assert.equal(f.inspect('state.pendingCues.length'), 4, "fifth distinct cue hits the cap");
  const first = JSON.parse(JSON.stringify(f.run('buildMixerState()')));
  assert.deepEqual(first.spawns.map(s => s.assetId), ["mail_new", "mail_sent", "agent_spawn", "steam"]);
  assert.equal(f.run('buildMixerState()'), null);
  assert.equal(f.inspect('state.pendingCues.length'), 0);
});

const swapVariants = [["laptop_swap", 2000, 800], ["laptop_swap_1", 1800, 640], ["laptop_swap_2", 2140, 880]];

test("session swaps choose all variants without immediate repeats", () => {
  const f = fixture();
  const seen = new Set();
  let previous;
  // Both ends of the random pool remain deterministic and exercise exclusion.
  for (const random of [0, 0, 0.999, 0, 0.999, 0]) {
    f.run(`Math.random = () => ${random}`);
    const out = f.send("session:switch", { changed: true });
    assert.notEqual(out.base.clip, previous);
    assert.ok(swapVariants.some(([clip]) => clip === out.base.clip));
    seen.add(out.base.clip);
    previous = out.base.clip;
    f.tick(5000);
  }
  assert.deepEqual([...seen].sort(), swapVariants.map(([clip]) => clip).sort());
  for (const clip of [null, undefined, "laptop_swap_3", "idle"]) {
    assert.equal(f.run(`isLaptopSwapClip(${JSON.stringify(clip) ?? 'undefined'})`), false);
  }
});

for (const [index, [clip, duration, markMs]] of swapVariants.entries()) {
  for (const mode of ["mark", "fallback", "preempt"]) test(`${clip} commits once on ${mode}`, () => {
    const f = fixture();
    let commits = 0;
    f.ctx.swapLaptop = () => { commits++; };
    f.run(`Math.random = () => ${(index + 0.1) / 3}`);
    const out = f.send("session:switch", { changed: true });
    assert.equal(out.base.clip, clip);
    assert.equal(out.base.crossfadeMs, 80);
    assert.equal(f.inspect('state.queue[0].ms'), duration);
    const raw = JSON.parse(fs.readFileSync(path.join(PACK, `clips-v2/${clip}.clip2.json`), "utf8"));
    let at = 0, mark;
    for (const step of raw.steps) {
      if (step[0] === "at") at = step[1];
      if (step[0] === "mark" && step[1] === "swap_laptop") mark = at;
    }
    assert.equal(mark * 1000, markMs);
    f.tick(markMs - 1);
    assert.equal(commits, 0);
    if (mode === "mark") {
      f.tick(1, [event("clip:mark", { clip, mark: "swap_laptop" })]);
    } else if (mode === "fallback") {
      f.tick(360);
      assert.equal(commits, 0);
      f.tick(1);
    } else {
      f.send("lead:permission_wait");
    }
    assert.equal(commits, 1);
    f.send("clip:mark", { clip, mark: "swap_laptop" });
    f.tick(duration);
    assert.equal(commits, 1);
  });
}

test("background mail and completion skip sleep or held phone but react at an idle desk", () => {
  for (const [kind, payload, clip] of [
    ["messenger:unread", { unreadCount: 1 }, "phone_glance"],
    ["rail:other_session", { completions: 1 }, "head_nod"],
  ]) {
    for (const idleMs of [210000, 130000]) {
      const f = fixture();
      f.idle(idleMs);
      f.tick(10000); // Finish the entry one-shot, preserving the sleep/phone posture.
      assert.equal(f.inspect("state.asleep"), idleMs === 210000);
      assert.equal(f.inspect("state.holdingPhone"), idleMs === 130000);
      const before = f.body();
      const base = f.current().base.clip;
      const idle = f.inspect("state.idleMs");
      const count = f.emissions.length;
      f.send(kind, payload);
      assert.deepEqual(f.body(), before);
      assert.equal(f.current().base.clip, base);
      assert.equal(f.emissions.length, count, kind);
      assert.equal(f.inspect("state.idleMs"), idle);
    }
    const f = fixture();
    f.tick(1000);
    const out = f.send(kind, payload);
    assert.equal(f.inspect("state.queue[0].clip"), clip);
    assert.ok(out.base.clip === clip || out.overlays.some(layer => layer.clip === clip));
    assert.equal(f.inspect("state.idleMs"), 0);
  }
});

test("cold start seeds Brain reply, lead work clock and context edge baselines", () => {
  const phone = fixture("working", { brain: { phase: "working", replying: true } });
  assert.equal(phone.current().base.clip, "phone_typing");
  assert.equal(phone.inspect("state.brainReplying"), true);
  for (const phase of ["thinking", "tool", "replying"]) {
    const f = fixture("idle", { lead: { phase },
      input: { voice: { active: false }, typing: { active: false } } });
    assert.equal(f.inspect("state.ctxLeadPhase"), phase);
    assert.equal(f.inspect("state.leadWorkStartMs"), f.ctx.ui.clockMs);
    assert.equal(f.current().base.clip, phase === "thinking" ? "laptop_thinking" : "laptop_work");
    assert.equal(f.inspect("state.ctxVoiceActive"), false);
    assert.equal(f.inspect("state.ctxTypingActive"), false);
    const started = f.inspect("state.leadWorkStartMs");
    f.tick(1000);
    assert.equal(f.inspect("state.leadWorkStartMs"), started);
  }
});

test("context input edges synthesize once and deduplicate matching batch events", () => {
  for (const [name, handler] of [["voice", "handleVoiceActivity"], ["typing", "handleTypingActivity"]]) {
    for (const explicit of [false, true]) {
      const f = fixture("idle", { input: { [name]: { active: false, surface: "composer" } } });
      f.run(`let calls = 0; const original = ${handler};
        ${handler} = (...args) => { calls++; return original(...args); };`);
      for (const active of [true, false]) {
        f.ctx.input[name].active = active;
        const payload = { active, surface: "composer" };
        f.tick(0, explicit ? [event(`user:${name}_activity`, payload)] : []);
        assert.equal(f.inspect("calls"), active ? 1 : 2);
        assert.equal(f.inspect(`state.${name === "voice" ? "voiceActive" : "typingActive"}`), active);
        f.tick();
        assert.equal(f.inspect("calls"), active ? 1 : 2, "stable context never repeats an edge");
      }
    }
  }
  const f = fixture();
  f.run('let leadCalls = 0; const originalLead = handleLeadState; handleLeadState = (...args) => { leadCalls++; return originalLead(...args); };');
  f.ctx.lead.phase = "thinking";
  f.send("lead:state_change", { phase: "thinking" });
  f.tick();
  assert.equal(f.inspect("leadCalls"), 1);
});

test("messenger read updates unread tracking and close or typing end puts down the phone", () => {
  const read = fixture();
  read.send("messenger:unread", { unreadCount: 3 });
  read.send("messenger:read", { unreadCount: 0 });
  assert.equal(read.inspect("state.seen.unread"), 0);
  for (const kind of ["messenger:close", "user:typing_activity"]) {
    const f = fixture();
    f.send("user:typing_activity", { active: true, surface: "companion-messenger" });
    f.tick(1640);
    assert.equal(f.inspect("state.holdingPhone"), true);
    assert.equal(f.send(kind, { active: false, surface: "companion-messenger" }).base.clip, "phone_putdown");
    assert.equal(f.inspect("state.typingActive"), false);
    assert.equal(f.inspect("state.holdingPhone"), false);
  }
});

test("idle reports cannot override Brain, lead, voice or typing work and lead idle resets the clock", () => {
  for (const mode of ["brain", "lead", "voice", "typing"]) {
    const f = fixture();
    if (mode === "brain") f.brain("working");
    if (mode === "lead") { f.ctx.lead.phase = "tool"; f.send("lead:state_change", { phase: "tool" }); }
    if (mode === "voice") f.send("user:voice_activity", { active: true });
    if (mode === "typing") f.send("user:typing_activity", { active: true, surface: "composer" });
    const before = f.body();
    f.idle(300000);
    assert.equal(f.inspect("state.idleMs"), 0);
    assert.deepEqual(f.body(), before);
  }
  const f = fixture("idle", { lead: { phase: "tool" } });
  f.run("state.idleMs = 300000;");
  f.ctx.lead.phase = "idle";
  assert.equal(f.send("lead:state_change", { phase: "idle" }).base.clip, "idle");
  assert.equal(f.inspect("state.idleMs"), 0);
});

test("relax and break idle stages put down a held phone before continuing", () => {
  for (const idleMs of [35000, 80000]) {
    const f = fixture();
    f.run('state.holdingPhone = true; state.slackingOnPhone = true; state.queue = [loopStep("phone_browse")];');
    assert.equal(f.idle(idleMs).base.clip, "phone_putdown");
    assert.equal(f.inspect("state.holdingPhone"), false);
    assert.equal(f.inspect("state.slackingOnPhone"), false);
    assert.equal(f.inspect("state.idleStage"), idleMs === 35000 ? 1 : 2);
    assert.equal(f.inspect("state.queue[state.queue.length - 1].clip"), "idle_relaxed");
  }
});

test("unknown classified knocks fall back and invalid durations cannot freeze the queue", () => {
  const knock = fixture();
  knock.send("ui:pointer", { action: "poke", knock: { kind: "future_kind", count: 1 } });
  assert.equal(knock.inspect("state.queue[0].clip"), "knock_startle");
  for (const ms of ["0", "-1", "NaN", "Infinity"]) {
    for (const trailing of [false, true]) {
      const f = fixture();
      f.run(`state.queue = [oneShotStep("head_nod", ${ms})${trailing ? ', loopStep("idle_relaxed")' : ""}]; state.activePriority = 99;`);
      assert.equal(f.tick(1).base.clip, trailing ? "idle_relaxed" : "idle");
      assert.equal(f.inspect("state.activePriority"), 0);
    }
  }
});

test("Brain reply edges preserve pickup and restore typing after a knock", () => {
  const f = fixture();
  f.brain("working");
  f.tick(500);
  const seq = f.inspect("state.queue[0].seq");
  f.brain("working", true);
  assert.equal(f.current().base.clip, "phone_hold");
  assert.equal(f.inspect("state.queue[0].seq"), seq);
  assert.equal(f.inspect("state.stepElapsedMs"), 500);
  assert.equal(f.tick(1140).base.clip, "phone_typing");
  f.send("ui:pointer", { action: "poke", knock: { kind: "knock_startle", count: 1 } });
  assert.equal(f.current().base.clip, "phone_typing");
  assert.equal(f.tick(10000).base.clip, "phone_typing");
});

test("batch counters track each event before the final context snapshot", () => {
  for (const reverse of [false, true]) {
    const f = fixture();
    f.ctx.lead.runningSubagents = 2;
    f.tick(0, reverse
      ? [event("mail:sent"), event("lead:tool_activity", { runningSubagents: 1 }), event("lead:tool_activity", { runningSubagents: 2 })]
      : [event("lead:tool_activity", { runningSubagents: 1 }), event("mail:sent"), event("lead:tool_activity", { runningSubagents: 2 })]);
    assert.deepEqual(f.current().spawns.map(s => s.assetId), reverse
      ? ["mail_sent", "agent_spawn"] : ["agent_spawn", "mail_sent"],
      "same-batch duplicate agent_spawn is deduplicated");
    const g = fixture();
    g.run("let unreadCalls = 0; const originalUnread = handleUnreadMail; handleUnreadMail = () => { unreadCalls++; return originalUnread(); };");
    g.tick(0, [event("messenger:unread", { unreadCount: 2 }), event("messenger:read", { unreadCount: 0 }),
      event("messenger:unread", { unreadCount: 1 })]);
    assert.equal(g.inspect("state.seen.unread"), 1);
    assert.equal(g.inspect("unreadCalls"), 2, "read resets the event-local baseline inside the batch");
  }
});
