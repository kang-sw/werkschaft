---
title: 첫 실제 release 푸시에서 브라우저 CI 병행 시간 측정
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: prerequisite; Phase 3 calibrates the browser cap and creates this non-gating follow-up
---

# Measure the first real release push with overlapping browser CI

## Background

Decision (9929) in the related browser-lane ticket provides a durable place for
the review-sweep lead to record the first real `release/*` push after the
independent browser workflow lands. Qualifying-PR evidence belongs to that
ticket; this task measures the actual release cycle.

## Decisions

- The review-sweep lead owns the measurement, including identifying both runs
  and recording the result below. There are no open design decisions.
- The interim browser matrix cap is `strategy.max-parallel: 2`
  (`8ffe035893af`, conservative provisional pending v0.57.1 stabilization and
  final measured calibration; standalone run `52207779806` baseline `33m59s`
  with `long_tests=true`, no browser, is red, so the `<= 30m` final overlap
  assessment waits for stabilization and is not proof of browser contention).
  Phase 3 records its final calibration and run IDs before this prerequisite
  closes.
- The 30-minute cycle includes targeted preflight, push and the regular
  `ws-mcp CI verdict`. Browser completion is independent and adds no release
  gate. This task does not hold the prerequisite ticket open.
- If measurement calls for a cap adjustment, land it on `develop` for the next
  release. Keep the current release branch unchanged. If no cap can fit the
  cycle, escalate to the Owner before changing a trigger.
- Compatibility: T0 against v0.56.2; measurement and CI settings only.

## Constraints

- Follow `ai-docs/ship/ws.md`, Pre-Final-Gate CI, and
  `ai-docs/manuals/testing.md`, hosted browser CI.
- Observe the first genuine `release/*` push after landing; do not create a
  throwaway release or publish anything merely to collect this measurement.
- Preserve the independent browser workflow and the regular verdict's complete
  existing dependency set. Do not add a release blocker or an allow-list entry.
- Any proposed code change remains subject to the repository's review policy.

## Phases

### Phase 1: Record real release overlap and its release-cycle timing

1. Before targeted preflight, record its UTC start time and the exact release
   branch and SHA. Record the browser matrix cap from the workflow revision.
2. On the normal release push, identify the separate
   `ws-mcp-browser-ci.yml` push run and the exact-SHA regular
   `ws-mcp-ci.yml` dispatch or reusable successful run chosen by the ship flow.
   Record both run IDs, URLs, workflow revisions and tested SHAs.
3. Fetch job start/end times. Establish the actual overlap interval of browser
   matrix work and regular CI; include runner queue time in elapsed timing.
   Record the regular verdict's conclusion and completion time.
4. Compute elapsed time from targeted-preflight start through successful regular
   verdict. Report the seconds and whether the full cycle is at most 1800s.
   Also report push-to-verdict time and browser cap so the result is reproducible.
5. If the cycle exceeds 1800s due to browser contention, use the captured queue
   and job timings to choose a lower cap, validate its overlap on a qualifying
   PR, and land the adjustment on `develop` for the next release. Keep current
   release code unchanged. If no cap fits, ask the Owner before changing triggers.
   Attribute an unrelated failure with concrete job/log evidence rather than
   treating it as browser contention.
6. Append a Result with all evidence, any adjustment commit/review and final
   disposition. The review-sweep lead checks browser failures and files or
   updates their tracking tickets as usual; browser success is not a new
   publication prerequisite.

Verification: both runs and SHAs are identified, overlap is demonstrated from job
timestamps, elapsed arithmetic includes preflight and queueing, and the recorded
30-minute assessment has an evidence-backed disposition. No builds or tests are
required merely to record a successful observation.
