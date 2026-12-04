// Fixture builder mirroring ai-docs/assets/mockups/261204/usage-popover-multi-account-rows/mock-api.js
// account scenarios (single, mixed, expanded) x inactive-cache modes (full, partial), plus the
// over-pace (over) and sign-in (unauth) smoke scenarios, with Phase 1 slotPreviews (Claude/Codex
// flat records, AgY per-group records) and the real /api/account/status conversations shape.
'use strict';

const H = 3600000;
const D = 86400000;

function hash(s) {
  let h = 2166136261;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

function rng(seed) {
  let a = seed;
  return function () {
    a |= 0;
    a = (a + 0x6D2B79F5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function windowFor(now, kind, spec, key, slotId) {
  const dur = kind === 'five_hour' ? 5 * H : 7 * D;
  const resetsAt = Math.round(now + (1 - spec.f) * dur);
  const start = resetsAt - dur;
  const asOf = now - (spec.staleMin || 0) * 60000;
  const fa = Math.max(0.02, (asOf - start) / dur);
  const step = kind === 'five_hour' ? 6 * 60000 : 2 * H;
  const n = Math.max(3, Math.floor((fa * dur) / step));
  const rand = rng(hash(key + kind));
  const weights = [];
  let total = 0;
  for (let i = 0; i < n; i++) {
    const w = Math.pow(rand(), 2.2) + 0.03;
    weights.push(w);
    total += w;
  }
  const samples = [];
  let acc = 0;
  for (let j = 0; j < n; j++) {
    acc += weights[j];
    const frac = (fa * (j + 1)) / n;
    const at = Math.round(start + frac * dur);
    const inGap = (spec.gaps || []).some(g => frac >= g[0] && frac <= g[1]);
    if (inGap || j === n - 1) continue;
    samples.push({
      kind,
      source: 'oauth',
      resetsAt,
      asOf: at,
      percent: Math.round((acc / total) * spec.pct * 10) / 10,
      ...(slotId ? { slotId } : {}),
    });
  }
  return { win: { kind, percent: spec.pct, resetsAt, asOf }, samples };
}

// Keys are harness:slot[:group]; AgY quota is per bucket group.
const BASE = {
  'claude:default': { five_hour: { f: 0.62, pct: 38 }, seven_day: { f: 0.57, pct: 54 } },
  'claude:work': { five_hour: { f: 0.62, pct: 71, gaps: [[0.30, 0.42]] }, seven_day: { f: 0.57, pct: 33 } },
  'claude:alt': { five_hour: { f: 0.62, pct: 12 }, seven_day: { f: 0.57, pct: 20, gaps: [[0.2, 0.3]] } },
  'codex:default': { five_hour: { f: 0.46, pct: 27 }, seven_day: { f: 0.41, pct: 61 } },
  'codex:team-a': { five_hour: { f: 0.46, pct: 64 }, seven_day: { f: 0.41, pct: 22, gaps: [[0.5, 0.62]] } },
  'agy:default:gemini': { five_hour: { f: 0.30, pct: 22 }, seven_day: { f: 0.33, pct: 40 } },
  'agy:default:claude_gpt': { five_hour: { f: 0.84, pct: 55 }, seven_day: { f: 0.72, pct: 28 } },
  'agy:work:gemini': { five_hour: { f: 0.30, pct: 47 }, seven_day: { f: 0.33, pct: 18 } },
  'agy:work:claude_gpt': { five_hour: { f: 0.84, pct: 9 }, seven_day: { f: 0.72, pct: 63 } },
};

const OVER = {
  'claude:default': { five_hour: { f: 0.55, pct: 84, gaps: [[0.30, 0.46]] }, seven_day: { f: 0.50, pct: 71 } },
  'codex:default': { five_hour: { f: 0.40, pct: 66 }, seven_day: { f: 0.74, pct: 88, gaps: [[0.40, 0.55]] } },
  'agy:default:gemini': { five_hour: { f: 0.30, pct: 49 }, seven_day: { f: 0.33, pct: 61 } },
  'agy:default:claude_gpt': { five_hour: { f: 0.84, pct: 93 }, seven_day: { f: 0.72, pct: 46 } },
};

// Slot lists per account scenario (labels follow the mockup's email-style account names).
// partialMiss marks inactive accounts whose cache is absent in the "partial" mode.
function slotLists(scenario) {
  const def = { id: 'default', label: 'Default' };
  if (scenario === 'single') {
    return { claude: [def], codex: [def], agy: [def], 'pi-rpc': [def] };
  }
  const piList = [def, { id: 'work-or', label: 'work-openrouter' }];
  const agyList = [def, { id: 'work', label: 'work@company.com', partialMiss: true }];
  if (scenario === 'expanded') {
    return {
      claude: [def, { id: 'work', label: 'work@company.com' }, { id: 'alt', label: 'alt-dev@gmail.com', partialMiss: true }],
      codex: [def, { id: 'team-a', label: 'team-a@company.com', partialMiss: true }],
      agy: agyList,
      'pi-rpc': piList,
    };
  }
  // mixed (default), over and unauth share the mockup's mixed account layout.
  return { claude: [def, { id: 'work', label: 'work@company.com' }], codex: [def], agy: agyList, 'pi-rpc': piList };
}

function createScenarioFixture(scenario = 'mixed', options = {}) {
  const now = options.now || Date.UTC(2026, 10, 28, 12, 30);
  const cache = options.cache === 'partial' ? 'partial' : 'full';
  const lists = slotLists(scenario);
  const slots = {};
  for (const h of Object.keys(lists)) slots[h] = { list: lists[h], active: 'default' };
  const conversations = [
    { id: 'c-101', backend: 'claude', label: 'usage popover rework · 목업 정리', account_slot_id: 'default' },
    { id: 'x-201', backend: 'codex', label: 'dispatch 리팩터링', account_slot_id: 'default' },
  ];
  if (slots.claude.list.length > 1) {
    conversations.splice(1, 0, { id: 'c-102', backend: 'claude', label: 'ticket 리뷰 라운드 2', account_slot_id: 'default', pending_account_slot: 'work' });
  }
  const claudeStaleMin = scenario === 'over' ? 42 : 0;
  const unauth = scenario === 'unauth';
  const specFor = key => (scenario === 'over' && OVER[key]) || BASE[key];

  function buildEntry(harness, group, key, staleMin, slotId) {
    const spec = specFor(key);
    const wins = [];
    const samples = [];
    for (const kind of ['five_hour', 'seven_day']) {
      const sp = { ...spec[kind], staleMin: kind === 'five_hour' ? staleMin : staleMin ? staleMin + 3 : 0 };
      const r = windowFor(now, kind, sp, key, slotId);
      wins.push(r.win);
      for (const s of r.samples) samples.push({ ...s, harness, group: group || '' });
    }
    return {
      entry: { harness, group: group || '', source: 'oauth', status: 'ok', windows: wins, asOf: wins[0].asOf },
      samples,
    };
  }

  // Cache age per inactive account: Claude 12m, Codex 25m, AgY 8m; partial mode drops partialMiss slots.
  const AGE = { claude: 12, codex: 25, agy: 8 };
  function cachedInactive(harness) {
    const s = slots[harness];
    return s.list.filter(x => x.id !== s.active && !(cache === 'partial' && x.partialMiss));
  }

  function usagePayload() {
    const entries = [];
    let samples = [];
    const push = r => { entries.push(r.entry); samples = samples.concat(r.samples); };
    const agyActive = slots.agy.active;
    push(buildEntry('claude', '', 'claude:' + slots.claude.active, claudeStaleMin, slots.claude.active));
    if (unauth) {
      entries.push({ harness: 'codex', group: '', status: 'sign-in required', windows: [] });
      entries.push({ harness: 'agy', group: 'gemini', status: 'sign-in required', windows: [] });
      entries.push({ harness: 'agy', group: 'claude_gpt', status: 'sign-in required', windows: [] });
    } else {
      push(buildEntry('codex', '', 'codex:' + slots.codex.active, 0, slots.codex.active));
      push(buildEntry('agy', 'gemini', 'agy:' + agyActive + ':gemini', 0, ''));
      push(buildEntry('agy', 'claude_gpt', 'agy:' + agyActive + ':claude_gpt', 0, ''));
    }
    const slotPreviews = {};
    for (const h of unauth ? ['claude'] : ['claude', 'codex']) {
      for (const x of cachedInactive(h)) {
        const e = buildEntry(h, '', h + ':' + x.id, AGE[h], x.id);
        (slotPreviews[h] = slotPreviews[h] || {})[x.id] = { asOf: e.entry.asOf, windows: e.entry.windows, samples: e.samples };
      }
    }
    if (!unauth) {
      for (const x of cachedInactive('agy')) {
        const groups = {};
        for (const g of ['gemini', 'claude_gpt']) {
          const e = buildEntry('agy', g, 'agy:' + x.id + ':' + g, AGE.agy, x.id);
          groups[g] = { asOf: e.entry.asOf, windows: e.entry.windows, samples: e.samples };
        }
        (slotPreviews.agy = slotPreviews.agy || {})[x.id] = { asOf: groups.gemini.asOf, groups };
      }
    }
    return {
      warnPercent: 80,
      critPercent: 95,
      entries,
      history: { schema_version: 1, status: 'ok', samples },
      slotPreviews,
    };
  }

  function accountStatusPayload() {
    const slotMap = {};
    for (const h of Object.keys(slots)) {
      slotMap[h] = slots[h].list.map(x => ({ id: x.id, harness: h, label: x.label, active: x.id === slots[h].active }));
    }
    const harnessAuth = slots.agy.list.length > 1 ? [] : [
      { harness: 'agy', label: 'Antigravity', single_slot: true, available: true, probed: true, auth_required: unauth },
    ];
    return {
      loopback_peer: true,
      slots: slotMap,
      harness_auth: harnessAuth,
      pi_runtime: { installed: true },
      conversations: conversations.map(c => ({ process: true, status: 'idle', lifecycle: 'active_on', ...c })),
    };
  }

  function switchSlot(body) {
    if (body.conversation_id) {
      const c = conversations.find(x => x.id === body.conversation_id);
      if (!c) return { ok: false, status: 404, body: { error: 'unknown conversation' } };
      if (body.mode === 'now') { c.account_slot_id = body.slot_id; delete c.pending_account_slot; }
      else c.pending_account_slot = body.slot_id === c.account_slot_id ? undefined : body.slot_id;
      return { ok: true, status: 200, body: { conversation_id: c.id, mode: body.mode === 'now' ? 'restarted_2a' : 'queued' } };
    }
    const s = slots[body.harness];
    if (!s || !s.list.some(x => x.id === body.slot_id)) return { ok: false, status: 400, body: { error: 'unknown slot' } };
    s.active = body.slot_id;
    let queued = 0;
    for (const c of conversations) {
      if (c.backend !== body.harness || c.account_slot_id === body.slot_id || c.pending_account_slot === body.slot_id) continue;
      c.pending_account_slot = body.slot_id;
      queued++;
    }
    return { ok: true, status: 200, body: { mode: 'harness_default', queued_count: queued } };
  }

  return { now, usagePayload, accountStatusPayload, switchSlot };
}

module.exports = { createScenarioFixture };
