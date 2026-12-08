package wslive

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// parseObservedLines preserves source order; cleaning and first-write-wins
// deduplication belong to the fold, shared by full reads and rotation.
func parseObservedLines(raw []byte) []ObservedRecord {
	var records []ObservedRecord
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || len(line) > observedLineCap {
			continue
		}
		var r ObservedRecord
		if json.Unmarshal(line, &r) == nil {
			records = append(records, r)
		}
	}
	return records
}

// readObservedSources also marks legacy winners, which stay in their original
// files rather than being copied into a compacted segment.
func readObservedSources(dir string, readFile func(string) ([]byte, error)) ([]ObservedRecord, map[string]bool, bool) {
	st := NewState("")
	winners := map[string]ObservedRecord{}
	legacy := map[string]bool{}
	complete := true
	accept := func(records []ObservedRecord, fromLegacy bool) {
		for _, r := range records {
			if r.AgentID != "" && !agentIDPattern.MatchString(r.AgentID) {
				continue
			}
			o := st.cleanObservation(&r.ModelObservation)
			if o == nil {
				continue
			}
			r.ModelObservation = *o
			key := observationKey(r)
			if _, exists := winners[key]; !exists {
				winners[key] = r
				if fromLegacy {
					legacy[key] = true
				}
			}
		}
	}
	legacyDir := filepath.Join(dir, ObservedDirName)
	if _, err := wsstate.Stat(legacyDir); err == nil {
		entries, err := wsstate.ReadDir(legacyDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			complete = false
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			r, valid, err := readObservedRecord(filepath.Join(legacyDir, entry.Name()), wsstate.Open)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				complete = false
			}
			if err == nil && valid {
				accept([]ObservedRecord{r}, true)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		complete = false
	}
	for _, name := range []string{observedLogPreviousName, ObservedLogName} {
		raw, err := readFile(filepath.Join(dir, name))
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				complete = false
			}
			continue
		}
		accept(parseObservedLines(raw), false)
	}
	out := make([]ObservedRecord, 0, len(winners))
	for _, r := range winners {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return observationKey(out[i]) < observationKey(out[j]) })
	return out, legacy, complete
}
