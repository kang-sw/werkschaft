package wsagent

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const instructionTestHarness = "custom.ext"

func instructionTestConfig(t *testing.T) wsconfig.Options {
	t.Helper()
	cfg := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	t.Cleanup(wsconfig.CloseWatchers)
	return cfg
}

func newInstructionRunner(t *testing.T, cfg wsconfig.Options) *Runner {
	t.Helper()
	r := NewRunner(Options{
		Config: cfg, keepAwake: &fakeAwake{},
		Backends: map[string]BackendRegistration{
			instructionTestHarness: {}, BackendCodex: {}, "other": {},
		},
	})
	t.Cleanup(r.Close)
	return r
}

func editInstructions(t *testing.T, cfg wsconfig.Options, name, patch string) {
	t.Helper()
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.SetStructured(wsconfig.HarnessInstructionsPrefix+name, json.RawMessage(patch), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
}

func checkInstructionStatus(t *testing.T, r *Runner, id string, want wsdashboard.InstructionStatus) {
	t.Helper()
	if got := r.InstructionStatus(id); got != want {
		t.Fatalf("session %s status = %q, want %q", id, got, want)
	}
}

func TestInstructionSnapshotExactDestination(t *testing.T) {
	cfg := instructionTestConfig(t)
	editInstructions(t, cfg, "default", `{"text":"bucket"}`)
	editInstructions(t, cfg, "all", `{"text":"wildcard"}`)
	editInstructions(t, cfg, instructionTestHarness, `{"text":"  common\n","models":{"m.1/v":{"text":" exact "},"off":{"text":"hidden","disabled":true}}}`)
	r := newInstructionRunner(t, cfg)
	seed := wsconfig.DefaultHarnessInstructions(BackendCodex)
	for _, tc := range []struct{ name, model, base, extra string }{
		{BackendCodex, "m.1/v", *seed.Text, ""},
		{instructionTestHarness, "m.1/v", "common", "exact"},
		{instructionTestHarness, "off", "common", ""},
		{instructionTestHarness, "", "common", ""},
		{instructionTestHarness, "m.1", "common", ""},
		{instructionTestHarness, "M.1/v", "common", ""},
		{instructionTestHarness, " m.1/v", "common", ""},
		{"other", "m.1/v", "", ""},
	} {
		got := r.instructionSetup(tc.name, tc.model)
		want := AppliedInstructions{
			Harness: tc.name, Model: tc.model,
			HarnessHash: fmt.Sprintf("%x", sha256.Sum256([]byte(tc.base))),
			ModelHash:   fmt.Sprintf("%x", sha256.Sum256([]byte(tc.extra))),
		}
		if got.harnessText != tc.base || got.modelText != tc.extra || got.stamp == nil || *got.stamp != want {
			t.Errorf("setup for %q %q = %q %q %+v, want %q %q %+v", tc.name, tc.model, got.harnessText, got.modelText, got.stamp, tc.base, tc.extra, want)
		}
	}
	for _, name := range []string{"default", "all", "Custom.ext", "custom", ""} {
		if got := r.instructionSetup(name, "m.1/v"); got != (instructionSetup{}) {
			t.Errorf("unregistered %q acquired a setup: %+v", name, got)
		}
	}
}

func TestInstructionStatusPerRunningSession(t *testing.T) {
	cfg := instructionTestConfig(t)
	editInstructions(t, cfg, instructionTestHarness, `{"text":"base","models":{"a":{"text":"one"},"b":{"text":"two"},"c":{"text":" one "}}}`)
	r := newInstructionRunner(t, cfg)
	setup := r.instructionSetup(instructionTestHarness, "a")
	// A change between composition and confirmed launch must not be credited
	// to the process that received the earlier text.
	editInstructions(t, cfg, instructionTestHarness, `{"text":"new"}`)
	r.ReloadGlobalConfig()
	old := r.bindInstructions(setup.stamp, "holder")
	proc := &fakeProc{}
	c := &conv{proc: proc, rec: Record{Backend: instructionTestHarness, Model: "a", HolderID: "holder", AppliedInstructions: old}}
	r.convs["first"] = c
	r.convs["second"] = &conv{proc: &fakeProc{}, rec: Record{Backend: instructionTestHarness, Model: "b",
		AppliedInstructions: r.bindInstructions(r.instructionSetup(instructionTestHarness, "b").stamp, "")}}
	checkInstructionStatus(t, r, "first", wsdashboard.InstructionsPendingHarness)
	checkInstructionStatus(t, r, "second", wsdashboard.InstructionsCurrent)
	c.rec.Model = "b"
	checkInstructionStatus(t, r, "first", wsdashboard.InstructionsPendingBoth)

	editInstructions(t, cfg, instructionTestHarness, `{"text":" base "}`)
	checkInstructionStatus(t, r, "first", wsdashboard.InstructionsPendingBoth)
	r.ReloadGlobalConfig()
	checkInstructionStatus(t, r, "first", wsdashboard.InstructionsPendingModel)
	checkInstructionStatus(t, r, "second", wsdashboard.InstructionsPendingHarness)
	c.rec.Model = "c"
	checkInstructionStatus(t, r, "first", wsdashboard.InstructionsCurrent)
	c.rec.Model = ""
	checkInstructionStatus(t, r, "first", wsdashboard.InstructionsPendingModel)
	c.rec.Model = "a"
	editInstructions(t, cfg, instructionTestHarness, `{"models":{"a":{"disabled":true}}}`)
	r.ReloadGlobalConfig()
	checkInstructionStatus(t, r, "first", wsdashboard.InstructionsPendingModel)
	editInstructions(t, cfg, instructionTestHarness, `{"disabled":true}`)
	r.ReloadGlobalConfig()
	checkInstructionStatus(t, r, "first", wsdashboard.InstructionsPendingBoth)
	if c.proc != proc || c.rec.AppliedInstructions != old || setup.stamp.HolderID != "" || setup.harnessText != "base" || setup.modelText != "one" {
		t.Fatal("reload or bind changed the original setup, process or evidence")
	}
	// A resume retaining earlier text only changes the recipient.
	c.rec.AppliedInstructions = r.bindInstructions(r.trustedInstructions(c.rec), "resumed")
	c.rec.HolderID = "resumed"
	checkInstructionStatus(t, r, "first", wsdashboard.InstructionsPendingBoth)
	if old.HolderID != "holder" {
		t.Fatal("rebind mutated a shared stamp")
	}
	c.rec.AppliedInstructions = r.bindInstructions(r.instructionSetup(c.rec.Backend, c.rec.Model).stamp, "resumed")
	checkInstructionStatus(t, r, "first", wsdashboard.InstructionsCurrent)

	r.parked = map[string]bool{"parked": true}
	r.convs["asleep"] = &conv{rec: c.rec}
	r.convs["closed"] = &conv{proc: proc, closed: true, rec: c.rec}
	before := wsstate.FileIOCounters()
	for range 100 {
		checkInstructionStatus(t, r, "first", wsdashboard.InstructionsCurrent)
		for _, id := range []string{"missing", "asleep", "parked", "closed"} {
			checkInstructionStatus(t, r, id, "")
		}
	}
	after := wsstate.FileIOCounters()
	if ops := after["file_io_total"] - after["file_io_watch"] - (before["file_io_total"] - before["file_io_watch"]); ops != 0 || !r.parked["parked"] {
		t.Fatalf("inspection used %d file operations, parked=%v", ops, r.parked)
	}
}

func TestAppliedInstructionsEvidence(t *testing.T) {
	cfg := instructionTestConfig(t)
	editInstructions(t, cfg, instructionTestHarness, `{"disabled":true,"text":"hidden","models":{"m":{"disabled":true,"text":"hidden"}}}`)
	r := newInstructionRunner(t, cfg)
	next := newInstructionRunner(t, cfg)
	if r.daemonNonce == "" || next.daemonNonce == "" || r.daemonNonce == next.daemonNonce {
		t.Fatal("runner nonce missing or reused")
	}
	c := &conv{proc: &fakeProc{}, rec: Record{Backend: instructionTestHarness, Model: "m"}}
	r.convs["id"], next.convs["id"] = c, c
	stamp := r.instructionSetup(c.rec.Backend, c.rec.Model).stamp
	empty := fmt.Sprintf("%x", sha256.Sum256(nil))
	if stamp == nil || stamp.HarnessHash != empty || stamp.ModelHash != empty {
		t.Fatalf("disabled setup = %+v", stamp)
	}
	checkInstructionStatus(t, r, "id", wsdashboard.InstructionsUnknown)
	c.rec.AppliedInstructions = r.bindInstructions(stamp, "")
	checkInstructionStatus(t, r, "id", wsdashboard.InstructionsCurrent)
	checkInstructionStatus(t, next, "id", wsdashboard.InstructionsUnknown)
	c.rec.HolderID = "new"
	checkInstructionStatus(t, r, "id", wsdashboard.InstructionsUnknown)
	bound := r.bindInstructions(c.rec.AppliedInstructions, "new")
	c.rec.AppliedInstructions = bound
	checkInstructionStatus(t, next, "id", wsdashboard.InstructionsCurrent)
	c.rec.HolderID = "older-relaunch"
	checkInstructionStatus(t, r, "id", wsdashboard.InstructionsUnknown)
	if r.bindInstructions(r.trustedInstructions(c.rec), "other") != nil {
		t.Fatal("stale evidence carried to a new holder")
	}
	c.rec.HolderID = ""
	checkInstructionStatus(t, r, "id", wsdashboard.InstructionsUnknown)
	c.rec.HolderID = "new"
	c.rec.Backend = "other"
	checkInstructionStatus(t, r, "id", wsdashboard.InstructionsUnknown)
	c.rec.Backend = instructionTestHarness
	for _, corrupt := range []func(*AppliedInstructions){
		func(a *AppliedInstructions) { a.DaemonNonce = r.daemonNonce },
		func(a *AppliedInstructions) { a.HarnessHash = "" },
		func(a *AppliedInstructions) { a.ModelHash = strings.Repeat("z", 64) },
		func(a *AppliedInstructions) { a.HarnessHash = "ab" },
	} {
		bad := *bound
		corrupt(&bad)
		c.rec.AppliedInstructions = &bad
		checkInstructionStatus(t, r, "id", wsdashboard.InstructionsUnknown)
	}
}

func TestAppliedInstructionsRecord(t *testing.T) {
	cfg := instructionTestConfig(t)
	editInstructions(t, cfg, instructionTestHarness, `{"text":"private-base","models":{"m":{"text":"private-model"}}}`)
	r := newInstructionRunner(t, cfg)
	for _, holder := range []string{"", "held"} {
		rec := Record{Backend: instructionTestHarness, Model: "m", HolderID: holder}
		rec.AppliedInstructions = r.bindInstructions(r.instructionSetup(rec.Backend, rec.Model).stamp, holder)
		raw, err := json.Marshal(rec)
		if err != nil || bytes.Contains(raw, []byte("private-")) {
			t.Fatalf("record contained instructions or failed to marshal: %v", err)
		}
		var wire struct {
			Stamp map[string]string `json:"applied_instructions"`
		}
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{
			"harness": rec.Backend, "model": rec.Model,
			"harness_hash": rec.AppliedInstructions.HarnessHash,
			"model_hash":   rec.AppliedInstructions.ModelHash,
		}
		if holder == "" {
			want["daemon_nonce"] = r.daemonNonce
		} else {
			want["holder_id"] = holder
		}
		if !maps.Equal(wire.Stamp, want) {
			t.Fatalf("stamp fields = %v, want %v", wire.Stamp, want)
		}
		var reopened Record
		if err := json.Unmarshal(raw, &reopened); err != nil || r.trustedInstructions(reopened) == nil {
			t.Fatalf("stamp did not survive record round trip: %v", err)
		}
		reopened.AppliedInstructions = nil
		raw, err = json.Marshal(reopened)
		if err != nil || bytes.Contains(raw, []byte("applied_instructions")) {
			t.Fatalf("missing stamp serialized: %v", err)
		}
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		r.convs["id"] = &conv{proc: &fakeProc{}, rec: rec}
		checkInstructionStatus(t, r, "id", wsdashboard.InstructionsUnknown)
	}
}

func TestInstructionStatusConfigErrors(t *testing.T) {
	cfg := instructionTestConfig(t)
	r := newInstructionRunner(t, cfg)
	var log bytes.Buffer
	r.opts.Log = &log
	for _, name := range []string{instructionTestHarness, "other"} {
		r.convs[name] = &conv{proc: &fakeProc{}, rec: Record{Backend: name, AppliedInstructions: r.bindInstructions(r.instructionSetup(name, "").stamp, "")}}
		checkInstructionStatus(t, r, name, wsdashboard.InstructionsCurrent)
	}
	path, err := wsconfig.GlobalPath(cfg)
	if err != nil {
		t.Fatal(err)
	}
	reload := func(raw string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		wsconfig.InvalidatePath(path)
		r.ReloadGlobalConfig()
	}
	reload(`{"structured_overrides":{"agent.harness_instructions.custom.ext":{"text":"private-base","disabled":123}}}`)
	checkInstructionStatus(t, r, instructionTestHarness, wsdashboard.InstructionsUnknown)
	checkInstructionStatus(t, r, "other", wsdashboard.InstructionsCurrent)
	if got := r.instructionSetup(instructionTestHarness, ""); got != (instructionSetup{}) {
		t.Fatal("malformed row produced setup evidence")
	}
	reload(`{"structured_overrides":`)
	checkInstructionStatus(t, r, instructionTestHarness, wsdashboard.InstructionsUnknown)
	checkInstructionStatus(t, r, "other", wsdashboard.InstructionsUnknown)
	if strings.Contains(log.String(), "private-base") {
		t.Fatal("logged instruction text")
	}
	reload(`{}`)
	checkInstructionStatus(t, r, instructionTestHarness, wsdashboard.InstructionsCurrent)
}

func TestInstructionSnapshotConcurrentReload(t *testing.T) {
	cfg := instructionTestConfig(t)
	const patchA = `{"text":"base-A","models":{"m":{"text":"extra-A"}}}`
	const patchB = `{"text":"base-B","models":{"m":{"text":"extra-B"}}}`
	editInstructions(t, cfg, instructionTestHarness, patchA)
	r := newInstructionRunner(t, cfg)
	initial := r.instructionSetup(instructionTestHarness, "m")
	r.convs["id"] = &conv{proc: &fakeProc{}, rec: Record{Backend: instructionTestHarness, Model: "m", AppliedInstructions: r.bindInstructions(initial.stamp, "")}}
	var wg sync.WaitGroup
	start := make(chan struct{})
	// Alternate each writer's payload so even a writer that acquires the
	// file lock repeatedly has to publish new text at both levels.
	patches := []string{patchA, patchB}
	for writer := range patches {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
			<-start
			for i := range 10 {
				patch := patches[(i+writer)%len(patches)]
				if err := resolver.SetStructured(wsconfig.HarnessInstructionsPrefix+instructionTestHarness, json.RawMessage(patch), wsconfig.ScopeGlobal); err != nil {
					t.Error(err)
					return
				}
				r.ReloadGlobalConfig()
				for range 100 {
					got := r.instructionSetup(instructionTestHarness, "m")
					pairA := got.harnessText == "base-A" && got.modelText == "extra-A"
					pairB := got.harnessText == "base-B" && got.modelText == "extra-B"
					if (!pairA && !pairB) || got.stamp == nil ||
						got.stamp.HarnessHash != fingerprintInstruction(got.harnessText).hash ||
						got.stamp.ModelHash != fingerprintInstruction(got.modelText).hash {
						t.Error("setup combined different settings revisions")
						return
					}
					if status := r.InstructionStatus("id"); status != wsdashboard.InstructionsCurrent && status != wsdashboard.InstructionsPendingBoth {
						t.Errorf("inconsistent status %q", status)
						return
					}
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	view, err := wsconfig.LoadHarnessInstructions(cfg)
	if err != nil {
		t.Fatal(err)
	}
	base, extra := view.Resolve(instructionTestHarness, "m")
	if got := r.instructionSetup(instructionTestHarness, "m"); got.harnessText != base || got.modelText != extra {
		t.Fatal("last global write lost after concurrent reloads")
	}
}
