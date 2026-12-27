---
title: "고급 사용자용 후속 투어 영상(\"For Advanced Users\") 기획·구성 리서치"
related:
  261226-feat-v057-tour-captions-posters-and-media-prep: main tour video media and WebVTT caption/poster contract
  261227-feat-v057-site-dark-cockpit-rework-and-en-4lang-subs: public site dark cockpit tour player where follow-up videos may be linked
---

# Follow-up Tour Video "For Advanced Users" — Planning & Structure Research

## Background

During the \`v0.57.0\` introductory English tour video rework, lower-level operational mechanics—such as Git worktrees, review/merge internals, multi-lead coordination, and execution lock scheduling—were intentionally cut so first-time viewers could grasp Werkschaft's core human–lead–worker loop without getting overwhelmed.

However, power users and heavy adopters running parallel multi-agent workflows actively benefit from understanding how Werkschaft manages durable artifacts, routes models across harnesses, isolates parallel branches, coordinates multiple leads, and distributes heavy build/test loads across local and remote machines.

This research ticket scopes a dedicated, longer-form follow-up video titled **"For Advanced Users"** (targeted for next week, independent of the \`v0.57.0\` launch cut). Any concrete script/HTML/video production work will derive into actionable child ticket(s) once open questions settle.

## Scope & Core Themes

The video targets heavy Werkschaft users who already understand the basic human → lead → worker loop and Whiteboard workflow, and covers five deep-dive themes:

1. **Artifact Management (Tickets, Git \`## AI Context\`, and Rationale Trail)**
   - How tickets (\`idea/\` → \`todo/\` → \`ready/\` → \`.done/\`), structured commit bodies (\`## AI Context\`, \`## Ticket Updates\`), scoped notes, and \`ws/rationale.query\` turn ephemeral agent sessions into a durable, queryable engineering memory across compactions and weeks of work.
2. **Concrete Tier Routing Mechanics**
   - How playbooks request abstract role/size tiers (\`small\`, \`medium\`, \`large\`, \`xlarge\`) decoupled from model IDs; how \`config.resolve_agent\` resolves routes, effort, and harness fallbacks; and practical strategies for mixing Claude, Codex, and Gemini across roles (explore, implementation, review, prose) and shifting quotas.
3. **Worktree Mode Mechanics**
   - How pooled worktrees (\`ws/worktree.acquire\` / \`ws/worktree.release\`) isolate parallel implementations without touching the hub checkout; checkout profiles (\`full\` vs. sparse \`ai-docs\`-only \`housekeeping\`); destination-bound session keys; and conflict-aware wave integration via \`ws/git.merge_plan\` and serial \`ws/git.merge\`.
4. **Inter-Lead Communication via Mailbox & Concrete Use Cases**
   - How peer leads coordinate as equals through \`ws/mailbox.send\` (and discovery via \`workspace_peers\`, \`lookup_peers\`, \`session.roster\`), spawning parallel sibling leads via \`ws/session.request_hire\`, and real-world patterns: hub coordinator + parallel implementation leads, dedicated discussion/documentation leads, and cross-OS (e.g., macOS + Windows) peer verification.
5. **Concurrent Load Distribution (\`ws/exec.locked\`) & Remote Server Offload Tips**
   - How \`ws/exec.locked\` prevents concurrent agents from thrashing CPU/RAM/disk during builds, \`-race\` tests, and browser suites (adaptive local pool vs. \`exclusive: true\` discipline); how remote SSH lock profiles (\`sync_dirs\`, \`sync_excludes\`, \`fetch_paths\`) offload heavy Linux/GPU work to a secondary server; and practical tips such as \`race_group\` dual-host submission (first available slot wins, sibling cancels) and cache/isolation hygiene.

## Outcome Ledger

### Verified Findings

- **Ticket & Git rationale surface:** The repository tracks work via directory-based ticket statuses (\`idea/\`, \`todo/\`, \`ready/\`, \`.done/\`, \`.dropped/\`), enforces structured commit trailers (\`## AI Context\`, optional \`## Ticket Updates\` and review \`followups\`) through \`ws/git.commit\`, and exposes \`ws/rationale.query\` to search prior decisions by text, path, site, or pickaxe (\`AGENTS.md\`, \`ai-docs/manuals/glossary.md\`, MCP tool catalog).
- **Tier routing surface:** Playbooks request abstract tiers (\`small\`, \`medium\`, \`large\`, \`xlarge\`) rather than hardcoded vendor models; \`ws/config.resolve_agent\` resolves harness, model, and effort with fallback, and the dashboard exposes a live routing graph in Settings (\`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.js\`).
- **Worktree & parallel integration surface:** \`ws/worktree.acquire\` leases pooled checkouts by profile (\`full\` for full builds/code, \`housekeeping\` for sparse \`ai-docs\`-only edits) with destination-bound keys that never rebind across worktrees; \`ws/git.merge_plan\` previews pairwise conflicts/overlaps and \`parallel_safe_with\` conflict clusters ahead of serial \`ws/git.merge\` waves.
- **Peer-lead mailbox & hiring surface:** Peer leads exchange outcome-oriented mail via \`ws/mailbox.send\`, discover peers via \`ws/mailbox.workspace_peers\` / \`ws/mailbox.lookup_peers\`, request additional owner-approved sibling leads via \`ws/session.request_hire\`, and balance work across nested sessions via \`ws/session.roster\`.
- **\`ws/exec.locked\` & remote offload surface:** \`ws/exec.locked\` coordinates heavy local builds, race tests, and browser runs through an adaptive lock pool and supports optional SSH remote profiles (\`profile\`, \`sync_dirs\`, \`sync_excludes\`, \`fetch_paths\`, \`fetch_dest\`, and \`race_group\` dual-submission across hosts), visualized in the dashboard Execution Locks timeline (\`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-timeline.js\`).
- **Main tour boundary:** The \`v0.57.0\` introductory EN tour rework deliberately removed worktrees, deep routing internals, and merge/approval gates from Act 2 so those topics can live cleanly in an advanced follow-up without crowding the intro narrative.

### Confirmed Decisions

- Produce a separate follow-up long-form video themed **"For Advanced Users"** for heavy Werkschaft users, scheduled for next week (out of scope for the immediate \`v0.57.0\` main tour cut).
- Capture initial scope and design questions in a \`research\` ticket first rather than jumping directly into script/HTML production.
- Cover all five owner-specified pillars: (1) artifact management via tickets & Git \`## AI Context\`, (2) concrete tier routing mechanics, (3) worktree mode mechanics, (4) inter-lead mailbox communication & practical use cases, and (5) \`exec.locked\` concurrent load distribution & remote server offload tips.

### Proposals

- **Modular 5-chapter structure with jumpable timestamps:** Keep each of the five themes self-contained (~90–150 s each, ~8–12 min total) with clear chapter cards so advanced users can watch straight through or jump directly to one mechanism.
- **Real-UI + system-trace hybrid visuals:** Pair real Werkschaft dashboard views (Ticket Map, Git Graph, Settings Tier Routing graph, Execution Locks timeline, Session/Mailbox roster) with concise animated architecture traces for invisible runtime mechanics (e.g., \`merge_plan\` clean waves, \`race_group\` dual-host slot race, peer mailbox request/RTM handoff).
- **Privacy & portability rule for remote tips:** Present remote offload patterns using sanitized generic examples (e.g., \`linux-build\` SSH host, generic repo paths, sanitized config snippets) with zero personal hostnames, IPs, local home paths, or internal machine details.
- **Staging after main tour lock:** Reuse the motion-graphics + TTS word-timestamp pipeline established in the \`v0.57.0\` EN tour rework once that pipeline is proven end-to-end.

### Open Questions

- **Format & runtime:** Should this be one cohesive 8–12 minute deep-dive video, a longer 12–15 minute walkthrough, or a 5-part mini-series of 2–3 minute focused clips?
- **Visual production medium:** Pure self-contained motion-graphics HTML (like the main tour), annotated real cockpit screen recordings, or a hybrid?
- **Mailbox use-case depth:** Which concrete peer-lead stories resonate most with external power users (e.g., Hub Coordinator + parallel Implementation Peers; Dedicated Docs/Discussion Peer; Cross-OS macOS/Linux/Windows Verification Peer; owner-approved \`session.request_hire\` scaling)?
- **Remote offload tip depth:** Should we show concrete sanitized \`exec.lock_profiles\` configuration & \`race_group\` / GPU-offload recipes on screen, or keep the video conceptual and link to a companion written guide/docs page?
- **Distribution & site integration:** Host alongside the main tour on GitHub Releases + add an "Advanced deep-dive" tab/link in \`site/\`, or publish on YouTube / docs first?
- **Localization:** English voiceover with multilingual WebVTT captions (\`ko\`/\`ja\`/\`zh-Hans\`), or full 4-language localized voiceovers?

### Rejected Alternatives

- **Including worktrees, \`exec.locked\`, and deep routing/mailbox internals inside the main \`v0.57.0\` introductory tour video:** Rejected during the main EN tour rework because it duplicated concepts and overwhelmed first-time viewers who first need the core You → Lead → Workers and Whiteboard mental model.

