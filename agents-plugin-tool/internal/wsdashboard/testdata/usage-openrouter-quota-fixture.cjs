// Synthetic /rail/usage fixtures for OpenRouter weekly-quota 7D chart tests.
// No real key, network response, or credential is included; slot IDs are opaque
// 32-hex handles matching the server-side openRouterSlotID shape.
'use strict';

const HOUR = 3600000;
const DAY = 86400000;
// Fixed reproducible clock: Sunday 2026-12-20 12:00 UTC, 12h before the
// Owner's example reset 2026-12-21T00:00:00Z.
const NOW = Date.UTC(2026, 11, 20, 12, 0, 0);
const RESET = Date.UTC(2026, 11, 21, 0, 0, 0);

const ID_SHARED = 'a1b2c3d4e5f60718293a4b5c6d7e8f90';
const ID_UNIFIED = 'b1c2d3e4f5061728394a5b6c7d8e9f01';
const ID_PI = 'c1d2e3f405162738495a6b7c8d9e0f12';
const ID_MULTI = 'd1e2f30415263748596a7b8c9d0e1f23';
const ID_ELIGIBLE_2 = 'e1f2a30415263748596a7b8c9d0e1f34';
const ID_NON_WEEKLY = 'f1a2b30415263748596a7b8c9d0e1f45';
const ID_NO_CAP = 'a2b3c40516273849596a7b8c9d0e1f56';
const ID_EXPIRED = 'b2c3d40516273849696a7b8c9d0e1f67';
const ID_PENDING = 'c2d3e40516273849796a7b8c9d0e1f78';
const ID_MISMATCH = 'd2e3f40516273849896a7b8c9d0e1f89';
const ID_INVALID = 'e2f3a40516273849996a7b8c9d0e1f90';

function iso(ms) { return new Date(ms).toISOString(); }

function weeklyWindow(percent, asOf = NOW, resetsAt = RESET, kind = 'seven_day') {
  return { kind, percent, asOf, resetsAt };
}

function quotaSample(id, percent, asOf, resetsAt = RESET, source = 'via OpenRouter') {
  return { harness: 'openrouter', group: id, kind: 'seven_day', source, slotId: id, resetsAt, asOf, percent };
}

function quotaHistory(id, percent, asOf = NOW, resetsAt = RESET) {
  // Three monotonic observations of the same reset window, <=12h apart so the
  // renderer joins them as one continuous run.
  const start = resetsAt - 7 * DAY;
  const times = [asOf - 12 * HOUR, asOf - 6 * HOUR, asOf].filter(at => at >= start && at <= resetsAt);
  const samples = times.map((at, index) => {
    const fraction = times.length > 1 ? index / (times.length - 1) : 1;
    const pct = index === times.length - 1 ? percent : Math.max(0, Math.min(percent, percent - 18 * (1 - fraction)));
    return quotaSample(id, pct, at, resetsAt);
  });
  return { schema_version: 1, status: samples.length ? 'ok' : 'empty', samples };
}

function openRouterView({ limit = 50, usageWeekly, percent = 0, resetsAt = RESET, limitReset = 'weekly' } = {}) {
  const spend = usageWeekly !== undefined ? usageWeekly : (percent / 100) * limit;
  return {
    totalCredits: 50,
    totalUsage: 32,
    balance: 18,
    limit,
    limitRemaining: Math.max(0, limit - spend),
    limitReset,
    resetsAt: iso(resetsAt),
    usage: 999,
    usageDaily: 3.1,
    usageWeekly: spend,
    usageMonthly: 7,
    totalCostUsd: 4.5,
    totalInputTokens: 1000,
    totalOutputTokens: 200,
    models: []
  };
}

function werkHistory(asOf = NOW) {
  const bucketMs = 3 * HOUR;
  return {
    schemaVersion: 1,
    bucketMs,
    windowEnd: (Math.floor(asOf / bucketMs) + 1) * bucketMs,
    retentionDays: 14,
    modelBuckets: [],
    balanceBuckets: []
  };
}

// One opaque key slot. defaults to an eligible weekly window at `percent`.
function weeklySlot(id, {
  shared = false,
  piSlots = [],
  activePiSlot = '',
  percent = 50,
  limit = 50,
  usageWeekly,
  asOf = NOW,
  resetsAt = RESET,
  windows,
  extraWindows = [],
  pending = false,
  group,
  harness = 'openrouter',
  history = null,
  view = null
} = {}) {
  const win = weeklyWindow(percent, asOf, resetsAt);
  return {
    id,
    shared,
    piSlots,
    activePiSlot,
    entry: {
      harness,
      group: group !== undefined ? group : id,
      source: 'via OpenRouter',
      status: 'ok',
      pending,
      asOf,
      windows: windows !== undefined ? windows : [...extraWindows, win],
      openrouter: view || openRouterView({ limit, usageWeekly, percent, resetsAt })
    },
    history: history || werkHistory(asOf),
    quotaHistory: quotaHistory(id, percent, asOf, resetsAt)
  };
}

function accountStatus(now = NOW) {
  const slots = {
    'pi-rpc': [
      { id: 'default', harness: 'pi-rpc', label: 'Default', active: true },
      { id: 'work', harness: 'pi-rpc', label: 'Work', active: false }
    ]
  };
  return { loopback_peer: true, slots, conversations: [], now };
}

function baselineEntries(now = NOW) {
  const reset5h = now + 3 * HOUR;
  const reset7d = now + 4 * DAY;
  const claude5 = weeklyWindow(34, now, reset5h, 'five_hour');
  const claude7 = weeklyWindow(52, now, reset7d, 'seven_day');
  const codex5 = weeklyWindow(18, now, now + 2 * HOUR, 'five_hour');
  const codex7 = weeklyWindow(64, now, now + 3 * DAY, 'seven_day');
  const samples = [
    { harness: 'claude', kind: 'five_hour', source: 'Claude push', resetsAt: reset5h, asOf: now - 2 * HOUR, percent: 20 },
    { harness: 'claude', kind: 'five_hour', source: 'Claude push', resetsAt: reset5h, asOf: now, percent: 34 },
    { harness: 'claude', kind: 'seven_day', source: 'Claude push', resetsAt: reset7d, asOf: now - DAY, percent: 41 },
    { harness: 'claude', kind: 'seven_day', source: 'Claude push', resetsAt: reset7d, asOf: now, percent: 52 },
    { harness: 'codex', kind: 'five_hour', source: 'via Codex CLI', resetsAt: now + 2 * HOUR, asOf: now - 2 * HOUR, percent: 9 },
    { harness: 'codex', kind: 'five_hour', source: 'via Codex CLI', resetsAt: now + 2 * HOUR, asOf: now, percent: 18 },
    { harness: 'codex', kind: 'seven_day', source: 'via Codex CLI', resetsAt: now + 3 * DAY, asOf: now - DAY, percent: 50 },
    { harness: 'codex', kind: 'seven_day', source: 'via Codex CLI', resetsAt: now + 3 * DAY, asOf: now, percent: 64 }
  ];
  return {
    entries: [
      { harness: 'claude', source: 'Claude push', asOf: now, windows: [claude5, claude7] },
      { harness: 'codex', source: 'via Codex CLI', asOf: now, windows: [codex5, codex7] },
      {
        harness: 'openrouter', label: 'OpenRouter', asOf: now,
        windows: [],
        openrouter: openRouterView({ percent: 77.331 })
      }
    ],
    history: { schema_version: 1, status: 'ok', samples },
    werkHistory: werkHistory(now)
  };
}

// Baseline with the OpenRouter key-slot collection replaced or omitted.
function usagePayload(slots, now = NOW, { includeSlots = true } = {}) {
  const payload = baselineEntries(now);
  if (includeSlots) payload.openRouterSlots = slots || [];
  return payload;
}

function multiSlots(now = NOW) {
  return [
    // Same fingerprint held by shared credentials and the active Pi default slot.
    weeklySlot(ID_UNIFIED, { shared: true, piSlots: ['default'], activePiSlot: 'default', percent: 77.331, usageWeekly: 38.6655, asOf: now, resetsAt: RESET }),
    // Distinct inactive Pi key held by the work slot.
    weeklySlot(ID_PI, { shared: false, piSlots: ['work'], percent: 45, asOf: now, resetsAt: RESET })
  ];
}

function multiHolderSlots(now = NOW) {
  return [
    weeklySlot(ID_MULTI, { shared: true, piSlots: ['default', 'work'], activePiSlot: 'default', percent: 64, asOf: now, resetsAt: RESET })
  ];
}

function sharedOnlySlots(now = NOW) {
  return [weeklySlot(ID_SHARED, { shared: true, percent: 77.331, usageWeekly: 38.6655, asOf: now, resetsAt: RESET })];
}

function piOnlySlots(now = NOW) {
  return [weeklySlot(ID_PI, { shared: false, piSlots: ['work'], activePiSlot: 'work', percent: 45, asOf: now, resetsAt: RESET })];
}

function unifiedSlots(now = NOW) {
  return [weeklySlot(ID_UNIFIED, { shared: true, piSlots: ['default'], activePiSlot: 'default', percent: 77.331, usageWeekly: 38.6655, asOf: now, resetsAt: RESET })];
}

function pacingSlots(now = NOW) {
  return [
    weeklySlot(ID_UNIFIED, { shared: true, piSlots: ['default'], activePiSlot: 'default', percent: 77.331, usageWeekly: 38.6655, asOf: now, resetsAt: RESET }),
    weeklySlot(ID_PI, { shared: false, piSlots: ['work'], percent: 95, asOf: now, resetsAt: RESET })
  ];
}

function ineligibleSlots(now = NOW) {
  const fiveOnly = weeklyWindow(55, now, now + 2 * HOUR, 'five_hour');
  const expiredAt = now - HOUR;
  const expired = weeklySlot(ID_EXPIRED, { shared: true, percent: 77.331, asOf: now - 2 * HOUR, resetsAt: expiredAt });
  // expired window must satisfy AsOf < ResetsAt <= AsOf + 7d for its history.
  expired.quotaHistory = quotaHistory(ID_EXPIRED, 77.331, now - 2 * HOUR, expiredAt);
  const invalidHigh = weeklySlot(ID_INVALID, { shared: false, piSlots: ['work'], percent: 100.1, asOf: now, resetsAt: RESET });
  return [
    weeklySlot(ID_NO_CAP, { shared: true, piSlots: ['default'], activePiSlot: 'default', windows: [], view: openRouterView({ limit: null, limitReset: 'weekly', percent: 0 }) }),
    // Projected slots only carry seven_day windows for eligible weekly keys;
    // a daily reset with no weekly cap leaves windows empty.
    weeklySlot(ID_NON_WEEKLY, { shared: false, piSlots: ['work'], windows: [], view: openRouterView({ percent: 40, limitReset: 'daily' }) }),
    weeklySlot(ID_ELIGIBLE_2, { shared: false, piSlots: ['default'], windows: [fiveOnly] }),
    expired,
    weeklySlot(ID_PENDING, { shared: false, piSlots: ['work'], pending: true, windows: [] }),
    weeklySlot(ID_ELIGIBLE_2 + 'x', { shared: false, piSlots: ['work'], percent: 30, group: ID_MISMATCH }),
    weeklySlot(ID_MISMATCH, { shared: false, piSlots: ['work'], harness: 'claude', percent: 30 }),
    invalidHigh
  ];
}

function pendingRecoverySlots(now = NOW) {
  return [weeklySlot(ID_PENDING, { shared: false, piSlots: ['work'], pending: true, percent: 55, asOf: now, resetsAt: RESET })];
}

function mixedSlots(now = NOW) {
  return [
    weeklySlot(ID_UNIFIED, { shared: true, piSlots: ['default'], activePiSlot: 'default', percent: 77.331, usageWeekly: 38.6655, asOf: now, resetsAt: RESET }),
    weeklySlot(ID_NO_CAP, { shared: false, piSlots: ['work'], windows: [], view: openRouterView({ limit: null, limitReset: 'weekly', percent: 0 }) })
  ];
}

function longLabelSlots(now = NOW) {
  const prefix = ['default', 'alpha-release-channel', 'beta-release-channel', 'gamma-release-channel'];
  return [
    weeklySlot(ID_ELIGIBLE_2, { shared: true, piSlots: prefix.concat('epsilon-east'), activePiSlot: 'default', percent: 52, asOf: now, resetsAt: RESET }),
    weeklySlot(ID_INVALID, { shared: true, piSlots: prefix.concat('epsilon-west'), activePiSlot: 'default', percent: 68, asOf: now, resetsAt: RESET })
  ];
}

function expiredSlots(now = NOW) {
  const before = now - HOUR;
  const exact = weeklySlot(ID_EXPIRED, { shared: true, percent: 60, asOf: now - 2 * HOUR, resetsAt: before });
  const boundary = weeklySlot(ID_PENDING, { shared: false, piSlots: ['work'], percent: 40, asOf: now - HOUR, resetsAt: now });
  // Keep history consistent with each shortened reset window.
  exact.quotaHistory = quotaHistory(ID_EXPIRED, 60, now - 2 * HOUR, before);
  boundary.quotaHistory = quotaHistory(ID_PENDING, 40, now - HOUR, now);
  return [exact, boundary];
}

function fiveHourExclusionSlots(now = NOW) {
  const five = weeklyWindow(55, now, now + 2 * HOUR, 'five_hour');
  // Both windows present: only seven_day may reach the 7D chart, never 5H.
  return [
    weeklySlot(ID_UNIFIED, { shared: true, piSlots: ['default'], activePiSlot: 'default', percent: 77.331, usageWeekly: 38.6655, asOf: now, resetsAt: RESET, extraWindows: [five] }),
    weeklySlot(ID_PI, { shared: false, piSlots: ['work'], percent: 45, asOf: now, resetsAt: RESET, extraWindows: [five] })
  ];
}

function zeroDeltaSlots(now = NOW) {
  return [weeklySlot(ID_SHARED, {
    shared: true,
    percent: (46.42857142857143 / 50) * 100,
    usageWeekly: 46.42857142857143,
    asOf: now,
    resetsAt: RESET
  })];
}

module.exports = {
  HOUR, DAY, NOW, RESET,
  ID_SHARED, ID_UNIFIED, ID_PI, ID_MULTI, ID_ELIGIBLE_2,
  ID_NON_WEEKLY, ID_NO_CAP, ID_EXPIRED, ID_PENDING, ID_MISMATCH, ID_INVALID,
  iso, weeklyWindow, quotaSample, quotaHistory, openRouterView, werkHistory, weeklySlot,
  accountStatus, baselineEntries, usagePayload, multiSlots, multiHolderSlots,
  sharedOnlySlots, piOnlySlots, unifiedSlots, pacingSlots, ineligibleSlots,
  pendingRecoverySlots, mixedSlots, longLabelSlots,
  expiredSlots, fiveHourExclusionSlots, zeroDeltaSlots
};
