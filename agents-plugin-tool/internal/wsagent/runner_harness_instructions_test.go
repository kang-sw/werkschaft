package wsagent

import (
	"context"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHarnessInstructionsComposition(t *testing.T) {
	regs := BuiltinBackendRegistrations()
	regs["extension-fixture"] = BackendRegistration{}
	for name := range regs {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			rec := Record{Backend: name, Model: "exact", Root: t.TempDir(), WSKey: "key"}
			parts := HarnessInstructionParts{Harness: "HARNESS LEVEL", Model: "MODEL LEVEL"}
			path, count, err := composeInstructionsWithBytes(dir, rec, Profile{WSTools: []string{"do"}}, PermissionReadOnly, false, "SYSTEM", "NOTES", "", "SCRATCH", parts.Text())
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(data) != count {
				t.Fatalf("bytes=%d want %d", count, len(data))
			}
			assertInstructionOrder(t, string(data), "SYSTEM", "NOTES", "HARNESS LEVEL", "MODEL LEVEL", "Your ws session key", "SCRATCH")
			path, _, err = composeLeadInstructionsWithBytes(dir, rec, "MANUAL", "", false, false, "SCRATCH", parts.Text())
			if err != nil {
				t.Fatal(err)
			}
			data, err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			assertInstructionOrder(t, string(data), "MANUAL", "Read ws/convention.read", "HARNESS LEVEL", "MODEL LEVEL", "SCRATCH")
			rec.WebResearchOnly = true
			path, _, err = composeInstructionsWithBytes(dir, rec, Profile{}, PermissionReadOnly, false, "SYSTEM", "NOTES", "", "", parts.Text())
			if err != nil {
				t.Fatal(err)
			}
			data, err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != "SYSTEM\n" {
				t.Fatalf("research instructions=%q", data)
			}
		})
	}
}

func assertInstructionOrder(t *testing.T, text string, parts ...string) {
	t.Helper()
	last := -1
	for _, part := range parts {
		i := strings.Index(text, part)
		if i <= last {
			t.Fatalf("%q out of order in %q", part, text)
		}
		last = i
		if strings.Count(text, part) != 1 {
			t.Fatalf("duplicate %q", part)
		}
	}
}

func TestHarnessInstructionsStampAndResume(t *testing.T) {
	for name, reg := range BuiltinBackendRegistrations() {
		t.Run(name, func(t *testing.T) {
			current := HarnessInstructionParts{Harness: "h", Model: "m1"}
			r := &Runner{instance: "daemon", opts: Options{Log: io.Discard, HarnessInstructions: func(string, string) (HarnessInstructionParts, error) { return current, nil }}}
			rec := Record{Backend: name, Model: "one", HolderID: "old"}
			r.applyHarnessInstructionsStamp(&rec, current, true, false, false, rec)
			old := rec
			current.Model = "m2"
			rec.Model = "two"
			got := r.harnessInstructionsStatus(rec)
			if got.State != HarnessInstructionsPending || !reflect.DeepEqual(got.Stale, []string{"model"}) || got.AppliedModel != "one" {
				t.Fatalf("switch=%+v", got)
			}
			rec.HolderID = "new"
			r.applyHarnessInstructionsStamp(&rec, current, true, true, reg.Lifecycle.ResumeReappliesInstructions, old)
			want := HarnessInstructionsPending
			if reg.Lifecycle.ResumeReappliesInstructions {
				want = HarnessInstructionsCurrent
			}
			if got = r.harnessInstructionsStatus(rec); got.State != want {
				t.Fatalf("resume=%+v want %s", got, want)
			}
			// Neither attach nor compaction performs setup, regardless of policy.
			before := *rec.HarnessInstructionsApplied
			r.applyHarnessInstructionsStamp(&rec, HarnessInstructionParts{}, false, false, true, rec)
			if !reflect.DeepEqual(before, *rec.HarnessInstructionsApplied) {
				t.Fatal("non-setup changed stamp")
			}
			r.applyHarnessInstructionsStamp(&rec, current, true, false, false, rec)
			if r.harnessInstructionsStatus(rec).State != HarnessInstructionsCurrent {
				t.Fatal("fresh setup did not clear")
			}
			for _, mutate := range []func(*Record){
				func(rec *Record) { rec.HolderID = "mismatch" },
				func(rec *Record) { rec.HarnessInstructionsApplied = nil },
				func(rec *Record) {
					s := *rec.HarnessInstructionsApplied
					s.HolderID = ""
					s.DaemonInstance = "different"
					rec.HolderID = ""
					rec.HarnessInstructionsApplied = &s
				},
				func(rec *Record) { rec.Backend = "different" },
			} {
				copy := rec
				mutate(&copy)
				if r.harnessInstructionsStatus(copy).State != HarnessInstructionsUnknown {
					t.Fatalf("untrusted=%+v", copy)
				}
			}
			// Resuming across daemon instances cannot rebind even a holder-bound stamp.
			copy := rec
			copy.HolderID = "other"
			r.instance = "next"
			r.applyHarnessInstructionsStamp(&copy, current, true, true, false, rec)
			if r.harnessInstructionsStatus(copy).State != HarnessInstructionsUnknown {
				t.Fatal("cross-daemon stamp rebound")
			}
		})
	}
}

func TestHarnessInstructionsLiveSwitchAndNotify(t *testing.T) {
	h := newHarness(t, map[string]string{"chat": chatProfile})
	h.runner.Close()
	var calls, notifications atomic.Int64
	h.config.HarnessInstructions = func(backend, model string) (HarnessInstructionParts, error) {
		calls.Add(1)
		return HarnessInstructionParts{Harness: "HARNESS LEVEL", Model: model}, errors.New("partial resolution")
	}
	h.runner = NewRunner(h.config)
	h.runner.Start(func(string, string) { notifications.Add(1) })
	t.Cleanup(h.runner.Close)
	id := h.create("chat").ID
	if h.state(id).HarnessInstructions != nil {
		t.Fatal("idle process has status")
	}
	if _, err := h.runner.Send(id, "hello"); err != nil {
		t.Fatal(err)
	}
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	eventually(t, "stamped", func() bool {
		s := h.state(id).HarnessInstructions
		return s != nil && s.State == HarnessInstructionsCurrent
	})
	c := h.runner.conv(id)
	c.do(func() { model := "other-model"; c.setSettings(&model, nil) })
	s := h.state(id)
	if !s.Process || s.HarnessInstructions.State != HarnessInstructionsPending || !reflect.DeepEqual(s.HarnessInstructions.Stale, []string{"model"}) {
		t.Fatalf("switch=%+v", s)
	}
	c.do(func() {
		if c.proc != p {
			t.Error("process replaced")
		}
	})
	beforeNotify := notifications.Load()
	h.runner.HarnessInstructionsChanged()
	if notifications.Load() <= beforeNotify {
		t.Fatal("no live notification")
	}
	p.reply("done")
	eventually(t, "turn settled", func() bool { return h.state(id).Status == StatusIdle })
	stopConvProcess(t, h.runner, id)
	if _, err := h.runner.Send(id, "next setup"); err != nil {
		t.Fatal(err)
	}
	second := h.backend.waitProc(t, 1)
	second.nextSent(t)
	eventually(t, "next setup current", func() bool {
		s := h.state(id).HarnessInstructions
		return s != nil && s.State == HarnessInstructionsCurrent
	})
	data, err := os.ReadFile(h.backend.start(1).Instructions)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "other-model") != 1 {
		t.Fatalf("next setup duplicated model: %s", data)
	}
	if calls.Load() == 0 {
		t.Fatal("resolver unused")
	}
}

func TestHarnessInstructionsEmptyAndExclusions(t *testing.T) {
	r := &Runner{instance: "daemon", opts: Options{Log: io.Discard, HarnessInstructions: func(string, string) (HarnessInstructionParts, error) { return HarnessInstructionParts{}, nil }}}
	rec := Record{Backend: "extension-fixture"}
	r.applyHarnessInstructionsStamp(&rec, HarnessInstructionParts{}, true, false, false, rec)
	if r.harnessInstructionsStatus(rec).State != HarnessInstructionsCurrent {
		t.Fatal("empty setup not stamped")
	}
	rec.CompanionRole = "body"
	if r.harnessInstructionsStatus(rec) != nil {
		t.Fatal("companion body status")
	}
	rec.CompanionRole = ""
	rec.WebResearchOnly = true
	if r.harnessInstructionsStatus(rec) != nil {
		t.Fatal("research status")
	}
	rec.WebResearchOnly = false
	r.opts.HarnessInstructions = nil
	if r.harnessInstructionsStatus(rec) != nil {
		t.Fatal("disabled hook status")
	}
}

// Use each real registration policy with a fake process so every destination
// exercises the runner call sites without invoking a paid/native harness.
func TestHarnessInstructionsRegisteredLaunches(t *testing.T) {
	regs := BuiltinBackendRegistrations()
	regs["extension-fixture"] = BackendRegistration{Lifecycle: LifecyclePolicy{ComposedLeadInstructions: true}}
	for name, reg := range regs {
		for _, lead := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/lead=%v", name, lead), func(t *testing.T) {
				h := newLeadHarness(t)
				backend := &fakeBackend{}
				reg.Backend = harnessInstructionBackend{backend}
				if reg.ProcessKind == ProcessDurable {
					reg.Backend = durableStartFixture{fakeBackend: backend}
				}
				reg.LeadProfile = "fixture-lead"
				h.opts.Backends = map[string]BackendRegistration{name: reg}
				writeStructured(t, filepath.Join(h.opts.Config.ConfigHome, "config.json"), map[string]string{
					ProfilePrefix + "fixture-lead":   fmt.Sprintf(`{"backend":%q,"lead":true,"model":"exact"}`, name),
					ProfilePrefix + "fixture-worker": fmt.Sprintf(`{"backend":%q,"model":"exact","ws_tools":["do"]}`, name),
				})
				h.opts.DaemonMCP = func(string) (MCPCommand, error) { return MCPCommand{Env: map[string]string{"FIXTURE": "yes"}}, nil }
				h.opts.WorkerNotes = func(string, string) (string, error) { return "WORKER NOTES", nil }
				h.opts.LeadManual = func(string, string, string) (string, error) { return "LEAD MANUAL", nil }
				var setups atomic.Int64
				h.opts.HarnessInstructions = func(got, model string) (HarnessInstructionParts, error) {
					setups.Add(1)
					if got != name || model != "exact" {
						t.Errorf("destination=(%s,%s)", got, model)
					}
					return HarnessInstructionParts{Harness: "HARNESS LEVEL", Model: "MODEL LEVEL"}, nil
				}
				h.runner = NewRunner(h.opts)
				if reg.ProcessKind == ProcessDurable {
					store, snap := openCutoverTestMeta(t, h.dir)
					h.runner.SetMeta(store, snap)
					h.runner.SetEndpoint("http://127.0.0.1:1")
				}
				h.runner.Start(nil)
				t.Cleanup(h.runner.Close)
				t.Cleanup(h.holders.drain)
				var st State
				if lead {
					st = h.lead(name, LeadOptions{})
				} else {
					var err error
					st, err = h.runner.Create("fixture-worker", h.root)
					if err != nil {
						t.Fatal(err)
					}
				}
				if !lead {
					c := h.runner.conv(st.ID)
					c.do(func() { c.systemPrompt = "CALLER SYSTEM" })
				}
				h.send(st.ID, "start")
				p := backend.waitProc(t, 0)
				if !lead && reg.ProcessKind != ProcessDurable {
					p.nextSent(t)
				}
				// No status read before this check: setup resolves exactly once.
				if setups.Load() != 1 {
					t.Fatalf("setup resolutions=%d", setups.Load())
				}
				spec := backend.start(0)
				data, err := os.ReadFile(spec.Instructions)
				if err != nil {
					t.Fatal(err)
				}
				if lead {
					assertInstructionOrder(t, string(data), "LEAD MANUAL", "Place <ws:split/>", "HARNESS LEVEL", "MODEL LEVEL")
				} else {
					assertInstructionOrder(t, string(data), "CALLER SYSTEM", "WORKER NOTES", "HARNESS LEVEL", "MODEL LEVEL", "Your ws session key")
				}
				eventually(t, "launch stamp", func() bool {
					s := h.state(st.ID).HarnessInstructions
					return s != nil && s.State == HarnessInstructionsCurrent
				})
				// A native compaction event preserves the applied evidence and process.
				c := h.runner.conv(st.ID)
				c.do(func() {
					before := *c.rec.HarnessInstructionsApplied
					originalProcess := c.proc
					c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}})
					if !reflect.DeepEqual(before, *c.rec.HarnessInstructionsApplied) {
						t.Error("native compaction changed stamp")
					}
					if c.proc != originalProcess {
						t.Error("native compaction replaced process")
					}
				})
			})
		}
	}
}

func TestHarnessInstructionsExactAndDisabledComposition(t *testing.T) {
	for _, tt := range []struct{ name, raw, model, wantHarness, wantModel string }{
		{"exact", `{"text":"HARNESS LEVEL","models":{"exact":{"text":"MODEL LEVEL"}}}`, "exact", "HARNESS LEVEL", "MODEL LEVEL"},
		{"unmatched", `{"text":"HARNESS LEVEL","models":{"exact":{"text":"MODEL LEVEL"}}}`, "other", "HARNESS LEVEL", ""},
		{"disabled", `{"disabled":true,"models":{"exact":{"text":"MODEL LEVEL","disabled":true}}}`, "exact", "", ""},
		{"empty", `{"text":""}`, "exact", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			value, err := wsconfig.ParseHarnessInstructions("extension-fixture", []byte(tt.raw))
			if err != nil {
				t.Fatal(err)
			}
			harness, model := value.Effective(tt.model)
			if harness != tt.wantHarness || model != tt.wantModel {
				t.Fatalf("effective=(%q,%q)", harness, model)
			}
			parts := HarnessInstructionParts{Harness: harness, Model: model}
			dir := t.TempDir()
			rec := Record{Root: t.TempDir()}
			worker, _, err := composeInstructionsWithBytes(dir, rec, Profile{}, PermissionReadOnly, false, "SYSTEM", "", "", "", parts.Text())
			if err != nil {
				t.Fatal(err)
			}
			workerData, err := os.ReadFile(worker)
			if err != nil {
				t.Fatal(err)
			}
			lead, _, err := composeLeadInstructionsWithBytes(dir, rec, "MANUAL", "", false, false, "", parts.Text())
			if err != nil {
				t.Fatal(err)
			}
			leadData, err := os.ReadFile(lead)
			if err != nil {
				t.Fatal(err)
			}
			for _, data := range []string{string(workerData), string(leadData)} {
				if strings.Contains(data, "HARNESS LEVEL") != (tt.wantHarness != "") || strings.Contains(data, "MODEL LEVEL") != (tt.wantModel != "") {
					t.Fatalf("unexpected levels: %s", data)
				}
			}
		})
	}
}

// A non-durable lead requires a holder-backed process. Keep that contract in
// the fixture rather than weakening startLead's production admission.
type harnessInstructionBackend struct{ *fakeBackend }
type harnessInstructionProcess struct{ *fakeProc }

func (p harnessInstructionProcess) HolderInfo() (string, int, bool) {
	return "instruction-fixture-holder", 123, true
}
func (harnessInstructionProcess) HolderKilled() bool         { return false }
func (harnessInstructionProcess) ReplayUntil(uint64, uint64) {}
func (harnessInstructionProcess) StopError() error           { return nil }
func (harnessInstructionProcess) Detach() bool               { return false }
func (b harnessInstructionBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	p, err := b.fakeBackend.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	if spec.onInjectedPrompt != nil {
		spec.onInjectedPrompt(spec.instructionsBytes)
	}
	return harnessInstructionProcess{p.(*fakeProc)}, nil
}
