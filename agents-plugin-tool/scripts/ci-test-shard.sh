#!/usr/bin/env bash
# Runs one shard of the Go test suite for ws-mcp CI.
#
#   ci-test-shard.sh all                  every package except the long group
#   ci-test-shard.sh long                 only the explicitly requested long group
#   ci-test-shard.sh mcp [I N]            internal/mcp whole, or top-level tests
#                                         whose sorted index is I mod N
#   ci-test-shard.sh wsdashboard [I N]    internal/wsdashboard whole, or top-level
#                                         tests whose sorted index is I mod N
#   ci-test-shard.sh wswhiteboard [I N]   internal/wswhiteboard alone; `rest` still
#                                         includes it, so never join the two
#   ci-test-shard.sh rest [I N]           every package except internal/mcp,
#                                         internal/wsdashboard, and long; when
#                                         I N are given, selects shard I of N
#                                         (balanced heavy-package pins + sorted
#                                         mod assignment for all other packages)
#   ci-test-shard.sh A+B[+C...]          union of whole mcp, wsdashboard, ws-mcp,
#                                         wsagent, or rest selectors (no I N)
#   ci-test-shard.sh lite <selector>      run any selector above with -short
#   ci-test-shard.sh browser <pkg> [I N]  only the browser-tagged tests of
#                                         wsdashboard, wswhiteboard, ws-mcp, mcp
#                                         or wsagent; needs a working Playwright
#   ci-test-shard.sh verify               check full and lite partition coverage
#
# Bare selectors use -tags=heavy,browser. Lite uses -tags=browser and -short.
#
# The browser lane selects the heavy,browser test inventory minus the heavy one,
# without the exclusive composite budget gate. It launches Chromium once before
# discovery and fails when that is impossible, so it never skips for a missing
# Playwright. Selected names go to selected-tests.log in the log directory.
#
# scripts/browser-allow-list.txt names browser tests whose red is excused while
# their ticket is open. Every entry is checked before any test runs. Unlisted
# tests run in batches and each needs a verdict; any red among them fails the
# lane. Each listed test then runs alone, once, under its own watchdog and a
# fresh shard deadline: its red does not change the exit status, but a build
# failure, a deadline overrun or a test that never started does. Lane defaults:
# shard budget 2400s, Go timeout 30m (10m per listed test) and one retry.
#
# Every run that executes tests ends with one stderr line counting the skipped
# browser-tagged tests, or `unknown` when its logs have no per-test records.
#
# Linux partitions `all` as separate `mcp`, `wsagent`, `rest`, `ws-mcp`, and
# `wsdashboard 0..2 3`. Windows uses `mcp 0..7 8`, `ws-mcp 0..2 3`,
# `wsagent 0..6 7`, `wsdashboard 0..5 6`, and `rest 0..3 4`.
# Each OS covers `all` with zero gaps and zero duplicates. Adding `long`
# covers the entire module. Extra arguments after the selector are passed to
# `go test` (for example -list to preview without running tests). The lane
# controls build tags for both discovery and execution.
#
# A test shard whose -run regex would exceed CI_TEST_SHARD_MAX_RUN_BYTES
# (default 4000) compiles the package's test binary once and runs it in
# batches, so no shard nears the Windows command-line limit as tests grow.
#
# -count=1 bypasses cached test results: CI restores GOCACHE, and a cached pass
# would skip tests whose inputs go test cannot see (git subprocesses, the
# runner's tools). The restored compile cache still applies.
set -euo pipefail

# Match wstestutil's CI detection, including on Bash 3.2. Node-only shards
# may skip unavailable Playwright unless the caller explicitly opts out.
case "${CI:-}" in
  ""|0|[Ff][Aa][Ll][Ss][Ee]) ;;
  *) export WS_ALLOW_PLAYWRIGHT_SKIP="${WS_ALLOW_PLAYWRIGHT_SKIP:-1}" ;;
esac

cd "$(dirname "$0")/.."
# Long jobs retain room for the default 20-minute Go test timeout;
# WS_SHARD_DEADLINE_SEC overrides both the watchdog budget and Go -timeout.
shard_budget=840
# Browser lane defaults. A batch watchdog (30m + 60s) fits the shard budget.
browser_shard_budget=2400
browser_go_timeout=30m
browser_listed_go_timeout=10m
browser_max_retries=1
default_max_retries=5
if [[ "${1:-}" == long || ( "${1:-}" == lite && "${2:-}" == long ) ]]; then
  shard_budget=1320
elif [[ "${1:-}" == browser ]]; then
  shard_budget=$browser_shard_budget
  default_max_retries=$browser_max_retries
fi
shard_budget="${WS_SHARD_DEADLINE_SEC:-$shard_budget}"
shard_deadline=$(( $(date +%s) + shard_budget ))
phase_tmp="$(mktemp -d)"
log_dir="${WS_SHARD_LOG_DIR:-$phase_tmp}"

# Skip report state: 0 runs no tests, 1 is still selecting, 2 runs tests.
report_skips=0
test_logs=()
skip_package=""
skip_short=""
skip_partial=""
# Set while supervise has a child; an exit seen then was not an ordinary one.
supervising=0
counter_pid=""

# Print a fixed diagnostic on stderr and keep it with retained shard logs.
shard_note() {
  echo "[ci-test-shard] $*" >&2
  if [[ -n "${WS_SHARD_LOG_DIR:-}" ]]; then
    echo "[ci-test-shard] $*" >>"$log_dir/shard.log"
  fi
}

# Register a test log before its run. A reused log directory may hold this name
# from an earlier run, which must not be printed or counted.
track_test_log() {
  rm -f "$1" "${1%.log}.events.log" "${1%.log}.events.binary.log"
  test_logs+=("$1")
}

report_browser_skips() {
  local counts="unknown (no tests ran)"
  local shape='^(total=[0-9]+ short=[0-9]+ playwright=[0-9]+ other=[0-9]+( partial=true)?|unknown \([^()]+\))$'
  if (( supervising )); then
    counts="unknown (interrupted)"
  elif (( ${#test_logs[@]} > 0 )); then
    # Background and wait: Bash defers traps behind a foreground command.
    "$PYTHON_BIN" scripts/ci_browser_skips.py ${skip_short:+--short} ${skip_partial:+--partial} \
      ${skip_package:+"--package=$skip_package"} "${test_logs[@]}" \
      >"$phase_tmp/skip-count" 2>/dev/null </dev/null &
    counter_pid=$!
    wait "$counter_pid"
    counter_pid=""
    counts="$(cat "$phase_tmp/skip-count" 2>/dev/null)"
    counts="${counts//$'\r'/}"
    [[ "$counts" =~ $shape ]] || counts="unknown (skip counter failed)"
  fi
  shard_note "browser skips: $counts"
}

# A signal during on_exit stops the counter, cleans up and ends by that signal.
# Bash 3.2 acts on the self-kill only once the trap returns: an exit here would
# replace the signal status with an exit code.
on_exit_signal() {
  trap '' TERM INT HUP
  if [[ -n "$counter_pid" ]]; then
    kill -KILL "$counter_pid" 2>/dev/null
    wait "$counter_pid" 2>/dev/null
  fi
  rm -rf "$phase_tmp"
  trap - "$1"
  kill "-$1" $$
}

# Bash keeps the shard's own exit status when an EXIT trap does not call exit.
on_exit() {
  local rc=$?
  set +e
  if (( supervising )); then
    # A signal is already ending the shard and no counter will run: a later one
    # must neither replace its status nor cut the cleanup short.
    trap '' TERM INT HUP
  else
    trap 'on_exit_signal HUP' HUP
    trap 'on_exit_signal INT' INT
    trap 'on_exit_signal TERM' TERM
  fi
  trap '' PIPE
  # Free the large entries first. The logs counted below may be in phase_tmp.
  rm -rf "$phase_tmp/bin" "$phase_tmp/cache"
  # Exit 2 while selecting is a usage error, not a test run.
  if (( report_skips == 2 || (report_skips == 1 && rc != 2) )); then
    report_browser_skips
  fi
  rm -rf "$phase_tmp"
  # A command must follow the rm: a signal trapped during it ends the shard here.
  (( supervising )) || trap - TERM INT HUP
}
trap on_exit EXIT
mkdir -p "$log_dir"

# Validate retry controls even on a green run. CI supplies an absolute epoch;
# the helper clamps it against this shard's already-running watchdog.
WS_TEST_MAX_RETRIES="${WS_TEST_MAX_RETRIES:-$default_max_retries}"
if [[ ! "$WS_TEST_MAX_RETRIES" =~ ^[0-9]+$ ||
      ( -n "${WS_TEST_RETRY_DEADLINE:-}" && ! "$WS_TEST_RETRY_DEADLINE" =~ ^[0-9]+$ ) ]]; then
  echo "invalid retry count or absolute retry deadline" >&2
  exit 2
fi
export WS_TEST_MAX_RETRIES
if [[ -z "${PYTHON_BIN:-}" ]]; then
  if command -v python3 >/dev/null 2>&1; then PYTHON_BIN=python3; else PYTHON_BIN=python; fi
fi
# Probes list, build, benchmark or fuzz; they keep Go's plain CLI behavior.
is_probe() {
  local arg
  for arg in "$@"; do
    case "$arg" in
      -list|-list=*|-bench|-bench=*|-fuzz|-fuzz=*|-c|-c=*|-n|-n=*|-h|-help|--help|-args|-exec|-exec=*)
        return 0 ;;
    esac
  done
  return 1
}
retry_enabled() {
  [[ "$WS_TEST_MAX_RETRIES" != 0 && -z "${WS_TEST_RETRY_ACTIVE:-}" ]] || return 1
  ! is_probe "$@"
}

# Synced checkouts can retain stale gitignored assets from earlier runs, so a
# standalone run generates them on the test host before Go embeds them;
# unchanged assets write nothing. CI shards that downloaded the assets the
# workflow's prep job built and checked set CI_TEST_SHARD_PREPARED_ASSETS=1 to
# skip that refresh; the shard then only confirms the download landed.
if [[ "${CI_TEST_SHARD_PREPARED_ASSETS:-}" == 1 ]]; then
  for prepared in internal/wspackage/generated/wsflow/runtime.json internal/wsdashboard/assets/generated/ws-view.mjs; do
    if [[ ! -s "$prepared" ]]; then
      echo "CI_TEST_SHARD_PREPARED_ASSETS=1 but prepared asset $prepared is missing" >&2
      exit 1
    fi
  done
else
  "$PYTHON_BIN" scripts/generate-package-assets.py
  "$PYTHON_BIN" scripts/generate-package-assets.py --check
fi

# Keep this script compatible with macOS /bin/bash 3.2 for ship pre-flight
# (no associative arrays, no mapfile/readarray).
long_pkgs=(./internal/wsledger ./internal/wstrackerhost)

is_nonneg_int() {
  [[ "${1:-}" =~ ^[0-9]+$ ]]
}

is_long_pkg() {
  local pkg="$1"
  local long_pkg
  for long_pkg in "${long_pkgs[@]}"; do
    if [[ "$pkg" == */"${long_pkg#./}" ]]; then
      return 0
    fi
  done
  return 1
}

# Balance Windows `rest` shards using measured Windows package elapsed weights
# (overlapping per-package durations, weights only and never a wall-clock
# prediction): wsreview 281.8s, wsrationalecache 215.1s, wsindex 199.1s,
# execjob 180.4s, wsremote 171.6s, wsrsrc 171.1s, wsholdergo 161.0s, wsgit
# 147.5s, wsauditstore 119.1s, wsmeta 104.7s, wslock 92.1s, wsdoc 71.2s,
# wsrationale 67.1s, wsremoterelay 65.7s, wslockhistory 58.6s, wsext 58.0s,
# wsi18n 54.9s, wstracker 53.8s, holderhub 52.8s; wswhiteboard was unfinished
# after ~5m (historical 284-349s) and is pinned as an unknown ~300-349s weight.
# The 4-way map CI runs and the 3-way map before it pin the 19 heaviest
# measured packages (>=52.8s) plus wswhiteboard. Worst-case weighted sums stay
# ~690s per bucket 4-way and ~1087s 3-way across that range; all other packages
# stay sorted round-robin. The legacy 2-way map is retained for rest/2 and any
# other count. cmd/ws-mcp and internal/wsagent have dedicated test-level shard
# selectors.
# Returns 0 and prints the preferred bucket index if pinned; returns 1 otherwise.
rest_pinned_bucket() {
  local pkg="$1"
  case "$pkg" in
    */internal/wsauditstore|*/internal/wsindex|*/internal/wsgit|*/internal/wslive)
      echo 0
      return 0
      ;;
    */internal/wswhiteboard|*/internal/wsremote|*/internal/wsreview|*/internal/wsholdergo)
      echo 1
      return 0
      ;;
  esac
  return 1
}

rest_three_way_pinned_bucket() {
  local pkg="$1"
  case "$pkg" in
    */internal/holderhub|*/internal/wsholdergo|*/internal/wsi18n|*/internal/wsmeta|*/internal/wsrationalecache|*/internal/wswhiteboard)
      echo 0
      return 0
      ;;
    */internal/wsdoc|*/internal/wsgit|*/internal/wslock|*/internal/wslockhistory|*/internal/wsrationale|*/internal/wsremote|*/internal/wsreview)
      echo 1
      return 0
      ;;
    */internal/execjob|*/internal/wsauditstore|*/internal/wsext|*/internal/wsindex|*/internal/wsremoterelay|*/internal/wsrsrc|*/internal/wstracker)
      echo 2
      return 0
      ;;
  esac
  return 1
}

rest_four_way_pinned_bucket() {
  local pkg="$1"
  case "$pkg" in
    */internal/wsext|*/internal/wsholdergo|*/internal/wsmeta|*/internal/wswhiteboard)
      echo 0
      return 0
      ;;
    */internal/wslock|*/internal/wsremoterelay|*/internal/wsreview|*/internal/wsrsrc|*/internal/wstracker)
      echo 1
      return 0
      ;;
    */internal/holderhub|*/internal/wsauditstore|*/internal/wsdoc|*/internal/wslockhistory|*/internal/wsrationalecache|*/internal/wsremote)
      echo 2
      return 0
      ;;
    */internal/execjob|*/internal/wsgit|*/internal/wsi18n|*/internal/wsindex|*/internal/wsrationale)
      echo 3
      return 0
      ;;
  esac
  return 1
}

# Print packages for `all` or `rest [I N]` (one per line, deterministically sorted).
select_pkg_list() {
  local sel_mode="$1"
  local index="${2:-0}"
  local count="${3:-1}"
  if ! is_nonneg_int "$index" || ! is_nonneg_int "$count" || (( count <= 0 || index >= count )); then
    echo "invalid shard selector: $sel_mode $index $count" >&2
    exit 2
  fi

  local packages
  packages="$(list_packages)" || return $?

  local rest_unpinned=()
  local picked=()
  local pkg bucket pinned_bucket_fn=rest_pinned_bucket
  if (( count == 3 )); then
    pinned_bucket_fn=rest_three_way_pinned_bucket
  elif (( count == 4 )); then
    pinned_bucket_fn=rest_four_way_pinned_bucket
  fi
  while IFS= read -r pkg; do
    [[ -z "$pkg" ]] && continue
    if is_long_pkg "$pkg"; then
      continue
    fi
    if [[ "$sel_mode" == all ]]; then
      picked+=("$pkg")
      continue
    fi
    if [[ "$pkg" == */internal/mcp || "$pkg" == */internal/wsdashboard ||
      "$pkg" == */cmd/ws-mcp || "$pkg" == */internal/wsagent ]]; then
      continue
    fi
    if (( count == 1 )); then
      picked+=("$pkg")
      continue
    fi
    if bucket="$("$pinned_bucket_fn" "$pkg")"; then
      if (( bucket % count == index )); then
        picked+=("$pkg")
      fi
    else
      rest_unpinned+=("$pkg")
    fi
  done <<< "$packages"

  if [[ "$sel_mode" == rest && "$count" -gt 1 && "${#rest_unpinned[@]}" -gt 0 ]]; then
    local i
    for i in "${!rest_unpinned[@]}"; do
      if (( i % count == index )); then
        picked+=("${rest_unpinned[$i]}")
      fi
    done
  fi

  if (( ${#picked[@]} == 0 )); then
    echo "shard $sel_mode $index/$count selected no packages" >&2
    exit 1
  fi
  printf '%s\n' "${picked[@]}" | LC_ALL=C sort
}

# Resolve a union of whole selectors. Validate every part before discovery so
# an empty, repeated, or unknown part cannot produce a partial package list.
select_whole_pkg_list() {
  local remaining="$1" part seen="+" parts=()
  while :; do
    part="${remaining%%+*}"
    case "$part" in
      mcp|wsdashboard|ws-mcp|wsagent|rest) ;;
      *) echo "invalid joined selector part: '$part'" >&2; return 2 ;;
    esac
    if [[ "$seen" == *"+$part+"* ]]; then
      echo "duplicate joined selector part: $part" >&2
      return 2
    fi
    seen="$seen$part+"
    parts+=("$part")
    [[ "$remaining" == *+* ]] || break
    remaining="${remaining#*+}"
  done
  for part in "${parts[@]}"; do
    case "$part" in
      mcp|wsdashboard|wsagent) printf './internal/%s\n' "$part" ;;
      ws-mcp) printf './cmd/ws-mcp\n' ;;
      rest) select_pkg_list rest 0 1 || return $? ;;
    esac
  done
}

# Default 20m keeps the standard whole-package Go test timeout when unset/empty.
# When WS_SHARD_DEADLINE_SEC is set, derive from remaining shard_deadline minus
# 60s (accounting for discovery/compile time already spent) and clamp >= 60s:
# Go treats -timeout <= 0 as no timeout, and Go should panic with stack traces
# before the outer supervise watchdog kills the process.
pkg_go_timeout() {
  if [[ -z "${WS_SHARD_DEADLINE_SEC:-}" ]]; then
    printf '20m\n'
    return 0
  fi
  local remaining=$(( shard_deadline - $(date +%s) ))
  local t=$(( remaining - 60 ))
  if (( t < 60 )); then
    t=60
  fi
  printf '%ss\n' "$t"
}

# All whole-package selectors share the same execution flags and argv handling.
run_packages() {
  local selected="$1" pkg pkgs=()
  shift
  while IFS= read -r pkg; do
    [[ -z "$pkg" ]] && continue
    pkgs+=("$pkg")
  done <<< "$selected"
  run_go_phase go test -count=1 -timeout "$(pkg_go_timeout)" ${lane_tag:+"$lane_tag"} ${lite_flag:+"$lite_flag"} "$@" "${pkgs[@]}"
}

# Print top-level test names for `<pkg> I N` (one per line).
select_pkg_test_names() {
  local pkg="$1"
  local index="$2"
  local count="$3"
  if ! is_nonneg_int "$index" || ! is_nonneg_int "$count" || (( count <= 0 || index >= count )); then
    echo "invalid shard selector: $pkg $index $count" >&2
    exit 2
  fi
  local listed
  listed="$(list_lane_tests "$pkg")" || return $?
  local names=()
  local name
  while IFS= read -r name; do
    [[ -z "$name" ]] && continue
    names+=("$name")
  done <<< "$listed"
  local picked=()
  local i
  for i in "${!names[@]}"; do
    if (( i % count == index )); then
      picked+=("${names[$i]}")
    fi
  done
  if (( ${#picked[@]} == 0 )); then
    echo "shard $pkg $index/$count selected no tests" >&2
    exit 1
  fi
  if (( browser_lane )); then
    shard_note "browser lane selected ${#picked[@]} of ${#names[@]} tests ($pkg shard $index/$count)"
    printf '%s\n' "${picked[@]}" >"$log_dir/selected-tests.log" || exit 1
    # The allow-list is checked against the whole package, not this shard.
    printf '%s\n' "${names[@]}" >"$phase_tmp/lane-inventory" || exit 1
  fi
  printf '%s\n' "${picked[@]}"
}

# Longest -run regex passed on one command line. Windows caps a whole command
# line at 32767 chars, and go test re-passes the regex to the test binary, so a
# shard whose regex is longer runs as batches through one compiled binary.
max_run_bytes="${CI_TEST_SHARD_MAX_RUN_BYTES:-4000}"

# Test flags (`go help testflag`) taking a value; -test.<name> on the binary.
test_value_flags=" bench benchtime blockprofile blockprofilerate count coverprofile cpu cpuprofile fuzz fuzzminimizetime fuzztime list memprofile memprofilerate mutexprofile mutexprofilefraction outputdir parallel run shuffle skip timeout trace "
test_bool_flags=" benchmem failfast fullpath short v "

# Diagnostics go to stderr so discovery's captured stdout remains test names.
shard_log() {
  shard_note "$(date -u +%Y-%m-%dT%H:%M:%SZ) $*"
}

log_shard_dir() {
  if [[ -n "${WS_SHARD_LOG_DIR:-}" ]]; then
    shard_log "log_dir=$log_dir (WS_SHARD_LOG_DIR)"
  else
    shard_log "log_dir=$log_dir (ephemeral phase_tmp; set WS_SHARD_LOG_DIR to retain)"
  fi
}

# Print a bounded summary of failure/panic lines (preserving bounded per-test
# assertion/log lines in both -v and non--v order, distinct *.go:<line>: sites
# and failure cues inside log-forwarder bursts, plus brief context after
# panics/fatals) before tail-truncated logs so -test.v output cannot hide them.
print_failure_summary() {
  local log_file="$1"
  [[ -s "$log_file" ]] || return 0
  awk -v max_lines=60 '
    function emit(line) {
      if (!header) {
        print "[ci-test-shard] failure summary (max " max_lines " lines):"
        header = 1
      }
      if (printed >= max_lines) {
        stopped = 1
        exit 0
      }
      print line
      printed++
      if (printed >= max_lines) {
        stopped = 1
        exit 0
      }
    }
    function extract_site(line,    s) {
      s = line
      sub(/^[[:space:]]+/, "", s)
      if (match(s, "^[^[:space:]:/\\\\]+\\.go:[0-9]+:")) {
        return substr(s, 1, RLENGTH - 1)
      }
      return ""
    }
    function has_cue(line) {
      return (line ~ /(timed out|deadline exceeded|panic:|fatal error:|DATA RACE|SIGSEGV|SIGABRT|SIGQUIT|Error Trace:|Received unexpected error|assertion failed|AssertionError|unexpected |mismatch|FAIL[: ])/)
    }
    function pin_push(k, seq, line,    c, idx) {
      c = buf_pin_cnt[k] + 1
      buf_pin_cnt[k] = c
      if (c <= pin_head_n) {
        buf_pin_hseq[k, c] = seq
        buf_pin_hline[k, c] = line
      } else {
        idx = (c - pin_head_n - 1) % pin_tail_n
        buf_pin_tseq[k, idx] = seq
        buf_pin_tline[k, idx] = line
      }
    }
    function buf_clear(k,    i, n, site) {
      if (k == "") return
      delete buf_cnt[k]
      for (i = 1; i <= head_n; i++) delete buf_head[k, i]
      for (i = 0; i < tail_n; i++) delete buf_tail[k, i]
      n = buf_site_n[k] + 0
      for (i = 1; i <= n; i++) {
        site = buf_sites[k, i]
        delete buf_sites[k, i]
        delete buf_site_cnt[k, site]
        delete buf_site_first_seq[k, site]
        delete buf_site_first_line[k, site]
        delete buf_site_last1_seq[k, site]
        delete buf_site_last1_line[k, site]
        delete buf_site_last2_seq[k, site]
        delete buf_site_last2_line[k, site]
      }
      delete buf_site_n[k]
      delete buf_pin_cnt[k]
      for (i = 1; i <= pin_head_n; i++) {
        delete buf_pin_hseq[k, i]
        delete buf_pin_hline[k, i]
      }
      for (i = 0; i < pin_tail_n; i++) {
        delete buf_pin_tseq[k, i]
        delete buf_pin_tline[k, i]
      }
      delete buf_prev_pin_ok[k]
      delete buf_cont_n[k]
    }
    function buf_push(k, line,    c, idx, site, sc, sn, cue) {
      c = buf_cnt[k] + 1
      buf_cnt[k] = c
      if (c <= head_n) {
        buf_head[k, c] = line
      } else {
        idx = (c - head_n - 1) % tail_n
        buf_tail[k, idx] = line
      }
      site = extract_site(line)
      cue = has_cue(line)
      if (site != "") {
        sc = buf_site_cnt[k, site] + 1
        buf_site_cnt[k, site] = sc
        if (sc == 1) {
          sn = buf_site_n[k] + 0
          if (sn < max_sites) {
            sn++
            buf_site_n[k] = sn
            buf_sites[k, sn] = site
            buf_site_first_seq[k, site] = c
            buf_site_first_line[k, site] = line
          }
        } else if ((k, site) in buf_site_first_seq) {
          buf_site_last2_seq[k, site] = buf_site_last1_seq[k, site]
          buf_site_last2_line[k, site] = buf_site_last1_line[k, site]
          buf_site_last1_seq[k, site] = c
          buf_site_last1_line[k, site] = line
        }
        buf_prev_pin_ok[k] = (cue || sc <= 2) ? 1 : 0
        buf_cont_n[k] = 0
      } else if (!cue) {
        if (buf_prev_pin_ok[k] && buf_cont_n[k] < 3) {
          buf_cont_n[k]++
          pin_push(k, c, line)
        } else {
          buf_prev_pin_ok[k] = 0
        }
      }
      if (cue) {
        pin_push(k, c, line)
        buf_prev_pin_ok[k] = 1
        buf_cont_n[k] = 0
      }
    }
    function buf_flush(k,    c, i, m, n, site, pc, s, kn, prev_s, kept_line, seqs, j, tmp, out_start) {
      if (k == "") return
      c = buf_cnt[k] + 0
      if (c == 0) {
        buf_clear(k)
        return
      }
      if (c <= head_n + tail_n) {
        m = (c < head_n ? c : head_n)
        for (i = 1; i <= m; i++) emit(buf_head[k, i])
        if (c > head_n) {
          for (s = head_n + 1; s <= c; s++) {
            emit(buf_tail[k, (s - head_n - 1) % tail_n])
          }
        }
        buf_clear(k)
        return
      }
      for (i = 1; i <= head_n; i++) {
        kept_line[i] = buf_head[k, i]
      }
      for (s = c - tail_n + 1; s <= c; s++) {
        kept_line[s] = buf_tail[k, (s - head_n - 1) % tail_n]
      }
      n = buf_site_n[k] + 0
      for (i = 1; i <= n; i++) {
        site = buf_sites[k, i]
        s = buf_site_first_seq[k, site] + 0
        if (s > 0) kept_line[s] = buf_site_first_line[k, site]
        s = buf_site_last2_seq[k, site] + 0
        if (s > 0) kept_line[s] = buf_site_last2_line[k, site]
        s = buf_site_last1_seq[k, site] + 0
        if (s > 0) kept_line[s] = buf_site_last1_line[k, site]
      }
      pc = buf_pin_cnt[k] + 0
      if (pc > 0) {
        m = (pc < pin_head_n ? pc : pin_head_n)
        for (i = 1; i <= m; i++) {
          s = buf_pin_hseq[k, i] + 0
          if (s > 0) kept_line[s] = buf_pin_hline[k, i]
        }
        if (pc > pin_head_n) {
          m = pc - pin_head_n
          if (m > pin_tail_n) m = pin_tail_n
          for (i = 0; i < m; i++) {
            s = buf_pin_tseq[k, i] + 0
            if (s > 0) kept_line[s] = buf_pin_tline[k, i]
          }
        }
      }
      kn = 0
      for (s in kept_line) {
        seqs[++kn] = s + 0
      }
      for (i = 2; i <= kn; i++) {
        tmp = seqs[i]
        j = i - 1
        while (j >= 1 && seqs[j] > tmp) {
          seqs[j + 1] = seqs[j]
          j--
        }
        seqs[j + 1] = tmp
      }
      if (kn > max_test_lines) {
        out_start = kn - (max_test_lines - head_n - 1) + 1
        prev_s = 0
        for (i = 1; i <= head_n; i++) {
          s = seqs[i]
          if (prev_s > 0 && s > prev_s + 1) {
            emit("    ... (" (s - prev_s - 1) " indented lines omitted)")
          }
          emit(kept_line[s])
          prev_s = s
        }
        s = seqs[out_start]
        if (s > prev_s + 1) {
          emit("    ... (" (s - prev_s - 1) " indented lines omitted)")
        }
        for (i = out_start; i <= kn; i++) {
          s = seqs[i]
          if (i > out_start && s > prev_s + 1) {
            emit("    ... (" (s - prev_s - 1) " indented lines omitted)")
          }
          emit(kept_line[s])
          prev_s = s
        }
      } else {
        prev_s = 0
        for (i = 1; i <= kn; i++) {
          s = seqs[i]
          if (prev_s > 0 && s > prev_s + 1) {
            emit("    ... (" (s - prev_s - 1) " indented lines omitted)")
          }
          emit(kept_line[s])
          prev_s = s
        }
      }
      buf_clear(k)
    }
    BEGIN {
      printed = 0
      ctx = 0
      header = 0
      in_fail = 0
      stopped = 0
      cur_test = ""
      fail_buf = ""
      head_n = 4
      tail_n = 7
      max_sites = 64
      pin_head_n = 4
      pin_tail_n = 12
      max_test_lines = 28
    }
    { sub(/\r$/, "") }
    /^[[:space:]]*--- FAIL:[[:space:]]+/ {
      buf_flush(fail_buf)
      fail_buf = ""
      in_fail = 0
      ctx = 0
      tname = $0
      sub(/^[[:space:]]*--- FAIL:[[:space:]]+/, "", tname)
      sub(/[[:space:]]+\([^)]*\)[[:space:]]*$/, "", tname)
      sub(/[[:space:]]+$/, "", tname)
      emit($0)
      if ((buf_cnt["T:" tname] + 0) > 0) {
        fail_buf = "T:" tname
        buf_clear("T:")
      } else {
        fail_buf = "T:"
      }
      in_fail = 1
      cur_test = ""
      next
    }
    /^[[:space:]]*--- (PASS|SKIP):[[:space:]]+/ {
      buf_flush(fail_buf)
      fail_buf = ""
      in_fail = 0
      ctx = 0
      tname = $0
      sub(/^[[:space:]]*--- (PASS|SKIP):[[:space:]]+/, "", tname)
      sub(/[[:space:]]+\([^)]*\)[[:space:]]*$/, "", tname)
      sub(/[[:space:]]+$/, "", tname)
      buf_clear("T:" tname)
      buf_clear("T:")
      cur_test = ""
      next
    }
    /^FAIL(\t|$)/ {
      buf_flush(fail_buf)
      fail_buf = ""
      in_fail = 0
      ctx = 0
      buf_clear("T:")
      cur_test = ""
      emit($0)
      next
    }
    /^panic:/ || /^fatal error:/ {
      buf_flush(fail_buf)
      fail_buf = ""
      in_fail = 0
      buf_clear("T:")
      cur_test = ""
      emit($0)
      ctx = 5
      next
    }
    ctx > 0 {
      emit($0)
      ctx--
      next
    }
    /^===[[:space:]]+(RUN|CONT|NAME)[[:space:]]+/ {
      buf_flush(fail_buf)
      fail_buf = ""
      in_fail = 0
      buf_clear("T:")
      tname = $0
      sub(/^===[[:space:]]+(RUN|CONT|NAME)[[:space:]]+/, "", tname)
      sub(/[[:space:]]+$/, "", tname)
      cur_test = "T:" tname
      next
    }
    /^===[[:space:]]+PAUSE[[:space:]]+/ {
      buf_flush(fail_buf)
      fail_buf = ""
      in_fail = 0
      buf_clear("T:")
      cur_test = ""
      next
    }
    /^[[:space:]]+/ {
      if (in_fail) {
        buf_push(fail_buf, $0)
      } else if (cur_test != "") {
        buf_push(cur_test, $0)
      } else {
        buf_push("T:", $0)
      }
      next
    }
    {
      if (in_fail) {
        buf_flush(fail_buf)
        fail_buf = ""
        in_fail = 0
      }
      if (/^(PASS|ok[[:space:]]|\?[[:space:]])/) {
        buf_clear("T:")
        cur_test = ""
      }
    }
    END {
      if (!stopped && fail_buf != "") {
        buf_flush(fail_buf)
        fail_buf = ""
      }
    }
  ' "$log_file" || true
}

# File-backed output prevents descendants retaining stdout from blocking us.
# Timeout cleanup never waits for a stuck child or for taskkill.
kill_descendants() {
  local parent="$1" child
  for child in $(ps -eo pid=,ppid= | awk -v parent="$parent" '$2 == parent {print $1}'); do
    kill_descendants "$child"
    kill -KILL "$child" 2>/dev/null || true
  done
}

supervise() {
  local label="$1" budget="$2" output="$3"
  shift 3
  SUPERVISE_TIMED_OUT=0
  : >"$output"
  local remaining=$((shard_deadline - $(date +%s))) started=$SECONDS pid rc=0 winpid
  if (( remaining <= 0 )); then
    SUPERVISE_TIMED_OUT=1
    shard_log "SHARD DEADLINE EXCEEDED before $label"
    return 124
  fi
  (( budget > remaining )) && budget=$remaining
  shard_log "$label start watchdog=${budget}s"
  supervising=1
  "$@" >"$output" 2>&1 &
  pid=$!
  local poll_delay=0.1
  while kill -0 "$pid" 2>/dev/null; do
    if (( SECONDS - started >= budget )); then
      SUPERVISE_TIMED_OUT=1
      shard_log "WATCHDOG TIMEOUT $label pid=$pid"
      if (( $(date +%s) >= shard_deadline )); then
        shard_log "SHARD DEADLINE EXCEEDED during $label"
      fi
      if [[ -r "/proc/$pid/winpid" ]]; then
        read -r winpid <"/proc/$pid/winpid" || true
        taskkill //F //T //PID "$winpid" </dev/null >/dev/null 2>&1 &
      fi
      kill_descendants "$pid"
      kill -TERM "$pid" 2>/dev/null || true
      kill -KILL "$pid" 2>/dev/null || true
      print_failure_summary "$output" >&2
      tail -n 120 "$output" >&2
      grep '^=== RUN' "$output" | tail -n 20 >&2 || true
      shard_log "$label end rc=124 elapsed=$((SECONDS - started))s"
      supervising=0
      return 124
    fi
    sleep "$poll_delay"
    poll_delay=1
  done
  wait "$pid" || rc=$?
  shard_log "$label end rc=$rc elapsed=$((SECONDS - started))s"
  supervising=0
  return "$rc"
}

# Machine-readable stdout must exclude Go's module-download diagnostics.
# The supervisor still captures stderr in its own persistent phase log.
capture_stdout() {
  local output="$1"
  shift
  exec "$@" >"$output"
}

supervise_stdout() {
  local label="$1" budget="$2" output="$3" rc=0
  shift 3
  local errors="${output%.log}.stderr.log"
  : >"$output"
  supervise "$label" "$budget" "$errors" capture_stdout "$output" "$@" || rc=$?
  cat "$errors" >&2
  return "$rc"
}

list_packages() {
  local cache_dir="$phase_tmp/cache"
  local lane_key="${lane_tag:-default}"
  lane_key="${lane_key//[^A-Za-z0-9_-]/_}"
  local cache_file="$cache_dir/packages-$lane_key.log"
  if [[ ! -f "$cache_file" ]]; then
    mkdir -p "$cache_dir"
    local tmp_file="$cache_file.tmp.$$"
    local rc=0
    supervise_stdout "package discovery" "$shard_budget" "$log_dir/package-discovery.log" go list ${lane_tag:+"$lane_tag"} ./... || rc=$?
    if (( rc != 0 )); then
      rm -f "$tmp_file"
      return "$rc"
    fi
    LC_ALL=C sort "$log_dir/package-discovery.log" > "$tmp_file" || { rm -f "$tmp_file"; return 1; }
    mv "$tmp_file" "$cache_file"
  fi
  cat "$cache_file"
}

list_pkg_tests() {
  local pkg="$1"
  local cache_dir="$phase_tmp/cache"
  local lane_key="${lane_tag:-default}"
  local pkg_key="$pkg"
  lane_key="${lane_key//[^A-Za-z0-9_-]/_}"
  pkg_key="${pkg_key//[^A-Za-z0-9_-]/_}"
  local cache_file="$cache_dir/tests-$lane_key-$pkg_key.log"
  if [[ ! -f "$cache_file" ]]; then
    mkdir -p "$cache_dir"
    local tmp_file="$cache_file.tmp.$$"
    local discovery_log="$log_dir/discovery-${pkg##*/}${discovery_suffix:-}.log"
    local discovery_rc=0
    supervise_stdout "discovery $pkg" "${WS_SHARD_DISCOVERY_TIMEOUT_SEC:-180}" "$discovery_log" go test ${lane_tag:+"$lane_tag"} -list . "$pkg" || discovery_rc=$?
    if (( discovery_rc != 0 )); then
      rm -f "$tmp_file"
      return "$discovery_rc"
    fi
    { grep -E '^(Test|Example|Fuzz)' "$discovery_log" || true; } | LC_ALL=C sort > "$tmp_file" || { rm -f "$tmp_file"; return 1; }
    mv "$tmp_file" "$cache_file"
  fi
  cat "$cache_file"
}

# Print the tests the lane may select. The browser lane keeps only names that
# need the browser tag, so a failed inventory must fail instead of widening it.
composite_gate=TestCompositeAccumulationBudgetBrowser
list_lane_tests() {
  local pkg="$1" full heavy names
  full="$(list_pkg_tests "$pkg")" || return $?
  if (( ! browser_lane )); then
    printf '%s\n' "$full"
    return 0
  fi
  heavy="$(lane_tag=-tags=heavy; discovery_suffix=-heavy; list_pkg_tests "$pkg")" || return $?
  printf '%s\n' "$full" >"$phase_tmp/lane-full" || return 1
  printf '%s\n' "$heavy" >"$phase_tmp/lane-heavy" || return 1
  names="$(LC_ALL=C comm -23 "$phase_tmp/lane-full" "$phase_tmp/lane-heavy")" || return 1
  if [[ $'\n'"$names"$'\n' == *$'\n'"$composite_gate"$'\n'* ]]; then
    shard_note "browser lane excludes $composite_gate (exclusive composite budget gate)"
    names="$(printf '%s\n' "$names" | sed "/^$composite_gate\$/d")" || return 1
  fi
  printf '%s\n' "$names"
}

# Fail before discovery when Playwright or headless Chromium is unusable.
browser_preflight() {
  local rc=0 module
  if ! command -v node >/dev/null 2>&1; then
    shard_note "browser preflight failed: node is not installed"
    return 1
  fi
  supervise_stdout "browser preflight" "${WS_SHARD_PREFLIGHT_TIMEOUT_SEC:-120}" "$log_dir/browser-preflight.log" \
    node scripts/ci_browser_preflight.cjs || rc=$?
  if (( rc != 0 )); then
    shard_note "browser preflight failed (rc=$rc); no test was run"
    return "$rc"
  fi
  module="$(tr -d '\r' <"$log_dir/browser-preflight.log")"
  if [[ -z "$module" ]]; then
    shard_note "browser preflight failed: no Playwright module path"
    return 1
  fi
  # An explicit value resolves to itself, so this only makes it absolute.
  export WS_PLAYWRIGHT_MODULE="$module"
}

run_go_phase() {
  local rc=0
  log_shard_dir
  track_test_log "$log_dir/packages.log"
  (( report_skips == 0 )) || report_skips=2
  local selective=0
  if retry_enabled "$@"; then
    selective=1
    supervise "package tests" "$shard_budget" "$log_dir/packages-driver.log" \
      "$PYTHON_BIN" scripts/ci_go_retry.py --mode go --log "$log_dir/packages.log" \
      --deadline "$shard_deadline" -- "$@" || rc=$?
    cat "$log_dir/packages-driver.log"
  else
    supervise "package tests" "$shard_budget" "$log_dir/packages.log" "$@" || rc=$?
  fi
  # The driver decodes packages.log only once the initial attempt is over.
  if (( SUPERVISE_TIMED_OUT )) && { (( ! selective )) || [[ ! -f "$log_dir/packages.log" ]]; }; then
    skip_partial=1
  fi
  if [[ ! -f "$log_dir/packages.log" ]]; then
    # A watchdog can kill the driver before it decodes its retained events.
    if [[ -f "$log_dir/packages.events.log" ]]; then cat "$log_dir/packages.events.log"; fi
  elif (( selective && rc == 0 )) && [[ " $* " != *" -v "* && " $* " != *" -v=true "* && " $* " != *" -json "* && " $* " != *" -json="* ]]; then
    sed '/^=== /d; /^--- /d; /^[[:space:]]/d' "$log_dir/packages.log"
  else
    cat "$log_dir/packages.log"
  fi
  if (( rc != 0 )); then
    if [[ -f "$log_dir/packages.log" ]]; then print_failure_summary "$log_dir/packages.log"; fi
    if [[ -s "$log_dir/packages.log" ]] && grep -qE '^[[:space:]]*--- FAIL:|^FAIL([[:space:]]|$)' "$log_dir/packages.log"; then
      echo "[ci-test-shard] failing tests/packages (last 40):"
      grep -E '^[[:space:]]*--- FAIL:|^FAIL([[:space:]]|$)' "$log_dir/packages.log" | tail -n 40 || true
    fi
  fi
  exit "$rc"
}

# Accept Go's compound h/m/s durations, including fractional and subsecond units.
duration_seconds() {
  awk -v d="$1" 'BEGIN {
    total=0
    while (match(d, /^([0-9]+([.][0-9]*)?|[.][0-9]+)(ns|us|µs|ms|s|m|h)/)) {
      part=substr(d,1,RLENGTH); n=part+0
      sub(/^([0-9]+([.][0-9]*)?|[.][0-9]+)/, "", part)
      scale=1
      if (part=="h") scale=3600
      if (part=="m") scale=60
      if (part=="ms") scale=.001
      if (part=="us" || part=="µs") scale=.000001
      if (part=="ns") scale=.000000001
      total+=n*scale; d=substr(d,RLENGTH+1)
    }
    if (d!="" && d!="0") exit 2
    printf "%.0f\n", int(total)+(total>int(total))
  }'
}

# run_test_batches PKG NAME... -- GO_TEST_ARGS...: compile PKG's test binary
# once with GO_TEST_ARGS (build flags and vet apply; go test -c ignores test
# flags), then run it from PKG's directory, as go test does, over batches of
# NAMEs whose ^(...)$ regex stays within max_run_bytes. Every batch runs; the
# exit status is the first failing batch's.
run_binary() { cd "$1" && shift && exec "$@"; }

# parse_test_args GO_TEST_ARGS...: translate the test flags for the compiled
# binary. It updates the caller's test_args, timeout and verbose locals.
parse_test_args() {
  local arg name
  while (( $# > 0 )); do
    arg="$1"
    shift
    name="${arg#-}"
    name="${name#-}"
    name="${name%%=*}"
    [[ "$name" == v && "$arg" != *=false ]] && verbose=1
    if [[ "$name" == timeout ]]; then
      if [[ "$arg" == *=* ]]; then timeout="${arg#*=}"; else timeout="${1:-}"; fi
    fi
    if [[ "$arg" != -* ]]; then
      continue
    elif [[ "$name" == json ]]; then
      echo "ci-test-shard: -json is unsupported for a batched shard" >&2
      exit 2
    elif [[ "$test_bool_flags" == *" $name "* ]]; then
      test_args+=("-test.${arg#"${arg%%[!-]*}"}")
    elif [[ "$test_value_flags" == *" $name "* ]]; then
      if [[ "$arg" == *=* ]]; then
        test_args+=("-test.${arg#"${arg%%[!-]*}"}")
      elif (( $# > 0 )); then
        test_args+=("-test.$name=$1")
        shift
      fi
    fi
  done
}

# compile_test_binary PKG GO_TEST_ARGS...: build PKG's test binary as shard_bin.
# A failed compilation ends the shard.
shard_bin=""
compile_test_binary() {
  local pkg="$1"
  shift
  mkdir -p "$phase_tmp/bin" || exit 1
  supervise_stdout "go env GOEXE" "$shard_budget" "$log_dir/go-env.log" go env GOEXE || return $?
  shard_bin="$phase_tmp/bin/shard.test$(cat "$log_dir/go-env.log")"
  local compile_rc=0
  supervise "compilation $pkg" "${WS_SHARD_COMPILATION_TIMEOUT_SEC:-240}" "$log_dir/compilation-${pkg##*/}.log" go test -c -o "$shard_bin" "$@" "$pkg" || compile_rc=$?
  cat "$log_dir/compilation-${pkg##*/}.log"
  (( compile_rc == 0 )) || exit "$compile_rc"
}

run_test_batches() {
  local pkg="$1"
  shift
  log_shard_dir
  local names=()
  while (( $# > 0 )) && [[ "$1" != -- ]]; do
    names+=("$1")
    shift
  done
  shift
  local go_args=("$@")
  local test_args=(-test.paniconexit0)
  # 8m leaves the 3m CI wstestutil wait budget (clamped to t.Deadline()-5s)
  # room for two serial stalls; watchdog 8m+60s stays inside the 840s shard.
  local arg name timeout=8m verbose=0
  parse_test_args "${go_args[@]}"

  (( report_skips == 0 )) || report_skips=2
  # Callers run this under `||`, where set -e is off: check each step.
  (( verbose )) || test_args+=("-test.v")
  if [[ -z "$shard_bin" ]]; then
    compile_test_binary "$pkg" "${go_args[@]}" || return $?
  fi
  local bin="$shard_bin"
  local timeout_s
  timeout_s="$(duration_seconds "$timeout")" || exit 2
  # Even an explicit Go timeout of zero must not disable the external bound.
  local watchdog_s="${WS_SHARD_BATCH_TIMEOUT_SEC:-$(( (timeout_s > 0 ? timeout_s : 360) + 60 ))}"

  local status=0 batch="" batches=0 rc
  local total="${#names[@]}"
  local i=0
  while (( i <= total )); do
    name=""
    (( i < total )) && name="${names[$i]}"
    if [[ -n "$batch" ]] && { [[ -z "$name" ]] || (( ${#batch} + ${#name} + 5 > max_run_bytes )); }; then
      batches=$((batches + 1))
      echo "ci-test-shard: $pkg batch $batches ($(( ${#batch} + 4 )) B regex)" >&2
      local batch_log="$log_dir/batch-${pkg##*/}-$batches.log"
      track_test_log "$batch_log"
      rc=0
      if retry_enabled "${go_args[@]}"; then
        # The existing watchdog caps this entire batch, including retries.
        supervise "$pkg batch $batches" "$watchdog_s" "${batch_log%.log}-driver.log" \
          "$PYTHON_BIN" scripts/ci_go_retry.py --mode binary --package "$pkg" \
          --cwd "$pkg" --log "$batch_log" --deadline "$shard_deadline" -- \
          "$bin" "${test_args[@]}" -test.run="^($batch)\$" || rc=$?
        cat "${batch_log%.log}-driver.log"
        if [[ ! -s "$batch_log" ]]; then
          if [[ -f "${batch_log%.log}.events.binary.log" ]]; then
            cp "${batch_log%.log}.events.binary.log" "$batch_log"
          else
            : >"$batch_log"
          fi
        fi
      else
        supervise "$pkg batch $batches" "$watchdog_s" "$batch_log" run_binary "$pkg" "$bin" "${test_args[@]}" -test.run="^($batch)\$" || rc=$?
      fi
      if (( rc != 0 || verbose )); then
        if (( rc != 0 )); then print_failure_summary "$batch_log"; fi
        tail -n 120 "$batch_log"
        if (( rc != 0 )); then grep '^=== RUN' "$batch_log" | tail -n 20 || true; fi
      else
        sed '/^=== /d; /^--- /d; /^[[:space:]]/d' "$batch_log"
      fi
      # Exit 124 alone may come from the binary. Only a confirmed timeout stops later batches.
      if (( SUPERVISE_TIMED_OUT )) || { (( rc != 0 )) && grep -q 'panic: test timed out' "$batch_log"; }; then
        if (( i < total )); then skip_partial=1; fi
        return 124
      fi
      (( status == 0 )) && status=$rc
      batch=""
    fi
    if [[ -n "$name" ]]; then
      batch="${batch:+$batch|}$name"
    fi
    i=$((i + 1))
  done
  # The browser lane runs its listed tests from the same binary.
  (( browser_lane )) || rm -rf "$phase_tmp/bin"
  return "$status"
}

# Print the unlisted names that no log of this run gives a top-level verdict.
# A test may print without a newline, so the verdict may follow other text.
names_without_verdict() {
  local log retry
  : >"$phase_tmp/verdict-logs" || return 1
  for log in ${test_logs[@]+"${test_logs[@]}"}; do
    for retry in "$log" "${log%.log}"-retry-*.log; do
      [[ ! -f "$retry" ]] || cat "$retry" >>"$phase_tmp/verdict-logs" || return 1
    done
  done
  { LC_ALL=C grep -aoE -e '--- (PASS|FAIL|SKIP): [^ ]+ \(' "$phase_tmp/verdict-logs" || true; } |
    awk '{print $3}' | LC_ALL=C sort -u >"$phase_tmp/verdict-seen" || return 1
  printf '%s\n' "$@" | LC_ALL=C sort >"$phase_tmp/verdict-want" || return 1
  LC_ALL=C comm -23 "$phase_tmp/verdict-want" "$phase_tmp/verdict-seen"
}

# run_browser_shard PKG NAME... -- ARGS...: check the allow-list, run the
# unlisted NAMEs in batches and then each listed one alone, then exit. Both use
# one compiled binary, also when the names would fit a single go test command.
run_browser_shard() {
  local pkg="$1"
  shift
  local picked=()
  while [[ "$1" != -- ]]; do
    picked+=("$1")
    shift
  done
  shift

  local allow
  allow="$("$PYTHON_BIN" scripts/ci_browser_allow_list.py --list scripts/browser-allow-list.txt \
    --tickets ../ai-docs/tickets --selector "${pkg##*/}" --inventory "$phase_tmp/lane-inventory")" || exit $?
  allow=$'\n'"${allow//$'\r'/}"$'\n'
  local unlisted=() listed=() stems=() name rest
  for name in "${picked[@]}"; do
    if [[ "$allow" == *$'\n'"$name "* ]]; then
      rest="${allow#*$'\n'"$name "}"
      listed+=("$name")
      stems+=("${rest%%$'\n'*}")
    else
      unlisted+=("$name")
    fi
  done

  local go_args=(-count=1 -timeout "$browser_go_timeout" ${lane_tag:+"$lane_tag"} "$@")
  local test_args=(-test.paniconexit0) timeout="" verbose=0
  parse_test_args "${go_args[@]}"
  (( report_skips == 0 )) || report_skips=2
  compile_test_binary "$pkg" "${go_args[@]}" || exit $?

  local status=0
  if (( ${#unlisted[@]} > 0 )); then
    # An earlier run's retry logs in a reused directory must not give a verdict.
    rm -f "$log_dir/batch-${pkg##*/}-"*-retry-*
    run_test_batches "$pkg" "${unlisted[@]}" -- "${go_args[@]}" || status=$?
    local missing
    missing="$(names_without_verdict "${unlisted[@]}")" || exit 1
    if [[ -n "$missing" ]]; then
      local count
      count="$(printf '%s\n' "$missing" | grep -c .)"
      shard_note "$count unlisted tests have no verdict (first 40):"
      while IFS= read -r name; do
        shard_note "no verdict: $name"
      done <<<"$(printf '%s\n' "$missing" | sed -n '1,40p')"
      (( status != 0 )) || status=1
    fi
  else
    log_shard_dir
  fi

  local passed=0 red=0 skipped=0 broken=0
  if (( ${#listed[@]} > 0 )); then
    local listed_timeout_s listed_watchdog
    listed_timeout_s="$(duration_seconds "$browser_listed_go_timeout")" || exit 2
    listed_watchdog="${WS_SHARD_LISTED_TIMEOUT_SEC:-$(( listed_timeout_s + 60 ))}"
    # Whatever the unlisted run used, every entry can reach its own watchdog.
    shard_deadline=$(( $(date +%s) + ${#listed[@]} * (listed_watchdog + 30) + 60 ))
    local i log driver_log rc entry verdict
    for i in "${!listed[@]}"; do
      name="${listed[$i]}"
      entry="$name (ticket ${stems[$i]})"
      log="$log_dir/listed-${pkg##*/}-$name.log"
      driver_log="${log%.log}-driver.log"
      track_test_log "$log"
      : >"$log"
      rc=0
      # The driver runs the test once and then kills its process group: a Go
      # timeout or panic skips the cleanup that stops node and Chromium. Its own
      # deadline is later than supervise's, which reports the timeout.
      supervise "$pkg listed $name" "$listed_watchdog" "$driver_log" \
        env WS_TEST_MAX_RETRIES=0 "$PYTHON_BIN" scripts/ci_go_retry.py --mode binary \
        --cwd "$pkg" --log "$log" --deadline "$((shard_deadline + 60))" -- "$shard_bin" \
        "${test_args[@]}" -test.timeout="$browser_listed_go_timeout" -test.count=1 -test.v=true \
        -test.run="^$name\$" || rc=$?
      if (( SUPERVISE_TIMED_OUT && $(date +%s) >= shard_deadline )); then
        broken=$((broken + 1))
        shard_note "listed failure: $entry: shard deadline exceeded"
        continue
      fi
      if ! grep -aqE "=== RUN +$name[[:space:]]*\$" "$log"; then
        broken=$((broken + 1))
        shard_note "listed failure: $entry: never started"
        tail -n 40 "$driver_log"
        tail -n 40 "$log"
        continue
      fi
      verdict="$(grep -aoE -e "--- (PASS|FAIL|SKIP): $name \(" "$log" | tail -n 1 || true)"
      verdict="${verdict#--- }"
      verdict="${verdict%%:*}"
      if (( SUPERVISE_TIMED_OUT )) || { (( rc != 0 )) && grep -aq 'panic: test timed out' "$log"; }; then
        verdict="timed out"
      elif (( rc != 0 )) && grep -aqE '^(panic|fatal error):' "$log"; then
        verdict=panicked
      elif [[ "$verdict" == FAIL ]] || { [[ -n "$verdict" ]] && (( rc != 0 )); }; then
        verdict=failed
      fi
      case "$verdict" in
        PASS)
          passed=$((passed + 1))
          shard_note "listed passed: $entry: the entry can be dropped"
          ;;
        SKIP)
          skipped=$((skipped + 1))
          shard_note "listed skipped: $entry"
          ;;
        *)
          red=$((red + 1))
          shard_note "listed excused red: $entry: ${verdict:-no verdict}"
          print_failure_summary "$log"
          tail -n 40 "$log"
          ;;
      esac
    done
  fi

  local summary="browser lane summary: unlisted=${#unlisted[@]} listed passed=$passed red=$red skipped=$skipped"
  (( broken == 0 )) || summary="$summary failed=$broken"
  shard_note "$summary"
  if (( status == 0 && broken > 0 )); then status=1; fi
  exit "$status"
}

run_pkg_shard() {
  local pkg="$1"
  shift
  skip_package="$pkg"
  if (( $# >= 2 )) && is_nonneg_int "$1" && is_nonneg_int "$2"; then
    local index="$1"
    local count="$2"
    shift 2
    local selected
    selected="$(select_pkg_test_names "$pkg" "$index" "$count")" || exit $?
    local picked=()
    local name
    while IFS= read -r name; do
      [[ -z "$name" ]] && continue
      picked+=("$name")
    done <<< "$selected"
    if (( browser_lane )) && ! is_probe "$@"; then
      run_browser_shard "$pkg" "${picked[@]}" -- "$@"
    fi
    local pattern
    pattern="^($(IFS='|'; echo "${picked[*]}"))\$"
    if (( ${#pattern} <= max_run_bytes )); then
      run_go_phase go test -count=1 -timeout "$(pkg_go_timeout)" ${lane_tag:+"$lane_tag"} ${lite_flag:+"$lite_flag"} -run "$pattern" "$@" "$pkg"
    fi
    local status=0
    run_test_batches "$pkg" "${picked[@]}" -- -count=1 -timeout 8m ${lane_tag:+"$lane_tag"} ${lite_flag:+"$lite_flag"} "$@" || status=$?
    exit "$status"
  fi
  run_packages "$pkg" "$@"
}

verify_shards() {
  local lane="$1"
  local all_pkgs default_pkgs long_resolved
  all_pkgs="$(list_packages)" || return $?
  default_pkgs="$(select_pkg_list all)"

  # Resolve the long group to full module paths for comparison.
  long_resolved="$(while IFS= read -r pkg; do
    [[ -z "$pkg" ]] && continue
    if is_long_pkg "$pkg"; then
      printf '%s\n' "$pkg"
    fi
  done <<< "$all_pkgs" | LC_ALL=C sort)"

  # Verify default + long == all module packages with zero gaps/duplicates.
  local combined_all dupes
  combined_all="$(printf '%s\n%s\n' "$default_pkgs" "$long_resolved" | grep -v '^$' | LC_ALL=C sort)"
  dupes="$(printf '%s\n' "$combined_all" | uniq -d)"
  if [[ -n "$dupes" ]]; then
    echo "verify failed: duplicate packages between default and long:" >&2
    printf '%s\n' "$dupes" >&2
    exit 1
  fi
  if [[ "$combined_all" != "$all_pkgs" ]]; then
    echo "verify failed: default + long does not match the module inventory ($lane)" >&2
    exit 1
  fi

  # Resolve the same whole-selector union the runner uses to full module paths.
  local whole_pkgs rest_whole rest0 rest1 rest2 legacy_rest0 legacy_rest1 linux_pkgs matrix_pkgs module_prefix
  local i part rest4="" rest4_counts=""
  # Normalize relative names without go list, which would hide duplicates.
  module_prefix="$(printf '%s\n' "$all_pkgs" | sed -n 's|/internal/mcp$||p')"
  whole_pkgs="$(select_whole_pkg_list mcp+wsdashboard+ws-mcp+wsagent+rest)"
  matrix_pkgs="$(printf '%s\n' "$whole_pkgs" | sed "s|^\./|$module_prefix/|" | LC_ALL=C sort)"
  rest_whole="$(select_pkg_list rest 0 1)"
  for (( i = 0; i < 4; i++ )); do
    part="$(select_pkg_list rest "$i" 4)"
    rest4+="$part"$'\n'
    rest4_counts+="${rest4_counts:+,}$(printf '%s\n' "$part" | grep -c .)"
  done
  rest0="$(select_pkg_list rest 0 3)"
  rest1="$(select_pkg_list rest 1 3)"
  rest2="$(select_pkg_list rest 2 3)"
  legacy_rest0="$(select_pkg_list rest 0 2)"
  legacy_rest1="$(select_pkg_list rest 1 2)"
  local partition expected label
  # Check Linux's separate whole selectors; dashboard test partitions follow below.
  linux_pkgs=""
  for label in mcp wsagent rest ws-mcp wsdashboard; do
    linux_pkgs+="$(select_whole_pkg_list "$label")"$'\n'
  done
  linux_pkgs="$(printf '%s' "$linux_pkgs" | sed "s|^\./|$module_prefix/|" | LC_ALL=C sort)"
  for label in whole rest4 rest3 rest2 linux; do
    case "$label" in
      whole) partition="$matrix_pkgs"; expected="$default_pkgs" ;;
      rest4) partition="$(printf '%s' "$rest4" | LC_ALL=C sort)"; expected="$rest_whole" ;;
      rest3) partition="$(printf '%s\n%s\n%s\n' "$rest0" "$rest1" "$rest2" | LC_ALL=C sort)"; expected="$rest_whole" ;;
      rest2) partition="$(printf '%s\n%s\n' "$legacy_rest0" "$legacy_rest1" | LC_ALL=C sort)"; expected="$rest_whole" ;;
      linux) partition="$linux_pkgs"; expected="$default_pkgs" ;;
    esac
    dupes="$(printf '%s\n' "$partition" | uniq -d)"
    if [[ -n "$dupes" || "$partition" != "$expected" ]]; then
      echo "verify failed: $label CI partition has gaps or duplicate packages ($lane)" >&2
      printf '%s\n' "$dupes" >&2
      exit 1
    fi
  done

  # Verify every test-level partition used by the Linux and Windows matrices.
  local pkg n all_tests shard_tests
  for spec in "./internal/mcp:2" "./internal/mcp:12" "./internal/wsdashboard:3" "./internal/wsdashboard:6" "./cmd/ws-mcp:3" "./internal/wsagent:7"; do
    pkg="${spec%%:*}"
    n="${spec##*:}"
    all_tests="$(list_pkg_tests "$pkg")"
    shard_tests=""
    for (( i = 0; i < n; i++ )); do
      shard_tests+="$(select_pkg_test_names "$pkg" "$i" "$n")"$'\n'
    done
    shard_tests="$(printf '%s' "$shard_tests" | grep -v '^$' | LC_ALL=C sort)"
    dupes="$(printf '%s\n' "$shard_tests" | uniq -d)"
    if [[ -n "$dupes" ]]; then
      echo "verify failed: duplicate tests across $pkg shards:" >&2
      printf '%s\n' "$dupes" >&2
      exit 1
    fi
    if [[ "$shard_tests" != "$all_tests" ]]; then
      echo "verify failed: $pkg shards do not cover 100% of top-level tests" >&2
      exit 1
    fi
  done

  local total_count default_count
  total_count="$(printf '%s\n' "$all_pkgs" | grep -c .)"
  default_count="$(printf '%s\n' "$default_pkgs" | grep -c .)"
  echo "OK: $lane: $total_count packages total ($default_count default = mcp + wsdashboard + ws-mcp + wsagent + rest[$rest4_counts], plus ${#long_pkgs[@]} long); rest/4, rest/3 and legacy rest/2 package partitions, mcp/2+12, wsdashboard/3+6, ws-mcp/3, and wsagent/7 test shards verified with zero gaps and zero duplicates."
}

lane_tag="-tags=heavy,browser"
lite_flag=""
browser_lane=0
mode="${1:?usage: ci-test-shard.sh [lite] all|rest [I N]|long|mcp [I N]|wsdashboard [I N]|wswhiteboard [I N]|ws-mcp [I N]|wsagent [I N]|A+B[+C...]|verify|browser PKG [I N] [go test args...]}"
shift
if [[ "$mode" == lite ]]; then
  mode="${1:-}"
  if (( $# > 0 )); then shift; fi
  case "$mode" in
    all|rest|long|mcp|wsdashboard|wswhiteboard|ws-mcp|wsagent|*+*)
      lane_tag="-tags=browser"
      lite_flag="-short"
      skip_short=1
      ;;
    *)
      echo "invalid lite selector: $mode" >&2
      exit 2
      ;;
  esac
elif [[ "$mode" == browser ]]; then
  mode="${1:-}"
  if (( $# > 0 )); then shift; fi
  case "$mode" in
    wsdashboard|wswhiteboard|ws-mcp|mcp|wsagent) ;;
    *)
      echo "invalid browser selector: $mode" >&2
      exit 2
      ;;
  esac
  browser_lane=1
  rm -f "$log_dir/selected-tests.log"
  # A missing prerequisite must fail here, whatever the caller or CI prefers.
  export WS_ALLOW_PLAYWRIGHT_SKIP=0 WS_REQUIRE_FRONTEND_BUILD=1
fi

for arg in "$@"; do
  case "$arg" in
    -tags|--tags|-tags=*|--tags=*)
      echo "build tags are set by the full or lite selector" >&2
      exit 2
      ;;
  esac
  [[ "$arg" == -* ]] || continue
  name="${arg#-}"
  name="${name#-}"
  name="${name#test.}"
  case "$name" in
    short|short=1|short=t|short=T|short=TRUE|short=true|short=True) skip_short=1 ;;
    short=0|short=f|short=F|short=FALSE|short=false|short=False) skip_short="" ;;
  esac
  if (( browser_lane )); then
    case "${name%%=*}" in
      short|run|skip|args|exec)
        echo "the browser lane selects its own tests; remove $arg" >&2
        exit 2
        ;;
    esac
  fi
done

if [[ "$mode" != verify ]] && ! is_probe "$@"; then
  report_skips=1
  if (( browser_lane )); then browser_preflight || exit $?; fi
fi
if (( browser_lane )) && ! { (( $# >= 2 )) && is_nonneg_int "$1" && is_nonneg_int "$2"; }; then
  set -- 0 1 "$@"
fi

case "$mode" in
  *+*)
    if (( $# > 0 )) && is_nonneg_int "$1"; then
      echo "joined selectors do not accept I N: $mode" >&2
      exit 2
    fi
    selected="$(select_whole_pkg_list "$mode")"
    run_packages "$selected" "$@"
    ;;
  all)
    selected="$(select_pkg_list all)"
    run_packages "$selected" "$@"
    ;;
  rest)
    index=0
    count=1
    if (( $# >= 2 )) && is_nonneg_int "$1" && is_nonneg_int "$2"; then
      index="$1"
      count="$2"
      shift 2
    fi
    selected="$(select_pkg_list rest "$index" "$count")"
    run_packages "$selected" "$@"
    ;;
  long)
    run_packages "$(printf '%s\n' "${long_pkgs[@]}")" "$@"
    ;;
  mcp)
    run_pkg_shard ./internal/mcp "$@"
    ;;
  wsdashboard)
    run_pkg_shard ./internal/wsdashboard "$@"
    ;;
  wswhiteboard)
    run_pkg_shard ./internal/wswhiteboard "$@"
    ;;
  ws-mcp)
    run_pkg_shard ./cmd/ws-mcp "$@"
    ;;
  wsagent)
    run_pkg_shard ./internal/wsagent "$@"
    ;;
  verify)
    verify_shards full
    lane_tag="-tags=browser"
    verify_shards lite
    ;;
  *)
    echo "unknown shard mode: $mode" >&2
    exit 2
    ;;
esac
