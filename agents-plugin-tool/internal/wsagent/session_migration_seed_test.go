package wsagent

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestMigrationCheckpointReusesUnconsumedPendingCompaction(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.start()

	id, holder := h.runLead("establish context before checkpoint")
	h.holders.out(holder, stateLine(HarnessRunning), initLine("sid-reuse", "auto"), replyLine("u1", "context ready"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	c := h.runner.resident(id)
	ringBefore := len(c.readRingRecords())
	wantNote := "<compaction-checkpoint role=\"lead\">\n<summary>already carried</summary>\n</compaction-checkpoint>"
	c.do(func() {
		_ = c.update(func(rec *Record) {
			rec.PendingCompaction = &PendingCompaction{
				Note:          compactionRestoreMarker + wantNote,
				RestoreBundle: true,
				Origin:        wslive.TriggerManual,
				Stage:         compactStageCompleted,
			}
		})
	})

	beforeRec := c.record()
	got, err := c.migrationCheckpoint()
	if err != nil {
		t.Fatalf("migrationCheckpoint err = %v", err)
	}
	if got != wantNote {
		t.Fatalf("migrationCheckpoint = %q, want %q", got, wantNote)
	}

	// Source record and ring remain completely untouched.
	afterRec := c.record()
	if afterRec.PendingCompaction == nil || afterRec.PendingCompaction.Note != beforeRec.PendingCompaction.Note {
		t.Fatalf("source PendingCompaction mutated: before=%+v after=%+v", beforeRec.PendingCompaction, afterRec.PendingCompaction)
	}
	if afterRec.HolderID != beforeRec.HolderID || afterRec.SessionID != beforeRec.SessionID {
		t.Fatalf("source holder/session mutated: before=%+v after=%+v", beforeRec, afterRec)
	}
	if ringAfter := len(c.readRingRecords()); ringAfter != ringBefore {
		t.Fatalf("source ring mutated: before=%d after=%d", ringBefore, ringAfter)
	}
}

func TestMigrationCheckpointZeroDeltaNoPoolCall(t *testing.T) {
	t.Parallel()
	h, _ := newCarryoverWSFixture(t, "")
	pool := newControlledSummaryPool()
	defer closeSummaryPoolOnce(pool)()
	installPooledSummary(t, h.runner, pool)
	id := h.lead(BackendClaude, LeadOptions{}).ID
	c := h.runner.resident(id)
	if c == nil {
		t.Fatal("missing fresh lead conversation")
	}
	beforeRec := c.record()
	ringBefore := c.readRingRecords()
	frozen, _, err := c.freezeMigration(context.Background(), nil)
	if err != nil {
		t.Fatalf("freezeMigration: %v", err)
	}
	if frozen.HasDelta {
		t.Fatalf("fresh lead snapshot has delta: ring=%d audit=%+v", len(frozen.Ring), frozen.Audit)
	}
	if !frozen.Route.Enabled {
		t.Fatalf("fresh lead route disabled: %+v", frozen.Route)
	}
	got, fallback, err := h.runner.foldMigration(context.Background(), frozen, false)
	if err != nil || fallback || !strings.Contains(got, "<compaction-checkpoint") {
		t.Fatalf("zero delta fold = %q fallback=%v err=%v", got, fallback, err)
	}
	select {
	case req := <-pool.called:
		t.Fatalf("zero delta migration called pool: %+v", req)
	default:
	}
	afterRec := c.record()
	if afterRec.HolderID != beforeRec.HolderID || afterRec.SessionID != beforeRec.SessionID || afterRec.PendingCompaction != nil {
		t.Fatalf("source mutated by zero delta checkpoint: before=%+v after=%+v", beforeRec, afterRec)
	}
	if len(c.readRingRecords()) != len(ringBefore) {
		t.Fatal("zero delta checkpoint mutated source ring")
	}
}

func TestMigrationCheckpointMechanicalBuildLeavesSourceUntouched(t *testing.T) {
	t.Parallel()
	h, store := newCarryoverWSFixture(t, "")

	id, holder := h.runLead("inspect parser error handling and keep retries bounded")
	h.holders.out(holder,
		stateLine(HarnessRunning),
		initLine("sid-mech", "auto"),
		replyLine("u1", "Found retry loop in parser.go and verified bounds."),
		resultLine(),
		stateLine(HarnessIdle),
	)
	h.idle(id)

	c := h.runner.resident(id)
	beforeRec := c.record()
	ringBefore := c.readRingRecords()
	viewBefore, err := store.View(context.Background(), id)
	if err != nil {
		t.Fatalf("audit store View before: %v", err)
	}

	cp, err := c.migrationCheckpoint()
	if err != nil {
		t.Fatalf("migrationCheckpoint err = %v", err)
	}
	if !strings.Contains(cp, "<compaction-checkpoint") {
		t.Fatalf("checkpoint missing <compaction-checkpoint> framing:\n%s", cp)
	}
	if !strings.Contains(cp, "inspect parser error handling") || !strings.Contains(cp, "Found retry loop in parser.go") {
		t.Fatalf("checkpoint missing source dialog evidence:\n%s", cp)
	}
	if beforeRec.WSKey != "" && strings.Contains(cp, beforeRec.WSKey) {
		t.Fatalf("checkpoint leaked source WSKey %q:\n%s", beforeRec.WSKey, cp)
	}

	// Verify source was NOT rotated, no audit compaction cut was written, and
	// source Record / ring were not mutated.
	afterRec := c.record()
	if afterRec.HolderID != beforeRec.HolderID || afterRec.SessionID != beforeRec.SessionID {
		t.Fatalf("source process rotated: before=(%s,%s) after=(%s,%s)", beforeRec.HolderID, beforeRec.SessionID, afterRec.HolderID, afterRec.SessionID)
	}
	if afterRec.PendingCompaction != nil {
		t.Fatalf("source PendingCompaction mutated: %+v", afterRec.PendingCompaction)
	}
	if ringAfter := c.readRingRecords(); len(ringAfter) != len(ringBefore) {
		t.Fatalf("source ring grew: before=%d after=%d", len(ringBefore), len(ringAfter))
	}
	viewAfter, err := store.View(context.Background(), id)
	if err != nil {
		t.Fatalf("audit store View after: %v", err)
	}
	if len(viewAfter.Events) != len(viewBefore.Events) {
		t.Fatalf("audit events changed: before=%d after=%d", len(viewBefore.Events), len(viewAfter.Events))
	}
	for _, ev := range viewAfter.Events {
		if ev.Kind == wsaudit.KindCompaction {
			t.Fatalf("unexpected compaction audit cut written to source: %+v", ev)
		}
	}
}

func TestRewriteMigrationAttachmentURLs(t *testing.T) {
	t.Parallel()
	in := strings.Join([]string{
		"keep valid: /s/srcid/attachment/img-1.png",
		"markdown: ![shot](/s/srcid/attachment/diagram_2.jpg)",
		"skip prefix: foo/s/srcid/attachment/bad.png",
		"skip other: /s/otherid/attachment/keep.png",
		"skip extra seg: /s/srcid/attachment/a.png/sub",
		"skip traversal: /s/srcid/attachment/../secret",
		"skip dot: /s/srcid/attachment/.",
		"skip empty: /s/srcid/attachment/",
	}, "\n")
	got, changed := rewriteMigrationAttachmentURLs(in, "srcid", "dstid")
	if !changed {
		t.Fatal("expected changed=true")
	}
	for _, want := range []string{
		"keep valid: /s/dstid/attachment/img-1.png",
		"markdown: ![shot](/s/dstid/attachment/diagram_2.jpg)",
		"skip prefix: foo/s/srcid/attachment/bad.png",
		"skip other: /s/otherid/attachment/keep.png",
		"skip extra seg: /s/srcid/attachment/a.png/sub",
		"skip traversal: /s/srcid/attachment/../secret",
		"skip dot: /s/srcid/attachment/.",
		"skip empty: /s/srcid/attachment/",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("rewrite output missing %q:\n%s", want, got)
		}
	}
}

func TestCreateMigratedLeadOptionsFirstTurnAndNoticeLifecycle(t *testing.T) {
	t.Parallel()
	h := approvalStrategyHarness(t)
	h.opts.RestoreBundle = func(_, _, key string, cause RestoreCause, _ []AgentChild) (string, error) {
		return "<ws-restore cause=\"" + string(cause) + "\">\nKey: `" + key + "`\n</ws-restore>\n", nil
	}
	h.opts.LeadSessionState = func(_, _, _ string) (LeadStartState, error) {
		return LeadStartState{Text: "UNEXPECTED_LEAD_START_STATE"}, nil
	}
	h.start()

	wbFalse := false
	srcSt := h.lead(BackendClaude, LeadOptions{
		TierBundle:             "custom-bundle",
		Label:                  "Migrated Workspace Lead",
		Model:                  "claude-sonnet-4-5",
		Effort:                 "high",
		PluginIsolation:        "isolated",
		ConvHistoryAccess:      true,
		ComputerUseAccess:      true,
		DashboardControlAccess: true,
		ExtChatAccess:          []string{"telegram"},
		WhiteboardFirst:        &wbFalse,
		PermissionLevel:        PermissionFull,
		PermissionFullAck:      true,
		permissionUser:         true,
	})
	srcRec := h.record(srcSt.ID)
	targetRoot := t.TempDir()

	checkpoint := "<compaction-checkpoint role=\"lead\">\nSee /s/" + srcSt.ID + "/attachment/spec.png and /s/otherid/attachment/keep.png\n</compaction-checkpoint>"
	dstSt, err := h.runner.createMigratedLead(srcRec, targetRoot, migrationSeed{
		checkpoint: checkpoint,
		notice: MigrationNotice{
			Mode:          string(wsdashboard.MigrationMove),
			SourceReplyID: srcSt.ID,
			SourceRoot:    srcRec.Root,
		},
	})
	if err != nil {
		t.Fatalf("createMigratedLead err = %v", err)
	}
	if dstSt.ID == "" || dstSt.ID == srcSt.ID {
		t.Fatalf("destination id = %q, want distinct non-empty id (source=%q)", dstSt.ID, srcSt.ID)
	}

	// Destination opens idle: no holder/process started.
	dstRec := h.record(dstSt.ID)
	if dstRec.HolderID != "" || dstRec.HostPID != 0 {
		t.Fatalf("migrated destination started a process on create: holder=%q pid=%d", dstRec.HolderID, dstRec.HostPID)
	}

	// Launch options copied faithfully from source.
	if dstRec.Backend != srcRec.Backend || dstRec.Model != srcRec.Model || dstRec.Effort != srcRec.Effort ||
		dstRec.TierBundle != srcRec.TierBundle || dstRec.PluginIsolation != srcRec.PluginIsolation ||
		dstRec.ConvHistoryAccess != srcRec.ConvHistoryAccess || dstRec.ComputerUseAccess != srcRec.ComputerUseAccess ||
		dstRec.DashboardControlAccess != srcRec.DashboardControlAccess ||
		!slices.Equal(dstRec.ExtChatAccess, srcRec.ExtChatAccess) ||
		dstRec.WhiteboardOnly != srcRec.WhiteboardOnly {
		t.Fatalf("copied options mismatch:\nsrc=%+v\ndst=%+v", srcRec, dstRec)
	}
	// The source still owns its label until Move retires it in step 6.
	if want := "Migrated Workspace Lead 2"; dstSt.Label != want {
		t.Fatalf("dst label = %q, want %q", dstSt.Label, want)
	}

	// Permission selection copied from source.
	dstDir := wsdashboard.SessionDir(h.dir, dstSt.ID)
	dstLevel, dstExplicit, _, _, err := h.runner.cachedPermissionSelectionStrategy(dstSt.ID, dstDir)
	if err != nil || !dstExplicit || dstLevel != PermissionFull {
		t.Fatalf("dst permission = (%q, explicit=%v, err=%v), want full", dstLevel, dstExplicit, err)
	}

	// PendingCompaction + attachment URL rewrite + MigrationNotice persisted on Record.
	if dstRec.PendingCompaction == nil || !dstRec.PendingCompaction.RestoreBundle || dstRec.PendingCompaction.Origin != migrationCompactionOrigin {
		t.Fatalf("dst PendingCompaction = %+v", dstRec.PendingCompaction)
	}
	if !strings.Contains(dstRec.PendingCompaction.Note, "/s/"+dstSt.ID+"/attachment/spec.png") ||
		strings.Contains(dstRec.PendingCompaction.Note, "/s/"+srcSt.ID+"/attachment/spec.png") ||
		!strings.Contains(dstRec.PendingCompaction.Note, "/s/otherid/attachment/keep.png") {
		t.Fatalf("attachment URL rewrite unexpected: %q", dstRec.PendingCompaction.Note)
	}
	if dstRec.MigrationNotice == nil || dstRec.MigrationNotice.Mode != string(wsdashboard.MigrationMove) ||
		dstRec.MigrationNotice.SourceReplyID != srcSt.ID || dstRec.MigrationNotice.SourceRoot != srcRec.Root ||
		dstRec.MigrationNotice.TargetRoot != dstRec.Root {
		t.Fatalf("dst MigrationNotice = %+v", dstRec.MigrationNotice)
	}

	// Commit the Move as step 6 does (source closed, retired, redirected to the
	// destination); otherwise startup reconciliation closes the destination as
	// an abandoned Move.
	if _, err := h.runner.CloseConversation(srcSt.ID); err != nil {
		t.Fatalf("close source: %v", err)
	}
	retired := h.record(srcSt.ID)
	retired.RetiredNonRecoverable = true
	retired.RedirectTo = dstSt.ID
	if err := writeRecord(wsdashboard.SessionDir(h.dir, srcSt.ID), retired); err != nil {
		t.Fatal(err)
	}

	// Restart daemon BEFORE the first turn: both PendingCompaction and MigrationNotice
	// must survive and deliver on the first post-restart turn.
	h.restart()
	afterRestart := h.record(dstSt.ID)
	if afterRestart.PendingCompaction == nil || afterRestart.MigrationNotice == nil {
		t.Fatalf("migration state lost across restart: pc=%+v notice=%+v", afterRestart.PendingCompaction, afterRestart.MigrationNotice)
	}

	// Send first turn and verify it carries <ws-restore>, rewritten checkpoint,
	// and <ws-ambient> migration notice (and NOT LeadSessionState).
	if _, err := h.runner.Send(dstSt.ID, "first migrated turn"); err != nil {
		t.Fatalf("Send first turn: %v", err)
	}
	holder := h.holder(dstSt.ID)
	firstInput := waitFirstInput(t, h, holder)
	for _, want := range []string{
		`<ws-restore cause="compaction">`,
		"Key: `" + dstRec.WSKey + "`",
		"/s/" + dstSt.ID + "/attachment/spec.png",
		"<ws-ambient>",
		"moved from another workspace",
		dstRec.WSKey,
		"id:" + dstSt.ID,
		"id:" + srcSt.ID,
		srcRec.Root,
		dstRec.Root,
		"Verify your current workspace identity",
	} {
		if !strings.Contains(firstInput, want) {
			t.Fatalf("first turn input missing %q:\n%s", want, firstInput)
		}
	}
	if strings.Contains(firstInput, "UNEXPECTED_LEAD_START_STATE") {
		t.Fatalf("LeadSessionState must not override pending migration restore:\n%s", firstInput)
	}

	h.holders.out(holder, stateLine(HarnessRunning), initLine("sid-dst-1", "auto"), replyLine("u1", "verified workspace"), resultLine(), stateLine(HarnessIdle))
	h.idle(dstSt.ID)

	// Notice and PendingCompaction are cleared durably after accepted turn.
	settledRec := h.record(dstSt.ID)
	if settledRec.MigrationNotice != nil {
		t.Fatalf("MigrationNotice was not cleared after accepted turn: %+v", settledRec.MigrationNotice)
	}
	if settledRec.PendingCompaction != nil {
		t.Fatalf("PendingCompaction was not cleared after accepted turn: %+v", settledRec.PendingCompaction)
	}

	// Second turn must NOT repeat the migration notice or restore checkpoint.
	h.send(dstSt.ID, "second turn")
	var secondInput string
	eventually(t, "second turn input", func() bool {
		inputs := h.userInputs(holder)
		if len(inputs) < 2 {
			return false
		}
		secondInput = inputs[1]
		return true
	})
	if strings.Contains(secondInput, "Session migration notice:") || strings.Contains(secondInput, "<ws-restore") {
		t.Fatalf("second turn repeated one-time migration notice or restore:\n%s", secondInput)
	}
	h.holders.out(holder, stateLine(HarnessRunning), replyLine("u2", "second ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(dstSt.ID)
}

func TestMigrationNoticeRetainedOnRejectedSendAndSteerLifecycle(t *testing.T) {
	t.Parallel()

	// 1. Unit check: rejected send retains MigrationNotice; accepted send clears it;
	// clone provenance renders distinct text from move.
	c := &conv{
		rec: Record{
			Lead:    true,
			ReplyID: "dst111",
			WSKey:   "key-dst-111",
			Root:    "/work/target",
			MigrationNotice: &MigrationNotice{
				Mode:          string(wsdashboard.MigrationClone),
				SourceReplyID: "src000",
				SourceRoot:    "/work/source",
				TargetRoot:    "/work/target",
			},
		},
	}
	first := c.turnInput("hello", false)
	for _, want := range []string{
		"cloned from another workspace",
		"key-dst-111",
		"id:dst111",
		"id:src000",
		"/work/source",
		"/work/target",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("clone notice missing %q:\n%s", want, first)
		}
	}
	c.compactionAmbientSettled(false)
	if c.rec.MigrationNotice == nil {
		t.Fatal("MigrationNotice cleared on rejected send")
	}

	// Retry still emits the notice.
	retry := c.turnInput("hello retry", false)
	if !strings.Contains(retry, "Session migration notice:") {
		t.Fatalf("retry after rejected send omitted notice:\n%s", retry)
	}

	// Rejected durable steer retains MigrationNotice; accepted steer clears it.
	c.compactionAmbientSettled(false)
	steered := c.steerWithDirective("mail steer", nil)
	if !strings.Contains(steered, "Session migration notice:") {
		t.Fatalf("steer omitted migration notice:\n%s", steered)
	}
	c.compactionAmbientSteerQueued("steer-drop")
	c.dropAmbientSteer("steer-drop")
	if c.rec.MigrationNotice == nil {
		t.Fatal("dropped steer cleared MigrationNotice")
	}
	steered2 := c.steerWithDirective("mail steer 2", nil)
	if !strings.Contains(steered2, "Session migration notice:") {
		t.Fatalf("second steer after drop omitted migration notice:\n%s", steered2)
	}
	c.compactionAmbientSteerQueued("steer-ok")
	c.compactionAmbientSteerAccepted("steer-ok")
	if c.rec.MigrationNotice != nil {
		t.Fatalf("accepted steer did not clear MigrationNotice: %+v", c.rec.MigrationNotice)
	}
	if after := c.turnInput("after steer", false); strings.Contains(after, "Session migration notice:") {
		t.Fatalf("turn after accepted steer repeated notice:\n%s", after)
	}

	// 2. Full runner check: rejected send (holder input fault) keeps MigrationNotice
	// on Record until a later accepted send succeeds.
	h := newLeadHarness(t)
	h.opts.RestoreBundle = func(_, _, key string, cause RestoreCause, _ []AgentChild) (string, error) {
		return "<ws-restore cause=\"" + string(cause) + "\">\nKey: `" + key + "`\n</ws-restore>\n", nil
	}
	h.start()

	src := h.lead(BackendClaude, LeadOptions{Label: "Fault Source"})
	srcRec := h.record(src.ID)
	dst, err := h.runner.createMigratedLead(srcRec, t.TempDir(), migrationSeed{
		checkpoint: "<compaction-checkpoint role=\"lead\">retry checkpoint</compaction-checkpoint>",
		notice: MigrationNotice{
			Mode:          string(wsdashboard.MigrationClone),
			SourceReplyID: src.ID,
			SourceRoot:    srcRec.Root,
		},
	})
	if err != nil {
		t.Fatalf("createMigratedLead: %v", err)
	}

	// Fail the first user input send so the runner rejects and retries on a
	// fresh replacement holder; the notice and checkpoint must survive!
	h.holders.failInputs("user", 1)

	if _, err := h.runner.Send(dst.ID, "retryable first message"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	// The runner automatically retries once on a fresh replacement holder; wait
	// until the replacement holder accepts the prompt and carries the notice.
	var retryInput string
	var retryHolder string
	eventually(t, "retry holder receives first input with migration notice", func() bool {
		rec, err := h.readRecord(dst.ID)
		if err != nil || rec.HolderID == "" {
			return false
		}
		inputs := h.userInputs(rec.HolderID)
		if len(inputs) == 0 {
			return false
		}
		retryHolder = rec.HolderID
		retryInput = inputs[0]
		return true
	})
	if !strings.Contains(retryInput, "Session migration notice:") || !strings.Contains(retryInput, "retry checkpoint") {
		t.Fatalf("retried input after rejected send lost notice or checkpoint:\n%s", retryInput)
	}
	h.holders.out(retryHolder, stateLine(HarnessRunning), initLine("sid-retry-ok", "auto"), replyLine("u1", "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(dst.ID)
	if rec := h.record(dst.ID); rec.MigrationNotice != nil {
		t.Fatalf("MigrationNotice still set after accepted retry: %+v", rec.MigrationNotice)
	}
}

func TestCreateMigratedLeadRollbackAndDiscard(t *testing.T) {
	t.Parallel()
	stores := &fakeMigrationStores{}
	h := approvalStrategyHarness(t)
	h.opts.SessionMigration = stores
	h.start()

	src := h.lead(BackendClaude, LeadOptions{
		Label:             "Rollback Source",
		PermissionLevel:   PermissionWorkdirWrite,
		PermissionFullAck: false,
		permissionUser:    true,
	})
	srcRec := h.record(src.ID)

	// 1. Failure during createMigratedLead leaves no session dir or rolled-back label.
	rolledBackLabels := []string{}
	h.runner.SetLeadLabelInitializer(
		func(id, label string, _ map[string]struct{}) (string, error) {
			return "", errors.New("label store down")
		},
		func(id string) error {
			rolledBackLabels = append(rolledBackLabels, id)
			return nil
		},
	)
	if _, err := h.runner.createMigratedLead(srcRec, t.TempDir(), migrationSeed{
		checkpoint: "cp",
		notice:     MigrationNotice{Mode: string(wsdashboard.MigrationClone), SourceReplyID: src.ID, SourceRoot: srcRec.Root},
	}); err == nil {
		t.Fatal("expected createMigratedLead to fail when label initializer fails")
	}
	if len(rolledBackLabels) != 1 {
		t.Fatalf("rollbackLeadLabel calls = %v, want 1", rolledBackLabels)
	}
	failedDir := wsdashboard.SessionDir(h.dir, rolledBackLabels[0])
	if _, err := os.Stat(failedDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed create left session dir %s behind (err=%v)", failedDir, err)
	}

	// 2. Restore working label initializer, create a destination, then discardMigratedLead.
	rolledBackLabels = nil
	h.runner.SetLeadLabelInitializer(
		func(id, label string, _ map[string]struct{}) (string, error) {
			return label, nil
		},
		func(id string) error {
			rolledBackLabels = append(rolledBackLabels, id)
			return nil
		},
	)
	dst, err := h.runner.createMigratedLead(srcRec, t.TempDir(), migrationSeed{
		checkpoint: "cp",
		notice:     MigrationNotice{Mode: string(wsdashboard.MigrationMove), SourceReplyID: src.ID, SourceRoot: srcRec.Root},
	})
	if err != nil {
		t.Fatalf("createMigratedLead: %v", err)
	}
	dstDir := wsdashboard.SessionDir(h.dir, dst.ID)
	if _, err := os.Stat(dstDir); err != nil {
		t.Fatalf("expected created session dir %s: %v", dstDir, err)
	}

	if err := h.runner.discardMigratedLead(dst.ID); err != nil {
		t.Fatalf("discardMigratedLead: %v", err)
	}
	if _, err := os.Stat(dstDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discardMigratedLead left session dir %s (err=%v)", dstDir, err)
	}
	if !slices.Equal(rolledBackLabels, []string{dst.ID}) {
		t.Fatalf("discard rollbackLeadLabel = %v, want [%s]", rolledBackLabels, dst.ID)
	}
	if _, err := h.runner.Get(dst.ID); !errors.Is(err, errUnknown) {
		t.Fatalf("Get after discard err = %v, want errUnknown", err)
	}
	got, err := h.runner.SessionMigrationReadiness(context.Background(), dst.ID)
	if err != nil {
		t.Fatalf("readiness after discard err = %v", err)
	}
	if got.Ineligible != wsdashboard.MigrationUnknown {
		t.Fatalf("readiness after discard = %+v, want unknown", got)
	}
}

func TestCreateMigratedLeadCopiesNativeAutoStrategy(t *testing.T) {
	t.Parallel()
	h := approvalStrategyHarness(t)
	h.start()

	if !h.runner.supportsNativeClassification(BackendClaude) {
		t.Fatal("expected claude native classification support in test harness")
	}
	wbTrue := true
	src := h.lead(BackendClaude, LeadOptions{
		Label:            "Native Auto Source",
		PermissionLevel:  PermissionWorkdirWrite,
		ApprovalStrategy: ApprovalStrategyNativeAuto,
		WhiteboardFirst:  &wbTrue,
		permissionUser:   true,
	})
	srcRec := h.record(src.ID)
	dst, err := h.runner.createMigratedLead(srcRec, t.TempDir(), migrationSeed{
		checkpoint: "cp",
		notice:     MigrationNotice{Mode: string(wsdashboard.MigrationClone), SourceReplyID: src.ID, SourceRoot: srcRec.Root},
	})
	if err != nil {
		t.Fatalf("createMigratedLead: %v", err)
	}
	dstRec := h.record(dst.ID)
	if !dstRec.WhiteboardOnly {
		t.Fatal("expected WhiteboardOnly=true to be preserved on migrated destination")
	}
	dstDir := wsdashboard.SessionDir(h.dir, dst.ID)
	level, explicit, strategy, strategySet, err := h.runner.cachedPermissionSelectionStrategy(dst.ID, dstDir)
	if err != nil || !explicit || level != PermissionWorkdirWrite || !strategySet || strategy != ApprovalStrategyNativeAuto {
		t.Fatalf("dst permission strategy = (%q, explicit=%v, %q, set=%v, err=%v), want workdir-write + native_auto",
			level, explicit, strategy, strategySet, err)
	}
}

func TestCreateMigratedLeadOptionsComputerUseRemoteBinding(t *testing.T) {
	t.Parallel()
	h := approvalStrategyHarness(t)
	h.start()
	setComputerUseRemoteProfiles(t, h.opts.Config, computerUseRemoteFixture())
	migrate := func(src Record) Record {
		t.Helper()
		dst, err := h.runner.createMigratedLead(src, t.TempDir(), migrationSeed{
			checkpoint: "<compaction-checkpoint role=\"lead\">\nx\n</compaction-checkpoint>",
			notice:     MigrationNotice{Mode: string(wsdashboard.MigrationMove), SourceReplyID: src.ReplyID, SourceRoot: src.Root},
		})
		if err != nil {
			t.Fatalf("createMigratedLead: %v", err)
		}
		return h.record(dst.ID)
	}
	src := h.record(h.lead(BackendClaude, LeadOptions{ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"}).ID)
	if got := migrate(src); !got.ComputerUseRemoteAccess || got.ComputerUseRemoteProfile != "desk" || got.ComputerUseAccess || got.MCPComputerUseRemoteAccess {
		t.Fatalf("migrated remote binding: %+v", got)
	}
	// A profile deleted since the source was bound drops the grant
	// (fail-closed) instead of blocking the migration.
	setComputerUseRemoteProfiles(t, h.opts.Config, map[string]wslockremote.Profile{"lab": computerUseRemoteFixture()["lab"]})
	if got := migrate(src); got.ComputerUseRemoteAccess || got.ComputerUseRemoteProfile != "" {
		t.Fatalf("migration kept a deleted profile: %+v", got)
	}
}
