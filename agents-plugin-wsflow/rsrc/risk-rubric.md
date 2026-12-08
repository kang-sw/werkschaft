### Risk Rubric

Grade holistically; record tier/scale/driving axes. Low=contained/caught normally; Moderate=real but verifiable impact; High=costly/hard to
detect or reverse.
| Axis | Assess |
|---|---|
| Blast radius | Correctness, concurrency, invariants, affected users. |
| Ambiguity | Approach/diagnosis uncertainty. |
| Security/contract | Public/data/security/external boundary. |
| Coupling | Architecture/conventions/in-flight work fit. |
| Verification | Exercised path/docs low; indirect moderate; unverified/self-rewritten test alone high. |
medium: low/moderate; large: any High/compounding moderates; **xlarge: multiple Highs or one costly/irreversible contract/security High,
proactively**.
Scale large: 2+ phases without Result land together, or cross-module/layer phase with independent verification seams; bounded: one worker
context. Run table governs.
