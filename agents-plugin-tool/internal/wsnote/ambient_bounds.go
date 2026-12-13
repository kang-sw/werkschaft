package wsnote

import (
	"fmt"
	"strings"
)

const leadNotesBytes = 6144
const workerNotesBytes = 4096

// Budgets count non-machine rendered lines, including newlines and key-only
// separators. Headers, footers, overflow tails and pinned machine lines are exempt.
// Authored note bodies are never cut: a note renders whole or degrades to its
// key-only identity (or the hidden count) with a note.query pointer. The
// first-ranked note renders whole even when it alone exceeds the budget; it
// is then exempt and the budget still bounds the remaining notes.
func leadNoteLine(n layeredRecord) string {
	return fmt.Sprintf("- %s %s (priority %d): %s\n", noteLayerTag(n.Layer, n.ExposeToWorkers), n.Key, n.Priority, n.Value)
}

func boundedLeadNotes(notes []layeredRecord, bodyLimit, keyLimit int) (string, []layeredRecord) {
	var bodies, keys string
	var hidden []layeredRecord
	bodyCount, keyCount, exempt := 0, 0, 0
	keyTier := false
	for i, n := range notes {
		line := leadNoteLine(n)
		if i == 0 && bodyLimit > 0 && len(line) > leadNotesBytes {
			bodies, bodyCount, exempt = line, 1, len(line)
			continue
		}
		remaining := leadNotesBytes - (len(bodies) - exempt) - len(keys)
		if !keyTier && bodyCount < bodyLimit {
			// Ordinary overflow degrades to keys, preserving room for
			// lower-priority identities.
			if len(line) <= remaining {
				bodies += line
				bodyCount++
				continue
			}
		}
		keyTier = true
		key := fmt.Sprintf("%s %s", noteLayerTag(n.Layer, n.ExposeToWorkers), n.Key)
		addition := ", " + key
		if keyCount == 0 {
			addition = "Key only (note.query for the body): " + key + "\n"
		}
		if keyCount < keyLimit && len(addition) <= remaining {
			if keyCount == 0 {
				keys = addition
			} else {
				keys = strings.TrimSuffix(keys, "\n") + addition + "\n"
			}
			keyCount++
		} else {
			hidden = append(hidden, notes[i:]...)
			break
		}
	}
	return bodies + keys, hidden
}

func boundedWorkerNotes(notes []layeredRecord) (string, int) {
	var lines string
	exempt := 0
	for i, n := range notes {
		line := fmt.Sprintf("- [%s] %s: %s\n", n.Layer, n.Key, n.Value)
		if i == 0 && len(line) > workerNotesBytes {
			lines, exempt = line, len(line)
			continue
		}
		if len(lines)-exempt+len(line) > workerNotesBytes {
			return lines, len(notes) - i
		}
		lines += line
	}
	return lines, 0
}
