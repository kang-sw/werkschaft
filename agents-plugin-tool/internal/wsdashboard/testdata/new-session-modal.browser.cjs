// Run by TestNewSessionModalBrowser against an isolated page fixture.
// argv: <base> <shots dir|"">
// Covers the redesigned v3 New Session modal in dark & light themes at wide
// (1280px) and narrow (480px) viewports: searchable Named Tier pill, editable
// Model combobox + custom entry, horizontal drag Effort knob + keyboard +
// reset, permission capsules + collapsed Advanced native disclosure + danger
// CTA state, plugin isolation switch, Escape/scrim/close dismissal, and wide
// Model/Effort box getBoundingClientRect() alignment (<= 1px). The visual
// fixture advertises workflow_mode and workflow_prefer_subagent together, so
// every theme/width pass also checks that the workflow row (mode selector +
// delegation switch) is visible, unclipped, and clear of its neighbors.
// runDelegationSidecarFlow covers the delegation switch (snapshot-seeded,
// touch-only emission, explicit pins, capability gating, no persistence,
// Claude Import refusal) and the default-ON whiteboard sidecar (explicit
// uncheck persistence, Whiteboard-OFF carry, legacy false, Import rules).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, shots] = process.argv.slice(2);

const LEVELS = ['read-only', 'workdir-write', 'full'];
const CHOICES = {
  harnesses: [
    {
      harness: 'claude', lead: true, available: true,
      whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_slots: true, user_message_pre_router: true,
      // Realistic remote support: os is omitempty, so one profile omits it.
      computer_use_remote_access: true,
      computer_use_remote_profiles: [{ name: 'wsl-build', host: 'pc.lan', os: 'windows' }, { name: 'mac-mini', host: 'mini.lan' }],
      workflow_mode: true, workflow_prefer_subagent: true,
      models: [{ id: 'claude-opus-4-7' }, { id: 'claude-sonnet-4-6' }, { id: 'claude-haiku-4-5' }],
      efforts: ['low', 'medium', 'high', 'max'],
      permission_modes: ['auto', 'default', 'acceptEdits', 'plan', 'dontAsk', 'bypassPermissions'],
      permission_levels: LEVELS
    },
    {
      harness: 'codex', lead: true, available: true,
      whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_slots: true, user_message_pre_router: true,
      workflow_mode: true, workflow_prefer_subagent: true,
      models: [{ id: 'gpt-5.4' }, { id: 'gpt-5.4-mini' }],
      efforts: ['low', 'medium', 'high', 'xhigh'],
      permission_modes: ['read-only', 'workspace-write', 'danger-full-access'],
      permission_levels: LEVELS
    },
    {
      harness: 'agy', lead: true, available: true,
      whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_slots: true, user_message_pre_router: true,
      workflow_mode: true, workflow_prefer_subagent: true,
      models: [{ id: 'gemini-3-pro' }],
      efforts: ['low', 'high'],
      permission_modes: ['auto'],
      permission_levels: LEVELS
    },
    {
      harness: 'werk', lead: true, available: true,
      whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_slots: true, user_message_pre_router: true,
      workflow_mode: true, workflow_prefer_subagent: true,
      model_providers: ['openrouter', 'openai'],
      models: [{ id: 'vendor/fast', provider: 'openrouter' }, { id: 'gpt-5.4', provider: 'openai', display_name: 'GPT-5.4' }],
      efforts: [],
      permission_modes: [],
      permission_levels: LEVELS
    }
  ],
  tiers: [
    // Daemon order: custom bundles (group bundle; none for older daemons), then native harness tiers.
    { name: 'deep-design', trace: 'deep-design', group: 'bundle', harness: 'claude', model: 'claude-opus-4-7', effort: 'max' },
    { name: 'fast-codex', trace: 'fast-codex', group: 'bundle', harness: 'codex', model: 'gpt-5.4-mini', effort: 'low' },
    { name: 'ws-pin-hidden', trace: 'ws-pin-hidden', harness: 'codex', model: 'gpt-5.4', effort: 'high' },
    { name: 'broken-tier', error: 'tier "broken-tier": unavailable' },
    { name: 'claude.small', trace: 'claude.small', group: 'native', harness: 'claude', model: 'claude-haiku-4-5', effort: 'low' },
    { name: 'codex.medium', trace: 'codex.medium', group: 'native', harness: 'codex', model: 'gpt-5.4', effort: 'medium' },
    { name: 'codex.xlarge', group: 'native', error: 'tier "codex.xlarge": no model' }
  ],
  last: {}
};

function out(name) { return shots ? path.join(shots, name) : undefined; }

// Plain-folder actions live in a tray revealed by their own workspace header.
async function clickNewSession(page) {
  const btn = page.locator('#rail .rnew').first();
  await btn.waitFor();
  const bar = btn.locator('xpath=ancestor::div[@class="wsbar"]');
  if (await bar.count()) await bar.hover();
  await btn.click();
}

// Narrow viewports (<= 820px) fold the workflow and Session Controls cards
// into accordion sections that start collapsed on every open. Flows that
// drive controls inside them expand every rendered section first; wide
// layouts hide the triggers and always show the bodies, so this is a no-op.
async function expandSections(modal) {
  await modal.evaluate(el => {
    for (const tg of el.querySelectorAll('.ns-acc-tg[aria-expanded="false"]')) if (tg.getClientRects().length) tg.click();
  });
}

const PREFER_SW = '[data-prefer-subagent-switch]';

// The page fixture has no config backend (its project snapshot answers 500,
// which the modal ignores), so the snapshot the modal reads is scripted. The
// first rail entry is a plain folder, so the mode part mirrors the daemon's
// non-git fallback. config_workflow_mode_test.go pins the real wire field.
function snapshotBody(posture) {
  const snap = {
    workspace_workflow_mode: { configured_mode: 'wsflow', effective_mode: 'vanilla', source_scope: 'builtin', fallback: true, fallback_reason: 'non_git_workspace' }
  };
  if (posture !== undefined) snap.workspace_workflow_prefer_subagent = posture;
  return snap;
}
function isProjectSnapshot(url) {
  return url.pathname === '/api/config/snapshot' && url.searchParams.get('scope') === 'project';
}

// The workflow row (mode selector + delegation switch) sits in the right
// column between the permission card and the Session Controls section. It
// must be rendered, unclipped, hit-test reachable, and clear of the mode
// selector and every neighbor. The plugin isolation switch shares the .ns-sw
// class, so switches are identified by their data attributes and the
// permission-card/workflow-row containers.
async function assertWorkflowRow(modal, tag) {
  const m = await modal.evaluate(el => {
    const q = s => el.querySelector(s);
    const dgEl = q('.ns-dg');
    if (dgEl) dgEl.scrollIntoView({ block: 'center' });
    const rect = n => { const r = n.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, width: r.width, height: r.height }; };
    const vis = n => {
      if (!n) return false;
      const cs = getComputedStyle(n);
      return !n.hidden && cs.display !== 'none' && cs.visibility === 'visible' && Number(cs.opacity) > 0;
    };
    const hit = n => {
      const r = n.getBoundingClientRect();
      const t = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      return !!t && (t === n || n.contains(t));
    };
    const clipped = n => n.scrollWidth > n.clientWidth + 1 || n.scrollHeight > n.clientHeight + 1;
    const wf = q('.ns-wf'), wm = q('.ns-wm'), dg = dgEl, sw = q('[data-prefer-subagent-switch]');
    const lbl = q('.ns-dg > .ns-lbl'), desc = q('.ns-dg-desc'), foot = q('.ns-foot'), col = q('.ns-col-r'), ctl = q('.ns-acc-ctl');
    const iso = q('[data-iso-switch]');
    const swLbl = sw && document.getElementById(sw.getAttribute('aria-labelledby') || '');
    return {
      visible: { wf: vis(wf), wm: vis(wm), dg: vis(dg), sw: vis(sw), lbl: vis(lbl), desc: vis(desc) },
      wf: rect(wf), wm: rect(wm), dg: rect(dg), sw: rect(sw), lbl: rect(lbl), desc: rect(desc),
      foot: rect(foot), col: rect(col), ctl: rect(ctl), inCol: !!wf.closest('.ns-col-r'),
      hit: { sw: hit(sw), lbl: hit(lbl), desc: hit(desc) },
      clip: { wf: clipped(wf), dg: clipped(dg), lbl: clipped(lbl), desc: clipped(desc) },
      switches: el.querySelectorAll('.ns-sw').length,
      isoInFoot: !!iso && !!iso.closest('.ns-foot') && !iso.closest('.ns-wf'),
      swInRow: !!sw && !!sw.closest('.ns-wf') && !sw.closest('.ns-foot') && sw !== iso,
      role: sw && sw.getAttribute('role'),
      name: swLbl ? swLbl.textContent : '',
      descText: desc ? desc.textContent : ''
    };
  });
  const J = JSON.stringify(m);
  for (const [k, v] of Object.entries(m.visible)) assert.equal(v, true, `${tag}: workflow row part ${k} is rendered: ${J}`);
  for (const [k, v] of Object.entries(m.hit)) assert.equal(v, true, `${tag}: workflow row part ${k} is not covered: ${J}`);
  for (const [k, v] of Object.entries(m.clip)) assert.equal(v, false, `${tag}: workflow row part ${k} is not clipped: ${J}`);
  assert.equal(m.switches, 2, `${tag}: exactly the isolation and delegation switches use .ns-sw`);
  assert.equal(m.isoInFoot, true, `${tag}: plugin isolation switch stays in the footer`);
  assert.equal(m.swInRow, true, `${tag}: delegation switch lives in the workflow row`);
  assert.equal(m.role, 'switch');
  assert.equal(m.name, '서브에이전트 우선 위임', `${tag}: delegation switch is labelled`);
  assert.match(m.descText, /리뷰는 유지됩니다/, `${tag}: delegation description is localized`);
  const e = 0.5;
  assert.equal(m.inCol, true, `${tag}: workflow row lives in the right column`);
  assert(m.wf.top >= m.foot.bottom - e, `${tag}: workflow row sits below the permission card: ${J}`);
  assert(m.wf.bottom <= m.ctl.top + e, `${tag}: workflow row sits above Session Controls: ${J}`);
  assert(m.wf.left >= m.col.left - e && m.wf.right <= m.col.right + e, `${tag}: workflow row stays inside its column: ${J}`);
  const inside = (a, b) => a.left >= b.left - e && a.right <= b.right + e && a.top >= b.top - e && a.bottom <= b.bottom + e;
  const apart = (a, b) => a.left >= b.right - e || b.left >= a.right - e || a.top >= b.bottom - e || b.top >= a.bottom - e;
  assert(inside(m.wm, m.wf) && inside(m.dg, m.wf), `${tag}: mode selector and delegation stay inside the row: ${J}`);
  assert(apart(m.wm, m.dg), `${tag}: delegation does not overlap the mode selector: ${J}`);
  assert(inside(m.sw, m.dg) && inside(m.desc, m.dg) && inside(m.lbl, m.dg), `${tag}: delegation parts stay inside their section: ${J}`);
  assert(apart(m.sw, m.desc), `${tag}: switch and description do not overlap: ${J}`);
  assert(m.lbl.bottom <= Math.min(m.sw.top, m.desc.top) + e, `${tag}: delegation label sits above the switch row: ${J}`);
  assert(m.sw.width >= 28 && m.sw.height >= 16, `${tag}: delegation switch track is full size: ${J}`);
  assert(m.desc.width >= 120 && m.desc.height >= 12, `${tag}: delegation description has room: ${J}`);
  const sideBySide = m.dg.left >= m.wm.right - e;
  console.log(`WFROW ${tag}: ${sideBySide ? 'side-by-side' : 'stacked'} wf=${m.wf.width.toFixed(1)}x${m.wf.height.toFixed(1)} wm=${m.wm.width.toFixed(1)} dg=${m.dg.width.toFixed(1)}x${m.dg.height.toFixed(1)} desc=${m.desc.width.toFixed(1)}x${m.desc.height.toFixed(1)}`);
  return m;
}

// Every locale's workspace-default label, its {0} filled the way the fixture
// fills it (the plain-folder effective mode, vanilla), read from the shipped
// translation tables so a new or longer translation is covered automatically.
const I18N_TABLES = path.join(__dirname, '..', '..', 'wsi18n', 'tables');
const WM_DEFAULT_LABELS = fs.readdirSync(I18N_TABLES).filter(f => f.endsWith('.json')).sort().map(f => {
  const t = JSON.parse(fs.readFileSync(path.join(I18N_TABLES, f), 'utf8'));
  const label = t['js.lead.workflow_mode.default'], mode = t['js.workflow.mode.vanilla.title'];
  assert.equal(typeof label, 'string', `${f}: workspace-default label is translated`);
  assert.equal(typeof mode, 'string', `${f}: vanilla mode title is translated`);
  return { locale: f.slice(0, -'.json'.length), text: label.replace('{0}', mode) };
});

// The mode selector's segments must show their whole label: the rendered
// Korean labels are measured in place, then each locale's workspace-default
// label is swapped into its segment and measured, and the original restored.
// A label fits when its text box lies inside the segment's padding box, with
// no overflow, and the segments stay apart inside the track and the row. The
// row lives in a half-width column (or the narrow single column), so only the
// workspace-default label, which can be longer than the whole track, may wrap;
// it is never clipped, and every other label stays on one line.
async function assertWorkflowLabelsFit(modal, tag) {
  const res = await modal.evaluate((el, labels) => {
    const wf = el.querySelector('.ns-wf'), track = el.querySelector('.ns-wm .ns-hs');
    const btns = [...track.querySelectorAll('button[data-wm]')];
    const def = btns.find(b => b.getAttribute('data-wm') === '');
    const box = r => ({ left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height });
    const fit = b => {
      const cs = getComputedStyle(b), br = b.getBoundingClientRect();
      const range = document.createRange();
      range.selectNodeContents(b);
      const text = range.getBoundingClientRect();
      const lines = new Set([...range.getClientRects()].filter(x => x.width > 0).map(x => Math.round(x.top))).size;
      return {
        wm: b.getAttribute('data-wm'), label: b.textContent, lines, text: box(text), btn: box(br),
        inner: { left: br.left + parseFloat(cs.paddingLeft), right: br.right - parseFloat(cs.paddingRight), top: br.top + parseFloat(cs.paddingTop), bottom: br.bottom - parseFloat(cs.paddingBottom) },
        overflow: b.scrollWidth > b.clientWidth + 1 || b.scrollHeight > b.clientHeight + 1
      };
    };
    const frame = () => ({
      segs: btns.map(fit), track: box(track.getBoundingClientRect()), wf: box(wf.getBoundingClientRect()),
      modalOverflow: el.scrollWidth > el.clientWidth + 1
    });
    const original = def.textContent;
    const out = { own: frame(), locales: [] };
    try {
      for (const l of labels) {
        def.textContent = l.text;
        out.locales.push({ locale: l.locale, ...frame() });
      }
    } finally {
      def.textContent = original;
    }
    out.restored = def.textContent === original;
    return out;
  }, WM_DEFAULT_LABELS);
  const e = 0.5;
  const inside = (a, b) => a.left >= b.left - e && a.right <= b.right + e && a.top >= b.top - e && a.bottom <= b.bottom + e;
  const apart = (a, b) => a.left >= b.right - e || b.left >= a.right - e || a.top >= b.bottom - e || b.top >= a.bottom - e;
  const check = (f, who) => {
    const J = JSON.stringify(f);
    assert.equal(f.segs.length, 3, `${who}: three mode segments`);
    for (const s of f.segs) {
      assert(s.label.trim().length > 0, `${who}: segment ${JSON.stringify(s.wm)} has a label: ${J}`);
      assert.equal(s.overflow, false, `${who}: segment ${JSON.stringify(s.wm)} label does not overflow: ${J}`);
      assert(inside(s.text, s.inner), `${who}: segment ${JSON.stringify(s.wm)} label "${s.label}" fits inside its padding box: ${J}`);
      assert(inside(s.btn, f.track), `${who}: segment ${JSON.stringify(s.wm)} stays inside the track: ${J}`);
      assert(s.lines >= 1, `${who}: segment ${JSON.stringify(s.wm)} renders its text: ${J}`);
      if (s.wm !== '') assert.equal(s.lines, 1, `${who}: segment ${JSON.stringify(s.wm)} label stays on one line: ${J}`);
    }
    for (let i = 0; i < f.segs.length; i++) for (let j = i + 1; j < f.segs.length; j++) {
      assert(apart(f.segs[i].btn, f.segs[j].btn), `${who}: segments ${i} and ${j} do not overlap: ${J}`);
    }
    assert(inside(f.track, f.wf), `${who}: mode track stays inside the workflow row: ${J}`);
    assert.equal(f.modalOverflow, false, `${who}: no horizontal modal overflow: ${J}`);
  };
  check(res.own, `${tag}/ko(rendered)`);
  assert.equal(res.own.segs.find(s => s.wm === '').lines, 1, `${tag}: rendered Korean default label stays on one line`);
  assert.match(res.own.segs.find(s => s.wm === '').label, /^워크스페이스 기본값 따르기 \(vanilla\)$/, `${tag}: rendered default label is the full Korean text`);
  assert.equal(res.locales.length, WM_DEFAULT_LABELS.length);
  for (const f of res.locales) check(f, `${tag}/${f.locale}`);
  assert.equal(res.restored, true, `${tag}: original default label restored`);
  const def = f => f.segs.find(s => s.wm === '');
  console.log(`WMFIT ${tag}: ko(rendered)=${def(res.own).btn.width.toFixed(1)}px/${def(res.own).lines}l ` +
    res.locales.map(f => `${f.locale}=${def(f).btn.width.toFixed(1)}px/${def(f).lines}l`).join(' '));
}

// The theme a visual pass names must be the one painted: the root carries the
// matching data-theme, and the modal's surface/ink luminance runs the right
// way (dark surface under light ink, or the reverse) with a clear gap.
async function assertThemeActive(modal, theme, tag) {
  const t = await modal.evaluate(el => {
    const lum = c => {
      const n = (c.match(/-?[\d.]+/g) || []).map(Number);
      const scale = /^color\(/.test(c) ? 1 : 255;
      const ch = v => { v /= scale; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
      return 0.2126 * ch(n[0]) + 0.7152 * ch(n[1]) + 0.0722 * ch(n[2]);
    };
    const cs = getComputedStyle(el);
    return { attr: document.documentElement.getAttribute('data-theme'), bg: cs.backgroundColor, fg: cs.color, bgL: lum(cs.backgroundColor), fgL: lum(cs.color) };
  });
  const J = JSON.stringify(t);
  assert.equal(t.attr, theme, `${tag}: root data-theme is ${theme}: ${J}`);
  if (theme === 'light') {
    assert(t.bgL > 0.6 && t.fgL < 0.2, `${tag}: light modal paints a light surface with dark ink: ${J}`);
  } else {
    assert(t.bgL < 0.1 && t.fgL > 0.5, `${tag}: dark modal paints a dark surface with light ink: ${J}`);
  }
  console.log(`THEME ${tag}: data-theme=${t.attr} bg=${t.bg} (L=${t.bgL.toFixed(3)}) fg=${t.fg} (L=${t.fgL.toFixed(3)})`);
}

async function runUnifiedControlsFlow(browser, base) {
  const context = await browser.newContext({
    viewport: { width: 1280, height: 900 }, colorScheme: 'dark', locale: 'ko-KR', serviceWorkers: 'block'
  });
  await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
  const choices = JSON.parse(JSON.stringify(CHOICES));
  const posts = [], labels = [], seq = [];
  let createdId = 'freshsess';
  await context.route('**/*', async route => {
    const req = route.request(), url = new URL(req.url());
    if (url.origin !== base) return route.abort();
    if (url.pathname === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
    if (url.pathname === '/support/choices') return route.fulfill({ json: choices, headers: { 'Cache-Control': 'no-store' } });
    if (url.pathname === '/api/http-auth/slots') return route.fulfill({ json: { slots: [
      { id: 'gh:ci', slot: 'ci', target_url: 'https://api.github.com/', visibility: 'explicit-grant', auth_method: 'bearer' }
    ] } });
    if (url.pathname === '/api/ext/chat/plugins') return route.fulfill({ json: { plugins: [{ plugin_id: 'mock-chat', display_name: 'Mock Chat', status: 'ready' }, { plugin_id: 'slack', display_name: 'Slack', status: 'stopped' }] } });
    if (url.pathname.startsWith('/agents/leads')) {
      posts.push({ path: url.pathname, body: req.postDataJSON() });
      seq.push('lead');
      return route.fulfill({ status: 201, json: { id: createdId } });
    }
    if (url.pathname === '/s/' + createdId + '/label') {
      labels.push(req.postDataJSON());
      return route.fulfill({ json: { label: req.postDataJSON().label } });
    }
    if (url.pathname === '/s/' + createdId) {
      return route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>fresh session</title>' });
    }
    return route.continue();
  });
  const page = await context.newPage();
  applyDefaultTimeouts(page);
  const errors = [];
  page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
  await page.goto(base + '/');
  await page.locator('#rail .rnew').first().waitFor({ state: 'attached' });

  async function openModal() {
    if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
      await page.locator('#railbtn').click();
      await page.waitForFunction(() => document.documentElement.classList.contains('rail-open'));
    }
    await clickNewSession(page);
    const modal = page.locator('.rpop.ns-modal:not([hidden])');
    await modal.waitFor();
    await expandSections(modal);
    await modal.locator('[data-surface="new"] [data-control="whiteboardOnly"]').waitFor();
    await modal.locator('[data-harness="claude"]:not([disabled])').waitFor();
    await modal.locator('[data-surface="new"] [data-control="convHistory"]:not([disabled])').waitFor();
    return modal;
  }
  async function waitChecked(key, value) {
    await page.waitForFunction(({ key, value }) => {
      const el = document.querySelector('.rpop.ns-modal [data-surface="new"] [data-control="' + key + '"]');
      return !!el && el.getAttribute('aria-checked') === String(value);
    }, { key, value });
  }
  async function selectSlot(modal) {
    assert.equal(await modal.locator('[data-control="curlAccess"]').count(), 0);
    const expand = modal.locator('.d-sc-curl-expand');
    await expand.click();
    const picker = await modal.locator('.d-sc-curl').evaluate(el => ({
      width: el.getBoundingClientRect().width,
      grid: el.closest('.d-sc-column').getBoundingClientRect().width,
      overflow: el.scrollWidth > el.clientWidth + 1,
    }));
    assert(Math.abs(picker.width - picker.grid) <= 0.5 && !picker.overflow,
      `the expanded slot picker fills the permissions grid without overflow: ${JSON.stringify(picker)}`);
    await modal.locator('[data-curl-slot="gh:ci"][aria-checked="false"]:enabled').click();
    await expand.click();
  }
  async function selectGrants(modal) {
    const wb = modal.locator('[data-surface="new"] [data-control="whiteboardOnly"]');
    if ((await wb.getAttribute('aria-checked')) !== 'true') await wb.click();
    // The sidecar is checked by default once capability is known; clicking
    // it here would turn it OFF.
    await modal.locator('[data-surface="new"] [data-control="whiteboardSidecar"]:not([disabled])').waitFor();
    await waitChecked('whiteboardSidecar', true);
    await modal.locator('[data-surface="new"] [data-control="extChat"]').click();
    await modal.locator('[data-surface="new"] [data-plugin-id="mock-chat"]').click();
    await modal.locator('[data-surface="new"] [data-control="dashboardControl"]:not([disabled])').click();
    await modal.locator('[data-surface="new"] [data-control="convHistory"]').click();
    await modal.locator('[data-surface="new"] [data-control="computerUse"]:not([disabled])').click();
    await selectSlot(modal);
  }

  let modal = await openModal();
  assert.equal(await modal.locator('[data-surface="new"]').getAttribute('role'), 'group');
  assert.match(await modal.locator('[data-surface="new"] .d-sc-heading-text').textContent(), /세션 컨트롤 콘솔/);
  const preRow = modal.locator('[data-surface="new"] [data-control="userMessagePreRouter"]');
  await preRow.waitFor({ state: 'visible' });
  const prePlacement = await modal.locator('[data-surface="new"]').evaluate(root => {
    const modes = root.querySelectorAll('.d-sc-column')[0];
    const row = modes && modes.querySelector('[data-control="userMessagePreRouter"]')?.parentElement;
    return {
      last: !!row && modes.lastElementChild === row,
      label: row && row.querySelector('.d-sc-name') ? row.querySelector('.d-sc-name').textContent : '',
      hint: row && row.querySelector('.lmenu-tooltip') ? row.querySelector('.lmenu-tooltip').textContent : ''
    };
  });
  assert.equal(prePlacement.last, true, 'New Session pre-router card sits at the bottom of the left modes column');
  assert.equal(prePlacement.label, '사전 라우터');
  assert.match(prePlacement.hint, /읽기 전용/);
  assert.equal(await preRow.getAttribute('aria-checked'), 'false', 'New Session pre-router defaults OFF');
  assert.equal(await modal.locator('[data-surface="new"] [data-control="userInputRouter"], [data-surface="new"] [data-control="user_input_router"]').count(), 0);
  const wb = modal.locator('[data-surface="new"] [data-control="whiteboardOnly"]');
  assert.equal(await wb.getAttribute('aria-checked'), 'true', 'draft starts with whiteboard-only ON');
  await modal.locator('[data-surface="new"] [data-control="whiteboardSidecar"]:not([disabled])').waitFor();
  await waitChecked('whiteboardSidecar', true);
  await modal.locator(PREFER_SW).waitFor({ state: 'visible' });
  assert.equal(await modal.locator(PREFER_SW).getAttribute('aria-checked'), 'true', 'delegation shows the builtin workspace posture');
  await wb.click();
  assert.equal(await wb.getAttribute('aria-checked'), 'false', 'draft toggle is instant');
  assert.equal(await modal.locator('[data-surface="new"] [data-control="whiteboardSidecar"]').isVisible(), false, 'sidecar hidden when whiteboard-only OFF');
  await preRow.click();
  assert.equal(await preRow.getAttribute('aria-checked'), 'true', 'pre-router toggles while whiteboard-only is OFF');
  assert.equal(await wb.getAttribute('aria-checked'), 'false');
  await wb.click();
  assert.equal(await wb.getAttribute('aria-checked'), 'true');
  assert.equal(await preRow.getAttribute('aria-checked'), 'true', 'whiteboard-only change never clamps pre-router');
  // Whiteboard OFF -> ON re-checks the default sidecar without a click.
  await waitChecked('whiteboardSidecar', true);
  await modal.locator('[data-surface="new"] [data-control="extChat"]').click();
  await modal.locator('[data-surface="new"] [data-plugin-id="mock-chat"]').waitFor({ state: 'visible' });
  await modal.locator('[data-surface="new"] [data-plugin-id="mock-chat"]').click();
  await modal.locator('[data-surface="new"] [data-control="dashboardControl"]:not([disabled])').click();
  await modal.locator('[data-surface="new"] [data-control="convHistory"]').click();
  await modal.locator('[data-surface="new"] [data-control="computerUse"]:not([disabled])').click();
  await selectSlot(modal);
  await page.waitForFunction(() => document.querySelector('.rpop.ns-modal [data-surface="new"] .d-sc-count').textContent === '5 / 6');
  assert.equal(posts.length, 0, 'draft edits never POST');

  // Capability loss during launch reports the change and sends no creation.
  choices.harnesses[0].computer_use_access = false;
  await modal.locator('.ns-cta.go').click();
  const err = modal.locator('.spnote.err:not([hidden])');
  await err.waitFor();
  assert.match(await err.textContent(), /세션 옵션이 변경되었거나 확인할 수 없습니다/);
  assert.equal(posts.length, 0, 'capability loss never posts');
  assert.equal(await modal.isVisible(), true);

  // Restore support, dispose the failed draft, and start from a fresh modal.
  choices.harnesses[0].computer_use_access = true;
  await modal.locator('.ns-x').click();
  await page.waitForFunction(() => !document.querySelector('.rpop.ns-modal:not([hidden])'));
  assert.equal(await page.locator('.ns-controls .d-session-controls, [data-surface="new"]').count(), 0, 'closing disposes draft controls');
  modal = await openModal();
  for (const key of ['dashboardControl', 'convHistory', 'computerUse', 'userMessagePreRouter']) {
    assert.equal(await modal.locator('[data-surface="new"] [data-control="' + key + '"]').getAttribute('aria-checked'), 'false', key + ' resets OFF on fresh draft');
  }
  assert.equal(await modal.locator('[data-surface="new"] [data-control="extChat"] .d-sc-disclosure').textContent(), '끔');
  await page.waitForFunction(() => document.querySelector('.rpop.ns-modal [data-surface="new"] .d-sc-count').textContent === '0 / 6');
  await selectGrants(modal);
  await page.waitForFunction(() => document.querySelector('.rpop.ns-modal [data-surface="new"] .d-sc-count').textContent === '5 / 6');
  // Remote desktop control: a pick only selects, the switch grants the pair,
  // and a profile that vanishes before launch is refused, never swapped.
  const remoteRow = modal.locator('[data-surface="new"] [data-control="computerUseRemote"]');
  // The draft picks the SSH profile with a native select inside the remote cell.
  const remotePicker = modal.locator('[data-surface="new"] select[data-remote-profiles]');
  const remoteOption = name => modal.locator(`[data-surface="new"] [data-remote-profile="${name}"]`);
  const pickerValue = value => page.waitForFunction(value =>
    document.querySelector('.rpop.ns-modal [data-surface="new"] [data-remote-profiles]')?.value === value, value);
  assert.equal(await modal.locator('[data-surface="new"] [data-control="hiring"]').count(), 0, 'the New Session draft never shows Hiring');
  assert.equal(await remoteRow.getAttribute('aria-checked'), 'false', 'remote control resets OFF on a fresh draft');
  assert.equal(await remoteRow.isDisabled(), true, 'two profiles and no pick');
  assert.equal(await modal.locator('[data-surface="new"] [data-remote-profile]').count(), 2);
  assert.match(await remoteOption('wsl-build').textContent(), /wsl-build · pc\.lan · windows/);
  assert.match(await remoteOption('mac-mini').textContent(), /mac-mini · mini\.lan/);
  await pickerValue('');
  assert.equal(await remotePicker.evaluate(n => !n.closest('button') && n.closest('.d-sc-cell') === n.closest('[data-surface="new"]').querySelector('[data-control="computerUseRemote"]').closest('.d-sc-cell')), true,
    'the select shares the remote cell without nesting in the switch');
  await remotePicker.focus();
  assert.equal(await remotePicker.evaluate(n => document.activeElement === n), true, 'the profile select takes keyboard focus');
  await remotePicker.selectOption('mac-mini');
  await pickerValue('mac-mini');
  assert.equal(await remoteRow.getAttribute('aria-checked'), 'false', 'a pick never grants');
  await remoteRow.click();
  await waitChecked('computerUseRemote', true);
  assert.equal(await modal.locator('[data-surface="new"] [data-control="computerUse"]').getAttribute('aria-checked'), 'true', 'local bit is independent');
  await page.waitForFunction(() => document.querySelector('.rpop.ns-modal [data-surface="new"] .d-sc-count').textContent === '6 / 6');
  const offeredRemote = choices.harnesses[0].computer_use_remote_profiles;
  choices.harnesses[0].computer_use_remote_profiles = offeredRemote.filter(p => p.name !== 'mac-mini');
  await modal.locator('.ns-cta.go').click();
  const lostErr = modal.locator('.spnote.err:not([hidden])');
  await lostErr.waitFor();
  assert.match(await lostErr.textContent(), /세션 옵션이 변경되었거나 확인할 수 없습니다/);
  assert.equal(posts.length, 0, 'a vanished profile never posts');
  await waitChecked('computerUseRemote', false);
  assert.equal(await remoteOption('mac-mini').count(), 0, 'the vanished profile leaves the picker');
  await pickerValue('');
  choices.harnesses[0].computer_use_remote_profiles = offeredRemote;
  // The user re-binds explicitly to the remaining profile.
  await remotePicker.selectOption('wsl-build');
  await pickerValue('wsl-build');
  await remoteRow.click();
  await waitChecked('computerUseRemote', true);
  await modal.locator('[data-surface="new"] [data-control="userMessagePreRouter"]').click();
  await waitChecked('userMessagePreRouter', true);
  await modal.locator('.pmseg [data-level="workdir-write"]').click();
  await modal.locator('.ns-label-in').fill('fresh');
  const freshNav = page.waitForResponse(r => new URL(r.url()).pathname === '/s/freshsess');
  await modal.locator('.ns-cta.go').click();
  assert.equal((await freshNav).status(), 200);
  await page.waitForURL('**/s/freshsess');
  assert.equal(posts.length, 1);
  assert.equal(posts[0].path, '/agents/leads/permission');
  const body = posts[0].body;
  assert.equal(body.whiteboard_first, true);
  assert.equal(body.whiteboard_sidecar, true);
  assert.equal(body.dashboard_control_access, true);
  assert.equal(body.conv_history_access, true);
  assert.equal(body.computer_use_access, true);
  assert.equal('curl_access' in body, false);
  assert.deepEqual(body.curl_slot_grants, ['gh:ci']);
  assert.deepEqual(body.ext_chat_access, ['mock-chat']);
  assert.equal(body.permission_level, 'workdir-write');
  assert.equal(body.user_message_pre_router, true, 'pre-router selection sent on permission creation');
  assert.equal('hiring' in body, false, 'hiring is never sent on creation');
  assert.equal(body.computer_use_remote_access, true, 'remote grant sent as a pair');
  assert.equal(body.computer_use_remote_profile, 'wsl-build', 'the explicitly re-picked profile is bound');
  assert.equal('workflow_prefer_subagent' in body, false, 'untouched delegation is omitted on permission creation');
  assert.equal('workflow_mode' in body, false, 'workspace-default workflow mode is omitted');
  const stored = await page.evaluate(() => JSON.parse(localStorage.getItem('ws.dashboard.newSession') || '{}'));
  assert.equal(stored.whiteboardOnly, true);
  assert.equal(stored.whiteboardSidecar, true);
  assert.equal('whiteboardSidecarExplicit' in stored, false, 'a default-derived sidecar writes no explicit marker');
  assert.equal(/prefer/i.test(JSON.stringify(stored)), false, 'delegation posture never persists');
  assert.equal(stored.userMessagePreRouter, true, 'pre-router remembered after successful 201');
  assert.equal(JSON.stringify(stored).includes('dashboard'), false, 'high-impact grants never persist');
  assert.equal(JSON.stringify(stored).includes('curl'), false, 'slot grants never persist');
  assert.equal(/remote/i.test(JSON.stringify(stored)), false, 'remote grant and profile never persist');

  // Modes persist across reopen; high-impact permissions always reset OFF.
  await page.goto(base + '/');
  await page.locator('#rail .rnew').first().waitFor({ state: 'attached' });
  modal = await openModal();
  await waitChecked('whiteboardOnly', true);
  await waitChecked('userMessagePreRouter', true);
  await modal.locator('[data-surface="new"] [data-control="whiteboardSidecar"]:not([disabled])').waitFor();
  await waitChecked('whiteboardSidecar', true);
  for (const key of ['dashboardControl', 'convHistory', 'computerUse', 'computerUseRemote']) {
    assert.equal(await modal.locator('[data-surface="new"] [data-control="' + key + '"]').getAttribute('aria-checked'), 'false', key + ' resets after creation');
  }
  assert.equal(await modal.locator('[data-surface="new"] [data-control="extChat"] .d-sc-disclosure').textContent(), '끔');
  await page.waitForFunction(() => document.querySelector('.rpop.ns-modal [data-surface="new"] .d-sc-count').textContent === '0 / 6');
  await modal.locator('[data-surface="new"] [data-control="whiteboardOnly"]').click();
  assert.equal(await modal.locator('[data-surface="new"] [data-control="whiteboardSidecar"]').isVisible(), false);
  assert.equal(await modal.locator('[data-surface="new"] [data-control="userMessagePreRouter"]').getAttribute('aria-checked'), 'true', 'restored pre-router stays ON with whiteboard-only OFF');
  await modal.locator('.ns-x').click();
  await page.waitForFunction(() => !document.querySelector('.rpop.ns-modal:not([hidden])'));
  assert.equal(await page.locator('.ns-controls .d-session-controls, [data-surface="new"]').count(), 0);
  assert.deepEqual(errors, [], 'unified controls page errors');
  await context.close();

  // Unsupported create-time flags are disabled and omitted from the wire body.
  const context2 = await browser.newContext({
    viewport: { width: 1280, height: 900 }, colorScheme: 'dark', locale: 'ko-KR', serviceWorkers: 'block'
  });
  await context2.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
  const choices2 = JSON.parse(JSON.stringify(CHOICES));
  for (const h of choices2.harnesses) {
    h.whiteboard_sidecar = false;
    h.dashboard_control = false;
    h.computer_use_access = false;
    delete h.curl_slots;
    h.user_message_pre_router = false;
    h.workflow_mode = false;
    h.workflow_prefer_subagent = false;
    // An old daemon never advertises the remote grant at all.
    delete h.computer_use_remote_access;
    delete h.computer_use_remote_profiles;
  }
  const posts2 = [];
  await context2.route('**/*', async route => {
    const req = route.request(), url = new URL(req.url());
    if (url.origin !== base) return route.abort();
    if (url.pathname === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
    if (url.pathname === '/support/choices') return route.fulfill({ json: choices2, headers: { 'Cache-Control': 'no-store' } });
    if (url.pathname === '/api/ext/chat/plugins') return route.fulfill({ json: { plugins: [] } });
    if (url.pathname.startsWith('/agents/leads')) {
      posts2.push({ path: url.pathname, body: req.postDataJSON() });
      return route.fulfill({ status: 201, json: { id: 'plainsess' } });
    }
    if (url.pathname === '/s/plainsess/label') return route.fulfill({ json: { label: req.postDataJSON().label } });
    if (url.pathname === '/s/plainsess') return route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>plain session</title>' });
    return route.continue();
  });
  const page2 = await context2.newPage();
  applyDefaultTimeouts(page2);
  const errors2 = [];
  page2.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors2.push(e.stack || e.message); });
  await page2.goto(base + '/');
  await page2.locator('#rail .rnew').first().waitFor({ state: 'attached' });
  if (await page2.locator('#railbtn').isVisible() && !await page2.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
    await page2.locator('#railbtn').click();
    await page2.waitForFunction(() => document.documentElement.classList.contains('rail-open'));
  }
  await clickNewSession(page2);
  const modal2 = page2.locator('.rpop.ns-modal:not([hidden])');
  await modal2.waitFor();
  await modal2.locator('[data-harness="claude"]:not([disabled])').waitFor();
  assert.equal(await modal2.locator('.d-sc-curl').isVisible(), false);
  for (const key of ['dashboardControl', 'computerUse']) {
    await modal2.locator('[data-surface="new"] [data-control="' + key + '"]').waitFor({ state: 'visible' });
    await page2.waitForFunction(key => document.querySelector('.rpop.ns-modal [data-surface="new"] [data-control="' + key + '"]')?.disabled === true, key);
  }
  await page2.waitForFunction(() => document.querySelector('.rpop.ns-modal [data-surface="new"] [data-control="whiteboardSidecar"]')?.disabled === true);
  await page2.waitForFunction(() => document.querySelector('.rpop.ns-modal [data-surface="new"] [data-control="userMessagePreRouter"]')?.parentElement.hidden === true);
  assert.equal(await modal2.locator('[data-surface="new"] [data-control="userMessagePreRouter"]').isVisible(), false, 'unsupported daemon hides the New Session pre-router card');
  assert.equal(await modal2.locator(PREFER_SW).isVisible(), false, 'unsupported daemon hides the delegation switch');
  assert.equal(await modal2.locator('.ns-wf').isVisible(), false, 'workflow row is hidden without either capability');
  assert.equal(await modal2.locator('[data-surface="new"] [data-control="computerUseRemote"]').isVisible(), false, 'old daemon hides remote control');
  assert.equal(await modal2.locator('[data-surface="new"] [data-remote-profile]').count(), 0);
  assert.equal(await modal2.locator('[data-iso-switch]').isVisible(), true, 'isolation switch stays independent of the workflow row');
  await modal2.locator('[data-surface="new"] [data-control="convHistory"]').click();
  const plainNav = page2.waitForResponse(r => new URL(r.url()).pathname === '/s/plainsess');
  await modal2.locator('.ns-cta.go').click();
  assert.equal((await plainNav).status(), 200);
  await page2.waitForURL('**/s/plainsess');
  assert.equal(posts2.length, 1);
  const plain = posts2[0].body;
  assert.equal(plain.whiteboard_first, true);
  assert.equal(plain.conv_history_access, true);
  for (const omitted of ['whiteboard_sidecar', 'computer_use_access', 'computer_use_remote_access', 'computer_use_remote_profile', 'curl_access', 'curl_slot_grants', 'dashboard_control_access', 'ext_chat_access', 'user_message_pre_router', 'hiring', 'workflow_prefer_subagent', 'workflow_mode']) {
    assert.equal(omitted in plain, false, omitted + ' must be omitted when unsupported or false');
  }
  assert.deepEqual(errors2, [], 'unsupported flags page errors');
  await context2.close();
}

// Delegation switch and default-ON whiteboard sidecar against the generated
// draft module. The workspace-effective posture is scripted per step.
async function runDelegationSidecarFlow(browser, base, width) {
  const tag = `delegation/${width}`;
  const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: 'dark', locale: 'ko-KR', serviceWorkers: 'block' });
  await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
  const choices = JSON.parse(JSON.stringify(CHOICES));
  const byName = name => choices.harnesses.find(h => h.harness === name);
  byName('agy').workflow_prefer_subagent = false;
  let posture = 'off';
  const posts = [], snapshots = [], snapWaiters = [];
  const nextSnapshot = () => new Promise(resolve => snapWaiters.push(resolve));
  let created = 0;
  await context.route('**/*', async route => {
    const req = route.request(), url = new URL(req.url());
    if (url.origin !== base) return route.abort();
    if (url.pathname === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
    if (url.pathname === '/support/choices') return route.fulfill({ json: choices, headers: { 'Cache-Control': 'no-store' } });
    if (url.pathname === '/api/ext/chat/plugins') return route.fulfill({ json: { plugins: [] } });
    if (isProjectSnapshot(url)) {
      snapshots.push(posture);
      await route.fulfill({ json: snapshotBody(posture), headers: { 'Cache-Control': 'no-store' } });
      for (const resolve of snapWaiters.splice(0)) resolve();
      return;
    }
    if (url.pathname.startsWith('/agents/leads')) {
      posts.push({ path: url.pathname, body: req.postDataJSON() });
      created += 1;
      return route.fulfill({ status: 201, json: { id: 'dg' + created } });
    }
    if (/^\/s\/dg\d+$/.test(url.pathname)) return route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>dg</title>' });
    return route.continue();
  });
  const page = await context.newPage();
  applyDefaultTimeouts(page);
  const errors = [];
  page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
  const ctl = key => '[data-surface="new"] [data-control="' + key + '"]';

  async function load() {
    await page.goto(base + '/');
    await page.locator('#rail .rnew').first().waitFor({ state: 'attached' });
    // Record Claude Import launches and keep the picker itself closed.
    await page.evaluate(() => {
      window.__imports = [];
      document.addEventListener('ws:claude-import-open', e => {
        window.__imports.push(JSON.parse(JSON.stringify((e.detail && e.detail.launch) || null)));
        e.stopImmediatePropagation();
      }, true);
    });
  }
  async function openModal() {
    if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
      await page.locator('#railbtn').click();
      await page.waitForFunction(() => document.documentElement.classList.contains('rail-open'));
    }
    await clickNewSession(page);
    const modal = page.locator('.rpop.ns-modal:not([hidden])');
    await modal.waitFor();
    await expandSections(modal);
    await modal.locator(ctl('whiteboardOnly')).waitFor();
    await modal.locator('[data-harness="claude"]:not([disabled])').waitFor();
    return modal;
  }
  async function waitAria(sel, value) {
    await page.waitForFunction(({ sel, value }) => {
      const el = document.querySelector('.rpop.ns-modal:not([hidden]) ' + sel);
      return !!el && el.getAttribute('aria-checked') === value;
    }, { sel, value });
  }
  async function sidecarReady(modal) {
    await modal.locator(ctl('whiteboardSidecar') + ':not([disabled])').waitFor();
  }
  async function stored() {
    return page.evaluate(() => JSON.parse(localStorage.getItem('ws.dashboard.newSession') || '{}'));
  }
  async function importAllowed(modal, why) {
    const n = await page.evaluate(() => window.__imports.length);
    await modal.locator('[data-claude-import-trigger]').click();
    await page.waitForFunction(n => window.__imports.length === n + 1, n);
    const launch = await page.evaluate(() => window.__imports.at(-1));
    assert.equal(/sidecar|prefer/i.test(JSON.stringify(launch)), false, `${tag}: ${why}: Import launch carries no sidecar or delegation: ${JSON.stringify(launch)}`);
    return launch;
  }
  async function importRefused(modal, why, expected = /Claude 세션을 가져오기 전에/) {
    const n = await page.evaluate(() => window.__imports.length);
    await modal.locator('[data-claude-import-trigger]').click();
    await page.waitForFunction(src => new RegExp(src).test(document.querySelector('.rpop.ns-modal:not([hidden]) [data-surface="new"] .d-sc-notice')?.textContent || ''), expected.source);
    assert.equal(await page.evaluate(() => window.__imports.length), n, `${tag}: ${why}`);
  }
  async function launch(modal) {
    const id = 'dg' + (created + 1);
    const nav = page.waitForURL('**/s/' + id);
    await modal.locator('.ns-cta.go').click();
    await nav;
    return posts.at(-1).body;
  }

  // A. Fresh storage: the sidecar is checked by default and the delegation
  // switch starts from the workspace snapshot (off).
  await load();
  let modal = await openModal();
  await sidecarReady(modal);
  await waitAria(ctl('whiteboardSidecar'), 'true');
  await modal.locator(PREFER_SW).waitFor({ state: 'visible' });
  await waitAria(PREFER_SW, 'false');
  assert(snapshots.includes('off'), `${tag}: the modal read the workspace snapshot`);
  await assertWorkflowRow(modal, `${tag} seeded-off`);
  await page.screenshot({ path: out(`ns-delegation-seeded-off-${width}.png`) });
  const imported = await importAllowed(modal, 'a default sidecar check never blocks Import');
  assert.equal(imported.whiteboard_first, true);
  assert.equal('whiteboardSidecarExplicit' in await stored(), false, `${tag}: Import with a default sidecar sets no marker`);
  await modal.locator(PREFER_SW).click();
  await waitAria(PREFER_SW, 'true');
  const DELEGATION_GUIDE = /세션 위임 재정의를 쓸 수 없습니다.*서브에이전트 우선 위임을 건드리지 마세요/;
  await importRefused(modal, 'a touched delegation refuses Import', DELEGATION_GUIDE);
  await modal.locator(PREFER_SW).click();
  await waitAria(PREFER_SW, 'false');
  await importRefused(modal, 'a delegation toggled back is still an explicit pin', DELEGATION_GUIDE);
  assert.equal(/사이드카|끄세요/.test(await modal.locator('[data-surface="new"] .d-sc-notice').textContent()), false, `${tag}: delegation guidance names no unrelated switches`);
  await assertWorkflowRow(modal, `${tag} touched`);
  await page.screenshot({ path: out(`ns-delegation-touched-${width}.png`) });
  let body = await launch(modal);
  assert.equal(posts.at(-1).path, '/agents/leads');
  assert.equal(body.workflow_prefer_subagent, 'off', `${tag}: a pin equal to the workspace value is still sent`);
  assert.equal(body.whiteboard_sidecar, true, `${tag}: default sidecar is sent`);
  assert.equal('workflow_mode' in body, false);
  let saved = await stored();
  assert.equal(saved.whiteboardSidecar, true);
  assert.equal('whiteboardSidecarExplicit' in saved, false, `${tag}: default sidecar writes no marker`);
  assert.equal(/prefer/i.test(JSON.stringify(saved)), false, `${tag}: delegation never persists`);

  // B. A new draft starts untouched; an untouched launch omits the field. A
  // snapshot without the field means the builtin posture (on).
  posture = undefined;
  await load();
  modal = await openModal();
  await modal.locator(PREFER_SW).waitFor({ state: 'visible' });
  assert.equal(await modal.locator(PREFER_SW).getAttribute('aria-checked'), 'true', `${tag}: the last pin is not carried into a new draft`);
  await sidecarReady(modal);
  await waitAria(ctl('whiteboardSidecar'), 'true');
  body = await launch(modal);
  assert.equal('workflow_prefer_subagent' in body, false, `${tag}: untouched delegation is omitted`);
  assert.equal(body.whiteboard_sidecar, true);

  // C. A single toggle away from the workspace value sends the new value.
  posture = 'off';
  await load();
  modal = await openModal();
  await modal.locator(PREFER_SW).waitFor({ state: 'visible' });
  await waitAria(PREFER_SW, 'false');
  await modal.locator(PREFER_SW).click();
  await waitAria(PREFER_SW, 'true');
  body = await launch(modal);
  assert.equal(body.workflow_prefer_subagent, 'on', `${tag}: a touched delegation sends its value`);

  // D. Capability gating: hidden for a harness without the bit, and a touched
  // posture whose support is lost refuses the launch without a POST.
  posture = 'on';
  await load();
  modal = await openModal();
  await modal.locator(PREFER_SW).waitFor({ state: 'visible' });
  await modal.locator('[data-harness="agy"]').click();
  await modal.locator(PREFER_SW).waitFor({ state: 'hidden' });
  assert.equal(await modal.locator('.ns-wm').isVisible(), true, `${tag}: mode selector stays for a harness with workflow_mode only`);
  assert.equal(await modal.locator('.ns-wf').isVisible(), true);
  await modal.locator('[data-harness="claude"]').click();
  await modal.locator(PREFER_SW).waitFor({ state: 'visible' });
  assert.equal(await modal.locator(PREFER_SW).getAttribute('aria-checked'), 'true', `${tag}: harness switch keeps the switch untouched`);
  await modal.locator(PREFER_SW).click();
  await waitAria(PREFER_SW, 'false');
  byName('claude').workflow_prefer_subagent = false;
  const before = posts.length;
  await modal.locator('.ns-cta.go').click();
  const err = modal.locator('.spnote.err:not([hidden])');
  await err.waitFor();
  assert.match(await err.textContent(), /세션 옵션이 변경되었거나 확인할 수 없습니다/);
  assert.equal(posts.length, before, `${tag}: lost delegation support never posts`);
  await modal.locator(PREFER_SW).waitFor({ state: 'hidden' });
  byName('claude').workflow_prefer_subagent = true;
  await modal.locator('.ns-x').click();
  await page.waitForFunction(() => !document.querySelector('.rpop.ns-modal:not([hidden])'));

  // E. An explicit uncheck persists, survives Whiteboard OFF -> ON, and is
  // carried unchanged by a Whiteboard-OFF launch.
  await load();
  modal = await openModal();
  await sidecarReady(modal);
  await waitAria(ctl('whiteboardSidecar'), 'true');
  await modal.locator(ctl('whiteboardSidecar')).click();
  await waitAria(ctl('whiteboardSidecar'), 'false');
  await importAllowed(modal, 'an explicit uncheck never blocks Import');
  body = await launch(modal);
  assert.equal('whiteboard_sidecar' in body, false, `${tag}: unchecked sidecar is omitted`);
  assert.equal(body.whiteboard_first, true);
  saved = await stored();
  assert.equal(saved.whiteboardSidecar, false);
  assert.equal(saved.whiteboardSidecarExplicit, true, `${tag}: a user toggle writes the explicit marker`);
  await load();
  modal = await openModal();
  await sidecarReady(modal);
  assert.equal(await modal.locator(ctl('whiteboardSidecar')).getAttribute('aria-checked'), 'false', `${tag}: explicit uncheck persists across launches`);
  await modal.locator(ctl('whiteboardOnly')).click();
  await waitAria(ctl('whiteboardOnly'), 'false');
  assert.equal(await modal.locator(ctl('whiteboardSidecar')).isVisible(), false);
  await modal.locator(ctl('whiteboardOnly')).click();
  await waitAria(ctl('whiteboardOnly'), 'true');
  await sidecarReady(modal);
  assert.equal(await modal.locator(ctl('whiteboardSidecar')).getAttribute('aria-checked'), 'false', `${tag}: Whiteboard ON respects the explicit uncheck`);
  await modal.locator(ctl('whiteboardOnly')).click();
  await waitAria(ctl('whiteboardOnly'), 'false');
  body = await launch(modal);
  assert.equal(body.whiteboard_first, false);
  assert.equal('whiteboard_sidecar' in body, false);
  saved = await stored();
  assert.equal(saved.whiteboardOnly, false);
  assert.equal(saved.whiteboardSidecar, false, `${tag}: a Whiteboard-OFF launch carries the saved choice`);
  assert.equal(saved.whiteboardSidecarExplicit, true, `${tag}: a Whiteboard-OFF launch carries the marker`);
  await load();
  modal = await openModal();
  assert.equal(await modal.locator(ctl('whiteboardOnly')).getAttribute('aria-checked'), 'false');
  await modal.locator(ctl('whiteboardOnly')).click();
  await waitAria(ctl('whiteboardOnly'), 'true');
  await sidecarReady(modal);
  assert.equal(await modal.locator(ctl('whiteboardSidecar')).getAttribute('aria-checked'), 'false', `${tag}: the carried uncheck still applies`);
  await modal.locator(ctl('whiteboardSidecar')).click();
  await waitAria(ctl('whiteboardSidecar'), 'true');
  await importRefused(modal, 'an explicit sidecar check refuses Import');
  body = await launch(modal);
  assert.equal(body.whiteboard_sidecar, true);
  saved = await stored();
  assert.equal(saved.whiteboardSidecar, true);
  assert.equal(saved.whiteboardSidecarExplicit, true);

  // F. A legacy saved false without the marker gets the default-ON sidecar.
  await page.evaluate(() => localStorage.setItem('ws.dashboard.newSession', JSON.stringify({ harness: 'claude', whiteboardOnly: true, whiteboardSidecar: false })));
  await load();
  modal = await openModal();
  await sidecarReady(modal);
  await waitAria(ctl('whiteboardSidecar'), 'true');
  await modal.locator('.ns-x').click();
  await page.waitForFunction(() => !document.querySelector('.rpop.ns-modal:not([hidden])'));

  // G. No harness advertises the bit: the switch stays hidden even with an
  // off workspace posture, the mode selector remains, and nothing is sent.
  for (const h of choices.harnesses) h.workflow_prefer_subagent = false;
  posture = 'off';
  await load();
  const snapAnswered = nextSnapshot();
  modal = await openModal();
  await snapAnswered;
  await modal.locator('.ns-wm').waitFor({ state: 'visible' });
  assert.equal(await modal.locator(PREFER_SW).isVisible(), false, `${tag}: capability absent hides the switch`);
  assert.equal(await modal.locator('[data-iso-switch]').isVisible(), true);
  await sidecarReady(modal);
  await waitAria(ctl('whiteboardSidecar'), 'true');
  body = await launch(modal);
  assert.equal('workflow_prefer_subagent' in body, false, `${tag}: capability absent omits the field`);
  assert.equal(body.whiteboard_sidecar, true);

  assert.deepEqual(errors, [], `${tag}: page errors`);
  await context.close();
}

// Responsive layout pass at the three reference viewports: the wide modal is
// a balanced two-well grid (~928px) that never scrolls the page; at <= 820px
// it collapses to one ~600px column whose workflow and Session Controls
// cards become accessible accordion sections. Also covers the AgY-only
// caption, the footer name field (counter, quote refusal, payload), and the
// footer wrapping to two rows when narrow.
async function runResponsiveFlow(browser, base) {
  for (const vp of [{ width: 1280, height: 800 }, { width: 1920, height: 1080 }, { width: 760, height: 800 }]) {
    const tag = `responsive ${vp.width}x${vp.height}`, narrow = vp.width <= 820;
    const context = await browser.newContext({ viewport: vp, colorScheme: 'dark', locale: 'ko-KR', serviceWorkers: 'block' });
    await context.addCookies([
      { name: 'ws_dashboard_lang', value: 'ko', url: base },
      { name: 'ws_dashboard_theme', value: 'dark', url: base }
    ]);
    const posts = [];
    await context.route('**/*', async route => {
      const req = route.request(), url = new URL(req.url());
      if (url.origin !== base) return route.abort();
      if (url.pathname === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
      if (url.pathname === '/support/choices') return route.fulfill({ json: CHOICES, headers: { 'Cache-Control': 'no-store' } });
      if (url.pathname === '/api/ext/chat/plugins') return route.fulfill({ json: { plugins: [{ plugin_id: 'mock-chat', display_name: 'Mock Chat', status: 'ready' }] } });
      if (isProjectSnapshot(url)) return route.fulfill({ json: snapshotBody('on'), headers: { 'Cache-Control': 'no-store' } });
      if (url.pathname.startsWith('/agents/leads')) {
        posts.push({ path: url.pathname, body: req.postDataJSON() });
        return route.fulfill({ status: 201, json: { id: 'respsess' } });
      }
      if (url.pathname === '/s/respsess/label') return route.fulfill({ json: { label: req.postDataJSON().label } });
      if (url.pathname === '/s/respsess') return route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>resp session</title>' });
      return route.continue();
    });
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    const errors = [];
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
    await page.goto(base + '/');
    await page.locator('#rail .rnew').first().waitFor({ state: 'attached' });
    if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
      await page.locator('#railbtn').click();
      await page.waitForFunction(() => document.documentElement.classList.contains('rail-open'));
    }
    const snapReq = page.waitForRequest(r => isProjectSnapshot(new URL(r.url())));
    await clickNewSession(page);
    const modal = page.locator('.rpop.ns-modal:not([hidden])');
    await modal.waitFor();
    await snapReq;
    await modal.locator('[data-harness="claude"]:not([disabled])').waitFor();
    await modal.locator('[data-surface="new"] [data-control="whiteboardOnly"]').waitFor({ state: 'attached' });
    await modal.locator('.ns-acc-wf:not([hidden]) .ns-wf').waitFor({ state: 'attached' });

    const geo = await page.evaluate(() => {
      const el = document.querySelector('.rpop.ns-modal:not([hidden])');
      const R = n => { const r = n.getBoundingClientRect(); return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height }; };
      const de = document.documentElement, mr = el.getBoundingClientRect();
      const overX = n => n.scrollWidth > n.clientWidth + 1;
      // Every rendered in-flow descendant stays inside the modal horizontally.
      const spill = [];
      for (const n of el.querySelectorAll('.ns-body *, .ns-ft *')) {
        if (!n.getClientRects().length) continue;
        const cs = getComputedStyle(n);
        if (cs.position === 'absolute' || cs.position === 'fixed') continue;
        const r = n.getBoundingClientRect();
        if (r.width > 0 && (r.left < mr.left - 0.5 || r.right > mr.right + 0.5)) spill.push(`${n.tagName}.${n.className}`);
      }
      return {
        vw: innerWidth, vh: innerHeight, docW: de.scrollWidth, docH: de.scrollHeight, bodyW: document.body.scrollWidth, bodyH: document.body.scrollHeight,
        modal: R(el), colL: R(el.querySelector('.ns-col-l')), colR: R(el.querySelector('.ns-col-r')),
        over: { modal: overX(el), body: overX(el.querySelector('.ns-body')), ft: overX(el.querySelector('.ns-ft')), colL: overX(el.querySelector('.ns-col-l')), colR: overX(el.querySelector('.ns-col-r')) },
        spill: spill.slice(0, 8),
        inner: { scroll: el.querySelector('.ns-body').scrollHeight, client: el.querySelector('.ns-body').clientHeight },
        aux: R(el.querySelector('.ns-ft-aux')), launch: R(el.querySelector('.ns-launch')),
        remote: (() => {
          const cell = el.querySelector('[data-surface="new"] .d-sc-cell'), curl = el.querySelector('[data-surface="new"] .d-sc-curl');
          const select = cell && cell.querySelector('select'), sw = cell && cell.querySelector('.d-sc-switch');
          return cell && cell.getClientRects().length && select && select.getClientRects().length
            ? { cell: R(cell), curl: R(curl), select: R(select), sw: R(sw) } : null;
        })(),
        tgs: [...el.querySelectorAll('.ns-acc-tg')].map(t => ({ shown: !!t.getClientRects().length, expanded: t.getAttribute('aria-expanded'), controls: t.getAttribute('aria-controls'), bodyId: t.parentElement.querySelector('.ns-acc-body').id, bodyShown: !!t.parentElement.querySelector('.ns-acc-body').getClientRects().length, text: t.textContent }))
      };
    });
    const GJ = JSON.stringify(geo);
    console.log(`RESPONSIVE ${tag}: modal=${geo.modal.width.toFixed(1)}x${geo.modal.height.toFixed(1)} colL=${geo.colL.width.toFixed(1)}x${geo.colL.height.toFixed(1)} colR=${geo.colR.width.toFixed(1)}x${geo.colR.height.toFixed(1)} doc=${geo.docW}x${geo.docH} bodyScroll=${geo.inner.scroll - geo.inner.client}px`);
    await page.screenshot({ path: out(`ns-responsive-${vp.width}x${vp.height}.png`) });
    assert(geo.docW <= geo.vw && geo.docH <= geo.vh && geo.bodyW <= geo.vw && geo.bodyH <= geo.vh, `${tag}: no page scroll: ${GJ}`);
    assert(geo.modal.left >= 0 && geo.modal.right <= geo.vw && geo.modal.top >= 0 && geo.modal.bottom <= geo.vh, `${tag}: modal inside the viewport: ${GJ}`);
    for (const [k, v] of Object.entries(geo.over)) assert.equal(v, false, `${tag}: no horizontal overflow in ${k}: ${GJ}`);
    assert.deepEqual(geo.spill, [], `${tag}: nothing spills past the modal edges`);
    assert.equal(geo.tgs.length, 2, `${tag}: workflow and Session Controls sections`);
    for (const t of geo.tgs) assert.equal(t.controls, t.bodyId, `${tag}: accordion trigger controls its body: ${GJ}`);
    if (narrow) {
      assert(Math.abs(geo.modal.width - 600) <= 1, `${tag}: narrow modal is ~600px: ${GJ}`);
      assert(geo.colR.top >= geo.colL.bottom - 0.5, `${tag}: wells stack into one column: ${GJ}`);
      for (const t of geo.tgs) assert.equal(t.shown && t.expanded === 'false' && !t.bodyShown, true, `${tag}: sections start collapsed: ${GJ}`);
      assert.deepEqual(geo.tgs.map(t => t.text.trim()), ['▸워크플로', '▸세션 컨트롤 콘솔'], `${tag}: localized section titles`);
      assert(geo.launch.top >= geo.aux.bottom - 0.5, `${tag}: footer wraps the launch row below Import: ${GJ}`);
      const wfTg = modal.locator('.ns-acc-wf .ns-acc-tg'), wfBody = modal.locator('.ns-acc-wf .ns-acc-body');
      await wfTg.click();
      assert.equal(await wfTg.getAttribute('aria-expanded'), 'true', `${tag}: trigger expands`);
      await modal.locator(PREFER_SW).waitFor({ state: 'visible' });
      assert.equal(await wfBody.isVisible(), true, `${tag}: expanded body shows`);
      await page.screenshot({ path: out(`ns-responsive-${vp.width}x${vp.height}-expanded.png`) });
      await wfTg.press('Enter');
      assert.equal(await wfTg.getAttribute('aria-expanded'), 'false', `${tag}: keyboard collapses`);
      await wfBody.waitFor({ state: 'hidden' });
    } else {
      assert(Math.abs(geo.modal.width - 928) <= 1, `${tag}: wide modal is ~928px: ${GJ}`);
      assert(geo.inner.scroll <= geo.inner.client + 1, `${tag}: the modal body fits without scrolling: ${GJ}`);
      assert(geo.colR.left >= geo.colL.right && Math.abs(geo.colL.top - geo.colR.top) <= 0.5, `${tag}: wells sit side by side: ${GJ}`);
      assert(Math.abs(geo.colL.height - geo.colR.height) <= 1, `${tag}: wells are balanced: ${GJ}`);
      for (const t of geo.tgs) assert.equal(!t.shown && t.bodyShown, true, `${tag}: wide sections always show without triggers: ${GJ}`);
      const mid = r => (r.top + r.bottom) / 2;
      assert(Math.abs(mid(geo.aux) - mid(geo.launch)) <= 1, `${tag}: footer is a single row: ${GJ}`);
      // The collapsed slot picker shares a row with the remote profile.
      const rm = geo.remote;
      assert(rm, `${tag}: the remote cell and its profile select show: ${GJ}`);
      assert(Math.abs(rm.cell.top - rm.curl.top) <= 0.5 && rm.cell.right <= rm.curl.left && Math.abs(rm.curl.width - rm.cell.width) <= 0.5,
        `${tag}: the slot picker sits beside the remote cell in an equal-width tile: ${GJ}`);
      assert(rm.select.top >= rm.cell.top - 0.5 && rm.select.bottom <= rm.cell.bottom + 0.5 && rm.select.left >= rm.cell.left - 0.5 && rm.select.right <= rm.sw.left,
        `${tag}: the select stays inside the cell, left of the switch: ${GJ}`);
    }

    // AgY caption: only while AgY is selected, one ellipsized line.
    const cap = modal.locator('.ns-har .spterms');
    assert.equal(await cap.isVisible(), false, `${tag}: no AgY caption for Claude`);
    await modal.locator('[data-harness="agy"]').click();
    await cap.waitFor({ state: 'visible' });
    const capM = await cap.evaluate(n => { const cs = getComputedStyle(n); return { h: n.getBoundingClientRect().height, lh: parseFloat(cs.lineHeight) || parseFloat(cs.fontSize) * 1.4, ws: cs.whiteSpace, to: cs.textOverflow, title: n.title, text: n.textContent }; });
    assert(capM.h <= capM.lh + 4 && capM.ws === 'nowrap' && capM.to === 'ellipsis', `${tag}: AgY caption is one ellipsized line: ${JSON.stringify(capM)}`);
    assert.equal(capM.title, capM.text, `${tag}: full AgY text stays reachable as a tooltip`);
    await modal.locator('[data-harness="codex"]').click();
    await cap.waitFor({ state: 'hidden' });
    await modal.locator('[data-harness="claude"]').click();
    assert.equal(await cap.isVisible(), false, `${tag}: caption stays hidden after leaving AgY`);

    // Footer name: live counter, inline quote refusal, then the label posts.
    const lin = modal.locator('.ns-label-in'), cnt = modal.locator('.ns-name-cnt'), err = modal.locator('.ns-ft .spnote.err');
    assert.equal(await cnt.textContent(), '0/64');
    await lin.fill('ab"c');
    assert.equal(await cnt.textContent(), '4/64', `${tag}: counter follows the field`);
    assert.equal(await lin.getAttribute('aria-invalid'), 'true', `${tag}: quote marks the field invalid`);
    await err.waitFor({ state: 'visible' });
    assert.match(await err.textContent(), /큰따옴표/, `${tag}: quote error is shown`);
    await modal.locator('.ns-cta').click();
    assert.equal(await modal.isVisible(), true, `${tag}: Start refuses a quoted name`);
    await lin.fill('반응형 세션');
    assert.equal(await cnt.textContent(), '6/64');
    assert.equal(await lin.getAttribute('aria-invalid'), null, `${tag}: valid name clears the invalid state`);
    await Promise.all([page.waitForURL('**/s/respsess'), modal.locator('.ns-cta').click()]);
    assert.equal(posts.length, 1, `${tag}: only the valid Start reached the daemon`);
    assert.equal(posts[0].body.label, '반응형 세션', `${tag}: Start sends the footer name`);
    assert.deepEqual(errors, [], `${tag}: page errors`);
    await context.close();
  }
}

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['dark', 'light']) {
      for (const width of [1280, 480]) {
        const posts = [], seq = [], labels = [];
        let leadCreated = false;
        // The scripted /support/choices answer; the tier picker cases swap it.
        let choicesBody = CHOICES;
        const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: theme, locale: 'ko-KR', serviceWorkers: 'block' });
        // The dashboard theme comes from its cookie (the server stamps the
        // root's data-theme); colorScheme alone leaves every pass dark.
        await context.addCookies([
          { name: 'ws_dashboard_lang', value: 'ko', url: base },
          { name: 'ws_dashboard_theme', value: theme, url: base }
        ]);
        await context.route('**/*', async route => {
          const req = route.request(), url = new URL(req.url());
          if (url.origin !== base) return route.abort();
          if (url.pathname === '/rail/usage') return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
          if (url.pathname === '/api/ext/chat/plugins') return route.fulfill({ json: { plugins: [{ plugin_id: 'mock-chat', display_name: 'Mock Chat', status: 'ready' }, { plugin_id: 'slack', display_name: 'Slack', status: 'stopped' }] } });
          if (url.pathname === '/support/choices') return route.fulfill({ json: choicesBody, headers: { 'Cache-Control': 'no-store' } });
          if (isProjectSnapshot(url)) return route.fulfill({ json: snapshotBody('on'), headers: { 'Cache-Control': 'no-store' } });
          if (url.pathname.startsWith('/agents/leads')) {
            posts.push({ path: url.pathname, body: req.postDataJSON() });
            seq.push('lead');
            if (leadCreated) return route.fulfill({ status: 201, json: { id: 'newsess' } });
            return route.fulfill({ status: 500, body: 'fixture: no runner' });
          }
          if (url.pathname === '/s/newsess/label') {
            seq.push('label');
            labels.push(req.postDataJSON());
            return route.fulfill({ json: { label: req.postDataJSON().label } });
          }
          if (url.pathname === '/s/newsess') {
            seq.push('nav');
            return route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>new session</title>' });
          }
          return route.continue();
        });
        const page = await context.newPage();
        applyDefaultTimeouts(page);
        const errors = [];
        page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
        await page.goto(base + '/');
        await page.locator('#rail .rnew').first().waitFor({ state: 'attached' });

        async function openModal() {
          if (await page.locator('#railbtn').isVisible() && !await page.locator('html').evaluate(el => el.classList.contains('rail-open'))) {
            await page.locator('#railbtn').click();
            await page.waitForFunction(() => document.documentElement.classList.contains('rail-open'));
          }
          await clickNewSession(page);
          const modal = page.locator('.rpop.ns-modal:not([hidden])');
          await modal.waitFor();
          await expandSections(modal);
          await modal.locator('[data-surface="new"] [data-control="whiteboardOnly"]').waitFor();
          await modal.locator('[data-surface="new"] [data-control="userMessagePreRouter"]').waitFor({ state: 'visible' });
          await modal.locator('[data-harness="claude"]:not([disabled])').waitFor();
          await modal.locator(PREFER_SW).waitFor({ state: 'visible' });
          return modal;
        }

        const snapReq = page.waitForRequest(r => isProjectSnapshot(new URL(r.url())));
        const modal = await openModal();
        await snapReq;
        await assertThemeActive(modal, theme, `${theme}/${width}`);
        assert.equal(await modal.locator(PREFER_SW).getAttribute('aria-checked'), 'true', `${theme}/${width}: delegation switch shows the workspace posture`);
        await modal.locator('[data-surface="new"] [data-control="whiteboardSidecar"]:not([disabled])').waitFor();
        assert.equal(await modal.locator('[data-surface="new"] [data-control="whiteboardSidecar"]').getAttribute('aria-checked'), 'true', `${theme}/${width}: sidecar defaults ON with Whiteboard`);
        assert.equal(await page.locator('.ns-scrim:not([hidden])').isVisible(), true, `${theme}/${width}: backdrop scrim is visible`);
        const defaultPre = modal.locator('[data-surface="new"] [data-control="userMessagePreRouter"]');
        assert.equal(await defaultPre.getAttribute('aria-checked'), 'false', `${theme}/${width}: pre-router defaults OFF`);
        const defaultPlacement = await modal.locator('[data-surface="new"]').evaluate(root => {
          const modes = root.querySelectorAll('.d-sc-column')[0];
          const row = modes && modes.querySelector('[data-control="userMessagePreRouter"]')?.parentElement;
          return { last: !!row && modes.lastElementChild === row, label: row?.querySelector('.d-sc-name')?.textContent || '' };
        });
        assert.equal(defaultPlacement.last, true, `${theme}/${width}: pre-router card sits at the bottom of modes`);
        assert.equal(defaultPlacement.label, '사전 라우터', `${theme}/${width}: pre-router label is localized`);

        // Measure layout & rects
        const metrics = await modal.evaluate((el, vpW) => {
          const r = sel => el.querySelector(sel).getBoundingClientRect();
          const modalR = el.getBoundingClientRect();
          const hdR = r('.ns-hd');
          const tierR = r('.ns-tier');
          const modBoxR = r('.ns-mod .ns-cb-in');
          const effBoxR = r('.ns-eff .ns-jog');
          const launch = el.querySelector('.ns-launch'), name = el.querySelector('.ns-name'), lab = el.querySelector('.ns-label-in');
          const nameR = name.getBoundingClientRect(), ctaR = r('.ns-launch > .ns-cta'), ftR = r('.ns-ft'), bodyR = r('.ns-body');
          const labCs = getComputedStyle(name);
          const label = {
            order: [...launch.children].map(k => k.className.split(' ')[0]),
            inName: lab.parentElement === name, inFooter: !!launch.closest('.ns-ft'),
            importInFooter: !!el.querySelector('.ns-ft .ns-ft-aux [data-claude-import-trigger]'), sums: el.querySelectorAll('.ns-cta-sum').length,
            top: nameR.top, bottom: nameR.bottom, right: nameR.right, height: nameR.height,
            ctaTop: ctaR.top, ctaLeft: ctaR.left, ctaHeight: ctaR.height, ftTop: ftR.top, ftBottom: ftR.bottom, bodyBottom: bodyR.bottom, modalBottom: modalR.bottom,
            maxLength: lab.maxLength, count: name.querySelector('.ns-name-cnt').textContent,
            bg: labCs.backgroundColor, ink: getComputedStyle(lab).color, border: getComputedStyle(lab).borderTopWidth
          };
          const colLR = r('.ns-col-l'), colRR = r('.ns-col-r');
          return {
            label,
            viewportW: vpW,
            colL: { top: colLR.top, bottom: colLR.bottom, left: colLR.left, right: colLR.right, height: colLR.height },
            colR: { top: colRR.top, bottom: colRR.bottom, left: colRR.left, right: colRR.right, height: colRR.height },
            modal: { x: modalR.left, y: modalR.top, w: modalR.width, h: modalR.height, scrollW: el.scrollWidth, clientW: el.clientWidth },
            hd: { top: hdR.top, bottom: hdR.bottom, right: hdR.right },
            tier: { top: tierR.top, bottom: tierR.bottom, left: tierR.left },
            modBox: { top: modBoxR.top, bottom: modBoxR.bottom, height: modBoxR.height, right: modBoxR.right, width: modBoxR.width },
            effBox: { top: effBoxR.top, bottom: effBoxR.bottom, height: effBoxR.height, left: effBoxR.left, width: effBoxR.width }
          };
        }, width);

        assert(metrics.modal.x >= 0 && metrics.modal.x + metrics.modal.w <= width + 1, `${theme}/${width}: modal fits horizontally: ${JSON.stringify(metrics.modal)}`);
        assert(metrics.modal.y >= 0 && metrics.modal.y + metrics.modal.h <= 901, `${theme}/${width}: modal fits vertically: ${JSON.stringify(metrics.modal)}`);
        assert(metrics.modal.scrollW <= metrics.modal.clientW + 1, `${theme}/${width}: zero horizontal overflow: ${JSON.stringify(metrics.modal)}`);

        // Session name: in the footer bar, directly left of Start on the same
        // row, as tall as Start, with a live counter; the footer sits below
        // the scrolling body and the old model/effort summary is gone.
        const L = metrics.label;
        const LJ = JSON.stringify(L);
        assert.deepEqual(L.order, ['ns-name', 'ns-cta'], `${theme}/${width}: name field sits directly before Start: ${LJ}`);
        assert.equal(L.inName && L.inFooter && L.importInFooter, true, `${theme}/${width}: name and Import live in the footer: ${LJ}`);
        assert.equal(L.sums, 0, `${theme}/${width}: no model/effort footer summary`);
        assert(L.right <= L.ctaLeft + 0.5 && L.ctaLeft - L.right <= 12, `${theme}/${width}: name sits directly left of Start: ${LJ}`);
        assert(Math.abs(L.top - L.ctaTop) <= 0.5 && Math.abs(L.height - L.ctaHeight) <= 0.5 && Math.abs(L.height - 36) <= 0.5, `${theme}/${width}: name shares Start's 36px row: ${LJ}`);
        assert(L.ftTop >= L.bodyBottom - 0.5 && L.ftBottom <= L.modalBottom + 0.5, `${theme}/${width}: footer is the modal's bottom bar: ${LJ}`);
        assert.equal(L.maxLength, 64, 'label maxlength matches the route');
        assert.equal(L.count, '0/64', `${theme}/${width}: empty name counter`);
        assert.equal(L.border, '0px', `${theme}/${width}: name input is borderless`);
        console.log(`LABEL ${theme}/${width}: h=${L.height.toFixed(1)} gap=${(L.ctaLeft - L.right).toFixed(1)} bg=${L.bg} ink=${L.ink}`);

        if (width === 1280) {
          const { colL, colR } = metrics;
          assert(colR.left >= colL.right && Math.abs(colL.top - colR.top) <= 0.5, `${theme}/${width}: wells sit side by side: ${JSON.stringify([colL, colR])}`);
          assert(Math.abs(colL.height - colR.height) <= 1, `${theme}/${width}: wells are balanced: ${JSON.stringify([colL, colR])}`);
          assert(metrics.effBox.top >= metrics.modBox.bottom - 0.5, `${theme}/${width}: Effort stacks under Model: ${JSON.stringify([metrics.modBox, metrics.effBox])}`);
          assert(metrics.modBox.height >= 36 && metrics.modBox.height <= 44.5, `${theme}/${width}: Model control height: ${JSON.stringify(metrics.modBox)}`);
          console.log(`RECTS ${theme}/${width}: wells=${(colL.right - colL.left).toFixed(1)}x${colL.height.toFixed(1)} / ${(colR.right - colR.left).toFixed(1)}x${colR.height.toFixed(1)} modBox.h=${metrics.modBox.height.toFixed(1)} effBox.h=${metrics.effBox.height.toFixed(1)}`);
        } else {
          assert(metrics.colR.top >= metrics.colL.bottom - 0.5, `${theme}/${width}: narrow wells stack: ${JSON.stringify([metrics.colL, metrics.colR])}`);
          assert(metrics.tier.top >= metrics.hd.bottom - 1, `${theme}/${width}: narrow tier pill drops cleanly below header: ${JSON.stringify(metrics)}`);
          assert(metrics.effBox.top >= metrics.modBox.bottom - 1, `${theme}/${width}: narrow Effort stacks cleanly below Model: ${JSON.stringify(metrics)}`);
          console.log(`RECTS ${theme}/${width}: narrow stacked hd.bottom=${metrics.hd.bottom.toFixed(1)} tier.top=${metrics.tier.top.toFixed(1)} modBox.bottom=${metrics.modBox.bottom.toFixed(1)} effBox.top=${metrics.effBox.top.toFixed(1)}`);
        }

        await page.screenshot({ path: out(`ns-default-${theme}-${width}.png`) });
        await assertWorkflowRow(modal, `${theme}/${width}`);
        await assertWorkflowLabelsFit(modal, `${theme}/${width}`);
        await modal.locator('.ns-wf').screenshot({ path: out(`ns-wfrow-${theme}-${width}.png`) });
        await page.screenshot({ path: out(`ns-delegation-${theme}-${width}.png`) });

        // Run full interactive behavior assertions in dark/1280 and light/480
        if ((theme === 'dark' && width === 1280) || (theme === 'light' && width === 480)) {
          // 0. Native-only tiers keep the picker; an empty tier list hides it.
          const tierPill = modal.locator('.ns-tier');
          const groupHeads = () => modal.locator('.ns-tier .ns-cb-list li.ns-cb-grp').evaluateAll(ls => ls.map(l => l.getAttribute('data-tier-group')));
          const tierOpts = () => modal.locator('.ns-tier .ns-cb-list li[role="option"]').evaluateAll(ls => ls.map(l => l.getAttribute('data-val')));
          async function reopenWith(body) {
            choicesBody = body;
            await page.locator('.rpop.ns-modal:not([hidden]) .ns-x').click();
            await page.waitForFunction(() => !document.querySelector('.rpop.ns-modal:not([hidden])'));
            return openModal();
          }
          await reopenWith({ ...CHOICES, tiers: CHOICES.tiers.filter(t => t.group === 'native') });
          await tierPill.waitFor({ state: 'visible' });
          await modal.locator('[data-tier-picker]').click();
          await modal.locator('.ns-tier .ns-cb-list li.ns-cb-grp').first().waitFor();
          assert.deepEqual(await groupHeads(), ['native'], 'native-only: only the native group header');
          assert.deepEqual(await tierOpts(), ['', 'claude.small', 'codex.medium', 'codex.xlarge'], 'native-only: manual plus native tiers');
          assert.equal(await modal.locator('.ns-tier .ns-cb-list li[data-val="codex.xlarge"]').getAttribute('aria-disabled'), 'true', 'an erroring native tier stays flagged');
          await page.keyboard.press('Escape');
          await reopenWith({ ...CHOICES, tiers: [] });
          await tierPill.waitFor({ state: 'hidden' });
          assert.equal(await tierPill.isVisible(), false, 'an empty tier list hides the picker');
          await reopenWith(CHOICES);
          await tierPill.waitFor({ state: 'visible' });

          // 1. Searchable Named Tier pill: bundles first, native tiers second
          const tierInp = modal.locator('[data-tier-picker]');
          await tierInp.click();
          await modal.locator('.ns-tier .ns-cb-list li.ns-cb-grp').first().waitFor();
          assert.deepEqual(await groupHeads(), ['bundle', 'native'], 'custom bundles group precedes native tiers');
          assert.deepEqual(await tierOpts(), ['', 'deep-design', 'fast-codex', 'broken-tier', 'claude.small', 'codex.medium', 'codex.xlarge'], 'grouped order');
          assert.deepEqual(await modal.locator('.ns-tier .ns-cb-list li.ns-cb-grp > span:first-child').allTextContents(), ['커스텀 번들', '네이티브 하네스 티어'], 'localized group headers');
          assert.equal(await modal.locator('.ns-tier .ns-cb-list li[data-val="ws-pin-hidden"]').count(), 0, 'pin tiers stay out of the picker');
          await tierInp.fill('medium');
          await page.waitForFunction(() => document.querySelectorAll('.rpop.ns-modal:not([hidden]) .ns-tier .ns-cb-list li.ns-cb-grp').length === 1);
          assert.deepEqual(await groupHeads(), ['native'], 'a group without matches hides its header');
          assert.deepEqual(await tierOpts(), ['codex.medium'], 'search spans native tokens and efforts');
          await modal.locator('.ns-tier .ns-cb-list li[data-val="codex.medium"]').dispatchEvent('mousedown');
          assert.equal(await tierInp.inputValue(), 'codex.medium');
          assert.equal(await modal.locator('[data-harness="codex"]').getAttribute('aria-checked'), 'true');
          assert.equal(await modal.locator('[data-model-input]').inputValue(), 'gpt-5.4');
          assert.equal(await modal.locator('[data-effort-knob]').getAttribute('aria-valuetext'), 'medium', 'a native pick fills the effort');
          await tierInp.click();
          await tierInp.fill('fast');
          assert.equal(await modal.locator('.ns-tier .ns-cb-list li[role="option"]').count(), 1, 'tier filter narrows list');
          assert.deepEqual(await groupHeads(), ['bundle']);
          assert.equal(await modal.locator('.ns-tier .ns-cb-list li[data-val="fast-codex"]').isVisible(), true);
          // Escape closes dropdown first, modal stays open
          await page.keyboard.press('Escape');
          assert.equal(await modal.locator('.ns-tier .ns-cb-list').isVisible(), false, 'first Escape closes tier dropdown');
          assert.equal(await modal.isVisible(), true, 'first Escape keeps modal open');
          // Pick fast-codex
          await tierInp.click();
          await modal.locator('.ns-tier .ns-cb-list li[data-val="fast-codex"]').dispatchEvent('mousedown');
          assert.equal(await tierInp.inputValue(), 'fast-codex');
          assert.equal(await modal.locator('[data-harness="codex"]').getAttribute('aria-checked'), 'true');
          assert.equal(await modal.locator('[data-model-input]').inputValue(), 'gpt-5.4-mini');
          assert.equal(await modal.locator('[data-effort-knob]').getAttribute('aria-valuetext'), 'low');

          // 2. Editable Model combobox + custom input
          const modInp = modal.locator('[data-model-input]');
          await modInp.click();
          await modInp.fill('gpt-5.4-custom');
          assert.equal(await modal.locator('.ns-tag').isVisible(), true, 'unlisted custom model shows custom badge');
          assert.equal(await tierInp.inputValue(), '', 'editing model manually reverts tier to manual');
          assert.equal(await modInp.inputValue(), 'gpt-5.4-custom');
          await page.keyboard.press('Escape'); // closes model list

          // 3. Effort Jog: stops, drag with live preview, label click, keyboard, reset
          const knob = modal.locator('[data-effort-knob]');
          const jogStops = () => knob.locator('.ns-jog-dot').evaluateAll(ds => ds.map(d => d.getAttribute('data-effort')));
          const waitJog = (text) => page.waitForFunction(t => document.querySelector('.rpop.ns-modal:not([hidden]) [data-effort-knob]')?.getAttribute('aria-valuetext') === t, text);
          assert.equal(await knob.getAttribute('role'), 'slider');
          assert.deepEqual(await jogStops(), ['', 'low', 'medium', 'high', 'xhigh'], 'codex: default plus four efforts');
          assert.equal(await knob.getAttribute('aria-valuemax'), '4');
          const kRect = await knob.locator('.ns-jog-rail').boundingBox();
          const midY = kRect.y + kRect.height / 2;
          await page.mouse.move(kRect.x + 2, midY);
          await page.mouse.down();
          await page.mouse.move(kRect.x + kRect.width / 2, midY, { steps: 3 });
          // Live preview while dragging: the value text follows the thumb before release.
          await page.waitForFunction(() => document.querySelector('.rpop.ns-modal:not([hidden]) .ns-eff .ns-v')?.textContent === 'medium');
          assert.equal(await knob.evaluate(e => e.classList.contains('dragging')), true, 'the jog marks an active drag');
          await page.mouse.move(kRect.x + kRect.width - 2, midY, { steps: 5 });
          await page.mouse.up();
          await waitJog('xhigh');
          assert.equal(await modal.locator('.ns-eff .ns-v').textContent(), 'xhigh');
          assert.equal(await knob.evaluate(e => e.classList.contains('dragging')), false, 'the drag ends on release');
          assert.equal(await knob.evaluate(e => e === document.activeElement), true, 'the drag focuses the jog');
          await knob.locator('.ns-jog-lbl[data-jog-stop="low"]').click();
          await waitJog('low');
          assert.equal(await knob.locator('.ns-jog-lbl.on').getAttribute('data-jog-stop'), 'low', 'the clicked stop label is current');
          await knob.press('ArrowRight');
          assert.equal(await knob.getAttribute('aria-valuetext'), 'medium', 'ArrowRight steps up');
          await knob.press('ArrowUp');
          assert.equal(await knob.getAttribute('aria-valuetext'), 'high', 'ArrowUp steps up');
          await knob.press('ArrowDown');
          assert.equal(await knob.getAttribute('aria-valuetext'), 'medium', 'ArrowDown steps down');
          await knob.press('End');
          assert.equal(await knob.getAttribute('aria-valuetext'), 'xhigh', 'End jumps to last effort');
          await knob.press('ArrowLeft');
          assert.equal(await knob.getAttribute('aria-valuetext'), 'high', 'ArrowLeft steps down to high');
          await knob.press('Backspace');
          assert.equal(await knob.getAttribute('aria-valuetext'), '기본값', 'Backspace returns to the default stop');
          assert.equal(await knob.evaluate(e => e === document.activeElement), true, 'Backspace keeps focus on the jog');
          await knob.press('End');
          await knob.press('Home');
          assert.equal(await knob.getAttribute('aria-valuetext'), '기본값', 'Home jumps to the default stop');
          await knob.press('End');
          assert.equal(await knob.getAttribute('aria-valuetext'), 'xhigh', 'End jumps to last effort');
          await modal.locator('.ns-eff .ns-rst').click();
          assert.equal(await knob.getAttribute('aria-valuetext'), '기본값', 'reset button restores default effort');
          assert.equal(await modal.locator('.ns-eff .ns-rst').isVisible(), false);
          await modal.locator('.ns-eff').screenshot({ path: out(`ns-jog-${theme}-${width}.png`) });

          // A model with fewer efforts has fewer stops.
          await modal.locator('[data-harness="agy"]').click();
          await page.waitForFunction(() => document.querySelectorAll('.rpop.ns-modal:not([hidden]) [data-effort-knob] .ns-jog-dot').length === 3);
          assert.deepEqual(await jogStops(), ['', 'low', 'high'], 'agy: default plus two efforts');
          assert.equal(await knob.getAttribute('aria-valuemax'), '2');
          await knob.locator('.ns-jog-lbl[data-jog-stop="high"]').click();
          await waitJog('high');
          await knob.press('ArrowLeft');
          assert.equal(await knob.getAttribute('aria-valuetext'), 'low');
          await knob.press('Backspace');
          assert.equal(await knob.getAttribute('aria-valuetext'), '기본값');

          // 4. Werk empty efforts + required model
          await modal.locator('[data-harness="werk"]').click();
          assert.equal(await knob.getAttribute('aria-disabled'), 'true', 'werk with no efforts disables effort knob');
          assert.deepEqual(await jogStops(), [''], 'no-effort model: only the default stop');
          assert.equal(await modal.locator('.ns-eff .ns-note').isVisible(), true, 'no-effort note is shown');
          assert.match(await modal.locator('.ns-eff .ns-note').textContent(), /노력 수준 목록을 제공하지 않습니다/);
          await knob.locator('.ns-jog-lbl[data-jog-stop=""]').click({ force: true });
          assert.equal(await knob.getAttribute('aria-valuetext'), '기본값', 'a disabled jog ignores clicks');
          assert.equal(await modal.locator('.ns-cta.go').isDisabled(), true, 'werk requires non-empty model before Start');

          // 5. Switch back to Claude: Advanced disclosure + danger CTA states + isolation switch
          await modal.locator('[data-harness="claude"]').click();
          // Agy mode keeps the pre-router card available and toggles it without exclusion.
          await modal.locator('[data-harness="agy"]').click();
          const agyPre = modal.locator('[data-surface="new"] [data-control="userMessagePreRouter"]');
          assert.equal(await agyPre.isVisible(), true, 'Agy mode exposes the pre-router card');
          assert.equal(await agyPre.isDisabled(), false, 'Agy mode pre-router card is enabled');
          await agyPre.click();
          assert.equal(await agyPre.getAttribute('aria-checked'), 'true', 'Agy mode toggles pre-router');
          await modal.locator('[data-harness="claude"]').click();
          assert.equal(await agyPre.getAttribute('aria-checked'), 'true', 'pre-router mode survives a harness switch');
          const adv = modal.locator('.pmadv');
          assert.equal(await adv.evaluate(d => d.open), false, 'Advanced starts collapsed');
          await adv.locator('summary').click();
          assert.equal(await adv.evaluate(d => d.open), true, 'Advanced expands on click');
          await modal.locator('.ns-adv-cap [data-mode="bypassPermissions"]').click();
          assert.equal(await modal.locator('.ns-cta.go').evaluate(e => e.classList.contains('danger')), true, 'bypassPermissions turns CTA danger-red');
          await modal.locator('.ns-adv-cap [data-mode="auto"]').click();
          assert.equal(await modal.locator('.ns-cta.go').evaluate(e => e.classList.contains('danger')), false);

          // Selecting level locks Advanced native capsules & full turns CTA danger-red
          await modal.locator('.pmseg [data-level="full"]').click();
          assert.equal(await modal.locator('.ns-cta.go').evaluate(e => e.classList.contains('danger')), true, 'full level turns CTA danger-red');
          assert.equal(await modal.locator('.ns-cta-warn').isVisible(), true);
          assert.equal(await modal.locator('.ns-adv-cap [data-mode="auto"]').isDisabled(), true, 'level locks Advanced native capsules');
          await page.screenshot({ path: out(`ns-danger-${theme}-${width}.png`) });

          // Plugin isolation, whiteboard-only (default ON), and conv-history switches
          const iso = modal.locator('[data-iso-switch]');
          const wb = modal.locator('[data-surface="new"] [data-control="whiteboardOnly"]');
          const conv = modal.locator('[data-surface="new"] [data-control="convHistory"]');
          assert.equal(await iso.getAttribute('aria-checked'), 'false');
          assert.equal(await wb.getAttribute('aria-checked'), 'true');
          assert.equal(await conv.getAttribute('aria-checked'), 'false');
          assert.equal(await modal.locator('[data-surface="new"] [data-control="hiring"]').count(), 0, 'hiring is hidden on new sessions');
          assert.equal(await modal.locator('[data-control="userInputRouter"], [data-control="user_input_router"]').count(), 0);
          const pre = modal.locator('[data-surface="new"] [data-control="userMessagePreRouter"]');
          assert.equal(await pre.getAttribute('aria-checked'), 'true');
          const dgSw = modal.locator(PREFER_SW);
          assert.equal(await dgSw.getAttribute('aria-checked'), 'true');
          await iso.click();
          assert.equal(await iso.getAttribute('aria-checked'), 'true', 'isolation switch toggles');
          assert.equal(await dgSw.getAttribute('aria-checked'), 'true', 'isolation switch never toggles delegation');
          await wb.click();
          assert.equal(await wb.getAttribute('aria-checked'), 'false');
          assert.equal(await pre.getAttribute('aria-checked'), 'true', 'turning whiteboard-only OFF never clamps pre-router OFF');
          // Claude import is blocked while pre-router is ON and keeps the selection.
          await page.evaluate(() => {
            window.__importEvents = 0;
            document.addEventListener('ws:claude-import-open', () => { window.__importEvents += 1; });
          });
          await modal.locator('[data-claude-import-trigger]').click();
          assert.match(await modal.locator('[data-surface="new"] .d-sc-notice').textContent(), /사전 라우터를 끄세요/);
          assert.equal(await pre.getAttribute('aria-checked'), 'true', 'blocked Claude import keeps the pre-router selection');
          assert.equal(await page.evaluate(() => window.__importEvents), 0, 'blocked Claude import dispatches no launch event');
          await conv.click();
          assert.equal(await iso.getAttribute('aria-checked'), 'true');
          assert.equal(await conv.getAttribute('aria-checked'), 'true');
          await modal.locator('[data-surface="new"]').screenshot({ path: out(`ns-console-${theme}-${width}.png`) });
          await page.screenshot({ path: out(`ns-toggles-${theme}-${width}.png`) });
          await modal.locator('[data-surface="new"]').screenshot({ path: out(`ns-prerouter-${theme}-${width}.png`) });

          // Dismiss via x button, reopen, dismiss via backdrop scrim click
          await modal.locator('.ns-x').click();
          assert.equal(await page.locator('.rpop.ns-modal').isVisible(), false, 'x button hides modal completely');
          assert.equal(await page.locator('.ns-scrim:not([hidden])').count(), 0, 'scrim hides on close');
          const m2 = await openModal();
          assert.equal(await m2.locator('[data-surface="new"] [data-control="userMessagePreRouter"]').getAttribute('aria-checked'), 'false', 'closed unsaved draft resets pre-router OFF');
          await page.mouse.click(4, 4);
          assert.equal(await page.locator('.rpop.ns-modal').isVisible(), false, 'backdrop scrim click hides modal completely');
        } else {
          // Capture danger state screenshot for remaining theme/width combos too
          await modal.locator('.pmseg [data-level="full"]').click();
          await page.screenshot({ path: out(`ns-danger-${theme}-${width}.png`) });
          await page.keyboard.press('Escape');
          assert.equal(await page.locator('.rpop.ns-modal').isVisible(), false, 'Escape hides modal completely');
        }

        // Session label flow: a reopened modal starts with an empty label; a
        // typed label is written to the new session, trimmed, before the page
        // opens it; Enter in the field starts the session.
        {
          let m = await openModal();
          const lin = m.locator('.ns-label-in');
          await lin.fill('left over');
          await page.keyboard.press('Escape');
          m = await openModal();
          assert.equal(await lin.inputValue(), '', `${theme}/${width}: reopening clears the label`);
          assert.equal(await lin.getAttribute('placeholder'), '세션 이름 (선택)');
          if (width === 1280 && theme === 'dark') {
            await page.screenshot({ path: out(`ns-label-empty-${theme}-${width}.png`) });
            await lin.fill('  스모크 라벨  ');
            await page.screenshot({ path: out(`ns-label-filled-${theme}-${width}.png`) });
          } else await lin.fill('  스모크 라벨  ');
          // wbOnly starts ON by default; enable conv-history to verify both payloads & whiteboardFirst seeding
          assert.equal(await m.locator('[data-surface="new"] [data-control="whiteboardOnly"]').getAttribute('aria-checked'), 'true', `${theme}/${width}: whiteboardOnly starts ON`);
          const labelPre = m.locator('[data-surface="new"] [data-control="userMessagePreRouter"]');
          assert.equal(await labelPre.getAttribute('aria-checked'), 'false', `${theme}/${width}: fresh modal defaults pre-router OFF`);
          await m.locator('[data-surface="new"] [data-control="convHistory"]').click();
          await labelPre.click();
          assert.equal(await labelPre.getAttribute('aria-checked'), 'true', `${theme}/${width}: pre-router toggles in New Session`);
          if (shots) {
            await m.locator('[data-surface="new"]').screenshot({ path: out(`ns-prerouter-on-${theme}-${width}.png`) });
          }
          leadCreated = true;
          seq.length = 0; labels.length = 0;
          await lin.focus();
          const newNav = page.waitForResponse(r => new URL(r.url()).pathname === '/s/newsess');
          await Promise.all([page.waitForURL('**/s/newsess'), page.keyboard.press('Enter'), newNav]);
          assert.deepEqual(seq, ['lead', 'nav'], `${theme}/${width}: create, then label, then navigation`);
          assert.equal(posts.at(-1).body.label, '스모크 라벨', `${theme}/${width}: trimmed label payload`);
          assert.equal(posts.at(-1).path, '/agents/leads');
          assert.equal(posts.at(-1).body.conv_history_access, true, `${theme}/${width}: conv_history_access=true sent on creation`);
          assert.equal(posts.at(-1).body.whiteboard_first, true, `${theme}/${width}: whiteboard_first=true sent on creation`);
          assert.equal(posts.at(-1).body.user_message_pre_router, true, `${theme}/${width}: user_message_pre_router=true sent on creation`);
          assert.equal(posts.at(-1).body.whiteboard_sidecar, true, `${theme}/${width}: default-ON sidecar reaches the launch body`);
          assert.equal('workflow_prefer_subagent' in posts.at(-1).body, false, `${theme}/${width}: untouched delegation is omitted`);
          assert.equal('workflow_mode' in posts.at(-1).body, false, `${theme}/${width}: workspace-default workflow mode is omitted`);
          const stored = await page.evaluate(() => ({
            wbFirst: localStorage.getItem('ws.dashboard.whiteboardFirst.newsess'),
            newSess: JSON.parse(localStorage.getItem('ws.dashboard.newSession') || '{}')
          }));
          assert.equal(stored.wbFirst, '1', `${theme}/${width}: whiteboardFirst.<id> seeded on 201`);
          assert.equal(stored.newSess.whiteboardOnly, true, `${theme}/${width}: whiteboardOnly remembered in ws.dashboard.newSession`);
          assert.equal(stored.newSess.userMessagePreRouter, true, `${theme}/${width}: pre-router remembered in ws.dashboard.newSession`);
          assert.equal(stored.newSess.whiteboardSidecar, true, `${theme}/${width}: default sidecar saved`);
          assert.equal('whiteboardSidecarExplicit' in stored.newSess, false, `${theme}/${width}: default sidecar writes no marker`);
          assert.equal(/prefer/i.test(JSON.stringify(stored.newSess)), false, `${theme}/${width}: delegation never persists`);
        }

        assert.deepEqual(errors, [], `${theme}/${width} page errors`);
        await context.close();
      }
    }
    await runUnifiedControlsFlow(browser, base);
    await runResponsiveFlow(browser, base);
    for (const width of [1280, 480]) await runDelegationSidecarFlow(browser, base, width);
    console.log('new-session modal browser QA passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
