'use strict';

const assert = require('node:assert/strict');

const MiB = 2 ** 20;
const seq = (n, fn) => Array.from({ length: n }, (_, i) => fn(i));
function live(ts) {
  const t = ts / 1000;
  return {
    ts,
    core_pct: seq(32, i => Math.round(46 + 28 * Math.sin(t / 6 + i / 4) + 19 * Math.cos(t * i))),
    net_rx_bps: Math.round((6 + 4 * Math.cos(t)) * MiB),
    net_tx_bps: Math.round((2 + Math.sin(t / 3)) * MiB),
  };
}
function aggregate(ts) {
  const t = ts / 1000;
  return {
    ts, cpu_pct: 45 + 12 * Math.sin(t / 6), mem_pct: 64 + 3 * Math.cos(t / 15),
    disk_read_bps: (23 + 19 * Math.sin(t / 7)) * MiB, disk_write_bps: (8 + 7 * Math.cos(t)) * MiB,
  };
}

function processes(tick) {
  function row(pid, ppid, name, role, load) {
    return {
      pid, ppid, name, role, state: 'running', summary: false, child_count: 0,
      cpu_pct: load, rss_bytes: (38 + pid % 173 + tick % 5) * MiB,
      io_read_bps: 1250 * (pid % 421), io_write_bps: 610 * (pid % 271), handles: 37 + pid % 153,
      status: { cpu: 'ok', rss: 'ok', io: 'ok', handles: 'ok' },
    };
  }
  const workers = ['node', 'rustc', 'gopls', 'clang', 'esbuild', 'git', 'go', 'python3', 'swift-frontend'];
  return [
    { ...row(2710, 935, 'ws-mcp', 'ws-mcp', 5.1), root: true },
    row(2801, 2710, 'codex', 'agent', 7.2),
    row(2802, 2801, 'node', 'agent', 0.3),
    row(2803, 2802, 'typescript-language-server', 'agent', 0.2),
    row(2830, 2710, 'go test', 'exec', 6.1),
    row(2901, 2710, 'ws-mcp-core', 'ws-mcp', 3.9),
    row(2920, 2901, 'claude', 'agent', 2.3),
    row(2930, 2710, 'bash', 'exec', 0),
    { ...row(2931, 2710, 'worker', 'exec', null), rss_bytes: null, handles: null,
      io_read_bps: null, io_write_bps: null, status: { cpu: 'warming', rss: 'failed', io: 'failed', handles: 'failed' } },
    ...seq(190, i => row(3100 + i, 2830, workers[i % workers.length], 'exec', (i % 7) / 50)),
    { ...row(-10843, 2710, 'exec', 'exec', 2), state: '', summary: true, child_count: 101,
      rss_bytes: 913 * MiB, handles: 1387, io_read_bps: 3 * MiB, io_write_bps: MiB },
  ];
}

function snapshot(url, now, limited) {
  const ts = 1800000000000 + now;
  const metrics = aggregate(ts);
  const host = {
    ...metrics, ...live(ts), os: 'linux', core_count: 32, daemon_pid: 2710,
    daemon_threads: 42, daemon_handles: 132, uptime_s: 85472 + now / 1000,
    mem_used_bytes: Math.round(metrics.mem_pct * 32768 * MiB / 100), mem_total_bytes: 32768 * MiB,
    swap_used_bytes: 268 * MiB, swap_total_bytes: 4096 * MiB,
    status: { cpu: 'ok', cores: 'ok', memory: 'ok', swap: 'ok', disk: 'ok', network: 'ok',
      uptime: 'ok', threads: 'ok', handles: 'ok' },
  };
  if (limited) {
    Object.assign(host, { os: 'darwin', disk_read_bps: null, disk_write_bps: null, net_rx_bps: null,
      net_tx_bps: null, mem_pct: null, mem_used_bytes: null, mem_total_bytes: null });
    Object.assign(host.status, { disk: 'unsupported', network: 'warming', memory: 'failed' });
  }
  const body = { capabilities: { disk: !limited, gpu: false, vram: false, handles: 'fd' }, host };
  if (url.searchParams.get('processes') !== '0') {
    Object.assign(body, { processes: processes(Math.floor(now / 1000)), process_ts: ts, total_processes: 300,
      truncated: true, attribution: 'degraded', process_status: 'ok' });
  }
  if (url.searchParams.get('history') === '1') {
    const bucket = Math.floor(ts / 5000) * 5000;
    body.history = {
      aggregate: seq(12, i => aggregate(bucket - (11 - i) * 5000)),
      aggregate_step_ms: 5000, disk_validity_known: false,
      live: seq(30, i => live(ts - (29 - i) * 2000)),
    };
    // Legacy buckets use zero for both idle and unavailable disk rates.
    Object.assign(body.history.aggregate[2], { disk_read_bps: 0, disk_write_bps: 0 });
  }
  return body;
}

// Keep native fetch, AbortSignal and body consumption. Requests made before
// registration or outside the session frame also reach this route.
async function intercept(context, errors) {
  const source = { next: 200, calls: [], modules: 0 };
  context.on('request', req => {
    if (/\/tasks-panel-[a-f0-9]+\.mjs$/.test(req.url())) source.modules++;
  });
  await context.route('**/api/tasks/snapshot*', async route => {
    try {
      const req = route.request(), url = new URL(req.url());
      const mode = source.next;
      source.next = 200;
      source.calls.push(url.search);
      assert.equal(req.method(), 'GET');
      if (mode === 'hold') {
        source.release = () => route.fulfill({ status: 403, json: { code: 'forbidden' } });
        return;
      }
      if (mode === 'network') return await route.abort('failed');
      if (typeof mode === 'number' && mode !== 200) {
        const json = mode === 401 ? { error: 'login_required' } : { code: mode === 403 ? 'forbidden' : 'unavailable' };
        return await route.fulfill({ status: mode, json });
      }
      const now = await req.frame().evaluate(() => window.tasksProbe.now);
      await route.fulfill({ json: snapshot(url, now, mode === 'limited'), headers: { 'Cache-Control': 'no-store' } });
    } catch (e) {
      errors.push(String(e));
      console.error(e);
    }
  });
  return source;
}

module.exports = { intercept };
