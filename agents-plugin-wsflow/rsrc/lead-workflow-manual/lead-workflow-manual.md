---
kind: print
includes:
  - wsflow-on-invoke
  - user-preferences
  - wsflow-asking-and-discussion
  - explanations
  - spawning-helpers
  - wsflow-tiers
  - tier-table
  - wsflow-lookups-and-artifacts
  - guide-lookups
  - notes-and-agenda
  - alerts-and-peers
  - wsflow-git-and-worktree
  - native-spawn-binding
  - ticket-section
  - delegate-section
  - run-section
  - risk-rubric
  - review-section
variables:
  - WorkflowLang
  - ExploreAgent
  - SpawnIdiom
---
# Workflow Manual

> **Session invariant:** keep `session_key` verbatim across compaction. After compaction or continuation, before any other workflow action, invoke `{{.SkillNamespace}}:lead-revive` once with that key.
