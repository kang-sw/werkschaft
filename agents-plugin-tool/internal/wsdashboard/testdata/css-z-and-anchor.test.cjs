// Static guard for the canonical CSS --z-* stacking ladder, var(--z-*, N) fallback parity,
// and overflow-anchor: none invariants on pinned live-scroll containers.
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const assert = require('node:assert/strict');

const DASHBOARD_DIR = path.resolve(__dirname, '../assets');
const WHITEBOARD_DIR = path.resolve(__dirname, '../../wswhiteboard/assets');
const REMOTE_CHAT_STYLES = path.resolve(__dirname, '../../../frontend/src/remote-chat/ui-styles.ts');
const SHELL_CSS = 'wsdashboard/dashboard-shell.css';

const CANONICAL_Z_ORDER = [
  '--z-cards',
  '--z-panels',
  '--z-overview',
  '--z-popovers',
  '--z-modal',
  '--z-selection',
];

const REQUIRED_ANCHOR_NONE = [
  { file: 'wswhiteboard/page-stream.css', selector: '.wb-history' },
  { file: 'wsdashboard/dashboard-board-controls.css', selector: '.dgrid:is(.live, .history, .worktree) > #bcol[data-board-free]' },
  { file: 'wsdashboard/dashboard-gallery.css', selector: '.gal-pbody' },
  { file: 'wsdashboard/dashboard-layout-explorer.css', selector: ':root[data-mode="board"]' },
  { file: 'wsdashboard/dashboard-layout.css', selector: '.dgrid.history > .convo' },
  { file: 'wsdashboard/dashboard-layout.css', selector: '.dgrid .convo-shell > .convo' },
  { file: 'wsdashboard/dashboard-overview.css', selector: '.overview-preview-stage > section.topic[data-topic]' },
  { file: 'wsdashboard/dashboard-rail.css', selector: '.rhist-ft, .rhist-gap' },
  { file: 'wsdashboard/dashboard-tasks-processes.css', selector: '.tasks-process-scroll' },
];

const ALLOWED_ANCHOR_AUTO = [
  { file: 'wsdashboard/dashboard-layout.css', selector: '.dgrid.worktree > .bcol' },
  { file: 'wsdashboard/dashboard-layout.css', selector: '.dgrid.history > .bcol' },
  { file: 'wsdashboard/dashboard-layout.css', selector: '.dgrid.live > .bcol' },
  { file: 'wsdashboard/dashboard-rail.css', selector: '.rhist-list' },
  { file: 'frontend/src/remote-chat/ui-styles.ts', selector: '.rc-messages' },
];

function stripComments(css) {
  return css.replace(/\/\*[\s\S]*?\*\//g, '');
}

function normalizeSelector(sel) {
  return sel.trim().replace(/\s+/g, ' ');
}

function normalizeAnchorValue(raw) {
  return raw.trim().replace(/\s*!important\s*$/i, '').trim().toLowerCase();
}

function parseRules(css) {
  const src = stripComments(css);
  const out = [];
  for (const m of src.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    out.push({ selector: normalizeSelector(m[1]), body: m[2] });
  }
  return out;
}

function parseZLadder(css) {
  const ladder = {};
  const errors = [];
  const src = stripComments(css);
  for (const m of src.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const selector = normalizeSelector(m[1]);
    if (selector !== ':root') continue;
    for (const d of m[2].matchAll(/(--z-[a-zA-Z0-9_-]+)\s*:\s*([^;\n}]+)/g)) {
      const name = d[1];
      const rawVal = d[2].trim();
      if (!/^-?\d+$/.test(rawVal)) {
        errors.push(`non-integer ${name}: ${rawVal}`);
        continue;
      }
      const val = Number(rawVal);
      if (Object.hasOwn(ladder, name) && ladder[name] !== val) {
        errors.push(`conflicting ${name} definitions: ${ladder[name]} vs ${val}`);
        continue;
      }
      ladder[name] = val;
    }
  }
  return { ladder, errors };
}

function validateZLadder(css, expectedOrder = CANONICAL_Z_ORDER) {
  const { ladder, errors } = parseZLadder(css);
  const problems = [...errors];
  for (const name of expectedOrder) {
    if (!Object.hasOwn(ladder, name)) {
      problems.push(`missing canonical token ${name}`);
    }
  }
  for (let i = 1; i < expectedOrder.length; i++) {
    const prev = expectedOrder[i - 1];
    const curr = expectedOrder[i];
    if (Object.hasOwn(ladder, prev) && Object.hasOwn(ladder, curr) && !(ladder[prev] < ladder[curr])) {
      problems.push(`non-monotonic order: ${prev} (${ladder[prev]}) must be < ${curr} (${ladder[curr]})`);
    }
  }
  return { ladder, problems };
}

function validateZUsage(entries, ladder, canonicalFile = SHELL_CSS) {
  const problems = [];
  for (const { file, css } of entries) {
    const src = stripComments(css);
    for (const d of src.matchAll(/(--z-[a-zA-Z0-9_-]+)\s*:\s*([^;\n}]+)/g)) {
      const name = d[1];
      const rawVal = d[2].trim();
      if (file === canonicalFile) continue;
      if (Object.hasOwn(ladder, name) && rawVal !== String(ladder[name])) {
        problems.push(`${file}: redefines canonical ${name} to ${rawVal} (expected ${ladder[name]})`);
      }
    }
    for (const u of src.matchAll(/var\(\s*(--z-[a-zA-Z0-9_-]+)(?:\s*,\s*([^)]*))?\)/g)) {
      const name = u[1];
      const fallback = u[2] !== undefined ? u[2].trim() : null;
      if (!Object.hasOwn(ladder, name)) {
        problems.push(`${file}: unknown token var(${name}${fallback !== null ? `, ${fallback}` : ''})`);
        continue;
      }
      if (fallback !== null && /^[+-]?\d+(?:\.\d+)?$/.test(fallback)) {
        const num = Number(fallback);
        if (num !== ladder[name]) {
          problems.push(`${file}: fallback mismatch var(${name}, ${fallback}) (expected ${ladder[name]})`);
        }
      }
    }
  }
  return problems;
}

function collectOverflowAnchorDecls(entries) {
  const decls = [];
  for (const { file, css } of entries) {
    for (const rule of parseRules(css)) {
      for (const m of rule.body.matchAll(/overflow-anchor\s*:\s*([^;\n}]+)/gi)) {
        decls.push({
          file,
          selector: rule.selector,
          value: normalizeAnchorValue(m[1]),
          raw: m[1].trim(),
        });
      }
    }
  }
  return decls;
}

function validateOverflowAnchor(entries, {
  requiredNone = REQUIRED_ANCHOR_NONE,
  allowedAuto = ALLOWED_ANCHOR_AUTO,
  requireAllowedPresent = true,
} = {}) {
  const decls = collectOverflowAnchorDecls(entries);
  const problems = [];
  const requiredSelectors = new Set(requiredNone.map(r => r.selector));
  const allowedKeys = new Set(allowedAuto.map(a => `${a.file}::${a.selector}`));

  for (const req of requiredNone) {
    const hasNone = decls.some(
      d => d.file === req.file && d.selector === req.selector && d.value === 'none'
    );
    if (!hasNone) {
      problems.push(`${req.file}: missing overflow-anchor: none on ${req.selector}`);
    }
  }

  for (const d of decls) {
    if (d.value !== 'auto') continue;
    if (requiredSelectors.has(d.selector)) {
      problems.push(`${d.file}: pinned live-scroll container ${d.selector} overrides overflow-anchor to ${d.raw}`);
      continue;
    }
    if (!allowedKeys.has(`${d.file}::${d.selector}`)) {
      problems.push(`${d.file}: unlisted overflow-anchor: ${d.raw} on ${d.selector}`);
    }
  }

  if (requireAllowedPresent) {
    for (const allowed of allowedAuto) {
      const present = decls.some(
        d => d.file === allowed.file && d.selector === allowed.selector && d.value === 'auto'
      );
      if (!present) {
        problems.push(`${allowed.file}: stale ALLOWED_ANCHOR_AUTO entry for ${allowed.selector}`);
      }
    }
  }

  return problems;
}

function extractTemplateCss(tsSource) {
  const chunks = [];
  for (const m of tsSource.matchAll(/export\s+const\s+\w+\s*=\s*`([\s\S]*?)`/g)) {
    chunks.push(m[1].replace(/\$\{[^}]*\}/g, ''));
  }
  return chunks.join('\n');
}

function loadCssEntries() {
  const entries = [];
  for (const [label, dir] of [['wsdashboard', DASHBOARD_DIR], ['wswhiteboard', WHITEBOARD_DIR]]) {
    for (const file of fs.readdirSync(dir).filter(f => f.endsWith('.css')).sort()) {
      entries.push({
        file: `${label}/${file}`,
        css: fs.readFileSync(path.join(dir, file), 'utf8'),
      });
    }
  }
  return entries;
}

function loadAnchorEntries() {
  const entries = loadCssEntries();
  entries.push({
    file: 'frontend/src/remote-chat/ui-styles.ts',
    css: extractTemplateCss(fs.readFileSync(REMOTE_CHAT_STYLES, 'utf8')),
  });
  return entries;
}

test('canonical --z-* ladder in dashboard-shell.css is complete and monotonic', () => {
  const shellCss = fs.readFileSync(path.join(DASHBOARD_DIR, 'dashboard-shell.css'), 'utf8');
  const { ladder, problems } = validateZLadder(shellCss);
  assert.deepEqual(problems, []);
  assert.deepEqual(ladder, {
    '--z-cards': 1,
    '--z-panels': 40,
    '--z-overview': 50,
    '--z-popovers': 60,
    '--z-modal': 70,
    '--z-selection': 75,
  });
});

test('all dashboard and whiteboard CSS --z-* usages and redefinitions match the canonical ladder', () => {
  const shellCss = fs.readFileSync(path.join(DASHBOARD_DIR, 'dashboard-shell.css'), 'utf8');
  const { ladder, problems: ladderProblems } = validateZLadder(shellCss);
  assert.deepEqual(ladderProblems, []);
  const problems = validateZUsage(loadCssEntries(), ladder);
  assert.deepEqual(problems, []);
});

test('pinned live-scroll containers preserve overflow-anchor: none and auto overrides stay explicitly allowlisted', () => {
  const problems = validateOverflowAnchor(loadAnchorEntries());
  assert.deepEqual(problems, []);
});

test('synthetic validator cases catch ladder drift, fallback mismatch, unknown tokens, and overflow-anchor regressions', () => {
  // Out-of-order ladder fails.
  const badLadder = validateZLadder(
    ':root { --z-cards: 1; --z-panels: 60; --z-overview: 50; --z-popovers: 40; --z-modal: 70; --z-selection: 75; }'
  );
  assert.ok(badLadder.problems.some(p => p.includes('non-monotonic order')));

  // Missing canonical token fails.
  const missingToken = validateZLadder(
    ':root { --z-cards: 1; --z-panels: 40; --z-overview: 50; --z-popovers: 60; --z-modal: 70; }'
  );
  assert.ok(missingToken.problems.some(p => p.includes('--z-selection')));

  const goodLadder = {
    '--z-cards': 1,
    '--z-panels': 40,
    '--z-overview': 50,
    '--z-popovers': 60,
    '--z-modal': 70,
    '--z-selection': 75,
  };

  // Fallback mismatch fails (e.g. var(--z-modal, 200)).
  const badFallback = validateZUsage(
    [{ file: 'wsdashboard/example.css', css: '.m { z-index: var(--z-modal, 200); }' }],
    goodLadder
  );
  assert.equal(badFallback.length, 1);
  assert.match(badFallback[0], /fallback mismatch var\(--z-modal, 200\) \(expected 70\)/);

  // Unknown --z-* token fails.
  const unknownToken = validateZUsage(
    [{ file: 'wsdashboard/example.css', css: '.m { z-index: var(--z-bogus, 10); }' }],
    goodLadder
  );
  assert.equal(unknownToken.length, 1);
  assert.match(unknownToken[0], /unknown token var\(--z-bogus, 10\)/);

  // Redefining a canonical token to a different value outside dashboard-shell.css fails; same value passes.
  const redefBad = validateZUsage(
    [{ file: 'wsdashboard/example.css', css: ':root { --z-modal: 200; }' }],
    goodLadder
  );
  assert.equal(redefBad.length, 1);
  assert.match(redefBad[0], /redefines canonical --z-modal to 200 \(expected 70\)/);
  assert.deepEqual(
    validateZUsage(
      [{ file: 'wsdashboard/rig-studio.css', css: ':root { --z-popovers: 60; }' }],
      goodLadder
    ),
    []
  );

  // Missing overflow-anchor: none on a pinned live-scroll container fails.
  const missingNone = validateOverflowAnchor(
    [{ file: 'wswhiteboard/page-stream.css', css: '.wb-history { position: relative; }' }],
    {
      requiredNone: [{ file: 'wswhiteboard/page-stream.css', selector: '.wb-history' }],
      allowedAuto: [],
    }
  );
  assert.equal(missingNone.length, 1);
  assert.match(missingNone[0], /missing overflow-anchor: none on \.wb-history/);

  // Overriding a pinned live-scroll container to overflow-anchor: auto fails (including !important).
  const autoOverride = validateOverflowAnchor(
    [
      { file: 'wswhiteboard/page-stream.css', css: '.wb-history { overflow-anchor: none; }' },
      { file: 'wsdashboard/override.css', css: '.wb-history { overflow-anchor: auto !important; }' },
    ],
    {
      requiredNone: [{ file: 'wswhiteboard/page-stream.css', selector: '.wb-history' }],
      allowedAuto: [],
    }
  );
  assert.equal(autoOverride.length, 1);
  assert.match(autoOverride[0], /overrides overflow-anchor to auto !important/);

  // Unlisted overflow-anchor: auto on an unknown selector fails.
  const unlistedAuto = validateOverflowAnchor(
    [{ file: 'wsdashboard/unknown.css', css: '.new-scroller { overflow-anchor: auto; }' }],
    { requiredNone: [], allowedAuto: [] }
  );
  assert.equal(unlistedAuto.length, 1);
  assert.match(unlistedAuto[0], /unlisted overflow-anchor: auto on \.new-scroller/);

  // Intentional overflow-anchor: auto containers pass cleanly.
  const intentionalAuto = validateOverflowAnchor(
    [
      {
        file: 'wsdashboard/dashboard-layout.css',
        css: '.dgrid.live > .bcol { overflow-anchor: auto; }',
      },
      {
        file: 'wsdashboard/dashboard-rail.css',
        css: '.rhist-list { overflow-anchor: auto; }',
      },
      {
        file: 'frontend/src/remote-chat/ui-styles.ts',
        css: '.rc-messages { overflow-anchor: auto; }',
      },
    ],
    {
      requiredNone: [],
      allowedAuto: [
        { file: 'wsdashboard/dashboard-layout.css', selector: '.dgrid.live > .bcol' },
        { file: 'wsdashboard/dashboard-rail.css', selector: '.rhist-list' },
        { file: 'frontend/src/remote-chat/ui-styles.ts', selector: '.rc-messages' },
      ],
    }
  );
  assert.deepEqual(intentionalAuto, []);
});

module.exports = {
  CANONICAL_Z_ORDER,
  REQUIRED_ANCHOR_NONE,
  ALLOWED_ANCHOR_AUTO,
  parseZLadder,
  validateZLadder,
  validateZUsage,
  collectOverflowAnchorDecls,
  validateOverflowAnchor,
};
