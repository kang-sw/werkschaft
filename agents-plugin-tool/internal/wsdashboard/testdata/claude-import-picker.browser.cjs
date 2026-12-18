// Run by TestClaudeImportPickerBrowser against an isolated page fixture.
// argv: <base> <shots dir|""> <mockup html|"">
// Exercises the Claude native session import picker E2E with mocked
// /api/claude-import/* routes and captures optional prod/mockup screenshots.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots, mockupPath] = process.argv.slice(2);

const LEVELS = ['read-only', 'workdir-write', 'full'];
const CHOICES = {
  harnesses: [
    {
      harness: 'claude', lead: true, available: true,
      models: [{ id: 'claude-opus-4-7' }, { id: 'claude-sonnet-4-6' }, { id: 'claude-haiku-4-5' }],
      efforts: ['low', 'medium', 'high', 'max'],
      permission_modes: ['auto', 'default', 'acceptEdits', 'plan', 'dontAsk', 'bypassPermissions'],
      permission_levels: LEVELS
    },
    {
      harness: 'codex', lead: true, available: true,
      models: [{ id: 'gpt-5.4' }, { id: 'gpt-5.4-mini' }],
      efforts: ['low', 'medium', 'high', 'xhigh'],
      permission_modes: ['read-only', 'workspace-write', 'danger-full-access'],
      permission_levels: LEVELS
    },
    {
      harness: 'agy', lead: true, available: true,
      models: [{ id: 'gemini-3-pro' }],
      efforts: ['low', 'high'],
      permission_modes: ['auto'],
      permission_levels: LEVELS
    },
    {
      harness: 'werk', lead: true, available: true,
      model_providers: ['openrouter', 'openai'],
      models: [{ id: 'vendor/fast', provider: 'openrouter' }, { id: 'gpt-5.4', provider: 'openai', display_name: 'GPT-5.4' }],
      efforts: [],
      permission_modes: [],
      permission_levels: LEVELS
    }
  ],
  tiers: [
    { name: 'deep-design', trace: 'deep-design', harness: 'claude', model: 'claude-opus-4-7', effort: 'max' },
    { name: 'fast-codex', trace: 'fast-codex', harness: 'codex', model: 'gpt-5.4-mini', effort: 'low' }
  ],
  last: {}
};

const NOW_MS = Date.now();
function minutesAgo(mins) {
  return new Date(NOW_MS - mins * 60 * 1000).toISOString();
}

const MOCK_SESSIONS = [
  {
    session_id: '9f3a12bc-4455-6677-8899-aabbccddeeff',
    file_path: '/home/user/.claude/projects/-tmp-devenv/9f3a12bc-4455-6677-8899-aabbccddeeff.jsonl',
    first_prompt: '대시보드 새 세션 모달에서 하네스 전환 시 모델 목록이 초기화되는 버그 확인해줘',
    updated_at: minutesAgo(3),
    size_bytes: 7421900,
    large_transcript: true
  },
  {
    session_id: '1a2b3c4d-1111-2222-3333-444455556666',
    file_path: '/home/user/.claude/projects/-tmp-devenv/1a2b3c4d-1111-2222-3333-444455556666.jsonl',
    first_prompt: 'wsflow ticket lease가 detached HEAD에서 거부되는 이유를 정리하고 고칠 방법 제안',
    updated_at: minutesAgo(14),
    size_bytes: 624640,
    large_transcript: false
  },
  {
    session_id: '2b3c4d5e-1111-2222-3333-444455556667',
    file_path: '/home/user/.claude/projects/-tmp-devenv/2b3c4d5e-1111-2222-3333-444455556667.jsonl',
    first_prompt: 'Rig Studio 팔 IK가 180도 뒤집히는 현상 원인 분석해 줘',
    updated_at: minutesAgo(45),
    size_bytes: 798720,
    large_transcript: false
  },
  {
    session_id: '3c4d5e6f-1111-2222-3333-444455556668',
    file_path: '/home/user/.claude/projects/-tmp-devenv/3c4d5e6f-1111-2222-3333-444455556668.jsonl',
    first_prompt: 'Refactor the whiteboard panel snapshot to stream large mockup folders lazily',
    updated_at: minutesAgo(125),
    size_bytes: 1208320,
    large_transcript: false
  },
  {
    session_id: '4d5e6f70-1111-2222-3333-444455556669',
    file_path: '/home/user/.claude/projects/-tmp-devenv/4d5e6f70-1111-2222-3333-444455556669.jsonl',
    first_prompt: 'release-gate sweep 결과를 요약하고 남은 followup 티켓 후보를 뽑아줘',
    updated_at: minutesAgo(310),
    size_bytes: 1689600,
    large_transcript: false
  },
  {
    session_id: '5e6f7081-1111-2222-3333-44445555666a',
    file_path: '/home/user/.claude/projects/-tmp-devenv/5e6f7081-1111-2222-3333-44445555666a.jsonl',
    first_prompt: 'ko.json 번역 키 누락 검사 스크립트를 만들고 CI에 붙이는 방법',
    updated_at: minutesAgo(1500),
    size_bytes: 2355200,
    large_transcript: false
  },
  {
    session_id: '6f708192-1111-2222-3333-44445555666b',
    file_path: '/home/user/.claude/projects/-tmp-devenv/6f708192-1111-2222-3333-44445555666b.jsonl',
    first_prompt: 'Why does go test -race flake in wsdashboard SSE tests? Give a bounded-wait fix',
    updated_at: minutesAgo(2900),
    size_bytes: 3174400,
    large_transcript: false
  },
  {
    session_id: '708192a3-1111-2222-3333-44445555666c',
    file_path: '/home/user/.claude/projects/-tmp-devenv/708192a3-1111-2222-3333-44445555666c.jsonl',
    first_prompt: '컴패니언 스티커 pop() 앵커가 화면 밖으로 나갈 때 클램프 처리하는 설계',
    updated_at: minutesAgo(4320),
    size_bytes: 3993600,
    large_transcript: false
  },
  {
    session_id: '8192a3b4-1111-2222-3333-44445555666d',
    file_path: '/home/user/.claude/projects/-tmp-devenv/8192a3b4-1111-2222-3333-44445555666d.jsonl',
    first_prompt: 'Rig Studio 손목 IK 본 제약 조건 테이블 정리해 줘',
    updated_at: minutesAgo(5760),
    size_bytes: 12687769,
    large_transcript: true
  },
  {
    session_id: '92a3b4c5-1111-2222-3333-44445555666e',
    file_path: '/home/user/.claude/projects/-tmp-devenv/92a3b4c5-1111-2222-3333-44445555666e.jsonl',
    first_prompt: 'exec.locked 적응형 풀 동작을 신규 팀원용 문서로 풀어서 설명해줘',
    updated_at: minutesAgo(7200),
    size_bytes: 942080,
    large_transcript: false
  },
  {
    session_id: 'a3b4c5d6-1111-2222-3333-44445555666f',
    file_path: '/home/user/.claude/projects/-tmp-devenv/a3b4c5d6-1111-2222-3333-44445555666f.jsonl',
    first_prompt: 'Codex CLI 핸드오프 체크포인트 포맷이 Claude 쪽과 어떻게 다른지 비교',
    updated_at: minutesAgo(8640),
    size_bytes: 512000,
    large_transcript: false
  }
];

const EXPECTED_LAUNCH_KEYS = [
  'approval_strategy',
  'conversation_history',
  'dashboard_control',
  'effort',
  'harness',
  'isolation',
  'label',
  'model',
  'permission_full_ack',
  'permission_level',
  'permission_mode',
  'provider',
  'root',
  'tier_bundle',
  'whiteboard_first'
];

function out(name) {
  return shots ? path.join(shots, name) : undefined;
}

function makeGate() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, release: resolve };
}

async function openNewSessionModal(page) {
  const railBtn = page.locator('#railbtn');
  if (await railBtn.isVisible()) {
    const isOpen = await page.locator('html').evaluate(el => el.classList.contains('rail-open'));
    if (!isOpen) {
      await railBtn.click();
      await page.waitForFunction(() => document.documentElement.classList.contains('rail-open'));
    }
  }
  const newBtn = page.locator('#rail section.rws[data-ws*="devenv"] .rnew').first();
  await newBtn.waitFor({ state: 'visible' });
  await newBtn.click();
  const modal = page.locator('.rpop.ns-modal:not([hidden])');
  await modal.waitFor({ state: 'visible' });
  await modal.locator('[data-testid="ns-claude-import-btn"]:not([disabled])').waitFor({ state: 'visible' });
  return modal;
}

async function waitForStepState(page, stepKey, expectedState) {
  await page.waitForFunction(
    ({ key, st }) => {
      const el = document.querySelector(`[data-testid="claude-import-step"][data-step="${key}"]`);
      return Boolean(el && el.getAttribute('data-state') === st);
    },
    { key: stepKey, st: expectedState }
  );
}

async function runProductionE2E(browser) {
  const sessionReqs = [];
  const previewReqs = [];
  const jobPosts = [];
  const jobDeletes = [];
  let navigatedUrl = '';
  let job1PollCount = 0;
  let job2Created = false;
  const allowJob1CreateSession = makeGate();
  const allowJob1Done = makeGate();

  const context = await browser.newContext({
    viewport: { width: 1280, height: 800 },
    colorScheme: 'dark',
    locale: 'ko-KR',
    serviceWorkers: 'block'
  });
  await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);

  await context.route('**/*', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== base) return route.abort();

    if (url.pathname === '/rail/usage') {
      return route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } });
    }
    if (url.pathname === '/support/choices') {
      return route.fulfill({ json: CHOICES, headers: { 'Cache-Control': 'no-store' } });
    }
    if (url.pathname === '/api/claude-import/sessions' && req.method() === 'GET') {
      const workspace = url.searchParams.get('workspace') || '';
      const q = url.searchParams.get('q');
      const pageNum = Math.max(1, Number(url.searchParams.get('page') || '1'));
      const pageSize = Math.max(1, Number(url.searchParams.get('page_size') || '8'));
      sessionReqs.push({ workspace, q, page: url.searchParams.get('page'), page_size: url.searchParams.get('page_size') });
      const needle = (q || '').trim().toLowerCase();
      const filtered = MOCK_SESSIONS.filter(item =>
        !needle ||
        item.first_prompt.toLowerCase().includes(needle) ||
        item.session_id.toLowerCase().includes(needle)
      );
      const start = (pageNum - 1) * pageSize;
      const items = filtered.slice(start, start + pageSize).map(item => ({ ...item, cwd: workspace }));
      return route.fulfill({
        json: {
          workspace,
          source_dirs: ['/home/user/.claude/projects/-tmp-devenv'],
          total: filtered.length,
          page: pageNum,
          page_size: pageSize,
          items
        }
      });
    }
    if (url.pathname === '/api/claude-import/preview' && req.method() === 'GET') {
      const p = url.searchParams.get('path') || '';
      const sid = url.searchParams.get('session_id') || '';
      const ws = url.searchParams.get('workspace') || '';
      previewReqs.push({ path: p, session_id: sid, workspace: ws });
      const matched = MOCK_SESSIONS.find(s => s.file_path === p || s.session_id === sid) || MOCK_SESSIONS[0];
      return route.fulfill({
        json: {
          session_id: sid || matched.session_id,
          file_path: p || matched.file_path,
          size_bytes: matched.size_bytes,
          preview_bytes: 65536,
          truncated_head: true,
          turns: [
            { role: 'user', text: matched.first_prompt, timestamp: minutesAgo(12) },
            { role: 'assistant', text: '관련 코드를 확인했습니다. 원인은 상태 초기화 시점이 렌더 이후로 밀리는 데 있고, 두 군데를 함께 고쳐야 합니다.', timestamp: minutesAgo(10) },
            { role: 'user', text: '좋아, 그럼 테스트도 같이 추가해줘. 기존 동작은 깨지 않게.', timestamp: minutesAgo(8) },
            { role: 'assistant', text: '회귀 테스트 2건을 추가하고 로컬에서 통과를 확인했습니다. 변경 파일 3개, 후속으로 문서 한 줄만 남았습니다.', timestamp: minutesAgo(5) },
            { role: 'user', text: '문서는 내가 볼게. 마지막으로 남은 위험요소만 정리해줘.', timestamp: minutesAgo(3) }
          ]
        }
      });
    }
    if (url.pathname === '/api/claude-import/jobs' && req.method() === 'POST') {
      const body = req.postDataJSON();
      jobPosts.push(body);
      if (jobPosts.length === 1) {
        return route.fulfill({
          status: 202,
          json: { job_id: 'imp_job_1', status: 'running', step: 'preprocess', progress_pct: 15 }
        });
      }
      job2Created = true;
      return route.fulfill({
        status: 202,
        json: { job_id: 'imp_job_2', status: 'running', step: 'summarize', progress_pct: 42 }
      });
    }
    if (url.pathname === '/api/claude-import/jobs/imp_job_1' && req.method() === 'GET') {
      job1PollCount += 1;
      if (job1PollCount === 1) {
        return route.fulfill({
          json: { job_id: 'imp_job_1', status: 'running', step: 'summarize', progress_pct: 55 }
        });
      }
      if (job1PollCount === 2) {
        await allowJob1CreateSession.promise;
        return route.fulfill({
          json: { job_id: 'imp_job_1', status: 'running', step: 'create_session', progress_pct: 84 }
        });
      }
      await allowJob1Done.promise;
      return route.fulfill({
        json: {
          job_id: 'imp_job_1',
          status: 'done',
          step: 'done',
          progress_pct: 100,
          summary_preview: {
            goal_and_context: '대시보드 새 세션 모달에서 하네스 전환 시 모델 목록이 초기화되는 버그 수정 및 회귀 테스트 보강.',
            current_work: '원인 분석 → 수정 → 회귀 테스트 2건 추가 완료.',
            decisions: ['기존 하네스별 선택 스냅샷은 전환 직전에 저장하고 복원 시 재검증'],
            files_and_artifacts: [
              'agents-plugin-tool/internal/wsdashboard/assets/dashboard-new-session.js',
              'agents-plugin-tool/internal/wsdashboard/new-session.test.js'
            ],
            open_questions_or_next_steps: ['문서 한 줄 반영 및 잔여 위험요소 정리'],
            caveats: ['대용량 원본 로그는 0600 읽기 전용 스냅샷으로 보존됨']
          },
          snapshot_paths: ['/home/user/.cache/ws/dashboard/sessions/imported-sess-1/imported-claude-transcript.001.jsonl'],
          session_id: 'imported-sess-1',
          session_url: '/s/imported-sess-1'
        }
      });
    }
    if (url.pathname === '/api/claude-import/jobs/imp_job_2' && req.method() === 'GET') {
      return route.fulfill({
        json: { job_id: 'imp_job_2', status: 'running', step: 'summarize', progress_pct: 48 }
      });
    }
    if (url.pathname === '/api/claude-import/jobs/imp_job_2' && req.method() === 'DELETE') {
      jobDeletes.push('imp_job_2');
      return route.fulfill({
        status: 200,
        json: { job_id: 'imp_job_2', status: 'cancelled' }
      });
    }
    if (url.pathname === '/s/imported-sess-1') {
      navigatedUrl = url.pathname;
      return route.fulfill({
        contentType: 'text/html',
        body: '<!doctype html><title>imported session</title><main id="imported-ok">ok</main>'
      });
    }
    return route.continue();
  });

  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', e => {
    if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message);
  });

  await page.goto(base + '/', { waitUntil: 'domcontentloaded' });

  // 1. Open New Session modal & capture footer screenshot in default state.
  const nsModal = await openNewSessionModal(page);
  if (shots) {
    await nsModal.locator('.ns-foot').screenshot({ path: out('ns-foot-prod.png') });
  }

  // Configure New Session fields so 15-field launch propagation is verified.
  await nsModal.locator('[data-harness="codex"]').click();
  const modInput = nsModal.locator('[data-model-input]');
  await modInput.click();
  await modInput.fill('gpt-5.4');
  await page.keyboard.press('Escape');
  const knob = nsModal.locator('[data-effort-knob]');
  await knob.focus();
  await knob.press('End');
  await knob.press('ArrowLeft'); // high
  assert.equal(await knob.getAttribute('aria-valuetext'), 'high', 'effort set to high');
  await nsModal.locator('.ns-label-in').fill('이어받기 E2E');
  await nsModal.locator('.pmseg [data-level="workdir-write"]').click();
  await nsModal.locator('[data-iso-switch]').click();
  await nsModal.locator('[data-surface="new"] [data-control="convHistory"]').click();

  // Click trigger button -> picker modal opens.
  await nsModal.locator('[data-testid="ns-claude-import-btn"]').click();
  const scrim = page.locator('[data-testid="claude-import-scrim"]');
  const picker = page.locator('[data-testid="claude-import-modal"]');
  await scrim.waitFor({ state: 'visible' });
  await picker.waitFor({ state: 'visible' });

  // 2. Paginated list (page 1 = 8 rows, pager 1 / 2, large badge, query params).
  const rows = picker.locator('[data-testid="claude-import-row"]');
  await page.waitForFunction(() => document.querySelectorAll('[data-testid="claude-import-row"]').length === 8);
  assert.equal(await rows.count(), 8, 'page 1 shows 8 rows');
  assert.match(await picker.locator('[data-testid="claude-import-workspace"]').textContent(), /devenv/);
  assert.match(await picker.locator('[data-testid="claude-import-sources"]').textContent(), /-tmp-devenv/);
  assert.equal(sessionReqs.length, 1, 'initial sessions fetch count');
  assert.match(sessionReqs[0].workspace, /devenv$/);
  assert.equal(sessionReqs[0].page, '1');
  assert.equal(sessionReqs[0].page_size, '8');
  assert.equal(sessionReqs[0].q, null);

  assert.equal(await picker.locator('[data-testid="claude-import-pager-info"]').textContent(), '1 / 2');
  assert.equal(await picker.locator('[data-testid="claude-import-pager-prev"]').isDisabled(), true);
  assert.equal(await picker.locator('[data-testid="claude-import-pager-next"]').isDisabled(), false);
  assert.ok((await picker.locator('[data-testid="claude-import-large-badge"]').count()) >= 1, 'large transcript badge visible on page 1');

  // Lazy preview must NOT fire before selecting a row.
  assert.equal(previewReqs.length, 0, 'preview must not fire before row selection');
  assert.equal(await picker.locator('[data-testid="claude-import-preview-idle"]').isVisible(), true);
  assert.equal(await picker.locator('[data-testid="claude-import-submit"]').isDisabled(), true);

  // Page 2 -> 3 rows, then back to Page 1 -> 8 rows.
  await picker.locator('[data-testid="claude-import-pager-next"]').click();
  await page.waitForFunction(() => document.querySelectorAll('[data-testid="claude-import-row"]').length === 3);
  assert.equal(await picker.locator('[data-testid="claude-import-pager-info"]').textContent(), '2 / 2');
  assert.equal(await picker.locator('[data-testid="claude-import-pager-prev"]').isDisabled(), false);
  assert.equal(await picker.locator('[data-testid="claude-import-pager-next"]').isDisabled(), true);
  assert.equal(sessionReqs.at(-1).page, '2');
  assert.equal(sessionReqs.at(-1).page_size, '8');

  await picker.locator('[data-testid="claude-import-pager-prev"]').click();
  await page.waitForFunction(() => document.querySelectorAll('[data-testid="claude-import-row"]').length === 8);
  assert.equal(await picker.locator('[data-testid="claude-import-pager-info"]').textContent(), '1 / 2');
  assert.equal(sessionReqs.at(-1).page, '1');

  // 3. Select row 0 -> lazy preview fires -> turns + truncation banner rendered -> submit enabled.
  await rows.nth(0).click();
  await picker.locator('[data-testid="claude-import-preview-turns"]').waitFor({ state: 'visible' });
  assert.equal(previewReqs.length, 1, 'preview fires once on selection');
  assert.equal(previewReqs[0].path, MOCK_SESSIONS[0].file_path);
  assert.equal(await picker.locator('[data-testid="claude-import-preview-truncated"]').isVisible(), true);
  assert.equal(await picker.locator('[data-testid="claude-import-preview-turns"] .ci-turn').count(), 5);
  assert.equal(await picker.locator('[data-testid="claude-import-submit"]').isDisabled(), false);

  const wideBox = await picker.evaluate(el => ({
    scrollW: el.scrollWidth,
    clientW: el.clientWidth,
    rect: el.getBoundingClientRect().toJSON()
  }));
  assert(wideBox.scrollW <= wideBox.clientW + 1, `1280px picker zero horizontal overflow: ${JSON.stringify(wideBox)}`);
  assert(wideBox.rect.left >= 0 && wideBox.rect.right <= 1281, `1280px picker fits viewport width: ${JSON.stringify(wideBox.rect)}`);
  assert(wideBox.rect.top >= 0 && wideBox.rect.bottom <= 801, `1280px picker fits viewport height: ${JSON.stringify(wideBox.rect)}`);

  if (shots) {
    // Wait for button enabled transition (background-color/color) to finish before capture.
    await picker.locator('[data-testid="claude-import-submit"]').evaluate(el =>
      Promise.all(el.getAnimations().map(a => a.finished.catch(() => {})))
    );
    await page.screenshot({ path: out('list-preview-prod.png') });
  }

  // 4. Debounced search query -> filtered rows + match count + q param.
  const searchIn = picker.locator('[data-testid="claude-import-search"]');
  await searchIn.fill('Rig Studio');
  await page.waitForFunction(() => document.querySelectorAll('[data-testid="claude-import-row"]').length === 2);
  assert.equal(sessionReqs.at(-1).q, 'Rig Studio');
  assert.equal(sessionReqs.at(-1).page, '1');
  assert.equal(sessionReqs.at(-1).page_size, '8');
  assert.match(await picker.locator('[data-testid="claude-import-match-count"]').textContent(), /2/);

  // 5. Reopen fresh for zero-match empty state + manual fallback (submit starts disabled).
  await picker.locator('[data-testid="claude-import-close"]').click();
  await scrim.waitFor({ state: 'hidden' });
  await nsModal.locator('[data-testid="ns-claude-import-btn"]').click();
  await scrim.waitFor({ state: 'visible' });
  await page.waitForFunction(() => document.querySelectorAll('[data-testid="claude-import-row"]').length === 8);

  await searchIn.fill('no-such-session-zzz');
  await picker.locator('[data-testid="claude-import-empty"]').waitFor({ state: 'visible' });
  const manualPanel = picker.locator('[data-testid="claude-import-manual-panel"]');
  await manualPanel.waitFor({ state: 'visible' });
  assert.equal(await picker.locator('[data-testid="claude-import-submit"]').isDisabled(), true);

  if (shots) {
    await page.screenshot({ path: out('empty-manual-prod.png') });
  }

  // Toggle manual panel closed and re-open it.
  await picker.locator('[data-testid="claude-import-manual-toggle"]').click();
  await manualPanel.waitFor({ state: 'hidden' });
  await picker.locator('[data-testid="claude-import-manual-toggle"]').click();
  await manualPanel.waitFor({ state: 'visible' });

  // Invalid manual input shows inline error and keeps submit disabled.
  const manualIn = picker.locator('[data-testid="claude-import-manual-input"]');
  await manualIn.fill('./not-absolute.txt');
  await picker.locator('[data-testid="claude-import-manual-apply"]').click();
  await picker.locator('[data-testid="claude-import-manual-error"]').waitFor({ state: 'visible' });
  assert.equal(await picker.locator('[data-testid="claude-import-submit"]').isDisabled(), true);

  // Valid manual path enables submit and loads preview.
  const previewBeforeManual = previewReqs.length;
  await manualIn.fill('/tmp/manual-import-demo.jsonl');
  await picker.locator('[data-testid="claude-import-manual-apply"]').click();
  await picker.locator('[data-testid="claude-import-manual-active"]').waitFor({ state: 'visible' });
  assert.match(await picker.locator('[data-testid="claude-import-manual-active"]').textContent(), /\/tmp\/manual-import-demo\.jsonl/);
  await picker.locator('[data-testid="claude-import-preview-turns"]').waitFor({ state: 'visible' });
  assert.equal(previewReqs.length, previewBeforeManual + 1, 'manual apply triggers preview fetch');
  assert.equal(previewReqs.at(-1).path, '/tmp/manual-import-demo.jsonl');
  assert.equal(await picker.locator('[data-testid="claude-import-submit"]').isDisabled(), false);

  // 6. Submit -> assert POST payload (source + 15-field launch) -> 4-step poll -> done -> open session.
  await picker.locator('[data-testid="claude-import-submit"]').click();
  await picker.locator('[data-testid="claude-import-progress-view"]').waitFor({ state: 'visible' });

  assert.equal(jobPosts.length, 1, 'POST /api/claude-import/jobs fired once');
  assert.deepEqual(jobPosts[0].source, {
    file_path: '/tmp/manual-import-demo.jsonl',
    session_id: ''
  });
  const launch = jobPosts[0].launch;
  assert.deepEqual(Object.keys(launch).sort(), EXPECTED_LAUNCH_KEYS, 'launch has exact 15 fields');
  assert.match(launch.root, /devenv$/);
  assert.equal(launch.harness, 'codex');
  assert.equal(launch.model, 'gpt-5.4');
  assert.equal(launch.effort, 'high');
  assert.equal(launch.label, '이어받기 E2E');
  assert.equal(launch.permission_level, 'workdir-write');
  assert.equal(launch.permission_full_ack, false);
  assert.equal(launch.approval_strategy, '');
  assert.equal(launch.permission_mode, '');
  assert.equal(launch.isolation, true);
  assert.equal(launch.whiteboard_first, true);
  assert.equal(launch.conversation_history, true);
  assert.equal(launch.dashboard_control, false);
  assert.equal(launch.tier_bundle, '');

  // Step 1 active initially (preprocess).
  await waitForStepState(page, 'preprocess', 'active');
  await waitForStepState(page, 'summarize', 'pending');

  // Poll 1 advances to step 2 (summarize active).
  await waitForStepState(page, 'preprocess', 'done');
  await waitForStepState(page, 'summarize', 'active');
  await waitForStepState(page, 'create_session', 'pending');
  if (shots) {
    await page.screenshot({ path: out('progress-prod.png') });
  }

  // Release Poll 2 -> create_session active (cancel button disabled during commit).
  allowJob1CreateSession.release();
  await waitForStepState(page, 'summarize', 'done');
  await waitForStepState(page, 'create_session', 'active');
  assert.equal(await picker.locator('[data-testid="claude-import-job-cancel"]').isDisabled(), true, 'cancel disabled during create_session');

  // Release Poll 3 -> done view with summary + snapshot path.
  allowJob1Done.release();
  await picker.locator('[data-testid="claude-import-done-view"]').waitFor({ state: 'visible' });
  const summaryText = await picker.locator('[data-testid="claude-import-summary"]').textContent();
  assert.match(summaryText, /모델 목록이 초기화되는 버그/);
  assert.match(summaryText, /회귀 테스트 2건 추가 완료/);
  const snapText = await picker.locator('[data-testid="claude-import-snapshots"]').textContent();
  assert.match(snapText, /imported-claude-transcript\.001\.jsonl/);

  if (shots) {
    await page.screenshot({ path: out('done-prod.png') });
  }

  // Click Open session -> assert navigation to session_url + whiteboardFirst seeding.
  await Promise.all([
    page.waitForURL('**/s/imported-sess-1'),
    picker.locator('[data-testid="claude-import-open-session-btn"]').click()
  ]);
  assert.equal(navigatedUrl, '/s/imported-sess-1');
  const wbSeed = await page.evaluate(() => localStorage.getItem('ws.dashboard.whiteboardFirst.imported-sess-1'));
  assert.equal(wbSeed, '1', 'whiteboardFirst.<session_id> seeded on open');

  // 7. Second job: cancel via DELETE -> cancelled/back state -> return to picker.
  await page.goto(base + '/', { waitUntil: 'domcontentloaded' });
  const nsModal2 = await openNewSessionModal(page);
  await nsModal2.locator('[data-testid="ns-claude-import-btn"]').click();
  await scrim.waitFor({ state: 'visible' });
  await page.waitForFunction(() => document.querySelectorAll('[data-testid="claude-import-row"]').length === 8);
  await rows.nth(0).click();
  await picker.locator('[data-testid="claude-import-preview-turns"]').waitFor({ state: 'visible' });

  await picker.locator('[data-testid="claude-import-submit"]').click();
  await picker.locator('[data-testid="claude-import-progress-view"]').waitFor({ state: 'visible' });
  assert.equal(job2Created, true, 'second job POST accepted');
  assert.deepEqual(jobPosts[1].source, {
    file_path: MOCK_SESSIONS[0].file_path,
    session_id: ''
  });

  const cancelJobBtn = picker.locator('[data-testid="claude-import-job-cancel"]');
  await cancelJobBtn.waitFor({ state: 'visible' });
  assert.equal(await cancelJobBtn.isDisabled(), false);
  await cancelJobBtn.click();

  await picker.locator('[data-testid="claude-import-back"]').waitFor({ state: 'visible' });
  await picker.locator('[data-testid="claude-import-job-retry"]').waitFor({ state: 'visible' });
  await picker.locator('[data-testid="claude-import-job-error"]').waitFor({ state: 'visible' });
  assert.deepEqual(jobDeletes, ['imp_job_2'], 'DELETE /api/claude-import/jobs/imp_job_2 sent');
  assert.equal(await cancelJobBtn.isHidden(), true);

  await picker.locator('[data-testid="claude-import-back"]').click();
  await picker.locator('[data-testid="claude-import-picker-view"]').waitFor({ state: 'visible' });

  // 8. Narrow breakpoint (480x800): list + preview stack cleanly with zero horizontal overflow.
  await page.setViewportSize({ width: 480, height: 800 });
  await page.waitForFunction(() => {
    const list = document.querySelector('.ci-list-col')?.getBoundingClientRect();
    const prev = document.querySelector('.ci-preview-col')?.getBoundingClientRect();
    return Boolean(list && prev && prev.top >= list.bottom - 1);
  });
  const narrowBox = await picker.evaluate(el => ({
    scrollW: el.scrollWidth,
    clientW: el.clientWidth,
    rect: el.getBoundingClientRect().toJSON()
  }));
  assert(narrowBox.scrollW <= narrowBox.clientW + 1, `480px picker zero horizontal overflow: ${JSON.stringify(narrowBox)}`);
  if (shots) {
    await page.screenshot({ path: out('list-preview-480-prod.png') });
  }

  assert.deepEqual(errors, [], 'zero uncaught page errors');
  await context.close();
}

async function captureMockupScreenshots(browser) {
  const context = await browser.newContext({
    viewport: { width: 1280, height: 800 },
    colorScheme: 'dark',
    locale: 'ko-KR'
  });
  const page = await context.newPage();
  await page.goto(pathToFileURL(mockupPath).href, { waitUntil: 'domcontentloaded' });

  // ns-foot: area around #openPicker in the New Session modal footer well.
  await page.locator('#openPicker').waitFor({ state: 'visible' });
  await page.locator('.ns .adv').screenshot({ path: out('ns-foot-mock.png') });

  // list-preview (1280x800) + narrow (480x800).
  await page.locator('#openPicker').click();
  await page.locator('.rowc').first().waitFor({ state: 'visible' });
  await page.locator('.rowc').first().click();
  await page.locator('#prev .turn').first().waitFor({ state: 'visible' });
  await page.screenshot({ path: out('list-preview-mock.png') });

  await page.setViewportSize({ width: 480, height: 800 });
  await page.waitForFunction(() => window.innerWidth === 480);
  await page.locator('#prev .turn').first().waitFor({ state: 'visible' });
  await page.screenshot({ path: out('list-preview-480-mock.png') });
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.waitForFunction(() => window.innerWidth === 1280);

  // empty-manual: variant E with manual panel opened.
  await page.locator('#variantSeg button[data-v="E"]').click();
  await page.locator('.empty').waitFor({ state: 'visible' });
  await page.locator('#openMan').click();
  await page.locator('#manual:not([hidden])').waitFor({ state: 'visible' });
  await page.screenshot({ path: out('empty-manual-mock.png') });

  // progress & done: variant A -> close manual if open -> pick row 0 -> submit -> wait for step 2 active -> wait for #fin.
  await page.locator('#variantSeg button[data-v="A"]').click();
  if (await page.locator('#manual').isVisible()) {
    await page.locator('#manToggle').click();
    await page.locator('#manual').waitFor({ state: 'hidden' });
  }
  await page.locator('.rowc').first().waitFor({ state: 'visible' });
  await page.locator('.rowc').first().click();
  await page.locator('#go:not([disabled])').waitFor({ state: 'visible' });
  await page.locator('#go').click();
  await page.waitForFunction(() => {
    const steps = document.querySelectorAll('#pkRun .st');
    return steps.length >= 4 && steps[1].classList.contains('act');
  });
  await page.screenshot({ path: out('progress-mock.png') });

  await page.locator('#fin').waitFor({ state: 'visible' });
  await page.screenshot({ path: out('done-mock.png') });

  await context.close();
}

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    await runProductionE2E(browser);
    if (shots && mockupPath) {
      await captureMockupScreenshots(browser);
    }
    console.log('claude-import picker browser QA passed');
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exit(1);
});
