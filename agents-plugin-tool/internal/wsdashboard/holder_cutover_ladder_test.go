package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// Synthetic Phase-1 ladder suites complementing
// holder_cutover_ladder_regression_test.go (whose scenarios are not
// duplicated here). Every test injects hooks or a synthetic
// wsproctree backend installed only for this test binary run via
// wsproctree.InstallCutoverBackend and operates only on t.TempDir()
// files: no host process table is read, no real PID is probed or
// signalled, and no live daemon/session is touched. Fictional PIDs
// below exist solely as rows in the injected fakes.

// ladderSyntheticBackend is a minimal in-memory wsproctree.CutoverBackend.
// Terminate removes the synthetic row and records the kill; it never
// signals a real process.
type ladderSyntheticBackend struct {
	mu       sync.Mutex
	selfPID  int
	ownUser  string
	procs    map[int]wsproctree.ProcInfo
	killed   []int
	killErrs map[int]error
}

const ladderSyntheticUser = "uid:501"

func newLadderSyntheticBackend() *ladderSyntheticBackend {
	base := time.Date(2026, 12, 23, 4, 5, 6, 0, time.UTC)
	b := &ladderSyntheticBackend{
		selfPID:  9100,
		ownUser:  ladderSyntheticUser,
		procs:    map[int]wsproctree.ProcInfo{},
		killErrs: map[int]error{},
	}
	b.procs[1] = wsproctree.ProcInfo{PID: 1, PPID: 0, Image: "init", UID: "uid:0", Birth: "birth-1", BirthTime: base, CmdlineKnown: true}
	b.procs[b.selfPID] = wsproctree.ProcInfo{PID: b.selfPID, PPID: 1, Image: "wsdashboard-test", UID: ladderSyntheticUser, Birth: "birth-9100", BirthTime: base.Add(time.Second), CmdlineKnown: true}
	// One fictional same-user CLI ws-mcp survivor row.
	b.procs[424242] = wsproctree.ProcInfo{
		PID: 424242, PPID: 1, Image: "ws-mcp", ImagePath: filepath.Join("synthetic", "ws-mcp"),
		UID: ladderSyntheticUser, Birth: "birth-424242", BirthTime: base.Add(2 * time.Second),
		Cmdline: []string{"ws-mcp", "serve"}, CmdlineKnown: true,
	}
	return b
}

func (b *ladderSyntheticBackend) List(context.Context) ([]wsproctree.ProcInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]wsproctree.ProcInfo, 0, len(b.procs))
	for _, p := range b.procs {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out, nil
}

func (b *ladderSyntheticBackend) Inspect(_ context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.procs[pid]
	return p, ok, nil
}

func (b *ladderSyntheticBackend) CurrentUser(context.Context) (string, error) {
	return b.ownUser, nil
}

func (b *ladderSyntheticBackend) SelfPID() int { return b.selfPID }

func (b *ladderSyntheticBackend) Terminate(_ context.Context, p wsproctree.ProcInfo, _ bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.killErrs[p.PID]; err != nil {
		return err
	}
	if cur, ok := b.procs[p.PID]; !ok || cur.Birth != p.Birth {
		return nil // already gone or reused: nothing synthetic to signal
	}
	b.killed = append(b.killed, p.PID)
	delete(b.procs, p.PID)
	return nil
}

func (b *ladderSyntheticBackend) killedPIDs() []int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]int(nil), b.killed...)
}

func ladderIntentAbsent(t *testing.T, dir string) {
	t.Helper()
	if _, ok, err := readHolderCutoverIntent(dir); err != nil || ok {
		t.Fatalf("intent present (ok=%v err=%v), want absent", ok, err)
	}
}

// Ack paradox: after the prior consumer daemon is gone, the bounded
// targeted stop stalls because the original consumer never Acks. The
// ladder must not demand that Ack, fabricate one, or fail closed: it
// escalates to census-verified force-stop through the REAL
// cache-isolated census/force-stop defaults backed only by the installed
// synthetic backend, proves zero survivors in the fake table, and
// stages the dynamic 0.56 -> 0.57 crossing.
func TestHolderCutoverLadderAckStallBackendZeroProof(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.56\n")

	backend := newLadderSyntheticBackend()
	// The survivor runs from this cache root's staged binaries, so the
	// cache-isolated scope attributes it to dir. An unmarked image would
	// be spared on this non-default root.
	survivor := backend.procs[424242]
	survivor.Image, survivor.ImagePath = "ws-mcp-dashboard", filepath.Join(dir, "bin", "ws-mcp-dashboard")
	backend.procs[424242] = survivor
	restore := wsproctree.InstallCutoverBackend(backend)
	t.Cleanup(restore)

	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	// Production census/force defaults, resolved against the synthetic
	// backend installed above (test-only install, restored by Cleanup).
	production := defaultHolderCutoverStartHooks()
	hooks.census = production.census
	hooks.forceStop = production.forceStop
	hooks.stopPriorMinorHolders = func(context.Context, string) error {
		c.stop++
		return errors.New("synthetic Ack stall: original consumer never acked")
	}
	hooks.verifyQuiescent = func(context.Context, string) error { c.verify++; return nil }
	hooks.stage = func(context.Context, string) (holderCutoverStage, error) {
		c.stage++
		return ladderStage("alpha"), nil
	}

	res, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
	if err != nil {
		t.Fatalf("ladder after Ack stall: %v", err)
	}
	if !res.pending || !res.stagedOK || !res.crossing {
		t.Fatalf("result = %+v, want pending staged crossing", res)
	}
	if len(res.agentIDs) != 1 || res.agentIDs[0] != "alpha" {
		t.Fatalf("agentIDs = %v, want [alpha]", res.agentIDs)
	}
	if c.stop != 1 || c.stage != 1 || c.verify != 1 {
		t.Fatalf("stop/stage/verify = %d/%d/%d, want 1/1/1", c.stop, c.stage, c.verify)
	}
	if killed := backend.killedPIDs(); len(killed) != 1 || killed[0] != 424242 {
		t.Fatalf("synthetic backend kills = %v, want exactly [424242]", killed)
	}
	backend.mu.Lock()
	_, survivorStillPresent := backend.procs[424242]
	backend.mu.Unlock()
	if survivorStillPresent {
		t.Fatal("synthetic survivor still present after force-stop zero proof")
	}
	// T0 formats are unchanged: plain-text floor untouched by the
	// stage-only ladder path, v1 intent records the candidate minor.
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor = %q, want untouched 0.56 (ladder stage does not commit)", got)
	}
	intent := requireIntentPresent(t, dir)
	if intent.SchemaVersion != holderCutoverIntentSchemaVersion || intent.Floor != "0.57" ||
		len(intent.AgentIDs) != 1 || intent.AgentIDs[0] != "alpha" {
		t.Fatalf("intent = %+v, want v1 floor 0.57 [alpha]", intent)
	}
}

// No consent: a CLI/MCP-stdio ws-mcp survivor invisible to the record
// preflight refuses through census zero-proof — with the survivor in
// the structured diagnostic and not a single targeted stop, force
// stop, or stage attempted.
func TestHolderCutoverLadderNoConsentCLISurvivor(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.56\n")
	survivor := wsproctree.Survivor{PID: 424242, Image: "ws-mcp"}

	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	hooks.preflight = func(context.Context, string) error { c.preflight++; return nil }
	hooks.census = func(context.Context, string) ([]wsproctree.Survivor, error) {
		c.census++
		return []wsproctree.Survivor{survivor}, nil
	}

	_, err := runCutoverLadder(context.Background(), dir, "0.57.0", false, false, hooks, io.Discard, nil)
	if !errors.Is(err, ErrCutoverHoldersActive) {
		t.Fatalf("ladder err = %v, want holders-active", err)
	}
	diag := ExtractCutoverDiagnostic(err)
	if diag.Reason != "cutover_holders_active" || diag.SubReason != CutoverSubReasonSurvivorsPresent ||
		diag.Floor != "0.56" || len(diag.Survivors) != 1 ||
		diag.Survivors[0] != (CutoverSurvivor{PID: 424242, Image: "ws-mcp"}) {
		t.Fatalf("diagnostic = %+v, want holders_active/survivors_present floor 0.56 survivor 424242/ws-mcp", diag)
	}
	if c.preflight != 1 || c.census != 1 || c.stop != 0 || c.force != 0 || c.stage != 0 {
		t.Fatalf("preflight/census/stop/force/stage = %d/%d/%d/%d/%d, want 1/1/0/0/0 (never kill without consent)",
			c.preflight, c.census, c.stop, c.force, c.stage)
	}
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor = %q, want unchanged 0.56", got)
	}
	ladderIntentAbsent(t, dir)
}

// Bounded retry race: a writer reintroduces a survivor while staging
// fails. One reappearance retries the targeted stop within the bound
// and then stages; a permanent race exhausts exactly the bounded
// attempts and refuses with termination_failed detail, floor intact.
func TestHolderCutoverLadderBoundedRetryRace(t *testing.T) {
	survivor := wsproctree.Survivor{PID: 424242, Image: "ws-mcp"}

	t.Run("recovers after one race", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.56\n")
		c := &ladderRegressionCounters{}
		hooks := ladderRegressionHooks(c)
		censusCalls := 0
		hooks.census = func(context.Context, string) ([]wsproctree.Survivor, error) {
			c.census++
			censusCalls++
			if censusCalls == 2 { // post-stage classification: race reappeared
				return []wsproctree.Survivor{survivor}, nil
			}
			return nil, nil
		}
		hooks.stopPriorMinorHolders = func(context.Context, string) error { c.stop++; return nil }
		hooks.verifyQuiescent = func(context.Context, string) error { c.verify++; return nil }
		hooks.stage = func(context.Context, string) (holderCutoverStage, error) {
			c.stage++
			if c.stage == 1 {
				return holderCutoverStage{}, errors.New("synthetic writer race during stage")
			}
			return ladderStage("alpha"), nil
		}

		res, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
		if err != nil {
			t.Fatalf("ladder after race retry: %v", err)
		}
		if !res.pending || !res.stagedOK {
			t.Fatalf("result = %+v, want pending staged after retry", res)
		}
		if c.stop != 2 || c.stage != 2 || c.verify != 2 || c.census != 3 || c.force != 0 {
			t.Fatalf("stop/stage/verify/census/force = %d/%d/%d/%d/%d, want 2/2/2/3/0",
				c.stop, c.stage, c.verify, c.census, c.force)
		}
	})

	t.Run("permanent race exhausts bounded attempts", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.56\n")
		c := &ladderRegressionCounters{}
		hooks := ladderRegressionHooks(c)
		censusCalls := 0
		hooks.census = func(context.Context, string) ([]wsproctree.Survivor, error) {
			c.census++
			censusCalls++
			// Zero-proof censuses inside attempts (calls 1, 3, 5) pass;
			// every post-stage classification census (2, 4, 6) and the
			// remediation zero-proof census (7+) sees the race survivor.
			if censusCalls != 1 && censusCalls != 3 && censusCalls != 5 {
				return []wsproctree.Survivor{survivor}, nil
			}
			return nil, nil
		}
		hooks.forceStop = func(context.Context, string) ([]wsproctree.Survivor, error) {
			c.force++
			return []wsproctree.Survivor{survivor}, errors.New("synthetic survivor remains")
		}
		hooks.stopPriorMinorHolders = func(context.Context, string) error { c.stop++; return nil }
		hooks.verifyQuiescent = func(context.Context, string) error { c.verify++; return nil }
		hooks.stage = func(context.Context, string) (holderCutoverStage, error) {
			c.stage++
			return holderCutoverStage{}, errors.New("synthetic stage never converges")
		}

		_, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
		if err == nil {
			t.Fatal("ladder err = nil, want bounded exhaustion refusal")
		}
		if c.stop != cutoverStageAttempts || c.stage != cutoverStageAttempts || c.force != 1 {
			t.Fatalf("stop/stage/force = %d/%d/%d, want bounded %d/%d/1",
				c.stop, c.stage, c.force, cutoverStageAttempts, cutoverStageAttempts)
		}
		diag := ExtractCutoverDiagnostic(err)
		if diag.SubReason != CutoverSubReasonTerminationFailed || diag.Floor != "0.56" ||
			len(diag.Survivors) != 1 || diag.Survivors[0].PID != 424242 {
			t.Fatalf("diagnostic = %+v, want termination_failed floor 0.56 survivor 424242", diag)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor = %q, want unchanged 0.56", got)
		}
		ladderIntentAbsent(t, dir)
	})
}

// OS refusal detail: when force-stop is refused (synthetic access
// denied), the surviving PID/image and the concrete cause ride the
// typed diagnostic instead of collapsing to an opaque OK-only class;
// the floor and intent are untouched and nothing stages.
func TestHolderCutoverLadderOSRefusalDetail(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.56\n")
	survivor := wsproctree.Survivor{PID: 424242, Image: "ws-mcp"}

	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	hooks.stopPriorMinorHolders = func(context.Context, string) error {
		c.stop++
		return errors.New("synthetic targeted stop refused")
	}
	hooks.census = func(context.Context, string) ([]wsproctree.Survivor, error) {
		c.census++
		return []wsproctree.Survivor{survivor}, nil
	}
	hooks.forceStop = func(context.Context, string) ([]wsproctree.Survivor, error) {
		c.force++
		return []wsproctree.Survivor{survivor}, errors.New("synthetic OS access denied terminating ws-mcp")
	}

	_, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
	if err == nil {
		t.Fatal("ladder err = nil, want OS refusal")
	}
	if !errors.Is(err, ErrCutoverRecordsUnresolved) {
		t.Fatalf("ladder err = %v, want records-unresolved class", err)
	}
	if !strings.Contains(err.Error(), "synthetic OS access denied") {
		t.Fatalf("ladder err = %q, want concrete OS refusal cause preserved", err)
	}
	diag := ExtractCutoverDiagnostic(err)
	if diag.Reason != "cutover_records_unresolved" || diag.SubReason != CutoverSubReasonTerminationFailed ||
		diag.Floor != "0.56" || len(diag.Survivors) != 1 ||
		diag.Survivors[0] != (CutoverSurvivor{PID: 424242, Image: "ws-mcp"}) {
		t.Fatalf("diagnostic = %+v, want records_unresolved/termination_failed floor 0.56 survivor 424242/ws-mcp", diag)
	}
	if c.stop != 1 || c.force != 1 || c.stage != 0 || c.verify != 0 {
		t.Fatalf("stop/force/stage/verify = %d/%d/%d/%d, want 1/1/0/0", c.stop, c.force, c.stage, c.verify)
	}
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor = %q, want unchanged 0.56", got)
	}
	ladderIntentAbsent(t, dir)
}

// Same-minor restart never kills: even with consent latched, a
// candidate at the committed floor is not a crossing, so no census,
// preflight, targeted stop, force stop, or stage runs at all.
func TestHolderCutoverLadderSameMinorNeverKills(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.56\n")

	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	res, err := runCutoverLadder(context.Background(), dir, "0.56.1", true, false, hooks, io.Discard, nil)
	if err != nil {
		t.Fatalf("same-minor ladder: %v", err)
	}
	if res.crossing || res.pending || res.stagedOK {
		t.Fatalf("result = %+v, want plain non-crossing restart", res)
	}
	if c.preflight != 0 || c.census != 0 || c.stop != 0 || c.force != 0 || c.stage != 0 || c.verify != 0 {
		t.Fatalf("preflight/census/stop/force/stage/verify = %d/%d/%d/%d/%d/%d, want all 0 (no same-minor kills)",
			c.preflight, c.census, c.stop, c.force, c.stage, c.verify)
	}
	if got := readTestMinorFloor(t, dir); got != "0.56\n" {
		t.Fatalf("floor = %q, want unchanged 0.56", got)
	}
}

// Corrupt floor: trusted reconstruction evidence repairs the floor
// only after census zero proof (never lowering the fence, never an
// absent-floor window); genuinely unknowable evidence refuses with
// floor_unknown, preserves the corrupt bytes in place, and runs no
// repair, stop, force, or stage.
func TestHolderCutoverLadderCorruptFloorTrustedAndUnknown(t *testing.T) {
	t.Run("trusted evidence repaired after zero proof", func(t *testing.T) {
		dir := t.TempDir()
		ladderWriteFile(t, filepath.Join(dir, MinorFloorFile), "{corrupt-floor-bytes\n")
		c := &ladderRegressionCounters{}
		hooks := ladderRegressionHooks(c)
		hooks.readFloorState = func(string) MinorFloorState {
			return MinorFloorState{
				PhysicalError: errors.New("synthetic corrupt floor"),
				Evidence:      MinorVersion{Major: 0, Minor: 56},
				HasEvidence:   true,
			}
		}
		repairs := 0
		hooks.repairFloor = func(repairDir string, opts MinorFloorRepairOptions) (MinorFloorRepairResult, error) {
			repairs++
			if !opts.ZeroProofVerified {
				return MinorFloorRepairResult{}, fmt.Errorf("synthetic repair refuses without zero proof")
			}
			if opts.CandidateVersion != "0.57.0" {
				return MinorFloorRepairResult{}, fmt.Errorf("synthetic repair candidate = %q", opts.CandidateVersion)
			}
			if c.census == 0 || c.stop == 0 {
				return MinorFloorRepairResult{}, fmt.Errorf("repair attempted before targeted stop + zero proof (stop=%d census=%d)", c.stop, c.census)
			}
			writeTestMinorFloor(t, repairDir, "0.56\n")
			return MinorFloorRepairResult{
				EffectiveFloor: MinorVersion{Major: 0, Minor: 56}, HasEffectiveFloor: true, Repaired: true,
			}, nil
		}
		hooks.stopPriorMinorHolders = func(context.Context, string) error { c.stop++; return nil }
		hooks.verifyQuiescent = func(context.Context, string) error { c.verify++; return nil }
		hooks.stage = func(context.Context, string) (holderCutoverStage, error) {
			c.stage++
			return ladderStage("alpha"), nil
		}

		res, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
		if err != nil {
			t.Fatalf("ladder with trusted floor repair: %v", err)
		}
		if !res.pending || !res.stagedOK || !res.crossing {
			t.Fatalf("result = %+v, want pending staged dynamic crossing after repair", res)
		}
		if repairs != 1 {
			t.Fatalf("repair calls = %d, want 1", repairs)
		}
		if got := readTestMinorFloor(t, dir); got != "0.56\n" {
			t.Fatalf("floor = %q, want trusted 0.56 restored (never lowered, never absent)", got)
		}
		intent := requireIntentPresent(t, dir)
		if intent.Floor != "0.57" || len(intent.AgentIDs) != 1 || intent.AgentIDs[0] != "alpha" {
			t.Fatalf("intent = %+v, want floor 0.57 [alpha]", intent)
		}
	})

	t.Run("unknown evidence refuses and preserves corrupt bytes", func(t *testing.T) {
		dir := t.TempDir()
		floorPath := filepath.Join(dir, MinorFloorFile)
		ladderWriteFile(t, floorPath, "{corrupt-floor-bytes\n")
		c := &ladderRegressionCounters{}
		hooks := ladderRegressionHooks(c)
		hooks.readFloorState = func(string) MinorFloorState {
			return MinorFloorState{PhysicalError: errors.New("synthetic corrupt floor")}
		}
		repairRan := false
		hooks.repairFloor = func(string, MinorFloorRepairOptions) (MinorFloorRepairResult, error) {
			repairRan = true
			return MinorFloorRepairResult{}, errors.New("synthetic repair must not run without evidence")
		}

		_, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
		if err == nil {
			t.Fatal("ladder err = nil, want unknowable-floor refusal")
		}
		diag := ExtractCutoverDiagnostic(err)
		if diag.Reason != "cutover_records_unresolved" || diag.SubReason != CutoverSubReasonFloorUnknown {
			t.Fatalf("diagnostic = %+v, want records_unresolved/floor_unknown", diag)
		}
		if repairRan || c.stop != 0 || c.force != 0 || c.census != 0 || c.stage != 0 {
			t.Fatalf("repair/stop/force/census/stage ran (repair=%v counts %+v), want none", repairRan, c)
		}
		raw, rerr := os.ReadFile(floorPath)
		if rerr != nil || string(raw) != "{corrupt-floor-bytes\n" {
			t.Fatalf("corrupt floor after refusal = %q err=%v, want preserved intact", raw, rerr)
		}
		ladderIntentAbsent(t, dir)
	})
}

// Post-floor remediation restart: a statically failing stage (corrupt
// SQLite record, corrupt hosted-exec DB+sidecar pair, legacy Python
// holder descriptor) quarantines each synthetic artifact intact into
// one fresh batch after the floor commit, restages cleanly, and a
// second ladder run on the same directory settles as pending recovery
// with no further stop or force — clean-restart idempotence.
func TestHolderCutoverLadderRemediationCleanRestart(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.56\n")
	recordFile := filepath.Join(dir, sessionsDirName, "alpha", "record.json")
	hostedDB := filepath.Join(dir, "hosted_exec.db")
	hostedSidecar := filepath.Join(dir, "hosted_exec.db-wal")
	legacyPy := filepath.Join(dir, "holders", "legacy-python.json")
	ladderWriteFile(t, recordFile, "synthetic-corrupt-sqlite-record-bytes")
	ladderWriteFile(t, hostedDB, "synthetic-hosted-db-bytes")
	ladderWriteFile(t, hostedSidecar, "synthetic-hosted-sidecar-bytes")
	ladderWriteFile(t, legacyPy, "synthetic-legacy-python-bytes")

	c := &ladderRegressionCounters{}
	hooks := ladderRegressionHooks(c)
	hooks.stopPriorMinorHolders = func(context.Context, string) error { c.stop++; return nil }
	hooks.verifyQuiescent = func(context.Context, string) error { c.verify++; return nil }
	hooks.stage = func(context.Context, string) (holderCutoverStage, error) {
		c.stage++
		if c.stage == 1 {
			return holderCutoverStage{}, errors.New("synthetic corrupt record stage failure")
		}
		return ladderStage("alpha"), nil
	}
	add := func(path, source string) func(context.Context, string, *wsquarantine.Batch) error {
		return func(_ context.Context, _ string, batch *wsquarantine.Batch) error {
			c.remediate++
			_, err := batch.AddFile(path, map[string]string{"source": source})
			return err
		}
	}
	hooks.quarantineRecords = add(recordFile, "session-record")
	hooks.quarantineHolders = add(legacyPy, "legacy-python-holder")
	hooks.quarantineHosted = func(_ context.Context, _ string, batch *wsquarantine.Batch) error {
		c.remediate++
		if _, err := batch.AddFile(hostedDB, map[string]string{"source": "hosted-exec"}); err != nil {
			return err
		}
		_, err := batch.AddFile(hostedSidecar, map[string]string{"source": "hosted-exec-sidecar"})
		return err
	}

	res, err := runCutoverLadder(context.Background(), dir, "0.57.0", true, false, hooks, io.Discard, nil)
	if err != nil {
		t.Fatalf("remediation ladder: %v", err)
	}
	if !res.pending || !res.floorCommitted || !res.stagedOK {
		t.Fatalf("result = %+v, want pending committed restage", res)
	}
	if c.stop != 1 || c.stage != 2 || c.verify != 2 || c.force != 0 {
		t.Fatalf("stop/stage/verify/force = %d/%d/%d/%d, want 1/2/2/0", c.stop, c.stage, c.verify, c.force)
	}
	if got := readTestMinorFloor(t, dir); got != "0.57\n" {
		t.Fatalf("floor = %q, want committed 0.57", got)
	}
	intent := requireIntentPresent(t, dir)
	if intent.Floor != "0.57" || len(intent.AgentIDs) != 1 || intent.AgentIDs[0] != "alpha" {
		t.Fatalf("intent = %+v, want floor 0.57 [alpha]", intent)
	}
	for _, p := range []string{recordFile, hostedDB, hostedSidecar, legacyPy} {
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			t.Fatalf("remnant %s still at original path (stat err=%v), want quarantined intact", p, statErr)
		}
	}
	contents := ladderReadQuarantineContents(t, dir)
	for _, want := range []string{
		"synthetic-corrupt-sqlite-record-bytes", "synthetic-hosted-db-bytes",
		"synthetic-hosted-sidecar-bytes", "synthetic-legacy-python-bytes",
	} {
		if !strings.Contains(contents, want) {
			t.Fatalf("quarantine contents missing %q (got %q)", want, contents)
		}
	}

	// Clean restart: committed floor + pending intent, no consent
	// needed, and no targeted/force stop is spent settling.
	c2 := &ladderRegressionCounters{}
	hooks2 := ladderRegressionHooks(c2)
	hooks2.verifyQuiescent = func(context.Context, string) error { c2.verify++; return nil }
	hooks2.stage = func(context.Context, string) (holderCutoverStage, error) {
		c2.stage++
		return ladderStage("alpha"), nil
	}
	res2, err := runCutoverLadder(context.Background(), dir, "0.57.0", false, false, hooks2, io.Discard, nil)
	if err != nil {
		t.Fatalf("restart ladder: %v", err)
	}
	if !res2.pending || len(res2.agentIDs) != 1 || res2.agentIDs[0] != "alpha" {
		t.Fatalf("restart result = %+v, want pending [alpha]", res2)
	}
	if c2.stop != 0 || c2.force != 0 || c2.stage != 1 || c2.verify != 1 {
		t.Fatalf("restart stop/force/stage/verify = %d/%d/%d/%d, want 0/0/1/1",
			c2.stop, c2.force, c2.stage, c2.verify)
	}
	if got := readTestMinorFloor(t, dir); got != "0.57\n" {
		t.Fatalf("floor after restart = %q, want stable 0.57", got)
	}
	if after := ladderReadQuarantineContents(t, dir); after != contents {
		t.Fatalf("restart quarantine contents changed:\nbefore %q\nafter %q", contents, after)
	}
}
