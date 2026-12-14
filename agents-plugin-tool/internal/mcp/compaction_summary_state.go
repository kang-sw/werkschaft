package mcp

import (
	"encoding/json"
	"sync"
)

// These are derived daemon snapshots of agenda/todos, never a second store.
// Only hosted conversations prime entries; normal reads do not grow the cache.
type compactionSnapshotKey struct{ root, key string }
type compactionSnapshot struct {
	agenda map[string]json.RawMessage
	todos  []todoItem
	loaded recordPart
}

var compactionSnapshots = struct {
	sync.RWMutex
	entries map[compactionSnapshotKey]*compactionSnapshot
}{entries: make(map[compactionSnapshotKey]*compactionSnapshot)}

// PrimeCompactionSummaryState loads the initial snapshot during conversation
// startup. A holder replacement reuses it; successful state mutations keep it
// current across the daemon's independent sessionStore instances.
func (a *AgentKeyStore) PrimeCompactionSummaryState(key string) {
	if a == nil || a.store == nil {
		return
	}
	d, err := a.store.dirs()
	if err != nil || d.sessions == "" {
		return
	}
	root := d.cacheRoot()
	if root == "" {
		return
	}
	if prev, _ := a.compactionSnapshotRoot.Load().(string); prev != root {
		a.compactionSnapshotRoot.Store(root)
	}
	k := compactionSnapshotKey{root, key}
	compactionSnapshots.Lock()
	_, exists := compactionSnapshots.entries[k]
	if !exists {
		compactionSnapshots.entries[k] = &compactionSnapshot{}
	}
	compactionSnapshots.Unlock()
	if !exists {
		_, _ = a.store.readStateWithError(key, partAgenda|partTodos)
	}
}

// CompactionSummaryState formats only already-loaded memory. In particular it
// cannot use dirs(), readState(), or the hosted first-turn renderer here.
func (a *AgentKeyStore) CompactionSummaryState(key string) string {
	if a == nil {
		return ""
	}
	root, _ := a.compactionSnapshotRoot.Load().(string)
	if root == "" {
		return ""
	}
	compactionSnapshots.RLock()
	defer compactionSnapshots.RUnlock()
	state := compactionSnapshots.entries[compactionSnapshotKey{root, key}]
	if state == nil {
		return ""
	}
	raw, _ := json.Marshal(struct {
		Agenda map[string]json.RawMessage `json:"agenda,omitempty"`
		Todos  []todoItem                 `json:"todos,omitempty"`
	}{state.agenda, state.todos})
	return string(raw)
}

// Read snapshots seed missing parts only: a read on another store may have
// loaded before a newer mutation acquired the record lock. Successful writers
// update their written parts before releasing that lock, preserving write order.
func (s *sessionStore) cacheCompactionSummary(d sessionDirs, key string, record sessionRecord, read, write recordPart) {
	if d.sessions == "" {
		return
	}
	root := d.cacheRoot()
	if root == "" {
		return
	}
	compactionSnapshots.Lock()
	defer compactionSnapshots.Unlock()
	state := compactionSnapshots.entries[compactionSnapshotKey{root, key}]
	if state == nil {
		return
	}
	update := ((read &^ state.loaded) | write) & (partAgenda | partTodos)
	if update == 0 {
		return
	}
	if update&partAgenda != 0 {
		state.agenda = make(map[string]json.RawMessage, len(record.Agenda))
		for name, value := range record.Agenda {
			state.agenda[name] = append(json.RawMessage(nil), value...)
		}
	}
	if update&partTodos != 0 {
		state.todos = append([]todoItem(nil), record.Todos...)
		for i := range state.todos {
			if ptr := state.todos[i].Instruction; ptr != nil {
				text := *ptr
				state.todos[i].Instruction = &text
			}
		}
	}
	state.loaded |= update
}
