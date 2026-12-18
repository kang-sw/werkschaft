package wsmeta

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func sessionMigrationJobTestStore(t *testing.T) (*Store, string, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	opts := testOpts()
	opts.Now = func() time.Time { return now }
	s, dir := importedStoreWithOptions(t, opts)
	return s, dir, &now
}

func seedSessionMigrationJobRows(t *testing.T, s *Store, rows []SessionMigrationJob) {
	t.Helper()
	err := s.write(context.Background(), durable, func(tx *sql.Tx) error {
		for _, row := range rows {
			_, err := tx.ExecContext(context.Background(), `INSERT INTO session_migration_job
				(job_id, src_reply_id, dst_reply_id, mode, target_root, phase, label, target_key,
				 snapshot, continuity, restart_resume_count, fallback, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				row.JobID, row.SourceReplyID, row.TargetReplyID, row.Mode, row.TargetRoot, row.Phase,
				row.Label, row.TargetKey, row.Snapshot, row.Continuity, row.RestartResumeCount,
				sessionMigrationBoolInt(row.Fallback), row.CreatedAt, row.UpdatedAt)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSessionMigrationJobLifecycleCASAndAttempts(t *testing.T) {
	ctx := context.Background()
	s, _, now := sessionMigrationJobTestStore(t)
	start := now.UnixMilli()
	job := SessionMigrationJob{
		JobID:         "job1",
		SourceReplyID: "source1",
		TargetReplyID: "target1",
		Mode:          SessionMigrationModeClone,
		TargetRoot:    "/target",
		Label:         "Clone",
		TargetKey:     "privatekey",
		Snapshot:      []byte("frozen snapshot"),
		Continuity:    []byte("continuity evidence"),
		CreatedAt:     0,
		UpdatedAt:     0,
	}
	if err := s.CreateSessionMigrationJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	got, found, err := s.SessionMigrationJob(ctx, job.JobID)
	if err != nil || !found {
		t.Fatalf("created job found=%v err=%v", found, err)
	}
	if got.Phase != SessionMigrationPhasePreparing || got.CreatedAt != start || got.UpdatedAt != start ||
		got.Label != "Clone" || got.TargetKey != "privatekey" ||
		string(got.Snapshot) != "frozen snapshot" || string(got.Continuity) != "continuity evidence" {
		t.Fatalf("created job = %+v", got)
	}

	// One active job per source and one table-wide destination reservation.
	if err := s.CreateSessionMigrationJob(ctx, SessionMigrationJob{
		JobID: "jobdupsource", SourceReplyID: "source1", TargetReplyID: "target2",
		Mode: SessionMigrationModeClone, TargetRoot: "/target",
	}); err == nil {
		t.Fatal("duplicate active source accepted")
	}
	if err := s.CreateSessionMigrationJob(ctx, SessionMigrationJob{
		JobID: "jobduptarget", SourceReplyID: "source2", TargetReplyID: "target1",
		Mode: SessionMigrationModeMove, TargetRoot: "/target",
	}); err == nil {
		t.Fatal("duplicate destination accepted")
	}

	// A terminal row releases only the active-source reservation; its
	// destination stays reserved until bounded terminal cleanup prunes it.
	*now = now.Add(time.Second)
	if changed, err := s.TransitionSessionMigrationJob(ctx, job.JobID, SessionMigrationPhasePreparing, SessionMigrationPhaseSummarizing, false); err != nil || !changed {
		t.Fatalf("preparing->summarizing changed=%v err=%v", changed, err)
	}
	got, _, _ = s.SessionMigrationJob(ctx, job.JobID)
	if got.Phase != SessionMigrationPhaseSummarizing || got.UpdatedAt != now.UnixMilli() ||
		string(got.Snapshot) != "frozen snapshot" || string(got.Continuity) != "continuity evidence" || got.TargetKey != "privatekey" {
		t.Fatalf("summarizing job = %+v", got)
	}
	if changed, err := s.TransitionSessionMigrationJob(ctx, job.JobID, SessionMigrationPhasePreparing, SessionMigrationPhasePublishing, true); err != nil || changed {
		t.Fatalf("stale CAS changed=%v err=%v", changed, err)
	}
	*now = now.Add(time.Second)
	if changed, err := s.TransitionSessionMigrationJob(ctx, job.JobID, SessionMigrationPhaseSummarizing, SessionMigrationPhasePublishing, true); err != nil || !changed {
		t.Fatalf("summarizing->publishing changed=%v err=%v", changed, err)
	}
	got, _, _ = s.SessionMigrationJob(ctx, job.JobID)
	if got.Phase != SessionMigrationPhasePublishing || !got.Fallback || got.UpdatedAt != now.UnixMilli() ||
		string(got.Snapshot) != "frozen snapshot" || got.TargetKey != "privatekey" {
		t.Fatalf("publishing job = %+v", got)
	}
	*now = now.Add(time.Second)
	if changed, err := s.TransitionSessionMigrationJob(ctx, job.JobID, SessionMigrationPhasePublishing, SessionMigrationPhaseCompleted, false); err != nil || !changed {
		t.Fatalf("publishing->completed changed=%v err=%v", changed, err)
	}
	got, _, _ = s.SessionMigrationJob(ctx, job.JobID)
	if got.Phase != SessionMigrationPhaseCompleted || !got.Fallback || got.UpdatedAt != now.UnixMilli() ||
		got.Snapshot != nil || got.Continuity != nil || got.TargetKey != "" {
		t.Fatalf("completed job retained evidence or lost sticky fallback: %+v", got)
	}
	if changed, err := s.TransitionSessionMigrationJob(ctx, job.JobID, SessionMigrationPhaseCompleted, SessionMigrationPhaseFailed, false); err != nil || changed {
		t.Fatalf("terminal transition changed=%v err=%v", changed, err)
	}
	if changed, err := s.TransitionSessionMigrationJob(ctx, "missingjob", SessionMigrationPhasePreparing, SessionMigrationPhaseCanceled, false); err != nil || changed {
		t.Fatalf("missing job transition changed=%v err=%v", changed, err)
	}
	if err := s.CreateSessionMigrationJob(ctx, SessionMigrationJob{
		JobID: "jobsamesource", SourceReplyID: "source1", TargetReplyID: "target3",
		Mode: SessionMigrationModeClone, TargetRoot: "/target",
	}); err != nil {
		t.Fatalf("terminal row still reserved source: %v", err)
	}
	if err := s.CreateSessionMigrationJob(ctx, SessionMigrationJob{
		JobID: "jobsametarget", SourceReplyID: "source4", TargetReplyID: "target1",
		Mode: SessionMigrationModeClone, TargetRoot: "/target",
	}); err == nil {
		t.Fatal("terminal row destination was reusable before pruning")
	}

	// Explicit cancellation CASes only from an active matching phase and
	// fences every later transition, including publication.
	for _, from := range []string{SessionMigrationPhasePreparing, SessionMigrationPhaseSummarizing, SessionMigrationPhasePublishing} {
		id := "cancel" + from
		if err := s.CreateSessionMigrationJob(ctx, SessionMigrationJob{
			JobID: id, SourceReplyID: "cancelsrc" + from, TargetReplyID: "canceldst" + from,
			Mode: SessionMigrationModeMove, TargetRoot: "/target", Phase: from,
			TargetKey: "key" + from, Snapshot: []byte("snapshot"), Continuity: []byte("continuity"),
		}); err != nil {
			t.Fatal(err)
		}
		if changed, err := s.TransitionSessionMigrationJob(ctx, id, SessionMigrationPhasePreparing, SessionMigrationPhaseCanceled, false); err != nil {
			t.Fatal(err)
		} else if changed != (from == SessionMigrationPhasePreparing) {
			t.Fatalf("cancel from %s changed=%v", from, changed)
		}
		if from != SessionMigrationPhasePreparing {
			*now = now.Add(time.Second)
			if changed, err := s.TransitionSessionMigrationJob(ctx, id, from, SessionMigrationPhaseCanceled, false); err != nil || !changed {
				t.Fatalf("cancel %s changed=%v err=%v", from, changed, err)
			}
		}
		row, _, _ := s.SessionMigrationJob(ctx, id)
		if row.Phase != SessionMigrationPhaseCanceled || row.Snapshot != nil || row.Continuity != nil || row.TargetKey != "" {
			t.Fatalf("canceled row from %s = %+v", from, row)
		}
		for _, to := range []string{SessionMigrationPhasePublishing, SessionMigrationPhaseCompleted, SessionMigrationPhaseFailed, SessionMigrationPhaseCanceled} {
			if changed, err := s.TransitionSessionMigrationJob(ctx, id, from, to, true); err != nil || changed {
				t.Fatalf("late %s->%s after cancel changed=%v err=%v", from, to, changed, err)
			}
			if changed, err := s.TransitionSessionMigrationJob(ctx, id, SessionMigrationPhaseCanceled, to, true); err != nil || changed {
				t.Fatalf("canceled->%s changed=%v err=%v", to, changed, err)
			}
		}
	}

	// Persisted restart-resume attempts increment atomically and stop at cap.
	if err := s.CreateSessionMigrationJob(ctx, SessionMigrationJob{
		JobID: "resume1", SourceReplyID: "resumesrc", TargetReplyID: "resumedst",
		Mode: SessionMigrationModeMove, TargetRoot: "/target", Snapshot: []byte("frozen"),
	}); err != nil {
		t.Fatal(err)
	}
	for want := 1; want <= 2; want++ {
		*now = now.Add(time.Second)
		changed, err := s.ResumeSessionMigrationJob(ctx, "resume1", 2)
		if err != nil || !changed {
			t.Fatalf("resume attempt %d changed=%v err=%v", want, changed, err)
		}
		row, _, _ := s.SessionMigrationJob(ctx, "resume1")
		if row.Phase != SessionMigrationPhaseSummarizing || row.RestartResumeCount != want || row.UpdatedAt != now.UnixMilli() || string(row.Snapshot) != "frozen" {
			t.Fatalf("resume attempt %d row=%+v", want, row)
		}
	}
	if changed, err := s.ResumeSessionMigrationJob(ctx, "resume1", 2); err != nil || changed {
		t.Fatalf("resume over cap changed=%v err=%v", changed, err)
	}
	row, _, _ := s.SessionMigrationJob(ctx, "resume1")
	if row.RestartResumeCount != 2 || row.Phase != SessionMigrationPhaseSummarizing {
		t.Fatalf("over-cap resume mutated row: %+v", row)
	}
	if err := s.CreateSessionMigrationJob(ctx, SessionMigrationJob{
		JobID: "resumepublishing", SourceReplyID: "resumesrc2", TargetReplyID: "resumedst2",
		Mode: SessionMigrationModeClone, TargetRoot: "/target", Phase: SessionMigrationPhasePublishing,
	}); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.ResumeSessionMigrationJob(ctx, "resumepublishing", 2); err != nil || changed {
		t.Fatalf("publishing resume changed=%v err=%v", changed, err)
	}
	if changed, err := s.ResumeSessionMigrationJob(ctx, "missingjob", 2); err != nil || changed {
		t.Fatalf("missing resume changed=%v err=%v", changed, err)
	}
	if _, err := s.TransitionSessionMigrationJob(ctx, "resume1", "bogus", SessionMigrationPhaseCompleted, false); err == nil {
		t.Fatal("invalid from phase accepted")
	}
	if _, err := s.TransitionSessionMigrationJob(ctx, "resume1", SessionMigrationPhaseSummarizing, "bogus", false); err == nil {
		t.Fatal("invalid to phase accepted")
	}
}

func TestSessionMigrationJobConcurrentCancelAndPublishCAS(t *testing.T) {
	ctx, cancelContext := wstestutil.WaitContext(t)
	defer cancelContext()
	s, _, _ := sessionMigrationJobTestStore(t)
	const rounds = 16
	for i := 0; i < rounds; i++ {
		jobID := fmt.Sprintf("caspublish%02d", i)
		if err := s.CreateSessionMigrationJob(ctx, SessionMigrationJob{
			JobID: jobID, SourceReplyID: fmt.Sprintf("caspubsrc%02d", i),
			TargetReplyID: fmt.Sprintf("caspubdst%02d", i),
			Mode:          SessionMigrationModeMove, TargetRoot: "/target",
			Phase: SessionMigrationPhaseSummarizing, TargetKey: "privatekey",
			Snapshot: []byte("frozen snapshot"), Continuity: []byte("continuity evidence"),
		}); err != nil {
			t.Fatal(err)
		}

		type casResult struct {
			changed bool
			err     error
		}
		cancelResult := make(chan casResult, 1)
		publishResult := make(chan casResult, 1)
		ready := make(chan struct{}, 2)
		start := make(chan struct{})
		go func() {
			select {
			case ready <- struct{}{}:
			case <-ctx.Done():
				return
			}
			select {
			case <-start:
			case <-ctx.Done():
				return
			}
			changed, err := s.TransitionSessionMigrationJob(ctx, jobID, SessionMigrationPhaseSummarizing, SessionMigrationPhaseCanceled, false)
			select {
			case cancelResult <- casResult{changed: changed, err: err}:
			case <-ctx.Done():
			}
		}()
		go func() {
			select {
			case ready <- struct{}{}:
			case <-ctx.Done():
				return
			}
			select {
			case <-start:
			case <-ctx.Done():
				return
			}
			changed, err := s.TransitionSessionMigrationJob(ctx, jobID, SessionMigrationPhaseSummarizing, SessionMigrationPhasePublishing, false)
			select {
			case publishResult <- casResult{changed: changed, err: err}:
			case <-ctx.Done():
			}
		}()
		wstestutil.WaitSignal(t, "cancel CAS contender ready", ready)
		wstestutil.WaitSignal(t, "publish CAS contender ready", ready)
		close(start)
		var cancel, publish casResult
		select {
		case cancel = <-cancelResult:
		case <-ctx.Done():
			t.Fatalf("round %d waiting for cancel CAS result: %v", i, ctx.Err())
		}
		select {
		case publish = <-publishResult:
		case <-ctx.Done():
			t.Fatalf("round %d waiting for publish CAS result: %v", i, ctx.Err())
		}
		if cancel.err != nil || publish.err != nil {
			t.Fatalf("round %d CAS errors: cancel=%v publish=%v", i, cancel.err, publish.err)
		}
		if cancel.changed == publish.changed {
			t.Fatalf("round %d simultaneous CAS winners: cancel=%v publish=%v, want exactly one", i, cancel.changed, publish.changed)
		}
		row, found, err := s.SessionMigrationJob(ctx, jobID)
		if err != nil || !found {
			t.Fatalf("round %d read row found=%v err=%v", i, found, err)
		}
		if cancel.changed {
			if row.Phase != SessionMigrationPhaseCanceled || row.Fallback || row.Snapshot != nil || row.Continuity != nil || row.TargetKey != "" {
				t.Fatalf("round %d cancel winner row = %+v", i, row)
			}
			continue
		}
		if row.Phase != SessionMigrationPhasePublishing || row.Fallback ||
			string(row.Snapshot) != "frozen snapshot" || string(row.Continuity) != "continuity evidence" || row.TargetKey != "privatekey" {
			t.Fatalf("round %d publish winner row = %+v", i, row)
		}
	}
}

func TestSessionMigrationJobConcurrentRestartResumeCap(t *testing.T) {
	ctx, cancelContext := wstestutil.WaitContext(t)
	defer cancelContext()
	s, _, _ := sessionMigrationJobTestStore(t)
	if err := s.CreateSessionMigrationJob(ctx, SessionMigrationJob{
		JobID: "contendedresume", SourceReplyID: "contendedsrc", TargetReplyID: "contendeddst",
		Mode: SessionMigrationModeMove, TargetRoot: "/target", Snapshot: []byte("frozen"),
	}); err != nil {
		t.Fatal(err)
	}
	const contenders = 16
	const maxAttempts = 2
	type resumeResult struct {
		changed bool
		err     error
	}
	results := make(chan resumeResult, contenders)
	ready := make(chan struct{}, contenders)
	start := make(chan struct{})
	for i := 0; i < contenders; i++ {
		go func() {
			select {
			case ready <- struct{}{}:
			case <-ctx.Done():
				return
			}
			select {
			case <-start:
			case <-ctx.Done():
				return
			}
			changed, err := s.ResumeSessionMigrationJob(ctx, "contendedresume", maxAttempts)
			select {
			case results <- resumeResult{changed: changed, err: err}:
			case <-ctx.Done():
			}
		}()
	}
	for i := 0; i < contenders; i++ {
		wstestutil.WaitSignal(t, "resume contender ready", ready)
	}
	close(start)
	succeeded := 0
	for i := 0; i < contenders; i++ {
		var res resumeResult
		select {
		case res = <-results:
		case <-ctx.Done():
			t.Fatalf("waiting for contended resume result: %v", ctx.Err())
		}
		if res.err != nil {
			t.Fatalf("contended resume error: %v", res.err)
		}
		if res.changed {
			succeeded++
		}
	}
	if succeeded != maxAttempts {
		t.Fatalf("contended resume successes = %d, want cap %d", succeeded, maxAttempts)
	}
	row, found, err := s.SessionMigrationJob(ctx, "contendedresume")
	if err != nil || !found {
		t.Fatalf("contended resume row found=%v err=%v", found, err)
	}
	if row.Phase != SessionMigrationPhaseSummarizing || row.RestartResumeCount != maxAttempts || string(row.Snapshot) != "frozen" {
		t.Fatalf("contended resume row = %+v", row)
	}
	if changed, err := s.ResumeSessionMigrationJob(ctx, "contendedresume", maxAttempts); err != nil || changed {
		t.Fatalf("resume after contended cap changed=%v err=%v", changed, err)
	}
}

func TestSessionMigrationJobValidationAndTerminalCreate(t *testing.T) {
	ctx := context.Background()
	s, _, _ := sessionMigrationJobTestStore(t)
	valid := SessionMigrationJob{
		JobID: "valid", SourceReplyID: "src", TargetReplyID: "dst",
		Mode: SessionMigrationModeClone, TargetRoot: "/root",
	}
	cases := []struct {
		name   string
		mutate func(*SessionMigrationJob)
	}{
		{"empty job id", func(j *SessionMigrationJob) { j.JobID = "  " }},
		{"invalid source", func(j *SessionMigrationJob) { j.SourceReplyID = "Bad-ID" }},
		{"invalid target", func(j *SessionMigrationJob) { j.TargetReplyID = "Bad-ID" }},
		{"same ids", func(j *SessionMigrationJob) { j.TargetReplyID = j.SourceReplyID }},
		{"invalid mode", func(j *SessionMigrationJob) { j.Mode = "copy" }},
		{"empty target root", func(j *SessionMigrationJob) { j.TargetRoot = " " }},
		{"invalid phase", func(j *SessionMigrationJob) { j.Phase = "queued" }},
		{"negative resume count", func(j *SessionMigrationJob) { j.RestartResumeCount = -1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := valid
			tc.mutate(&row)
			if err := s.CreateSessionMigrationJob(ctx, row); err == nil {
				t.Fatal("invalid job accepted")
			}
		})
	}
	terminal := valid
	terminal.JobID = "terminal"
	terminal.TargetReplyID = "terminaldst"
	terminal.Phase = SessionMigrationPhaseCompleted
	terminal.TargetKey = "private"
	terminal.Snapshot = []byte("snapshot")
	terminal.Continuity = []byte("continuity")
	terminal.CreatedAt = 10
	terminal.UpdatedAt = 11
	if err := s.CreateSessionMigrationJob(ctx, terminal); err != nil {
		t.Fatal(err)
	}
	got, found, err := s.SessionMigrationJob(ctx, terminal.JobID)
	if err != nil || !found || got.Phase != SessionMigrationPhaseCompleted || got.TargetKey != "" || got.Snapshot != nil || got.Continuity != nil || got.CreatedAt != 10 || got.UpdatedAt != 11 {
		t.Fatalf("terminal create row=%+v found=%v err=%v", got, found, err)
	}
}

func TestSessionMigrationJobTerminalCleanupAndBoundedMetadata(t *testing.T) {
	ctx := context.Background()
	s, _, now := sessionMigrationJobTestStore(t)

	// Seed 264 terminal rows directly, plus active rows that cleanup must keep.
	seeded := make([]SessionMigrationJob, 0, 264)
	for i := 1; i <= 264; i++ {
		seeded = append(seeded, SessionMigrationJob{
			JobID:              fmt.Sprintf("term%03d", i),
			SourceReplyID:      fmt.Sprintf("src%03d", i),
			TargetReplyID:      fmt.Sprintf("dst%03d", i),
			Mode:               SessionMigrationModeClone,
			TargetRoot:         "/root",
			Phase:              SessionMigrationPhaseCompleted,
			CreatedAt:          int64(i),
			UpdatedAt:          int64(1000 + i),
			RestartResumeCount: i % 3,
			Fallback:           i%2 == 0,
		})
	}
	// Create the active rows before seeding so their creation does not prune
	// the seeded terminal set.
	for i := 1; i <= 2; i++ {
		job := SessionMigrationJob{
			JobID: fmt.Sprintf("pruneactive%d", i), SourceReplyID: fmt.Sprintf("prunesrc%d", i),
			TargetReplyID: fmt.Sprintf("prunedst%d", i), Mode: SessionMigrationModeClone,
			TargetRoot: "/root", Snapshot: []byte("snapshot"), Continuity: []byte("continuity"),
			TargetKey: "key", CreatedAt: 1, UpdatedAt: 1,
		}
		if err := s.CreateSessionMigrationJob(ctx, job); err != nil {
			t.Fatal(err)
		}
	}
	seedSessionMigrationJobRows(t, s, seeded)

	// One terminal transition prunes only the bounded batch (64), keeping the
	// newest 200 terminal rows plus the active rows.
	*now = now.Add(time.Hour)
	if changed, err := s.TransitionSessionMigrationJob(ctx, "pruneactive1", SessionMigrationPhasePreparing, SessionMigrationPhaseCompleted, true); err != nil || !changed {
		t.Fatalf("terminal transition changed=%v err=%v", changed, err)
	}
	var terminalCount int
	if err := s.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, `SELECT count(*) FROM session_migration_job WHERE `+sessionMigrationJobTerminalPhaseSQL).Scan(&terminalCount)
	}); err != nil {
		t.Fatal(err)
	}
	if terminalCount != 201 {
		t.Fatalf("terminal count after one bounded prune = %d, want 201", terminalCount)
	}
	if _, found, err := s.SessionMigrationJob(ctx, "term002"); err != nil || found {
		t.Fatalf("oldest batch row survived: found=%v err=%v", found, err)
	}
	if _, found, err := s.SessionMigrationJob(ctx, "term065"); err != nil || found {
		t.Fatalf("oldest batch row survived: found=%v err=%v", found, err)
	}
	if _, found, err := s.SessionMigrationJob(ctx, "term066"); err != nil || !found {
		t.Fatalf("retained terminal row missing: found=%v err=%v", found, err)
	}
	if _, found, err := s.SessionMigrationJob(ctx, "term001"); err != nil || !found {
		t.Fatalf("older retained row missing: found=%v err=%v", found, err)
	}

	// Terminal creation runs the same bounded cleanup in its transaction.
	*now = now.Add(time.Hour)
	if err := s.CreateSessionMigrationJob(ctx, SessionMigrationJob{
		JobID: "prunecreated", SourceReplyID: "prunesrccreated", TargetReplyID: "prunedstcreated",
		Mode: SessionMigrationModeClone, TargetRoot: "/root", Phase: SessionMigrationPhaseFailed,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, `SELECT count(*) FROM session_migration_job WHERE `+sessionMigrationJobTerminalPhaseSQL).Scan(&terminalCount)
	}); err != nil {
		t.Fatal(err)
	}
	if terminalCount != 200 {
		t.Fatalf("terminal count after second bounded prune = %d, want 200", terminalCount)
	}
	if _, found, err := s.SessionMigrationJob(ctx, "pruneactive2"); err != nil || !found {
		t.Fatalf("active row was pruned: found=%v err=%v", found, err)
	}

	// Active metadata reads are bounded, ordered, and never materialize blobs.
	activeSeed := make([]SessionMigrationJob, 0, 205)
	for i := 1; i <= 205; i++ {
		activeSeed = append(activeSeed, SessionMigrationJob{
			JobID: fmt.Sprintf("active%03d", i), SourceReplyID: fmt.Sprintf("asrc%03d", i),
			TargetReplyID: fmt.Sprintf("adst%03d", i), Mode: SessionMigrationModeClone,
			TargetRoot: "/root", Phase: SessionMigrationPhasePreparing,
			Label: fmt.Sprintf("label%03d", i), TargetKey: fmt.Sprintf("key%03d", i),
			Snapshot: bytes.Repeat([]byte{'s'}, 1024), Continuity: bytes.Repeat([]byte{'c'}, 1024),
			CreatedAt: int64(5000 - i), UpdatedAt: int64(6000 + i),
		})
	}
	// active-001's source/destination collides with prune-active-2 only by
	// index naming; use a distinct prefix.
	for i := range activeSeed {
		activeSeed[i].SourceReplyID = fmt.Sprintf("asrcx%03d", i+1)
		activeSeed[i].TargetReplyID = fmt.Sprintf("adstx%03d", i+1)
	}
	seedSessionMigrationJobRows(t, s, activeSeed)
	active, err := s.ActiveSessionMigrationJobs(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 50 {
		t.Fatalf("default active limit = %d, want 50", len(active))
	}
	for i, row := range active {
		if row.Snapshot != nil || row.Continuity != nil {
			t.Fatalf("metadata read materialized payload: %+v", row)
		}
		if i > 0 {
			prev := active[i-1]
			if prev.CreatedAt > row.CreatedAt || prev.CreatedAt == row.CreatedAt && prev.JobID >= row.JobID {
				t.Fatalf("active metadata order: %+v before %+v", prev, row)
			}
		}
	}
	if one, err := s.ActiveSessionMigrationJobs(ctx, -1); err != nil || len(one) != 1 {
		t.Fatalf("active negative limit = %d err=%v", len(one), err)
	}
	if all, err := s.ActiveSessionMigrationJobs(ctx, 1000); err != nil || len(all) != 200 {
		t.Fatalf("active clamped limit = %d err=%v", len(all), err)
	}

	recent, err := s.RecentSessionMigrationJobs(ctx, 0)
	if err != nil || len(recent) != 50 {
		t.Fatalf("default recent limit = %d err=%v", len(recent), err)
	}
	for i, row := range recent {
		if row.Snapshot != nil || row.Continuity != nil || row.TargetKey != "" {
			t.Fatalf("terminal metadata row retained payload: %+v", row)
		}
		if i > 0 {
			prev := recent[i-1]
			if prev.UpdatedAt < row.UpdatedAt || prev.UpdatedAt == row.UpdatedAt && prev.JobID < row.JobID {
				t.Fatalf("recent metadata order: %+v before %+v", prev, row)
			}
		}
	}
	if one, err := s.RecentSessionMigrationJobs(ctx, -1); err != nil || len(one) != 1 {
		t.Fatalf("recent negative limit = %d err=%v", len(one), err)
	}
	if all, err := s.RecentSessionMigrationJobs(ctx, 1000); err != nil || len(all) != 200 {
		t.Fatalf("recent clamped limit = %d err=%v", len(all), err)
	}

	// The bounded metadata queries are served by their covering partial
	// indexes and never reference the blob columns.
	for _, tc := range []struct {
		name, query string
		wantIndex   string
	}{
		{"active", `SELECT ` + sessionMigrationJobMetadataColumns + ` FROM session_migration_job WHERE ` + sessionMigrationJobActivePhaseSQL + ` ORDER BY created_at, job_id LIMIT ?`, "session_migration_job_active_order"},
		{"recent", `SELECT ` + sessionMigrationJobMetadataColumns + ` FROM session_migration_job WHERE ` + sessionMigrationJobTerminalPhaseSQL + ` ORDER BY updated_at DESC, job_id DESC LIMIT ?`, "session_migration_job_terminal_order"},
	} {
		var plan []string
		if err := s.read(ctx, func(q querier) error {
			rows, err := q.QueryContext(ctx, "EXPLAIN QUERY PLAN "+tc.query, 10)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id, parent, notUsed int
				var detail string
				if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
					return err
				}
				plan = append(plan, detail)
			}
			return rows.Err()
		}); err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, tc.wantIndex) || strings.Contains(joined, "snapshot") || strings.Contains(joined, "continuity") {
			t.Fatalf("%s metadata plan = %s", tc.name, joined)
		}
	}
}

func TestSessionMigrationJobT0LegacyReopenFixture(t *testing.T) {
	ctx := context.Background()
	if SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1", SchemaVersion)
	}
	for _, table := range keyedTables {
		if table == "session_migration_job" {
			t.Fatal("session_migration_job must stay outside keyedTables")
		}
	}
	current := schema
	prior := make([]string, 0, len(current)-4)
	for _, stmt := range current {
		if strings.Contains(stmt, "session_migration_job") {
			continue
		}
		prior = append(prior, stmt)
	}
	if len(prior) != len(current)-4 {
		t.Fatal("fixture must remove exactly the job table and three indexes")
	}
	defer func() { schema = current }()

	dir := legacyFixture(t)
	opts := testOpts()
	closeStore := func(s *Store) {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	tableCount := func(s *Store, name string) int {
		t.Helper()
		var count int
		if err := s.read(ctx, func(q querier) error {
			return q.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&count)
		}); err != nil {
			t.Fatal(err)
		}
		return count
	}
	schemaVersion := func(s *Store) string {
		t.Helper()
		var version string
		if err := s.read(ctx, func(q querier) error {
			return q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&version)
		}); err != nil {
			t.Fatal(err)
		}
		return version
	}

	// Old schema-1 writer imports the genuine legacy dashboard fixture and
	// writes/deletes through the original tables.
	schema = prior
	old := openTest(t, dir, opts)
	if tableCount(old, "session_migration_job") != 0 {
		t.Fatal("old schema unexpectedly has session_migration_job")
	}
	if _, err := old.Commit(ctx, testCommit()); err != nil {
		t.Fatal(err)
	}
	if err := old.PutRecord(ctx, "jobsess", "genold", []byte(`{"schema_version":1,"reply_id":"jobsess","ws_session_key":"keyj","root":"/repo","future_job_record":{"keep":[1,2]}}`)); err != nil {
		t.Fatal(err)
	}
	if err := old.PutSessionIndex(ctx, SessionIndexEntry{
		ReplyID: "jobsess", RegistrationJSON: []byte(`{"reply_id":"jobsess","future_registration":{"keep":true}}`), UpdatedAt: 11,
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.PutSessionIndex(ctx, SessionIndexEntry{
		ReplyID: "otherreg", RegistrationJSON: []byte(`{"reply_id":"otherreg","future_registration":{"keep":2}}`), UpdatedAt: 12,
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.DeleteSession(ctx, "worker"); err != nil {
		t.Fatal(err)
	}
	if tableCount(old, "session_migration_job") != 0 {
		t.Fatal("old writer created session_migration_job")
	}
	closeStore(old)

	// New schema-1 writer opens the old database, preserves legacy unknown
	// fields, and persists an active job row with bounded evidence.
	schema = current
	upgraded := openTest(t, dir, opts)
	snap, err := upgraded.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, found := snap.Records["worker"]; found {
		t.Fatal("old keyed deletion resurrected on upgrade")
	}
	hosted := string(snap.Records["hostedlead"].JSON)
	if !strings.Contains(hosted, `"future_member":{"x":1}`) || !strings.Contains(string(snap.Permissions["hostedlead"].Body), `"future_perm":"keep"`) {
		t.Fatalf("legacy unknown fields lost on upgrade: record=%s permission=%s", hosted, snap.Permissions["hostedlead"].Body)
	}
	if got := string(snap.SessionIndex["jobsess"].RegistrationJSON); !strings.Contains(got, `"future_registration":{"keep":true}`) {
		t.Fatalf("legacy registration unknown field lost: %s", got)
	}
	if schemaVersion(upgraded) != "1" {
		t.Fatalf("upgraded schema version = %q, want 1", schemaVersion(upgraded))
	}
	want := SessionMigrationJob{
		JobID: "jobt0", SourceReplyID: "jobsess", TargetReplyID: "jobdst",
		Mode: SessionMigrationModeClone, TargetRoot: "/target", Phase: SessionMigrationPhasePreparing,
		Label: "T0", TargetKey: "privatekey", Snapshot: []byte("frozensnapshot"),
		Continuity: []byte("continuityevidence"), RestartResumeCount: 1,
		CreatedAt: 123, UpdatedAt: 124,
	}
	if err := upgraded.CreateSessionMigrationJob(ctx, want); err != nil {
		t.Fatal(err)
	}
	closeStore(upgraded)

	// Old schema-1 writer reopens the additive database, deletes the job's
	// source session through the keyed deletion path, patches an unknown
	// field, and writes a new session. The unknown job table must survive.
	schema = prior
	downgraded := openTest(t, dir, opts)
	if tableCount(downgraded, "session_migration_job") != 1 {
		t.Fatal("old reopen dropped additive job table")
	}
	var rows int
	if err := downgraded.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, `SELECT count(*) FROM session_migration_job`).Scan(&rows)
	}); err != nil || rows != 1 {
		t.Fatalf("old reopen saw job rows=%d err=%v", rows, err)
	}
	if err := downgraded.DeleteSession(ctx, "jobsess"); err != nil {
		t.Fatal(err)
	}
	if err := downgraded.PatchRecord(ctx, "hostedlead", map[string]json.RawMessage{
		"future_second": json.RawMessage(`{"y":2}`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := downgraded.PutRecord(ctx, "later", "genold", []byte(`{"schema_version":1,"reply_id":"later","ws_session_key":"keyl","root":"/repo","future_later":{"n":7}}`)); err != nil {
		t.Fatal(err)
	}
	closeStore(downgraded)

	// New writer reopens after the old writer: job row intact, keyed deletion
	// still honored, unknown fields and registrations preserved, schema 1.
	schema = current
	reopened := openTest(t, dir, opts)
	got, found, err := reopened.SessionMigrationJob(ctx, want.JobID)
	if err != nil || !found {
		t.Fatalf("job row lost across downgrade/reopen: found=%v err=%v", found, err)
	}
	if got.Phase != want.Phase || got.Label != want.Label || got.TargetKey != want.TargetKey ||
		!bytes.Equal(got.Snapshot, want.Snapshot) || !bytes.Equal(got.Continuity, want.Continuity) ||
		got.RestartResumeCount != want.RestartResumeCount || got.Fallback != want.Fallback ||
		got.CreatedAt != want.CreatedAt || got.UpdatedAt != want.UpdatedAt {
		t.Fatalf("job row changed across old writer: got=%+v want=%+v", got, want)
	}
	snap, err = reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, found := snap.Records["jobsess"]; found {
		t.Fatal("old keyed deletion of jobsess lost on reopen")
	}
	if _, found := snap.SessionIndex["jobsess"]; found {
		t.Fatal("old keyed deletion of jobsess registration lost on reopen")
	}
	if got := string(snap.SessionIndex["otherreg"].RegistrationJSON); !strings.Contains(got, `"future_registration":{"keep":2}`) {
		t.Fatalf("unrelated registration changed: %s", got)
	}
	hosted = string(snap.Records["hostedlead"].JSON)
	if !strings.Contains(hosted, `"future_member":{"x":1}`) || !strings.Contains(hosted, `"future_second":{"y":2}`) {
		t.Fatalf("patched unknown fields lost on reopen: %s", hosted)
	}
	if got := string(snap.Records["later"].JSON); !strings.Contains(got, `"future_later":{"n":7}`) {
		t.Fatalf("old-written record unknown field lost: %s", got)
	}
	if schemaVersion(reopened) != "1" {
		t.Fatalf("reopened schema version = %q, want 1", schemaVersion(reopened))
	}

	// Clearing keyedTables (the old reimport path) never removes job rows.
	if err := reopened.write(ctx, durable, func(tx *sql.Tx) error {
		for _, table := range keyedTables {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, found, err := reopened.SessionMigrationJob(ctx, want.JobID); err != nil || !found || !reflect.DeepEqual(got, want) {
		t.Fatalf("job row after keyed clear = %+v found=%v err=%v", got, found, err)
	}
}
