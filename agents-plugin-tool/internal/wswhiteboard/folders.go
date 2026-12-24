package wswhiteboard

// The command model remains pure. This file alone owns the authoritative
// folder store; callers own session identity, legacy reads, and derived HTML.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// FolderSchemaVersion replaces the unversioned (implicitly v1) session board.
const FolderSchemaVersion = 2

// FolderStore serializes every open and update, including first-read conversion.
// Fault is a test seam called at durable commit boundaries. An error after
// "intent" has an uncertain result: the next open completes that committed
// intent, never retries the caller's mutation.
//
// Dir is a reply-ID session directory, not a session key or a topic name.
// Authoritative folders outlive session keys; this store never removes them.
type FolderStore struct {
	Dir   string
	Fault func(stage string) error
}

type folderTopicRef struct {
	Key      string `json:"key"`
	Dir      string `json:"dir"`
	HasDoc   bool   `json:"has_doc,omitempty"`
	LogBytes int64  `json:"log_bytes"`
}

type folderSession struct {
	SchemaVersion int              `json:"schema_version"`
	Generation    int              `json:"generation"`
	NextTopic     int              `json:"next_topic"`
	State         State            `json:"state"`
	Topics        []folderTopicRef `json:"topics,omitempty"`
	ItemOrder     []int            `json:"item_order,omitempty"`
}

type folderTopic struct {
	SchemaVersion int       `json:"schema_version"`
	Doc           *TopicDoc `json:"doc,omitempty"`
	Items         []Item    `json:"items,omitempty"`
	Label         *string   `json:"label,omitempty"`
	Closed        bool      `json:"closed,omitempty"`
	CloseResult   *string   `json:"close_result,omitempty"`
}

type folderWrite struct {
	Path string `json:"path"`
	Data []byte `json:"data"`
}

type folderAppend struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
}

// pending.json is the commit decision, atomically installed before any data
// publication. It holds exact bytes and append offsets, so replay tolerates
// both a partial append and a crash after publication without duplicating it.
// meta.json is published last. committed.json is only a receipt: it prevents
// missing authoritative metadata from silently resurrecting a stale legacy
// board, including a committed board with no topics.
type folderIntent struct {
	SchemaVersion  int            `json:"schema_version"`
	BaseGeneration int            `json:"base_generation"`
	Session        folderSession  `json:"session"`
	Panels         []folderWrite  `json:"panels,omitempty"`
	Logs           []folderAppend `json:"logs,omitempty"`
	Topics         []folderWrite  `json:"topics,omitempty"`
}

type folderReceipt struct {
	SchemaVersion int `json:"schema_version"`
	Generation    int `json:"generation"`
}

// Stored in two alternating panel slots under a reserved directory outside
// the topic allocation range. Exact bytes travel in the existing intent.Panels
// array, including during an older daemon's replay.
type folderRevisionReceipt struct {
	MetadataRevision   uint64 `json:"metadata_revision"`
	StaleNudgeRevision string `json:"stale_nudge_revision,omitempty"`
}

type folderRevisionFile struct {
	SchemaVersion int                   `json:"schema_version"`
	Generation    int                   `json:"generation"`
	Revision      folderRevisionReceipt `json:"board_revision_receipt"`
}

// This valid legacy topic directory is reserved for bookkeeping, never a
// live topic. Its numeric value is representable even on 32-bit systems.
const folderRevisionDir = "t2147483647"
const folderRevisionDirNumber = 2147483647

func (f FolderStore) revisionReceipt(meta *folderSession) (int, folderRevisionReceipt, error) {
	var receipt folderRevisionReceipt
	if meta != nil && (meta.NextTopic >= folderRevisionDirNumber || slices.ContainsFunc(meta.Topics, func(ref folderTopicRef) bool { return ref.Dir == folderRevisionDir })) {
		return 0, receipt, fmt.Errorf("whiteboard: reserved revision directory conflicts with topic allocation")
	}
	latest, slot := 0, 0
	for i := 1; i <= 2; i++ {
		path := filepath.Join(f.Dir, folderRevisionDir, "panels", fmt.Sprintf("e%d.json", i))
		var record folderRevisionFile
		exists, err := folderDecode(path, &record)
		if err != nil {
			return 0, receipt, err
		}
		if !exists {
			continue
		}
		if record.SchemaVersion != FolderSchemaVersion || record.Generation <= 0 {
			return 0, receipt, fmt.Errorf("whiteboard: invalid revision receipt %s", path)
		}
		if record.Generation > latest && (meta == nil || record.Generation <= meta.Generation) {
			latest, slot, receipt = record.Generation, i, record.Revision
		}
	}
	return slot, receipt, nil
}

// Open loads the one authority, recovering and converting under the same lock
// used by writers. An absent board with no legacy snapshot has no side effects.
// Legacy is copied, never modified or written back.
func (f FolderStore) Open(legacy *State) (*State, error) {
	if legacy == nil {
		if ok, err := f.present(); err != nil || !ok {
			return nil, err
		}
	}
	var out *State
	err := f.locked(func() error {
		var err error
		out, _, err = f.load(legacy)
		return err
	})
	return out, err
}

// Update runs fn on a fresh authoritative state while holding the session
// flock through durable publication. fn receives a nonnil state, even for a
// new board. A refused callback writes nothing apart from load-time legacy
// conversion/content migration. Render bookkeeping uses this boundary too.
func (f FolderStore) Update(legacy *State, fn func(*State) error) error {
	return f.UpdateAndPublish(legacy, fn, nil)
}

// UpdateAndPublish keeps the same lock through derived-output publication, so
// an older writer cannot publish over a later writer's output. A publication
// failure is returned, but never rolls back the committed authoritative state.
func (f FolderStore) UpdateAndPublish(legacy *State, fn func(*State) error, publish func() error) error {
	return f.UpdateAndPublishObserved(legacy, fn, nil, publish)
}

// UpdateAndPublishObserved additionally observes this mutation's durable
// decision, not successful Apply or final materialization. committed runs under
// the folder lock after pending.json's exact intent bytes and directory entry
// are synced, before replay or derived publication can fail. It must not reenter
// the store. Recovery never calls it: projection is best effort, not replayable.
// An atomic-install error does not confirm commitment (including a directory
// sync error after rename); callers must not infer refusal from that error.
func (f FolderStore) UpdateAndPublishObserved(legacy *State, fn func(*State) error, committed func(), publish func() error) error {
	return f.locked(func() error {
		before, meta, err := f.load(legacy)
		if err != nil {
			return err
		}
		work := &State{}
		if before != nil {
			work = before.clone()
		}
		if err := fn(work); err != nil {
			return err
		}
		if before == nil || !reflect.DeepEqual(before, work) {
			intent, err := f.plan(meta, before, work)
			if err != nil {
				return err
			}
			if err := f.commitObserved(intent, committed); err != nil {
				return err
			}
		} else if committed != nil {
			// The accepted state is already authoritative; no new intent.
			committed()
		}
		if publish != nil {
			return publish()
		}
		return nil
	})
}

func (f FolderStore) locked(fn func() error) error { return f.withLock(true, fn) }

func (f FolderStore) withLock(create bool, fn func() error) error {
	return f.withGuard(create, f.guard, fn)
}

// folderLockAttempt is a test seam: it observes each withGuard that goes on to
// MkdirAll and the flock, which the file I/O counters do not see.
var folderLockAttempt = func(dir string) {}

func (f FolderStore) withGuard(create bool, guard func() error, fn func() error) error {
	if f.Dir == "" {
		return fmt.Errorf("whiteboard folder: empty directory")
	}
	// Check before even creating a lock file; check again under the lock to
	// cover another writer publishing between this check and acquisition.
	if err := guard(); err != nil {
		return err
	}
	folderLockAttempt(f.Dir)
	if create {
		if err := os.MkdirAll(f.Dir, 0o755); err != nil {
			return err
		}
	}
	lock := flock.New(filepath.Join(f.Dir, ".lock"))
	// This is a queue budget, not a single transaction's I/O budget. The
	// holder syncs several files and may retry Windows sharing violations
	// for two seconds per file; concurrent writers must outwait that work.
	// Keep the wait finite if a holder stalls, including during publication.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ok, err := lock.TryLockContext(ctx, 10*time.Millisecond)
	if err != nil {
		return fmt.Errorf("lock whiteboard folder: %w", err)
	}
	if !ok {
		return fmt.Errorf("timed out locking whiteboard folder")
	}
	defer lock.Unlock() //nolint:errcheck
	if err := guard(); err != nil {
		return err
	}
	return fn()
}

// folderReadFile is the read seam for guard and state-load I/O counters.
var folderReadFile = wsstate.ReadFile

// folderDecode reads path through wsstate.ReadFile: the unlocked guard
// reads while another process's locked commit replaces or removes the same
// file, which on Windows fails an open for a moment.
func folderDecode(path string, out any) (bool, error) {
	data, exists, err := folderReadOptional(path)
	if err != nil || !exists {
		return false, err
	}
	return true, folderUnmarshal(path, data, out)
}

// folderReadOptional reads path, reporting an absent file as exists=false.
func folderReadOptional(path string) ([]byte, bool, error) {
	data, err := folderReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func folderUnmarshal(path string, data []byte, out any) error {
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("read whiteboard %s: %w", path, err)
	}
	return nil
}

func folderCheckSchema(path string) error {
	data, exists, err := folderReadOptional(path)
	if err != nil {
		return err
	}
	return folderSchemaOf(path, data, exists)
}

// folderSchemaOf is folderCheckSchema on bytes already read, so a guard that
// also decodes the file reads it once.
func folderSchemaOf(path string, data []byte, exists bool) error {
	if !exists {
		return nil
	}
	var h struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := folderUnmarshal(path, data, &h); err != nil {
		return err
	}
	if h.SchemaVersion > FolderSchemaVersion {
		return fmt.Errorf("whiteboard %s: newer schema_version %d (supported %d)", path, h.SchemaVersion, FolderSchemaVersion)
	}
	if h.SchemaVersion != FolderSchemaVersion {
		return fmt.Errorf("whiteboard %s: unsupported schema_version %d", path, h.SchemaVersion)
	}
	return nil
}

// guard reads each root file once: the schema checks run in the original
// meta, pending, committed order, then meta and pending decode from the same
// bytes. Topic metadata comes through folderReadMemo, which rereads any file
// whose stat identity moved.
func (f FolderStore) guard() error {
	roots := map[string][]byte{}
	present := map[string]bool{}
	for _, name := range []string{"meta.json", "pending.json", "committed.json"} {
		path := filepath.Join(f.Dir, name)
		data, exists, err := folderReadOptional(path)
		if err != nil {
			return err
		}
		if err := folderSchemaOf(path, data, exists); err != nil {
			return err
		}
		roots[name], present[name] = data, exists
	}
	var current folderSession
	if present["meta.json"] {
		if err := folderUnmarshal(filepath.Join(f.Dir, "meta.json"), roots["meta.json"], &current); err != nil {
			return err
		}
	}
	var pending folderIntent
	if present["pending.json"] {
		if err := folderUnmarshal(filepath.Join(f.Dir, "pending.json"), roots["pending.json"], &pending); err != nil {
			return err
		}
		if pending.Session.SchemaVersion != FolderSchemaVersion {
			return fmt.Errorf("whiteboard pending session: unsupported schema_version %d", pending.Session.SchemaVersion)
		}
	}
	// Refuse every newer nested schema before replay can publish even its
	// first panel or log byte, not merely when metadata is reached.
	for _, w := range pending.Topics {
		if !folderIntentPath(w.Path, "meta") {
			return fmt.Errorf("whiteboard: invalid pending metadata path")
		}
		var topic folderTopic
		if err := json.Unmarshal(w.Data, &topic); err != nil {
			return err
		}
		if topic.SchemaVersion != FolderSchemaVersion {
			return fmt.Errorf("whiteboard: unsupported pending topic schema_version %d", topic.SchemaVersion)
		}
	}
	for _, w := range pending.Panels {
		if !folderIntentPath(w.Path, "panel") {
			return fmt.Errorf("whiteboard: invalid pending panel path")
		}
	}
	for _, a := range pending.Logs {
		if !folderIntentPath(a.Path, "log") || a.Offset < 0 {
			return fmt.Errorf("whiteboard: invalid pending log path/offset")
		}
	}
	for _, ref := range append(current.Topics, pending.Session.Topics...) {
		if !folderDirID(ref.Dir) {
			return fmt.Errorf("whiteboard: invalid topic directory %q", ref.Dir)
		}
		path := filepath.Join(f.Dir, ref.Dir, "meta.json")
		data, err := folderReadMemo(path)
		exists := err == nil
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		if err != nil {
			return err
		}
		if err := folderSchemaOf(path, data, exists); err != nil {
			return err
		}
	}
	return nil
}

func (f FolderStore) load(legacy *State) (*State, *folderSession, error) {
	return f.loadRemembering(legacy, true)
}

// loadWithoutIncarnation recovers a staging copy without publishing it as a
// live board. Replay and folder-format upgrades affect only that staging tree.
func (f FolderStore) loadWithoutIncarnation(legacy *State) (*State, *folderSession, error) {
	return f.loadRemembering(legacy, false)
}

func (f FolderStore) loadRemembering(legacy *State, remember bool) (*State, *folderSession, error) {
	var pending folderIntent
	if exists, err := folderDecode(filepath.Join(f.Dir, "pending.json"), &pending); err != nil {
		return nil, nil, err
	} else if exists {
		if err := f.replay(&pending); err != nil {
			return nil, nil, err
		}
	}
	var meta folderSession
	exists, err := folderDecode(filepath.Join(f.Dir, "meta.json"), &meta)
	if err != nil {
		return nil, nil, err
	}
	if exists {
		state, err := f.readState(&meta)
		if err != nil {
			return nil, nil, err
		}
		_, revision, err := f.revisionReceipt(&meta)
		if err != nil {
			return nil, nil, err
		}
		loadedAt, _, err := f.loadFloor(meta.Generation)
		if err != nil {
			return nil, nil, err
		}
		if loadedAt != "" {
			state.LoadedAt = loadedAt
		}
		state.MetadataRevision = max(state.MetadataRevision, revision.MetadataRevision)
		if revision.StaleNudgeRevision != "" {
			state.StaleNudgeRevision = revision.StaleNudgeRevision
		}
		if remember {
			f.rememberIncarnation(state.LoadedAt)
		}
		work := state.clone()
		contentChanged := work.migrateLegacyContent()
		closeChanged := work.migrateCloseResults()
		if contentChanged || closeChanged {
			intent, err := f.plan(&meta, state, work)
			if err != nil {
				return nil, nil, err
			}
			if err := f.commit(intent); err != nil {
				return nil, nil, err
			}
			return work, &intent.Session, nil
		}
		return state, &meta, nil
	}
	if _, err := wsstate.Stat(filepath.Join(f.Dir, "committed.json")); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("whiteboard committed metadata is missing; refusing legacy fallback")
	}
	if legacy == nil {
		return nil, nil, nil
	}
	work := legacy.clone()
	// Keep recorded recap/content times, even if absent; migration never
	// manufactures owner answers or item transitions.
	for _, doc := range work.Topics {
		for _, e := range doc.Entries {
			work.EntrySeq = max(work.EntrySeq, folderNumber(e.ID, "e"))
			work.PanelCounter = max(work.PanelCounter, folderNumber(e.PanelID, "p"))
		}
	}
	for i := range work.Topics {
		d := &work.Topics[i]
		if d.Recap != "" {
			work.EntrySeq++
			d.Entries = append(d.Entries, Entry{ID: fmt.Sprintf("e%d", work.EntrySeq), Kind: "agent", Text: d.Recap, At: d.RecapAt, Imported: true})
		}
		d.Recap, d.RecapAt, d.RecapChanged = "", "", 0
	}
	work.migrateLegacyContent()
	work.migrateCloseResults()
	if err := f.hit("conversion"); err != nil {
		return nil, nil, err
	}
	intent, err := f.plan(nil, nil, work)
	if err != nil {
		return nil, nil, err
	}
	if err := f.commit(intent); err != nil {
		return nil, nil, err
	}
	if remember {
		f.rememberIncarnation(work.LoadedAt)
	}
	return work, &intent.Session, nil
}

// migrateCloseResults moves historical close text into the append-only stream.
// The enclosing folder intent commits the appended log and cleared metadata as
// one recoverable operation, including on an interrupted first conversion.
func (s *State) migrateCloseResults() bool {
	changed := false
	for _, topic := range s.ClosedTopics {
		result := s.CloseResults[topic]
		if result == "" {
			continue
		}
		doc := s.topicDoc(topic)
		at := ""
		for i := len(doc.Entries) - 1; i >= 0; i-- {
			e := doc.Entries[i]
			if e.Kind == EntrySystem && e.ItemID == 0 && !e.Imported && (strings.HasPrefix(e.Text, "Topic closed: ") || strings.HasPrefix(e.Text, "Topic close result updated: ")) {
				if _, err := time.Parse(time.RFC3339Nano, e.At); err == nil {
					at = e.At
					break
				}
			}
		}
		if at == "" {
			// Older snapshots may have no close event. The latest recorded
			// topic time is the best available bound, not an invented clock.
			var latest time.Time
			consider := func(value string) {
				if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil && (at == "" || parsed.After(latest)) {
					latest, at = parsed, value
				}
			}
			consider(doc.ChangedAt)
			consider(doc.RecapAt)
			for _, e := range doc.Entries {
				consider(e.At)
			}
			for _, item := range s.Items {
				if item.Topic == topic {
					consider(item.ChangedAt)
					consider(item.AnsweredAt)
				}
			}
		}
		s.EntrySeq++
		doc.Entries = append(doc.Entries, Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntryAgent, Text: result, At: at})
		s.CloseResults[topic] = ""
		changed = true
	}
	return changed
}

func folderNumber(id, prefix string) int {
	if !strings.HasPrefix(id, prefix) {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimPrefix(id, prefix))
	if err != nil || n < 1 || prefix+strconv.Itoa(n) != id {
		return 0
	}
	return n
}

func folderDirID(id string) bool { return folderNumber(id, "t") > 0 }

func folderJSON(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	} // all store values are JSON-safe model structs
	return append(data, '\n')
}
