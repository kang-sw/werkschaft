package wsagent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The recorded agy 1.5.9 resume keeps session/new's append in a new process.
// Accepting another append is not evidence that it replaces those defaults.
func TestHarnessInstructionAgyResume(t *testing.T) {
	for _, scenario := range []string{"same ID", "omitted ID", "missing evidence", "remapped ID"} {
		t.Run(scenario, func(t *testing.T) {
			const model = "gemini-3.8-flash"
			h, f := newAgyCutoverHarness(t)
			// Keep the synthetic agent's reported version at the cutover floor
			// too, so resume exercises the same ordinary dialect append.
			answer := func(holder, method string, params json.RawMessage) (string, string, bool) {
				result, msg, ok := f.answer(holder, method, params)
				if method == "initialize" {
					result = strings.Replace(result, "1.5.10", "1.5.14", 1)
				}
				return result, msg, ok
			}
			h.holders.acp = answer
			manual := "ordinary agy manual α"
			h.opts.LeadManual = func(_, _, _ string) (string, error) { return manual, nil }
			editInstructions(t, h.opts.Config, BackendAgy, `{"text":"harness-original-α","models":{"gemini-3.8-flash":{"text":"model-original-β"}}}`)
			settled := make(chan struct{}, 3)
			h.opts.OnLeadTurnSettled = func(string, LeadTurnSnapshot) { settled <- struct{}{} }
			h.startAt("http://127.0.0.1:1")
			id := h.lead(BackendAgy, LeadOptions{Model: model}).ID
			f.replyID = id

			// Compare the entire transport append to the ordinary launch file
			// plus the dialect part, including its newline and UTF-8 byte count.
			appendFor := func(holder, method, base, extra string) string {
				t.Helper()
				call := instructionRPC(t, h, holder, method)
				body, _ := jsonAt(call, "_meta", "antigravity", "systemPrompt", "append").(string)
				raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, id), "instructions.md"))
				if err != nil {
					t.Fatal(err)
				}
				suffix := "\n\n" + base + "\n\n" + extra + "\n"
				if base != "" && (!strings.HasSuffix(string(raw), suffix) ||
					strings.Count(string(raw), base) != 1 || strings.Count(string(raw), extra) != 1) {
					t.Fatalf("expected ordered defaults exactly once: %q", raw)
				}
				if strings.Count(string(raw), manual) != 1 || !strings.Contains(string(raw), h.record(id).WSKey) {
					t.Fatalf("ordinary manual or session key missing: %q", raw)
				}
				want := strings.TrimRight(string(raw), "\n") + "\n\n" + agyExecCutoverInstruction + "\n"
				if body != want || h.record(id).InjectedPromptBytes != len(want) {
					t.Fatalf("append = %q (%d recorded bytes), want %q (%d bytes)", body, h.record(id).InjectedPromptBytes, want, len(want))
				}
				config := instructionRPC(t, h, holder, "session/set_config_option")
				if jsonAt(config, "configId") != "model" || jsonAt(config, "value") != model {
					t.Fatalf("actual model setup = %s", config)
				}
				return body
			}
			finish := func(holder string) {
				t.Helper()
				wstestutil.Wait(t, "agy prompt submitted", func() (bool, string) {
					return len(agyPromptIDs(h, holder)) == 1, "waiting for exactly one session/prompt"
				})
				h.holders.out(holder, agyEndTurn(h, holder, 0))
				wstestutil.WaitSignal(t, "agy lead settled", settled)
				h.quiesce(id)
			}
			h.send(id, "initial")
			old := h.record(id)
			body := appendFor(old.HolderID, "session/new", "harness-original-α", "model-original-β")
			checkInstructionLaunch(t, h, id, BackendAgy, model, body, "harness-original-α", "model-original-β")
			finish(old.HolderID)
			old = h.record(id) // Drain the initial native ID before testing continuity.

			editInstructions(t, h.opts.Config, BackendAgy, `{"text":"harness-edited-γ","models":{"gemini-3.8-flash":{"text":"model-edited-δ"}}}`)
			h.runner.ReloadGlobalConfig()
			checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsPendingBoth)
			if got := h.record(id); got.HolderID != old.HolderID || got.AppliedInstructions == nil || *got.AppliedInstructions != *old.AppliedInstructions {
				t.Fatalf("Settings edit changed the recipient or applied hashes: %+v", got.AppliedInstructions)
			}
			if scenario == "missing evidence" {
				// Simulate an older writer dropping the optional member.
				h.runner.conv(id).do(func() {
					h.runner.conv(id).update(func(rec *Record) { rec.AppliedInstructions = nil })
				})
				checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsUnknown)
			}
			if _, err := h.runner.Stop(id); err != nil {
				t.Fatal(err)
			}
			manual = "ordinary agy manual revised ε"
			h.holders.set(func() {
				h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
					if method == "session/resume" {
						if rec, err := h.readRecord(id); err != nil || rec.HolderID != holder || rec.AppliedInstructions != nil {
							t.Errorf("before confirmation: holder=%q stamp=%+v error=%v", rec.HolderID, rec.AppliedInstructions, err)
						}
					}
					result, msg, ok := answer(holder, method, params)
					if method == "session/resume" {
						switch scenario {
						case "omitted ID":
							result = strings.Replace(result, `"sessionId":"agy-s1",`, "", 1)
						case "remapped ID":
							result = strings.Replace(result, "agy-s1", "unrelated-native", 1)
						}
					}
					return result, msg, ok
				}
			})
			h.send(id, "resume")
			resumed := h.record(id)
			resume := instructionRPC(t, h, resumed.HolderID, "session/resume")
			if resumed.HolderID == old.HolderID || jsonAt(resume, "sessionId") != old.SessionID {
				t.Fatalf("expected original native ID under a new holder: %s", resume)
			}
			body = appendFor(resumed.HolderID, "session/resume", "", "")
			for _, part := range []string{"harness-original-α", "model-original-β", "harness-edited-γ", "model-edited-δ"} {
				if strings.Contains(body, part) {
					t.Errorf("retaining resume re-sent default %q in %q", part, body)
				}
			}
			if scenario == "same ID" || scenario == "omitted ID" {
				want := *old.AppliedInstructions
				want.HolderID = resumed.HolderID
				if resumed.AppliedInstructions == nil || *resumed.AppliedInstructions != want {
					t.Errorf("carried evidence = %+v, want old hashes bound to %+v", resumed.AppliedInstructions, want)
				}
				checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsPendingBoth)
			} else {
				if resumed.AppliedInstructions != nil {
					t.Errorf("unproven resume published %+v", resumed.AppliedInstructions)
				}
				checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsUnknown)
			}
			finish(resumed.HolderID)

			// A file without a native ID is fresh for agy. Its next session/new
			// is allowed to apply the edited defaults once and become current.
			if _, err := h.runner.Stop(id); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "populated-session.jsonl")
			if err := os.WriteFile(path, []byte("prior session file\n"), 0600); err != nil {
				t.Fatal(err)
			}
			c := h.runner.conv(id)
			c.do(func() {
				c.update(func(rec *Record) { rec.SessionID, rec.SessionFile = "", path })
			})
			h.send(id, "fresh")
			fresh := h.record(id)
			if fresh.HolderID == resumed.HolderID || fresh.SessionFile != path || len(h.holders.acpInputs(fresh.HolderID, "session/resume")) != 0 {
				t.Fatal("file-only agy launch did not start fresh")
			}
			body = appendFor(fresh.HolderID, "session/new", "harness-edited-γ", "model-edited-δ")
			checkInstructionLaunch(t, h, id, BackendAgy, model, body, "harness-edited-γ", "model-edited-δ")
			finish(fresh.HolderID)
		})
	}
}

// Exercise publication before the queued SessionID event can hide a transient
// false claim. ACP keeps the requested ID if its successful reply omits one.
func TestLaunchInstructionAgyResumeConfirmation(t *testing.T) {
	for _, returned := range []string{"agy-s1", "", "remapped"} {
		t.Run("returned="+returned, func(t *testing.T) {
			r := NewRunner(Options{Config: instructionTestConfig(t), Backends: BuiltinBackendRegistrations()})
			t.Cleanup(r.Close)
			old := r.bindInstructions(r.instructionSetup(BackendAgy, "gemini-3.8-flash").stamp, "old-holder")
			c := &conv{r: r, deferRecordPersist: true, rec: Record{
				Backend: BackendAgy, Model: "gemini-3.8-flash", HolderID: "old-holder",
				SessionID: "agy-s1", AppliedInstructions: old,
			}}
			c.rememberInstructions(c.rec)
			c.rec.HolderID = ""
			setup := c.launchInstructions(c.rec)
			m := newAgyMapper("agy-s1")
			reply, err := json.Marshal(map[string]string{"sessionId": returned})
			if err != nil {
				t.Fatal(err)
			}
			// As in the stream mapper, handle the reply before publication,
			// leaving the resulting conversation event deliberately queued.
			m.mu.Lock()
			events := m.opened(reply)
			m.mu.Unlock()
			c.publishLaunch(false, &acpProcess{m: m}, setup, func() {}, func(rec *Record) { rec.HolderID = "next-holder" })
			check := func(wantKnown bool) {
				t.Helper()
				got := r.trustedInstructions(c.rec)
				if (got != nil) != wantKnown || got != nil && *got != *r.bindInstructions(old, "next-holder") {
					t.Fatalf("published evidence before/after queued ID = %+v, known=%t", got, wantKnown)
				}
			}
			check(returned != "remapped")
			for _, ev := range events {
				c.handle(ev)
			}
			check(returned != "remapped")
			c.handle(Event{SessionID: "later-remap"})
			check(false)
		})
	}
}
