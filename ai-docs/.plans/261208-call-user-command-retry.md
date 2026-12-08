# Call-user command implementation checkpoint

Ticket: `261208-feat-call-user-oneshot-command-action`
Branch: `impl/develop/trend-sugar-argue`
Base: `4d9ae297886406737d8724270a2dd83d90db41f5`
Metadata repair: `e04598bb4759dff519d380fddaef892224f47a14`

## Stop condition

The worker stopped under the non-convergence rule on 2026-12-08. Two w5090
`npm run typecheck` attempts failed on the new AlertSynthesizer test stub in
`frontend/src/user-alert.test.ts`. First: TS2322 (void returns). Second:
TS2739 (missing `stopAll` and `isAlarmPlaying`). No Go tests ran because the
shell used `set -e`. Both remote bundle builds succeeded (45 bundles).
Full ignored logs remain at root: `calluser-first.log`, `calluser-backend.log`.
Async executions: `exec_elongated-pureblood-factual`, `exec_presuming-frugally-gawk`.
No Phase Result is recorded; the ready ticket is still open.

## Implemented, unverified

- Optional MCP command validation and hosted-session identity gate; input-only
  proxy copy; daemon-derived root/generation; cwd checks at dispatch and run.
- Additive schema-1 history columns, deep immutable snapshots, restart recovery,
  durable CAS claim/result, and RAM-only async exec-id publication. No wsagent
  or execjob changes. Completion hooks cover finalize and pruned settle.
- Local authenticated /run, deterministic composer submission, refusal rollback
  releasing replay claims before exposing pending; ordered async status publish.
- Inline preview, resolved cwd, hold control, local-only Play, status updates
  through SSE and BroadcastChannel; separate silent history map; row reopen
  bridge and sibling Open action; 11 locale catalogs; downstream manual text.
- New backend/unit/browser test code, including unread live row -> silent reopen
  -> read-dismiss isolation -> hold run -> both-tab async completion.

## Next steps for higher-tier retry

1. Read the full ticket, matching manuals, and this branch diff. Check the full
   AlertSynthesizer interface at `frontend/src/lib/user-alert-sound.ts:116` and
   repair the test stub before the next remote typecheck. Do not run local Go.
2. Finish checking tests and implementation; neither backend compilation nor any
   Go test has run. The browser changes are also unverified. Review local-only
   Play and history unavailability/expired coverage, async delivery parity,
   command completion status ordering, and dispatch/history insertion timing.
3. Run code generation on w5090: `go generate ./internal/mcp`, regenerate the
   wire golden and only call_user return-shape hashes using the temporary helper
   below, and `WS_REGEN_HARNESS_WORDING_GOLDEN=1 go test -v ./internal/mcp
   -run TestHarnessWordingGolden -count=1`. Fetch generated source/fixtures via
   sys_lock --fetch. Remove the temporary helper before committing/testing broadly.
   No generated Go/golden content has changed yet: both attempts stopped first.
4. Verify w5090 frontend npm verify/build, targeted verbose Go/browser tests with
   zero skips, 11-locale parity, schema byte caps/codegen parity, wsflow mirror
   checks, and final race gate. Read full logs before claiming pass.
5. Commit corrections with AI Context, obtain one fresh independent lite review,
   fix findings, record both Phase Results, close via tickets.close, verify PASS,
   commit closure, report all SHAs and clean worktree. No pushes/merge.

Use the origin lease for this ticket; retain the worktree. Parent mailbox:
`id:eaterybotanicalsnifffreeness`. Original session key remains
`flagship-unfailing-important` for that session only.

## Remote recipe

Use `bash D:/sys_lock.sh remote w5090 parallel-run calluser-cmd 30 --sync
'D:/Workspace/Repos/.ws-worktrees/devenv/clergyman-lushly-election' -- '<command>'`.
Inside the command export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH,
WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright,
and PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright. Generate embedded
packages with `python3 agents-plugin-tool/scripts/generate-package-assets.py`.
Run frontend build before Go embeds/browser tests. Keep sync inside the slot.

## Temporary fixture generator (not a shipped test)

Write this temporarily to `agents-plugin-tool/internal/mcp/zz_calluser_regen_test.go`,
run only TestRegenCallUserFixtures remotely after go generate, fetch testdata, and
remove it. It rewrites the existing wire snapshot and only the changed tool's
return-document hashes. Never commit the temporary mutating test.

```go
package mcp

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestRegenCallUserFixtures(t *testing.T) {
	b, err := json.MarshalIndent(tools(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("testdata/tools_golden.json", append(b, 10), 0644); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile("testdata/return-shapes/baseline.json")
	if err != nil {
		t.Fatal(err)
	}
	var base returnDocBaseline
	if err = json.Unmarshal(b, &base); err != nil {
		t.Fatal(err)
	}
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	for _, tool := range tools() {
		d, ok := ToolCatalogDetailForTool(tool, BriefCatalogOptions{})
		if !ok || d.Name != "session.call_user" {
			continue
		}
		p := docDetailPayload(d)
		delete(p, "returns")
		base.JSON[d.Name] = hash(catalogLiteral(p))
		before, _, _ := strings.Cut(formatDocDetail(d), string([]byte{10, 10})+"Returns")
		base.Text[d.Name] = hash(before)
	}
	b, err = json.MarshalIndent(base, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("testdata/return-shapes/baseline.json", append(b, 10), 0644); err != nil {
		t.Fatal(err)
	}
}
```

omitted: Go compilation/tests, frontend npm verify, browser execution, race,
independent review, generated fixture refresh, phase Results, closure.

## Authorized continuation checkpoint — 2026-12-08

Parent authorized continuation at 01:34:43Z under owner policy (2035)=a.
The complete synthesizer stub is corrected; w5090 typecheck and 36 focused
frontend tests passed with zero skips, including Chromium rendering and
11-locale alert-key parity. Resource manifest and all three harness manual
goldens were regenerated; harness test passed. MCP generation, tools golden
parity, schema byte caps, session.call_user tests, and history-store migration,
CAS, completion, clone, recovery and legacy-writer tests passed.

Dashboard compilation found one redeclared test variable; corrected, but its
rerun has not reached compilation yet. The catalog brief baseline also needed
refreshing for the optional argument. Two attempts failed at that same brief
hash: the second command selected the parity and temporary regeneration tests
together, and Go ran parity before regeneration. The regeneration then passed
and its new brief hash was fetched. Under the worker non-convergence rule,
the worker stopped again instead of running another verification attempt.
The temporary mutating generator is removed. No local Go tests were run.

Next authorized retry: run TestDocReturnShapePreservesExistingSurfaces alone
against the now-refreshed baseline, then dashboard tests and all remaining
ticket gates. Do not recreate or combine a generator with parity tests.
Backend dashboard behavior, history browser E2E, full i18n, npm verify,
wsflow mirrors, race, independent lite review and closure remain pending.
Remove this plan and the ticket Execution Checkpoint before final closure.

omitted: remaining verification, independent review, Phase Results and closure.
