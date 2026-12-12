---
name: lead-ship
description: Ship, release, publish, tag, or deploy a configured project from its `ai-docs/ship` config. The release gate and Final Gate approval stay with the lead and the user; a delegating release sublead runs the release, stops at the Final Gate, and publishes once approved.
---

<ws-preload playbook="lead-ship">
# Ship

Call `wsflow/playbook.read(name: "lead-ship")` and execute the returned procedure
inline against the current user request. If the playbook cannot be loaded, stop
and report that blocker.
</ws-preload>
