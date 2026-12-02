# Phase 2 remaining timer-site review

This review covers every direct Sleep, After, NewTimer, NewTicker, AfterFunc,
Tick, context.WithTimeout and context.WithDeadline call in test sources under
the four priority packages, regardless of build constraints. It includes
positive watchdogs outside the AST ratchet's narrow syntax. Paths are relative
to agents-plugin-tool. Identity is path, named function (including receiver),
normalized call and occurrence among identical calls. Closures belong to their
enclosing named function. These tables are tracked evidence (storage type 5),
not new exemptions or runtime state.

Phase 2 migrates the named publication/held-writer, readiness/proxy,
composer propagation and execution join/cancel families. The bounded sweep
retains independent historical fixture families below, with their actual
assertion and required repair recorded per site. Retention preserves default
and heavy correctness coverage while avoiding unrelated fixture/API redesign.
A legacy-B row is known synchronization debt, not a claim that its timer proves
ordering. Its existing exact baseline row stays ratcheted; this table permits
no additional raw timer. Unchanged sites outside those migrated families are
the narrow residual, rather than a package-wide exemption.

| Disposition | Retention reason / handoff |
|---|---|
| bounded | Existing positive completion/operation watchdog, or migrated CI-scaled select; retains result and channel semantics. Shared helper adoption remains local follow-up for unchanged independent fixtures. |
| legacy-B | Separate historical fixture's scheduling, stimulus or negative-observation debt. The row names the assertion and needed event/poll/cancellation repair. Keep correctness in its current lane; do not move this debt to timing merely to silence it. |
| observation | Explicit held-writer call-boundary observation; no acquisition callback exists, and cleanup releases and joins. |
| split | Mixed timer/state behavior. Phase 3 reviews the named elapsed comparison; default ordering/result assertions remain. |
| phase3 | Concrete real elapsed measurement handoff. No extraction was performed in Phase 2. |
| fixture | Deliberate child blocker, ended and joined by its parent rather than natural expiry. |

The ACP diagnostic watchdog only bounds optional failure evidence; it is not
an absence assertion. The shared ACP recovery condition now uses wstestutil
with its original 15s local maximum and a 45s CI maximum.

| Package | Remaining calls |
|---|---:|
| internal/wsagent | 259 |
| cmd/ws-mcp | 76 |
| internal/wsdashboard | 430 |
| internal/execjob | 18 |
| Total | 783 |

| Disposition | Calls |
|---|---:|
| bounded | 401 |
| fixture | 16 |
| legacy-B | 355 |
| observation | 1 |
| phase3 | 5 |
| split | 5 |

Artifacts:

- [phase2-remaining-wsagent-01.md](phase2-remaining-wsagent-01.md)
- [phase2-remaining-wsagent-02.md](phase2-remaining-wsagent-02.md)
- [phase2-remaining-wsagent-03.md](phase2-remaining-wsagent-03.md)
- [phase2-remaining-ws-mcp-01.md](phase2-remaining-ws-mcp-01.md)
- [phase2-remaining-wsdashboard-01.md](phase2-remaining-wsdashboard-01.md)
- [phase2-remaining-wsdashboard-02.md](phase2-remaining-wsdashboard-02.md)
- [phase2-remaining-wsdashboard-03.md](phase2-remaining-wsdashboard-03.md)
- [phase2-remaining-wsdashboard-04.md](phase2-remaining-wsdashboard-04.md)
- [phase2-remaining-wsdashboard-05.md](phase2-remaining-wsdashboard-05.md)
- [phase2-remaining-execjob-01.md](phase2-remaining-execjob-01.md)

Validation: one-to-one comparison against a Go AST enumeration confirmed
all identities, including duplicate occurrences. Production timer sites and
embedded non-Go fixture scripts are outside this source inventory. Re-enumerate
the eight call forms after future source edits and review changed assertions;
do not merely update line numbers or copy classifications.

Local review and repeated/race tests do not establish loaded Windows or Ubuntu
behavior. Phase 3 owns extraction and test-name mappings; none are claimed here.
