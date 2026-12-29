---
title: "외부 메일 익스텐션 패널·프로토콜 및 데모 어댑터 (오피스 (126) 백로그 이관)"
related:
  261216-epic-global-panel-drawer-docking: parent epic context (fixed panel gallery and drawer docking for external mail)
---

# External Mail Extension Panel, Protocol, and Demo Adapter

## Background

Archived from Home Whiteboard topic `mail-extension` (originally handed over from Office `(126)`) per Owner decision `(10455)=a` on 2026-12-29 after remaining deferred since 2026-12-16 ("이건 회사 가서 계속할게요, 제가." on `(5374)`). Captures the settled Round 1–2 UX direction and deferred execution choice in `idea/` backlog so work can resume cleanly later without keeping an aging whiteboard topic open.

## Decisions

- **Round 1–2 UX scope (settled prior to handover from Office `(126)`):**
  - Build an external-email UI and extension protocol/demo adapter aligned with the global panel / drawer docking architecture (`261216-epic-global-panel-drawer-docking`).
  - Responsive layout: wide 3-pane layout collapsing to a `~640px` docked 1-pane layout.
  - Sandboxed HTML email rendering with **opt-in** remote image loading.
  - Optional AI mail reading and draft approval workflow (no unapproved autonomous sending).
  - UX calibrated against Korean corporate webmail patterns and references.
- **`(10455)=a` (2026-12-29):** Archive this discussion as an `idea/` backlog ticket and close the `mail-extension` whiteboard topic.

## Open Questions

- **`(5374)` [commented / deferred 2026-12-16]:** Execution order upon resuming this item:
  - `a)` (Previously recommended) Create an interactive HTML mockup first, apply UX redlines, then author the actionable mail protocol / demo adapter ticket.
  - `b)` Draft the interactive mockup and actionable ticket in parallel.
  - `c)` Skip the mockup and proceed directly to the actionable ticket.

## Phases

### Phase 1: Interactive UX mockup, mail extension protocol, and demo adapter (TBD)

Placeholder pending Owner resumption. When reactivated, settle `(5374)`, refine concrete protocol/adapter contracts and verification expectations, and promote through `todo/` -> `ready/`.
