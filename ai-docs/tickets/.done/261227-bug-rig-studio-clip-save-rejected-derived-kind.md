---
title: "Rig Studio에서 기존 클립을 저장하면 서버가 거절하는 문제"
blocked-by: 261227-chore-browser-test-stale-expectations-and-fixtures#phase2
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: Phase 2 repairs the TestCompanionRigStudio4PaneBrowser fixture so the test reaches the save step that proves this fix
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9a8bdde3732bcc29
sage-review-completeness-reviewed: 9a8bdde3732bcc29
promoted: 2026-12-27
completed: 2026-12-27
---

# Rig Studio cannot save a catalog clip because the payload carries a derived `kind`

## Background

Found on 2026-12-27 by the browser test lane, while
`261227-chore-browser-test-stale-expectations-and-fixtures` repaired the
fixture of `TestCompanionRigStudio4PaneBrowser`. With the fixture repaired, the
test reaches the save step and fails there in every run.

Saving an existing v2 clip in Rig Studio is refused by the server:

```text
PUT /api/companion/packs/fourpane-vrm1/clips-v2/legacy_wave
400 {"error":"entry: kind is derived from the v2 clip key"}
```

Payload that was sent:

```json
{"key":"legacy_wave","description":"Legacy wave","expose":true,"loop":false,
 "duration_s":1.5,"kind":"clip-v2","file":"clips-v2/legacy_wave.clip2.json"}
```

Chain, verified against HEAD `fcbe5ecaed` (paths below `agents-plugin-tool/`):

- `internal/wsdashboard/assets/dashboard-companion-clip-v2.js:84`: `catalog()`
  normalizes each v2 entry by adding derived `kind: "clip-v2"` and
  `file: "clips-v2/" + key + ".clip2.json"`.
- `internal/wsdashboard/assets/dashboard-companion-rig-studio-model.js:302-310`:
  `buildManifestItems` (`addV2`) keeps that normalized object as `rawEntry`
  (`clonePreservingUnknown(raw)`). (Legacy v1 `buildPutPayload` at `:241-271`
  rejects `clip-v2` and is unaffected.)
- `frontend/src/lib/companion-rig-studio-author/workspace-pack.ts:97-108`
  (mechanically split from `workspace.ts` by `b443641284` on 2026-12-24;
  `rawEntry` preservation introduced around `8a97b42d0f`/`95929f4e1b`):
  `buildPayload` spreads `...item.rawEntry` at `:102-105` into the PUT payload's
  `entry` without deleting `kind` or `file`.
- `internal/wsdashboard/companion_pack_clip_v2_catalog.go:47-51` (added in
  `688dc48996`, 2026-12-01): `parseCompanionClipV2EntryWarn` rejects **both**
  `"kind"` and `"file"` with `"%s is derived from the v2 clip key"`.

Other `rawEntry` paths verified in source:
- `frontend/src/lib/companion-rig-studio-author/pack-sync.ts:112,131` adopts
  catalog entries into `rawEntry` on reconcile (which can also carry derived
  `kind`/`file`).
- `frontend/src/lib/companion-rig-studio-author/workspace-pack.ts:142` creates
  new SSE clips with `{ key, description: "", expose: false }` (no `kind`/`file`),
  whereas `:148` preserves `item.rawEntry` when upgrading a non-v2 item to
  `clip-v2` (which carries legacy `kind`/`file` into `buildPayload`).
- `internal/wsdashboard/assets/dashboard-companion-rig-studio-history.js:31,494`
  clones `rawEntry` on undo/redo.

The user cannot save an edit of an existing clip; the edit stays in the page
only.

## Decisions

- (8681) The page stops sending `kind` and `file`; the server check stays. The
  server states that `kind` and `file` are derived from the clip key, so one
  place owns the values. Settled by the lead under the standing low-risk
  autonomy.
  Rejected: accept and ignore the two fields on the server, because a wrong
  `kind` from a client would then pass without a message.
- Compatibility tier: **T0** against `v0.56.2` (client-side save payload
  cleanup and tests only; cosmetic companion <= T1 cap respected; no pack
  format, server status code, MCP, or persistent store changes).

## Constraints

- No change to the pack format on disk or to the server's answer codes (T0).
- Unknown fields of an entry that the studio does not know must still survive
  a save. `rawEntry` exists for that reason, so remove only the derived fields
  (`kind` and `file`).
- Do not weaken `TestCompanionRigStudio4PaneBrowser`
  (`companion_rig_studio_4pane_browser_test.go:29`); it is the proof.
- Keep edited Wave 2 split files within the `<= 30,720 B` LF-only ceiling
  (`workspace-pack.ts` is `19,364 B`; `dashboard-companion-rig-studio-model.js`
  is `18,811 B`). Rebuild `agents-plugin-tool/frontend` (`node build.mjs`)
  after editing TypeScript so embedded `assets/generated/` matches source.
- New/modified test waits must be condition-based (`ai-docs/manuals/testing.md`);
  use headless Playwright only on the Home Mac.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- b443641284 (2026-12-24, commit): "refactor(companion-rig-studio): split workspace-pack from workspace.ts; mechanical split under T0 compatibility targeting <= 30,720 B per file with LF-only EOL and zero behavioral change." — bearing: constrains
- 8a97b42d0f (2026-12-02, commit): "R1 client: a keyless pack.json event now runs reconcile(). reconcile adopts catalog metadata (rawEntry, description, expose) for non-dirty items even when the clip bytes are unchanged." — bearing: supports
- 261201-epic-ws-companion-clip-v2-animation-system (2026-12-01, Cross-Child Decisions): "Compatibility tier: T0 transparent ((1854)=a): Authoritative v2 clip files live strictly in <pack>/clips-v2/<key>.clip2.json outside legacy clips/<key>.clip.json mutation targets." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/lib/companion-rig-studio-author/workspace-pack.ts, workspace.test.ts, optional pack-sync.ts/model check, and rebuilt embedded frontend bundle |
| scope.surface | internal | Rig Studio client PUT entry serialization and tests only; server validation and pack format unchanged |
| scope.new_public_symbol | no | internal buildPayload cleanup in workspace-pack.ts only |
| scope.new_type_contract | no | T0 client payload fix only |
| scope.test_surface | existing | companion_rig_studio_4pane_browser_test.go:29, frontend/src/lib/companion-rig-studio-author/workspace.test.ts:144-205, workspace-sync.test.ts:139, TestScriptLineStartMetadata |
| complexity.reuse_points | confirmed | buildPayload workspace-pack.ts:97-108; workspace.test.ts:189 already tests buildPayload unknown-field preservation |
| complexity.side_effect_risk | low | deleting derived kind and file from outgoing v2 entry aligns client with companion_pack_clip_v2_catalog.go:47-51 while keeping all unknown rawEntry fields |
| risk.correctness | low | exact server refusal and client spread chain verified line by line |
| risk.fit | low | isolated to Rig Studio v2 save payload; keeps workspace-pack.ts well below 30,720 B |
| risk.test | low | covered by Node unit test in workspace.test.ts and real Chromium TestCompanionRigStudio4PaneBrowser |
| risk.security_or_contract | low | T0; keeps server validation intact and respects cosmetic companion <= T1 cap |

## Phases

### Phase 1: Send only the stored fields when a clip is saved

- Prerequisite: start on a base that includes
  `261227-chore-browser-test-stale-expectations-and-fixtures#phase2` so
  `TestCompanionRigStudio4PaneBrowser` reaches the save step. Confirm the
  cause with `TestCompanionRigStudio4PaneBrowser` on the unchanged code, and
  pin the exact commit that introduced the derived-field leak in the Result.
- Remove the derived fields (`kind` and `file`) where the v2 save payload is
  built (`frontend/src/lib/companion-rig-studio-author/workspace-pack.ts:97-108`).
  Check every other caller that builds or carries `rawEntry` (new clip,
  v1-to-v2 upgrade at `workspace-pack.ts:148`, `pack-sync.ts:112,131`,
  duplicate, rename, save as) and list in the Result which ones were affected.
- Add a Node test in `frontend/src/lib/companion-rig-studio-author/workspace.test.ts`
  (beside `:189`) for `buildPayload`: `kind` and `file` from `rawEntry` are
  absent in the returned `entry`, while an unknown field (e.g. `future`) is kept.
- Verification:
  - From repo root: rebuild frontend (`node agents-plugin-tool/frontend/build.mjs`)
    and run `npm run --prefix agents-plugin-tool/frontend verify`.
  - From `agents-plugin-tool/`: run
    `go test -tags browser -run '^TestCompanionRigStudio4PaneBrowser$' ./internal/wsdashboard`
    with `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set (explicit
    `--- PASS`, no silent skip), and
    `WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -run '^TestScriptLineStartMetadata$' ./internal/wsdashboard`.
  - If the browser lane's allow-list (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`)
    has landed before close, remove `TestCompanionRigStudio4PaneBrowser`'s entry
    (otherwise note that in the Result).

### Result (4cc93e0748) - 2026-12-27

Landed: `buildPayload` (`workspace-pack.ts`) deletes `kind` and `file` from the
v2 PUT `entry`; unknown `rawEntry` fields are kept. One Node test added in
`workspace.test.ts`. The server check and pack format are unchanged.

Introducing commit: `55d676124a` (2026-12-02, v2 Studio workspace checkpoint). It
added the `...item.rawEntry` spread into the PUT entry together with
`rawEntry` on catalog-built items; the server refusal (`688dc48996`) and the
derived catalog fields (`7ae5be46d2`) were already in place.

Callers checked:
- Affected, covered by the fix: saving a catalog-loaded clip, a clip reconciled
  by `pack-sync.ts` (including string sentinel entries, which carry `file`),
  and the v1-to-v2 upgrade that keeps the older `rawEntry`.
- Not affected: the SSE-created item and `createNewV2Clip` (literal entries
  without either field), convert-v1 (no entry sent), undo/redo (clone only),
  legacy v1 `buildPutPayload`.
- The Studio has no clip-level duplicate, rename or save-as; "duplicate" is a
  keyframe operation.

Verification:
- Before the fix, `TestCompanionRigStudio4PaneBrowser` failed on the unchanged
  code with a 400 from `PUT .../clips-v2/legacy_wave`; after it, `--- PASS`.
- Frontend build and `npm run verify` exit 0 (node 5583 pass; test:node 2645
  pass, 3 skipped; 57 pass; contract ok).
- `go test ./internal/frontendcontract` ok; `TestBoardJSONGoldenParity`,
  `TestCSSClassesDoNotCollideAcrossModules`, `TestScriptLineStartMetadata` PASS.
- Review: full (correctness, fit, test, performance) over
  `d4cb6bd25f..4cc93e0748`, all clean, at tier medium (capped by the worker).

No browser-lane allow-list entry for this test exists in the tree, so none was
removed.
