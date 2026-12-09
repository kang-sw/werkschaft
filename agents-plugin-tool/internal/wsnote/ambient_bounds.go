package wsnote

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const leadNotesBytes = 6144
const workerNotesBytes = 4096

// Budgets count non-machine rendered lines, including newlines and key-only
// separators. Headers, footers, overflow tails and pinned machine lines are exempt.
func leadNoteLine(n layeredRecord) string {
	return fmt.Sprintf("- %s %s (priority %d): %s\n", noteLayerTag(n.Layer, n.ExposeToWorkers), n.Key, n.Priority, n.Value)
}

// boundNoteLine preserves the identity and query pointer, truncating only the
// body at a rune boundary. An identity too large to fit degrades to hidden.
func boundNoteLine(line, body string, limit int) string {
	if len(line) <= limit {
		return line
	}
	const tail = "… (ws/note.query for full body)\n"
	prefix := strings.TrimSuffix(line, body+"\n")
	room := limit - len(prefix) - len(tail)
	if room < 0 {
		return ""
	}
	end := min(room, len(body))
	for end > 0 && end < len(body) && !utf8.RuneStart(body[end]) {
		end--
	}
	return prefix + body[:end] + tail
}

func boundedLeadNotes(notes []layeredRecord, bodyLimit, keyLimit int) (string, []layeredRecord) {
	var bodies, keys string
	var hidden []layeredRecord
	bodyCount, keyCount := 0, 0
	keyTier := false
	for i, n := range notes {
		remaining := leadNotesBytes - len(bodies) - len(keys)
		line := leadNoteLine(n)
		if !keyTier && bodyCount < bodyLimit {
			// Only a body exceeding the entire budget is truncated; ordinary
			// overflow degrades to keys, preserving room for lower-priority identities.
			if len(line) > leadNotesBytes && bodyCount == 0 {
				line = boundNoteLine(line, n.Value, remaining)
			}
			if line != "" && len(line) <= remaining {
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
	for i, n := range notes {
		line := fmt.Sprintf("- [%s] %s: %s\n", n.Layer, n.Key, n.Value)
		if i == 0 && len(line) > workerNotesBytes {
			line = boundNoteLine(line, n.Value, workerNotesBytes)
		}
		if line == "" || len(lines)+len(line) > workerNotesBytes {
			return lines, len(notes) - i
		}
		lines += line
	}
	return lines, 0
}
