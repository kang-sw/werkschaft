### Risk Rubric

Grade holistically and record tier, scale, and driving axes. **Low** is contained and caught normally; **Moderate** has verifiable impact; **High** is costly or hard to detect or reverse.

| Axis | Assess |
|---|---|
| Correctness | Subtle bugs ordinary tests miss: concurrency, edge cases, cross-cutting invariants. |
| Fit | Conflict with architecture, conventions, or known in-flight work versus an established pattern. |
| Test | Exercised paths or docs are low; indirect coverage is moderate; unverified behavior or self-rewritten tests alone are high. |
| Security or contract | Public interfaces, data contracts, security boundaries, or external consumer impact. |

- **Tier:** `medium` for low-to-moderate risk; `large` for any High axis or compounding moderates; **`xlarge` proactively for multiple Highs or one costly, irreversible contract or security High**.
- **Scale:** `large` when 2+ phases without Result land together or one cross-module phase has independent verification seams; `bounded` fits one worker context. `## Run`'s table governs.
