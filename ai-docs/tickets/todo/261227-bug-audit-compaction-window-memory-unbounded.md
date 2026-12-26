---
title: "감사 로그: 큰 압축 구간을 동시에 읽으면 메모리를 많이 씀"
related:
  261226-bug-audit-call-archive-scan-and-latency-observability: landed the page scan slots this ticket extends; its Phase 3 Result holds the measurements
  261226-feat-audit-metrics-separation-and-base64-collapse: changes the same store; start after it lands
---

# Concurrent large compaction-window reads have no memory limit

## Background

`261226-bug-audit-call-archive-scan-and-latency-observability` (landed as
`e2ba257c88`) limits page reads that open archives to four store-wide slots
(`page_slots.go`). The limit covers `ReadPage` only. `CurrentWindow`, which reads
the events since the last compaction, and `Store.View` have no limit.

Measured in that ticket's Phase 3 fixture on the Mac, four rounds, heap growth
with four concurrent readers:

- Four 80 MiB compaction windows: about 380-430 MiB, the same before and after
  that change.
- Archived search with 1 MiB bodies: heap growth level with the base, but the
  memory held from the OS was higher on the branch (521 and 522 MiB against 503
  and 464 MiB). The reason was not looked into.

The numbers come from a small test heap, not from the live daemon.

## Decisions

Technical item settled by the lead under the Owner's standing low-risk autonomy.

- (8651) Limit concurrent large `CurrentWindow` reads with the same kind of
  store-wide slots as `ReadPage`, instead of cutting the window's content. The
  answer stays complete; a reader over the limit waits.
  Rejected: a byte limit that returns a partial window, because callers use the
  window as the full state since the last compaction.

## Constraints

- RAW, live-ring and cached reads never wait for a slot.
- A waiting reader must stop waiting when its request is cancelled, and must not
  hold a slot while it waits for another one.
- No on-disk or API change (T0).
- Before the change, read `archives_opened` and `bytes_inflated` of slow `/audit`
  entries on the live daemon, which the earlier ticket left as a follow-up. If
  large windows do not occur in practice, record that and close this ticket.

## Phases

### Phase 1: Limit concurrent large window reads

- Find who calls `CurrentWindow` and `Store.View`, and how large real windows get.
- Apply the slot rule of (8651) to `CurrentWindow`; state for `Store.View` whether
  it needs the same.
- Find out why the 1 MiB archived search holds more memory from the OS than before,
  or record that it could not be reproduced.

Verification:

- The `window-80MiB` case of the Phase 3 fixture is the measure: heap growth with
  four concurrent readers falls clearly below 380 MiB, compared with the base in
  the same run.
- Tests count slots and operations, never elapsed time.
- Cancelling a waiting reader frees nothing twice and leaves the other readers
  successful.
