package wsdoc

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// noGitRunner fails the test on any call: a plain-folder mutation must never
// reach git.
type noGitRunner struct{ t *testing.T }

func (r noGitRunner) RunGit(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.t.Helper()
	r.t.Fatalf("plain-folder mutation ran git %v", args)
	return nil, nil
}

func TestPlainTicketsCloseRenamesWithoutGit(t *testing.T) {
	root := t.TempDir()
	stem := "260101-feat-plain-close"
	mustWrite(t, root, filepath.Join("ai-docs", "tickets", "todo", stem+".md"), sampleTicket)

	result, err := TicketsClose(root, noGitRunner{t}, TicketCloseOptions{
		TicketStem: stem,
		Status:     "done",
		Resolution: "Finished in a plain folder.",
		Today:      "2026-04-04",
		Plain:      true,
	})
	if err != nil {
		t.Fatalf("TicketsClose: %v", err)
	}
	if result.NewPath != "ai-docs/tickets/.done/"+stem+".md" {
		t.Fatalf("NewPath = %q", result.NewPath)
	}
	body := readFileString(t, filepath.Join(root, "ai-docs", "tickets", ".done", stem+".md"))
	if !strings.Contains(body, "completed: 2026-04-04") || !strings.Contains(body, "## Resolution (2026-04-04)") {
		t.Fatalf("closed ticket lacks its close writes:\n%s", body)
	}
	if _, err := os.Stat(filepath.Join(root, "ai-docs", "tickets", "todo", stem+".md")); !os.IsNotExist(err) {
		t.Fatalf("source ticket still present after the plain close: %v", err)
	}
}

func TestPlainTicketsMoveRenamesWithoutGit(t *testing.T) {
	root := t.TempDir()
	stem := "260101-feat-plain-move"
	mustWrite(t, root, filepath.Join("ai-docs", "tickets", "idea", stem+".md"), sampleTicket)

	result, err := TicketsMove(root, noGitRunner{t}, TicketMoveOptions{
		TicketStem: stem,
		To:         "todo",
		Plain:      true,
	})
	if err != nil {
		t.Fatalf("TicketsMove: %v", err)
	}
	if result.NewPath != "ai-docs/tickets/todo/"+stem+".md" {
		t.Fatalf("NewPath = %q", result.NewPath)
	}
	if got := readFileString(t, filepath.Join(root, "ai-docs", "tickets", "todo", stem+".md")); got != sampleTicket {
		t.Fatalf("moved ticket changed:\n%s", got)
	}
}

// TestPlainTicketsMutationRefusesOccupiedDestinationBeforeWriting pins the
// pre-write moveability check on the plain path: an occupied status path is
// refused with the ticket byte-identical, so a retry finds the original file.
func TestPlainTicketsMutationRefusesOccupiedDestinationBeforeWriting(t *testing.T) {
	root := t.TempDir()
	stem := "260101-feat-plain-blocked"
	rel := filepath.Join("ai-docs", "tickets", "todo", stem+".md")
	mustWrite(t, root, rel, sampleTicket)
	mustWrite(t, root, filepath.Join("ai-docs", "tickets", ".done"), "occupied\n")
	mustWrite(t, root, filepath.Join("ai-docs", "tickets", "ready"), "occupied\n")

	result, err := TicketsClose(root, noGitRunner{t}, TicketCloseOptions{
		TicketStem: stem, Status: "done", Resolution: "Never lands.", Today: "2026-04-04", Plain: true,
	})
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("TicketsClose err = %v, want the destination pre-flight refusal", err)
	}
	if result.PartialMutationNotice != "" {
		t.Fatalf("PartialMutationNotice = %q, want empty for a pre-write refusal", result.PartialMutationNotice)
	}
	moved, err := TicketsMove(root, noGitRunner{t}, TicketMoveOptions{TicketStem: stem, To: "ready", Plain: true})
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("TicketsMove err = %v, want the destination pre-flight refusal", err)
	}
	if moved.PartialMutationNotice != "" {
		t.Fatalf("PartialMutationNotice = %q, want empty for a pre-write refusal", moved.PartialMutationNotice)
	}
	if got := readFileString(t, filepath.Join(root, rel)); got != sampleTicket {
		t.Fatalf("refused mutations left a partial edit:\n%s", got)
	}
}

// TestPlainTicketsCloseRollsBackWhenRenameFails pins the plain path's
// post-write branch: the close date and Resolution land, os.Rename then fails
// (a read-only destination directory passes the pre-flight), and the ticket is
// restored byte for byte with no partial-mutation notice and no git call.
func TestPlainTicketsCloseRollsBackWhenRenameFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions do not block a rename here")
	}
	root := t.TempDir()
	stem := "260101-feat-plain-rollback"
	rel := filepath.Join("ai-docs", "tickets", "todo", stem+".md")
	mustWrite(t, root, rel, sampleTicket)
	done := filepath.Join(root, "ai-docs", "tickets", ".done")
	if err := os.MkdirAll(done, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(done, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(done, 0o755) })

	result, err := TicketsClose(root, noGitRunner{t}, TicketCloseOptions{
		TicketStem: stem, Status: "done", Resolution: "Never lands.", Today: "2026-04-04", Plain: true,
	})
	if err == nil {
		t.Fatalf("TicketsClose into a read-only .done succeeded: %+v", result)
	}
	if result.PartialMutationNotice != "" {
		t.Fatalf("PartialMutationNotice = %q, want empty after a successful restore", result.PartialMutationNotice)
	}
	if got := readFileString(t, filepath.Join(root, rel)); got != sampleTicket {
		t.Fatalf("failed plain close left a partial edit:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(done, stem+".md")); !os.IsNotExist(err) {
		t.Fatalf("failed plain close left a destination file: %v", err)
	}
}
