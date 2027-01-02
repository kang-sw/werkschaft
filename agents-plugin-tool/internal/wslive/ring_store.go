package wslive

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Append-only JSONL segment backing and in-memory daemon ring cache for
// conversation rings (<sessionDir>/ring/).
//
// Only sessions explicitly pinned while holding an active daemon HostedSlot
// (PinRing / UnpinRing) keep their ring in RAM and append to owner-only JSONL
// segment files seg-<16-digit-seq>.jsonl (mode 0600, in 0700 dir). Because the
// daemon holds dashboard.lock and unpins all rings before releasing it, at most
// one process ever writes, truncates, rotates, or prunes seg-*.jsonl.
//
// Unpinned/external writers (standalone ws-mcp serve --stdio, direct ws-mcp
// call, a lingering predecessor daemon after Close, or non-slot in-daemon
// callers) write atomic per-entry <stamp>-<hex>.json files and immediately
// close their fd, so they never race on segment files or hold handles open.
// Readers merge seg-*.jsonl and legacy .json files by Name on load, and
// SyncExternalRing merges external .json appends into a pinned RAM ring on
// external nudge/reread without disturbing the held segment writer.

var (
	// Segment rotation bounds and I/O seams (tests may override).
	ringSegmentEntries            = 500
	ringSegmentBytes        int64 = 1 << 20 // 1 MiB
	ringMaxSegments               = 16
	ringReadFile                  = wsstate.ReadFileOnce
	ringTruncate                  = os.Truncate
	ringAfterReadDirMissing func(dir string)
)

// SyncExternalRing merges any external legacy .json entries (or higher-seq
// segment files) written outside the pinned daemon writer into RAM without
// closing the held segment fd or rereading already-loaded segments.
func SyncExternalRing(dir string) {
	rm := pinnedRing(dir)
	if rm == nil {
		return
	}
	rm.mu.Lock()
	if rm.closed || !rm.loaded {
		rm.mu.Unlock()
		return
	}
	dirEntries, err := wsstate.ReadDir(rm.dir)
	if err != nil {
		rm.mu.Unlock()
		return
	}
	var newLegacy []string
	var newSegs []uint64
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if isRingEntryName(name) {
			if _, seen := rm.legacySet[name]; !seen {
				newLegacy = append(newLegacy, name)
			}
		} else if seq, ok := parseRingSegmentSeq(name); ok && seq > rm.segSeq {
			newSegs = append(newSegs, seq)
		}
	}
	if len(newLegacy) == 0 && len(newSegs) == 0 {
		rm.mu.Unlock()
		return
	}
	sort.Strings(newLegacy)
	sort.Slice(newSegs, func(i, j int) bool { return newSegs[i] < newSegs[j] })

	var added []RingRecord
	for _, name := range newLegacy {
		if rec, ok := readLegacyRingEntry(rm.dir, name); ok {
			added = append(added, rec)
			rm.legacyNames = append(rm.legacyNames, name)
			rm.legacySet[name] = struct{}{}
		}
	}
	for _, seq := range newSegs {
		recs, _, _, rerr := readSegmentFile(filepath.Join(rm.dir, ringSegmentName(seq)), false)
		if rerr != nil {
			continue
		}
		for _, rec := range recs {
			if rec.Name > rm.segMaxName {
				rm.segMaxName = rec.Name
			}
		}
		added = append(added, recs...)
		if seq > rm.segSeq {
			rm.segSeq = seq
			rm.forceRotate = true
		}
	}
	var evicted []string
	if len(added) > 0 {
		evicted = rm.insertRecordsLocked(added)
	}
	cleanDir := rm.dir
	rm.mu.Unlock()
	notifyRingObservers(cleanDir, added, evicted)
}

func (rm *ringMem) ensureLoadedLocked(cutTail bool) error {
	if rm.loaded {
		return nil
	}
	st, err := loadRingDir(rm.dir, cutTail)
	if err != nil {
		return err
	}
	rm.records = st.records
	rm.segments = st.segments
	rm.legacyNames = st.legacyNames
	rm.legacySet = make(map[string]struct{}, len(st.legacyNames))
	for _, name := range st.legacyNames {
		rm.legacySet[name] = struct{}{}
	}
	rm.segSeq = st.segSeq
	rm.segEntries = st.segEntries
	rm.segBytes = st.segBytes
	rm.segMaxName = st.segMaxName
	rm.tornTail = st.tornTail
	rm.forceRotate = st.forceRotate
	rm.loaded = true
	rm.ctx = seedCtxBreakdown(rm.dir, rm.records) // RAM only
	return nil
}

type loadedRing struct {
	records     []RingRecord
	segments    []ringSegMeta
	legacyNames []string
	segSeq      uint64
	segEntries  int
	segBytes    int64
	segMaxName  string
	tornTail    bool
	forceRotate bool
}

func parseRingNameStamp(name string) (time.Time, bool) {
	if !ValidRingName(name) {
		return time.Time{}, false
	}
	dash := strings.IndexByte(name, '-')
	if dash <= 0 {
		return time.Time{}, false
	}
	at, err := time.Parse(ringStampLayout, name[:dash])
	if err != nil {
		return time.Time{}, false
	}
	return at, true
}

func readSegmentFile(path string, cutTail bool) (records []RingRecord, validBytes int64, torn bool, err error) {
	records, _, validBytes, torn, err = readSegmentFileWithMeta(path, cutTail)
	return records, validBytes, torn, err
}

func readSegmentFileWithMeta(path string, cutTail bool) (records []RingRecord, prevMax string, validBytes int64, torn bool, err error) {
	raw, err := ringReadFile(path)
	if err != nil {
		return nil, "", 0, false, err
	}
	if len(raw) == 0 {
		return nil, "", 0, false, nil
	}
	if raw[len(raw)-1] != '\n' {
		lastNL := bytes.LastIndexByte(raw, '\n')
		if lastNL < 0 {
			raw = nil
			validBytes = 0
		} else {
			raw = raw[:lastNL+1]
			validBytes = int64(len(raw))
		}
		torn = true
	} else {
		validBytes = int64(len(raw))
	}
	offset := 0
	for offset < len(raw) {
		nl := bytes.IndexByte(raw[offset:], '\n')
		if nl < 0 {
			break
		}
		line := bytes.TrimSpace(raw[offset : offset+nl])
		offset += nl + 1
		if len(line) == 0 {
			continue
		}
		var item ringSegmentLine
		if err := json.Unmarshal(line, &item); err != nil {
			continue
		}
		at, ok := parseRingNameStamp(item.Name)
		if !ok {
			continue
		}
		if ValidRingName(item.PrevMax) && (prevMax == "" || item.PrevMax > prevMax) {
			prevMax = item.PrevMax
		}
		records = append(records, RingRecord{RingEntry: item.Entry, Name: item.Name, At: at})
	}
	if torn && cutTail {
		if terr := ringTruncate(path, validBytes); terr == nil {
			torn = false
		}
	}
	return records, prevMax, validBytes, torn, nil
}

func readSegmentNames(path string) ([]string, error) {
	raw, err := ringReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	if raw[len(raw)-1] != '\n' {
		lastNL := bytes.LastIndexByte(raw, '\n')
		if lastNL < 0 {
			return nil, nil
		}
		raw = raw[:lastNL+1]
	}
	var names []string
	offset := 0
	for offset < len(raw) {
		nl := bytes.IndexByte(raw[offset:], '\n')
		if nl < 0 {
			break
		}
		line := bytes.TrimSpace(raw[offset : offset+nl])
		offset += nl + 1
		if len(line) == 0 {
			continue
		}
		var item ringSegmentNameOnly
		if err := json.Unmarshal(line, &item); err != nil {
			continue
		}
		if _, ok := parseRingNameStamp(item.Name); !ok {
			continue
		}
		names = append(names, item.Name)
	}
	return names, nil
}

// loadRingDir reads all segment files and legacy .json files in dir once,
// merges them by Name, sorts ascending, and caps to RingHistoryCap.
// Non-ErrNotExist segment read errors are returned rather than silently
// dropping the newest segment and resetting segSeq to 0.
func loadRingDir(dir string, cutTail bool) (loadedRing, error) {
	return loadRingDirMode(dir, cutTail, false)
}

func loadRingDirMode(dir string, cutTail, strict bool) (loadedRing, error) {
	dirEntries, missing, err := readRingDirEntries(dir)
	if err != nil {
		return loadedRing{}, err
	}
	if missing {
		return loadedRing{}, nil
	}
	var segSeqs []uint64
	var legacy []string
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if seq, ok := parseRingSegmentSeq(name); ok {
			segSeqs = append(segSeqs, seq)
		} else if isRingEntryName(name) {
			legacy = append(legacy, name)
		}
	}
	sort.Slice(segSeqs, func(i, j int) bool { return segSeqs[i] < segSeqs[j] })
	sort.Strings(legacy)

	byName := make(map[string]RingRecord, len(legacy))
	segments := make([]ringSegMeta, 0, len(segSeqs))
	var lastSeq uint64
	var lastEntries int
	var lastBytes int64
	var segMaxName string
	var lastTorn bool
	var forceRotate bool

	for i, seq := range segSeqs {
		path := filepath.Join(dir, ringSegmentName(seq))
		isNewest := i == len(segSeqs)-1
		recs, size, torn, rerr := readSegmentFile(path, cutTail && isNewest)
		if rerr != nil {
			if errors.Is(rerr, fs.ErrNotExist) && !strict {
				if isNewest {
					// Preserve monotonic sequence so we never reopen seg-1.
					lastSeq = seq
					forceRotate = true
				}
				continue
			}
			return loadedRing{}, fmt.Errorf("read conversation ring segment %s: %w", ringSegmentName(seq), rerr)
		}
		segments = append(segments, ringSegMeta{seq: seq, count: len(recs)})
		for _, rec := range recs {
			if rec.Name > segMaxName {
				segMaxName = rec.Name
			}
			if _, exists := byName[rec.Name]; !exists {
				byName[rec.Name] = rec
			}
		}
		if isNewest {
			lastSeq = seq
			lastEntries = len(recs)
			lastBytes = size
			lastTorn = torn
		}
	}

	// Only read at most the newest RingHistoryCap legacy files that are not
	// already covered by segment entries.
	legacyToRead := legacy
	if len(legacyToRead) > RingHistoryCap {
		legacyToRead = legacyToRead[len(legacyToRead)-RingHistoryCap:]
	}
	for _, name := range legacyToRead {
		if _, exists := byName[name]; exists {
			continue
		}
		if rec, ok := readLegacyRingEntry(dir, name); ok {
			byName[name] = rec
		} else if strict {
			return loadedRing{}, fmt.Errorf("incomplete conversation ring: cannot read legacy entry %s", name)
		}
	}

	records := make([]RingRecord, 0, len(byName))
	for _, rec := range byName {
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Name < records[j].Name })
	if len(records) > RingHistoryCap {
		records = records[len(records)-RingHistoryCap:]
	}

	return loadedRing{
		records:     records,
		segments:    segments,
		legacyNames: legacy,
		segSeq:      lastSeq,
		segEntries:  lastEntries,
		segBytes:    lastBytes,
		segMaxName:  segMaxName,
		tornTail:    lastTorn,
		forceRotate: forceRotate,
	}, nil
}

func makeRingName(entry RingEntry) (string, time.Time, error) {
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", time.Time{}, err
	}
	stamp := entry.ringStamp
	if stamp.IsZero() {
		stamp = nextRingStamp()
	}
	stamp = stamp.UTC()
	name := stamp.Format(ringStampLayout) + "-" + hex.EncodeToString(suffix[:]) + ".json"
	return name, stamp, nil
}

// CopyRingUnion snapshots the retained records from two rings into a fresh
// directory. Keep an existing layout when either source already holds the
// union. Rewrite diverged histories using the usual bounded segment writer.
func CopyRingUnion(dest, archived, live string) error {
	saved, err := loadRingDir(archived, false)
	if err != nil {
		return err
	}
	current, err := loadRingDir(live, false)
	if err != nil {
		return err
	}
	byName := make(map[string]RingRecord, len(saved.records)+len(current.records))
	for _, rec := range current.records {
		byName[rec.Name] = rec
	}
	for _, rec := range saved.records {
		byName[rec.Name] = rec
	}
	switch {
	case len(byName) == 0:
		return nil
	case len(byName) == len(saved.records):
		return os.CopyFS(dest, os.DirFS(archived))
	case len(byName) == len(current.records):
		return os.CopyFS(dest, os.DirFS(live))
	}
	records := make([]RingRecord, 0, len(byName))
	for _, rec := range byName {
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Name < records[j].Name })
	if len(records) > RingHistoryCap {
		records = records[len(records)-RingHistoryCap:]
	}
	writer := ringMem{dir: dest}
	_, err = writer.appendRecordsLocked(records)
	return errors.Join(err, writer.close())
}

func encodeSegmentLinesInto(buf *bytes.Buffer, records []RingRecord, prevMax string) error {
	buf.Reset()
	if len(records) == 0 {
		return nil
	}
	est := len(prevMax)
	if est > 0 {
		est += 16 // ,"prevMax":"..."
	}
	for i := range records {
		rec := &records[i]
		// JSON framing overhead for name, entry, kind, and optional scalar keys.
		est += 96 + len(rec.Name) + len(rec.Kind) + len(rec.Origin) +
			len(rec.Cause) + len(rec.Source) + len(rec.Caption) +
			len(rec.Text) + len(rec.Reason) + len(rec.Direction) +
			len(rec.Peer) + len(rec.Title) + len(rec.HistoryKey) +
			len(rec.Trigger) + len(rec.Command)
		if pd := rec.PermissionDenial; pd != nil {
			est += 112 + len(pd.Tool) + len(pd.ToolUseID) + len(pd.Command) +
				len(pd.ReasonType) + len(pd.Reason) + len(pd.Message) +
				len(pd.ChildID) + len(pd.ChildLabel)
		}
		if t := rec.Tools; t != nil {
			est += 96 + len(t.Tools)*48 + len(t.Batches)*64
			if t.Usage != nil {
				est += 96
			}
		}
		if c := rec.Card; c != nil {
			est += 48 + len(c.Store) + len(c.Alias) + len(c.Title)
		}
		if u := rec.UI; u != nil {
			est += 48 + len(u.Op) + len(u.Arg) + len(u.Comment)
		}
		if n := rec.Notice; n != nil {
			est += 48 + len(n.Kind) + len(n.Text)
		}
		if sh := rec.SummaryHistory; sh != nil {
			est += 48 + len(sh.Commit) + len(sh.Requests)*64
		}
	}
	buf.Grow(est)
	enc := json.NewEncoder(buf)
	var line ringSegmentLine
	for i := range records {
		line.Name = records[i].Name
		line.Entry = records[i].RingEntry
		if i == 0 && prevMax != "" {
			line.PrevMax = prevMax
		} else {
			line.PrevMax = ""
		}
		if err := enc.Encode(&line); err != nil {
			return err
		}
	}
	return nil
}

func encodeSegmentLines(records []RingRecord, prevMax string) ([]byte, error) {
	var buf bytes.Buffer
	if err := encodeSegmentLinesInto(&buf, records, prevMax); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (rm *ringMem) releaseEncodeBufLocked() {
	if rm.encodeBuf.Cap() > ringEncodeBufMaxCap {
		rm.encodeBuf = bytes.Buffer{}
		return
	}
	rm.encodeBuf.Reset()
}

func (rm *ringMem) openSegmentLocked(seq uint64) error {
	if err := os.MkdirAll(rm.dir, 0o700); err != nil {
		return fmt.Errorf("create conversation ring: %w", err)
	}
	path := filepath.Join(rm.dir, ringSegmentName(seq))
	f, err := wsstate.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open conversation ring segment: %w", err)
	}
	rm.file = f
	rm.segSeq = seq
	rm.idle.opened(&rm.mu, rm.closeAppendLocked)
	return nil
}

// closeAppendLocked releases only the append handle, preserving RAM, context,
// pins and segment recovery state so the next append can reopen lazily.
func (rm *ringMem) closeAppendLocked() error {
	var err error
	if rm.file != nil {
		err = rm.file.Close()
		rm.file = nil
	}
	rm.idle.closed()
	return err
}

func (rm *ringMem) ensureWriterLocked() error {
	if rm.file != nil {
		return nil
	}
	if rm.segSeq == 0 {
		if err := rm.openSegmentLocked(1); err != nil {
			return err
		}
		rm.segments = append(rm.segments, ringSegMeta{seq: 1, count: 0})
		rm.segEntries = 0
		rm.segBytes = 0
		return nil
	}
	// If the newest segment disappeared or is already at/above rotation bounds,
	// open a fresh segment rather than appending past the bound.
	if rm.forceRotate || rm.segEntries >= ringSegmentEntries || rm.segBytes >= ringSegmentBytes {
		rm.forceRotate = false
		rm.tornTail = false
		return rm.rotateLocked(true)
	}
	if rm.tornTail {
		if err := ringTruncate(filepath.Join(rm.dir, ringSegmentName(rm.segSeq)), rm.segBytes); err != nil {
			// Cannot safely truncate the torn tail: rotate to a fresh segment
			// so the next append is never glued onto a partial line.
			rm.tornTail = false
			return rm.rotateLocked(true)
		}
		rm.tornTail = false
	}
	return rm.openSegmentLocked(rm.segSeq)
}

func (rm *ringMem) rotateLocked(openNew bool) error {
	_ = rm.closeAppendLocked()
	nextSeq := rm.segSeq + 1
	if openNew {
		if err := rm.openSegmentLocked(nextSeq); err != nil {
			return err
		}
		rm.segments = append(rm.segments, ringSegMeta{seq: nextSeq, count: 0})
		rm.segEntries = 0
		rm.segBytes = 0
	}
	rm.pruneOldSegmentsLocked()
	return nil
}

func (rm *ringMem) pruneOldSegmentsLocked() {
	total := 0
	for _, s := range rm.segments {
		total += s.count
	}
	for len(rm.segments) > 1 && (total-rm.segments[0].count >= RingHistoryCap || len(rm.segments) > ringMaxSegments) {
		oldest := rm.segments[0]
		_ = os.Remove(filepath.Join(rm.dir, ringSegmentName(oldest.seq)))
		total -= oldest.count
		rm.segments = rm.segments[1:]
	}
	if len(rm.legacyNames) > 0 && len(rm.records) >= RingHistoryCap {
		cutoff := rm.records[0].Name
		kept := rm.legacyNames[:0]
		for _, name := range rm.legacyNames {
			if name < cutoff {
				_ = os.Remove(filepath.Join(rm.dir, name))
				delete(rm.legacySet, name)
			} else {
				kept = append(kept, name)
			}
		}
		rm.legacyNames = kept
	}
}

func (rm *ringMem) insertRecordsLocked(recs []RingRecord) []string {
	needSort := false
	for _, rec := range recs {
		if len(rm.records) > 0 && rec.Name <= rm.records[len(rm.records)-1].Name {
			needSort = true
		}
		rm.records = append(rm.records, rec)
	}
	if needSort {
		sort.Slice(rm.records, func(i, j int) bool { return rm.records[i].Name < rm.records[j].Name })
		dedup := rm.records[:0]
		for i, rec := range rm.records {
			if i > 0 && rec.Name == dedup[len(dedup)-1].Name {
				continue
			}
			dedup = append(dedup, rec)
		}
		clear(rm.records[len(dedup):])
		rm.records = dedup
	}
	var evicted []string
	if len(rm.records) > RingHistoryCap {
		drop := len(rm.records) - RingHistoryCap
		evicted = make([]string, drop)
		for i := 0; i < drop; i++ {
			evicted[i] = rm.records[i].Name
		}
		copy(rm.records, rm.records[drop:])
		clear(rm.records[RingHistoryCap:])
		rm.records = rm.records[:RingHistoryCap]
		if cap(rm.records) > 2*RingHistoryCap {
			shrunk := make([]RingRecord, RingHistoryCap)
			copy(shrunk, rm.records)
			rm.records = shrunk
		}
	}
	if len(recs) > 0 {
		rm.gen++
	}
	return evicted
}

func (rm *ringMem) appendRecordsLocked(records []RingRecord) ([]string, error) {
	_, evicted, err := rm.appendRecordsNLocked(records)
	return evicted, err
}

// appendRecordsNLocked is appendRecordsLocked that also reports how many
// leading records were committed (to disk and RAM) before any error.
func (rm *ringMem) appendRecordsNLocked(records []RingRecord) (int, []string, error) {
	var evicted []string
	pos := 0
	for pos < len(records) {
		if err := rm.ensureWriterLocked(); err != nil {
			return pos, evicted, err
		}
		room := ringSegmentEntries - rm.segEntries
		if room <= 0 {
			if err := rm.rotateLocked(true); err != nil {
				return pos, evicted, err
			}
			room = ringSegmentEntries
		}
		chunk := records[pos:]
		if len(chunk) > room {
			chunk = chunk[:room]
		}
		var prevMax string
		if rm.segEntries == 0 && rm.segSeq > 1 {
			prevMax = rm.segMaxName
		}
		if err := encodeSegmentLinesInto(&rm.encodeBuf, chunk, prevMax); err != nil {
			rm.releaseEncodeBufLocked()
			return pos, evicted, err
		}
		n, werr := rm.file.Write(rm.encodeBuf.Bytes())
		rm.releaseEncodeBufLocked()
		rm.idle.noteUse()
		if werr != nil {
			if n > 0 {
				if terr := rm.file.Truncate(rm.segBytes); terr != nil {
					rm.tornTail = true
				}
			}
			_ = rm.closeAppendLocked()
			return pos, evicted, fmt.Errorf("write conversation ring segment: %w", werr)
		}
		rm.segEntries += len(chunk)
		rm.segBytes += int64(n)
		for _, rec := range chunk {
			if rec.Name > rm.segMaxName {
				rm.segMaxName = rec.Name
			}
		}
		if len(rm.segments) > 0 {
			rm.segments[len(rm.segments)-1].count += len(chunk)
		}
		if dropped := rm.insertRecordsLocked(chunk); len(dropped) > 0 {
			evicted = append(evicted, dropped...)
		}
		pos += len(chunk)
		if rm.segEntries >= ringSegmentEntries || rm.segBytes >= ringSegmentBytes {
			if err := rm.rotateLocked(pos < len(records)); err != nil {
				return pos, evicted, err
			}
		}
	}
	return pos, evicted, nil
}

// writeLegacyRingRaw writes one atomic owner-only per-entry .json file and
// immediately closes its handle (used by unpinned/external writers so they
// never contend on segment files or leave handles open).
func writeLegacyRingRaw(dir, name string, raw []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create conversation ring: %w", err)
	}
	tmp, err := wsstate.CreateTemp(dir, ".ring-*.tmp")
	if err != nil {
		return fmt.Errorf("write conversation ring: %w", err)
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write conversation ring: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write conversation ring: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write conversation ring: %w", err)
	}
	wsstate.CountFileIO("atomic_replace")
	if err := os.Rename(tmpPath, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write conversation ring: %w", err)
	}
	return nil
}

// trimLegacyRing removes only surplus legacy .json files past RingHistoryCap,
// never touching seg-*.jsonl segment files owned by a daemon writer.
func trimLegacyRing(dir string) []string {
	entries, err := wsstate.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, de := range entries {
		if !de.IsDir() && isRingEntryName(de.Name()) {
			names = append(names, de.Name())
		}
	}
	if len(names) <= RingHistoryCap {
		return nil
	}
	sort.Strings(names)
	dropped := names[:len(names)-RingHistoryCap]
	evicted := make([]string, 0, len(dropped))
	for _, name := range dropped {
		_ = os.Remove(filepath.Join(dir, name))
		evicted = append(evicted, name)
	}
	return evicted
}

func readRingByName(dir, name string) (RingRecord, bool) {
	if _, ok := parseRingNameStamp(name); !ok {
		return RingRecord{}, false
	}
	if rm := pinnedRing(dir); rm != nil {
		rm.mu.Lock()
		defer rm.mu.Unlock()
		if !rm.closed {
			if err := rm.ensureLoadedLocked(false); err != nil {
				return RingRecord{}, false
			}
			idx := sort.Search(len(rm.records), func(i int) bool { return rm.records[i].Name >= name })
			if idx < len(rm.records) && rm.records[idx].Name == name {
				return rm.records[idx], true
			}
			return RingRecord{}, false
		}
	}
	clean := filepath.Clean(dir)
	// Fast path: unpinned legacy entry file exists directly by name.
	if rec, ok := readLegacyRingEntry(clean, name); ok {
		return rec, true
	}
	// Otherwise scan only segment files newest-first, stopping on match.
	dirEntries, err := wsstate.ReadDir(clean)
	if err != nil {
		return RingRecord{}, false
	}
	var segSeqs []uint64
	for _, de := range dirEntries {
		if !de.IsDir() {
			if seq, ok := parseRingSegmentSeq(de.Name()); ok {
				segSeqs = append(segSeqs, seq)
			}
		}
	}
	sort.Slice(segSeqs, func(i, j int) bool { return segSeqs[i] < segSeqs[j] })
	for i := len(segSeqs) - 1; i >= 0; i-- {
		recs, _, _, rerr := readSegmentFile(filepath.Join(clean, ringSegmentName(segSeqs[i])), false)
		if rerr != nil {
			continue
		}
		for _, rec := range recs {
			if rec.Name == name {
				return rec, true
			}
		}
	}
	return RingRecord{}, false
}

// readRingByNames is readRingByName for many names with one directory listing
// and at most one decode per segment. Precedence matches readRingByName: a
// legacy per-entry file, then the newest segment holding the name.
func readRingByNames(dir string, names []string) []RingRecord {
	want := make(map[string]struct{}, len(names))
	for _, name := range names {
		if _, ok := parseRingNameStamp(name); ok {
			want[name] = struct{}{}
		}
	}
	if len(want) == 0 {
		return nil
	}
	found := make(map[string]RingRecord, len(want))
	ordered := func() []RingRecord {
		out := make([]RingRecord, 0, len(found))
		for _, name := range names {
			if rec, ok := found[name]; ok {
				out = append(out, rec)
				delete(found, name)
			}
		}
		return out
	}
	if rm := pinnedRing(dir); rm != nil {
		rm.mu.Lock()
		if !rm.closed {
			defer rm.mu.Unlock()
			if err := rm.ensureLoadedLocked(false); err != nil {
				return nil
			}
			for name := range want {
				idx := sort.Search(len(rm.records), func(i int) bool { return rm.records[i].Name >= name })
				if idx < len(rm.records) && rm.records[idx].Name == name {
					found[name] = rm.records[idx]
				}
			}
			return ordered()
		}
		rm.mu.Unlock()
	}
	clean := filepath.Clean(dir)
	dirEntries, err := wsstate.ReadDir(clean)
	if err != nil {
		return nil
	}
	var segSeqs []uint64
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		if seq, ok := parseRingSegmentSeq(de.Name()); ok {
			segSeqs = append(segSeqs, seq)
		} else if _, ok := want[de.Name()]; ok {
			if rec, ok := readLegacyRingEntry(clean, de.Name()); ok {
				found[de.Name()] = rec
			}
		}
	}
	sort.Slice(segSeqs, func(i, j int) bool { return segSeqs[i] < segSeqs[j] })
	for i := len(segSeqs) - 1; i >= 0 && len(found) < len(want); i-- {
		recs, prevMax, _, _, rerr := readSegmentFileWithMeta(filepath.Join(clean, ringSegmentName(segSeqs[i])), false)
		if rerr != nil {
			continue
		}
		for _, rec := range recs {
			if _, ok := want[rec.Name]; !ok {
				continue
			}
			if _, ok := found[rec.Name]; !ok {
				found[rec.Name] = rec
			}
		}
		// prevMax bounds every earlier segment's names: stop once each name
		// still missing sorts above it.
		if prevMax == "" {
			continue
		}
		earlier := false
		for name := range want {
			if _, ok := found[name]; !ok && name <= prevMax {
				earlier = true
				break
			}
		}
		if !earlier {
			break
		}
	}
	return ordered()
}

// readRingDirEntries lists dir with zero extra I/O on the happy path.
// Windows may report an existing regular file as fs.ErrNotExist from ReadDir,
// so ErrNotExist is disambiguated with Stat; if a concurrent writer created
// dir between ReadDir and Stat, ReadDir is retried once instead of returning
// the stale ErrNotExist.
func readRingDirEntries(dir string) ([]os.DirEntry, bool, error) {
	dirEntries, err := wsstate.ReadDir(dir)
	if err == nil {
		return dirEntries, false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	if hook := ringAfterReadDirMissing; hook != nil {
		hook(dir)
	}
	info, statErr := wsstate.Stat(dir)
	if errors.Is(statErr, fs.ErrNotExist) {
		return nil, true, nil
	}
	if statErr != nil {
		return nil, false, statErr
	}
	if !info.IsDir() {
		return nil, false, err
	}
	dirEntries, retryErr := wsstate.ReadDir(dir)
	if retryErr == nil {
		return dirEntries, false, nil
	}
	if errors.Is(retryErr, fs.ErrNotExist) {
		if _, checkErr := wsstate.Stat(dir); errors.Is(checkErr, fs.ErrNotExist) {
			return nil, true, nil
		}
	}
	return nil, false, retryErr
}
