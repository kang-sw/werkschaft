package mcp

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// mailboxHistoryMemoMax bounds cached session history windows across cache
// roots; inserting a new key past the cap resets the map cleanly.
const mailboxHistoryMemoMax = 256

type historyMemoKey struct {
	ringDir    string
	sessionKey string
}

type historyMemoEntry struct {
	rev     wsmailbox.HistoryRevision
	records []mailboxHistoryRecord
}

type mailboxHistoryMemo struct {
	mu      sync.Mutex
	entries map[historyMemoKey]historyMemoEntry
}

var sharedMailboxHistoryMemo mailboxHistoryMemo

// readMailboxHistoryWithRev returns an immutable slice of parsed history
// records (newest first), its runtime store revision, and whether the memo
// served a warm hit. Callers that expose the slice externally must clone it.
func readMailboxHistoryWithRev(cacheHome, sessionKey string) ([]mailboxHistoryRecord, wsmailbox.HistoryRevision, bool, error) {
	store := mailboxHistoryStore(cacheHome)
	ringDir := store.RingIdentity()
	if ringDir == "" {
		entries, err := store.History(sessionKey)
		if err != nil {
			return nil, wsmailbox.HistoryRevision{}, false, err
		}
		return parseMailboxHistoryEntries(entries), wsmailbox.HistoryRevision{}, false, nil
	}
	key := historyMemoKey{ringDir: ringDir, sessionKey: sessionKey}
	sharedMailboxHistoryMemo.mu.Lock()
	prev, had := sharedMailboxHistoryMemo.entries[key]
	sharedMailboxHistoryMemo.mu.Unlock()

	var since wsmailbox.HistoryRevision
	if had {
		since = prev.rev
	}
	entries, rev, changed, err := store.HistoryIfChanged(sessionKey, since)
	if err != nil {
		return nil, wsmailbox.HistoryRevision{}, false, err
	}
	if !changed && had {
		return prev.records, prev.rev, true, nil
	}
	records := parseMailboxHistoryEntries(entries)
	sharedMailboxHistoryMemo.mu.Lock()
	if _, replaces := sharedMailboxHistoryMemo.entries[key]; sharedMailboxHistoryMemo.entries == nil || (!replaces && len(sharedMailboxHistoryMemo.entries) >= mailboxHistoryMemoMax) {
		sharedMailboxHistoryMemo.entries = map[historyMemoKey]historyMemoEntry{}
	}
	sharedMailboxHistoryMemo.entries[key] = historyMemoEntry{rev: rev, records: records}
	sharedMailboxHistoryMemo.mu.Unlock()
	return records, rev, false, nil
}

func parseMailboxHistoryEntries(entries []wsmailbox.HistoryEntry) []mailboxHistoryRecord {
	records := make([]mailboxHistoryRecord, 0, len(entries))
	for _, e := range entries {
		if rec, ok := mailboxHistoryRecordOf(e); ok {
			records = append(records, rec)
		}
	}
	return records
}

func (m *mailboxHistoryMemo) forgetSessionKey(sessionKey string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.entries {
		if k.sessionKey == sessionKey {
			delete(m.entries, k)
		}
	}
}
