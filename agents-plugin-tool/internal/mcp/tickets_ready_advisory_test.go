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

// seedFreshReady writes n ready/ tickets promoted today and returns the
// seeded date, so assertions compare against it instead of a later clock read.
func seedFreshReady(t *testing.T, root string, n int) string {
	t.Helper()
	today := time.Now().Format("2006-01-02")
	for i := 0; i < n; i++ {
		readyAdvisoryWrite(t, root, "ready", freshStem(i), "promoted: "+today+"\n")
	}
	return today
}

// tipLine returns the single `tip: ` line of a mutate response.
func tipLine(t *testing.T, out string) string {
	t.Helper()
	var found []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "tip: ") {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one tip line, got %d in:\n%s", len(found), out)
	}
	return found[0]
}

// promotedOneOf reports whether raw carries `promoted:` stamped on the day
// captured before the call or the next one (the call may cross midnight).
func promotedOneOf(raw string, before time.Time) bool {
	return strings.Contains(raw, "promoted: "+before.Format("2006-01-02")+"\n") ||
		strings.Contains(raw, "promoted: "+before.AddDate(0, 0, 1).Format("2006-01-02")+"\n")
}

func TestTicketsMoveReadyWritesPromotedAndAdvisoryAtThreshold(t *testing.T) {
	root, server, key := plainFolderServer(t, 904100)
	seedFreshReady(t, root, 4)
	mover := time.Now().Format("060102") + "-feat-mover"
	readyAdvisoryWrite(t, root, "todo", mover, "")

	before := time.Now()
	out := callToolWithKey(t, server, 1, key, "tickets.move", map[string]any{"stem": mover, "to": "ready"})
	// The bare mover has no Route Facts section, so the move already carries
	// a tip; the advisory must join that same line, after it.
	tip := tipLine(t, out)
	if !strings.Contains(tip, "Route Facts") || !strings.HasSuffix(tip, "this never blocks promotion.") ||
		!strings.Contains(tip, " unstarted-ready (soft): 5 unleased ready/") {
		t.Fatalf("advisory not joined onto the existing tip line: %q\n%s", tip, out)
	}
	raw, err := os.ReadFile(filepath.Join(root, "ai-docs", "tickets", "ready", mover+".md"))
	if err != nil {
		t.Fatal(err)
	}
	if !promotedOneOf(string(raw), before) {
		t.Fatalf("missing promoted: stamp for %s in\n%s", before.Format("2006-01-02"), raw)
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
	// An undated legacy row has no promoted key: the created-date fallback
	// never leaks into the promoted field.
	if _, ok := rows[0]["promoted"]; ok {
		t.Fatalf("undated legacy row carries promoted: %v", rows[0])
	}
}

func TestTicketsQueryReadyAdvisoryCountAndPromotedJSON(t *testing.T) {
	root, server, key := plainFolderServer(t, 904103)
	seeded := seedFreshReady(t, root, 5)
	out := callToolWithKey(t, server, 1, key, "tickets.query", map[string]any{})
	if !strings.Contains(out, "tip: unstarted-ready (soft): 5 unleased") {
		t.Fatalf("expected count advisory: %s", out)
	}
	// promoted rides the unprojected JSON rows only; it is not a projection
	// field (the fields allowlist is pinned by the catalog signature).
	js := callToolWithKey(t, server, 2, key, "tickets.query", map[string]any{"format": "json"})
	var rows []map[string]any
	if err := json.Unmarshal([]byte(js), &rows); err != nil || len(rows) != 5 {
		t.Fatalf("json rows: %v %s", err, js)
	}
	for _, row := range rows {
		if row["promoted"] != seeded {
			t.Fatalf("unprojected row promoted = %v, want %s: %v", row["promoted"], seeded, row)
		}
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

// indexFreshReady rewrites the seeded ready/ tickets and adds fresh ones so
// the checkout holds five ready/ tickets promoted today: only the count edge
// can fire, never the age edge.
func indexFreshReady(t *testing.T, x *ixCheckout) {
	t.Helper()
	today := time.Now().Format("2006-01-02")
	for _, stem := range []string{stemAlpha, stemBeta, "260102-feat-r1", "260102-feat-r2", "260102-feat-r3"} {
		mustWrite(t, x.root, "ai-docs/tickets/ready/"+stem+".md", "---\ntitle: "+stem+"\npromoted: "+today+"\n---\n# "+stem+"\n")
	}
}

// Decision (8000) against a real ownership view: the caller's own (Self)
// lease is started work, not backlog, on both the query and the move path.
func TestUnstartedReadyAdvisoryIndexSelfLeaseNotCounted(t *testing.T) {
	t.Parallel()

	_, x := newInitializedIxEnv(t)
	indexFreshReady(t, x)
	if out := x.query(); !strings.Contains(out, "tip: unstarted-ready (soft): 5 unleased ready/") {
		t.Fatalf("all five unowned must fire:\n%s", out)
	}
	x.acquire(stemAlpha)
	if out := x.query(); strings.Contains(out, "unstarted-ready") {
		t.Fatalf("a Self lease was counted as unleased:\n%s", out)
	}
	// The move path reads the lease guard's view: gamma lands as the fifth
	// unleased ticket (six in ready/, alpha still the caller's).
	out := x.mustCall("tickets.move", map[string]any{"stem": stemGamma, "to": "ready"})
	if !strings.Contains(tipLine(t, out), "unstarted-ready (soft): 5 unleased ready/") {
		t.Fatalf("move advisory must count 5 unleased (Self excluded):\n%s", out)
	}
}

// A ready/ ticket already closed on origin is a stale local copy, not
// unstarted backlog, so it is not counted.
func TestUnstartedReadyAdvisoryIndexOriginClosedNotCounted(t *testing.T) {
	t.Parallel()

	e, x := newInitializedIxEnv(t)
	indexFreshReady(t, x)
	if out := x.query(); !strings.Contains(out, "tip: unstarted-ready (soft): 5 unleased ready/") {
		t.Fatalf("all five unowned must fire:\n%s", out)
	}
	e.landOnDevelop(stemAlpha, "ready", ".done")
	x.git("fetch", "--quiet", "origin")
	if out := x.query(); strings.Contains(out, "unstarted-ready") {
		t.Fatalf("an origin-closed ticket was counted as unleased:\n%s", out)
	}
}
