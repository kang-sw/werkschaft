package wsmailarchive

import (
	"context"
	"errors"
	"testing"
)

func mustStartBackfill(t *testing.T, s *Store, f Folder) MailBackfillState {
	t.Helper()
	st, err := s.StartBackfill(context.Background(), f)
	if err != nil {
		t.Fatalf("StartBackfill %+v: %v", f, err)
	}
	return st
}

func TestBackfillLifecycleCASPauseRaceAndReset(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	folder := Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}

	// Ensure creates the idle row idempotently.
	st, err := s.EnsureBackfillState(ctx, folder)
	if err != nil {
		t.Fatalf("EnsureBackfillState: %v", err)
	}
	if st.Status != BackfillStatusIdle || st.OldestCursor != "" || st.FetchedCount != 0 {
		t.Fatalf("ensured = %+v, want idle empty", st)
	}
	st, err = s.EnsureBackfillState(ctx, folder)
	if err != nil || st.Status != BackfillStatusIdle {
		t.Fatalf("second Ensure = %+v, %v, want unchanged idle", st, err)
	}

	// Checkpoint requires running.
	if _, err := s.CheckpointBackfill(ctx, folder, "", "c1", 1); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("checkpoint while idle err = %v, want conflict", err)
	}

	st = mustStartBackfill(t, s, folder)
	if st.Status != BackfillStatusRunning {
		t.Fatalf("started = %+v, want running", st)
	}
	// Starting an already-running folder conflicts.
	if _, err := s.StartBackfill(ctx, folder); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("double start err = %v, want conflict", err)
	}
	// Wrong expected cursor conflicts and changes nothing.
	if _, err := s.CheckpointBackfill(ctx, folder, "not-the-cursor", "c1", 3); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("checkpoint wrong cursor err = %v, want conflict", err)
	}
	st, err = s.CheckpointBackfill(ctx, folder, "", "c1", 3)
	if err != nil {
		t.Fatalf("CheckpointBackfill: %v", err)
	}
	if st.OldestCursor != "c1" || st.FetchedCount != 3 || st.Status != BackfillStatusRunning {
		t.Fatalf("checkpointed = %+v, want cursor c1 fetched 3 running", st)
	}

	// Pause wins the race against an in-flight checkpoint: the runner's
	// expected-cursor CAS must fail and leave the cursor untouched.
	st, err = s.PauseBackfill(ctx, folder)
	if err != nil {
		t.Fatalf("PauseBackfill: %v", err)
	}
	if st.Status != BackfillStatusPaused || st.OldestCursor != "c1" {
		t.Fatalf("paused = %+v, want paused at c1", st)
	}
	if _, err := s.CheckpointBackfill(ctx, folder, "c1", "c2", 5); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("in-flight checkpoint after pause err = %v, want conflict", err)
	}
	got, found, err := s.GetBackfillState(ctx, folder)
	if err != nil || !found {
		t.Fatalf("GetBackfillState found=%v err=%v", found, err)
	}
	if got.OldestCursor != "c1" || got.FetchedCount != 3 {
		t.Fatalf("pause race moved cursor: %+v, want c1/3", got)
	}
	// Pausing a paused folder conflicts.
	if _, err := s.PauseBackfill(ctx, folder); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("double pause err = %v, want conflict", err)
	}

	// Resume and continue from the checkpoint.
	st = mustStartBackfill(t, s, folder)
	if st.Status != BackfillStatusRunning || st.OldestCursor != "c1" {
		t.Fatalf("resumed = %+v, want running at c1", st)
	}
	st, err = s.CheckpointBackfill(ctx, folder, "c1", "c2", 5)
	if err != nil || st.FetchedCount != 8 {
		t.Fatalf("resume checkpoint = %+v, %v, want fetched 8", st, err)
	}

	// Failure requires the current cursor and does not advance it.
	if _, err := s.FailBackfill(ctx, folder, "c1", "adapter exploded"); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("fail wrong cursor err = %v, want conflict", err)
	}
	st, err = s.FailBackfill(ctx, folder, "c2", "adapter exploded")
	if err != nil {
		t.Fatalf("FailBackfill: %v", err)
	}
	if st.Status != BackfillStatusError || st.LastError != "adapter exploded" || st.OldestCursor != "c2" {
		t.Fatalf("failed = %+v, want error at c2 with reason", st)
	}

	// Retry from error clears the reason; completion is cursor-CAS'd.
	st = mustStartBackfill(t, s, folder)
	if st.Status != BackfillStatusRunning || st.LastError != "" {
		t.Fatalf("retry = %+v, want running with cleared error", st)
	}
	if _, err := s.CompleteBackfill(ctx, folder, "cX", "c3"); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("complete wrong cursor err = %v, want conflict", err)
	}
	st, err = s.CheckpointBackfill(ctx, folder, "c2", "c3", 0)
	if err != nil {
		t.Fatalf("CheckpointBackfill to c3: %v", err)
	}
	st, err = s.CompleteBackfill(ctx, folder, "c3", "c3")
	if err != nil {
		t.Fatalf("CompleteBackfill: %v", err)
	}
	if st.Status != BackfillStatusCompleted || st.OldestCursor != "c3" || st.FetchedCount != 8 {
		t.Fatalf("completed = %+v, want completed c3 fetched 8", st)
	}
	// Completed is terminal for start/checkpoint until reset.
	if _, err := s.StartBackfill(ctx, folder); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("start completed err = %v, want conflict", err)
	}
	if _, err := s.CheckpointBackfill(ctx, folder, "c3", "c4", 1); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("checkpoint completed err = %v, want conflict", err)
	}

	st, err = s.ResetBackfill(ctx, folder)
	if err != nil {
		t.Fatalf("ResetBackfill: %v", err)
	}
	if st.Status != BackfillStatusIdle || st.OldestCursor != "" || st.FetchedCount != 0 || st.LastError != "" {
		t.Fatalf("reset = %+v, want fresh idle", st)
	}
	st = mustStartBackfill(t, s, folder)
	if st.Status != BackfillStatusRunning {
		t.Fatalf("restart after reset = %+v, want running", st)
	}
	// Resetting a running folder conflicts (pause first).
	if _, err := s.ResetBackfill(ctx, folder); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("reset running err = %v, want conflict", err)
	}
}

func TestBackfillValidationScopeAndNotFound(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	valid := Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}

	for name, folder := range map[string]Folder{
		"empty plugin":    {WorkspaceExtID: "w1", FolderExtID: "inbox"},
		"empty workspace": {PluginID: "p1", FolderExtID: "inbox"},
		"empty folder":    {PluginID: "p1", WorkspaceExtID: "w1"},
		"blank folder":    {PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "  "},
	} {
		if _, _, err := s.GetBackfillState(ctx, folder); !errors.Is(err, ErrInvalidBackfillState) {
			t.Errorf("%s: Get err = %v, want ErrInvalidBackfillState", name, err)
		}
		if _, err := s.StartBackfill(ctx, folder); !errors.Is(err, ErrInvalidBackfillState) {
			t.Errorf("%s: Start err = %v, want ErrInvalidBackfillState", name, err)
		}
	}

	// Absent rows: Get reports false; transitions report NotFound.
	if _, found, err := s.GetBackfillState(ctx, valid); err != nil || found {
		t.Fatalf("absent Get = found=%v err=%v, want false/nil", found, err)
	}
	if _, err := s.PauseBackfill(ctx, valid); !errors.Is(err, ErrBackfillStateNotFound) {
		t.Fatalf("pause absent err = %v, want ErrBackfillStateNotFound", err)
	}
	if _, err := s.ResetBackfill(ctx, valid); !errors.Is(err, ErrBackfillStateNotFound) {
		t.Fatalf("reset absent err = %v, want ErrBackfillStateNotFound", err)
	}

	// Checkpoint/fail argument validation.
	if _, err := s.CheckpointBackfill(ctx, valid, "", "  ", 0); !errors.Is(err, ErrInvalidBackfillState) {
		t.Fatalf("checkpoint empty next err = %v, want ErrInvalidBackfillState", err)
	}
	if _, err := s.CheckpointBackfill(ctx, valid, "", "c1", -1); !errors.Is(err, ErrInvalidBackfillState) {
		t.Fatalf("checkpoint negative delta err = %v, want ErrInvalidBackfillState", err)
	}
	if _, err := s.FailBackfill(ctx, valid, "", " "); !errors.Is(err, ErrInvalidBackfillState) {
		t.Fatalf("fail empty reason err = %v, want ErrInvalidBackfillState", err)
	}

	// Scope isolation: rows never leak across plugin/workspace.
	for _, f := range []Folder{
		{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"},
		{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "sent"},
		{PluginID: "p1", WorkspaceExtID: "w2", FolderExtID: "inbox"},
		{PluginID: "p2", WorkspaceExtID: "w1", FolderExtID: "inbox"},
	} {
		if _, err := s.EnsureBackfillState(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.ListBackfillStates(ctx, "p1", "w1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].FolderExtID != "inbox" || list[1].FolderExtID != "sent" {
		t.Fatalf("scoped list = %+v, want inbox+sent of p1/w1 only", list)
	}
	empty, err := s.ListBackfillStates(ctx, "p1", "w-other")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("other-scope list = %+v, %v, want empty non-nil", empty, err)
	}
	if _, err := s.ListBackfillStates(ctx, "", "w1"); !errors.Is(err, ErrInvalidBackfillState) {
		t.Fatalf("list empty plugin err = %v, want ErrInvalidBackfillState", err)
	}
}

func TestBackfillStateSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	folder := Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}

	s := mustOpen(t, dir, "")
	mustStartBackfill(t, s, folder)
	if _, err := s.CheckpointBackfill(ctx, folder, "", "cursor-42", 7); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PauseBackfill(ctx, folder); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := mustOpen(t, dir, "")
	got, found, err := reopened.GetBackfillState(ctx, folder)
	if err != nil || !found {
		t.Fatalf("reopened Get found=%v err=%v", found, err)
	}
	if got.Status != BackfillStatusPaused || got.OldestCursor != "cursor-42" || got.FetchedCount != 7 {
		t.Fatalf("reopened state = %+v, want paused cursor-42 fetched 7", got)
	}
	// Resume continues from the durable checkpoint after restart.
	mustStartBackfill(t, reopened, folder)
	st, err := reopened.CheckpointBackfill(ctx, folder, "cursor-42", "cursor-43", 2)
	if err != nil {
		t.Fatalf("checkpoint after restart: %v", err)
	}
	if st.OldestCursor != "cursor-43" || st.FetchedCount != 9 {
		t.Fatalf("after restart checkpoint = %+v, want cursor-43 fetched 9", st)
	}
}

// Backfill folder state and cursors are byte-exact: " inbox"/" c1" and
// "inbox"/"c1" are distinct scopes and CAS values.
func TestBackfillSpacedFolderAndCursorExact(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	spaced := Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: " inbox"}
	plain := Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}
	mustStartBackfill(t, s, spaced)
	mustStartBackfill(t, s, plain)

	st, err := s.CheckpointBackfill(ctx, spaced, "", " c1", 1)
	if err != nil || st.FolderExtID != " inbox" || st.OldestCursor != " c1" {
		t.Fatalf("checkpoint spaced = %+v err=%v, want folder %q cursor %q", st, err, " inbox", " c1")
	}
	// The trimmed cursor does not CAS-match the spaced stored cursor.
	if _, err := s.CheckpointBackfill(ctx, spaced, "c1", "c2", 1); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("checkpoint spaced with trimmed expected err = %v, want conflict", err)
	}
	st, err = s.CheckpointBackfill(ctx, plain, "", "c1", 2)
	if err != nil || st.FolderExtID != "inbox" || st.OldestCursor != "c1" {
		t.Fatalf("checkpoint plain = %+v err=%v, want folder inbox cursor c1", st, err)
	}
	got, found, err := s.GetBackfillState(ctx, spaced)
	if err != nil || !found || got.OldestCursor != " c1" {
		t.Fatalf("GetBackfillState spaced = %+v found=%v err=%v", got, found, err)
	}
	list, err := s.ListBackfillStates(ctx, "p1", "w1")
	if err != nil || len(list) != 2 {
		t.Fatalf("ListBackfillStates = %v err=%v, want both folders", list, err)
	}
	if list, err := s.ListBackfillStates(ctx, " p1", "w1"); err != nil || len(list) != 0 {
		t.Fatalf("ListBackfillStates spaced-plugin = %v err=%v, want empty", list, err)
	}
}

// CompleteBackfillPage lands the terminal page's fetched count and the
// completed transition in one CAS: a lost race (pause) counts nothing,
// a negative delta is rejected without touching the row, and a landed
// completion keeps the byte-exact final cursor.
func TestBackfillCompletePageCountAndListRunning(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	folder := Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}
	other := Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "sent"}
	mustStartBackfill(t, s, folder)
	mustStartBackfill(t, s, other)
	if _, err := s.CheckpointBackfill(ctx, folder, "", " c1", 3); err != nil {
		t.Fatal(err)
	}

	// Negative delta is invalid and changes nothing.
	if _, err := s.CompleteBackfillPage(ctx, folder, " c1", " c1", -1); !errors.Is(err, ErrInvalidBackfillState) {
		t.Fatalf("negative delta err = %v, want ErrInvalidBackfillState", err)
	}
	// Wrong expected cursor conflicts and counts nothing.
	if _, err := s.CompleteBackfillPage(ctx, folder, "c1", "c1", 4); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("complete wrong cursor err = %v, want conflict", err)
	}
	got, _, err := s.GetBackfillState(ctx, folder)
	if err != nil || got.FetchedCount != 3 || got.Status != BackfillStatusRunning {
		t.Fatalf("after conflicts = %+v err=%v, want running fetched 3", got, err)
	}

	// Pause wins over an in-flight completion: no count, no completion.
	if _, err := s.PauseBackfill(ctx, folder); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteBackfillPage(ctx, folder, " c1", " c1", 4); !errors.Is(err, ErrBackfillStateConflict) {
		t.Fatalf("complete after pause err = %v, want conflict", err)
	}
	got, _, err = s.GetBackfillState(ctx, folder)
	if err != nil || got.FetchedCount != 3 || got.Status != BackfillStatusPaused || got.OldestCursor != " c1" {
		t.Fatalf("paused after lost complete = %+v err=%v, want paused c1 fetched 3", got, err)
	}

	// Resume and complete: terminal delta lands in the same CAS.
	mustStartBackfill(t, s, folder)
	st, err := s.CompleteBackfillPage(ctx, folder, " c1", " c1", 4)
	if err != nil {
		t.Fatalf("CompleteBackfillPage: %v", err)
	}
	if st.Status != BackfillStatusCompleted || st.FetchedCount != 7 || st.OldestCursor != " c1" {
		t.Fatalf("completed page = %+v, want completed fetched 7 cursor %q", st, " c1")
	}

	// ListRunningBackfills discovers only the still-running folder.
	if _, err := s.PauseBackfill(ctx, other); err != nil {
		t.Fatal(err)
	}
	running, err := s.ListRunningBackfills(ctx)
	if err != nil || len(running) != 0 {
		t.Fatalf("ListRunningBackfills after pause/complete = %v err=%v, want empty", running, err)
	}
	mustStartBackfill(t, s, other)
	running, err = s.ListRunningBackfills(ctx)
	if err != nil || len(running) != 1 || running[0].FolderExtID != "sent" || running[0].Status != BackfillStatusRunning {
		t.Fatalf("ListRunningBackfills = %+v err=%v, want only sent running", running, err)
	}
}
