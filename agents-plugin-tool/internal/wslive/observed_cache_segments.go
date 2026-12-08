package wslive

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Positions preserve first-write precedence independently of observation time.
// Legacy names sort first, followed by previous and active segment line order.
type observedPosition struct {
	source int
	name   string
	line   int
}

func (p observedPosition) before(q observedPosition) bool {
	if p.source != q.source {
		return p.source < q.source
	}
	if p.name != q.name {
		return p.name < q.name
	}
	return p.line < q.line
}

type positionedObservation struct {
	record ObservedRecord
	at     observedPosition
}

type observedSegment struct {
	present bool
	stamp   wsstate.FileStamp
	offset  int64 // end of the last complete newline, including skipped lines
	records []ObservedRecord
}

var errObservedSegmentMoved = errors.New("observed segment changed before tail read")

// loadSegments probes both paths even if one fails. A failed validation never
// commits partial offsets: retrying must not skip records absent from evidence.
func (c *ObservedCache) loadSegments(dir string, s *observedRead) error {
	for attempt := 0; attempt < observedReadMaxAttempts; attempt++ {
		moved, err := c.loadSegmentsOnce(dir, s)
		if err != nil {
			return err
		}
		if !moved {
			return nil
		}
	}
	return errObservedSegmentMoved
}

func (c *ObservedCache) loadSegmentsOnce(dir string, s *observedRead) (bool, error) {
	names := [2]string{observedLogPreviousName, ObservedLogName}
	var probed [2]observedSegment
	var probeErr error
	stat := c.statPath
	if stat == nil {
		stat = wsstate.StatPath
	}
	for i, name := range names {
		stamp, err := stat(filepath.Join(dir, name))
		switch {
		case err == nil:
			probed[i] = observedSegment{present: true, stamp: stamp}
		case errors.Is(err, os.ErrNotExist):
		default:
			probeErr = err
		}
	}
	if probeErr != nil {
		return false, probeErr
	}
	rebuild := !s.segmentsRead
	for i, next := range probed {
		prev := s.segments[i]
		if prev.present && (!next.present || prev.stamp.ID != next.stamp.ID || next.stamp.Size < prev.stamp.Size) {
			rebuild = true
		}
		if i == 0 && prev.present != next.present {
			rebuild = true
		}
	}
	next := s.segments
	var additions []positionedObservation
	if !rebuild {
		for i, probe := range probed {
			prev := next[i]
			if !probe.present || (prev.present && prev.stamp.Size == probe.stamp.Size) {
				continue
			}
			read, err := c.readSegment(filepath.Join(dir, names[i]), prev, &probe.stamp)
			if errors.Is(err, errObservedSegmentMoved) || errors.Is(err, os.ErrNotExist) {
				rebuild = true
				break
			}
			if err != nil {
				return false, err
			}
			for line := len(prev.records); line < len(read.records); line++ {
				additions = append(additions, positionedObservation{read.records[line], observedPosition{source: i + 1, line: line}})
			}
			next[i] = read
		}
	}
	if rebuild {
		for i, name := range names {
			if !probed[i].present {
				next[i] = observedSegment{}
				continue
			}
			read, err := c.readSegment(filepath.Join(dir, name), observedSegment{}, nil)
			if errors.Is(err, os.ErrNotExist) {
				return true, nil
			}
			if err != nil {
				return false, err
			}
			next[i] = read
		}
	}
	s.segments, s.segmentsRead = next, true
	if rebuild || (len(additions) > 0 && (s.evidence == nil || !s.extend(additions))) {
		s.rebuild()
	}
	return false, nil
}

// readSegment reads only bytes after the consumed newline. StatHandle avoids
// lazy Windows identity opens and pins the size to the handle we actually read.
func (c *ObservedCache) readSegment(path string, prev observedSegment, expected *wsstate.FileStamp) (observedSegment, error) {
	open := c.segmentOpen
	if open == nil {
		open = wsstate.OpenReadShared
	}
	c.opens.Add(1)
	f, err := open(path)
	if err != nil {
		return observedSegment{}, err
	}
	defer func() {
		wsstate.CountFileIO("close")
		_ = f.Close()
	}()
	stamp, err := wsstate.StatHandle(f)
	if err != nil {
		return observedSegment{}, err
	}
	if expected != nil && (stamp.ID != expected.ID || stamp.Size < expected.Size) {
		return observedSegment{}, errObservedSegmentMoved
	}
	wsstate.CountFileIO("seek")
	if _, err := f.Seek(prev.offset, io.SeekStart); err != nil {
		return observedSegment{}, err
	}
	read := c.segmentRead
	if read == nil {
		read = io.ReadAll
	}
	wsstate.CountFileIO("read")
	raw, err := read(io.LimitReader(f, stamp.Size-prev.offset))
	if err != nil {
		return observedSegment{}, err
	}
	end := bytes.LastIndexByte(raw, '\n') + 1
	records := parseObservedLines(raw[:end])
	cleaner := NewState("")
	for _, r := range records {
		if r.AgentID != "" && !agentIDPattern.MatchString(r.AgentID) {
			continue
		}
		if o := cleaner.cleanObservation(&r.ModelObservation); o != nil {
			r.ModelObservation = *o
			prev.records = append(prev.records, r)
		}
	}
	prev.present, prev.stamp, prev.offset = true, stamp, prev.offset+int64(end)
	return prev, nil
}

func (s *observedRead) missingLegacy(now time.Time) {
	changed := !s.legacyAbsent || len(s.files) != 0
	s.legacyAbsent, s.legacyAt, s.dirInfo = true, now, nil
	s.files = nil
	if changed || s.evidence == nil {
		s.rebuild()
	}
}

// rebuild folds retained sources in canonical precedence without filesystem I/O.
func (s *observedRead) rebuild() {
	records := make(map[string]ObservedRecord)
	s.winners = make(map[string]observedPosition)
	accept := func(r ObservedRecord, at observedPosition) {
		key := observationKey(r)
		if _, exists := records[key]; !exists {
			records[key], s.winners[key] = r, at
		}
	}
	names := make([]string, 0, len(s.files))
	for name := range s.files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if f := s.files[name]; f.valid {
			accept(f.record, observedPosition{name: name})
		}
	}
	for i, segment := range s.segments {
		for line, r := range segment.records {
			accept(r, observedPosition{source: i + 1, line: line})
		}
	}
	if s.legacyAbsent && !s.segments[0].present && !s.segments[1].present {
		s.evidence = nil
		return
	}
	s.evidence = &ObservedEvidence{models: summarizeObserved(records)}
}
