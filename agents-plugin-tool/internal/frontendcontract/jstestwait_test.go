package frontendcontract_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	fc "github.com/kang-sw/devenv/internal/frontendcontract"
)

func moduleRoot() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if ok && filepath.IsAbs(file) {
		dir := filepath.Clean(filepath.Join(filepath.Dir(file), "../.."))
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("module root not found")
		}
		dir = parent
	}
}

type repoScanResult struct {
	scan    fc.JSTestwaitScan
	elapsed time.Duration
}

var repoJSTestwaitScan = sync.OnceValues(func() (repoScanResult, error) {
	start := time.Now()
	r, err := moduleRoot()
	if err != nil {
		return repoScanResult{}, err
	}
	inputs, err := fc.DiscoverJSTestwaitSources(r)
	if err != nil {
		return repoScanResult{}, err
	}
	scan := fc.ScanJSTestwait(inputs)
	return repoScanResult{scan: scan, elapsed: time.Since(start)}, nil
})

func TestJSTestwaitRatchet(t *testing.T) {
	res, err := repoJSTestwaitScan()
	if err != nil {
		t.Fatal(err)
	}
	scan, elapsed := res.scan, res.elapsed
	baselinePath := filepath.Join(root(t), "internal/frontendcontract/testdata/jstestwait-baseline.tsv")
	f, err := os.Open(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	baseline, err := fc.ReadJSTestwaitBaseline(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range fc.CheckJSTestwaitRatchet(scan, baseline) {
		t.Error(failure)
	}
	t.Logf("scanned %d files (%d units) in %s; %d guarded sites; %d frozen baseline rows", scan.Files, scan.Snippets, elapsed, len(scan.Sites), len(baseline))
}

// Run with -v to inspect all guarded sites across the JS/TS/Playwright surface.
func TestJSTestwaitInventory(t *testing.T) {
	res, err := repoJSTestwaitScan()
	if err != nil {
		t.Fatal(err)
	}
	scan, elapsed := res.scan, res.elapsed
	for _, scanErr := range scan.Errors {
		t.Error(scanErr)
	}
	t.Logf("inventory: %d files (%d units) in %s; %d sites", scan.Files, scan.Snippets, elapsed, len(scan.Sites))
	if !testing.Verbose() {
		return
	}
	for _, site := range scan.Sites {
		data, err := json.Marshal(site)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("jstestwait-site %s", data)
	}
}

func TestJSTestwaitRejectedViolations(t *testing.T) {
	cases := []struct {
		name     string
		path     string
		body     string
		wantRule string
		wantErr  string
	}{
		{
			name:     "playwright setDefaultTimeout literal",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "page.setDefaultTimeout(10000);\n",
			wantRule: fc.JSTestwaitRuleSetDefaultTimeout,
		},
		{
			name:     "playwright setDefaultNavigationTimeout literal",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "page.setDefaultNavigationTimeout(15000);\n",
			wantRule: fc.JSTestwaitRuleSetDefaultTimeout,
		},
		{
			name:     "playwright setDefaultTimeout bracket property",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "page['setDefaultTimeout'](10000);\n",
			wantRule: fc.JSTestwaitRuleSetDefaultTimeout,
		},
		{
			name:     "playwright setDefaultTimeout local numeric const evasion",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "const T = 5000;\npage.setDefaultTimeout(T);\n",
			wantRule: fc.JSTestwaitRuleSetDefaultTimeout,
		},
		{
			name:     "playwright setDefaultTimeout CI ternary evasion",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "const budget = process.env.CI ? 45000 : 15000;\nctx.setDefaultTimeout(budget);\n",
			wantRule: fc.JSTestwaitRuleSetDefaultTimeout,
		},
		{
			name:     "playwright setDefaultTimeout arithmetic on waitBudgetMs",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "page.setDefaultTimeout(waitBudgetMs() / 2);\n",
			wantRule: fc.JSTestwaitRuleSetDefaultTimeout,
		},
		{
			name:     "playwright setDefaultTimeout reassigned let binding",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "let budget = waitBudgetMs();\nbudget = 5000;\npage.setDefaultTimeout(budget);\n",
			wantRule: fc.JSTestwaitRuleSetDefaultTimeout,
		},
		{
			name:     "node:test CJS literal timeout",
			path:     "desktop/test/sample.test.cjs",
			body:     "const test = require('node:test');\ntest('x', { timeout: 5000 }, () => {});\n",
			wantRule: fc.JSTestwaitRuleNodeTestTimeout,
		},
		{
			name:     "node:test ESM TS default import literal timeout",
			path:     "frontend/src/sample.test.ts",
			body:     "import test from 'node:test';\ntest('x', { timeout: 5000 }, async () => {});\n",
			wantRule: fc.JSTestwaitRuleNodeTestTimeout,
		},
		{
			name:     "node:test ESM TS named import describe.skip literal timeout",
			path:     "frontend/src/sample.test.ts",
			body:     "import { describe } from 'node:test';\ndescribe.skip('x', { timeout: 15000 }, () => {});\n",
			wantRule: fc.JSTestwaitRuleNodeTestTimeout,
		},
		{
			name:     "node:test subtest t.test literal timeout",
			path:     "frontend/src/sample.test.ts",
			body:     "import test from 'node:test';\ntest('outer', async (t) => { await t.test('inner', { timeout: 5000 }, () => {}); });\n",
			wantRule: fc.JSTestwaitRuleNodeTestTimeout,
		},
		{
			name:     "node:test local opts variable with const timeout",
			path:     "frontend/src/sample.test.ts",
			body:     "import { test } from 'node:test';\nconst T = 5000;\nconst opts = { timeout: T };\ntest('x', opts, () => {});\n",
			wantRule: fc.JSTestwaitRuleNodeTestTimeout,
		},
		{
			name:     "node:test CI ternary timeout",
			path:     "desktop/test/sample.test.cjs",
			body:     "const test = require('node:test');\ntest('x', { timeout: process.env.CI ? 30000 : 10000 }, () => {});\n",
			wantRule: fc.JSTestwaitRuleNodeTestTimeout,
		},
		{
			name:     "child_process spawnSync literal timeout",
			path:     "desktop/test/sample.test.cjs",
			body:     "const { spawnSync } = require('node:child_process');\nspawnSync('node', ['-v'], { timeout: 60000 });\n",
			wantRule: fc.JSTestwaitRuleChildProcessTimeout,
		},
		{
			name:     "child_process ESM execFile literal timeout",
			path:     "frontend/src/sample.test.ts",
			body:     "import { execFile } from 'node:child_process';\nexecFile('node', ['-v'], { timeout: 120000 }, () => {});\n",
			wantRule: fc.JSTestwaitRuleChildProcessTimeout,
		},
		{
			name:     "child_process default-param spawn = spawnSync",
			path:     "desktop/scripts/smoke-sample.cjs",
			body:     "const { spawnSync } = require('node:child_process');\nfunction run(exe, spawn = spawnSync) { return spawn(exe, [], { timeout: 60_000 }); }\n",
			wantRule: fc.JSTestwaitRuleChildProcessTimeout,
		},
		{
			name:     "playwright waitForSelector literal timeout",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "async function f(page) { await page.waitForSelector('#ok', { timeout: 8000 }); }\n",
			wantRule: fc.JSTestwaitRulePlaywrightTimeout,
		},
		{
			name:     "playwright click shorthand timeout variable",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "async function f(page) { const timeout = 5000; await page.click('#ok', { timeout }); }\n",
			wantRule: fc.JSTestwaitRulePlaywrightTimeout,
		},
		{
			name:     "playwright expect.toBeVisible literal timeout",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "async function f(page) { await expect(page.locator('#ok')).not.toBeVisible({ timeout: 5000 }); }\n",
			wantRule: fc.JSTestwaitRulePlaywrightTimeout,
		},
		{
			name:     "playwright expect.poll literal timeout",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "async function f() { await expect.poll(() => 1, { timeout: 5000 }).toBe(1); }\n",
			wantRule: fc.JSTestwaitRulePlaywrightTimeout,
		},
		{
			name:     "playwright APIRequestContext request.get literal timeout",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "async function f(page) { await page.request.get('/health', { timeout: 5000 }); }\n",
			wantRule: fc.JSTestwaitRulePlaywrightTimeout,
		},
		{
			name:     "bare waitForTimeout",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "async function f(page) { await page.waitForTimeout(100); }\n",
			wantRule: fc.JSTestwaitRuleWaitForTimeout,
		},
		{
			name:     "waitForTimeout rejects shortTimeoutMs",
			path:     "internal/wsdashboard/testdata/sample.browser.cjs",
			body:     "async function f(page) { await page.waitForTimeout(shortTimeoutMs(100)); }\n",
			wantRule: fc.JSTestwaitRuleWaitForTimeout,
		},
		{
			name:    "waitForTimeout with allow-negative on raw numeric literal rejected",
			path:    "internal/wsdashboard/testdata/sample.browser.cjs",
			body:    "async function f(page) {\n  await page.waitForTimeout(150); // testwait:allow-negative raw literal rejected\n}\n",
			wantErr: "testwait:allow-negative requires a named constant, not a numeric literal",
		},
		{
			name:     "non-zero setTimeout",
			path:     "frontend/src/sample.test.ts",
			body:     "async function f() { await new Promise(r => setTimeout(r, 50)); }\n",
			wantRule: fc.JSTestwaitRuleSetTimeout,
		},
		{
			name:     "timers/promises ESM setTimeout non-zero",
			path:     "frontend/src/sample.test.ts",
			body:     "import { setTimeout } from 'node:timers/promises';\nasync function f() { await setTimeout(50); }\n",
			wantRule: fc.JSTestwaitRuleSetTimeout,
		},
		{
			name:     "globalThis.setTimeout non-zero",
			path:     "desktop/test/sample.test.cjs",
			body:     "globalThis.setTimeout(() => {}, 25);\n",
			wantRule: fc.JSTestwaitRuleSetTimeout,
		},
		{
			name:     "setTimeout rejects waitBudgetMs",
			path:     "desktop/test/sample.test.cjs",
			body:     "setTimeout(() => {}, waitBudgetMs());\n",
			wantRule: fc.JSTestwaitRuleSetTimeout,
		},
		{
			name:    "setTimeout with allow-negative on raw numeric literal rejected",
			path:    "frontend/src/sample.test.ts",
			body:    "async function f() {\n  // testwait:allow-negative raw literal rejected\n  await new Promise(r => setTimeout(r, 50));\n}\n",
			wantErr: "testwait:allow-negative requires a named constant, not a numeric literal",
		},
		{
			name:    "empty allow-negative marker reason",
			path:    "frontend/src/sample.test.ts",
			body:    "const SETTLE_MS = 50;\n// testwait:allow-negative\nsetTimeout(() => {}, SETTLE_MS);\n",
			wantErr: "empty testwait:allow-negative reason",
		},
		{
			name:    "empty allow marker reason",
			path:    "desktop/test/sample.test.cjs",
			body:    "// testwait:allow   \nsetTimeout(() => {}, 20);\n",
			wantErr: "empty testwait:allow reason",
		},
		{
			name:    "unused allow-negative marker",
			path:    "frontend/src/sample.test.ts",
			body:    "// testwait:allow-negative stale comment with no timer\nconst x = 1;\n",
			wantErr: "unused testwait:allow-negative marker",
		},
		{
			name:    "unused allow marker",
			path:    "desktop/test/sample.test.cjs",
			body:    "// testwait:allow stale comment on zero yield\nsetTimeout(() => {}, 0);\n",
			wantErr: "unused testwait:allow marker",
		},
		{
			name:    "allow-negative applied to non-sleep rule rejected",
			path:    "internal/wsdashboard/testdata/sample.browser.cjs",
			body:    "// testwait:allow-negative wrong rule\npage.setDefaultTimeout(5000);\n",
			wantErr: "testwait:allow-negative is only valid on wait-for-timeout or set-timeout",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scan := fc.ScanJSTestwait([]fc.JSTestwaitInput{{Path: tc.path, Body: tc.body}})
			if tc.wantErr != "" {
				found := false
				for _, e := range scan.Errors {
					if strings.Contains(e, tc.wantErr) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected scan error containing %q; got errors=%v sites=%+v", tc.wantErr, scan.Errors, scan.Sites)
				}
				return
			}
			if len(scan.Errors) > 0 {
				t.Fatalf("unexpected scan errors: %v", scan.Errors)
			}
			matched := false
			for _, site := range scan.Sites {
				if site.Kind == "violation" && site.Rule == tc.wantRule {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("expected violation for rule %q; got sites=%+v", tc.wantRule, scan.Sites)
			}
		})
	}
}

func TestJSTestwaitValidPatterns(t *testing.T) {
	cases := []struct {
		name string
		path string
		body string
	}{
		{
			name: "omitted defaults across playwright, node:test, child_process",
			path: "frontend/src/ok.test.ts",
			body: `
import test from 'node:test';
import { spawnSync } from 'node:child_process';
test('ok', async () => {
  spawnSync('node', ['-v'], { encoding: 'utf8' });
  await page.waitForSelector('#ready');
  await page.click('#go');
  await expect(page.locator('#done')).toBeVisible();
});
`,
		},
		{
			name: "ESM TS waitBudgetMs, suiteBudgetMs, shortTimeoutMs, local alias, applyDefaultTimeouts",
			path: "frontend/src/sanctioned.test.ts",
			body: `
import test from 'node:test';
import { execFile } from 'node:child_process';
import { waitBudgetMs, suiteBudgetMs, shortTimeoutMs, applyDefaultTimeouts } from '../../internal/wstestutil/js/testwait.mjs';

const budget: number = waitBudgetMs();
const aliasBudget = budget;
const suite = suiteBudgetMs();
const shortMs = shortTimeoutMs(500);

applyDefaultTimeouts(page);
page.setDefaultTimeout(waitBudgetMs());
page.setDefaultNavigationTimeout(aliasBudget);
test('unit', { timeout: waitBudgetMs() }, async () => {
  execFile('node', ['-v'], { timeout: suite }, () => {});
  await page.waitForSelector('#ok', { timeout: aliasBudget });
  await page.waitForSelector('#undef', { timeout: undefined });
  await page.waitForSelector('#short', { timeout: shortMs });
  setTimeout(() => {}, shortTimeoutMs(50));
  setTimeout(() => {}, shortMs);
});
`,
		},
		{
			name: "CJS waitBudgetMs and suiteBudgetMs with destructuring and member access",
			path: "desktop/test/sanctioned.test.cjs",
			body: `
const test = require('node:test');
const { spawnSync } = require('node:child_process');
const testwait = require('../../internal/wstestutil/js/testwait.cjs');
const { waitBudgetMs, suiteBudgetMs } = testwait;

test('ok', { timeout: testwait.waitBudgetMs() }, () => {
  spawnSync('node', ['-v'], { timeout: suiteBudgetMs() });
  page.setDefaultTimeout(waitBudgetMs());
});
`,
		},
		{
			name: "shared named constant + allow-negative in ESM TS (same line and preceding line, pre-esbuild comment)",
			path: "frontend/src/negative.test.ts",
			body: `
import test from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';

const SETTLE_MS: number = 150;
const TIMINGS = { QUIESCE_MS: 80 } as const;

test('negative quiescence', async () => {
  await page.waitForTimeout(SETTLE_MS); // testwait:allow-negative verify no late DOM mutation
  // testwait:allow-negative verify no late timer callback
  await new Promise<void>((resolve) => setTimeout(resolve, TIMINGS.QUIESCE_MS));
  await delay(SETTLE_MS); // testwait:allow-negative verify promise quiet window
});
`,
		},
		{
			name: "shared named constant + allow-negative and allow in CJS and MJS",
			path: "desktop/test/markers.test.cjs",
			body: `
const SETTLE_MS = 100;
async function check(page) {
  // testwait:allow-negative verify CSS transition stays settled
  await page.waitForTimeout(SETTLE_MS);
  // testwait:allow exercises real event-loop timer preemption in harness test
  await new Promise(resolve => setTimeout(resolve, 20));
}
`,
		},
		{
			name: "allow marker in ESM TS survives esbuild comment stripping",
			path: "frontend/src/timer-fixture.test.ts",
			body: `
import test from 'node:test';
test('timer fixture', async () => {
  // testwait:allow verifies real timer handle cancellation
  await new Promise<void>(resolve => setTimeout(resolve, 20));
});
`,
		},
		{
			name: "zero-delay macrotask yields and omitted delay",
			path: "frontend/src/yields.test.ts",
			body: `
import { setTimeout as delay } from 'node:timers/promises';
async function flush() {
  await new Promise<void>(resolve => setTimeout(resolve, 0));
  await new Promise<void>(resolve => setTimeout(resolve));
  await delay(0);
  await delay();
}
`,
		},
		{
			name: "fake-clock object/class methods, fake-clock receiver calls, and local function setTimeout",
			path: "frontend/src/fake-clock.test.ts",
			body: `
class FakeClock {
  setTimeout(fn: () => void, ms: number) { return ms; }
}
const clock = {
  timers: {
    setTimeout(fn: () => void, ms: number) { return ms; },
  },
  timeout: (fn: () => void, ms: number) => ms,
};
clock.timers.setTimeout(() => {}, 5000);
const fc = new FakeClock();
fc.setTimeout(() => {}, 5000);

function withLocalClock() {
  function setTimeout(fn: () => void, ms: number) { return ms; }
  setTimeout(() => {}, 500);
}
`,
		},
		{
			name: "vm.runInNewContext, vm.runInContext, new vm.Script, and non-Playwright helpers/literals",
			path: "internal/wsdashboard/vm-safe.test.js",
			body: `
const vm = require('node:vm');
const { runInNewContext } = require('node:vm');
vm.runInNewContext('1+1', {}, { timeout: 10000 });
vm.runInContext('1+1', vm.createContext({}), { timeout: 5000 });
runInNewContext('1+1', {}, { timeout: 3000 });
new vm.Script('1+1', { timeout: 5000 });
const i18n = { timeout: 'interrupt timed out' };
waitUntil('cond', () => true, { timeout: 500 });
`,
		},
		{
			name: "comment-like strings, template literals, block comments, and regex literals do not trigger unused marker errors",
			path: "frontend/src/lexer-strings.test.ts",
			body: `
const s1 = "// testwait:allow-negative inside double string";
const s2 = '// testwait:allow inside single string';
const s3 = ` + "`// testwait:allow-negative inside template ${1 + 2} // testwait:allow`" + `;
/* // testwait:allow-negative inside block comment */
const re = /https?:\/\/example\.com\/testwait:allow/;
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scan := fc.ScanJSTestwait([]fc.JSTestwaitInput{{Path: tc.path, Body: tc.body}})
			if len(scan.Errors) > 0 {
				t.Fatalf("unexpected scan errors: %v", scan.Errors)
			}
			for _, site := range scan.Sites {
				if site.Kind == "violation" {
					t.Fatalf("unexpected violation: %s", site.Diagnostic())
				}
			}
		})
	}
}

func TestJSTestwaitGoInlineExtractionAndLineNumbers(t *testing.T) {
	goSrc := `//go:build browser

package sample

const htmlFixture = ` + "`<div data-timeout=\"100\">hello</div>`" + `
const jsonFixture = ` + "`{\"timeout\": 5000}`" + `

const inlineHelper = ` + "`\n" +
		"const budget = process.env.CI ? 45000 : 15000;\n" +
		"function waitReady() {\n" +
		"  return new Promise(r => setTimeout(r, 25));\n" +
		"}\n" +
		"page.setDefaultTimeout(budget);\n" +
		"`" + `

func TestSampleInlineBrowser(t *testing.T) {
	script := ` + "`\n" +
		"async function run(page) {\n" +
		"  await page.waitForSelector('#ok', { timeout: 10000 });\n" +
		"  await page.waitForTimeout(180);\n" +
		"}\n" +
		"`" + `
	_ = script
}
`
	rel := "internal/wsdashboard/sample_inline_browser_test.go"
	inputs, err := fc.ExtractGoInlineJSSources(rel, []byte(goSrc))
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 2 {
		t.Fatalf("extracted %d inline JS snippets, want 2: %+v", len(inputs), inputs)
	}
	scan := fc.ScanJSTestwait(inputs)
	if len(scan.Errors) > 0 {
		t.Fatalf("unexpected scan errors: %v", scan.Errors)
	}

	type wantHit struct {
		symbol string
		rule   string
		line   int
	}
	// Verify exact Go file line numbers:
	// line 8: const inlineHelper = `
	// line 9: const budget = ...
	// line 10: function waitReady() {
	// line 11:   return new Promise(r => setTimeout(r, 25));
	// line 12: }
	// line 13: page.setDefaultTimeout(budget);
	// line 17: script := `
	// line 18: async function run(page) {
	// line 19:   await page.waitForSelector('#ok', { timeout: 10000 });
	// line 20:   await page.waitForTimeout(180);
	want := []wantHit{
		{symbol: "inlineHelper.waitReady", rule: fc.JSTestwaitRuleSetTimeout, line: 11},
		{symbol: "inlineHelper", rule: fc.JSTestwaitRuleSetDefaultTimeout, line: 13},
		{symbol: "TestSampleInlineBrowser.run", rule: fc.JSTestwaitRulePlaywrightTimeout, line: 19},
		{symbol: "TestSampleInlineBrowser.run", rule: fc.JSTestwaitRuleWaitForTimeout, line: 20},
	}
	if len(scan.Sites) != len(want) {
		t.Fatalf("got %d sites, want %d: %+v", len(scan.Sites), len(want), scan.Sites)
	}
	for i, w := range want {
		got := scan.Sites[i]
		if got.Symbol != w.symbol || got.Rule != w.rule || got.Line != w.line {
			t.Errorf("site[%d] = {%s %s L%d}, want {%s %s L%d}", i, got.Symbol, got.Rule, got.Line, w.symbol, w.rule, w.line)
		}
	}
}

func TestJSTestwaitBaselineValidationAndRatchet(t *testing.T) {
	validRow := "frontend/src/a.test.ts\t(top)\tnode-test-timeout\ttest({timeout:5000})\t1\tlegacy-js-playwright-burndown\tphase1 burn-down\n"

	invalidCases := map[string]string{
		"wrong-column-count": "frontend/src/a.test.ts\t(top)\tnode-test-timeout\ttest({timeout:5000})\t1\n",
		"leading-slash-path": "/frontend/src/a.test.ts\t(top)\tnode-test-timeout\ttest({timeout:5000})\t1\tlegacy-js-playwright-burndown\treason\n",
		"dotdot-path":        "../frontend/src/a.test.ts\t(top)\tnode-test-timeout\ttest({timeout:5000})\t1\tlegacy-js-playwright-burndown\treason\n",
		"backslash-path":     "frontend\\src\\a.test.ts\t(top)\tnode-test-timeout\ttest({timeout:5000})\t1\tlegacy-js-playwright-burndown\treason\n",
		"wildcard-path":      "frontend/src/*.test.ts\t(top)\tnode-test-timeout\ttest({timeout:5000})\t1\tlegacy-js-playwright-burndown\treason\n",
		"unknown-rule":       strings.Replace(validRow, "node-test-timeout", "bogus-rule", 1),
		"empty-symbol":       strings.Replace(validRow, "\t(top)\t", "\t\t", 1),
		"empty-call":         strings.Replace(validRow, "test({timeout:5000})", "", 1),
		"zero-index":         strings.Replace(validRow, "\t1\t", "\t0\t", 1),
		"negative-index":     strings.Replace(validRow, "\t1\t", "\t-2\t", 1),
		"unknown-owner":      strings.Replace(validRow, "legacy-js-playwright-burndown", "261214-phase1-migration", 1),
		"empty-reason":       strings.Replace(validRow, "phase1 burn-down", "   ", 1),
		"duplicate-key":      validRow + validRow,
	}
	for name, content := range invalidCases {
		t.Run(name, func(t *testing.T) {
			if _, err := fc.ReadJSTestwaitBaseline(strings.NewReader(content)); err == nil {
				t.Fatalf("ReadJSTestwaitBaseline unexpectedly accepted invalid %s", name)
			}
		})
	}

	entries, err := fc.ReadJSTestwaitBaseline(strings.NewReader("# comment\n\n" + validRow))
	if err != nil {
		t.Fatalf("valid baseline rejected: %v", err)
	}

	t.Run("stale baseline row fails", func(t *testing.T) {
		errs := fc.CheckJSTestwaitRatchet(fc.JSTestwaitScan{}, entries)
		if len(errs) != 1 || !strings.Contains(errs[0], "stale jstestwait baseline entry") {
			t.Fatalf("expected stale baseline failure, got %v", errs)
		}
	})

	t.Run("duplicate baseline slice fails", func(t *testing.T) {
		dup := append(append([]fc.JSTestwaitBaselineEntry(nil), entries...), entries...)
		scan := fc.JSTestwaitScan{Sites: []fc.JSTestwaitSite{{
			Path: "frontend/src/a.test.ts", Symbol: "(top)", Rule: fc.JSTestwaitRuleNodeTestTimeout,
			Call: "test({timeout:5000})", Index: 1, Line: 10, Kind: "violation",
		}}}
		errs := fc.CheckJSTestwaitRatchet(scan, dup)
		if len(errs) != 1 || !strings.Contains(errs[0], "duplicate jstestwait baseline entry") {
			t.Fatalf("expected duplicate baseline failure, got %v", errs)
		}
	})

	t.Run("exact match passes independent of line number", func(t *testing.T) {
		scan := fc.JSTestwaitScan{Sites: []fc.JSTestwaitSite{{
			Path: "frontend/src/a.test.ts", Symbol: "(top)", Rule: fc.JSTestwaitRuleNodeTestTimeout,
			Call: "test({timeout:5000})", Index: 1, Line: 999, Kind: "violation",
		}}}
		if errs := fc.CheckJSTestwaitRatchet(scan, entries); len(errs) != 0 {
			t.Fatalf("expected clean match, got %v", errs)
		}
	})

	t.Run("unmatched violation reports actionable diagnostic", func(t *testing.T) {
		scan := fc.JSTestwaitScan{Sites: []fc.JSTestwaitSite{{
			Path: "frontend/src/new.test.ts", Symbol: "(top)", Rule: fc.JSTestwaitRuleNodeTestTimeout,
			Call: "test({timeout:5000})", Index: 1, Line: 42, Kind: "violation",
		}}}
		errs := fc.CheckJSTestwaitRatchet(scan, nil)
		if len(errs) != 1 || !strings.Contains(errs[0], "frontend/src/new.test.ts:42: (top): node-test-timeout: test({timeout:5000}) (#1):") {
			t.Fatalf("unexpected diagnostic: %v", errs)
		}
	})
}

func TestJSTestwaitDiscoveryExcludesNonTestFiles(t *testing.T) {
	tmp := t.TempDir()
	files := map[string]string{
		"frontend/src/a.test.ts":                            "export {};\n",
		"frontend/src/a.ts":                                 "export const x = 1;\n",
		"internal/wsdashboard/foo.test.js":                  "const x = 1;\n",
		"internal/wsdashboard/testdata/spec.browser.cjs":    "const x = 1;\n",
		"internal/wsdashboard/testdata/helper.cjs":          "const x = 1;\n",
		"internal/wsdashboard/assets/generated/out.test.js": "const x = 1;\n",
		"internal/wsdashboard/assets/lucide/foo.test.js":    "setTimeout(() => {}, 9999);\n",
		"internal/wswhiteboard/assets/mermaid/bar.test.mjs": "setTimeout(() => {}, 9999);\n",
		"internal/wspackage/generated/out.test.cjs":         "const x = 1;\n",
		"desktop/native/target/debug/a.test.js":             "setTimeout(() => {}, 9999);\n",
		"deploy/smoke.test.js":                              "setTimeout(() => {}, 9999);\n",
		"desktop/test/unit.test.cjs":                        "const x = 1;\n",
		"desktop/scripts/smoke-app.cjs":                     "const x = 1;\n",
		"desktop/scripts/runtime-manifest-e2e.cjs":          "const x = 1;\n",
		"desktop/scripts/nested/test-foo.cjs":               "setTimeout(() => {}, 9999);\n",
		"desktop/scripts/package.cjs":                       "const x = 1;\n",
		"scripts/test-remote.mjs":                           "export const x = 1;\n",
		"scripts/nested/test-foo.mjs":                       "setTimeout(() => {}, 9999);\n",
		"scripts/build-companion-vrm-runtime.mjs":           "setTimeout(() => {}, 9999);\n",
		"node_modules/pkg/a.test.js":                        "setTimeout(() => {}, 9999);\n",
	}
	for rel, body := range files {
		full := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	inputs, err := fc.DiscoverJSTestwaitSources(tmp)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, in := range inputs {
		got[in.Path]++
	}

	wantIncluded := []string{
		"frontend/src/a.test.ts",
		"internal/wsdashboard/foo.test.js",
		"internal/wsdashboard/testdata/spec.browser.cjs",
		"internal/wsdashboard/testdata/helper.cjs",
		"desktop/test/unit.test.cjs",
		"desktop/scripts/smoke-app.cjs",
		"desktop/scripts/runtime-manifest-e2e.cjs",
		"scripts/test-remote.mjs",
	}
	for _, p := range wantIncluded {
		if got[p] != 1 {
			t.Errorf("expected %q once, got %d (all=%v)", p, got[p], got)
		}
	}
	wantExcluded := []string{
		"frontend/src/a.ts",
		"internal/wsdashboard/assets/generated/out.test.js",
		"internal/wsdashboard/assets/lucide/foo.test.js",
		"internal/wswhiteboard/assets/mermaid/bar.test.mjs",
		"internal/wspackage/generated/out.test.cjs",
		"desktop/native/target/debug/a.test.js",
		"deploy/smoke.test.js",
		"desktop/scripts/nested/test-foo.cjs",
		"desktop/scripts/package.cjs",
		"scripts/nested/test-foo.mjs",
		"scripts/build-companion-vrm-runtime.mjs",
		"node_modules/pkg/a.test.js",
	}
	for _, p := range wantExcluded {
		if got[p] != 0 {
			t.Errorf("expected %q excluded, got %d", p, got[p])
		}
	}

	t.Run("missing optional roots do not fail", func(t *testing.T) {
		sparse := t.TempDir()
		only := filepath.Join(sparse, "scripts", "test-only.mjs")
		if err := os.MkdirAll(filepath.Dir(only), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(only, []byte("export const ok = true;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gotInputs, err := fc.DiscoverJSTestwaitSources(sparse)
		if err != nil {
			t.Fatalf("DiscoverJSTestwaitSources failed on sparse root: %v", err)
		}
		if len(gotInputs) != 1 || gotInputs[0].Path != "scripts/test-only.mjs" {
			t.Fatalf("want [scripts/test-only.mjs], got %+v", gotInputs)
		}
	})
}

func TestJSTestwaitFallbackModernSyntaxAndLineNumbers(t *testing.T) {
	t.Run("async generator and for-await-of preserve line numbers", func(t *testing.T) {
		body := strings.Join([]string{
			"async function* chunks() {",
			"  yield 1;",
			"}",
			"async function run(page) {",
			"  for await (const c of chunks()) {",
			"    await page.waitForTimeout(120);",
			"  }",
			"}",
		}, "\n") + "\n"
		scan := fc.ScanJSTestwait([]fc.JSTestwaitInput{{
			Path: "internal/wsdashboard/testdata/async-iter.browser.cjs",
			Body: body,
		}})
		if len(scan.Errors) > 0 {
			t.Fatalf("unexpected scan errors: %v", scan.Errors)
		}
		if len(scan.Sites) != 1 || scan.Sites[0].Rule != fc.JSTestwaitRuleWaitForTimeout || scan.Sites[0].Line != 6 {
			t.Fatalf("want wait-for-timeout at line 6, got %+v", scan.Sites)
		}
	})

	t.Run("ESM top-level await preserves line numbers and pre-esbuild markers", func(t *testing.T) {
		body := strings.Join([]string{
			"import assert from 'node:assert/strict';",
			"const SETTLE_MS = 80;",
			"const page = await openPage();",
			"page.setDefaultTimeout(5000);",
			"// testwait:allow-negative verify post-navigation settle window",
			"await page.waitForTimeout(SETTLE_MS);",
			"assert.ok(page);",
		}, "\n") + "\n"
		scan := fc.ScanJSTestwait([]fc.JSTestwaitInput{{
			Path: "scripts/test-tla-sample.mjs",
			Body: body,
		}})
		if len(scan.Errors) > 0 {
			t.Fatalf("unexpected scan errors: %v", scan.Errors)
		}
		if len(scan.Sites) != 2 {
			t.Fatalf("want 2 sites (1 violation + 1 allowed-negative), got %+v", scan.Sites)
		}
		if scan.Sites[0].Kind != "violation" || scan.Sites[0].Rule != fc.JSTestwaitRuleSetDefaultTimeout || scan.Sites[0].Line != 4 {
			t.Fatalf("site[0] = %+v, want set-default-timeout violation at line 4", scan.Sites[0])
		}
		if scan.Sites[1].Kind != "allowed-negative" || scan.Sites[1].Rule != fc.JSTestwaitRuleWaitForTimeout || scan.Sites[1].Line != 6 {
			t.Fatalf("site[1] = %+v, want allowed-negative wait-for-timeout at line 6", scan.Sites[1])
		}
	})

	t.Run("unbraced if and for anonymous class expressions preserve line numbers", func(t *testing.T) {
		body := strings.Join([]string{
			"function setup(cond: boolean, win: any, THREE: any) {",
			"  if (cond) win.Obs = class {",
			"    observe() {",
			"      setTimeout(() => {}, 75);",
			"    }",
			"  };",
			"  for (const k of ['A']) win[k] = class extends THREE[k] {",
			"    constructor(...args: any[]) {",
			"      super(...args);",
			"    }",
			"  };",
			"}",
		}, "\n") + "\n"
		scan := fc.ScanJSTestwait([]fc.JSTestwaitInput{{
			Path: "frontend/src/class-expr.test.ts",
			Body: body,
		}})
		if len(scan.Errors) > 0 {
			t.Fatalf("unexpected scan errors: %v", scan.Errors)
		}
		if len(scan.Sites) != 1 || scan.Sites[0].Rule != fc.JSTestwaitRuleSetTimeout || scan.Sites[0].Line != 4 {
			t.Fatalf("want set-timeout at line 4, got %+v", scan.Sites)
		}
	})
}
