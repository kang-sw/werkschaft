// Board database import and state loading.
package wswhiteboard

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
)

func (b *BoardDB) importState(state *State, meta *folderSession, legacy FolderStore) error {
	state = state.clone()
	known := make(map[string]string, len(meta.Topics))
	for _, ref := range meta.Topics {
		known[ref.Key] = ref.Dir
	}
	rows, err := boardRows(state, known, meta.NextTopic, nil)
	if err != nil {
		return err
	}
	// The board row mirrors meta.json, while load_floors carries the recovery
	// override separately. Recovery applies the committed receipt and floor rows.
	metaState := meta.State.clone()
	metaState.Items, metaState.Topics, metaState.Labels, metaState.CloseResults = nil, nil, nil, nil
	rows.State = folderJSON(metaState)
	rows.ItemOrder = folderJSON(meta.ItemOrder)
	bundles, err := readLegacyMockupBundles(legacy.Dir, state)
	if err != nil {
		return err
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := boardInsertAll(tx, rows, meta.Generation, meta.Generation, bundles); err != nil {
		return err
	}
	latestRevisionGeneration := 0
	for slot := 1; slot <= 2; slot++ {
		var record folderRevisionFile
		exists, err := folderDecode(filepath.Join(legacy.Dir, folderRevisionDir, "panels", fmt.Sprintf("e%d.json", slot)), &record)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO revision_receipts(slot,generation,metadata_revision,stale_nudge_revision) VALUES(?,?,?,?)`, slot, record.Generation, record.Revision.MetadataRevision, record.Revision.StaleNudgeRevision); err != nil {
			return err
		}
		if record.Generation <= meta.Generation && record.Generation > latestRevisionGeneration {
			latestRevisionGeneration = record.Generation
			b.revisionSlot = slot
		}
	}
	floors, err := boardReadLoadFloors(legacy.Dir)
	if err != nil {
		return err
	}
	for _, floor := range floors {
		// FolderStore chooses the first record at a generation. Duplicate
		// generations are valid legacy input, including identical replay bytes.
		if _, err := tx.Exec(`INSERT INTO load_floors(generation,loaded_at) VALUES(?,?) ON CONFLICT(generation) DO NOTHING`, floor.Generation, floor.LoadedAt); err != nil {
			return err
		}
	}
	display := buildBoardDisplay(state, nil, nil)
	if err := writeBoardDisplay(tx, display, nil, rows.Dirs, meta.Generation); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	b.state = state
	b.panelOwners = nil
	b.full = true
	b.display = display
	b.generation = meta.Generation
	b.importedGeneration = meta.Generation
	b.nextTopic = rows.NextTopic
	b.topicDirs = rows.Dirs
	b.topicDirsRev++
	b.stateEventsCache = nil
	b.noticePlans = nil
	b.invalidateNoticeRevisionLocked()
	b.resetDisplayCachesLocked()
	b.setMockupIndexLocked(rows, bundles)
	return nil
}

func boardReadLoadFloors(dir string) ([]folderLoadFloor, error) {
	data, _, err := folderReadOptional(filepath.Join(dir, filepath.FromSlash(folderLoadFloorLog)))
	if err != nil {
		return nil, err
	}
	var out []folderLoadFloor
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		var floor folderLoadFloor
		if err := json.Unmarshal(line, &floor); err != nil {
			return nil, err
		}
		out = append(out, floor)
	}
	return out, nil
}

func boardInsertAll(tx *sql.Tx, rows boardDBRows, generation, imported int, bundles map[string]MockupBundle) error {
	if _, err := tx.Exec(`INSERT INTO board_meta(id,schema_version,generation,imported_generation,next_topic,state_json,item_order_json) VALUES(1,?,?,?,?,?,?)`, boardDBSchemaVersion, generation, imported, rows.NextTopic, rows.State, rows.ItemOrder); err != nil {
		return err
	}
	dirs := make([]string, 0, len(rows.Topics))
	for dir := range rows.Topics {
		dirs = append(dirs, dir)
	}
	sort.Slice(dirs, func(i, j int) bool { return rows.Topics[dirs[i]].Position < rows.Topics[dirs[j]].Position })
	for _, dir := range dirs {
		row := rows.Topics[dir]
		if _, err := tx.Exec(`INSERT INTO topics(topic_dir,topic_key,position,topic_json) VALUES(?,?,?,?)`, row.Dir, row.Key, row.Position, row.Data); err != nil {
			return err
		}
		for _, entry := range row.Entries {
			if _, err := tx.Exec(`INSERT INTO entries(entry_id,entry_seq,topic_dir,entry_json) VALUES(?,?,?,?)`, entry.ID, entry.Seq, row.Dir, entry.Data); err != nil {
				return err
			}
			if entry.PanelBody != nil {
				if _, err := tx.Exec(`INSERT INTO panels(entry_id,body) VALUES(?,?)`, entry.ID, *entry.PanelBody); err != nil {
					return err
				}
			}
			if bundle, ok := bundles[entry.ID]; ok {
				if _, err := tx.Exec(
					`INSERT INTO mockup_bundles(entry_id,root_file,sha256,bundle,byte_size,file_count,created_at) VALUES(?,?,?,?,?,?,?)`,
					entry.ID, bundle.RootFile, bundle.SHA256, bundle.Zip, bundle.ByteSize, bundle.FileCount, bundle.CreatedAt,
				); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (b *BoardDB) load() error { return b.loadMode(true) }

func (b *BoardDB) loadMode(full bool) error {
	if full {
		b.observe("entries-full-load")
	}
	var schema int
	var stateJSON, itemOrderJSON []byte
	if err := b.db.QueryRow(`SELECT schema_version,generation,imported_generation,next_topic,state_json,item_order_json FROM board_meta WHERE id=1`).Scan(&schema, &b.generation, &b.importedGeneration, &b.nextTopic, &stateJSON, &itemOrderJSON); err != nil {
		return err
	}
	if schema != boardDBSchemaVersion {
		return fmt.Errorf("unsupported board DB schema_version %d", schema)
	}
	var state State
	if err := json.Unmarshal(stateJSON, &state); err != nil {
		return err
	}
	var itemOrder []int
	if err := json.Unmarshal(itemOrderJSON, &itemOrder); err != nil {
		return err
	}
	rows, err := b.db.Query(`SELECT topic_dir,topic_key,topic_json FROM topics ORDER BY position`)
	if err != nil {
		return err
	}
	type storedTopic struct {
		dir  string
		key  string
		data []byte
	}
	var storedTopics []storedTopic
	for rows.Next() {
		var topic storedTopic
		if err := rows.Scan(&topic.dir, &topic.key, &topic.data); err != nil {
			rows.Close()
			return err
		}
		storedTopics = append(storedTopics, topic)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	b.topicDirs = map[string]string{}
	items := map[int]Item{}
	for _, stored := range storedTopics {
		dir, key, data := stored.dir, stored.key, stored.data
		var topic boardDBTopic
		if err := json.Unmarshal(data, &topic); err != nil {
			return err
		}
		if topic.Doc != nil && topic.Doc.Name != key {
			return fmt.Errorf("whiteboard board DB topic %s: key mismatch", dir)
		}
		var entries []Entry
		if full {
			entries, err = b.queryEntriesLocked("entries-full-load", `SELECT e.entry_json,p.body FROM entries e LEFT JOIN panels p ON p.entry_id=e.entry_id WHERE e.topic_dir=? ORDER BY e.entry_seq`, dir)
			if err != nil {
				return err
			}
		}
		if topic.Doc != nil {
			topic.Doc.Entries = entries
			state.Topics = append(state.Topics, *topic.Doc)
		} else if len(entries) != 0 {
			return fmt.Errorf("whiteboard board DB topic %s: entries without content mapping", dir)
		}
		for _, item := range topic.Items {
			if item.Topic != key || items[item.ID].ID != 0 {
				return fmt.Errorf("whiteboard board DB: invalid or duplicate item %d", item.ID)
			}
			items[item.ID] = item
		}
		if topic.Label != nil {
			if state.Labels == nil {
				state.Labels = map[string]string{}
			}
			state.Labels[key] = *topic.Label
		}
		if topic.CloseResult != nil {
			if state.CloseResults == nil {
				state.CloseResults = map[string]string{}
			}
			state.CloseResults[key] = *topic.CloseResult
		}
		if topic.Closed != slices.Contains(state.ClosedTopics, key) {
			return fmt.Errorf("whiteboard board DB topic %s: close state mismatch", dir)
		}
		b.topicDirs[key] = dir
	}
	b.topicDirsRev++
	for _, id := range itemOrder {
		item, ok := items[id]
		if !ok {
			return fmt.Errorf("whiteboard board DB: incomplete item order")
		}
		state.Items = append(state.Items, item)
		delete(items, id)
	}
	if len(items) != 0 {
		return fmt.Errorf("whiteboard board DB: incomplete item order")
	}
	var metadata uint64
	var stale string
	if err := b.db.QueryRow(`SELECT slot,metadata_revision,stale_nudge_revision FROM revision_receipts WHERE generation<=? ORDER BY generation DESC,slot LIMIT 1`, b.generation).Scan(&b.revisionSlot, &metadata, &stale); err == nil {
		state.MetadataRevision = max(state.MetadataRevision, metadata)
		if stale != "" {
			state.StaleNudgeRevision = stale
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var loadedAt string
	if err := b.db.QueryRow(`SELECT loaded_at FROM load_floors WHERE generation<=? ORDER BY generation DESC LIMIT 1`, b.generation).Scan(&loadedAt); err == nil {
		state.LoadedAt = loadedAt
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	b.mockups = map[string]string{}
	b.mockupRoots = map[string]string{}
	b.mockupSizes = map[string]int64{}
	mrows, err := b.db.Query(`SELECT entry_id, root_file, sha256, length(bundle) FROM mockup_bundles`)
	if err != nil {
		return err
	}
	for mrows.Next() {
		var id, rootFile, sha string
		var size int64
		if err := mrows.Scan(&id, &rootFile, &sha, &size); err != nil {
			mrows.Close()
			return err
		}
		b.mockups[id] = sha
		b.mockupRoots[id] = rootFile
		b.mockupSizes[id] = size
	}
	if err := errors.Join(mrows.Err(), mrows.Close()); err != nil {
		return err
	}
	b.state = &state
	b.panelOwners = nil
	b.full = full
	b.stateEventsCache = nil
	b.noticePlans = nil
	b.invalidateNoticeRevisionLocked()
	b.resetDisplayCachesLocked()
	if err := b.loadHoldsLocked(); err != nil {
		return err
	}
	if err := b.loadHygieneLocked(); err != nil {
		return err
	}
	return b.loadRubberStampsLocked()
}
