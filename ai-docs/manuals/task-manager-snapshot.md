---
summary: Wire contract, polling, caching, status semantics, and platform limits for GET /api/tasks/snapshot
---

# Task Manager Snapshot API

Developer reference for `GET /api/tasks/snapshot`. It is read-only, omits
command lines and arguments, adds no config toggle, and reports the daemon's
own host. See [release-compatibility.md](release-compatibility.md) Row 133.

## Endpoint, Auth, and Errors

Responses use `application/json` with `Cache-Control: no-store` and
`X-Content-Type-Options: nosniff`. Access matches `GET /api/locks/metrics`
signed-in local-viewer parity, including authorized in-process `daemon.curl`
GET requests. Requests must arrive from a loopback peer with a loopback `Host`
and carry the localhost login cookie. The route sits on the non-local refusal
list and never exempts auth. A screenshot render cookie alone gets `401`.

| HTTP | Body | Condition |
|---|---|---|
| `403` | `{"code":"forbidden"}` | Non-local peer or `Host`, even with a LAN token or local cookie |
| `401` | `{"error":"login_required"}` | Missing or invalid localhost cookie, or screenshot cookie only |
| `405` | `{"code":"method_not_allowed"}` (`Allow: GET`) | Method other than `GET` (including `HEAD`, `POST`), `Sec-Fetch-Site` outside empty/`same-origin`/`none`, or non-empty `Origin` mismatching `http://<Host>` |
| `400` | `{"code":"bad_processes"}` or `{"code":"bad_history"}` | Flag value outside empty, `"0"`, or `"1"` |
| `503` | `{"code":"unavailable"}` | Collector closed during shutdown or startup rollback |

## Query Flags, Polling, and Caching

Both flags are independent and accept empty (default), `"0"`, or `"1"`.

| Flag | Default | `"0"` | `"1"` |
|---|---|---|---|
| `processes` | `"1"` | Host-only, skips process collection, omits `processes`, `total_processes`, `truncated`, `attribution`, `process_status`, `process_ts` | Includes process tree fields |
| `history` | `"0"` | Omits `history` | Includes `history` |

Poll `?history=1` on open, `?processes=0` every 2s for host updates, and the
default path every 4s for host and process updates.

The collector stays idle with zero background work until the first request.
Host and process samples reuse independently for 1 second after completion, and
concurrent callers share an in-flight collection. `history` is built per caller
after collection, so one shared sample serves both `history=0` and `history=1`.
After 30 seconds without requests, the active view is detached so later calls
open a fresh view. An in-flight call can still write to that detached view,
which later callers never read, and closes it when the last caller returns.

There is no `age_ms` field. Derive age from `host.ts` and `process_ts` (epoch
ms). Those timestamps can differ in one response because host and process
samples reuse independently.

## History Series

With `history=1`, `history.aggregate` returns up to 12 native 5-second buckets
from the daemon's 24-hour host ring over `(now - 60s, now]`, oldest first, with
`aggregate_step_ms` equal to `5000`. Buckets are verbatim with no averaging,
and missing buckets stay absent. `gap_before` is omitted when `false` and
`true` when the gap after the prior written bucket exceeds 20 seconds.
`disk_validity_known` is always `false` because the ring stores unavailable
disk rates as `0`, so `0` can mean unavailable. With no ring, `aggregate` is
`[]` and `aggregate_step_ms` is `5000`.

`history.live` keeps up to 60 samples from open time over `(now - 60s, now]`,
oldest first. Core percentages round to 0.01% and cap at 512 cores. A backward
wall-clock jump clears `history.live`. After a 30-second idle release,
`history.aggregate` persists from the daemon ring while `history.live` starts
fresh from the new view.

## Wire Schema

All timestamps are Unix epoch milliseconds (`int64`).

### Snapshot and `capabilities`

| Field | Type | Omitted | Values or meaning |
|---|---|---|---|
| `capabilities` | `object` | never | Platform capability flags |
| `host` | `object` | never | Latest host sample |
| `processes` | `Process[]` | `processes=0` | At most 200 rows, including summaries |
| `total_processes` | `int` | `processes=0` | Deduplicated host process count before selection |
| `truncated` | `bool` | `processes=0` | `true` when any row is omitted or folded |
| `attribution` | `string` | `processes=0` | `"complete"` or `"degraded"` |
| `process_status` | `string` | `processes=0` | `"ok"`, `"failed"`, or `"unsupported"` |
| `process_ts` | `int64` | `processes=0` | Process pass start time (epoch ms) |
| `history` | `object` | `history=0` | Trailing 60s series |
| `capabilities.disk` | `bool` | never | `true` on `linux`/`windows`, `false` on `darwin`/others |
| `capabilities.gpu` | `bool` | never | Always `false` in V1 |
| `capabilities.vram` | `bool` | never | Always `false` in V1 |
| `capabilities.handles` | `string` | never | `"handle"` on `windows`, `"fd"` on Unix/others |

### `host`

| Field | Type | Unit or values | Nullable |
|---|---|---|---|
| `os` | `string` | `runtime.GOOS` | no |
| `core_count` | `int` | Last known online logical CPUs (`0` if unknown, uncapped) | no |
| `daemon_pid` | `int` | Daemon PID | no |
| `daemon_threads` | `int` | Count | yes |
| `daemon_handles` | `int` | FD or handle count | yes |
| `uptime_s` | `uint64` | Whole seconds | yes |
| `cpu_pct` | `float64` | Percent of total host capacity (`0`–`100`) | yes |
| `mem_pct` | `float64` | Percent | yes |
| `mem_used_bytes` | `uint64` | Bytes | yes |
| `mem_total_bytes` | `uint64` | Bytes | yes |
| `swap_used_bytes` | `uint64` | Bytes (no swap or pagefile is measured `0`) | yes |
| `swap_total_bytes` | `uint64` | Bytes (no swap or pagefile is measured `0`) | yes |
| `disk_read_bps` | `float64` | Bytes/s | yes |
| `disk_write_bps` | `float64` | Bytes/s | yes |
| `ts` | `int64` | Sample time (epoch ms) | no |
| `core_pct` | `(float64 \| null)[]` | Per-core `%` (`0`–`100`, 0.01% step), max 512, `[]` if none online | elements |
| `net_rx_bps` | `float64` | Whole bytes/s | yes |
| `net_tx_bps` | `float64` | Whole bytes/s | yes |
| `status` | `object` | `cpu`, `cores`, `memory`, `swap`, `disk`, `network`, `uptime`, `threads`, `handles` -> `"ok"`, `"warming"`, `"failed"`, `"unsupported"` | no |

### `history` and `aggregate[]`

| Field | Type | Omitted | Unit or values |
|---|---|---|---|
| `aggregate` | `SeriesPoint[]` | never | Up to 12 native 5s buckets, oldest first |
| `aggregate_step_ms` | `int64` | never | `5000` |
| `disk_validity_known` | `bool` | never | Always `false` |
| `live` | `LivePoint[]` | never | Up to 60 points since open, oldest first |
| `aggregate[].gap_before` | `bool` | when `false` | `true` when gap after prior bucket exceeds 20s |
| `aggregate[].ts` | `int64` | never | Bucket start (epoch ms, multiple of `5000`) |
| `aggregate[].cpu_pct` | `float64` | never | Percent (`float32` ring precision) |
| `aggregate[].mem_pct` | `float64` | never | Percent (`float32` ring precision) |
| `aggregate[].disk_read_bps` | `float64` | never | Bytes/s (`float32`, `0` may mean unavailable) |
| `aggregate[].disk_write_bps` | `float64` | never | Bytes/s (`float32`, `0` may mean unavailable) |

Each `live[]` item has `ts`, `core_pct`, `net_rx_bps`, and `net_tx_bps` with
the same types and units as `host`.

### `processes[]`

| Field | Type | Omitted | Unit or values |
|---|---|---|---|
| `pid` | `int` | never | Real PID, or negative synthetic ID for summaries |
| `ppid` | `int` | never | Real parent PID, owner PID, or common parent / `0` (top-level summary) |
| `root` | `bool` | when `false` | `true` when no listed row is its parent |
| `name` | `string` | never | Valid UTF-8 up to 128 bytes, equals `role` on summaries |
| `state` | `string` | never | Valid UTF-8 up to 24 bytes, `""` on Windows and summaries |
| `role` | `string` | never | `""`, `"ws-mcp"`, `"agent"`, or `"exec"` |
| `summary` | `bool` | never | `true` for folded summary rows |
| `child_count` | `int` | never | `0` for real rows, folded process count for summaries |
| `cpu_pct` | `float64 \| null` | never | `%` of total host (`0`–`100` real, unclamped sum on summaries) |
| `rss_bytes` | `uint64 \| null` | never | Bytes |
| `io_read_bps` | `float64 \| null` | never | Bytes/s |
| `io_write_bps` | `float64 \| null` | never | Bytes/s |
| `handles` | `int \| null` | never | FD count on Unix, handle count on Windows |
| `status` | `object` | never | `cpu`, `rss`, `io`, `handles` -> `"ok"`, `"warming"`, `"failed"` (`io` covers read and write) |

## Status Reliability, Platform Limits, and Tree Semantics

Treat `null` as unavailable and keep it distinct from a measured `0` (status
`"ok"`). Rates report `"warming"` on first sample or counter rollback.
`host.status.cores` is `"ok"` once any core produces a delta, while offline,
new, or reset slots stay `null`. Supported OSes default unmeasured fields to
`"failed"`, and other OSes report `"unsupported"` with `processes: []` and
`attribution: "degraded"`. Per-process delta tracking covers up to 16,384
processes (tagged first), leaving overflow untagged rows `"warming"`.

| Platform | Consumer-visible limits |
|---|---|
| `darwin` | Host disk is `"unsupported"` (`capabilities.disk: false`). Other-user processes return `null` metrics on refusal. Most live rows report state `"running"`. CPU handles Rosetta and native mode. Network skips virtual duplicates. |
| `linux` | Hidden or other-user rows may keep identity only with `null` metrics, and I/O or FD counts may refuse. Network prefers hardware links and falls back to non-virtual container links. |
| `windows` | `state` is always `""`. Per-process I/O combines file, network, and device transfers. Swap reads pagefiles directly. Network prefers non-filter hardware rows and falls back to non-filter Ethernet/WLAN rows. Missing exports degrade to unavailable. |

Attribution tags `"ws-mcp"`, `"agent"`, and `"exec"` from live daemon,
shared-process, holder, active-job, local lock-domain, prior-pass, and
nearest-tagged-ancestor evidence. Jobs using a remote lock profile skip local
lock domains. `attribution` is `"degraded"` when a holder or job source is
missing or incomplete, an agent holder is detached, a local lock domain is
degraded or absent for a running job, a parent edge or member lacks a start
time, or process enumeration fails.

`processes` caps at 200 rows including summaries. When tagged rows exceed 200,
overflow folds into summaries under the nearest kept ancestor with each tagged
process counted once. Summary `pid` is `-(owner * 4 + roleOrdinal)` (`1` for
`"ws-mcp"`, `2` for `"agent"`, `3` for `"exec"`). Summary metrics sum only
`"ok"` children (`null` only when zero children are `"ok"`), while
`status.<metric>` keeps the worst child status (`"failed"`, `"warming"`, or
`"ok"`), so a summary metric can be non-null with a non-`"ok"` status.

Real rows preserve their true `ppid` even when `root` is `true` (missing,
filtered, PID `0`, self-parented, cycled, or reused parent). Untagged slot
selection ranks descending `cpu_pct` on warm passes and descending `rss_bytes`
on cold passes, nulls last below measured `0`, ties by ascending `pid`. Wire
order sorts only tagged rows by PID before appending ranked untagged rows and
then summaries, so disregard wire order and sort on the client for display.
