### Risk Rubric

Grade holistically and record tier, scale, and driving axes. **Low** is contained and caught normally; **Moderate** has verifiable impact; **High** is costly or hard to detect or reverse.

| Axis | Assess |
|---|---|
| Blast radius | Correctness, concurrency, invariants, and affected users. |
| Ambiguity | Uncertainty in diagnosis or approach. |
| Security and contract | Public interfaces, data contracts, security, or external boundaries. |
| Coupling | Fit with architecture, conventions, and in-flight work. |
| Verification | Exercised paths or docs are low; indirect coverage is moderate; unverified or self-rewritten tests are high. |

- **Tier:** `medium` for low-to-moderate risk; `large` for any High axis or compounding moderates; **`xlarge` proactively for multiple Highs or one costly, irreversible contract or security High**.
- **Scale:** `large` when 2+ phases without Result land together or one cross-module phase has independent verification seams; `bounded` fits one worker context. `## Run`'s table governs.
