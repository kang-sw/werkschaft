package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// Synthetic ladder regressions for the v0.56.1 hotfix corrections.
// Every test injects pure census/forceStop/stage/verify fakes and
// operates only on t.TempDir() files: no host process table, daemon,
// or live session is ever probed.

type ladderRegressionCounters struct {
	preflight int
	stop      int
	force     int
	census    int
	verify    int
	stage     int
	remediate int
}

// ladderRegressionHooks returns normalized real file-backed floor/intent
// hooks with every process-touching or quarantine seam replaced by a
// synthetic fake. Tests override individual fakes as needed; anything
// not overridden fails closed synthetically rather than probing a host.
func ladderRegressionHooks(c *ladderRegressionCounters) holderCutoverStartHooks {
	h := holderCutoverStartHooks{}.normalize()
	h.census = func(context.Context, string) ([]wsproctree.Survivor, error) {
		c.census++
		return nil, nil
	}
	h.forceStop = func(context.Context, string) ([]wsproctree.Survivor, error) {
		c.force++
		return nil, nil
	}
	h.preflight = func(context.Context, string) error {
		c.preflight++
		return fmt.Errorf("synthetic preflight must be overridden: %w", ErrCutoverRecordsUnresolved)
	}
	h.stopPriorMinorHolders = func(context.Context, string) error {
		c.stop++
		return errors.New("synthetic targeted stop must be overridden")
	}
	h.verifyQuiescent = func(context.Context, string) error {
		c.verify++
		return errors.New("synthetic quiescence must be overridden")
	}
	h.stage = func(context.Context, string) (holderCutoverStage, error) {
		c.stage++
		return holderCutoverStage{}, errors.New("synthetic stage must be overridden")
	}
	h.repairFloor = func(string, MinorFloorRepairOptions) (MinorFloorRepairResult, error) {
		return MinorFloorRepairResult{}, errors.New("synthetic floor repair must not run")
	}
	h.quarantineRecords = func(context.Context, string, *wsquarantine.Batch) error {
		c.remediate++
		return nil
	}
	h.quarantineHolders = func(context.Context, string, *wsquarantine.Batch) error {
		c.remediate++
		return nil
	}
	h.quarantineHosted = func(context.Context, string, *wsquarantine.Batch) error {
		c.remediate++
		return nil
	}
	return h
}

func ladderStage(ids ...string) holderCutoverStage {
	return holderCutoverStage{records: holderRecordPlan{agentIDs: append([]string(nil), ids...)}}
}

func ladderReadQuarantineContents(t *testing.T, dir string) string {
	t.Helper()
	root := filepath.Join(dir, wsquarantine.DirName)
	var b strings.Builder
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		b.Write(raw)
		b.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func ladderWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Combined owner scenario: a corrupt intent is backed up first, then
// the consented stage fails statically and post-floor remediation
// quarantines a legacy Python holder. The remediation batch must be
// fresh (the corrupt-intent batch was already closed and must never
// be reused), both artifacts preserved intact, and the targeted stop
// spent exactly once despite the static stage failure.
func TestCutoverLadderRegressionCorruptIntentAndPythonRemediation(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	corruptIntent := "{corrupt-intent-bytes\n"
	ladderWriteFile(t, filepath.Join(dir, holderCutoverIntentFile), corruptIntent)
	pyHolder := filepath.Join(dir, "holders", "legacy-python.json")
	ladderWriteFile(t, pyHolder, "synthetic-python-holder-bytes")

	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	hooks.stopPriorMinorHolders = func(context.Context, string) error { c.stop++; return nil }
	hooks.verifyQuiescent = func(context.Context, string) error { c.verify++; return nil }
	hooks.stage = func(context.Context, string) (holderCutoverStage, error) {
		c.stage++
		if c.stage == 1 {
			return holderCutoverStage{}, errors.New("synthetic static stage failure")
		}
		return ladderStage("alpha"), nil
	}
	hooks.quarantineHolders = func(_ context.Context, _ string, batch *wsquarantine.Batch) error {
		c.remediate++
		if _, err := batch.AddFile(pyHolder, map[string]string{"source": "legacy-python-holder"}); err != nil {
			return err
		}
		return nil
	}

	res, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
	if err != nil {
		t.Fatalf("ladder: %v", err)
	}
	if !res.pending || !res.floorCommitted || !res.stagedOK {
		t.Fatalf("result = %+v, want pending committed stage", res)
	}
	if len(res.agentIDs) != 1 || res.agentIDs[0] != "alpha" {
		t.Fatalf("agentIDs = %v, want [alpha]", res.agentIDs)
	}
	if c.stop != 1 || c.stage != 2 || c.force != 0 {
		t.Fatalf("stop/stage/force = %d/%d/%d, want 1/2/0 (no repeated targeted stop on static failure)", c.stop, c.stage, c.force)
	}
	// The counter increments once per remediator hook (records,
	// holders, hosted), so one remediate() pass reports 3.
	if c.remediate != 3 {
		t.Fatalf("remediation hook calls = %d, want 3 (one per remediator in a single pass)", c.remediate)
	}
	if res.quarantinePath == "" {
		t.Fatal("quarantinePath empty, want last batch path preserved")
	}
	if _, err := os.Stat(res.quarantinePath); err != nil {
		t.Fatalf("quarantinePath stat: %v", err)
	}
	contents := ladderReadQuarantineContents(t, dir)
	if !strings.Contains(contents, "{corrupt-intent-bytes") {
		t.Fatalf("corrupt intent not preserved in quarantine contents %q", contents)
	}
	if !strings.Contains(contents, "synthetic-python-holder-bytes") {
		t.Fatalf("python holder not preserved in quarantine contents %q", contents)
	}
	if got := readTestMinorFloor(t, dir); got != "0.57\n" {
		t.Fatalf("floor = %q, want 0.57", got)
	}
	intent := requireIntentPresent(t, dir)
	if intent.Floor != "0.57" || len(intent.AgentIDs) != 1 || intent.AgentIDs[0] != "alpha" {
		t.Fatalf("persisted intent = %+v, want floor 0.57 ids [alpha]", intent)
	}
}

// A malformed/dead Go holder fails the targeted stop, ForceStop sees
// zero process survivors, and the plain stage would succeed — but the
// post-stop Go quiescence verification must fail the attempt and
// route through post-floor remediation (verify again, then stage),
// spending the targeted stop only once.
func TestCutoverLadderRegressionDeadGoQuiescenceRemediation(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	deadRecord := filepath.Join(dir, "live", "holders-go", "dead.json")
	ladderWriteFile(t, deadRecord, "synthetic-dead-go-holder")

	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	hooks.stopPriorMinorHolders = func(context.Context, string) error {
		c.stop++
		return errors.New("synthetic malformed go holder record")
	}
	remediated := false
	hooks.verifyQuiescent = func(context.Context, string) error {
		c.verify++
		if !remediated {
			return errors.New("synthetic dead-pending go holder")
		}
		return nil
	}
	hooks.stage = func(context.Context, string) (holderCutoverStage, error) {
		c.stage++
		return ladderStage("alpha"), nil
	}
	hooks.quarantineHolders = func(_ context.Context, _ string, batch *wsquarantine.Batch) error {
		c.remediate++
		remediated = true
		if _, err := batch.AddFile(deadRecord, map[string]string{"source": "go-holder-record"}); err != nil {
			return err
		}
		return nil
	}

	res, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
	if err != nil {
		t.Fatalf("ladder: %v", err)
	}
	if !res.pending || !res.floorCommitted {
		t.Fatalf("result = %+v, want pending committed remediation", res)
	}
	if c.stop != 1 || c.stage != 1 || c.verify != 2 {
		t.Fatalf("stop/stage/verify = %d/%d/%d, want 1/1/2 (verify post-stop and again after remediation, stage only after cleanup)", c.stop, c.stage, c.verify)
	}
	if !remediated {
		t.Fatal("holder remediation did not run")
	}
	if got := readTestMinorFloor(t, dir); got != "0.57\n" {
		t.Fatalf("floor = %q, want 0.57", got)
	}
	if !strings.Contains(ladderReadQuarantineContents(t, dir), "synthetic-dead-go-holder") {
		t.Fatal("dead go holder record not preserved in quarantine")
	}
}

// Absent floor with no established state: the strict preflight must
// still run (legacy records are never skipped on absence) and refuse,
// while no targeted stop or force-stop is ever permitted and
// InspectCutoverAdmission agrees there is no destructive crossing.
func TestCutoverLadderRegressionAbsentFloorStrictPreflight(t *testing.T) {
	dir := t.TempDir() // fresh install: no floor, no established state
	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	hooks.preflight = func(context.Context, string) error {
		c.preflight++
		return fmt.Errorf("synthetic legacy records unresolved: %w", ErrCutoverRecordsUnresolved)
	}

	_, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
	if !errors.Is(err, ErrCutoverRecordsUnresolved) {
		t.Fatalf("ladder err = %v, want records-unresolved", err)
	}
	if c.preflight != 1 {
		t.Fatalf("preflight calls = %d, want 1 (strict preflight on absent floor)", c.preflight)
	}
	if c.stop != 0 || c.force != 0 {
		t.Fatalf("stop/force = %d/%d, want 0/0 (fresh install never forces)", c.stop, c.force)
	}
	if adm := InspectCutoverAdmission(dir, "0.57.0"); adm.Crossing {
		t.Fatalf("InspectCutoverAdmission = %+v, want no destructive crossing on fresh install", adm)
	}
}

// Absent floor with established state but a known endpoint naming the
// candidate minor: destructive permission is vetoed (same-minor
// workers are never forced), the strict preflight still runs, and
// InspectCutoverAdmission agrees.
func TestCutoverLadderRegressionAbsentFloorEndpointVeto(t *testing.T) {
	dir := t.TempDir()
	ladderWriteFile(t, filepath.Join(dir, endpointFileName),
		`{"schema_version":1,"port":29417,"pid":4242,"version":"0.57.0","token":"synthetic"}`)
	ladderWriteFile(t, filepath.Join(dir, sessionsDirName, "alpha", "note.txt"), "synthetic session state")
	if !establishedCutoverState(dir) {
		t.Fatal("establishedCutoverState = false, want true")
	}

	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	hooks.preflight = func(context.Context, string) error { c.preflight++; return nil }

	res, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
	if err != nil {
		t.Fatalf("ladder: %v", err)
	}
	if !res.crossing {
		t.Fatalf("result crossing = false, want strict crossing true: %+v", res)
	}
	if c.preflight != 1 || c.stop != 0 || c.force != 0 {
		t.Fatalf("preflight/stop/force = %d/%d/%d, want 1/0/0 (vetoed endpoint is non-destructive)", c.preflight, c.stop, c.force)
	}
	if adm := InspectCutoverAdmission(dir, "0.57.0"); adm.Crossing {
		t.Fatalf("InspectCutoverAdmission = %+v, want veto agreement (no crossing)", adm)
	}
}

// Pending recovery whose restage recomputes a new candidate ID must
// persist the changed union before returning for settlement, while
// the marker stays pending on disk.
func TestCutoverLadderRegressionPendingUnionPersisted(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.56\n")
	if err := writeHolderCutoverIntent(dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         "0.56", AgentIDs: []string{"alpha"},
	}); err != nil {
		t.Fatal(err)
	}
	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	hooks.verifyQuiescent = func(context.Context, string) error { c.verify++; return nil }
	hooks.stage = func(context.Context, string) (holderCutoverStage, error) {
		c.stage++
		return ladderStage("alpha", "beta"), nil
	}

	res, err := runCutoverLadder(context.Background(), dir, "0.56.1", false, false, hooks, io.Discard, nil)
	if err != nil {
		t.Fatalf("ladder: %v", err)
	}
	if !res.pending || len(res.agentIDs) != 2 {
		t.Fatalf("result = %+v, want pending [alpha beta]", res)
	}
	intent := requireIntentPresent(t, dir)
	if len(intent.AgentIDs) != 2 || intent.AgentIDs[0] != "alpha" || intent.AgentIDs[1] != "beta" {
		t.Fatalf("persisted intent = %+v, want changed union [alpha beta] before settlement", intent)
	}
	if c.stop != 0 || c.force != 0 {
		t.Fatalf("stop/force = %d/%d, want 0/0 on pending recovery", c.stop, c.force)
	}
}

// Corrupt intent after a committed floor: recovery is verified by a
// read-only restage before the corrupt marker is discarded into
// quarantine and replaced by a fresh valid intent.
func TestCutoverLadderRegressionCorruptIntentAfterCommittedFloor(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.56\n")
	ladderWriteFile(t, filepath.Join(dir, holderCutoverIntentFile), "{corrupt-after-commit\n")

	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	hooks.verifyQuiescent = func(context.Context, string) error { c.verify++; return nil }
	hooks.stage = func(context.Context, string) (holderCutoverStage, error) {
		c.stage++
		return ladderStage("alpha"), nil
	}

	res, err := runCutoverLadder(context.Background(), dir, "0.56.1", false, false, hooks, io.Discard, nil)
	if err != nil {
		t.Fatalf("ladder: %v", err)
	}
	if !res.pending || len(res.agentIDs) != 1 || res.agentIDs[0] != "alpha" {
		t.Fatalf("result = %+v, want pending [alpha] verified recovery", res)
	}
	if c.remediate != 0 {
		t.Fatalf("remediation calls = %d, want 0 on clean restage", c.remediate)
	}
	intent := requireIntentPresent(t, dir)
	if intent.Floor != "0.56" || len(intent.AgentIDs) != 1 || intent.AgentIDs[0] != "alpha" {
		t.Fatalf("fresh intent = %+v, want floor 0.56 [alpha] after discarding corrupt marker", intent)
	}
	if !strings.Contains(ladderReadQuarantineContents(t, dir), "{corrupt-after-commit") {
		t.Fatal("corrupt marker not preserved in quarantine after verified recovery")
	}
	if res.quarantinePath == "" {
		t.Fatal("quarantinePath empty, want corrupt-marker batch path")
	}
}

// A forward crossing that fails before its floor commit must preserve
// the prior committed settlement set carried in the pre-floor intent
// marker (crash-before-floor shape): the marker file and its IDs stay
// on disk for the next attempt.
func TestCutoverLadderRegressionPreFloorCarryPreservedOnForwardFailure(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.56\n")
	if err := writeHolderCutoverIntent(dir, holderCutoverIntent{
		SchemaVersion: holderCutoverIntentSchemaVersion,
		Floor:         "0.57", AgentIDs: []string{"alpha"},
	}); err != nil {
		t.Fatal(err)
	}
	survivor := wsproctree.Survivor{PID: 424242, Image: "ws-mcp"}
	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	hooks.census = func(context.Context, string) ([]wsproctree.Survivor, error) {
		c.census++
		return []wsproctree.Survivor{survivor}, nil
	}
	hooks.forceStop = func(context.Context, string) ([]wsproctree.Survivor, error) {
		c.force++
		return []wsproctree.Survivor{survivor}, errors.New("synthetic survivors remain")
	}
	hooks.stopPriorMinorHolders = func(context.Context, string) error {
		c.stop++
		return errors.New("synthetic targeted stop failure")
	}

	_, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
	if err == nil {
		t.Fatal("ladder err = nil, want forward crossing failure")
	}
	if c.stop != 1 || c.force != 1 {
		t.Fatalf("stop/force = %d/%d, want 1/1", c.stop, c.force)
	}
	intent := requireIntentPresent(t, dir)
	if intent.Floor != "0.57" || len(intent.AgentIDs) != 1 || intent.AgentIDs[0] != "alpha" {
		t.Fatalf("intent = %+v, want prior committed set preserved on forward failure", intent)
	}
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor = %q, want untouched 0.56", got)
	}
}

func TestCutoverLadderPristineCacheOnly(t *testing.T) {
	for _, tc := range []struct {
		name, artifact    string
		consent, pristine bool
	}{
		{name: "empty", pristine: true},
		{name: "cold startup", consent: true, pristine: true},
		{name: "previous floor", artifact: MinorFloorFile},
		{name: "floor witness", artifact: MinorFloorHighWaterFile},
		{name: "empty intent cleared before preflight", artifact: holderCutoverIntentFile},
		{name: "metadata", artifact: "metadata.sqlite", consent: true},
		{name: "orphan sidecar", artifact: "metadata.sqlite-wal"},
		{name: "hosted", artifact: "exec-jobs.db"},
		{name: "sessions", artifact: "sessions/alpha/agent.json"},
		{name: "legacy holders", artifact: "holders/one"},
		{name: "Go holders", artifact: "holders-go/one"},
		{name: "live holders", artifact: "live/holders-go/one"},
		{name: "same minor endpoint veto", artifact: endpointFileName, consent: true},
		{name: "used scratch", artifact: "companion/scratch/job"},
		{name: "unknown prior state", artifact: "other.db"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			switch tc.artifact {
			case "":
				if tc.consent {
					if err := os.MkdirAll(filepath.Join(dir, "companion", "scratch"), 0700); err != nil {
						t.Fatal(err)
					}
					for _, path := range []string{lockFileName, "launcher-start.lock", "dashboard.log", "dashboard.stderr.log", "dashboard.crash.log", "bin/ws-mcp-dashboard", "launcher/runtime"} {
						ladderWriteFile(t, filepath.Join(dir, path), "")
					}
				}
			case MinorFloorFile:
				writeTestMinorFloor(t, dir, "0.55\n")
			case holderCutoverIntentFile:
				if err := writeHolderCutoverIntent(dir, holderCutoverIntent{SchemaVersion: holderCutoverIntentSchemaVersion, Floor: "0.56"}); err != nil {
					t.Fatal(err)
				}
			case endpointFileName:
				ladderWriteFile(t, filepath.Join(dir, endpointFileName), `{"schema_version":1,"port":29417,"pid":4242,"version":"0.56.0","token":"synthetic"}`)
			default:
				ladderWriteFile(t, filepath.Join(dir, tc.artifact), "")
			}
			c := &ladderRegressionCounters{}
			hooks := ladderRegressionHooks(c)
			hooks.preflight = func(ctx context.Context, dir string) error {
				c.preflight++
				if tc.pristine {
					return preflightHolderCutover(ctx, dir)
				}
				// Isolate the census decision from record parsing.
				return nil
			}
			hooks.census = func(context.Context, string) ([]wsproctree.Survivor, error) {
				c.census++
				return []wsproctree.Survivor{{PID: 424242, Image: "ws-mcp"}}, nil
			}
			res, err := runCutoverLadder(context.Background(), dir, "0.56.1", tc.consent, false, hooks, io.Discard, nil)
			if c.preflight != 1 || c.stop != 0 || c.force != 0 {
				t.Fatalf("expected strict read-only preflight, got %+v, err=%v", c, err)
			}
			if tc.pristine {
				if err != nil || !res.crossing || c.census != 0 {
					t.Fatalf("fresh install: crossing=%v census=%d err=%v", res.crossing, c.census, err)
				}
			} else if !errors.Is(err, ErrCutoverHoldersActive) || c.census != 1 {
				t.Fatalf("expected one census and survivor refusal, census=%d err=%v", c.census, err)
			}
		})
	}
}
