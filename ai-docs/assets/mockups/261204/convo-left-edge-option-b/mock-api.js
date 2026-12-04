/* Portable mock API adapter for interactive-mock mode.
   Decouples fixture data & state mutations from UI view rendering (app.js).
   Mirrors Werkschaft dashboard API envelopes without hitting live /api/* routes. */

(function (global) {
  "use strict";

  const HARNESS_META = {
    claude: { abbr: "Cl", label: "Claude", color: "#d97757" },
    codex: { abbr: "Co", label: "Codex", color: "#f2f2f2" },
    agy: { abbr: "Ag", label: "Antigravity", color: "#3b7be8" },
    werk: { abbr: "Wk", label: "Werkschaft", color: "#2f6f5e" },
    "pi-rpc": { abbr: "Pi", label: "Pi-RPC", color: "#0b0b0c" }
  };

  const AGENTS = {
    "ag-explorer-1": {
      id: "ag-explorer-1",
      replyId: "id:exp-claude-1",
      name: "explorer-dom",
      role: "DOM & Template Auditor",
      harness: "claude",
      tier: "medium",
      state: "thinking",
      active: true,
      parentId: null,
      startedAt: "21:06",
      summary: "Cross-checking dashboard.tmpl partials against wbFoldSync selectors",
      lastTool: "ws/exec.run rg -n 'd-turn' internal/wsdashboard/assets"
    },
    "ag-agy-sub": {
      id: "ag-agy-sub",
      replyId: "id:agy-sub-2",
      name: "agy-css-check",
      role: "CSS Cascade Verifier",
      harness: "agy",
      tier: "small",
      state: "holding",
      active: true,
      parentId: "ag-explorer-1",
      startedAt: "21:10",
      summary: "Waiting on parent reply after auditing #convo overflow/contain rules",
      lastTool: "ws/mailbox.send -> id:exp-claude-1"
    },
    "ag-codex-impl": {
      id: "ag-codex-impl",
      replyId: "id:codex-impl-3",
      name: "codex-rail",
      role: "Badge Rail Prototyper",
      harness: "codex",
      tier: "large",
      state: "tool",
      active: true,
      parentId: null,
      startedAt: "21:14",
      summary: "Measuring zero-scrollHeight delta on sibling overlay rail",
      lastTool: "ws/exec.shell node --check mockup/app.js"
    },
    "ag-werk-perm": {
      id: "ag-werk-perm",
      replyId: "id:werk-perm-4",
      name: "werk-guard",
      role: "Approval Guard Runner",
      harness: "werk",
      tier: "small",
      state: "permission",
      active: true,
      parentId: null,
      startedAt: "21:19",
      summary: "Waiting for user approval on git push --dry-run check",
      lastTool: "ws/exec.shell (approval required)"
    },
    "ag-done-sage": {
      id: "ag-done-sage",
      replyId: "id:sage-done-5",
      name: "sage-reviewer",
      role: "Sage Design Reviewer",
      harness: "claude",
      tier: "large",
      state: "done",
      active: false,
      parentId: null,
      startedAt: "21:06",
      endedAt: "21:08",
      duration: "2m 11s",
      summary: "Verified (2101)-(2105) constraints; flagged failed-turn exemption",
      lastTool: "Completed · returned report"
    },
    "ag-done-audit": {
      id: "ag-done-audit",
      replyId: "id:pi-audit-6",
      name: "pi-drawer-scan",
      role: "Audit Drawer Inspector",
      harness: "pi-rpc",
      tier: "small",
      state: "done",
      active: false,
      parentId: null,
      startedAt: "21:07",
      endedAt: "21:09",
      duration: "1m 42s",
      summary: "Mapped .d-turn-drawer & .au-call-details reuse contract for Option B",
      lastTool: "Completed · 6 calls"
    },
    "ag-done-grep": {
      id: "ag-done-grep",
      replyId: "id:agy-grep-7",
      name: "agy-sym-scan",
      role: "Template Symbol Scanner",
      harness: "agy",
      tier: "small",
      state: "done",
      active: false,
      parentId: null,
      startedAt: "21:09",
      endedAt: "21:11",
      duration: "1m 54s",
      summary: "Inventoried 12 conversation entry shapes across dashboard.tmpl",
      lastTool: "Completed · 9 calls"
    },
    "ag-done-fail": {
      id: "ag-done-fail",
      replyId: "id:codex-fail-8",
      name: "codex-test-fail",
      role: "Regression Test Runner",
      harness: "codex",
      tier: "medium",
      state: "failed",
      active: false,
      parentId: null,
      startedAt: "21:12",
      endedAt: "21:13",
      duration: "48s",
      summary: "Failed: TestWbClusterExcludesFailedTurn assertion mismatch (exit 1)",
      lastTool: "Failed · exit status 1"
    }
  };

  const PEER_LEADS = [
    {
      id: "peer-dashboard",
      address: "dashboard-lead@worktree",
      harness: "claude",
      state: "idle",
      note: "Peer lead coordinating whiteboard topic 2104-option-b"
    }
  ];

  const AUDIT_CALLS = {
    "call-spawn-sage": {
      id: "call-spawn-sage",
      tool: "ws/agent.spawn_playbook",
      cat: "agent",
      status: "done",
      dur: "1.4s",
      tok: "1.9k tok",
      agentId: "ag-done-sage",
      action: "spawn",
      argsPreview: 'playbook="explore:medium" label="Sage Design Reviewer"',
      input: JSON.stringify({
        playbook: "explore:medium",
        authority: "read-only",
        label: "Sage Design Reviewer",
        prompt: "Audit dashboard-conv-turns.css and dashboard-whiteboard-only.js for (2104) Option B safety invariants."
      }, null, 2),
      output: '{\n  "agent_id": "ag-done-sage",\n  "reply_id": "id:sage-done-5",\n  "status": "spawned"\n}'
    },
    "call-spawn-audit": {
      id: "call-spawn-audit",
      tool: "ws/agent.spawn_playbook",
      cat: "agent",
      status: "done",
      dur: "0.9s",
      tok: "1.1k tok",
      agentId: "ag-done-audit",
      action: "spawn",
      argsPreview: 'playbook="explore:small" label="Audit Drawer Inspector"',
      input: JSON.stringify({
        playbook: "explore:small",
        authority: "read-only",
        label: "Audit Drawer Inspector",
        prompt: "Locate exact <details class='toolsline d-turn'> and .au-call-details contracts."
      }, null, 2),
      output: '{\n  "agent_id": "ag-done-audit",\n  "reply_id": "id:pi-audit-6",\n  "status": "spawned"\n}'
    },
    "call-send-grep": {
      id: "call-send-grep",
      tool: "ws/mailbox.send",
      cat: "agent",
      status: "done",
      dur: "0.2s",
      tok: "420 tok",
      agentId: "ag-done-grep",
      action: "send",
      argsPreview: 'to="id:agy-grep-7" "Verify .turn-plain-host and .d-summary.saved"',
      input: JSON.stringify({
        to: "id:agy-grep-7",
        content: "Please also verify .turn-plain-host, .d-summary.saved, .cmdrun, and .cardref templates in dashboard.tmpl."
      }, null, 2),
      output: '{\n  "delivered": ["id:agy-grep-7"],\n  "msg_id": "m-7712"\n}'
    },
    "call-send-explorer": {
      id: "call-send-explorer",
      tool: "ws/mailbox.send",
      cat: "agent",
      status: "done",
      dur: "0.3s",
      tok: "610 tok",
      agentId: "ag-explorer-1",
      action: "send",
      argsPreview: 'to="id:exp-claude-1" "Check #convo overflow clipping vs #rail"',
      input: JSON.stringify({
        to: "id:exp-claude-1",
        content: "Confirm whether #convo has contain: layout style and overflow: auto so the left-edge rail avoids clipping."
      }, null, 2),
      output: '{\n  "delivered": ["id:exp-claude-1"],\n  "msg_id": "m-7719"\n}'
    },
    "call-fail-test": {
      id: "call-fail-test",
      tool: "ws/exec.run",
      cat: "exec",
      status: "fail",
      dur: "4.8s",
      tok: "2.6k tok",
      agentId: "ag-done-fail",
      action: "fail",
      argsPreview: 'go test ./internal/wsdashboard -run TestWbClusterExcludesFailedTurn',
      input: JSON.stringify({
        exe: "go",
        args: ["test", "./internal/wsdashboard", "-run", "TestWbClusterExcludesFailedTurn", "-v"]
      }, null, 2),
      output: "--- FAIL: TestWbClusterExcludesFailedTurn (0.14s)\n    whiteboard_only_test.go:184: expected failed turn t-fail to remain unclustered (data-wb-clustered absent), got data-wb-clustered=\"1\"\nFAIL\nexit status 1"
    },
    "call-recv-agy": {
      id: "call-recv-agy",
      tool: "ws/mailbox.recv",
      cat: "agent",
      status: "done",
      dur: "0.1s",
      tok: "540 tok",
      agentId: "ag-agy-sub",
      action: "recv",
      argsPreview: 'from="id:agy-sub-2" "Confirmed: sibling overlay rail = 0px scrollHeight Δ"',
      input: JSON.stringify({ drain: true }, null, 2),
      output: '{\n  "from": "id:agy-sub-2",\n  "body": "Confirmed: placing .convo-edge-rail as a grid-area: convo sibling avoids overflow:auto clipping and keeps #convo.scrollHeight identical."\n}'
    },
    "call-live-codex": {
      id: "call-live-codex",
      tool: "ws/agent.spawn_playbook",
      cat: "agent",
      status: "running",
      dur: "12.4s…",
      tok: "4.1k tok",
      agentId: "ag-codex-impl",
      action: "spawn",
      argsPreview: 'playbook="implement:large" label="Badge Rail Prototyper"',
      input: JSON.stringify({
        playbook: "implement:large",
        label: "Badge Rail Prototyper",
        prompt: "Verify Narrow (< 768px) inward edge inset and Option B inline <details> reopening."
      }, null, 2),
      output: "(streaming — waiting for final verification output)"
    },
    "call-live-exec": {
      id: "call-live-exec",
      tool: "ws/exec.shell",
      cat: "exec",
      status: "running",
      dur: "3.1s…",
      tok: "680 tok",
      agentId: "ag-werk-perm",
      action: "send",
      argsPreview: 'cmd="git status -sb && node --check app.js"',
      input: JSON.stringify({ cmd: "git status -sb && node --check app.js" }, null, 2),
      output: "(running...)"
    }
  };

  /* Complete 12-item Element Coverage Registry scraped from dashboard.tmpl */
  const COVERAGE_INVENTORY = [
    {
      id: "cov-1",
      num: 1,
      title: "User message bubble (chips, thumbs, command, queued)",
      selector: ".msg.user, .hchips .achip, .thumbs .thumb, .textref-thumb, .ucmd-req, .msg.user.held",
      targetSelector: '[data-entry="u-1"]',
      desc: "Whiteboard source tag, answer/topic/mention/pick/console/close chips, image + file textref thumbnails, Ask Agent card, and queued held message."
    },
    {
      id: "cov-2",
      num: 2,
      title: "Assistant reply (prose, code, <ws:view> card, WB folded clone vs exempt)",
      selector: ".msg.fromlead, .doc-frame, .reply-batch, [data-wb-clone-entry]",
      targetSelector: '[data-entry="a-1"]',
      desc: "Exempt first/last/tail replies stay visible with code & <ws:view> diagram card; mid-turn reply folds into data-wb-clone-entry in Whiteboard-Only mode."
    },
    {
      id: "cov-3",
      num: 3,
      title: "Completed turn <details class=\"toolsline d-turn\"> + drawer + plain-host",
      selector: "details.toolsline.d-turn[data-conv-turn=\"1\"], .d-turn-drawer, .d-turn-gap, .d-summary.saved, .turn-plain-host",
      targetSelector: '[data-entry="t-4"]',
      needsExpand: true,
      desc: "Collapsed summary + expanded [data-conv-turn-drawer] with tool & mail gaps, saved reasoning .d-summary, and .turn-plain-host."
    },
    {
      id: "cov-4",
      num: 4,
      title: "Expanded tool calls & aggregated batch rows",
      selector: "details.au-call-details, summary.au-row[data-call], .au-open-call, ol.brows > li.brow, li.brow.more",
      targetSelector: '[data-call="call-recv-agy"]',
      needsExpand: true,
      desc: "Individual expanded call rows (category pill, args preview, duration, tokens, Audit button) plus ×N batch multiplicities and omitted count."
    },
    {
      id: "cov-5",
      num: 5,
      title: "Failed tool call & failed turn (NEVER folded in Option B)",
      selector: "details.toolsline.d-turn.d-turn-has-fail[data-turn-failed=\"1\"], .au-row.au-fail, li.brow.fail",
      targetSelector: '[data-entry="t-fail"]',
      desc: "Red failure state breaks .wb-turn-cluster and NEVER hides behind Option B badge folding."
    },
    {
      id: "cov-6",
      num: 6,
      title: "Live / running / generating turn (NEVER clustered or folded)",
      selector: ".conv.clive[data-phase], details.d-turn.live.d-turn-live, .msg.fromlead.streaming, .activity",
      targetSelector: ".conv.clive",
      desc: "Active spinner, live tool call, streaming assistant reply with caret, and live activity bar stay permanently exposed."
    },
    {
      id: "cov-7",
      num: 7,
      title: "Permission / approval prompt & quota wake banner",
      selector: ".permwait.apslot, #apbox .apcard, #qcbox .qccard",
      targetSelector: "#apbox .apcard",
      desc: "Interactive Allow/Deny approval card, inline permwait slot, and scheduled quota continuation notice remain unmistakably visible."
    },
    {
      id: "cov-8",
      num: 8,
      title: "Mail items & subagent wake receipts (folded, peer, done, fail, exec)",
      selector: ".d-turn-mail-gap .mailline, article.mail-block, .child-report[data-audit-owner=\"subagent\"], .agent-note.fail[data-wake-cause], .exec-notice",
      targetSelector: '[data-entry="m-sub-done"]',
      desc: "Folded turnmailitem, peer-lead mail <article>, board nudge, subagent done/failed wake receipts, and background exec exit wake."
    },
    {
      id: "cov-9",
      num: 9,
      title: "Whiteboard update cards (single & merged [data-wb-merged-card])",
      selector: "article.wbeffects.wbupdate, [data-wb-merged-card=\"1\"], .wbupdate-log-well, .wbupdate-items",
      targetSelector: '[data-entry="wb-2a"]',
      needsWhiteboardOnly: true,
      desc: "Single whiteboard update card plus dynamically merged multi-topic [data-wb-merged-card] with coalesced log/item wells & start..end clock."
    },
    {
      id: "cov-10",
      num: 10,
      title: "Consecutive turn/mail .wb-turn-cluster (WB-Only & Option B fold)",
      selector: "button.wb-turn-cluster[data-wb-cluster-key], [data-wb-clustered=\"1\"]",
      targetSelector: ".wb-turn-cluster",
      needsWhiteboardOnly: true,
      desc: "Clusters consecutive completed turns in WB-Only; in Option B folds into a sleek compact badge strip opening real inline <details>."
    },
    {
      id: "cov-11",
      num: 11,
      title: "System / compaction / retry / notice / cmdrun / cardref / uiline",
      selector: ".sysline.boundary-badge.compaction, .retry, .notice.fail, .cmdrun, .cardref, .sysline.uiline",
      targetSelector: '[data-entry="sys-compact"]',
      desc: "All non-turn divider & system boundary records present in #convo."
    },
    {
      id: "cov-12",
      num: 12,
      title: "Top-right #agisland HUD + folded chip + expanded #agpop",
      selector: "#agisland, .hud-node[data-id][data-reply-id], .hud-folded, #agpop details[data-key^=\"agent-\"]",
      targetSelector: "#agisland",
      desc: "Active nested agent tree with SVG connectors, +4 folded completed chip, and expandable #agpop agent detail cards synchronized via yellow blink."
    }
  ];

  /* Mutable mock state for interactive controls */
  const state = {
    approvalStatus: "pending", // pending | allowed | denied
    quotaStatus: "scheduled", // scheduled | switched | cancelled
    heldMessageStatus: "queued" // queued | steered | cancelled
  };

  function clone(v) {
    return JSON.parse(JSON.stringify(v));
  }

  global.MockDashboardAPI = {
    getHarnessMeta: function (harness) {
      return HARNESS_META[harness] || { abbr: "Ag", label: harness || "Agent", color: "#7aa2ff" };
    },
    getAgents: function () {
      return clone(AGENTS);
    },
    getAgent: function (id) {
      return AGENTS[id] ? clone(AGENTS[id]) : null;
    },
    getHudTree: function () {
      const list = Object.values(AGENTS);
      const activeRoots = list
        .filter((a) => a.active && !a.parentId)
        .map((root) => ({
          ...clone(root),
          children: list.filter((c) => c.active && c.parentId === root.id).map(clone)
        }));
      const foldedEnded = list.filter((a) => !a.active).map(clone);
      return {
        activeRoots,
        foldedEnded,
        peerLeads: clone(PEER_LEADS),
        counts: {
          running: list.filter((a) => a.active).length,
          ended: foldedEnded.length,
          peers: PEER_LEADS.length
        }
      };
    },
    getAuditCall: function (callId) {
      return AUDIT_CALLS[callId] ? clone(AUDIT_CALLS[callId]) : null;
    },
    getCoverageInventory: function () {
      return clone(COVERAGE_INVENTORY);
    },
    getInteractiveState: function () {
      return clone(state);
    },
    resolveApproval: function (decision) {
      state.approvalStatus = decision === "allow" ? "allowed" : "denied";
      if (state.approvalStatus === "allowed") {
        AGENTS["ag-werk-perm"].state = "thinking";
        AGENTS["ag-werk-perm"].summary = "Approved! Running git push --dry-run verification";
      } else {
        AGENTS["ag-werk-perm"].state = "holding";
        AGENTS["ag-werk-perm"].summary = "Approval denied by user — standing by for guidance";
      }
      return { ok: true, approvalStatus: state.approvalStatus, agent: clone(AGENTS["ag-werk-perm"]) };
    },
    resetApproval: function () {
      state.approvalStatus = "pending";
      AGENTS["ag-werk-perm"].state = "permission";
      AGENTS["ag-werk-perm"].summary = "Waiting for user approval on git push --dry-run check";
      return { ok: true, approvalStatus: state.approvalStatus };
    },
    resolveQuota: function (action) {
      state.quotaStatus = action;
      return { ok: true, quotaStatus: state.quotaStatus };
    },
    resolveHeldMessage: function (action) {
      state.heldMessageStatus = action;
      return { ok: true, heldMessageStatus: state.heldMessageStatus };
    }
  };
})(window);
