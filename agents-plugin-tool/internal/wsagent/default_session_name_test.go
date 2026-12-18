package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestCreateLeadDefaultSessionName(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t).start()
	seen := map[string]bool{}
	for _, label := range []string{"", "   ", "  Custom name  "} {
		st, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{Label: label})
		if err != nil {
			t.Fatal(err)
		}
		if st.Label == "" || seen[st.Label] {
			t.Fatalf("empty or duplicate label: %q", st.Label)
		}
		seen[st.Label] = true
		if strings.TrimSpace(label) != "" && st.Label != strings.TrimSpace(label) {
			t.Fatal(st.Label)
		}
		raw, err := os.ReadFile(filepath.Join(h.dir, "sessions", st.ID, "label.json"))
		if err != nil {
			t.Fatal(err)
		}
		var stored struct{ Label string }
		if err := json.Unmarshal(raw, &stored); err != nil || stored.Label != st.Label {
			t.Fatalf("stored %s: %v", raw, err)
		}
	}
	for _, label := range []string{"bad\nlabel", strings.Repeat("x", 65)} {
		if _, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{Label: label}); err == nil {
			t.Fatal("invalid label accepted")
		}
	}
}

func TestCreateLeadLeadLabelDedupAndHistoricalIgnored(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t).start()
	first := h.lead(BackendClaude, LeadOptions{Label: "Alpha"})
	if first.Label != "Alpha" {
		t.Fatalf("first explicit label = %q, want Alpha", first.Label)
	}
	second := h.lead(BackendClaude, LeadOptions{Label: " alpha "})
	if second.Label != "alpha 2" {
		t.Fatalf("case-insensitive collision = %q, want alpha 2", second.Label)
	}
	third := h.lead(BackendClaude, LeadOptions{Label: "Alpha"})
	if third.Label != "Alpha 3" {
		t.Fatalf("second collision = %q, want Alpha 3", third.Label)
	}
	unique := h.lead(BackendClaude, LeadOptions{Label: "Unique Explicit"})
	if unique.Label != "Unique Explicit" {
		t.Fatalf("unique explicit label = %q", unique.Label)
	}
	raw, err := os.ReadFile(filepath.Join(h.dir, "sessions", second.ID, "label.json"))
	if err != nil {
		t.Fatalf("read persisted label: %v", err)
	}
	var stored struct{ Label string }
	if err := json.Unmarshal(raw, &stored); err != nil || stored.Label != "alpha 2" {
		t.Fatalf("persisted label %s: %v", raw, err)
	}
	long := strings.Repeat("y", 64)
	boundedBase := h.lead(BackendClaude, LeadOptions{Label: long})
	if boundedBase.Label != long {
		t.Fatalf("max-length unique label = %q", boundedBase.Label)
	}
	boundedCollision := h.lead(BackendClaude, LeadOptions{Label: long})
	if boundedCollision.Label == long || utf8.RuneCountInString(boundedCollision.Label) > 64 || !strings.HasSuffix(boundedCollision.Label, " 2") {
		t.Fatalf("max-length collision = %q (runes=%d)", boundedCollision.Label, utf8.RuneCountInString(boundedCollision.Label))
	}

	historical := h.lead(BackendClaude, LeadOptions{Label: "Historical"})
	if historical.Label != "Historical" {
		t.Fatalf("historical seed label = %q", historical.Label)
	}
	if _, err := h.runner.CloseConversation(historical.ID); err != nil {
		t.Fatalf("close historical session: %v", err)
	}
	fresh := h.lead(BackendClaude, LeadOptions{Label: "Historical"})
	if fresh.Label != "Historical" {
		t.Fatalf("historical label was eagerly scanned: got %q, want Historical", fresh.Label)
	}
}

func TestCreateLeadLeadLabelConcurrentReservation(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t).start()
	const n = 8
	labels, errs := make([]string, n), make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			st, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{Label: "Shared"})
			labels[i], errs[i] = st.Label, err
		}(i)
	}
	close(start)
	wg.Wait()
	seen := map[string]string{}
	for i, label := range labels {
		if errs[i] != nil || label == "" {
			t.Fatalf("concurrent create %d label=%q err=%v", i, label, errs[i])
		}
		key := strings.ToLower(strings.TrimSpace(label))
		if prev, ok := seen[key]; ok {
			t.Fatalf("concurrent duplicate labels %q and %q", prev, label)
		}
		seen[key] = label
	}
}

func TestCreateLeadLabelHTTP(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t).start()
	for _, label := range []string{"", "  Explicit name  "} {
		response := h.route(localBrowser, "POST", "/agents/leads", map[string]any{"root": h.root, "harness": BackendClaude, "label": label})
		if response.status != 201 {
			t.Fatalf("create: %d %s", response.status, response.body)
		}
		var st State
		if err := json.Unmarshal([]byte(response.body), &st); err != nil {
			t.Fatal(err)
		}
		if st.Label == "" || (label != "" && st.Label != strings.TrimSpace(label)) {
			t.Fatalf("response %s", response.body)
		}
	}
}

func TestCreateLeadLabelExclusions(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	for _, opts := range []LeadOptions{
		{CompanionRole: companionRoleWork},
		{HireRequestID: "request-label-test", HireLabel: "Hired peer"},
	} {
		st, err := h.runner.CreateLead(BackendClaude, h.root, opts)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(h.dir, "sessions", st.ID, "label.json"))
		if opts.CompanionRole != "" {
			if !os.IsNotExist(err) || st.Label != "" {
				t.Fatalf("companion label %s %v", raw, err)
			}
		} else {
			var stored struct{ Label string }
			if err != nil || json.Unmarshal(raw, &stored) != nil || stored.Label != opts.HireLabel {
				t.Fatalf("hired label %s %v", raw, err)
			}
		}
	}
}

func TestCreateLeadLabelSQLite(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	store, snap := openCutoverTestMeta(t, h.dir)
	h.runner = NewRunner(h.opts)
	h.runner.SetMeta(store, snap)
	h.runner.Start(nil)
	t.Cleanup(h.runner.Close)
	st, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := store.Load(context.Background())
	if err != nil || persisted.Labels[st.ID] == "" || persisted.Labels[st.ID] != st.Label {
		t.Fatalf("SQLite label %q: %v", persisted.Labels[st.ID], err)
	}
	rec, err := h.readRecord(st.ID)
	if err != nil || rec.Label != "" {
		t.Fatalf("label must remain authoritative in labels table: %q %v", rec.Label, err)
	}
}

func TestCreateLeadLabelDaemonHTTP(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.runner = NewRunner(h.opts)
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: h.dir, Port: 0, Sessions: hostedPageSessions{}, Agents: h.runner})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Close)
	d := &daemonHarness{harness: &harness{t: t}, base: fmt.Sprintf("http://127.0.0.1:%d", daemon.Endpoint().Port), cookie: daemonCookieForTest(t, daemon)}
	response := d.do("POST", "/agents/leads", d.base, "application/json", map[string]any{"root": h.root, "harness": BackendClaude})
	if response.status != 201 {
		t.Fatalf("create: %d %s", response.status, response.body)
	}
	st := decodeState(t, response)
	if st.Label == "" {
		t.Fatal("default label missing")
	}
	daemon.Index().Refresh()
	eventually(t, "assigned name is rendered", func() bool {
		return strings.Contains(d.do("GET", "/s/"+st.ID, "", "", nil).body, st.Label)
	})
	for _, label := range []string{"Renamed", ""} {
		response := d.do("POST", "/s/"+st.ID+"/label", d.base, "application/json", map[string]string{"label": label})
		if response.status != 200 {
			t.Fatalf("rename: %d %s", response.status, response.body)
		}
		eventually(t, "canonical label changed", func() bool {
			row, ok := daemon.Index().Session(st.ID)
			return ok && row.Label == label
		})
	}
}
