---
title: "리뷰: 큰 브랜치를 크기에 따라 나눠서 검토하기"
---

# Split large branch reviews by size

## Background

In mid-December 2026 a review of 153 changed files exhausted the context of its reviewers, because every lens received the whole range. Range sweeps now route each merged unit separately (`agents-plugin-wsflow/rsrc/review-handler/review-handler.md:67`). A single-branch review still sends the full range to all four lenses (`:47`), so a large branch can hit the same limit.

This changes how a shipped workflow behaves for every project, so the Owner decides whether it is worth it.

## Open Decision Queue

Last ID: (8604)

- (8603) [open] [policy] Should a large branch review be split automatically?
  - a: Split above a size limit. Each lens is run once per group of related paths, and one integration reviewer looks at the joins. Large branches cost more reviewer runs, but no reviewer runs out of room.
  - b: Keep one pass and let the handler warn the lead when the range is above the limit. It costs nothing extra, and the lead decides case by case.
  - Recommendation: b first. Only one such failure is on record, and a split can miss faults that span two groups.
- (8604) [open] [technical] Measure the limit in changed lines and files together over files alone - one generated file can be larger than a hundred small ones.

## Phases

### Phase 1: Handle branch reviews above the size limit

Acceptance:

- The review handler's text states the limit and the chosen behavior in terms any project can use.
- A branch below the limit is reviewed exactly as today.
