package mcp

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func writeTestWorktreeLeaseFile(t *testing.T, adminDir string, lease worktreeLease) {
	t.Helper()
	if err := os.MkdirAll(adminDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lease.SchemaVersion = worktreeLeaseSchemaVersion
	data, err := json.Marshal(lease)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(adminDir, worktreeLeaseFileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSessionMigrationLeasedWorktreesRAMOnly(t *testing.T) {
	// Plain folder root (not a git repository) ensures the on-disk git pool
	// scan contributes nothing and only the RAM registry supplies leases.
	plainRoot := wstestutil.CanonicalTempDir(t)
	cacheHome := t.TempDir()
	dashDir := t.TempDir()

	stores := NewSessionMigrationStores(SessionMigrationStoresOptions{
		DashboardDir: dashDir,
		CacheHome:    cacheHome,
	})
	reg := newWorktreeLeaseRegistry()
	stores.leases = reg

	leadKey := "alpha-lead-key"
	childKey := "beta-child-key"
	convOnlyKey := "gamma-conv-key"
	otherKey := "delta-other-key"
	workerLead := "wk-lead-one"
	workerChild := "wk-child-two"
	workerConv := "wk-conv-three"
	workerOther := "wk-other-four"

	wtRoot := wstestutil.CanonicalTempDir(t)
	wtB := filepath.Join(wtRoot, "wt-b")
	wtA := filepath.Join(wtRoot, "wt-a")
	wtConv := filepath.Join(wtRoot, "wt-c")
	wtOther := filepath.Join(wtRoot, "wt-z")

	adminLead := filepath.Join(t.TempDir(), "admin-lead")
	adminChild := filepath.Join(t.TempDir(), "admin-child")
	adminConv := filepath.Join(t.TempDir(), "admin-conv")
	adminOther := filepath.Join(t.TempDir(), "admin-other")

	writeTestWorktreeLeaseFile(t, adminLead, worktreeLease{WorkerKey: workerLead, ParentKey: leadKey})
	writeTestWorktreeLeaseFile(t, adminChild, worktreeLease{WorkerKey: workerChild, ParentKey: childKey})
	writeTestWorktreeLeaseFile(t, adminConv, worktreeLease{WorkerKey: workerConv, ParentKey: "different-parent"})
	writeTestWorktreeLeaseFile(t, adminOther, worktreeLease{WorkerKey: workerOther, ParentKey: otherKey})

	reg.track(trackedWorktreeLease{Path: wtB, AdminDir: adminLead, WorkerKey: workerLead, ParentKey: leadKey, Conversation: wsmailbox.ReplyID(leadKey)})
	reg.track(trackedWorktreeLease{Path: wtA, AdminDir: adminChild, WorkerKey: workerChild, ParentKey: childKey, Conversation: wsmailbox.ReplyID(childKey)})
	reg.track(trackedWorktreeLease{Path: wtConv, AdminDir: adminConv, WorkerKey: workerConv, ParentKey: "different-parent", Conversation: wsmailbox.ReplyID(convOnlyKey)})
	reg.track(trackedWorktreeLease{Path: wtOther, AdminDir: adminOther, WorkerKey: workerOther, ParentKey: otherKey, Conversation: wsmailbox.ReplyID(otherKey)})

	ctx := context.Background()

	// Empty keys returns nil.
	if got, err := stores.LeasedWorktrees(ctx, plainRoot, nil); err != nil || len(got) != 0 {
		t.Fatalf("empty keys: got %v err=%v", got, err)
	}

	// Match by ParentKey and Conversation (mapped via ReplyID).
	got, err := stores.LeasedWorktrees(ctx, plainRoot, []string{leadKey, childKey, convOnlyKey})
	if err != nil {
		t.Fatalf("LeasedWorktrees RAM: %v", err)
	}
	want := []string{wtA, wtB, wtConv}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RAM leased worktrees = %v, want %v", got, want)
	}

	// Match by WorkerKey alone.
	gotWorker, err := stores.LeasedWorktrees(ctx, plainRoot, []string{workerLead})
	if err != nil {
		t.Fatalf("LeasedWorktrees by WorkerKey: %v", err)
	}
	if !reflect.DeepEqual(gotWorker, []string{wtB}) {
		t.Fatalf("WorkerKey lookup = %v, want [%s]", gotWorker, wtB)
	}

	// Out-of-band release (removing lease file) drops stale RAM entry.
	if err := os.Remove(filepath.Join(adminLead, worktreeLeaseFileName)); err != nil {
		t.Fatal(err)
	}
	gotAfterDrop, err := stores.LeasedWorktrees(ctx, plainRoot, []string{leadKey, childKey})
	if err != nil {
		t.Fatalf("LeasedWorktrees after drop: %v", err)
	}
	if !reflect.DeepEqual(gotAfterDrop, []string{wtA}) {
		t.Fatalf("after out-of-band release = %v, want [%s]", gotAfterDrop, wtA)
	}
}

func TestSessionMigrationLeasedWorktreesOnDiskPostRestart(t *testing.T) {
	s, root, base, leadKey := worktreeListServer(t)
	croot := canonicalRootForTest(t, root)
	childKey, err := s.sessions.mintWithPolicyParent(croot, roleDelegate, "", leadKey)
	if err != nil {
		t.Fatal(err)
	}
	otherLeadKey, err := s.sessions.mint(croot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}

	acqLead := acquireForTest(t, s, 1, leadKey, base, "impl/test/mig-alpha")
	acqChild := acquireForTest(t, s, 2, childKey, base, "impl/test/mig-beta")
	_ = acquireForTest(t, s, 3, otherLeadKey, base, "impl/test/mig-gamma")

	// Simulate post-restart: fresh empty in-memory lease registry so only
	// on-disk ws-worktree-lease.json files under the git worktree pool exist.
	stores := NewSessionMigrationStores(SessionMigrationStoresOptions{
		DashboardDir: t.TempDir(),
	})
	stores.leases = newWorktreeLeaseRegistry()

	ctx := context.Background()
	got, err := stores.LeasedWorktrees(ctx, root, []string{leadKey, childKey})
	if err != nil {
		t.Fatalf("LeasedWorktrees on-disk: %v", err)
	}
	want := []string{wstestutil.CanonicalPath(acqLead.Path), wstestutil.CanonicalPath(acqChild.Path)}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("on-disk leased worktrees = %v, want %v", got, want)
	}

	// Matching by WorkerKey on disk alone also resolves the lease.
	gotByWorker, err := stores.LeasedWorktrees(ctx, root, []string{acqLead.WorkerKey})
	if err != nil {
		t.Fatalf("LeasedWorktrees on-disk by WorkerKey: %v", err)
	}
	wantWorker := []string{wstestutil.CanonicalPath(acqLead.Path)}
	if !reflect.DeepEqual(gotByWorker, wantWorker) {
		t.Fatalf("on-disk WorkerKey = %v, want %v", gotByWorker, wantWorker)
	}

	// Deduplicates when both RAM registry and on-disk scan report the same path.
	adminDir := strings.TrimSpace(string(runGitOutput(t, acqLead.Path, "rev-parse", "--absolute-git-dir")))
	stores.leases.track(trackedWorktreeLease{
		Path:         acqLead.Path,
		AdminDir:     adminDir,
		WorkerKey:    acqLead.WorkerKey,
		ParentKey:    leadKey,
		Conversation: wsmailbox.ReplyID(leadKey),
	})
	gotDedup, err := stores.LeasedWorktrees(ctx, root, []string{leadKey})
	if err != nil {
		t.Fatalf("LeasedWorktrees dedup: %v", err)
	}
	if !reflect.DeepEqual(gotDedup, wantWorker) {
		t.Fatalf("dedup RAM+disk = %v, want %v", gotDedup, wantWorker)
	}

	// Releasing acqLead removes its lease on disk and drops it from results.
	if rel := callToolOnce(t, s, 4, "worktree.release", map[string]any{"session_key": leadKey, "path": acqLead.Path}); toolIsError(t, rel) {
		t.Fatalf("release acqLead failed: %s", rel)
	}
	gotAfterRel, err := stores.LeasedWorktrees(ctx, root, []string{leadKey, childKey})
	if err != nil {
		t.Fatalf("LeasedWorktrees after release: %v", err)
	}
	wantAfterRel := []string{wstestutil.CanonicalPath(acqChild.Path)}
	if !reflect.DeepEqual(gotAfterRel, wantAfterRel) {
		t.Fatalf("after release = %v, want %v", gotAfterRel, wantAfterRel)
	}
}

func makeTestMockupFixture(t *testing.T) wswhiteboard.MockupBundle {
	t.Helper()
	mockRoot := t.TempDir()
	mockDir := filepath.Join(mockRoot, "mock")
	if err := os.MkdirAll(mockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mockDir, "index.html"), []byte("<!doctype html><h1>Mockup</h1><script src=\"app.js\"></script>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mockDir, "app.js"), []byte("console.log('ok');"), 0o644); err != nil {
		t.Fatal(err)
	}
	bundle, err := wswhiteboard.CollectMockupBundle(mockRoot, "mock/index.html")
	if err != nil {
		t.Fatalf("CollectMockupBundle: %v", err)
	}
	return bundle
}

func TestSessionMigrationCopyWhiteboardRoundTrip(t *testing.T) {
	dashDir := t.TempDir()
	cacheHome := t.TempDir()
	var logBuf bytes.Buffer
	boards := NewWhiteboardStores(dashDir, &logBuf)
	wstestutil.CloseBeforeTempDir(t, boards.Close)

	stores := NewSessionMigrationStores(SessionMigrationStoresOptions{
		DashboardDir: dashDir,
		Boards:       boards,
		CacheHome:    cacheHome,
		Log:          &logBuf,
	})

	ctx := context.Background()

	// Different lengths exercise meta.json topics[i].log_bytes updates.
	src := wsagent.MigrationSessionRef{ReplyID: "srcreply1", WSKey: "src-ws-key", Root: t.TempDir()}
	dst := wsagent.MigrationSessionRef{ReplyID: "dstreplylong222", WSKey: "dst-ws-key", Root: t.TempDir()}

	// Missing source board directory is a no-op and does not create dst board.
	if err := stores.CopyWhiteboard(ctx, src, dst); err != nil {
		t.Fatalf("CopyWhiteboard missing src: %v", err)
	}
	if _, err := os.Stat(boards.boardDirForReplyID(dst.ReplyID)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing src created dst board dir: err=%v", err)
	}

	// Empty source board directory is also a no-op.
	emptySrc := wsagent.MigrationSessionRef{ReplyID: "emptysrc1", WSKey: "empty-ws-key", Root: t.TempDir()}
	if err := os.MkdirAll(boards.boardDirForReplyID(emptySrc.ReplyID), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := stores.CopyWhiteboard(ctx, emptySrc, dst); err != nil {
		t.Fatalf("CopyWhiteboard empty src: %v", err)
	}
	if _, err := os.Stat(boards.boardDirForReplyID(dst.ReplyID)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("empty src created dst board dir: err=%v", err)
	}

	// Populate src board with topic, item, entry + panel referencing
	// /s/<src>/attachment/x.png, mockup bundle, item hold, and revision receipt.
	bundle := makeTestMockupFixture(t)
	bundle.EntryID = "e3"
	srcDir := boards.boardDirForReplyID(src.ReplyID)
	initial := &wswhiteboard.State{
		Seq:                2,
		EntrySeq:           3,
		PanelCounter:       2,
		MetadataRevision:   7,
		StaleNudgeRevision: "stale-rev-7",
		Items: []wswhiteboard.Item{
			{
				ID:      1,
				Class:   wswhiteboard.ClassPolicy,
				Topic:   "design",
				Status:  wswhiteboard.StatusOpen,
				Title:   "Ship migration?",
				Options: []string{"a) Yes", "b) No"},
				Changed: 1,
			},
		},
		Topics: []wswhiteboard.TopicDoc{
			{
				Name: "design",
				Entries: []wswhiteboard.Entry{
					{
						ID:   "e1",
						Kind: wswhiteboard.EntryAgent,
						Text: "See ![shot](/s/srcreply1/attachment/x.png) and /s/srcreply1/attachment/0123456789abcdef-1.png; keep /s/otherreply/attachment/x.png, prefix/s/srcreply1/attachment/x.png, and /s/srcreply1/attachment/x.png/nested.",
						At:   "2026-12-14T10:00:00Z",
					},
					{
						ID:        "e2",
						Kind:      "panel",
						PanelID:   "p1",
						PanelName: "Spec",
						Text:      "Panel diagram: ![fig](/s/srcreply1/attachment/x.png) vs /s/otherreply/attachment/y.png",
						At:        "2026-12-14T10:01:00Z",
					},
					{
						ID:        "e3",
						Kind:      "panel",
						PanelID:   "p2",
						PanelName: "Interactive Mock",
						Text:      "Mockup snapshot",
						At:        "2026-12-14T10:02:00Z",
						Mockup:    &wswhiteboard.MockupMeta{Root: bundle.RootFile, SHA256: bundle.SHA256},
					},
				},
			},
		},
	}

	// Keep src held open in WhiteboardStores to prove exclusive locking_mode safety.
	if err := boards.useDirectoryQuiet(srcDir, src.Root, src.WSKey, nil, false, func(slot *whiteboardSlot) error {
		b, err := wswhiteboard.CreateBoardDBWithBundles(srcDir, initial, []wswhiteboard.MockupBundle{bundle}, boards.options)
		if err != nil {
			return err
		}
		if _, err := b.SetHold(1, true); err != nil {
			_ = b.Close()
			return err
		}
		slot.board = b
		return nil
	}); err != nil {
		t.Fatalf("seed src board: %v", err)
	}

	if err := stores.CopyWhiteboard(ctx, src, dst); err != nil {
		t.Fatalf("CopyWhiteboard: %v", err)
	}

	// Refuses if dst already has a board.
	if err := stores.CopyWhiteboard(ctx, src, dst); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second CopyWhiteboard err = %v, want os.ErrExist", err)
	}

	// Inspect dst through WhiteboardStores slot machinery.
	dstDir := boards.boardDirForReplyID(dst.ReplyID)
	if err := boards.useDirectoryQuiet(dstDir, dst.Root, dst.WSKey, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			t.Fatal("dst board missing in slot")
		}
		st, _, holds := slot.board.SnapshotWithHolds()
		if len(holds) != 0 {
			t.Fatalf("dst holds = %v, want empty", holds)
		}
		if st.MetadataRevision != 0 || st.StaleNudgeRevision != "" {
			t.Fatalf("dst revision receipts not reset: meta=%d stale=%q", st.MetadataRevision, st.StaleNudgeRevision)
		}
		if len(st.Topics) != 1 || st.Topics[0].Name != "design" {
			t.Fatalf("dst topics = %+v, want 1 topic 'design'", st.Topics)
		}
		entries := st.Topics[0].Entries
		if len(entries) != 3 {
			t.Fatalf("dst entries = %d, want 3", len(entries))
		}
		wantE1 := "See ![shot](/s/dstreplylong222/attachment/x.png) and /s/dstreplylong222/attachment/0123456789abcdef-1.png; keep /s/otherreply/attachment/x.png, prefix/s/srcreply1/attachment/x.png, and /s/srcreply1/attachment/x.png/nested."
		if entries[0].Text != wantE1 {
			t.Fatalf("dst entry e1 text:\n got %q\nwant %q", entries[0].Text, wantE1)
		}
		wantE2 := "Panel diagram: ![fig](/s/dstreplylong222/attachment/x.png) vs /s/otherreply/attachment/y.png"
		if entries[1].Text != wantE2 {
			t.Fatalf("dst panel e2 text:\n got %q\nwant %q", entries[1].Text, wantE2)
		}
		gotBundle, ok, err := slot.board.ReadMockupBundle("e3")
		if err != nil || !ok {
			t.Fatalf("dst mockup bundle: ok=%v err=%v", ok, err)
		}
		if gotBundle.SHA256 != bundle.SHA256 || !bytes.Equal(gotBundle.Zip, bundle.Zip) {
			t.Fatalf("dst mockup bundle mismatch: sha=%q want=%q len=%d wantLen=%d", gotBundle.SHA256, bundle.SHA256, len(gotBundle.Zip), len(bundle.Zip))
		}
		return nil
	}); err != nil {
		t.Fatalf("inspect dst board: %v", err)
	}

	// Verify src remained completely untouched (URLs, hold, revision receipts).
	if err := boards.useDirectoryQuiet(srcDir, src.Root, src.WSKey, nil, false, func(slot *whiteboardSlot) error {
		st, _, holds := slot.board.SnapshotWithHolds()
		if !reflect.DeepEqual(holds, []int{1}) {
			t.Fatalf("src holds altered: %v", holds)
		}
		if st.MetadataRevision != 7 || st.StaleNudgeRevision != "stale-rev-7" {
			t.Fatalf("src revision receipts altered: meta=%d stale=%q", st.MetadataRevision, st.StaleNudgeRevision)
		}
		if !strings.Contains(st.Topics[0].Entries[0].Text, "/s/srcreply1/attachment/x.png") {
			t.Fatalf("src entry altered: %q", st.Topics[0].Entries[0].Text)
		}
		return nil
	}); err != nil {
		t.Fatalf("inspect src board: %v", err)
	}

	// Close WhiteboardStores and directly assert SQLite table counts on dst.
	if err := boards.Close(); err != nil {
		t.Fatalf("close boards: %v", err)
	}
	rawDB, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dstDir, ".board.sqlite")))
	if err != nil {
		t.Fatalf("open dst sqlite: %v", err)
	}
	defer rawDB.Close()

	checkCount := func(table string, want int) {
		t.Helper()
		var n int
		if err := rawDB.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if n != want {
			t.Fatalf("dst SQLite table %s count = %d, want %d", table, n, want)
		}
	}
	checkCount("topics", 1)
	checkCount("entries", 3)
	checkCount("panels", 2)
	checkCount("mockup_bundles", 1)
	checkCount("item_holds", 0)
	checkCount("revision_receipts", 0)
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	// A fresh WhiteboardStores instance opens the copied dst board normally.
	boards2 := NewWhiteboardStores(dashDir, nil)
	wstestutil.CloseBeforeTempDir(t, boards2.Close)
	if err := boards2.useDirectoryQuiet(dstDir, dst.Root, dst.WSKey, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil || len(slot.board.State().Topics) != 1 {
			t.Fatalf("reopened dst board invalid: %+v", slot.board)
		}
		return nil
	}); err != nil {
		t.Fatalf("reopen dst board via fresh WhiteboardStores: %v", err)
	}
}

func TestSessionMigrationCopyAttachments(t *testing.T) {
	dashDir := t.TempDir()
	var logBuf bytes.Buffer
	stores := NewSessionMigrationStores(SessionMigrationStoresOptions{
		DashboardDir: dashDir,
		Log:          &logBuf,
	})

	ctx := context.Background()
	srcReplyID := "srcreply1"
	dstReplyID := "dstreply1"

	// Missing src attachments dir is a no-op.
	if err := stores.CopyAttachments(ctx, srcReplyID, dstReplyID); err != nil {
		t.Fatalf("CopyAttachments missing src: %v", err)
	}
	dstDir := wsinbox.AttachmentsDir(wsinbox.Dir(wsdashboard.SessionDir(dashDir, dstReplyID)))
	if _, err := os.Stat(dstDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing src created dst attachments dir: err=%v", err)
	}

	srcDir := wsinbox.AttachmentsDir(wsinbox.Dir(wsdashboard.SessionDir(dashDir, srcReplyID)))
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	imgBytes := []byte("\x89PNG\r\n\x1a\nfake-png-payload")
	txtBytes := []byte("attached log text\n")
	if err := os.WriteFile(filepath.Join(srcDir, "0123456789abcdef-1.png"), imgBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "0123456789abcdef-2.txt"), txtBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(srcDir, "nested-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "nested-dir", "ignored.txt"), []byte("no"), 0o644); err != nil {
		t.Fatal(err)
	}

	secretPath := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secretPath, []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinkCreated := false
	if err := os.Symlink(secretPath, filepath.Join(srcDir, "evil-link.png")); err == nil {
		symlinkCreated = true
	} else if runtime.GOOS != "windows" {
		t.Fatalf("create test symlink: %v", err)
	}

	if err := stores.CopyAttachments(ctx, srcReplyID, dstReplyID); err != nil {
		t.Fatalf("CopyAttachments: %v", err)
	}

	entries, err := os.ReadDir(dstDir)
	if err != nil {
		t.Fatalf("read dst attachments dir: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	wantNames := []string{"0123456789abcdef-1.png", "0123456789abcdef-2.txt"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("copied attachments = %v, want %v", names, wantNames)
	}

	gotImg, err := os.ReadFile(filepath.Join(dstDir, "0123456789abcdef-1.png"))
	if err != nil || !bytes.Equal(gotImg, imgBytes) {
		t.Fatalf("copied image mismatch: err=%v len=%d", err, len(gotImg))
	}
	gotTxt, err := os.ReadFile(filepath.Join(dstDir, "0123456789abcdef-2.txt"))
	if err != nil || !bytes.Equal(gotTxt, txtBytes) {
		t.Fatalf("copied text mismatch: err=%v len=%d", err, len(gotTxt))
	}

	logged := logBuf.String()
	if !strings.Contains(logged, "nested-dir") {
		t.Fatalf("expected skipped subdir logged, got %q", logged)
	}
	if symlinkCreated && !strings.Contains(logged, "evil-link.png") {
		t.Fatalf("expected skipped symlink logged, got %q", logged)
	}

	// Second copy onto existing dst files fails because of O_EXCL.
	if err := stores.CopyAttachments(ctx, srcReplyID, dstReplyID); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second CopyAttachments err = %v, want fs.ErrExist", err)
	}
}

func TestSessionMigrationCopyAgenda(t *testing.T) {
	f := newBoundMigrationFixture(t)
	stores := f.stores

	srcRoot := wstestutil.CanonicalTempDir(t)
	dstRoot := wstestutil.CanonicalTempDir(t)
	srcKey, err := stores.sessions.mint(srcRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	dstKey, err := stores.sessions.mint(dstRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	emptyKey, err := stores.sessions.mint(srcRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	// Missing source agenda is a no-op on the destination SQLite row.
	if err := stores.CopyAgenda(ctx, emptyKey, dstKey); err != nil {
		t.Fatalf("CopyAgenda missing source agenda: %v", err)
	}
	if row, ok := readMigrationSessionSQL(t, stores.sessions, dstKey); !ok || row.Agenda.Valid {
		t.Fatalf("missing source agenda wrote dst agenda: row=%+v ok=%v", row, ok)
	}

	// Populate agenda and todos in SQLite only; legacy files never exist.
	if err := stores.sessions.setAgenda(srcKey, "focus", json.RawMessage(`{"goal":"move safely","step":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := stores.sessions.setAgenda(srcKey, "notes", json.RawMessage(`["a","b"]`)); err != nil {
		t.Fatal(err)
	}
	setMigrationTodos(t, stores.sessions, srcKey, todoItem{Key: "s1", Title: "Do not copy", Status: todoPending})

	// Prime the shared record cache with a negative agenda entry for dstKey
	// so we verify CopyAgenda updates shared RAM caches coherently.
	if rec, ok := stores.sessions.readState(dstKey, partAgenda); !ok || len(rec.Agenda) != 0 {
		t.Fatalf("precondition dst agenda = %+v ok=%v", rec.Agenda, ok)
	}

	if err := stores.CopyAgenda(ctx, srcKey, dstKey); err != nil {
		t.Fatalf("CopyAgenda: %v", err)
	}

	// Shared cache reader immediately sees the copied agenda.
	dstRec, ok := stores.sessions.readState(dstKey, partAgenda|partTodos)
	if !ok {
		t.Fatal("dst record unreadable after CopyAgenda")
	}
	if dstRec.Root != dstRoot {
		t.Fatalf("dst identity root altered: got %q want %q", dstRec.Root, dstRoot)
	}
	if len(dstRec.Todos) != 0 {
		t.Fatalf("todos must not be copied: got %+v", dstRec.Todos)
	}
	if string(dstRec.Agenda["focus"]) != `{"goal":"move safely","step":1}` || string(dstRec.Agenda["notes"]) != `["a","b"]` {
		t.Fatalf("copied agenda mismatch: %+v", dstRec.Agenda)
	}

	// SQLite row and a fresh store sharing the bound daemon handle agree with
	// the cached reader, while source todos stayed on the source row.
	dstRow, ok := readMigrationSessionSQL(t, stores.sessions, dstKey)
	if !ok {
		t.Fatal("destination row missing")
	}
	if got := dstRow.agenda(t); string(got["focus"]) != `{"goal":"move safely","step":1}` || string(got["notes"]) != `["a","b"]` {
		t.Fatalf("destination SQL agenda mismatch: %+v", got)
	}
	if dstRow.Todos.Valid {
		t.Fatalf("destination SQL todos should stay NULL: %q", dstRow.Todos.String)
	}
	if srcRow, ok := readMigrationSessionSQL(t, stores.sessions, srcKey); !ok || len(srcRow.todos(t)) != 1 || srcRow.todos(t)[0].Key != "s1" {
		t.Fatalf("source todos changed: row=%+v ok=%v", srcRow, ok)
	}
	fresh := newSessionStore()
	fresh.cacheHome = f.cacheRoot
	fresh.records = f.records
	freshRec, ok := fresh.readState(dstKey, partAgenda|partTodos)
	if !ok || string(freshRec.Agenda["focus"]) != `{"goal":"move safely","step":1}` || len(freshRec.Todos) != 0 {
		t.Fatalf("fresh bound read mismatch: ok=%v rec=%+v", ok, freshRec)
	}
}

func TestSessionMigrationTransferMail(t *testing.T) {
	setupMailboxTestEnv(t)
	dashDir := t.TempDir()
	mail := NewLeadMailbox(dashDir)
	stores := NewSessionMigrationStores(SessionMigrationStoresOptions{
		DashboardDir: dashDir,
		Mailbox:      mail,
	})

	ctx := context.Background()
	srcReplyID := "srcmail1"
	dstReplyID := "dstmail2"

	mbStore := mail.server.mailboxPaths().Store()
	p, err := wsmailbox.OpenPersistent(mail.server.mailboxPaths())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })

	// Empty claimed and empty source queue is a no-op (no revision advance, no wake).
	revBeforeEmpty, err := mbStore.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	emptySub := wswake.Mailbox.Subscribe()
	defer emptySub.Close()
	if err := stores.TransferMail(ctx, srcReplyID+":"+dstReplyID, srcReplyID, dstReplyID, nil); err != nil {
		t.Fatalf("TransferMail empty no-op: %v", err)
	}
	revAfterEmpty, err := mbStore.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if revAfterEmpty.State != revBeforeEmpty.State {
		t.Fatalf("empty TransferMail advanced store revision: %+v -> %+v", revBeforeEmpty, revAfterEmpty)
	}
	select {
	case <-emptySub.Hard():
		t.Fatal("empty TransferMail must not wake mailbox")
	default:
	}

	// Seed source queue with two queued envelopes in order.
	queued1 := wsmailbox.Envelope{From: "id:peerone", Content: "queued-first", SentAt: "2026-12-14T11:01:00Z"}
	queued2 := wsmailbox.Envelope{From: "id:peertwo", Content: "queued-second", SentAt: "2026-12-14T11:02:00Z"}
	if err := mbStore.Update("seed", func(tx *wsmailbox.Tx) error {
		if err := tx.Enqueue("", srcReplyID, queued1, nil); err != nil {
			return err
		}
		return tx.Enqueue("", srcReplyID, queued2, nil)
	}); err != nil {
		t.Fatal(err)
	}

	// Prepare two older claimed texts (as LeadMailbox.Drain formatted them).
	claimed := formatMailBatch(leadMailLabel, leadMailRecvTool, "src-key", []wsmailbox.Envelope{
		{From: "id:olderone", Content: "claimed-first", SentAt: "2026-12-14T10:58:00Z"},
		{Label: wsmailbox.SystemLabel, Content: "claimed-second", SentAt: "2026-12-14T10:59:00Z"},
	})

	revBefore, err := mbStore.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	sub := wswake.Mailbox.Subscribe()
	defer sub.Close()

	// Concurrent reader under -race checks that no partial transfer state
	// (e.g. claimed enqueued before source queue cleared) is ever visible.
	stopReader := make(chan struct{})
	var readerWG sync.WaitGroup
	var partialObserved error
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			select {
			case <-stopReader:
				return
			default:
			}
			var srcLen, dstLen, batchLen, receipts int
			if err := mbStore.WithReplyLock(func(rs *wsmailbox.ReplyStore) error {
				srcLen = len(rs.Queues[srcReplyID])
				dstLen = len(rs.Queues[dstReplyID])
				batchLen = len(rs.Queues["_ws_migration_batch:"+srcReplyID+":"+dstReplyID])
				receipts = len(rs.Queues["_ws_migration_receipt:"+srcReplyID+":"+dstReplyID])
				return nil
			}); err != nil {
				continue
			}
			beforeState := srcLen == 2 && dstLen == 0 && batchLen == 0 && receipts == 0
			afterState := srcLen == 0 && dstLen == 0 && batchLen == 4 && receipts == 1
			if !beforeState && !afterState {
				partialObserved = errors.New("observed non-atomic intermediate queue lengths")
				return
			}
		}
	}()

	transferErr := stores.TransferMail(ctx, srcReplyID+":"+dstReplyID, srcReplyID, dstReplyID, claimed)
	close(stopReader)
	readerWG.Wait()
	if transferErr != nil {
		t.Fatalf("TransferMail: %v", transferErr)
	}
	if partialObserved != nil {
		t.Fatal(partialObserved)
	}

	// Wake fired on non-empty transfer.
	wstestutil.WaitSignal(t, "mailbox wake after TransferMail", sub.Hard())

	// Single atomic Store().Update transaction: State revision incremented by 1.
	revAfter, err := mbStore.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if revAfter.State != revBefore.State+1 {
		t.Fatalf("TransferMail State revision delta = %d, want 1 (single tx)", revAfter.State-revBefore.State)
	}

	// A standalone transfer installs its own fence until publication.
	assertMoveFenced(t, mbStore, "", dstReplyID)
	if err := stores.ClearMailReceipt(ctx, srcReplyID+":"+dstReplyID); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "mailbox wake after publication", sub.Hard())
	// Verify source queue is empty and destination queue has claimed FIRST,
	// then queued envelopes, preserving each group's order.
	var srcRemaining, dstQueue []wsmailbox.Envelope
	if err := mbStore.WithReplyLock(func(rs *wsmailbox.ReplyStore) error {
		srcRemaining = append([]wsmailbox.Envelope(nil), rs.Queues[srcReplyID]...)
		dstQueue = append([]wsmailbox.Envelope(nil), rs.Queues[dstReplyID]...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(srcRemaining) != 0 {
		t.Fatalf("source queue not empty after TransferMail: %+v", srcRemaining)
	}
	if len(dstQueue) != 4 {
		t.Fatalf("dst queue len = %d, want 4: %+v", len(dstQueue), dstQueue)
	}
	wantContents := []string{"claimed-first", "claimed-second", "queued-first", "queued-second"}
	for i, want := range wantContents {
		if dstQueue[i].Content != want {
			t.Fatalf("dstQueue[%d].Content = %q, want %q (all=%+v)", i, dstQueue[i].Content, want, dstQueue)
		}
	}
	if dstQueue[0].From != "id:olderone" || dstQueue[0].SentAt != "2026-12-14T10:58:00Z" {
		t.Fatalf("claimed[0] metadata mismatch: %+v", dstQueue[0])
	}
	if dstQueue[1].Label != wsmailbox.SystemLabel || dstQueue[1].From != "" {
		t.Fatalf("claimed[1] metadata mismatch: %+v", dstQueue[1])
	}
	if dstQueue[2].From != "id:peerone" || dstQueue[3].From != "id:peertwo" {
		t.Fatalf("queued envelope metadata mismatch: %+v %+v", dstQueue[2], dstQueue[3])
	}
}

func TestSessionMigrationDiscardDestination(t *testing.T) {
	f := newBoundMigrationFixture(t)
	stores, boards := f.stores, f.boards
	ctx := context.Background()

	srcRoot := wstestutil.CanonicalTempDir(t)
	dstRoot := wstestutil.CanonicalTempDir(t)
	srcKey, err := stores.sessions.mint(srcRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	dstKey, err := stores.sessions.mint(dstRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	src := wsagent.MigrationSessionRef{ReplyID: wsmailbox.ReplyID(srcKey), WSKey: srcKey, Root: srcRoot}
	dst := wsagent.MigrationSessionRef{ReplyID: wsmailbox.ReplyID(dstKey), WSKey: dstKey, Root: dstRoot}

	// Seed source board, attachment, agenda and todo.
	srcBoardDir := boards.boardDirForReplyID(src.ReplyID)
	if err := boards.useDirectoryQuiet(srcBoardDir, src.Root, src.WSKey, nil, false, func(slot *whiteboardSlot) error {
		b, err := wswhiteboard.CreateBoardDB(srcBoardDir, &wswhiteboard.State{
			Seq:      1,
			EntrySeq: 1,
			Topics:   []wswhiteboard.TopicDoc{{Name: "keep", Entries: []wswhiteboard.Entry{{ID: "e1", Kind: wswhiteboard.EntryAgent, Text: "src stays", At: "2026-12-14T12:00:00Z"}}}},
		}, boards.options)
		if err != nil {
			return err
		}
		slot.board = b
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	srcAttDir := stores.attachmentsDir(src.ReplyID)
	if err := os.MkdirAll(srcAttDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcAttDir, "0123456789abcdef-1.png"), []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := stores.sessions.setAgenda(src.WSKey, "plan", json.RawMessage(`"keep-src"`)); err != nil {
		t.Fatal(err)
	}
	setMigrationTodos(t, stores.sessions, src.WSKey, todoItem{Key: "src", Title: "Src own todo", Status: todoPending})
	// Give dst its own todo so DiscardDestination removes only the copied
	// agenda while preserving identity, todos and summary freshness.
	setMigrationTodos(t, stores.sessions, dst.WSKey, todoItem{Key: "own", Title: "Dst own todo", Status: todoPending})
	f.keys.PrimeCompactionSummaryState(src.WSKey)
	f.keys.PrimeCompactionSummaryState(dst.WSKey)

	if err := stores.CopyWhiteboard(ctx, src, dst); err != nil {
		t.Fatalf("CopyWhiteboard: %v", err)
	}
	if err := stores.CopyAttachments(ctx, src.ReplyID, dst.ReplyID); err != nil {
		t.Fatalf("CopyAttachments: %v", err)
	}
	if err := stores.CopyAgenda(ctx, src.WSKey, dst.WSKey); err != nil {
		t.Fatalf("CopyAgenda: %v", err)
	}
	if got := f.keys.CompactionSummaryState(dst.WSKey); !strings.Contains(got, `"keep-src"`) || !strings.Contains(got, "Dst own todo") {
		t.Fatalf("destination summary before discard = %s", got)
	}

	dstBoardDir := boards.boardDirForReplyID(dst.ReplyID)
	if !boards.holdsDir(dstBoardDir) {
		t.Fatal("precondition: expected dst board slot to be held after CopyWhiteboard")
	}

	// Discard destination copies.
	if err := stores.DiscardDestination(ctx, dst); err != nil {
		t.Fatalf("DiscardDestination: %v", err)
	}

	// Destination slot evicted and copies removed.
	if boards.holdsDir(dstBoardDir) {
		t.Fatal("dst board slot still held after DiscardDestination")
	}
	if _, err := os.Stat(dstBoardDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dst board dir still exists: err=%v", err)
	}
	if _, err := os.Stat(stores.attachmentsDir(dst.ReplyID)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dst attachments dir still exists: err=%v", err)
	}
	dstRow, ok := readMigrationSessionSQL(t, stores.sessions, dst.WSKey)
	if !ok {
		t.Fatal("dst session row missing after discard")
	}
	if dstRow.Agenda.Valid || len(dstRow.agenda(t)) != 0 {
		t.Fatalf("dst SQL agenda not cleared: %q", dstRow.Agenda.String)
	}
	if todos := dstRow.todos(t); len(todos) != 1 || todos[0].Key != "own" {
		t.Fatalf("dst SQL todos changed: %+v", todos)
	}
	if dstRow.Root != dstRoot || dstRow.Scope != string(roleLead) {
		t.Fatalf("dst identity changed: %+v", dstRow)
	}
	// Shared cache sees empty agenda for dst while identity and todos survive.
	dstRec, ok := stores.sessions.readState(dst.WSKey, partAgenda|partTodos)
	if !ok || len(dstRec.Agenda) != 0 || len(dstRec.Todos) != 1 {
		t.Fatalf("dst session state after discard: ok=%v agenda=%+v todos=%+v", ok, dstRec.Agenda, dstRec.Todos)
	}
	if got := f.keys.CompactionSummaryState(dst.WSKey); strings.Contains(got, `"keep-src"`) || !strings.Contains(got, "Dst own todo") {
		t.Fatalf("destination summary after discard = %s", got)
	}

	// Source board, attachments, agenda, todo and summary are untouched.
	if err := boards.useDirectoryQuiet(srcBoardDir, src.Root, src.WSKey, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil || len(slot.board.State().Topics) != 1 {
			t.Fatalf("src board damaged: %+v", slot.board)
		}
		return nil
	}); err != nil {
		t.Fatalf("src board check: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(srcAttDir, "0123456789abcdef-1.png")); err != nil || string(data) != "img" {
		t.Fatalf("src attachment damaged: data=%q err=%v", data, err)
	}
	srcRow, ok := readMigrationSessionSQL(t, stores.sessions, src.WSKey)
	if !ok {
		t.Fatal("src session row missing")
	}
	if got := srcRow.agenda(t); string(got["plan"]) != `"keep-src"` {
		t.Fatalf("src SQL agenda damaged: %+v", got)
	}
	if todos := srcRow.todos(t); len(todos) != 1 || todos[0].Key != "src" {
		t.Fatalf("src SQL todos damaged: %+v", todos)
	}
	if got := f.keys.CompactionSummaryState(src.WSKey); !strings.Contains(got, `"keep-src"`) || !strings.Contains(got, "Src own todo") {
		t.Fatalf("source summary damaged: %s", got)
	}

	// Idempotent second call succeeds.
	if err := stores.DiscardDestination(ctx, dst); err != nil {
		t.Fatalf("second DiscardDestination: %v", err)
	}
}

// TestSessionMigrationTransferMailMovesOwnedNamedInboxAhead pins that a Move's
// mail transfer also drains the named inboxes whose presence owner is the
// source, leaves other owners' named queues alone, and puts all moved mail
// ahead of mail already redirected to the destination; a repeat sweep finds
// nothing left.
func TestSessionMigrationTransferMailMovesOwnedNamedInboxAhead(t *testing.T) {
	setupMailboxTestEnv(t)
	dashDir := t.TempDir()
	mail := NewLeadMailbox(dashDir)
	stores := NewSessionMigrationStores(SessionMigrationStoresOptions{
		DashboardDir: dashDir,
		Mailbox:      mail,
	})
	ctx := context.Background()

	paths := mail.server.mailboxPaths()
	mbStore := paths.Store()
	p, err := wsmailbox.OpenPersistent(paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })

	srcKey, otherKey := "src-named-owner-key", "other-named-owner-key"
	srcReplyID := wsmailbox.ReplyID(srcKey)
	dstReplyID := "dstnamed2"
	namedPath, err := paths.Machine()
	if err != nil {
		t.Fatal(err)
	}

	queued := wsmailbox.Envelope{From: "id:peerone", Content: "queued-first", SentAt: "2026-12-14T11:01:00Z"}
	named1 := wsmailbox.Envelope{From: "id:peertwo", Content: "named-first", SentAt: "2026-12-14T11:02:00Z"}
	named2 := wsmailbox.Envelope{From: "id:peerthree", Content: "named-second", SentAt: "2026-12-14T11:03:00Z"}
	foreign := wsmailbox.Envelope{From: "id:peerfour", Content: "other-owner", SentAt: "2026-12-14T11:04:00Z"}
	early := wsmailbox.Envelope{From: "id:peerfive", Content: "redirected-early", SentAt: "2026-12-14T11:05:00Z"}
	if err := mbStore.Update("seed", func(tx *wsmailbox.Tx) error {
		store, err := tx.Named(namedPath)
		if err != nil {
			return err
		}
		if store.Presence == nil {
			store.Presence = map[string]wsmailbox.Presence{}
		}
		store.Presence["srcname"] = wsmailbox.Presence{Name: "srcname", Scope: wsmailbox.ScopeMachine, Owner: srcKey, LastSeen: "2026-12-14T11:00:00Z"}
		store.Presence["othername"] = wsmailbox.Presence{Name: "othername", Scope: wsmailbox.ScopeMachine, Owner: otherKey, LastSeen: "2026-12-14T11:00:00Z"}
		for _, step := range []struct {
			path, name string
			env        wsmailbox.Envelope
		}{
			{namedPath, "srcname", named1},
			{namedPath, "srcname", named2},
			{namedPath, "othername", foreign},
			{"", srcReplyID, queued},
			{"", dstReplyID, early},
		} {
			if err := tx.Enqueue(step.path, step.name, step.env, nil); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	claimed := formatMailBatch(leadMailLabel, leadMailRecvTool, srcKey, []wsmailbox.Envelope{
		{From: "id:olderone", Content: "claimed-first", SentAt: "2026-12-14T10:58:00Z"},
	})
	if err := stores.TransferMail(ctx, srcReplyID+":"+dstReplyID, srcReplyID, dstReplyID, claimed); err != nil {
		t.Fatalf("TransferMail: %v", err)
	}

	// The post-close sweep repeats the transfer: nothing is left to move.
	revBefore, err := mbStore.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.TransferMail(ctx, srcReplyID+":"+dstReplyID, srcReplyID, dstReplyID, nil); err != nil {
		t.Fatalf("sweep TransferMail: %v", err)
	}
	revAfter, err := mbStore.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if revAfter.State != revBefore.State {
		t.Fatalf("empty sweep advanced store revision: %+v -> %+v", revBefore, revAfter)
	}
	assertMoveFenced(t, mbStore, "", dstReplyID)
	if err := stores.ClearMailReceipt(ctx, srcReplyID+":"+dstReplyID); err != nil {
		t.Fatal(err)
	}

	readQueues := func() (dst, src []wsmailbox.Envelope, named wsmailbox.StoreFile) {
		t.Helper()
		if err := mbStore.WithReplyLock(func(rs *wsmailbox.ReplyStore) error {
			dst = append([]wsmailbox.Envelope(nil), rs.Queues[dstReplyID]...)
			src = append([]wsmailbox.Envelope(nil), rs.Queues[srcReplyID]...)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		named, err := mbStore.Load(namedPath)
		if err != nil {
			t.Fatal(err)
		}
		return dst, src, named
	}
	dst, src, named := readQueues()
	if len(src) != 0 {
		t.Fatalf("source reply queue not empty: %+v", src)
	}
	if q := named.Queues["srcname"]; len(q) != 0 {
		t.Fatalf("owned named queue not drained: %+v", q)
	}
	if q := named.Queues["othername"]; len(q) != 1 || q[0].Content != "other-owner" {
		t.Fatalf("other owner's named queue = %+v, want untouched", q)
	}
	want := []string{"claimed-first", "queued-first", "named-first", "named-second", "redirected-early"}
	if len(dst) != len(want) {
		t.Fatalf("dst queue len = %d, want %d: %+v", len(dst), len(want), dst)
	}
	for i, c := range want {
		if dst[i].Content != c {
			t.Fatalf("dst[%d].Content = %q, want %q (all=%+v)", i, dst[i].Content, c, dst)
		}
	}
	if dst[2].From != "id:peertwo" || dst[3].SentAt != named2.SentAt {
		t.Fatalf("named envelope metadata mismatch: %+v %+v", dst[2], dst[3])
	}
}

// TestSessionMigrationRewriteWhiteboardArchiveRefusesOversize pins the inflated
// size bound on a migrated whiteboard archive, for a member copied unchanged
// and for one the rewrite reads whole, and that an archive within the bound
// streams through with meta.json present.
func TestSessionMigrationRewriteWhiteboardArchiveRefusesOversize(t *testing.T) {
	const limit = 1024
	big := bytes.Repeat([]byte("x"), 4*limit)
	buildZip := func(t *testing.T, members map[string][]byte) []byte {
		t.Helper()
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		names := make([]string, 0, len(members))
		for name := range members {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(members[name]); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	meta := []byte(`{"topics":[]}` + "\n")

	for _, tc := range []struct {
		name    string
		members map[string][]byte
	}{
		{"copied mockup bundle", map[string][]byte{"meta.json": meta, "_mockups/m1.zip": big}},
		{"rewritten topic log", map[string][]byte{"meta.json": meta, "t1/log.jsonl": big}},
		{"total across members", map[string][]byte{"meta.json": meta, "_mockups/a.zip": big[:limit/2], "_mockups/b.zip": big[:limit/2]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := rewriteWhiteboardArchive(&out, buildZip(t, tc.members), "srcreply1", "dstreply2", limit)
			if !errors.Is(err, errWhiteboardArchiveTooLarge) {
				t.Fatalf("rewrite err = %v, want errWhiteboardArchiveTooLarge", err)
			}
		})
	}

	var out bytes.Buffer
	archive := buildZip(t, map[string][]byte{"meta.json": meta, "_mockups/m1.zip": big[:limit/2]})
	if err := rewriteWhiteboardArchive(&out, archive, "srcreply1", "dstreply2", limit); err != nil {
		t.Fatalf("rewrite within limit: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range zr.File {
		got[f.Name] = true
	}
	if !got["meta.json"] || !got["_mockups/m1.zip"] || len(got) != 2 {
		t.Fatalf("rewritten members = %v, want meta.json and _mockups/m1.zip", got)
	}
}

func TestSessionMigrationLeasedWorktreesUncertain(t *testing.T) {
	for _, ram := range []bool{false, true} {
		for _, fault := range []string{"malformed", "missing-owner", "read", "denied", "admin"} {
			t.Run(fmt.Sprintf("ram=%v/%s", ram, fault), func(t *testing.T) {
				s, root, base, key := worktreeListServer(t)
				acq := acquireForTest(t, s, 1, key, base, "impl/test/uncertain")
				admin := strings.TrimSpace(string(runGitOutput(t, acq.Path, "rev-parse", "--absolute-git-dir")))
				stores := NewSessionMigrationStores(SessionMigrationStoresOptions{DashboardDir: t.TempDir()})
				stores.leases = newWorktreeLeaseRegistry()
				if ram {
					trackedAdmin := admin

					stores.leases.track(trackedWorktreeLease{Path: acq.Path, AdminDir: trackedAdmin, WorkerKey: acq.WorkerKey, ParentKey: key})
					if fault == "admin" {
						stores.leases.mu.Lock()
						l := stores.leases.byPath[registryPathKey(acq.Path)]
						l.AdminDir = ""
						stores.leases.byPath[registryPathKey(acq.Path)] = l
						stores.leases.mu.Unlock()
					}
				}
				file := filepath.Join(admin, worktreeLeaseFileName)
				switch fault {
				case "malformed", "missing-owner":
					data := []byte("{")
					if fault == "missing-owner" {
						data = []byte("{}")
					}
					if err := os.WriteFile(file, data, 0o644); err != nil {
						t.Fatal(err)
					}
				case "denied":
					previous := readTrackedWorktreeFile
					readTrackedWorktreeFile = func(path string) ([]byte, error) {
						if path == file {
							return nil, &os.PathError{Op: "read", Path: path, Err: fs.ErrPermission}
						}
						return previous(path)
					}
					t.Cleanup(func() { readTrackedWorktreeFile = previous })
				case "read":
					if err := os.Remove(file); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(file, 0o755); err != nil {
						t.Fatal(err)
					}
				case "admin":
					if !ram {
						marker := filepath.Join(acq.Path, ".git")
						f, err := os.OpenFile(marker, os.O_WRONLY|os.O_TRUNC, 0)
						if err != nil {
							t.Fatal(err)
						}
						_, err = f.Write([]byte("broken"))
						closeErr := f.Close()
						if err != nil {
							t.Fatal(err)
						}
						if closeErr != nil {
							t.Fatal(closeErr)
						}
					}
				}
				_, err := stores.LeasedWorktrees(context.Background(), root, []string{key})
				var uncertain *wsagent.MigrationLeaseUncertainError
				if !errors.As(err, &uncertain) {
					t.Fatalf("error = %v, want uncertainty", err)
				}
				if ram && len(stores.leases.owned(key)) != 1 {
					t.Fatal("uncertain lease evicted")
				}
			})
		}
	}
}
