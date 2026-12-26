---
title: "wsagent 테스트 픽스처의 시점 경쟁 3건으로 전체 패키지 실행이 가끔 실패함"
related:
  261226-bug-worker-final-result-lost-before-child-checkpoint: its worker measured these races on its branch and on the base
---

# Three fixture races make the full wsagent package run fail now and then

## Background

Three full runs of `agents-plugin-tool/internal/wsagent` on Linux were never fully green:
each had one failed test, or stopped at a panic, out of about 4,050. The worker of
`261226-bug-worker-final-result-lost-before-child-checkpoint` repeated the failures on its
branch and on the base with equal counts. They occur on both sides at about the same rate, so
they are faults of the fixtures or of what they start, and not of that fix.

| Race | Rate, branch / base |
|---|---|
| `TestRouterExplore*`: "holder scan is not complete" | 27/2160, 31/2160 |
| `TestPiRPCEffortRunnerSilent*`: the setup wait ends with `prompts=0` | 28/3200, 38/3200 |
| Panic "no holder gs-shard1-1"; the stack is only in test code | seen twice on the base |

Effect: a range sweep that runs the full suite can go red with no fault in the range, and each
such red costs a rerun and a comparison with the base.

## Decisions

- (8650) Repair the race in the fixture, or in the product if the wait exposes a real gap.
  Rejected: a retry around the tests or a longer wait, because both hide the next real fault.

## Constraints

- Causal barriers only, no sleeps and no longer budgets, as the testing manual says.
- Targeted runs only; the unfiltered package runs once at the end, without `-race`.

## Phases

### Phase 1: Remove the three races

For each race: name the event the fixture should wait for, wait for it, and show the rate
before and after.

Verification:

- Each group passes 3,000 repetitions under load, on the same host and with the same load as a
  base run that shows the failure.
- One full package run is green.
- For the panic, the fixture fails with a readable message if the holder is really missing.
