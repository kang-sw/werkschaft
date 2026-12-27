package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Model the v0.55.8 external lead read at runner_startup.go:180-202,
// 255-263,300-315 and record.go:482-491. Read only the pinned fields so
// the current runner's interpretation of clone_incomplete cannot leak in.
func legacyCloneLead(t *testing.T, meta *wsmeta.Store, id string) wsmeta.AgentRecord {
	t.Helper()
	snap, err := meta.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	row, ok := snap.Records[id]
	var rec struct {
		ID      string `json:"reply_id"`
		Key     string `json:"ws_session_key"`
		Root    string `json:"root"`
		Lead    bool   `json:"lead"`
		Backend string `json:"backend"`
		Closed  string `json:"closed_at"`
		Handoff string `json:"handed_off_at"`
	}
	if !ok || json.Unmarshal(row.JSON, &rec) != nil || rec.ID != id || rec.Key == "" || rec.Root == "" || !rec.Lead || rec.Backend != "claude" || rec.Closed != "" || rec.Handoff != "" {
		t.Fatalf("v0.55.8 cannot start lead %q: %s", id, row.JSON)
	}
	return row
}

type cloneStoreProbe struct {
	*SessionMigrationStores
	meta      *wsmeta.Store
	installed bool
}

func (s *cloneStoreProbe) PublishCloneStores(ctx context.Context, dst wsagent.MigrationSessionRef) error {
	if wsagent.CloneStageFromContext(ctx) == nil {
		return errors.New("no clone stage")
	}
	paths := []string{s.boards.boardDirForReplyID(dst.ReplyID), s.attachmentsDir(dst.ReplyID)}
	for _, path := range paths {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("premature final path %q: %v", path, err)
		}
	}
	unpublished := func() error {
		snap, err := s.meta.Load(ctx)
		if err != nil {
			return err
		}
		if _, ok := snap.Records[dst.ReplyID]; ok {
			return errors.New("v0.55.8 can discover lead before stores commit")
		}
		if _, found, err := s.meta.DurableAgentRecord(ctx, dst.ReplyID); err != nil || found {
			return fmt.Errorf("private row during publication: found=%v err=%v", found, err)
		}
		return nil
	}
	row, found, err := loadMigrationSessionSQL(s.sessions, dst.WSKey)
	if err != nil {
		return err
	}
	if !found || row.Root != dst.Root || row.Scope != string(roleLead) || row.Parent != "" || row.CompanionRole != "" {
		return fmt.Errorf("invalid staged destination identity: found=%v row=%+v", found, row)
	}
	if row.agendaNonEmpty() {
		return fmt.Errorf("premature final agenda: %q", row.Agenda.String)
	}
	if err := unpublished(); err != nil {
		return err
	}
	if err := s.SessionMigrationStores.PublishCloneStores(ctx, dst); err != nil {
		return err
	}
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			return err
		}
	}
	row, found, err = loadMigrationSessionSQL(s.sessions, dst.WSKey)
	if err != nil || !found || !row.agendaNonEmpty() {
		return fmt.Errorf("published agenda missing: found=%v row=%+v err=%v", found, row, err)
	}
	s.installed = true
	return unpublished()
}

// Model R1's open, marked row and the v0.55.8 inbox send and subsequent
// flush (runner_operations.go:311-353, record.go:344-403). Keep unknown
// members in the wire object independently of today's Record codec.
func rewriteHistoricalClone(t *testing.T, meta *wsmeta.Store, id, inbox string) []byte {
	t.Helper()
	ctx := context.Background()
	if err := meta.PatchRecord(ctx, id, map[string]json.RawMessage{
		"clone_incomplete":   json.RawMessage("true"),
		"future_clone_state": json.RawMessage(`{"notes":["keep",7]}`),
	}); err != nil {
		t.Fatal(err)
	}
	row := legacyCloneLead(t, meta, id)
	var members map[string]json.RawMessage
	if err := json.Unmarshal(row.JSON, &members); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{"downgrade input"}, User: true}, now); err != nil {
		t.Fatal(err)
	}
	members["sends"] = json.RawMessage("1")
	members["last_active_at"] = json.RawMessage(fmt.Sprintf("%q", now.Format(time.RFC3339)))
	raw, err := json.Marshal(members)
	if err != nil {
		t.Fatal(err)
	}
	if err := meta.PutRecord(ctx, id, row.SessionGen, raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSessionMigrationCloneLegacyRoundTrip(t *testing.T) {
	ctx := context.Background()
	setupMailboxTestEnv(t)
	dir := t.TempDir()
	cacheRoot, _ := lineageCacheHome(t)
	records := boundLineageRecords(t, cacheRoot)
	stores := NewSessionMigrationStores(SessionMigrationStoresOptions{
		DashboardDir:   dir,
		CacheHome:      cacheRoot,
		SessionRecords: records,
	})
	mail := NewLeadMailbox(dir)
	t.Cleanup(mail.server.Close)
	stores.mailbox = mail
	root, target := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	initGit(t, root)
	initGit(t, target)
	meta := moveTestMeta(t, dir, wsmeta.Options{})
	openBoards := func() {
		stores.boards = NewWhiteboardStores(dir, io.Discard)
		wstestutil.CloseBeforeTempDir(t, stores.boards.Close)
	}
	openBoards()
	keys := NewAgentKeyStore()
	keys.store.records = records
	keys.store.cacheHome = cacheRoot
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend = &lifecycleBackend{}
	start := func(migration wsagent.SessionMigrationStores) *wsagent.Runner {
		t.Helper()
		snap, err := meta.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		r := wsagent.NewRunner(wsagent.Options{Dir: dir, Keys: keys, LeadKeys: keys, Holders: lifecycleHolders{}, SessionMigration: migration,
			Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg}})
		r.SetMeta(meta, snap)
		r.Start(nil)
		t.Cleanup(r.Close)
		return r
	}
	probe := &cloneStoreProbe{SessionMigrationStores: stores, meta: meta}
	r := start(probe)
	src, err := r.CreateLead(wsagent.BackendClaude, root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	source, ok := keys.LeadSession(root, src.ID)
	if !ok {
		t.Fatal("missing source key")
	}
	const file = "0123456789abcdef-1.png"
	attachment := func(id string) string { return filepath.Join(stores.attachmentsDir(id), file) }
	link := func(id string) string { return "/s/" + id + "/attachment/" + file }
	if err := os.MkdirAll(stores.attachmentsDir(src.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attachment(src.ID), []byte("source image"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := stores.sessions.setAgenda(source.Key, "plan", json.RawMessage(`"source plan"`)); err != nil {
		t.Fatal(err)
	}
	sourceLedger := fillPrepareLedger(t, stores.sessions, source.Key)
	boardDir := stores.boards.boardDirForReplyID(src.ID)
	if err := stores.boards.useDirectoryQuiet(boardDir, root, source.Key, nil, false, func(slot *whiteboardSlot) error {
		b, err := wswhiteboard.CreateBoardDB(boardDir, &wswhiteboard.State{Seq: 1, EntrySeq: 1, Topics: []wswhiteboard.TopicDoc{
			{Name: "design", Entries: []wswhiteboard.Entry{{ID: "e1", Kind: wswhiteboard.EntryAgent, Text: link(src.ID), At: "2026-12-14T12:00:00Z"}}},
		}}, stores.boards.options)
		slot.board = b
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res, err := r.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{SourceReplyID: src.ID, Mode: wsdashboard.MigrationClone, TargetRoot: target})
	if err != nil || !probe.installed {
		t.Fatalf("clone: %+v err=%v", res, err)
	}
	id := res.ReplyID
	dst, ok := keys.LeadSession(target, id)
	if !ok || dst.Key == source.Key {
		t.Fatal("missing independent destination key")
	}
	checkCopies := func(id, root, key, plan, image string, extra ...string) {
		t.Helper()
		if got, ok := stores.sessions.readState(key, partAgenda); !ok || string(got.Agenda["plan"]) != plan {
			t.Fatalf("agenda %s: %+v", id, got)
		}
		if raw, err := os.ReadFile(attachment(id)); err != nil || string(raw) != image {
			t.Fatalf("attachment %s: %q %v", id, raw, err)
		}
		if err := stores.boards.useDirectoryQuiet(stores.boards.boardDirForReplyID(id), root, key, nil, false, func(slot *whiteboardSlot) error {
			if slot.board == nil {
				return errors.New("missing board")
			}
			entries, err := slot.board.TopicEntries("design")
			var texts []string
			for _, entry := range entries {
				texts = append(texts, entry.Text)
			}
			if err != nil || !slices.Equal(texts, append([]string{link(id)}, extra...)) {
				return fmt.Errorf("board %s: %+v err=%v", id, entries, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if ledger, found, err := stores.sessions.loadPrepareLedger(dst.Key); found || err != nil {
		t.Fatalf("clone inherited the prepare ledger: %+v err=%v", ledger, err)
	}
	assertPrepareLedgerKept(t, mustPrepareLedger(t, stores.sessions, source.Key), sourceLedger)
	checkCopies(id, target, dst.Key, `"source plan"`, "source image")
	r.Close()
	row := legacyCloneLead(t, meta, id)
	var rec wsagent.Record
	if err := json.Unmarshal(row.JSON, &rec); err != nil || rec.CloneIncomplete || rec.MigrationNotice == nil || rec.PendingCompaction == nil {
		t.Fatalf("completed clone missing committed restore: %s err=%v", row.JSON, err)
	}
	r = start(stores)
	if _, err := r.Get(id); err != nil {
		t.Fatalf("completed clone not admitted: %v", err)
	}
	r.Close()

	session := wsdashboard.SessionDir(dir, id)
	inbox := wsinbox.Dir(session)
	want := rewriteHistoricalClone(t, meta, id, inbox)
	if err := stores.sessions.setAgenda(dst.Key, "plan", json.RawMessage(`"edited plan"`)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attachment(id), []byte("edited image"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(session, "notes"), []byte("private notes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := stores.boards.useDirectoryQuiet(stores.boards.boardDirForReplyID(id), target, dst.Key, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return errors.New("missing cloned board")
		}
		return slot.board.Update(func(state *wswhiteboard.State) error {
			state.EntrySeq++
			state.Topics[0].Entries = append(state.Topics[0].Entries, wswhiteboard.Entry{ID: "e2", Kind: wswhiteboard.EntryAgent, Text: "downgrade note", At: "2026-12-15T12:00:00Z"})
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if err := stores.boards.Close(); err != nil {
		t.Fatal(err)
	}
	openBoards()
	for _, consumed := range []bool{false, true} {
		if consumed {
			if drained, err := wsinbox.Drain(inbox); err != nil || len(drained) != 1 {
				t.Fatalf("legacy drain: %+v %v", drained, err)
			}
		}
		r = start(stores)
		if _, err := r.Get(id); err == nil {
			t.Fatal("historical marked clone admitted")
		}
		if _, err := r.Send(id, "new input"); err == nil {
			t.Fatal("historical clone accepted input")
		}
		r.Close()
		row := legacyCloneLead(t, meta, id)
		if !bytes.Equal(row.JSON, want) || !bytes.Contains(row.JSON, []byte(`"clone_incomplete":true`)) || !bytes.Contains(row.JSON, []byte(`"future_clone_state":{"notes":["keep",7]}`)) {
			t.Fatalf("legacy rewrite changed: %s want %s", row.JSON, want)
		}
		read := wsinbox.Held
		if consumed {
			read = wsinbox.Drained
		}
		if items, err := read(inbox); err != nil || len(items) != 1 || !items[0].Entry.User || !slices.Equal(items[0].Entry.Parts, []string{"downgrade input"}) {
			t.Fatalf("consumed=%t input=%+v err=%v", consumed, items, err)
		}
		if raw, err := os.ReadFile(filepath.Join(session, "notes")); err != nil || string(raw) != "private notes" {
			t.Fatalf("session notes: %q %v", raw, err)
		}
		checkCopies(id, target, dst.Key, `"edited plan"`, "edited image", "downgrade note")
		checkCopies(src.ID, root, source.Key, `"source plan"`, "source image")
	}
}

// cloneBoundaryStores lets a test mutate source stores after each staged copy
// export or inject a copy failure with the real MCP migration stores beneath.
type cloneBoundaryStores struct {
	*SessionMigrationStores
	afterAgenda      func()
	afterWhiteboard  func()
	afterAttachments func()
	failAfter        string
}

func (s *cloneBoundaryStores) CopyAgenda(ctx context.Context, srcKey, dstKey string) error {
	if err := s.SessionMigrationStores.CopyAgenda(ctx, srcKey, dstKey); err != nil {
		return err
	}
	if s.afterAgenda != nil {
		s.afterAgenda()
	}
	if s.failAfter == "agenda" {
		return errors.New("injected clone agenda copy failure")
	}
	return nil
}

func (s *cloneBoundaryStores) CopyWhiteboard(ctx context.Context, src, dst wsagent.MigrationSessionRef) error {
	if err := s.SessionMigrationStores.CopyWhiteboard(ctx, src, dst); err != nil {
		return err
	}
	if s.afterWhiteboard != nil {
		s.afterWhiteboard()
	}
	if s.failAfter == "whiteboard" {
		return errors.New("injected clone whiteboard copy failure")
	}
	return nil
}

func (s *cloneBoundaryStores) CopyAttachments(ctx context.Context, srcReplyID, dstReplyID string) error {
	if err := s.SessionMigrationStores.CopyAttachments(ctx, srcReplyID, dstReplyID); err != nil {
		return err
	}
	if s.afterAttachments != nil {
		s.afterAttachments()
	}
	if s.failAfter == "attachments" {
		return errors.New("injected clone attachment copy failure")
	}
	return nil
}

type cloneBoundaryFixture struct {
	stores        *SessionMigrationStores
	meta          *wsmeta.Store
	dir           string
	root, target  string
	srcID, srcKey string
	runner        *wsagent.Runner
	hook          *cloneBoundaryStores
	attachment    string
	link          string
	unrelatedReg  string
}

func newCloneBoundaryFixture(t *testing.T, failAfter string) *cloneBoundaryFixture {
	t.Helper()
	ctx := context.Background()
	setupMailboxTestEnv(t)
	bound := newBoundMigrationFixture(t)
	stores, dir := bound.stores, bound.dashDir
	mail := NewLeadMailbox(dir)
	t.Cleanup(mail.server.Close)
	stores.mailbox = mail
	root, target := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	initGit(t, root)
	initGit(t, target)
	meta := moveTestMeta(t, dir, wsmeta.Options{})
	keys := bound.keys
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend = &lifecycleBackend{}
	hook := &cloneBoundaryStores{SessionMigrationStores: stores, failAfter: failAfter}
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := wsagent.NewRunner(wsagent.Options{
		Dir: dir, Keys: keys, LeadKeys: keys, Holders: lifecycleHolders{},
		SessionMigration: hook, Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
	})
	r.SetMeta(meta, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	src, err := r.CreateLead(wsagent.BackendClaude, root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	source, ok := keys.LeadSession(root, src.ID)
	if !ok {
		t.Fatal("missing source key")
	}
	const file = "0123456789abcdef-1.png"
	attachment := filepath.Join(stores.attachmentsDir(src.ID), file)
	link := "/s/" + src.ID + "/attachment/" + file
	if err := os.MkdirAll(stores.attachmentsDir(src.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attachment, []byte("source image"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := stores.sessions.setAgenda(source.Key, "plan", json.RawMessage(`"source plan"`)); err != nil {
		t.Fatal(err)
	}
	boardDir := stores.boards.boardDirForReplyID(src.ID)
	if err := stores.boards.useDirectoryQuiet(boardDir, root, source.Key, nil, false, func(slot *whiteboardSlot) error {
		b, err := wswhiteboard.CreateBoardDB(boardDir, &wswhiteboard.State{Seq: 1, EntrySeq: 1, Topics: []wswhiteboard.TopicDoc{
			{Name: "design", Entries: []wswhiteboard.Entry{{ID: "e1", Kind: wswhiteboard.EntryAgent, Text: link, At: "2026-12-14T12:00:00Z"}}},
		}}, stores.boards.options)
		slot.board = b
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sourceReg := filepath.Join(wsdashboard.SessionDir(dir, src.ID), "registration.json")
	wstestutil.Wait(t, "source registration", func() (bool, string) {
		if _, err := os.Stat(sourceReg); err != nil {
			return false, err.Error()
		}
		return true, "present"
	})
	unrelatedDir := wsdashboard.SessionDir(dir, "unrelatedreg")
	if err := os.MkdirAll(unrelatedDir, 0700); err != nil {
		t.Fatal(err)
	}
	unrelatedReg := filepath.Join(unrelatedDir, "registration.json")
	if err := os.WriteFile(unrelatedReg, []byte(`{"schema_version":1,"reply_id":"unrelatedreg","project":"/other","future_registration":"keep"}`), 0600); err != nil {
		t.Fatal(err)
	}
	return &cloneBoundaryFixture{
		stores: stores, meta: meta, dir: dir, root: root, target: target,
		srcID: src.ID, srcKey: source.Key, runner: r, hook: hook,
		attachment: attachment, link: link, unrelatedReg: unrelatedReg,
	}
}

func readCloneRegistration(t *testing.T, dir, id string) wsdashboard.Registration {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(dir, id), "registration.json"))
	if err != nil {
		t.Fatalf("read registration %s: %v", id, err)
	}
	var reg wsdashboard.Registration
	if err := json.Unmarshal(raw, &reg); err != nil {
		t.Fatalf("decode registration %s: %v", id, err)
	}
	return reg
}

func TestSessionMigrationCloneStagedCopyBoundary(t *testing.T) {
	ctx := context.Background()
	f := newCloneBoundaryFixture(t, "")
	unrelatedBefore, err := os.ReadFile(f.unrelatedReg)
	if err != nil {
		t.Fatal(err)
	}
	sourceRegBefore := readCloneRegistration(t, f.dir, f.srcID)
	postBoard := func() {
		boardDir := f.stores.boards.boardDirForReplyID(f.srcID)
		if err := f.stores.boards.useDirectoryQuiet(boardDir, f.root, f.srcKey, nil, false, func(slot *whiteboardSlot) error {
			if slot.board == nil {
				return errors.New("missing source board")
			}
			return slot.board.Update(func(state *wswhiteboard.State) error {
				state.EntrySeq++
				state.Topics[0].Entries = append(state.Topics[0].Entries, wswhiteboard.Entry{ID: "e2", Kind: wswhiteboard.EntryAgent, Text: "post-export board", At: "2026-12-15T12:00:00Z"})
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
	}
	f.hook.afterAgenda = func() {
		if err := f.stores.sessions.setAgenda(f.srcKey, "plan", json.RawMessage(`"post-export plan"`)); err != nil {
			t.Fatal(err)
		}
	}
	f.hook.afterWhiteboard = postBoard
	f.hook.afterAttachments = func() {
		if err := os.WriteFile(f.attachment, []byte("post-export image"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(f.attachment), "post-export.png"), []byte("extra"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	res, err := f.runner.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{
		SourceReplyID: f.srcID, Mode: wsdashboard.MigrationClone, TargetRoot: f.target,
	})
	if err != nil || res.ReplyID == "" {
		t.Fatalf("clone: %+v err=%v", res, err)
	}
	dstID := res.ReplyID
	row, found, err := f.meta.Record(ctx, dstID)
	if err != nil || !found {
		t.Fatalf("destination record found=%v err=%v", found, err)
	}
	var dstRec wsagent.Record
	if err := json.Unmarshal(row.JSON, &dstRec); err != nil || dstRec.WSKey == "" || dstRec.WSKey == f.srcKey {
		t.Fatalf("destination record = %s err=%v", row.JSON, err)
	}
	if got, ok := f.stores.sessions.readState(dstRec.WSKey, partAgenda); !ok || string(got.Agenda["plan"]) != `"source plan"` {
		t.Fatalf("destination agenda = %+v ok=%v", got.Agenda, ok)
	}
	if raw, err := os.ReadFile(filepath.Join(f.stores.attachmentsDir(dstID), filepath.Base(f.attachment))); err != nil || string(raw) != "source image" {
		t.Fatalf("destination attachment = %q err=%v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(f.stores.attachmentsDir(dstID), "post-export.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("post-export attachment leaked into destination: %v", err)
	}
	if err := f.stores.boards.useDirectoryQuiet(f.stores.boards.boardDirForReplyID(dstID), f.target, dstRec.WSKey, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return errors.New("missing destination board")
		}
		entries, err := slot.board.TopicEntries("design")
		var texts []string
		for _, entry := range entries {
			texts = append(texts, entry.Text)
		}
		if err != nil || !slices.Equal(texts, []string{"/s/" + dstID + "/attachment/" + filepath.Base(f.attachment)}) {
			return fmt.Errorf("destination board = %v err=%v", texts, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The source itself carries every post-export write, proving the staged
	// copies were isolated from later source activity.
	if got, ok := f.stores.sessions.readState(f.srcKey, partAgenda); !ok || string(got.Agenda["plan"]) != `"post-export plan"` {
		t.Fatalf("source agenda did not mutate: %+v ok=%v", got.Agenda, ok)
	}
	if raw, err := os.ReadFile(f.attachment); err != nil || string(raw) != "post-export image" {
		t.Fatalf("source attachment did not mutate: %q err=%v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "clone-staging", dstID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published clone stage survived: %v", err)
	}
	if got := readCloneRegistration(t, f.dir, f.srcID); got.ReplyID != sourceRegBefore.ReplyID || got.Project != sourceRegBefore.Project || got.Hosted != sourceRegBefore.Hosted {
		t.Fatalf("source registration changed: got=%+v before=%+v", got, sourceRegBefore)
	}
	dstReg := readCloneRegistration(t, f.dir, dstID)
	if dstReg.ReplyID != dstID || dstReg.Project != f.target || !dstReg.Hosted {
		t.Fatalf("destination registration = %+v", dstReg)
	}
	if raw, err := os.ReadFile(f.unrelatedReg); err != nil || !bytes.Equal(raw, unrelatedBefore) {
		t.Fatalf("unrelated registration changed: %q err=%v", raw, err)
	}
}

func TestSessionMigrationCloneRollbackPreservesSourceAndRegistrations(t *testing.T) {
	for _, failAfter := range []string{"agenda", "whiteboard", "attachments"} {
		t.Run(failAfter, func(t *testing.T) {
			ctx := context.Background()
			f := newCloneBoundaryFixture(t, failAfter)
			sourceRegPath := filepath.Join(wsdashboard.SessionDir(f.dir, f.srcID), "registration.json")
			sourceRegBefore, err := os.ReadFile(sourceRegPath)
			if err != nil {
				t.Fatal(err)
			}
			unrelatedBefore, err := os.ReadFile(f.unrelatedReg)
			if err != nil {
				t.Fatal(err)
			}
			beforeDirs, err := os.ReadDir(filepath.Join(f.dir, "sessions"))
			if err != nil {
				t.Fatal(err)
			}
			var beforeNames []string
			for _, e := range beforeDirs {
				if e.IsDir() {
					beforeNames = append(beforeNames, e.Name())
				}
			}
			res, err := f.runner.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{
				SourceReplyID: f.srcID, Mode: wsdashboard.MigrationClone, TargetRoot: f.target,
			})
			if err == nil || res.ReplyID != "" {
				t.Fatalf("failed clone returned %+v err=%v", res, err)
			}
			if _, err := f.runner.Get(f.srcID); err != nil {
				t.Fatalf("source unavailable after rollback: %v", err)
			}
			afterDirs, err := os.ReadDir(filepath.Join(f.dir, "sessions"))
			if err != nil {
				t.Fatal(err)
			}
			var afterNames []string
			for _, e := range afterDirs {
				if e.IsDir() {
					afterNames = append(afterNames, e.Name())
				}
			}
			slices.Sort(beforeNames)
			slices.Sort(afterNames)
			if !slices.Equal(beforeNames, afterNames) {
				t.Fatalf("rollback left destination session directory: before=%v after=%v", beforeNames, afterNames)
			}
			if entries, err := os.ReadDir(filepath.Join(f.dir, "clone-staging")); err == nil && len(entries) != 0 {
				t.Fatalf("rollback left clone stage entries: %v", entries)
			} else if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if got, ok := f.stores.sessions.readState(f.srcKey, partAgenda); !ok || string(got.Agenda["plan"]) != `"source plan"` {
				t.Fatalf("source agenda changed: %+v ok=%v", got.Agenda, ok)
			}
			if raw, err := os.ReadFile(f.attachment); err != nil || string(raw) != "source image" {
				t.Fatalf("source attachment changed: %q err=%v", raw, err)
			}
			if err := f.stores.boards.useDirectoryQuiet(f.stores.boards.boardDirForReplyID(f.srcID), f.root, f.srcKey, nil, false, func(slot *whiteboardSlot) error {
				if slot.board == nil {
					return errors.New("missing source board")
				}
				entries, err := slot.board.TopicEntries("design")
				if err != nil || len(entries) != 1 || entries[0].Text != f.link {
					return fmt.Errorf("source board = %+v err=%v", entries, err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if raw, err := os.ReadFile(sourceRegPath); err != nil || !bytes.Equal(raw, sourceRegBefore) {
				t.Fatalf("source registration changed on rollback: %q err=%v", raw, err)
			}
			if raw, err := os.ReadFile(f.unrelatedReg); err != nil || !bytes.Equal(raw, unrelatedBefore) {
				t.Fatalf("unrelated registration changed on rollback: %q err=%v", raw, err)
			}
		})
	}
}

type cloneMigrationHarness struct {
	f      *boundMigrationFixture
	meta   *wsmeta.Store
	root   string
	target string
	reg    wsagent.BackendRegistration
}

func newCloneMigrationHarness(t *testing.T) *cloneMigrationHarness {
	t.Helper()
	setupMailboxTestEnv(t)
	f := newBoundMigrationFixture(t)
	mail := NewLeadMailbox(f.dashDir)
	t.Cleanup(mail.server.Close)
	f.stores.mailbox = mail
	root, target := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	initGit(t, root)
	initGit(t, target)
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend = &lifecycleBackend{}
	return &cloneMigrationHarness{
		f:      f,
		meta:   moveTestMeta(t, f.dashDir, wsmeta.Options{}),
		root:   root,
		target: target,
		reg:    reg,
	}
}

func (h *cloneMigrationHarness) start(t *testing.T, migration wsagent.SessionMigrationStores) *wsagent.Runner {
	t.Helper()
	snap, err := h.meta.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := wsagent.NewRunner(wsagent.Options{
		Dir: h.f.dashDir, Keys: h.f.keys, LeadKeys: h.f.keys, Holders: lifecycleHolders{},
		SessionMigration: migration,
		Backends:         map[string]wsagent.BackendRegistration{wsagent.BackendClaude: h.reg},
	})
	r.SetMeta(h.meta, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	return r
}

func (h *cloneMigrationHarness) seedSource(t *testing.T, r *wsagent.Runner) (wsagent.State, wsagent.LeadSession, string) {
	t.Helper()
	src, err := r.CreateLead(wsagent.BackendClaude, h.root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	source, ok := h.f.keys.LeadSession(h.root, src.ID)
	if !ok {
		t.Fatal("missing source key")
	}
	const file = "0123456789abcdef-1.png"
	attDir := h.f.stores.attachmentsDir(src.ID)
	if err := os.MkdirAll(attDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, file), []byte("source image"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.f.stores.sessions.setAgenda(source.Key, "plan", json.RawMessage(`"source plan"`)); err != nil {
		t.Fatal(err)
	}
	link := "/s/" + src.ID + "/attachment/" + file
	boardDir := h.f.boards.boardDirForReplyID(src.ID)
	if err := h.f.boards.useDirectoryQuiet(boardDir, h.root, source.Key, nil, false, func(slot *whiteboardSlot) error {
		b, err := wswhiteboard.CreateBoardDB(boardDir, &wswhiteboard.State{Seq: 1, EntrySeq: 1, Topics: []wswhiteboard.TopicDoc{
			{Name: "design", Entries: []wswhiteboard.Entry{{ID: "e1", Kind: wswhiteboard.EntryAgent, Text: link, At: "2026-12-14T12:00:00Z"}}},
		}}, h.f.boards.options)
		slot.board = b
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return src, source, link
}

func cloneStageDir(h *cloneMigrationHarness, id string) string {
	return filepath.Join(h.f.dashDir, "clone-staging", id)
}

func requireCloneUnpublished(t *testing.T, h *cloneMigrationHarness, id string) {
	t.Helper()
	ctx := context.Background()
	snap, err := h.meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Records[id]; ok {
		t.Fatalf("metadata exposes unpublished clone %s", id)
	}
	if _, found, err := h.meta.DurableAgentRecord(ctx, id); err != nil || found {
		t.Fatalf("durable metadata exposes unpublished clone %s: found=%v err=%v", id, found, err)
	}
	if _, found, err := h.meta.Record(ctx, id); err != nil || found {
		t.Fatalf("common record exposes unpublished clone %s: found=%v err=%v", id, found, err)
	}
}

type cancelCloneAfterAgenda struct {
	*SessionMigrationStores
	cancel context.CancelFunc
	dstKey string
}

func (s *cancelCloneAfterAgenda) CopyAgenda(ctx context.Context, srcKey, dstKey string) error {
	if err := s.SessionMigrationStores.CopyAgenda(ctx, srcKey, dstKey); err != nil {
		return err
	}
	s.dstKey = dstKey
	s.cancel()
	return context.Canceled
}

func TestSessionMigrationCloneCancellationDiscardsPrivateStage(t *testing.T) {
	h := newCloneMigrationHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wrapped := &cancelCloneAfterAgenda{SessionMigrationStores: h.f.stores, cancel: cancel}
	r := h.start(t, wrapped)
	src, source, _ := h.seedSource(t, r)

	res, err := r.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{
		SourceReplyID: src.ID, Mode: wsdashboard.MigrationClone, TargetRoot: h.target,
	})
	if !errors.Is(err, context.Canceled) || res.ReplyID != "" || res.SourceRetired {
		t.Fatalf("canceled clone result=%+v err=%v", res, err)
	}
	if wrapped.dstKey == "" || wrapped.dstKey == source.Key {
		t.Fatalf("destination key not staged: %q", wrapped.dstKey)
	}
	dstID := wsmailbox.ReplyID(wrapped.dstKey)
	if _, err := os.Stat(cloneStageDir(h, dstID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled clone left private stage: %v", err)
	}
	if _, err := os.Stat(wsdashboard.SessionDir(h.f.dashDir, dstID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled clone created final session dir: %v", err)
	}
	if row, ok := readMigrationSessionSQL(t, h.f.stores.sessions, wrapped.dstKey); !ok || row.agendaNonEmpty() {
		t.Fatalf("canceled clone wrote destination agenda: row=%+v ok=%v", row, ok)
	}
	if _, err := os.Stat(h.f.stores.boards.boardDirForReplyID(dstID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled clone left destination board: %v", err)
	}
	if _, err := os.Stat(h.f.stores.attachmentsDir(dstID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled clone left destination attachments: %v", err)
	}
	requireCloneUnpublished(t, h, dstID)
	if _, err := r.Get(dstID); err == nil {
		t.Fatal("canceled clone destination admitted")
	}
	if _, err := r.Get(src.ID); err != nil {
		t.Fatalf("source unavailable after canceled clone: %v", err)
	}
	if row, ok := readMigrationSessionSQL(t, h.f.stores.sessions, source.Key); !ok || string(row.agenda(t)["plan"]) != `"source plan"` {
		t.Fatalf("source agenda changed after canceled clone: row=%+v ok=%v", row, ok)
	}
}

type clonePublishHook struct {
	*SessionMigrationStores
	observed  *wsagent.MigrationSessionRef
	before    func(dst wsagent.MigrationSessionRef) error
	mutateDst func(*wsagent.MigrationSessionRef)
}

func (s *clonePublishHook) PublishCloneStores(ctx context.Context, dst wsagent.MigrationSessionRef) error {
	if s.observed != nil {
		*s.observed = dst
	}
	if s.before != nil {
		if err := s.before(dst); err != nil {
			return err
		}
	}
	if s.mutateDst != nil {
		s.mutateDst(&dst)
	}
	return s.SessionMigrationStores.PublishCloneStores(ctx, dst)
}

func TestSessionMigrationClonePublishRefusals(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepare  func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef)
		override func(dst *wsagent.MigrationSessionRef)
		verify   func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef)
	}{
		{
			name: "wrong role",
			prepare: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				if err := h.f.stores.sessions.mutateRecord(dst.WSKey, partKey, func(rec *sessionRecord) error {
					rec.Scope = string(roleDelegate)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "wrong parent",
			prepare: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				if err := h.f.stores.sessions.mutateRecord(dst.WSKey, partKey, func(rec *sessionRecord) error {
					rec.Parent = "some-parent-key"
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "wrong companion",
			prepare: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				if err := h.f.stores.sessions.mutateRecord(dst.WSKey, partKey, func(rec *sessionRecord) error {
					rec.CompanionRole = CompanionRoleWork
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "wrong root",
			prepare: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				if err := h.f.stores.sessions.mutateRecord(dst.WSKey, partKey, func(rec *sessionRecord) error {
					rec.Root = dst.Root + "-changed"
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "agenda occupied",
			prepare: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				if err := h.f.stores.sessions.setAgenda(dst.WSKey, "preexisting", json.RawMessage(`"dest agenda"`)); err != nil {
					t.Fatal(err)
				}
			},
			verify: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				row, ok := readMigrationSessionSQL(t, h.f.stores.sessions, dst.WSKey)
				if !ok {
					t.Fatal("destination row disappeared")
				}
				if got := row.agenda(t); string(got["preexisting"]) != `"dest agenda"` || len(got) != 1 {
					t.Fatalf("occupied agenda changed: %+v", got)
				}
			},
		},
		{
			name: "missing identity",
			prepare: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				sessionTestDelete(t, h.f.stores.sessions, dst.WSKey)
			},
			verify: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				if _, ok := readMigrationSessionSQL(t, h.f.stores.sessions, dst.WSKey); ok {
					t.Fatal("deleted identity row recreated")
				}
			},
		},
		{
			name: "board collision",
			prepare: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				dir := h.f.stores.boards.boardDirForReplyID(dst.ReplyID)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("existing board"), 0600); err != nil {
					t.Fatal(err)
				}
			},
			verify: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				raw, err := os.ReadFile(filepath.Join(h.f.stores.boards.boardDirForReplyID(dst.ReplyID), "keep"))
				if err != nil || string(raw) != "existing board" {
					t.Fatalf("colliding board changed: %q %v", raw, err)
				}
			},
		},
		{
			name: "inbox collision",
			prepare: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				inbox := wsinbox.Dir(wsdashboard.SessionDir(h.f.dashDir, dst.ReplyID))
				if err := os.MkdirAll(inbox, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(inbox, "keep"), []byte("existing inbox"), 0600); err != nil {
					t.Fatal(err)
				}
			},
			verify: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				inbox := wsinbox.Dir(wsdashboard.SessionDir(h.f.dashDir, dst.ReplyID))
				raw, err := os.ReadFile(filepath.Join(inbox, "keep"))
				if err != nil || string(raw) != "existing inbox" {
					t.Fatalf("colliding inbox changed: %q %v", raw, err)
				}
			},
		},
		{
			name: "session dir replaced",
			prepare: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				dir := wsdashboard.SessionDir(h.f.dashDir, dst.ReplyID)
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dir, []byte("not a directory"), 0600); err != nil {
					t.Fatal(err)
				}
			},
			verify: func(t *testing.T, h *cloneMigrationHarness, dst wsagent.MigrationSessionRef) {
				raw, err := os.ReadFile(wsdashboard.SessionDir(h.f.dashDir, dst.ReplyID))
				if err != nil || string(raw) != "not a directory" {
					t.Fatalf("replaced session dir changed: %q %v", raw, err)
				}
			},
		},
		{
			name: "publish destination changed",
			override: func(dst *wsagent.MigrationSessionRef) {
				dst.Root += "-other"
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCloneMigrationHarness(t)
			var observed wsagent.MigrationSessionRef
			hook := &clonePublishHook{
				SessionMigrationStores: h.f.stores,
				observed:               &observed,
				mutateDst:              tc.override,
			}
			if tc.prepare != nil {
				hook.before = func(dst wsagent.MigrationSessionRef) error {
					tc.prepare(t, h, dst)
					return nil
				}
			}
			r := h.start(t, hook)
			src, source, _ := h.seedSource(t, r)

			res, err := r.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
				SourceReplyID: src.ID, Mode: wsdashboard.MigrationClone, TargetRoot: h.target,
			})
			if err == nil || res.ReplyID != "" || res.SourceRetired {
				t.Fatalf("refused clone result=%+v err=%v", res, err)
			}
			if observed.ReplyID == "" || observed.WSKey == "" {
				t.Fatal("publication hook did not observe destination")
			}
			dstID := observed.ReplyID
			stage := cloneStageDir(h, dstID)
			if _, err := os.Stat(filepath.Join(stage, "publishing.jsonl")); err != nil {
				t.Fatalf("publishing journal missing after refusal: %v", err)
			}
			if _, err := os.Stat(filepath.Join(stage, "creation.jsonl")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("creation journal survived publication start: %v", err)
			}
			// No staged source data may have been installed by a refused publication.
			if row, ok := readMigrationSessionSQL(t, h.f.stores.sessions, observed.WSKey); ok {
				if got := row.agenda(t); strings.Contains(string(row.Agenda.String), "source plan") || len(got) > 1 {
					t.Fatalf("refused publication installed source agenda: %+v", got)
				}
			}
			if _, err := os.Stat(filepath.Join(h.f.stores.attachmentsDir(dstID), "0123456789abcdef-1.png")); err == nil {
				t.Fatal("refused publication installed attachment")
			}
			if tc.verify != nil {
				tc.verify(t, h, observed)
			}
			requireCloneUnpublished(t, h, dstID)
			if _, err := r.Get(src.ID); err != nil {
				t.Fatalf("source unavailable after refused clone: %v", err)
			}
			if row, ok := readMigrationSessionSQL(t, h.f.stores.sessions, source.Key); !ok || string(row.agenda(t)["plan"]) != `"source plan"` {
				t.Fatalf("source agenda changed after refused clone: row=%+v ok=%v", row, ok)
			}
		})
	}
}

type failAfterPublishClone struct {
	*SessionMigrationStores
	observed wsagent.MigrationSessionRef
	err      error
}

func (s *failAfterPublishClone) PublishCloneStores(ctx context.Context, dst wsagent.MigrationSessionRef) error {
	s.observed = dst
	if err := s.SessionMigrationStores.PublishCloneStores(ctx, dst); err != nil {
		return err
	}
	return s.err
}

func TestSessionMigrationCloneInterruptedPublicationJournalRecovery(t *testing.T) {
	h := newCloneMigrationHarness(t)
	sentinel := errors.New("interrupted after stores published")
	wrapped := &failAfterPublishClone{SessionMigrationStores: h.f.stores, err: sentinel}
	r := h.start(t, wrapped)
	src, source, _ := h.seedSource(t, r)

	res, err := r.ExecuteSessionMigration(context.Background(), wsdashboard.SessionMigrationRequest{
		SourceReplyID: src.ID, Mode: wsdashboard.MigrationClone, TargetRoot: h.target,
	})
	if !errors.Is(err, sentinel) || res.ReplyID != "" || res.SourceRetired {
		t.Fatalf("interrupted publication result=%+v err=%v", res, err)
	}
	dst := wrapped.observed
	if dst.ReplyID == "" || dst.WSKey == "" {
		t.Fatal("publication hook did not observe destination")
	}
	r.Close()

	stage := cloneStageDir(h, dst.ReplyID)
	publishing := filepath.Join(stage, "publishing.jsonl")
	journal, err := os.ReadFile(publishing)
	if err != nil || len(journal) == 0 {
		t.Fatalf("publishing journal missing: %q %v", journal, err)
	}
	if _, err := os.Stat(filepath.Join(stage, "creation.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("creation journal survived publication: %v", err)
	}
	entries, err := os.ReadDir(stage)
	if err != nil {
		t.Fatal(err)
	}
	before := map[string]string{}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(stage, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		before[entry.Name()] = string(data)
	}

	// The interrupted publication installed final stores; recovery must retain
	// both the publishing journal and final stores instead of guessing cleanup.
	row, ok := readMigrationSessionSQL(t, h.f.stores.sessions, dst.WSKey)
	if !ok || string(row.agenda(t)["plan"]) != `"source plan"` {
		t.Fatalf("published SQL agenda missing: row=%+v ok=%v", row, ok)
	}
	if _, err := os.Stat(h.f.stores.boards.boardDirForReplyID(dst.ReplyID)); err != nil {
		t.Fatalf("published board missing: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(h.f.stores.attachmentsDir(dst.ReplyID), "0123456789abcdef-1.png")); err != nil || string(raw) != "source image" {
		t.Fatalf("published attachment missing: %q %v", raw, err)
	}
	requireCloneUnpublished(t, h, dst.ReplyID)

	restarted := h.start(t, h.f.stores)
	if _, err := restarted.Get(dst.ReplyID); err == nil {
		t.Fatal("interrupted clone destination admitted after restart")
	}
	if _, err := restarted.Get(src.ID); err != nil {
		t.Fatalf("source not admitted after restart: %v", err)
	}
	entries, err = os.ReadDir(stage)
	if err != nil {
		t.Fatal(err)
	}
	after := map[string]string{}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(stage, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		after[entry.Name()] = string(data)
	}
	if len(after) != len(before) {
		t.Fatalf("stage contents changed across restart: before=%v after=%v", before, after)
	}
	for name, data := range before {
		if after[name] != data {
			t.Fatalf("stage file %s changed across restart", name)
		}
	}
	row, ok = readMigrationSessionSQL(t, h.f.stores.sessions, dst.WSKey)
	if !ok || string(row.agenda(t)["plan"]) != `"source plan"` {
		t.Fatalf("restart changed published SQL agenda: row=%+v ok=%v", row, ok)
	}
	if _, err := os.Stat(h.f.stores.boards.boardDirForReplyID(dst.ReplyID)); err != nil {
		t.Fatalf("restart removed published board: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(h.f.stores.attachmentsDir(dst.ReplyID), "0123456789abcdef-1.png")); err != nil || string(raw) != "source image" {
		t.Fatalf("restart changed published attachment: %q %v", raw, err)
	}
	if row, ok := readMigrationSessionSQL(t, h.f.stores.sessions, source.Key); !ok || string(row.agenda(t)["plan"]) != `"source plan"` {
		t.Fatalf("source agenda changed after interrupted publication: row=%+v ok=%v", row, ok)
	}
}
