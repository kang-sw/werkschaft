package wsagent

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestWorkerToolCatalogComposeAndSpawn(t *testing.T) {
	t.Parallel()
	const catalog = "<tool-catalog hash=\"abcdef012345\">\nworker catalog\n</tool-catalog>"
	for _, text := range []string{"", catalog} {
		dir := t.TempDir()
		path, err := composeInstructions(dir, Record{Root: dir, WSKey: "worker"}, Profile{WSTools: []string{"doc"}}, PermissionReadOnly, "system", "", "", text)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(raw), catalog) != (text != "") {
			t.Fatalf("%v\n%s", err, raw)
		}
	}
	for _, degraded := range []bool{false, true} {
		t.Run(map[bool]string{false: "normal", true: "degraded"}[degraded], func(t *testing.T) {
			// Catalog composition requires the profile to expose its executor.
			h := newHarness(t, map[string]string{"chat": strings.Replace(chatProfile, `"tools":["Read"]`, `"tools":["Read"],"ws_tools":["do","doc","git.status"]`, 1)})
			var mu sync.Mutex
			var log bytes.Buffer
			h.config.Log = &workerNotesLogWriter{mu: &mu, buf: &log}
			var backend, root, key string
			var allowed []string
			var permission PermissionLevel
			var workerForwards bool
			h.config.WorkerToolCatalog = func(b, d, k string, tools []string, p PermissionLevel, forwards bool) (string, error) {
				backend, root, key, allowed, permission, workerForwards = b, d, k, slices.Clone(tools), p, forwards
				if degraded {
					return catalog, errors.New("catalog fixture failure")
				}
				return catalog, nil
			}

			h.config.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
				return "WRONG lead restore", nil
			}
			h.config.WorkerRestoreBundle = func(b, d, k string, cause RestoreCause, _ []AgentChild, tools []string, p PermissionLevel, forwards bool) (string, error) {
				if b != backend || d != root || k != key || !slices.Equal(tools, allowed) || p != permission || forwards != workerForwards {
					return "", errors.New("worker restore authority mismatch")
				}
				return "<ws-restore>\n" + catalog + "\n</ws-restore>", nil
			}
			h.runner.Close()
			h.start()
			spawned := h.spawn("catalog", leadParent)
			spec := h.backend.waitProcStart(t, 0)
			raw, err := os.ReadFile(spec.Instructions)
			if err != nil || !strings.Contains(string(raw), catalog) {
				t.Fatalf("%v\n%s", err, raw)
			}
			// Backend start follows rendering; its publication establishes ordering.
			if backend == "" || root != h.root || key == "" || len(allowed) == 0 || permission == "" || workerForwards {
				t.Fatalf("callback: %q %q %q %v %q forwards=%v", backend, root, key, allowed, permission, workerForwards)
			}

			c := h.runner.conv(spawned.ID)
			c.doT(t, func(failf func(string, ...any)) {
				if c.installedCatalogHash != "abcdef012345" {
					failf("worker launch hash=%q", c.installedCatalogHash)
				}
				for _, marker := range []string{compactionRestoreMarker, restartRestoreMarker} {
					got := c.renderPendingNote(marker)
					if strings.Contains(got, "WRONG") || strings.Contains(got, "status=\"error\"") {
						failf("restore: %s", got)
					}
					if marker == compactionRestoreMarker && !strings.Contains(got, "status=\"current\"") {
						failf("dedup: %s", got)
					}
				}
			})
			if degraded {
				mu.Lock()
				logged := log.String()
				mu.Unlock()
				if !strings.Contains(logged, "catalog fixture failure") {
					t.Fatal(logged)
				}
			}
		})
	}
}

func TestHostedLeadInstalledCatalogCompactionAndRestart(t *testing.T) {
	t.Parallel()
	const full = "<tool-catalog hash=\"abcdef012345\">\nlaunch catalog\n</tool-catalog>"
	const changed = "<tool-catalog hash=\"012345abcdef\">\nchanged catalog\n</tool-catalog>"
	h := newLeadHarness(t)
	h.opts.LeadManual = func(_, _, _ string) (string, error) { return full, nil }
	bundle := full
	h.opts.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
		return "<ws-restore>\n" + bundle + "\n</ws-restore>", nil
	}
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "start")
	holder := h.holder(id)
	eventually(t, "lead catalog installed", func() bool { return len(h.userInputs(holder)) == 1 })
	c := h.runner.conv(id)
	if hash, known := h.runner.InstalledCatalogHash(id); !known || hash != "abcdef012345" {
		t.Fatalf("installed catalog reader after launch = %q, %v", hash, known)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.installedCatalogHash != "abcdef012345" {
			failf("launch hash=%q", c.installedCatalogHash)
		}
		unchanged := c.renderPendingNote(compactionRestoreMarker)
		if !strings.Contains(unchanged, "status=\"current\"") || strings.Contains(unchanged, "launch catalog") {
			failf("unchanged: %s", unchanged)
		}
		if restart := c.renderPendingNote(restartRestoreMarker); !strings.Contains(restart, full) {
			failf("restart: %s", restart)
		}
		bundle = changed
		for i := 0; i < 2; i++ {
			got := c.renderPendingNote(compactionRestoreMarker)
			if !strings.Contains(got, changed) || strings.Contains(got, "status=\"current\"") {
				failf("changed compaction %d: %s", i, got)
			}
			if c.installedCatalogHash != "abcdef012345" {
				failf("transient restore overwrote launch hash")
			}
		}
	})
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	h.runner.Close()
	h.holders.restart()
	h.start()
	eventually(t, "lead reattached", func() bool {
		cc := h.runner.conv(id)
		if cc == nil {
			return false
		}
		ready := false
		cc.do(func() { ready = !cc.replaying })
		return ready
	})
	c = h.runner.conv(id)
	if hash, known := h.runner.InstalledCatalogHash(id); !known || hash != "abcdef012345" {
		t.Fatalf("installed catalog reader after attach = %q, %v", hash, known)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.installedCatalogHash != "abcdef012345" {
			failf("attach did not recover launch hash")
		}
		if got := c.renderPendingNote(compactionRestoreMarker); !strings.Contains(got, changed) {
			failf("attach: %s", got)
		}
		bundle = full
		if got := c.renderPendingNote(compactionRestoreMarker); !strings.Contains(got, "status=\"current\"") || strings.Contains(got, "launch catalog") {
			failf("attach matching: %s", got)
		}
		if got := c.renderPendingNote(restartRestoreMarker); !strings.Contains(got, full) {
			failf("attach restart: %s", got)
		}
	})
}

func TestWorkerToolCatalogRestartRestoresProfile(t *testing.T) {
	h, got := childHarness(t)
	w := h.spawnWorker("medium")
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("done")
	eventually(t, "worker report", func() bool { return len(got.lead()) == 1 })
	h.asleep(w.ID)
	var allowed []string
	var permission PermissionLevel
	h.runner.conv(w.ID).doT(t, func(failf func(string, ...any)) {
		allowed = slices.Clone(h.runner.conv(w.ID).workerAllowedTools)
		permission = h.runner.conv(w.ID).workerPermissionLevel
	})
	h.runner.Close()
	h.config.RestoreBundle = func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) { return "WRONG", nil }
	h.config.WorkerRestoreBundle = func(_, _, _ string, cause RestoreCause, _ []AgentChild, tools []string, level PermissionLevel, forwards bool) (string, error) {
		if cause != RestoreRestart || !slices.Equal(tools, allowed) || len(tools) == 0 || level != permission {
			return "", errors.New("restart worker authority mismatch")
		}
		return "<ws-restore>restricted restart</ws-restore>", nil
	}
	h.start()
	if _, err := h.runner.Send(w.ID, "wake"); err != nil {
		t.Fatal(err)
	}
	text := h.backend.waitProc(t, 1).nextSent(t)
	if !strings.Contains(text, "restricted restart") || strings.Contains(text, "WRONG") {
		t.Fatal(text)
	}
}

func TestWorkerToolCatalogThreadsMayHoldTokenAndReadOnlySteer(t *testing.T) {
	t.Parallel()
	type call struct {
		permission     PermissionLevel
		workerForwards bool
		hasSpawnPB     bool
	}
	var mu sync.Mutex
	var calls []call
	h, _ := agentHarness(t, func(o *Options) {
		o.WorkerToolCatalog = func(_, _, _ string, tools []string, permission PermissionLevel, forwards bool) (string, error) {
			mu.Lock()
			calls = append(calls, call{
				permission:     permission,
				workerForwards: forwards,
				hasSpawnPB:     slices.Contains(tools, AgentSpawnPlaybookTool),
			})
			mu.Unlock()
			return "<tool-catalog hash=\"0123456789ab\">\ncatalog\n</tool-catalog>", nil
		}
	})

	// 1. Read-only reviewer with delegates: true gets workerForwards=true and omits raw agent.spawn steer.
	h.agentRunning(h.leadCaller(), AgentSpawnRequest{
		Prompt:       "review diff",
		Tier:         "small",
		Authority:    "read-only",
		SystemPrompt: "Reviewer prompt.",
	})
	roText := instructionsOf(t, h.backend.start(0))
	if !strings.Contains(roText, wantChildReadOnlySpawnSteer) || strings.Contains(roText, "Use ws `agent.spawn`") {
		t.Fatalf("read-only worker steer wrong:\n%s", roText)
	}
	assertChildMailboxGuidance(t, roText, true)

	// 2. Workdir-write handler gets workerForwards=true and keeps full agent.spawn steer.
	h.agentRunning(h.leadCaller(), AgentSpawnRequest{
		Prompt:       "coordinate review",
		Tier:         "small",
		Authority:    "workdir-write",
		SystemPrompt: "Review handler prompt.",
	})
	wwText := instructionsOf(t, h.backend.start(1))
	if !strings.Contains(wwText, wantChildSpawnSteer) {
		t.Fatalf("workdir-write worker steer missing full spawn steer:\n%s", wwText)
	}
	assertChildMailboxGuidance(t, wwText, true)

	// 3. Read-only delegates: false worker strips agent.spawn_playbook from allowedTools and omits spawn steer.
	h.agentRunning(h.leadCaller(), AgentSpawnRequest{
		Prompt:       "audit docs",
		Tier:         "small",
		Authority:    "read-only",
		SystemPrompt: PlaybookNoDelegatesMarker + "\nFresh reader audit.",
	})
	noDelText := instructionsOf(t, h.backend.start(2))
	if strings.Contains(noDelText, "agent.spawn_playbook") || strings.Contains(noDelText, "Use ws `agent.spawn`") || strings.Contains(noDelText, "Continue a hosted child") {
		t.Fatalf("delegates:false worker leaked spawn steer:\n%s", noDelText)
	}
	assertChildMailboxGuidance(t, noDelText, true)

	mu.Lock()
	got := slices.Clone(calls)
	mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("WorkerToolCatalog calls = %+v, want 3", got)
	}
	if got[0] != (call{permission: PermissionReadOnly, workerForwards: true, hasSpawnPB: true}) {
		t.Errorf("read-only reviewer call = %+v", got[0])
	}
	if got[1] != (call{permission: PermissionWorkdirWrite, workerForwards: true, hasSpawnPB: true}) {
		t.Errorf("workdir-write handler call = %+v", got[1])
	}
	if got[2].permission != PermissionReadOnly || got[2].hasSpawnPB {
		t.Errorf("delegates:false worker call = %+v, want read-only without agent.spawn_playbook", got[2])
	}
}

func TestToolCatalogReadInstalledInstructions(t *testing.T) {
	for _, tt := range []struct{ name, text, want string }{
		{"missing", "", ""},
		{"untagged", "manual", ""},
		{"tagged", `<tool-catalog hash="abcdef012345">
catalog
</tool-catalog>`, "abcdef012345"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.name != "missing" {
				if err := os.WriteFile(filepath.Join(dir, "instructions.md"), []byte(tt.text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if got := readInstalledCatalogHash(dir); got != tt.want {
				t.Fatalf("hash=%q, want %q", got, tt.want)
			}
		})
	}
}

func TestWorkerToolCatalogProjectionFallback(t *testing.T) {
	const projected = "<tool-catalog hash=\"abcdef012345\">\nprepare\n</tool-catalog>"
	const legacy = "<tool-catalog hash=\"012345abcdef\">\ngit.status\n</tool-catalog>"
	for _, tc := range []struct {
		name, mode                          string
		narrowed, supplied, empty, fallback bool
	}{
		{"enforce", "enforce", true, true, false, false},
		{"suppressed", "enforce", true, true, true, false},
		{"optional-callback", "enforce", true, false, false, true},
		{"off", "off", false, true, false, true},
		{"shadow", "shadow", false, true, false, true},
		{"warn", "warn", false, true, false, true},
		{"degraded", "enforce", false, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, map[string]string{"chat": strings.Replace(chatProfile, `"tools":["Read"]`, `"tools":["Read"],"ws_tools":["do","doc","prepare","git.status"]`, 1)})
			h.config.WorkerToolProjection = func(string, string, string, []string, PermissionLevel, bool, WorkerToolExposure) (WorkerToolProjection, error) {
				result := WorkerToolProjection{PrepareMode: tc.mode, Narrowed: tc.narrowed}
				if tc.supplied {
					block := projected
					if tc.empty {
						block = ""
					}
					result.ToolCatalog = &block
				}
				return result, nil
			}
			calls := 0
			h.config.WorkerToolCatalog = func(string, string, string, []string, PermissionLevel, bool) (string, error) {
				calls++
				return legacy, nil
			}
			h.runner.Close()
			h.start()
			spawned := h.spawn("catalog", leadParent)
			spec := h.backend.waitProcStart(t, 0)
			raw, err := os.ReadFile(spec.Instructions)
			if err != nil {
				t.Fatal(err)
			}
			want := projected
			hash := "abcdef012345"
			if tc.empty {
				want, hash = "", ""
			}
			if tc.fallback {
				want, hash = legacy, "012345abcdef"
			}
			if (calls == 1) != tc.fallback || calls > 1 {
				t.Fatalf("legacy callback calls=%d fallback=%v", calls, tc.fallback)
			}
			if want != "" && !strings.Contains(string(raw), want) {
				t.Fatalf("installed catalog missing %q", want)
			}
			if tc.empty && (strings.Contains(string(raw), projected) || strings.Contains(string(raw), legacy)) {
				t.Fatal("suppressed projection fell back to a catalog")
			}
			c := h.runner.conv(spawned.ID)
			c.doT(t, func(failf func(string, ...any)) {
				if c.installedCatalogHash != hash {
					failf("installed catalog hash=%q want=%q", c.installedCatalogHash, hash)
				}
			})
		})
	}
}
