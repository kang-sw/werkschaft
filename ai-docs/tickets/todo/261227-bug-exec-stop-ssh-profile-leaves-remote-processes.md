---
title: "exec.stop: 원격 작업을 멈춰도 원격 프로세스가 남는 문제"
---

# exec.stop on an SSH profile leaves remote processes running

## Background

On 2026-12-27 at 01:40 KST the Owner asked to silence the desktop PC, so every running `exec.locked` job with the SSH profile `wsl-build` was stopped with `ws/exec.stop` (dogfood #601). The jobs were reported as stopped, but for at least two of them work went on on the remote host:

- Browser test lane: the test binary `shard.test` (remote PID 3253506) was reparented to PID 12 and kept starting new headless Chromium processes until its worker ended it by PID.
- Lost-final-result comparison: 81 holder processes started by the test binary in `/tmp/tmp.oaRxzFvB6V` stayed alive until the worker ended them by PID.

Other stopped jobs left nothing behind (the develop sweep checked its own and found zero). So the stop works for ordinary process trees and misses some; which property makes the difference was NOT investigated. Candidates to check first:

- processes that leave the job's process group or session (holders do so by design; whether `shard.test` did is unknown);
- the remote worker binary is pinned at an older build (`ws-mcp-0.57.0-dev-fd3f6f1d`), so a newer stop path may not be there yet.

Impact: the caller believes the host is free. Leftover work keeps using CPU and memory, can start new processes, and distorts later jobs. When somebody stops a job because of noise or load, the stop does not do what it says.

Related observation, same evening: `exec.stop` documents that it answers `stopping` while cleanup still drains. Nothing in the reply or in `exec.list` told the caller that remote processes were left.

## Constraints

- Never end processes of another job, another worker or the user on the remote host; only what this job started.
- Work a job hands over on purpose (`job_breakaway`) stays exempt.
- The local (no profile) stop path is out of scope unless the same gap is shown there.
- State the compatibility tier if the remote worker protocol changes; the remote worker can be older than the daemon.

## Open Decision Queue

Last ID: (8597)

- (8595) [open] [technical] End everything the job started, including processes that left its process group, by tracking them on the remote side (subreaper or cgroup, whichever the remote worker can already use) over signalling only the process group - the two leftovers show that the group alone is not enough.
- (8596) [open] [technical] Report leftovers over staying silent: the stop reply and `exec.list` say how many remote processes are still alive when cleanup could not end them - the caller must not read `stopped` as `host is free`.
- (8597) [open] [announced] Reproduce first with a small job whose child calls `setsid` and ignores the hangup; the cause is not known yet.

## Phases

### Phase 1: Reproduce and find which processes survive a stop

Reproduce per (8597) with the pinned remote worker and with a current one, and record which of the candidates above holds.

### Phase 2: End or report every remote process of a stopped job

Acceptance:

- After `exec.stop` on an SSH profile, no process started by the job is alive once the job is reported `stopped`; this covers a child that left the process group and one that keeps starting new children.
- If something cannot be ended, the reply and `exec.list` say so with a count.
- `job_breakaway` work and processes of other jobs are untouched, each with a test.
