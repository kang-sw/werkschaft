package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readyAdvisoryWrite(t *testing.T, root, status, stem, front string) {
	t.Helper()
	path := filepath.Join(root, "ai-docs", "tickets", status, stem+".md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\ntitle: " + stem + "\n" + front + "---\n\n# " + stem + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func freshStem(n int) string {
	return time.Now().Format("060102") + "-feat-fresh-" + string(rune('a'+n))
}

func seedFreshReady(t *testing.T, root string, n int) {
	t.Helper()
	today := time.Now().Format("2006-01-02")
	for i := 0; i < n; i++ {
		readyAdvisoryWrite(t, root, "ready", freshStem(i), "promoted: "+today+"\n")
	}
}

func TestTicketsMoveReadyWritesPromotedAndAdvisoryAtThreshold(t *testing.T) {
	root, server, key := plainFolderServer(t, 904100)
	seedFreshReady(t, root, 4)
	mover := time.Now().Format("060102") + "-feat-mover"
	readyAdvisoryWrite(t, root, "todo", mover, "")

	out := callToolWithKey(t, server, 1, key, "tickets.move", map[string]any{"stem": mover, "to": "ready"})
	if !strings.Contains(out, "tip: ") || !strings.Contains(out, "unstarted-ready (soft): 5 unleased ready/") {
		t.Fatalf("expected advisory on tip line: %s", out)
	}
	raw, err := os.ReadFile(filepath.Join(root, "ai-docs", "tickets", "ready", mover+".md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "promoted: " + time.Now().Format("2006-01-02"); !strings.Contains(string(raw), want) {
		t.Fatalf("missing %q in\n%s", want, raw)
	}
}

func TestTicketsMoveReadyNoAdvisoryBelowThresholds(t *testing.T) {
	root, server, key := plainFolderServer(t, 904101)
	seedFreshReady(t, root, 1)
	mover := time.Now().Format("060102") + "-feat-mover"
	readyAdvisoryWrite(t, root, "todo", mover, "")
	out := callToolWithKey(t, server, 1, key, "tickets.move", map[string]any{"stem": mover, "to": "ready"})
	if strings.Contains(out, "unstarted-ready") {
		t.Fatalf("unexpected advisory: %s", out)
	}
}

func TestTicketsQueryReadyAdvisoryStaleLegacyCreated(t *testing.T) {
	root, server, key := plainFolderServer(t, 904102)
	old := time.Now().AddDate(0, 0, -10).Format("060102") + "-feat-legacy"
	readyAdvisoryWrite(t, root, "ready", old, "")
	out := callToolWithKey(t, server, 1, key, "tickets.query", map[string]any{})
	if !strings.Contains(out, "tip: unstarted-ready (soft):") || !strings.Contains(out, "created:") {
		t.Fatalf("expected stale created-labelled advisory: %s", out)
	}
	// Scoped to todo only: no ready status covered, so no footer.
	out = callToolWithKey(t, server, 2, key, "tickets.query", map[string]any{"statuses": []string{"todo"}})
	if strings.Contains(out, "unstarted-ready") {
		t.Fatalf("advisory leaked into todo-only query: %s", out)
	}
	// JSON stays a bare array with no advisory.
	js := callToolWithKey(t, server, 3, key, "tickets.query", map[string]any{"format": "json"})
	var rows []map[string]any
	if err := json.Unmarshal([]byte(js), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("json not a bare array: %v %s", err, js)
	}
}

func TestTicketsQueryReadyAdvisoryCountAndPromotedJSON(t *testing.T) {
	root, server, key := plainFolderServer(t, 904103)
	seedFreshReady(t, root, 5)
	out := callToolWithKey(t, server, 1, key, "tickets.query", map[string]any{})
	if !strings.Contains(out, "tip: unstarted-ready (soft): 5 unleased") {
		t.Fatalf("expected count advisory: %s", out)
	}
	js := callToolWithKey(t, server, 2, key, "tickets.query", map[string]any{"format": "json", "fields": []string{"stem", "promoted"}})
	var rows []map[string]any
	if err := json.Unmarshal([]byte(js), &rows); err != nil || len(rows) != 5 {
		t.Fatalf("projection: %v %s", err, js)
	}
	if rows[0]["promoted"] != time.Now().Format("2006-01-02") || len(rows[0]) != 2 {
		t.Fatalf("promoted projection: %v", rows[0])
	}
	if strings.Contains(js, "unstarted-ready") {
		t.Fatalf("advisory in JSON: %s", js)
	}
}

func TestTicketsQueryReadyNoAdvisoryBelowThresholds(t *testing.T) {
	root, server, key := plainFolderServer(t, 904104)
	seedFreshReady(t, root, 2)
	out := callToolWithKey(t, server, 1, key, "tickets.query", map[string]any{})
	if strings.Contains(out, "unstarted-ready") {
		t.Fatalf("unexpected advisory: %s", out)
	}
}

func TestTicketsCloseDependentsLines(t *testing.T) {
	root, server, key := plainFolderServer(t, 904105)
	pre := "261101-feat-prereq"
	dropPre := "261101-feat-prereq-dropped"
	readyAdvisoryWrite(t, root, "todo", pre, "")
	readyAdvisoryWrite(t, root, "todo", dropPre, "")
	readyAdvisoryWrite(t, root, "ready", "261102-feat-dep-a", "blocked-by: [\""+pre+"\", \""+dropPre+"\"]\n")
	readyAdvisoryWrite(t, root, "todo", "261102-feat-dep-b", "blocked-by: [\""+pre+"#phase2\"]\n")

	done := callToolWithKey(t, server, 1, key, "tickets.close", map[string]any{"stem": pre, "status": "done", "resolution": "ok"})
	for _, want := range []string{"dependents: blocked-by " + pre + " is now satisfied for open ticket(s):", "261102-feat-dep-a (ready)", "261102-feat-dep-b (todo, #phase2)"} {
		if !strings.Contains(done, want) {
			t.Fatalf("missing %q in %s", want, done)
		}
	}
	dropped := callToolWithKey(t, server, 2, key, "tickets.close", map[string]any{"stem": dropPre, "status": "dropped", "resolution": "no"})
	if !strings.Contains(dropped, "dependents: open ticket(s) still blocked-by dropped "+dropPre+": 261102-feat-dep-a (ready);") {
		t.Fatalf("dropped guidance: %s", dropped)
	}
}

func TestTicketsCloseNoDependentsLineWhenNone(t *testing.T) {
	root, server, key := plainFolderServer(t, 904106)
	stem := "261101-feat-lonely"
	readyAdvisoryWrite(t, root, "todo", stem, "")
	out := callToolWithKey(t, server, 1, key, "tickets.close", map[string]any{"stem": stem, "status": "done", "resolution": "ok"})
	if strings.Contains(out, "dependents:") {
		t.Fatalf("unexpected dependents line: %s", out)
	}
}
