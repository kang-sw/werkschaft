---
description: Implement the assigned change and verify its behavior.
kind: render
delegates: true
role: implementer
tier: medium
tier-role: implementer
tier-parent: implement:*
tier-hidden: true
variables:
  - RoleModel
  - PlanPath
  - VerificationHint
  - ResultExpectations
  - CommitRangeHint
---
# Implementer (Deprecated)

This playbook is deprecated and retained only for backward compatibility.
Call `{{.McpNamespace}}/playbook.read(name: "delegate-implementer", session_key: <your key>)`
and follow its instructions instead.
If the task block or render names a plan file or verification hint, read and
follow it as your brief (never edit the plan file).

## Rendered Inputs

- Plan: {{.PlanPath}}
- Verification: {{.VerificationHint}}
- Result: {{.ResultExpectations}}
- Commit range: {{.CommitRangeHint}}
