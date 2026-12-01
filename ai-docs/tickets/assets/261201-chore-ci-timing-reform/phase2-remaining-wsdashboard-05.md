# Phase 2 remaining sites: internal/wsdashboard

See [review index](phase2-remaining-index.md) for scope, identity and dispositions. Each row is one AST call occurrence, including all build constraints.

## internal/wsdashboard/workspaces_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWorkspaceStoreAddBatchUndoKeepsConcurrentChanges | time.After(200 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestWorkspaceStoreAddBatchUndoKeepsConcurrentChanges: t.Error("an add and forget landed while the batch's write ran"). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |

## internal/wsdashboard/worktree_page_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWorktreePageFileCardStyleBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("worktree file-card style acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestExplorerCardFramelessTabWrapBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("explorer frameless tab-wrap acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestExplorerNarrowTreeHomeAndPanelWidthBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("explorer narrow tree, home and panel width acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestExplorerTabRowAndFloatWidthBrowser | context.WithTimeout(context.Background(), 2*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("explorer tab row and floating width acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |
| TestWorktreePageBrowser | context.WithTimeout(context.Background(), 3*time.Minute) | 1 | B / bounded | External/context budget for t.Fatalf("worktree Chromium acceptance: %v", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsdashboard/worktrees_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| settleWalks | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for helper returns/blocks for caller assertions; inspect callers before changing its contract. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsdashboard/wref_browser_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWrefProductionBrowser | context.WithTimeout(context.Background(), 8*time.Minute) | 1 | B / bounded | External/context budget for t.Fatal(writeErr). Retain explicit operation budget; no SLA assertion. |
