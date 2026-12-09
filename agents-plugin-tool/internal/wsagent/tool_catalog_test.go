package wsagent

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestWorkerToolCatalogComposeAndSpawn(t *testing.T) {
	const catalog = "<tool-catalog hash=\"abcdef012345\">\nworker catalog\n</tool-catalog>"
	for _, text := range []string{"", catalog} {
		dir := t.TempDir()
		path, err := composeInstructions(dir, Record{Root: dir, WSKey: "worker"}, Profile{WSTools: []string{"doc"}}, "system", "", "", text)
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
			h := newHarness(t, map[string]string{"chat": chatProfile})
			var mu sync.Mutex
			var log bytes.Buffer
			h.config.Log = &workerNotesLogWriter{mu: &mu, buf: &log}
			var backend, root, key string
			var allowed []string
			var permission PermissionLevel
			h.config.WorkerToolCatalog = func(b, d, k string, tools []string, p PermissionLevel) (string, error) {
				backend, root, key, allowed, permission = b, d, k, slices.Clone(tools), p
				if degraded {
					return catalog, errors.New("catalog fixture failure")
				}
				return catalog, nil
			}
			h.runner.Close()
			h.start()
			h.spawn("catalog", leadParent)
			spec := h.backend.waitProcStart(t, 0)
			raw, err := os.ReadFile(spec.Instructions)
			if err != nil || !strings.Contains(string(raw), catalog) {
				t.Fatalf("%v\n%s", err, raw)
			}
			// Backend start follows rendering; its publication establishes ordering.
			if backend == "" || root != h.root || key == "" || len(allowed) == 0 || permission == "" {
				t.Fatalf("callback: %q %q %q %v %q", backend, root, key, allowed, permission)
			}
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
	if hash, known := h.runner.InstalledCatalogHash(id); known || hash != "" {
		t.Fatalf("installed catalog reader after attach = %q, %v", hash, known)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.installedCatalogHash != "" {
			failf("attach retained unknown launch hash")
		}
		if got := c.renderPendingNote(compactionRestoreMarker); !strings.Contains(got, changed) {
			failf("attach: %s", got)
		}
	})
}
