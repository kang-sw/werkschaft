package wswhiteboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func (f FolderStore) readState(meta *folderSession) (*State, error) {
	out := meta.State.clone()
	out.Topics, out.Items, out.Labels, out.CloseResults = nil, nil, nil, nil
	items := map[int]Item{}
	heldEntries, heldDirs, heldKeys := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, ref := range meta.Topics {
		if !folderDirID(ref.Dir) || heldDirs[ref.Dir] || heldKeys[ref.Key] {
			return nil, fmt.Errorf("whiteboard: invalid or duplicate topic mapping")
		}
		heldDirs[ref.Dir], heldKeys[ref.Key] = true, true
		var topic folderTopic
		metaPath := filepath.Join(f.Dir, ref.Dir, "meta.json")
		if data, err := folderReadMemo(metaPath); errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("whiteboard topic %s: metadata missing", ref.Dir)
		} else if err != nil {
			return nil, err
		} else if err := folderUnmarshal(metaPath, data, &topic); err != nil {
			return nil, err
		}
		if (topic.Doc != nil) != ref.HasDoc {
			return nil, fmt.Errorf("whiteboard topic %s: content mapping mismatch", ref.Dir)
		}
		if topic.Doc != nil && topic.Doc.Name != ref.Key {
			return nil, fmt.Errorf("whiteboard topic %s: key mismatch", ref.Dir)
		}
		for _, item := range topic.Items {
			if _, ok := items[item.ID]; ok || item.Topic != ref.Key {
				return nil, fmt.Errorf("whiteboard: invalid or duplicate item %d", item.ID)
			}
			items[item.ID] = item
		}
		if topic.Label != nil {
			if out.Labels == nil {
				out.Labels = map[string]string{}
			}
			out.Labels[ref.Key] = *topic.Label
		}
		if topic.CloseResult != nil {
			if out.CloseResults == nil {
				out.CloseResults = map[string]string{}
			}
			out.CloseResults[ref.Key] = *topic.CloseResult
		}
		if topic.Closed != slices.Contains(out.ClosedTopics, ref.Key) {
			return nil, fmt.Errorf("whiteboard topic %s: close state mismatch", ref.Dir)
		}
		log, err := folderReadMemo(filepath.Join(f.Dir, ref.Dir, "log.jsonl"))
		if err != nil {
			return nil, err
		}
		if int64(len(log)) != ref.LogBytes {
			return nil, fmt.Errorf("whiteboard topic %s: committed log length mismatch", ref.Dir)
		}
		entries, err := f.logEntries(ref.Dir, log)
		if err != nil {
			return nil, err
		}
		last := 0
		for _, e := range entries {
			n := folderNumber(e.ID, "e")
			if n <= last || n > out.EntrySeq || heldEntries[e.ID] {
				return nil, fmt.Errorf("whiteboard: invalid entry sequence %q", e.ID)
			}
			last, heldEntries[e.ID] = n, true
			if err := folderValidEntry(e, out.PanelCounter); err != nil {
				return nil, err
			}
		}
		if len(entries) != 0 && topic.Doc == nil {
			return nil, fmt.Errorf("whiteboard topic %s: entries without content mapping", ref.Dir)
		}
		if topic.Doc != nil {
			topic.Doc.Entries = entries
			out.Topics = append(out.Topics, *topic.Doc)
		}
	}
	for _, id := range meta.ItemOrder {
		item, ok := items[id]
		if !ok {
			return nil, fmt.Errorf("whiteboard: missing or repeated item %d", id)
		}
		out.Items = append(out.Items, item)
		delete(items, id)
	}
	if len(items) != 0 {
		return nil, fmt.Errorf("whiteboard: incomplete item order")
	}
	return out, nil
}

func folderValidEntry(e Entry, panelCounter int) error {
	if folderNumber(e.ID, "e") == 0 {
		return fmt.Errorf("whiteboard: invalid entry ID %q", e.ID)
	}
	switch e.Kind {
	case "panel":
		if n := folderNumber(e.PanelID, "p"); n == 0 || n > panelCounter {
			return fmt.Errorf("whiteboard: invalid panel ID %q", e.PanelID)
		}
	case "agent", "system":
		if e.PanelID != "" {
			return fmt.Errorf("whiteboard: log entry has panel ID")
		}
	default:
		return fmt.Errorf("whiteboard: invalid entry kind %q", e.Kind)
	}
	return nil
}

func folderKeys(s *State) []string {
	var keys []string
	seen := make(map[string]struct{}, len(s.Topics))
	add := func(k string) {
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	for _, d := range s.Topics {
		add(d.Name)
	}
	for _, item := range s.Items {
		add(item.Topic)
	}
	for _, k := range s.ClosedTopics {
		add(k)
	}
	// Maps must not introduce nondeterministic topic ordering.
	var rest []string
	for k := range s.Labels {
		rest = append(rest, k)
	}
	for k := range s.CloseResults {
		rest = append(rest, k)
	}
	sort.Strings(rest)
	for _, k := range rest {
		add(k)
	}
	return keys
}

func folderDoc(s *State, key string) *TopicDoc {
	if s != nil {
		for i := range s.Topics {
			if s.Topics[i].Name == key {
				return &s.Topics[i]
			}
		}
	}
	return nil
}

// Entries and items are stable anchors across a stemless topic's adoption.
// For content-only legacy topics the adopting label is the old logical key.
func folderSameTopic(before, after *State, old, key string) bool {
	if after.Labels[key] == old {
		return true
	}
	a, b := folderDoc(before, old), folderDoc(after, key)
	if a != nil && b != nil {
		for _, x := range a.Entries {
			for _, y := range b.Entries {
				if x.ID == y.ID {
					return true
				}
			}
		}
	}
	for _, x := range before.Items {
		if x.Topic == old {
			for _, y := range after.Items {
				if y.Topic == key && x.ID == y.ID {
					return true
				}
			}
		}
	}
	return false
}

func (f FolderStore) plan(meta *folderSession, before, after *State) (*folderIntent, error) {
	intent := &folderIntent{SchemaVersion: FolderSchemaVersion}
	intent.Session = folderSession{SchemaVersion: FolderSchemaVersion, Generation: 1, State: *after.clone()}
	if meta != nil {
		intent.BaseGeneration = meta.Generation
		intent.Session.Generation = meta.Generation + 1
		intent.Session.NextTopic = meta.NextTopic
		if after.EntrySeq < before.EntrySeq || after.PanelCounter < before.PanelCounter {
			return nil, fmt.Errorf("whiteboard: entry/panel counters cannot decrease")
		}
	}
	intent.Session.State.Items, intent.Session.State.Topics, intent.Session.State.Labels, intent.Session.State.CloseResults = nil, nil, nil, nil
	for _, item := range after.Items {
		intent.Session.ItemOrder = append(intent.Session.ItemOrder, item.ID)
	}
	keys := folderKeys(after)
	used, entries, panels := map[string]bool{}, map[string]bool{}, map[string]string{}
	for _, key := range keys {
		ref := folderTopicRef{Key: key}
		oldKey := key
		if meta != nil {
			// Adoption retains the source topic's history directory even when
			// the destination key still has a stale close-only mapping.
			for _, old := range meta.Topics {
				if !used[old.Dir] && !slices.Contains(keys, old.Key) && before.topicKnown(old.Key) && folderSameTopic(before, after, old.Key, key) {
					ref, oldKey = old, old.Key
					ref.Key = key
					break
				}
			}
			if ref.Dir == "" {
				for _, old := range meta.Topics {
					if old.Key == key {
						ref = old
						break
					}
				}
			}
		}
		if ref.Dir == "" {
			intent.Session.NextTopic++
			ref.Dir = fmt.Sprintf("t%d", intent.Session.NextTopic)
		}
		used[ref.Dir] = true
		topic := folderTopic{SchemaVersion: FolderSchemaVersion, Closed: slices.Contains(after.ClosedTopics, key)}
		if label, ok := after.Labels[key]; ok {
			topic.Label = &label
		}
		if result, ok := after.CloseResults[key]; ok {
			topic.CloseResult = &result
		}
		for _, item := range after.Items {
			if item.Topic == key {
				topic.Items = append(topic.Items, item)
			}
		}
		doc, prior := folderDoc(after, key), folderDoc(before, oldKey)
		var oldEntries, newEntries []Entry
		if prior != nil {
			oldEntries = prior.Entries
		}
		if doc != nil {
			copy := *doc
			copy.Entries = nil
			topic.Doc = &copy
			newEntries = doc.Entries
		}
		ref.HasDoc = doc != nil
		if len(newEntries) < len(oldEntries) || !reflect.DeepEqual(newEntries[:len(oldEntries)], oldEntries) && len(oldEntries) != 0 {
			return nil, fmt.Errorf("whiteboard topic %q: entries are append-only", key)
		}
		last := 0
		for i, e := range newEntries {
			if err := folderValidEntry(e, after.PanelCounter); err != nil {
				return nil, err
			}
			n := folderNumber(e.ID, "e")
			if n <= last || n > after.EntrySeq || entries[e.ID] {
				return nil, fmt.Errorf("whiteboard: invalid entry sequence %q", e.ID)
			}
			if i >= len(oldEntries) && before != nil && n <= before.EntrySeq {
				return nil, fmt.Errorf("whiteboard: new entry reuses sequence %q", e.ID)
			}
			last, entries[e.ID] = n, true
			if e.Kind == "panel" {
				if owner, ok := panels[e.PanelID]; ok && owner != key {
					return nil, fmt.Errorf("whiteboard: panel %s belongs to multiple topics", e.PanelID)
				}
				panels[e.PanelID] = key
			}
		}
		var log bytes.Buffer
		for _, e := range newEntries[len(oldEntries):] {
			if e.Kind == "panel" {
				intent.Panels = append(intent.Panels, folderWrite{Path: ref.Dir + "/panels/" + e.ID + ".json", Data: folderJSON(e)})
				e.Text = ""
			}
			log.Write(folderJSON(e))
		}
		if ref.LogBytes == 0 || log.Len() != 0 {
			intent.Logs = append(intent.Logs, folderAppend{Path: ref.Dir + "/log.jsonl", Offset: ref.LogBytes, Data: log.Bytes()})
		}
		ref.LogBytes += int64(log.Len())
		path, data := ref.Dir+"/meta.json", folderJSON(topic)
		var previous []byte
		if meta != nil && slices.ContainsFunc(meta.Topics, func(old folderTopicRef) bool {
			return old.Key == ref.Key && old.Dir == ref.Dir && old.HasDoc == ref.HasDoc
		}) {
			// Compare exact committed bytes under the writer lock, not a State
			// reconstruction that may normalize metadata. New/remapped topics
			// always publish. Omitted files already hold replay's target bytes.
			var err error
			previous, err = folderReadMemo(filepath.Join(f.Dir, filepath.FromSlash(path)))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		if !bytes.Equal(previous, data) {
			intent.Topics = append(intent.Topics, folderWrite{Path: path, Data: data})
		}
		intent.Session.Topics = append(intent.Session.Topics, ref)
	}
	if meta != nil {
		for _, old := range meta.Topics {
			if !used[old.Dir] {
				if d := folderDoc(before, old.Key); d != nil && len(d.Entries) != 0 {
					return nil, fmt.Errorf("whiteboard: cannot remove topic entry history")
				}
			}
		}
	}
	if after.MetadataRevision != 0 || after.StaleNudgeRevision != "" {
		slot, prior, err := f.revisionReceipt(meta)
		if err != nil {
			return nil, err
		}
		if intent.Session.NextTopic >= folderRevisionDirNumber {
			return nil, fmt.Errorf("whiteboard: reserved revision directory conflicts with topic allocation")
		}
		next := folderRevisionReceipt{MetadataRevision: max(prior.MetadataRevision, after.MetadataRevision), StaleNudgeRevision: after.StaleNudgeRevision}
		if next.StaleNudgeRevision == "" {
			next.StaleNudgeRevision = prior.StaleNudgeRevision
		}
		if next != prior {
			target := 1
			if slot == 1 {
				target = 2
			}
			path := fmt.Sprintf("%s/panels/e%d.json", folderRevisionDir, target)
			intent.Panels = append(intent.Panels, folderWrite{Path: path, Data: folderJSON(folderRevisionFile{FolderSchemaVersion, intent.Session.Generation, next})})
		}
	}
	return intent, nil
}

func (f FolderStore) hit(stage string) error {
	if f.Fault != nil {
		return f.Fault(stage)
	}
	return nil
}

func (f FolderStore) commit(intent *folderIntent) error {
	return f.commitObserved(intent, nil)
}

func (f FolderStore) commitObserved(intent *folderIntent, committed func()) error {
	// Before deciding the new intent, remove only its inactive slot. The
	// current slot remains durable if this process dies before the intent;
	// after the intent, even an old daemon can replay the exact panel bytes.
	for _, w := range intent.Panels {
		if w.Path != folderRevisionDir+"/panels/e1.json" && w.Path != folderRevisionDir+"/panels/e2.json" {
			continue
		}
		var current folderSession
		exists, err := folderDecode(filepath.Join(f.Dir, "meta.json"), &current)
		if err != nil {
			return err
		}
		var meta *folderSession
		if exists {
			meta = &current
		}
		slot, _, err := f.revisionReceipt(meta)
		if err != nil {
			return err
		}
		if w.Path == fmt.Sprintf("%s/panels/e%d.json", folderRevisionDir, slot) {
			return fmt.Errorf("whiteboard: revision intent overwrites active slot")
		}
		path := filepath.Join(f.Dir, filepath.FromSlash(w.Path))
		if err := wsstate.RemoveFile(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := folderSyncDir(filepath.Dir(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := f.hit("revision-slot-cleared"); err != nil {
			return err
		}
	}
	if err := f.atomic("pending.json", folderJSON(intent), "intent-staged"); err != nil {
		return err
	}
	// atomic has synced the exact bytes before replacement and the parent
	// directory after it. load replays this decision before any board read.
	if committed != nil {
		committed()
	}
	if err := f.hit("intent"); err != nil {
		return err
	}
	return f.replay(intent)
}

func (f FolderStore) replay(intent *folderIntent) error {
	var current folderSession
	exists, err := folderDecode(filepath.Join(f.Dir, "meta.json"), &current)
	if err != nil {
		return err
	}
	if !exists && intent.BaseGeneration != 0 || exists && current.Generation != intent.BaseGeneration && current.Generation != intent.Session.Generation {
		return fmt.Errorf("whiteboard: pending generation does not follow committed metadata")
	}
	if exists && current.Generation == intent.Session.Generation {
		// v0.50.7 can publish this intent, dropping LoadedAt from meta,
		// then stop before removing pending. Reconcile only that missing,
		// recoverable field; every other same-generation conflict still fails.
		if current.State.LoadedAt == "" {
			current.State.LoadedAt = intent.Session.State.LoadedAt
		}
		if !bytes.Equal(folderJSON(current), folderJSON(intent.Session)) {
			return fmt.Errorf("whiteboard: pending metadata conflicts with committed generation")
		}
	}
	for _, w := range intent.Panels {
		if !folderIntentPath(w.Path, "panel") {
			return fmt.Errorf("whiteboard: invalid pending panel path")
		}
		path := filepath.Join(f.Dir, filepath.FromSlash(w.Path))
		if data, err := wsstate.ReadFileOnce(path); err == nil {
			if !bytes.Equal(data, w.Data) {
				return fmt.Errorf("whiteboard: immutable panel %s conflicts with intent", w.Path)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		} else if err := f.atomic(w.Path, w.Data, "panel-staged"); err != nil {
			return err
		}
		if err := f.hit("panel"); err != nil {
			return err
		}
	}
	for _, a := range intent.Logs {
		if !folderIntentPath(a.Path, "log") || a.Offset < 0 {
			return fmt.Errorf("whiteboard: invalid pending log path/offset")
		}
		if err := f.append(a); err != nil {
			return err
		}
		if err := f.hit("log"); err != nil {
			return err
		}
	}
	for _, w := range intent.Topics {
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
		if err := f.atomic(w.Path, w.Data, "topic-meta-staged"); err != nil {
			return err
		}
		if err := f.hit("topic-meta"); err != nil {
			return err
		}
	}
	if err := f.atomic("meta.json", folderJSON(intent.Session), "session-meta-staged"); err != nil {
		return err
	}
	if err := f.hit("session-meta"); err != nil {
		return err
	}
	if err := f.atomic("committed.json", folderJSON(folderReceipt{FolderSchemaVersion, intent.Session.Generation}), "receipt-staged"); err != nil {
		return err
	}
	if err := f.hit("cleanup"); err != nil {
		return err
	}
	// Another process's unlocked guard may be reading pending.json, which
	// on Windows fails a plain removal; wsstate.RemoveFile retries it.
	if err := wsstate.RemoveFile(filepath.Join(f.Dir, "pending.json")); err != nil {
		return err
	}
	if err := folderSyncDir(f.Dir); err != nil {
		return err
	}
	return f.hit("complete")
}

func folderIntentPath(path, kind string) bool {
	parts := strings.Split(path, "/")
	if len(parts) < 2 || !folderDirID(parts[0]) {
		return false
	}
	switch kind {
	case "panel":
		return len(parts) == 3 && parts[1] == "panels" && strings.HasSuffix(parts[2], ".json") && folderNumber(strings.TrimSuffix(parts[2], ".json"), "e") > 0
	case "log":
		return len(parts) == 2 && parts[1] == "log.jsonl"
	case "meta":
		return len(parts) == 2 && parts[1] == "meta.json"
	}
	return false
}

func (f FolderStore) append(a folderAppend) error {
	path := filepath.Join(f.Dir, filepath.FromSlash(a.Path))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := wsstate.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return err
	}
	written := stat.Size() - a.Offset
	if written < 0 || written > int64(len(a.Data)) {
		return fmt.Errorf("whiteboard log %s: append offset mismatch", a.Path)
	}
	prefix := make([]byte, int(written))
	if _, err := file.ReadAt(prefix, a.Offset); err != nil && err != io.EOF {
		return err
	}
	if !bytes.Equal(prefix, a.Data[:int(written)]) {
		return fmt.Errorf("whiteboard log %s: replay prefix mismatch", a.Path)
	}
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	rest := a.Data[int(written):]
	// Splitting deliberately exposes the real partial-append recovery path.
	// The load-only recovery record has a one-write budget.
	if len(rest) > 1 && a.Path != folderLoadFloorLog {
		half := len(rest) / 2
		if _, err := file.Write(rest[:half]); err != nil {
			return err
		}
		if err := file.Sync(); err != nil {
			return err
		}
		if err := f.hit("log-partial"); err != nil {
			return err
		}
		rest = rest[half:]
	}
	if _, err := file.Write(rest); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	return folderSyncDir(filepath.Dir(path))
}

func (f FolderStore) atomic(relative string, data []byte, stage string) error {
	path := filepath.Join(f.Dir, filepath.FromSlash(relative))
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Sync parent directory entries as well as file data before committing
	// references to newly created topic/panels directories.
	for parent := dir; ; parent = filepath.Dir(parent) {
		if err := folderSyncDir(parent); err != nil {
			return err
		}
		if parent == filepath.Dir(f.Dir) || parent == filepath.Dir(parent) {
			break
		}
	}
	file, err := wsstate.CreateTemp(dir, ".whiteboard-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := f.hit(stage); err != nil {
		return err
	}
	if err := wsstate.AtomicReplaceFile(file.Name(), path); err != nil {
		return err
	}
	return folderSyncDir(dir)
}

func folderSyncDir(path string) error {
	// MoveFileEx on Windows uses WRITE_THROUGH; directory Sync is unsupported.
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := wsstate.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
