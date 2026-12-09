---
key: dogfood-surprises-mandatory-report
priority: 85
updated_at: 2026-12-09T04:30:00Z
visible: true
expose_to_workers: true
reason: owner decision (3061)=a
---

Workers must never silently work around `ws` tool bugs, schema or flag surprises, or workflow friction. If a fix is small and strictly within the assigned scope, make it; otherwise keep the branch clean and always include a `dogfood_surprises:` entry in the final report with the tool or command, symptom, and workaround used, even when unblocked. Never create an `idea/` ticket for it; the lead must act immediately in parallel.
