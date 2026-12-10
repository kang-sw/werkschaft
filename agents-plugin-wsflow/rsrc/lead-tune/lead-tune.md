---
kind: print
---

# Workflow Tuning

Tune how the {{.SkillNamespace}} workflow runs using catalog-backed settings. Detailed knob explanations, scope precedence, judgments (`judge: tune-target`, `judge: proactive-propose`), model-tier reset rules, and proposal templates live in `{{.McpNamespace}}/infra.read(name: "wsflow-guide-config-tuning")`.

## Write gate

- Never edit shipped playbook text; tuning writes require your lead `session_key` and use only catalog-exposed writers or the committed repo-scope file `{{.McpNamespace}}/config.list` names.
- Confirm the exact proposal (knob, writer, selectors, scope, value) with the user before any write; never infer unstated values.
- Tune an `adapter_setting` knob (a setting the harness adapter running this session declares) as a scalar knob. Such knobs are listed only in sessions of the adapter that declares them; a request for another harness's adapter setting is tuned from a lead on that harness, so say so instead of writing it.

## On: invoke

1. **Primary path:** spawn or reuse bundled `wsflow-guide:small` (`authority: "read-only"`; send follow-ups via `{{.McpNamespace}}/mailbox.send`), naming your harness and the user's request so it inspects `config.list` plus `wsflow-guide-config-tuning` and drafts an explanation, Tuning Proposal, or Repo-Scope Proposal.
2. **Direct fallback:** when direct inspection is faster or spawning is unavailable, call `{{.McpNamespace}}/config.list(session_key: <lead key>)` and `{{.McpNamespace}}/infra.read(name: "wsflow-guide-config-tuning")` and draft it yourself.
3. **Own-catalog check:** before confirming any guide-drafted proposal with the user, verify its knob, writer, and selectors against your own `{{.McpNamespace}}/config.list` (the absent-adapter gate above applies here).
4. Follow the selected handler below using only catalog-provided writer and field metadata, or state that no catalog knob supports the request.

## On: explain knobs

Present the drafted knob explanation and scope options from `config.list` / `wsflow-guide-config-tuning` in the user's language, ask which values to set, and run the matching write handler only for explicit user choices.

## On: tune scalar knob

Applies to scalar knobs, `prompt.<pointId>` overrides, and `agents.tier` updates or resets (route repo-scope choices to `On: commit repo-scope setting`). Confirm the Tuning Proposal with the user. Call `config.tune` with the knob's id as `key`, your lead `session_key`, each selector the catalog exposes as chosen, and the confirmed value (or `reset: true`), then report the stored result.

## On: commit repo-scope setting

Confirm `repo_scope` is true and get user approval for the Repo-Scope Proposal. Write only the knob's `repo_key` entry in the repo-scope file `config.list` names (preserving existing entries) and propose an ordinary `{{.McpNamespace}}/git.commit` of it.
