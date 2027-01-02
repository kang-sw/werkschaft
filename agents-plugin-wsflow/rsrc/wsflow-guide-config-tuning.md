---
guide_summary: Config discovery, scope precedence, config.tune contract, prompt overrides, model tiers, repo-scope settings, and tuning proposals.
---

# Config Discovery and Workflow Tuning

Reference for inspecting live configuration, explaining workflow knobs, and
drafting tuning or repo-scope proposals. **Only the lead executes writes**
(`config.tune`, repo-scope file edits, and commits require lead authority);
read-only delegates inspect live config and return cited explanations or
proposals for the lead to verify and confirm with the user.

## Discovery and Scope Precedence

- Treat `config.list` as the source of knob ids, the `config.tune` write
  contract, field options, current values and scopes, what each knob's values
  do and cost (its description), `repo_scope`, `repo_key`, and the repo-scope
  file's path and shape.
- Use `config.get` to resolve one or more keys through the layered scope
  chain: `session` > `project` > `repo` > `global` > `builtin`.
- Storage scopes the user can choose:
  - `session`: this work stream only; gone when it ends.
  - `project`: this project on this machine; persists.
  - `repo`: the whole team, through the committed repo-scope file; only for a
    knob whose `repo_scope` is true.
  - `global`: all of the user's projects. A global-only knob takes only this
    scope; say so.
  - `builtin`: code-default floor when no scope sets the key.
- When the user names no scope, suggest `session` for a one-off request and
  `project` for a stated standing preference.

## Write Contract and Value Rules

- Tune only through catalog writer tools (`config.tune`) using only
  catalog-provided writer and field metadata, or, for a team-wide setting,
  through an ordinary commit of the repo-scope file `config.list` names; never
  edit shipped playbook text to change behavior.
- Confirm the exact change — knob, writer, selector fields, storage scope, and
  new value/text — with the user before any write.
- Write only a value the user chose explicitly. A request that names no value
  gets the knob explanation instead of an inferred change.
- Name values exactly as `config.list` accepts them; gloss `off`/`ask`/`auto`
  as skip/recommend/require.
- Tune an `adapter_setting` knob (a setting the harness adapter running the
  session declares) as a scalar knob. Such knobs are listed only in sessions
  of the adapter that declares them; a request for another harness's adapter
  setting is tuned from a lead on that harness, so say so instead of writing
  it.

## Explaining Knobs

1. Identify the catalog knobs the request bears on from `config.list`.
2. For each, explain in the user's language what it controls, each accepted
   value and what it does, what lowering it loses, and its cost hint,
   translated from its `config.list` description; then its current value and
   the scope that value comes from.
3. Explain the scopes above (`session`, `project`, `repo`, `global`) and
   suggest a default scope when the user named none.
4. Ask which values to set before proposing or executing a write.

## Knob Kinds and Model-Tier Rules

| Kind | Knob and value | Selectors | Report |
|---|---|---|---|
| scalar | The knob, and the value the user chose from its catalog `value` field. | The scope the user named, otherwise one suggested by `On: explain knobs` and confirmed; the harness the user named when the catalog exposes a harness selector (omitted, the write applies to this session's harness only). | The stored value and scope. |
| layered slot map (`review.rules.<slot>`, `preference.<slot>`) | A single-segment lowercase slot key (`[a-z0-9][a-z0-9_-]*`) and verbatim rule/preference text. An empty string (`""`) tombstones and hides an inherited slot without touching lower scopes; `reset: true` removes the selected scope's entry so lower scopes show through. | `scope` (`session`, `project`, `repo`, `global`; default `project` for `review.rules.<slot>`, `global` for `preference.<slot>`; no harness selector). | The slot key, stored text (or hidden/reset state), and winning scope. |
| prompt override | A `prompt.<pointId>` knob listed in `config.list`; no other point id is valid, so if none matches, show prompt knobs and ask. The value is override text drafted or restated for user approval, proposing concise text when the user's desired wording is clear. State the model: a stored override replaces that point's seed block for the matching `(pointId, harness)`; a point shipped with an empty seed contributes new text at that point rather than replacing shipped guidance. | Every exposed selector field, including `harness` or `scope` when present; for harness, the option that applies across all harnesses unless the user names one. | The stored knob, harness, and scope; it applies at the next playbook render, not retroactively. |
| model tier | `agents.tier`, with a `value` object of the required `tier` plus optional `backend`, `model`, and `effort`. An empty or `none` effort clears only effort and does not reset the alias. | Optional `harness` and scope from the catalog metadata. | Any warnings the write or reset returns; the tier and, when returned by the writer/catalog, its resolved backend/model. |

## Layered Review Rules, Preferences, and Watermarks

- **`review.rules.<slot>`:** Governs `review-router:small` across code reviews, range sweeps, and ticket Sage reviews through five built-in slots (`default_posture`, `high_risk`, `lenses`, `sage`, `sweep`) plus any custom slots. Overrides layer per slot (`session > project > repo > global > builtin`); set `value: ""` to hide an inherited slot at a higher scope or `reset: true` to clear a scope's override.
  - **Kill-switches:** `review_phase`, `sage_review`, and `sage_review_design` remain 0-cost deterministic `off` kill-switches (`review_phase: full` acts as a direct 4-lens `:large` floor).
  - **Precedence vs `ai-docs/_review.local.md`:** `review.rules.*` governs scope, lens, Sage, and sweep routing; `ai-docs/_review.local.md` retains project-local `Blocked Paths`, `Checklist`, `Landing Lens`, `Review Phases`, and `exclude:` pathspecs.
  - **Repo-scope example (`.ws-workflow/config.json`):** commit per-slot overrides under `overrides`:
    ```json
    {
      "overrides": {
        "review.rules.default_posture": "Docs, test-only, and 1-2 file mechanical changes -> skip; multi-file logic -> lite; high-risk -> selective :large.",
        "review.rules.custom_guard": "Database migration scripts always require selective correctness review."
      }
    }
    ```
- **`preference.<slot>`:** Layered standing user preference slots across `session > project > repo > global`, injected into lead prompts per slot (use `value: ""` to tombstone an inherited slot or `reset: true` to remove a scope entry).
- **`review.watermark_*`:** Controls post-merge range sweep cadence and enforcement: `review.watermark_merges` (merge count threshold), `review.watermark_lines` (diff line threshold), and `review.watermark_mode` (`nudge` default, `require`, or `off`).

- Model-tier reset: when the user wants a selected project or global scope to inherit its mapping again, offer reset; it removes only that scope's selected `(tier, harness)` alias. After confirmation, call `config.tune` with `reset: true` and `value` containing only `tier`, retaining the selected `harness` and `scope`.
- The writer refuses a `backend` that names another harness in a harness's own slot and points to `agent.tier_routing`; tune that cross-harness case there.

## Repo-Scope Settings

1. Confirm the knob's `repo_scope` is true; otherwise say it cannot be set
   team-wide and offer `project` or `global` scope.
2. Draft the edit to the repo-scope file at the `config.list` path in its
   listed shape: add or change only the knob's `repo_key` entry, choosing one
   listed harness bucket when the key offers several, and keep every existing
   entry; create the file when it does not exist.
3. If the knob's current value comes from `session` or `project` scope, say
   that value keeps winning on this machine until it is reset.
4. Confirm the `Repo-Scope Proposal` with the user before the lead writes the
   file and proposes an ordinary `git.commit` of it.

## Judgments

### judge: tune-target
- The language the user wants responses in (for example "answer me in Korean") -> scalar knob `workflow.lang`, with the language name as the value.
- Review strictness, routing thresholds, skip rules, lens selection, ticket Sage routing, or range-sweep routing -> layered slot map `review.rules.<slot>` (or `review_phase`, `sage_review`, `sage_review_design` `off` kill-switches); for team-wide defaults -> commit `.ws-workflow/config.json` repo-scope overrides.
- Post-merge sweep cadence, merge/line thresholds, or watermark enforcement mode -> `review.watermark_*` (`review.watermark_merges`, `review.watermark_lines`, `review.watermark_mode`).
- Layered standing preferences, communication style, terminology, or wording conventions -> layered slot map `preference.<slot>` or prompt override (`UserPreferenceSection`).
- Prompt wording or a named manual section -> prompt override for that named override point.
- A named value for a named scalar knob (for example `"workflow.prefer_subagent"`, a Sage review stage, `review_phase`, `bootstrap_alarm`, or an `adapter_setting` knob) -> scalar knob; for the repo scope -> commit repo-scope setting.
- A named tier with a named model or backend -> model tier (`agents.tier`).
- How heavy, slow, costly, or thorough the workflow is, a request spanning several knobs, or one with no clear knob or value -> explain knobs.
- A request no catalog knob bears on -> unsupported axis.

### judge: proactive-propose
Propose a tune without being asked when the user states a standing preference about how the workflow runs (for example "you delegate too much"), as opposed to a one-off instruction for the current task. Name the knob and the concrete change, then write only after confirmation; if declined, make no change and report that tuning was not updated.

Do not propose tuning for a one-off task instruction or for a question that only needs a direct answer.

## Templates

### Tuning Proposal

```text
knob:      <catalog knob id>
writer:    <catalog writer tool>
selectors: <selected catalog selector fields, or n/a>
scope:     <selected catalog storage scope, or n/a>
change:    <new prompt text or catalog value>
```

### Repo-Scope Proposal

```text
knob:   <catalog knob id>
file:   <repo-scope path from config.list>
change: <key>: <old value or absent> -> <new value>
commit: <proposed commit subject>
```
