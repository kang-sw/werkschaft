---
title: "갤러리 풍경: 이미 들어간 장면들의 남은 손질"
related:
  261226-feat-gallery-scenery-finished-scenes-landing: its Result lists every follow-up with evidence. This ticket only collects them
---
# Follow-ups of the landed hand-made gallery scenes

## Background

`261226-feat-gallery-scenery-finished-scenes-landing` brought eight hand-made scenes to develop at `7d26871c08`. Its clearing review left 17 Minor findings and some notes. None blocks anything. They are kept here so that they are not lost. The hand-made scenes stay, (79), and are not part of the new Earth scenery.

This ticket is a collection, not a finished plan. Which items are worth doing is decided when somebody takes it up.

## Phases

### Phase 1: Repairs worth doing

In this order, each one on its own:

- M6: if a scene cannot start on a device, scenery turns off and the picker hides while the failing id stays stored. Another scene must stay selectable.
- M3: browser tests mount only pasture and thaw. A shader error in the other six scenes would pass.
- M9: scene time never wraps, so water in gyeonghoeru and gwangalli can turn streaky after 3 to 10 hours (calculated).
- Memory of heavy scenes is kept while the gallery is closed. Alps uses about 260 MiB of graphics memory, thaw about 116 MiB for shadows (computed).
- After every window resize the sky refines again although the weather has not changed: 146 extra frames.
- M12, M13: alps redraws its valley at each size while a window edge is dragged and refreshes its shadows while idle.

The other findings (M1, M2, M4, M5, M7, M8, M10, M11, M14 to M17 and the notes without a number) stay in the Result of the landing ticket and are looked at when the same files are touched.

Verification: each repair has its own check; no scene changes its picture, except where the item says so.
