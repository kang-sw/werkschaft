---
title: "Rig Studio에서 기존 클립을 저장하면 서버가 거절하는 문제"
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: found while its fixture was repaired; its test proves the fix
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

Chain, read from the code (paths below `agents-plugin-tool/`):

- `internal/wsdashboard/assets/dashboard-companion-clip-v2.js:84`: `catalog()`
  adds `kind` and `file` to each entry.
- `internal/wsdashboard/assets/dashboard-companion-rig-studio-model.js:302-310`:
  the studio model keeps that object as `rawEntry`.
- `frontend/src/lib/companion-rig-studio-author/workspace-pack.ts:102-105`:
  the save payload spreads `rawEntry`.
- `internal/wsdashboard/companion_pack_clip_v2_catalog.go:49-52`: the server
  refuses an entry that carries `kind`.

The user cannot save an edit of an existing clip; the edit stays in the page
only. Not checked: whether a new clip or a duplicated clip takes the same path,
and which commit introduced the fault.

## Decisions

- (8681) The page stops sending `kind` and `file`; the server check stays. The
  server states that `kind` is derived from the clip key, so one place owns the
  value. Settled by the lead under the standing low-risk autonomy.
  Rejected: accept and ignore the two fields on the server, because a wrong
  `kind` from a client would then pass without a message.

## Constraints

- No change to the pack format on disk or to the server's answer codes (T0).
- Unknown fields of an entry that the studio does not know must still survive
  a save. `rawEntry` exists for that reason, so remove only the derived fields.
- Do not weaken `TestCompanionRigStudio4PaneBrowser`; it is the proof.

## Phases

### Phase 1: Send only the stored fields when a clip is saved

- Confirm the cause with the browser test on the unchanged code, and name the
  commit that introduced it.
- Remove the derived fields where the save payload is built. Check every other
  caller that builds an entry from `rawEntry` (new clip, duplicate, rename,
  save as) and list which ones were affected.
- Add a Node test for the payload: derived fields absent, an unknown field
  kept.
- Verification: `TestCompanionRigStudio4PaneBrowser` headless is green and its
  entry leaves the browser lane's list of known red tests; the frontend verify
  run and `TestScriptLineStartMetadata` with `WS_REQUIRE_FRONTEND_BUILD=1`
  pass.
