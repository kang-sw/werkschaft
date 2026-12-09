---
kind: print
---

# Workflow Tuning

Topic: tune how the {{.SkillNamespace}} workflow runs to the user's stated preference.

## Invariants

Scope
- Tune only through catalog writer tools, or, for a team-wide setting, through an ordinary commit of the repo-scope file `config.list` names; never edit shipped rsrc playbook text to change behavior.
- Confirm the exact change — knob, writer, selector fields, storage scope, and new value/text — with the user before any write.
- Write only a value the user chose explicitly. A request that names no value gets the knob explanation instead of an inferred change.
- Tuning tools are lead-only and require the lead `session_key`; a delegate or leaf key cannot tune. For global-only workflow preferences, use the writer's lead `session_key` only as authority.

Surface
- Treat `config.list` as the source of knob ids, the `config.tune` write contract, field options, current values and scopes, what each knob's values do and cost (its description), `repo_scope`, `repo_key`, and the repo-scope file's path and shape.
- Name values exactly as `config.list` accepts them; gloss `off`/`ask`/`auto` as skip/recommend/require.
- Tune an `adapter_setting` knob (a setting the harness adapter running this session declares) as a scalar knob. Such knobs are listed only in sessions of the adapter that declares them; a request for another harness's adapter setting is tuned from a lead on that harness, so say so instead of writing it.

## On: invoke

1. Call `{{.McpNamespace}}/config.list(session_key: <lead key>)`.
2. If the user states a standing workflow preference but does not explicitly ask to tune, apply `judge: proactive-propose` before selecting a handler.
3. Apply `judge: tune-target` to route the request.
4. Follow the selected handler using only catalog-provided writer and field metadata.

## On: explain knobs

1. Identify the catalog knobs the request bears on.
2. For each, explain in the user's language what it controls, each accepted value and what it does, what lowering it loses, and its cost hint, translated from its `config.list` description; then its current value and the scope that value comes from.
3. Explain the scopes the user can choose:
   - session: this work stream only; gone when it ends.
   - project: this project on this machine; persists.
   - repo: the whole team, through the committed repo-scope file; only for a knob whose `repo_scope` is true.
   - global: all of the user's projects. A global-only knob takes only this scope; say so.
   When the user names no scope, suggest session for a one-off request and project for a stated standing preference.
4. Ask which values to set. Run the matching handler for each value the user chooses.

## On: tune scalar knob

The prompt override and model tier routes run this flow too; the table gives each kind's knob, value, selectors, and report.

1. Map the request to the kind's knob and value.
2. Choose its selectors, using `n/a` for any the catalog does not expose. For a scalar knob or prompt override, a repo-scope choice goes to `On: commit repo-scope setting` with that value.
3. Confirm the Tuning Proposal with the selected fields.
4. Call `config.tune` with the knob's id as `key`, `session_key`, each selector the catalog exposes as chosen, and the value.
5. Report per the table.

| Kind | Knob and value | Selectors | Report |
|---|---|---|---|
| scalar | The knob, and the value the user chose from its catalog `value` field. | The scope the user named, otherwise one suggested by `On: explain knobs` and confirmed; the harness the user named when the catalog exposes a harness selector (omitted, the write applies to this session's harness only). | The stored value and scope. |
| prompt override | A `prompt.<pointId>` knob listed in `config.list`; no other point id is valid, so if none matches, show prompt knobs and ask. The value is override text drafted or restated for user approval, proposing concise text when the user's desired wording is clear. State the model: a stored override replaces that point's seed block for the matching `(pointId, harness)`; a point shipped with an empty seed contributes new text at that point rather than replacing shipped guidance. | Every exposed selector field, including `harness` or `scope` when present; for harness, the option that applies across all harnesses unless the user names one. | The stored knob, harness, and scope; it applies at the next playbook render, not retroactively. |
| model tier | `agents.tier`, with a `value` object of the required `tier` plus optional `backend`, `model`, and `effort`. An empty or `none` effort clears only effort and does not reset the alias. | Optional `harness` and scope from the catalog metadata. | Any warnings the write or reset returns; the tier and, when returned by the writer/catalog, its resolved backend/model. |

- Model-tier reset: when the user wants a selected project or global scope to inherit its mapping again, offer reset; it removes only that scope's selected `(tier, harness)` alias. After confirmation, call `{{.McpNamespace}}/config.tune` with `reset: true` and `value` containing only `tier`, retaining the selected `harness` and `scope`.
- The writer refuses a `backend` that names another harness in a harness's own slot and points to `agent.tier_routing`; tune that cross-harness case there.

## On: commit repo-scope setting

1. Confirm the knob's `repo_scope` is true; otherwise say it cannot be set team-wide and offer project or global scope.
2. Draft the edit to the repo-scope file at the `config.list` path in its listed shape: add or change only the knob's `repo_key` entry, choosing one listed harness bucket when the key offers several, and keep every existing entry; create the file when it does not exist.
3. If the knob's current value comes from session or project scope, say that value keeps winning on this machine until it is reset.
4. Confirm the Repo-Scope Proposal.
5. Write the file and propose an ordinary commit of it.

## On: unsupported axis

State that the request is not a supported tuning knob today.

## Judgments

### judge: tune-target
- The language the user wants responses in (for example "answer me in Korean") -> scalar knob `workflow.lang`, with the language name as the value.
- User standing preferences, communication style, terminology, or wording conventions -> prompt override (`UserPreferenceSection`).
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
