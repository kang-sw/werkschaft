package wsdoc

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var advisoryToday = time.Date(2026, 12, 25, 15, 30, 0, 0, time.UTC)

func TestReadyTicketAgeOf(t *testing.T) {
	t.Run("promoted", func(t *testing.T) {
		age, ok := ReadyTicketAgeOf(TicketInfo{Stem: "251001-feat-a", Promoted: "2026-12-20"}, advisoryToday)
		if !ok || age.Basis != ReadyAgeBasisPromoted || age.Date != "2026-12-20" || age.Days != 5 {
			t.Fatalf("age = %+v ok=%v", age, ok)
		}
	})
	t.Run("created fallback", func(t *testing.T) {
		age, ok := ReadyTicketAgeOf(TicketInfo{Stem: "261218-bug-b"}, advisoryToday)
		if !ok || age.Basis != ReadyAgeBasisCreated || age.Date != "2026-12-18" || age.Days != 7 {
			t.Fatalf("age = %+v ok=%v", age, ok)
		}
	})
	t.Run("bad promoted falls back", func(t *testing.T) {
		age, ok := ReadyTicketAgeOf(TicketInfo{Stem: "261224-bug-b", Promoted: "soon"}, advisoryToday)
		if !ok || age.Basis != ReadyAgeBasisCreated || age.Days != 1 {
			t.Fatalf("age = %+v ok=%v", age, ok)
		}
	})
	t.Run("future clamps to zero", func(t *testing.T) {
		age, ok := ReadyTicketAgeOf(TicketInfo{Stem: "x", Promoted: "2027-01-01"}, advisoryToday)
		if !ok || age.Days != 0 {
			t.Fatalf("age = %+v ok=%v", age, ok)
		}
	})
	t.Run("neither", func(t *testing.T) {
		if _, ok := ReadyTicketAgeOf(TicketInfo{Stem: "not-a-date"}, advisoryToday); ok {
			t.Fatal("want ok=false")
		}
	})
}

func freshReady(n int) []TicketInfo {
	out := make([]TicketInfo, n)
	for i := range out {
		out[i] = TicketInfo{Stem: fmt.Sprintf("261225-feat-f%d", i), Status: "ready", Promoted: "2026-12-25"}
	}
	return out
}

func TestUnstartedReadyAdvisory(t *testing.T) {
	t.Run("silent below thresholds", func(t *testing.T) {
		if got := UnstartedReadyAdvisory(freshReady(4), nil, advisoryToday); got != "" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("count trigger", func(t *testing.T) {
		got := UnstartedReadyAdvisory(freshReady(5), nil, advisoryToday)
		if !strings.Contains(got, "5 unleased ready/ ticket(s) (soft threshold 5)") || strings.Contains(got, "unstarted >=") || strings.Contains(got, "\n") {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("stale trigger single ticket", func(t *testing.T) {
		got := UnstartedReadyAdvisory([]TicketInfo{{Stem: "261222-feat-a", Status: "ready", Promoted: "2026-12-22"}}, nil, advisoryToday)
		if !strings.Contains(got, "1 unstarted >= 3d: 261222-feat-a (promoted: 2026-12-22, 3d)") || strings.Contains(got, "soft threshold") {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("two days below the age edge stays silent", func(t *testing.T) {
		for _, ti := range []TicketInfo{
			{Stem: "261201-feat-p", Status: "ready", Promoted: "2026-12-23"},
			{Stem: "261223-bug-c", Status: "ready"}, // created fallback
		} {
			if got := UnstartedReadyAdvisory([]TicketInfo{ti}, nil, advisoryToday); got != "" {
				t.Fatalf("%s: 2d must stay below the %dd edge, got %q", ti.Stem, UnstartedReadyAgeDays, got)
			}
		}
	})
	t.Run("legacy created label", func(t *testing.T) {
		got := UnstartedReadyAdvisory([]TicketInfo{{Stem: "261218-bug-b", Status: "ready"}}, nil, advisoryToday)
		if !strings.Contains(got, "261218-bug-b (created: 2026-12-18, 7d)") {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("unleased filter", func(t *testing.T) {
		ready := freshReady(5)
		leased := ready[0].Stem
		got := UnstartedReadyAdvisory(ready, func(ti TicketInfo) bool { return ti.Stem != leased }, advisoryToday)
		if got != "" {
			t.Fatalf("4 unleased should be silent, got %q", got)
		}
	})
	t.Run("non-ready ignored", func(t *testing.T) {
		ready := freshReady(5)
		ready[0].Status = "todo"
		if got := UnstartedReadyAdvisory(ready, nil, advisoryToday); got != "" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("truncation oldest first", func(t *testing.T) {
		var ready []TicketInfo
		for i, d := range []string{"2026-12-10", "2026-12-20", "2026-12-05", "2026-12-15", "2026-12-01"} {
			ready = append(ready, TicketInfo{Stem: fmt.Sprintf("261201-feat-t%d", i), Status: "ready", Promoted: d})
		}
		got := UnstartedReadyAdvisory(ready, nil, advisoryToday)
		want := "unstarted-ready (soft): 5 unleased ready/ ticket(s) (soft threshold 5); 5 unstarted >= 3d: 261201-feat-t4 (promoted: 2026-12-01, 24d), 261201-feat-t2 (promoted: 2026-12-05, 20d), 261201-feat-t0 (promoted: 2026-12-10, 15d), +2 more; start, lease, or demote them — this never blocks promotion."
		if got != want {
			t.Fatalf("got  %q\nwant %q", got, want)
		}
		if len(got) > 400 {
			t.Fatalf("advisory %d bytes", len(got))
		}
	})
}

func TestPromotedParsedIntoTicketInfo(t *testing.T) {
	info := readTicketFromBytes("ai-docs/tickets/ready/260101-feat-a.md", "ready", "---\ntitle: A\npromoted: 2026-12-20\n---\n\nBody.\n")
	if info.Promoted != "2026-12-20" {
		t.Fatalf("Promoted = %q", info.Promoted)
	}
}

func writeOpen(t *testing.T, root, status, stem, fm string) {
	t.Helper()
	mustWrite(t, root, filepath.Join("ai-docs", "tickets", statusDirs[status], stem+".md"), "---\ntitle: "+stem+"\n"+fm+"---\n\n# T\n")
}

func TestFindOpenReverseDependents(t *testing.T) {
	root := t.TempDir()
	const closed = "260101-feat-closed"
	writeOpen(t, root, "idea", "260103-feat-idea", "blocked-by: "+closed+"\n")
	writeOpen(t, root, "todo", "260102-feat-todo", "blocked-by:\n  - "+closed+"#phase2\n")
	writeOpen(t, root, "ready", "260104-feat-ready", "blocked-by:\n  - 260101-feat-other\n  - "+closed+"\n")
	writeOpen(t, root, "ready", "260105-feat-unrelated", "blocked-by: 260101-feat-other\n")
	writeOpen(t, root, ".done", "260106-feat-donedep", "blocked-by: "+closed+"\n")
	writeOpen(t, root, ".dropped", "260107-feat-droppeddep", "blocked-by: "+closed+"\n")
	got, err := FindOpenReverseDependents(root, nil, closed)
	if err != nil {
		t.Fatal(err)
	}
	want := []ReverseDependent{
		{Stem: "260104-feat-ready", Status: "ready", Edge: closed},
		{Stem: "260102-feat-todo", Status: "todo", Edge: closed + "#phase2"},
		{Stem: "260103-feat-idea", Status: "idea", Edge: closed},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestFindOpenReverseDependentsMissingBoard(t *testing.T) {
	got, err := FindOpenReverseDependents(t.TempDir(), nil, "260101-feat-closed")
	if err == nil || got != nil {
		t.Fatalf("got %v err %v, want nil + error", got, err)
	}
}

func TestDispatchBlockForDroppedPrereqReason(t *testing.T) {
	root := t.TempDir()
	writeOpen(t, root, ".dropped", "260101-feat-gone", "")
	consumerRel := "ai-docs/tickets/ready/260102-feat-consumer.md"
	mustWrite(t, root, filepath.FromSlash(consumerRel), "---\ntitle: C\nblocked-by: 260101-feat-gone\n---\n\n# C\n")
	info, err := TicketAt(root, consumerRel)
	if err != nil {
		t.Fatal(err)
	}
	block, err := DispatchBlockForEnv(root, info, nil)
	if err != nil {
		t.Fatal(err)
	}
	if block == nil || !strings.Contains(block.Reason, "is in .dropped/ (dropped, will never land)") || !strings.Contains(block.Reason, "repoint or remove") {
		t.Fatalf("block = %+v", block)
	}
}

type failMvRunner struct{ mockGitRunner }

func (r *failMvRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "mv" {
		return nil, fmt.Errorf("injected mv failure")
	}
	return r.mockGitRunner.RunGit(ctx, root, args...)
}

func promoTicket(promoted string) string {
	p := ""
	if promoted != "" {
		p = "promoted: " + promoted + "\n"
	}
	return "---\ntitle: P\n" + p + "---\n\n# P\n\nBody.\n"
}

func moveForPromo(t *testing.T, from, to, text, today string, runner GitRunner) (string, error) {
	t.Helper()
	root := t.TempDir()
	const stem = "260101-feat-promo"
	mustWrite(t, root, filepath.Join("ai-docs", "tickets", from, stem+".md"), text)
	_, err := TicketsMove(root, runner, TicketMoveOptions{TicketStem: stem, To: to, Today: today, SageReview: bothStages("off"), Env: []string{}})
	return root, err
}

func TestTicketsMovePromotedStamp(t *testing.T) {
	const stem = "260101-feat-promo"
	at := func(root, dir string) string {
		return readFileString(t, filepath.Join(root, "ai-docs", "tickets", dir, stem+".md"))
	}
	t.Run("ready writes promoted", func(t *testing.T) {
		root, err := moveForPromo(t, "todo", "ready", promoTicket(""), "2026-12-25", &mockGitRunner{})
		if err != nil {
			t.Fatal(err)
		}
		if got := at(root, "ready"); !strings.Contains(got, "promoted: 2026-12-25\n") {
			t.Fatalf("missing promoted:\n%s", got)
		}
	})
	t.Run("ready overwrites existing", func(t *testing.T) {
		root, err := moveForPromo(t, "idea", "ready", promoTicket("2026-01-01"), "2026-12-25", &mockGitRunner{})
		if err != nil {
			t.Fatal(err)
		}
		got := at(root, "ready")
		if !strings.Contains(got, "promoted: 2026-12-25\n") || strings.Contains(got, "2026-01-01") || strings.Count(got, "promoted:") != 1 {
			t.Fatalf("promoted not overwritten:\n%s", got)
		}
	})
	t.Run("todo leaves existing untouched", func(t *testing.T) {
		root, err := moveForPromo(t, "idea", "todo", promoTicket("2026-01-01"), "2026-12-25", &mockGitRunner{})
		if err != nil {
			t.Fatal(err)
		}
		if got := at(root, "todo"); !strings.Contains(got, "promoted: 2026-01-01") || strings.Contains(got, "2026-12-25") {
			t.Fatalf("todo move touched promoted:\n%s", got)
		}
	})
	t.Run("todo does not write", func(t *testing.T) {
		root, err := moveForPromo(t, "idea", "todo", promoTicket(""), "2026-12-25", &mockGitRunner{})
		if err != nil {
			t.Fatal(err)
		}
		if got := at(root, "todo"); strings.Contains(got, "promoted:") {
			t.Fatalf("todo move wrote promoted:\n%s", got)
		}
	})
	t.Run("empty today does not write", func(t *testing.T) {
		root, err := moveForPromo(t, "todo", "ready", promoTicket(""), "", &mockGitRunner{})
		if err != nil {
			t.Fatal(err)
		}
		if got := at(root, "ready"); strings.Contains(got, "promoted:") {
			t.Fatalf("empty Today wrote promoted:\n%s", got)
		}
	})
	t.Run("move failure restores original bytes", func(t *testing.T) {
		orig := promoTicket("2026-01-01")
		root, err := moveForPromo(t, "todo", "ready", orig, "2026-12-25", &failMvRunner{})
		if err == nil {
			t.Fatal("want move failure")
		}
		if got := at(root, "todo"); got != orig {
			t.Fatalf("not restored:\n%s", got)
		}
	})
	t.Run("verify round-trip with promoted", func(t *testing.T) {
		root := t.TempDir()
		plain := "ai-docs/tickets/ready/260723-feat-valid.md"
		stamped := "ai-docs/tickets/ready/260723-feat-stamped.md"
		mustWrite(t, root, plain, validReadyTicketBody)
		mustWrite(t, root, stamped, strings.Replace(validReadyTicketBody, "---\n", "---\npromoted: 2026-12-25\n", 1))
		base, err := TicketVerify(root, []string{plain})
		if err != nil {
			t.Fatal(err)
		}
		got, err := TicketVerify(root, []string{stamped})
		if err != nil {
			t.Fatal(err)
		}
		if !got.OK || len(got.Findings) != 0 || len(got.Warnings) != len(base.Warnings) {
			t.Fatalf("promoted: changed verify: got %#v, baseline %#v", got, base)
		}
	})
	t.Run("sage freshness normalisation unaffected", func(t *testing.T) {
		a := normalizeTicketForSageFreshness(promoTicket(""))
		b := normalizeTicketForSageFreshness(promoTicket("2026-12-25"))
		if a != b {
			t.Fatalf("promoted: changed the sage digest input:\n%q\n%q", a, b)
		}
	})
}
