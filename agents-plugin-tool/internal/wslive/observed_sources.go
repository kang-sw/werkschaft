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

const observedReadMaxAttempts = 3

type segmentProbe struct {
	present bool
	stamp   wsstate.FileStamp
}

func probeObservedSegment(path string, statPath func(string) (wsstate.FileStamp, error)) (segmentProbe, error) {
	stamp, err := statPath(path)
	if err == nil {
		return segmentProbe{present: true, stamp: stamp}, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return segmentProbe{}, nil
	}
	return segmentProbe{}, err
}

func sameObservedSegment(a, b segmentProbe) bool {
	if a.present != b.present {
		return false
	}
	if !a.present {
		return true
	}
	if a.stamp.ID != (wsstate.FileID{}) && b.stamp.ID != (wsstate.FileID{}) {
		return a.stamp.ID == b.stamp.ID && b.stamp.Size >= a.stamp.Size
	}
	return a.stamp.Size == b.stamp.Size && a.stamp.ModTime.Equal(b.stamp.ModTime)
}

func cleanObservedRecord(st *State, r ObservedRecord) (ObservedRecord, string, bool) {
	if r.AgentID != "" && !agentIDPattern.MatchString(r.AgentID) {
		return ObservedRecord{}, "", false
	}
	o := st.cleanObservation(&r.ModelObservation)
	if o == nil {
		return ObservedRecord{}, "", false
	}
	r.ModelObservation = *o
	return r, observationKey(r), true
}

// readObservedSegments reads previous then active and validates that previous
// kept the same presence/identity across both opens so a rotation between
// them cannot yield an incomplete seed with complete=true.
func readObservedSegments(dir string, readFile func(string) ([]byte, error), statPath func(string) (wsstate.FileStamp, error)) (prevRaw, actRaw []byte, prevOK, actOK, complete bool) {
	if readFile == nil {
		readFile = wsstate.ReadFileShared
	}
	if statPath == nil {
		statPath = wsstate.StatPath
	}
	prevPath := filepath.Join(dir, observedLogPreviousName)
	actPath := filepath.Join(dir, ObservedLogName)
	for attempt := 0; attempt < observedReadMaxAttempts; attempt++ {
		prePrev, preErr := probeObservedSegment(prevPath, statPath)
		raw0, err0 := readFile(prevPath)
		raw1, err1 := readFile(actPath)
		prevRaw, prevOK = raw0, err0 == nil
		actRaw, actOK = raw1, err1 == nil
		if preErr != nil ||
			(err0 != nil && !errors.Is(err0, os.ErrNotExist)) ||
			(err1 != nil && !errors.Is(err1, os.ErrNotExist)) {
			return prevRaw, actRaw, prevOK, actOK, false
		}
		postPrev, postErr := probeObservedSegment(prevPath, statPath)
		if postErr != nil {
			return prevRaw, actRaw, prevOK, actOK, false
		}
		if prePrev.present == prevOK && sameObservedSegment(prePrev, postPrev) {
			return prevRaw, actRaw, prevOK, actOK, true
		}
	}
	return prevRaw, actRaw, prevOK, actOK, false
}

// readObservedSources also marks legacy winners, which stay in their original
// files rather than being copied into a compacted segment.
func readObservedSources(dir string, readFile func(string) ([]byte, error)) ([]ObservedRecord, map[string]bool, bool) {
	out, legacy, _, complete := readObservedSourcesWith(dir, readFile, nil)
	return out, legacy, complete
}

func readObservedSourcesWith(dir string, readFile func(string) ([]byte, error), statPath func(string) (wsstate.FileStamp, error)) ([]ObservedRecord, map[string]bool, map[string]ObservedRecord, bool) {
	st := NewState("")
	winners := map[string]ObservedRecord{}
	legacy := map[string]bool{}
	complete := true
	accept := func(records []ObservedRecord, fromLegacy bool) {
		for _, r := range records {
			cleaned, key, ok := cleanObservedRecord(st, r)
			if !ok {
				continue
			}
			if _, exists := winners[key]; !exists {
				winners[key] = cleaned
				if fromLegacy {
					legacy[key] = true
				}
			}
		}
	}
	legacyDir := filepath.Join(dir, ObservedDirName)
	if info, err := wsstate.Stat(legacyDir); err == nil && !info.IsDir() {
		// Windows may report ErrNotExist when ReadDir opens a regular file.
		// An existing invalid legacy source still makes the fold incomplete.
		complete = false
	} else if err == nil {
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
	prevRaw, actRaw, prevOK, actOK, segComplete := readObservedSegments(dir, readFile, statPath)
	if !segComplete {
		complete = false
	}
	if prevOK {
		accept(parseObservedLines(prevRaw), false)
	}
	var activeWinners map[string]ObservedRecord
	if actOK {
		actParsed := parseObservedLines(actRaw)
		accept(actParsed, false)
		activeWinners = make(map[string]ObservedRecord, len(actParsed))
		for _, r := range actParsed {
			cleaned, key, ok := cleanObservedRecord(st, r)
			if !ok || legacy[key] {
				continue
			}
			if _, exists := activeWinners[key]; !exists {
				activeWinners[key] = cleaned
			}
		}
	}
	out := make([]ObservedRecord, 0, len(winners))
	for _, r := range winners {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return observationKey(out[i]) < observationKey(out[j]) })
	return out, legacy, activeWinners, complete
}
