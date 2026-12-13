#!/bin/sh
# Run from the repository root. OLD_MODULE must be an extracted v0.55.6 module.
set -eu
root=$(pwd)
old=${OLD_MODULE:-$root/.tests/t2-old/agents-plugin-tool}
new=$root/agents-plugin-tool
harness=internal/wsdashboard/testdata/t2/old_harness_test.go.txt
cp "$new/$harness" "$old/internal/wsdashboard/zz_t2_harness_test.go"
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT HUP INT TERM
for mode in sqlite file; do
 for age in within beyond; do
  export WS_T2_DIR="$fixture/$mode-$age" WS_T2_MODE=$mode WS_T2_AGE=$age
  mkdir -p "$WS_T2_DIR"
  (cd "$new" && go test -count=1 -v -run '^TestArchiveT2RoundTrip$' ./internal/wsdashboard -args -t2.dir="$WS_T2_DIR" -t2.mode=$mode -t2.age=$age -t2.phase=seed)
  (cd "$old" && go test -count=1 -v -run '^TestT2OldHarness$' ./internal/wsdashboard -args -t2.dir="$WS_T2_DIR" -t2.mode=$mode -t2.age=$age -t2.phase=old)
  (cd "$new" && go test -count=1 -v -run '^TestArchiveT2RoundTrip$' ./internal/wsdashboard -args -t2.dir="$WS_T2_DIR" -t2.mode=$mode -t2.age=$age -t2.phase=verify)
 done
done
