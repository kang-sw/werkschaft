## Escalation signal

Applies **only** at `medium` tier: `code-review-lite` (always `medium`), or `code-review-correctness` / `code-review-performance` when clamped or dispatched at `medium` below their nominal `large` tier. Dispatch prompts name `Reviewer tier: medium | large`; apply this section only when the prompt assigns `Reviewer tier: medium` (or the wrapper is `code-review-lite`). When assigned `large`, or when a nominally `large` wrapper receives no `medium` assignment, omit the signal — uncapped `large` runs have no larger code-review tier.

When eligible and the actual diff changes concurrency, locking, lifecycle, or timeout/cancellation/retry-backoff behavior; durable storage, migrations, or cross-version compatibility; auth, credentials, ACLs, sandbox/write-confinement, or security boundaries; public API/wire/protocol contracts; or destructive operations, installers, process-control paths, or safety/circuit-breaker/abort heuristics, put this exact single line in the findings artifact, including a clean artifact:

`escalation: uncapped large review-handler required — <boundary; file:line evidence>`

Omit the line when none of those boundaries is present or when ineligible. This requests lead-dispatched `review-handler` review with `:large` reviewers unconstrained by the worker tier cap and clearance before merge; keeping the signal in clean artifacts prevents a clean verdict from hiding review-depth requirements. It does not change severity, the final status-and-path format, or scope selection.
