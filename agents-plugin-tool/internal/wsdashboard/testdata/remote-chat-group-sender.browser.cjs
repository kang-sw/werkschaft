// Real-Chromium geometry for group sender headers: path / name line / bubble / receipt
// reserve their own flow height, so consecutive rows never overlap on narrow viewports.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const frontend = path.resolve(__dirname, '../../../frontend');
const esbuild = require(path.join(frontend, 'node_modules/esbuild'));

async function bundle() {
  const built = await esbuild.build({
    stdin: {
      contents: `import { createTimeline } from "./src/remote-chat/ui-chat.ts";
import { css } from "./src/remote-chat/ui-styles.ts";
import { translator } from "./src/remote-chat/ui-strings.ts";
window.__rc = { createTimeline, css, translator };`,
      resolveDir: frontend, loader: 'ts',
    },
    bundle: true, write: false, format: 'iife', platform: 'browser', target: 'es2022',
  });
  return built.outputFiles[0].text;
}

async function check(browser, script, view) {
  const page = await browser.newPage({ viewport: { width: view.width, height: view.height } });
  await page.setContent('<!doctype html><html><head><meta charset="utf-8"></head><body style="margin:0">' +
    '<div id="host" class="rc-root rc-mobile-shell" style="width:100vw;height:100vh;display:flex;flex-direction:column"></div></body></html>');
  await page.addScriptTag({ content: script });
  const result = await page.evaluate(() => {
    const style = document.createElement('style'); style.textContent = window.__rc.css; document.head.append(style);
    const t = window.__rc.translator({ locale: 'en' });
    const timeline = window.__rc.createTimeline(document, t);
    document.getElementById('host').append(timeline.element);
    const hosts = [{ host_id: 'pc', host_name: 'Workstation-With-A-Long-Machine-Name', is_local: false }, { host_id: 'me', host_name: 'MacBook', is_local: true }];
    const contacts = [
      { host_id: 'pc', session_reply_id: 'a', session_label: 'Research', workspace_name: 'devenv-monorepo-with-long-name', dir_name: 'agent-zesty-refocus-worktree', branch_name: 'impl/develop/wave2c-long-branch-name', is_root: false },
      { host_id: 'me', session_reply_id: 'b', session_label: 'Main', workspace_name: 'devenv', dir_name: 'devenv', branch_name: 'develop', is_root: true },
    ];
    const room = { conv_id: 'g', conv_kind: 'group', members: [] };
    const base = { conv_id: 'g', updated_at: '', display_only: true };
    const longReason = 'peer temporarily unavailable while the relay reconnects and the host drains pending work for this session';
    const messages = [
      { ...base, event_id: '1', role: 'agent', text: 'short', ts: '2026-12-08T01:00:00Z', host_id: 'me', session_reply_id: 'b', sender_label: 'Main',
        receipts: [{ host_id: 'me', session_reply_id: 'b', status: 'rejected', reason: longReason, updated_at: '' }] },
      { ...base, event_id: '2', role: 'agent', text: 'second message with a path above the name', ts: '2026-12-08T01:00:01Z', host_id: 'pc', session_reply_id: 'a', sender_label: 'Research', receipts: [] },
      { ...base, event_id: '3', role: 'human', text: 'human reply', ts: '2026-12-08T01:00:02Z', receipts: [] },
      { ...base, event_id: '4', role: 'agent', text: 'no directory entry', ts: '2026-12-08T01:00:03Z', host_id: 'pc', session_reply_id: 'gone', sender_label: 'Ghost', receipts: [] },
    ];
    timeline.update(messages, room, { contacts, hosts });
    const box = e => { const r = e.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, height: r.height }; };
    const shown = e => e && !e.hidden && e.getClientRects().length ? box(e) : null;
    const container = timeline.element; container.scrollTop = 0;
    return {
      container: box(container), clientWidth: container.clientWidth, scrollWidth: container.scrollWidth,
      doc: { scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth },
      rows: [...container.querySelectorAll('.rc-msg-row')].map(row => ({
        path: shown(row.querySelector('.rc-msg-path')), pathText: row.querySelector('.rc-msg-path').textContent,
        meta: shown(row.querySelector('.rc-msg-meta')), bubble: shown(row.querySelector('.rc-msg-bubble')),
        receipt: shown(row.querySelector('.rc-msg-receipt')), row: box(row),
      })),
    };
  });
  const tag = view.name;
  assert.equal(result.rows.length, 4, tag);
  assert.ok(result.scrollWidth <= result.clientWidth, tag + ' timeline overflows horizontally: ' + JSON.stringify(result));
  assert.ok(result.doc.scroll <= result.doc.client, tag + ' document overflows horizontally');
  assert.equal(result.rows[0].pathText, 'MacBook / devenv / develop', tag);
  assert.equal(result.rows[1].pathText, 'Workstation-With-A-Long-Machine-Name / devenv-monorepo-with-long-name / impl/develop/wave2c-long-branch-name (agent-zesty-refocus-worktree)', tag);
  assert.equal(result.rows[3].pathText, 'Workstation-With-A-Long-Machine-Name', tag);
  assert.equal(result.rows[2].path, null, tag + ' human row has no path');
  assert.ok(result.rows[0].receipt && result.rows[0].receipt.height > 20, tag + ' first receipt must wrap onto several lines: ' + JSON.stringify(result.rows[0].receipt));
  const eps = 0.5;
  assert.ok(result.rows[0].path.top >= result.container.top - eps, tag + ' first path starts inside the timeline');
  result.rows.forEach((r, i) => {
    assert.ok(r.row.left >= result.container.left - eps && r.row.right <= result.container.right + eps, tag + ' row ' + i + ' inside timeline width');
    if (r.path) assert.ok(r.path.bottom <= r.meta.top + eps, tag + ' path above meta row ' + i);
    assert.ok(r.meta.bottom <= r.bubble.top + eps, tag + ' meta above bubble row ' + i);
    if (r.receipt) assert.ok(r.bubble.bottom <= r.receipt.top + eps, tag + ' receipt below bubble row ' + i);
    if (i > 0) {
      const prev = result.rows[i - 1]; const prevEnd = prev.receipt ? prev.receipt.bottom : prev.bubble.bottom;
      const head = r.path || r.meta;
      assert.ok(prevEnd <= head.top + eps, tag + ' row ' + i + ' header overlaps previous row: ' + JSON.stringify({ prevEnd, head }));
    }
  });
  await page.close();
}

(async () => {
  const script = await bundle();
  const browser = await chromium.launch();
  try {
    for (const view of [{ name: 'mobile-360', width: 360, height: 640 }, { name: 'drawer-420', width: 420, height: 700 }]) {
      await check(browser, script, view);
      console.log('PASS group sender geometry ' + view.name);
    }
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exit(1); });
