package wsauditstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
)

// rawHeaderKey identifies one RAW segment representation within an active
// validation pass. It omits session revision and generation so freezing or
// appending to a sibling segment does not invalidate unchanged siblings during
// the same pass.
type rawHeaderKey struct {
	seq    uint64
	seal   int64
	size   int64
	sealed bool
}

type rawHeaderEntry struct {
	key     rawHeaderKey
	session string
	history *historyEvidence
}

// verifiedArchiveKey identifies a RAW+archive pair proven byte-identical by
// verifyArchive within the active validation pass. Only clean verification
// successes are stored, and proofs expire when the pass closes.
type verifiedArchiveKey struct {
	id          segmentIdentity
	rawSize     int64
	archiveName string
	archiveSize int64
}

// rawHeaderCache is writer-owned, RAM-only, and pass-scoped: it never survives
// Open or a destructive retention/freeze/reconcile pass boundary. Entries are
// only read or stored while depth > 0; closing the outermost pass clears
// info.retentionHeaders so external in-place rewrites are always detected on
// the next pass. Unreadable, corrupt, or newer-format segments are never cached
// and always fail closed.
type rawHeaderCache struct {
	depth    int
	raw      map[uint64]rawHeaderEntry
	verified map[uint64]verifiedArchiveKey
}

func makeRawHeaderKey(seg retainedSegment) rawHeaderKey {
	return rawHeaderKey{
		seq:    seg.id.seq,
		seal:   seg.id.seal,
		size:   seg.rawSize,
		sealed: seg.sealed,
	}
}

func makeVerifiedArchiveKey(seg retainedSegment) verifiedArchiveKey {
	return verifiedArchiveKey{
		id:          seg.id,
		rawSize:     seg.rawSize,
		archiveName: seg.archiveName,
		archiveSize: seg.archiveSize,
	}
}

// beginValidationPass opens a writer-owned validation scope for info. The
// outermost call starts fresh with an empty cache; nested calls share that
// pass's proofs; closing the outermost scope clears info.retentionHeaders.
func (info *sessionInfo) beginValidationPass() func() {
	if info == nil {
		return func() {}
	}
	c := info.retentionHeaders
	if c == nil || c.depth <= 0 {
		c = &rawHeaderCache{depth: 1}
		info.retentionHeaders = c
	} else {
		c.depth++
	}
	return func() {
		if info.retentionHeaders != c {
			return
		}
		c.depth--
		if c.depth <= 0 {
			info.retentionHeaders = nil
		}
	}
}

func (s *Store) beginValidationPass(infos []*sessionInfo) func() {
	ends := make([]func(), 0, len(infos))
	for _, info := range infos {
		if info != nil {
			ends = append(ends, info.beginValidationPass())
		}
	}
	return func() {
		for i := len(ends) - 1; i >= 0; i-- {
			ends[i]()
		}
	}
}

func (info *sessionInfo) activeHeaderCache() *rawHeaderCache {
	c := info.retentionHeaders
	if c == nil || c.depth <= 0 {
		return nil
	}
	return c
}

func (info *sessionInfo) cachedRawHeader(seg retainedSegment) (rawHeaderEntry, bool) {
	c := info.activeHeaderCache()
	if !seg.raw || c == nil || c.raw == nil {
		return rawHeaderEntry{}, false
	}
	entry, ok := c.raw[seg.id.seq]
	if !ok || entry.key != makeRawHeaderKey(seg) {
		return rawHeaderEntry{}, false
	}
	return entry, true
}

func (info *sessionInfo) forgetRawHeader(seq uint64) {
	if info.retentionHeaders == nil {
		return
	}
	delete(info.retentionHeaders.raw, seq)
	delete(info.retentionHeaders.verified, seq)
}

func (info *sessionInfo) pruneRawHeaders(entries []retainedSegment) {
	c := info.activeHeaderCache()
	if c == nil || (len(c.raw) == 0 && len(c.verified) == 0) {
		return
	}
	liveRaw := make(map[uint64]rawHeaderKey, len(entries))
	liveVerified := make(map[uint64]verifiedArchiveKey, len(entries))
	for _, seg := range entries {
		if !seg.raw {
			continue
		}
		liveRaw[seg.id.seq] = makeRawHeaderKey(seg)
		if seg.archiveName != "" {
			liveVerified[seg.id.seq] = makeVerifiedArchiveKey(seg)
		}
	}
	for seq, entry := range c.raw {
		if key, ok := liveRaw[seq]; !ok || key != entry.key {
			delete(c.raw, seq)
		}
	}
	for seq, key := range c.verified {
		if live, ok := liveVerified[seq]; !ok || live != key {
			delete(c.verified, seq)
		}
	}
}

// parseRawHeader validates one segment head buffer against the current ring
// schema. A newer-format or unreadable-version header reports newer=true so
// callers fail closed with ErrNewerFormat.
func parseRawHeader(head []byte, dir string) (session string, history *historyEvidence, newer bool, err error) {
	if headNewer(head) {
		return "", nil, true, ErrNewerFormat
	}
	nl := bytes.IndexByte(head, '\n')
	if nl < 0 {
		return "", nil, false, errors.New("segment header is incomplete")
	}
	var ln line
	if err := json.Unmarshal(head[:nl], &ln); err != nil {
		return "", nil, false, err
	}
	if ln.T != lineHeader || ln.V != RingSchemaVersion || ln.State == nil || ln.Session == "" || sessionDirName(ln.Session) != dir {
		return "", nil, false, errors.New("segment has an unreadable or unsupported header")
	}
	return ln.Session, cloneHistory(ln.State.History), false, nil
}

// validateRawHeader verifies one RAW segment's header, reusing a proof from
// the active validation pass when the segment's inventory identity matches.
// Outside an active pass it always reads disk fresh and stores nothing.
// Errors, corrupt headers, and newer formats are never cached and fail closed.
func (s *Store) validateRawHeader(info *sessionInfo, seg retainedSegment) (rawHeaderEntry, error) {
	if !seg.raw {
		return rawHeaderEntry{}, errors.New("segment is not RAW")
	}
	if entry, ok := info.cachedRawHeader(seg); ok {
		return entry, nil
	}
	path := filepath.Join(s.opts.Root, info.dir, segmentName(seg.id.seq))
	head, err := readHead(path, int(HeaderBound)+1)
	if err != nil {
		info.forgetRawHeader(seg.id.seq)
		if info.ring == nil {
			s.logf("session %s: cannot read its segment headers: %v; it is not removed automatically", info.dir, err)
		}
		return rawHeaderEntry{}, err
	}
	session, history, newer, err := parseRawHeader(head, info.dir)
	if err != nil {
		info.forgetRawHeader(seg.id.seq)
		if newer {
			info.newer = true
		}
		return rawHeaderEntry{}, err
	}
	entry := rawHeaderEntry{
		key:     makeRawHeaderKey(seg),
		session: session,
		history: history,
	}
	if c := info.activeHeaderCache(); c != nil {
		if c.raw == nil {
			c.raw = make(map[uint64]rawHeaderEntry)
		}
		c.raw[seg.id.seq] = entry
	}
	return entry, nil
}

// verifyArchiveCached runs verifyArchive unless this exact RAW+archive pair was
// already proven byte-identical during the active validation pass. Outside an
// active pass it always verifies fresh and stores nothing. Failures are never cached.
func (s *Store) verifyArchiveCached(info *sessionInfo, seg retainedSegment, raw string) error {
	if !seg.raw || seg.archiveName == "" {
		return errors.New("segment has no archive to verify")
	}
	key := makeVerifiedArchiveKey(seg)
	if c := info.activeHeaderCache(); c != nil && c.verified != nil {
		if cached, ok := c.verified[seg.id.seq]; ok && cached == key {
			return nil
		}
	}
	if err := s.verifyArchive(seg, raw); err != nil {
		if c := info.retentionHeaders; c != nil {
			delete(c.verified, seg.id.seq)
		}
		return err
	}
	if c := info.activeHeaderCache(); c != nil {
		if c.verified == nil {
			c.verified = make(map[uint64]verifiedArchiveKey)
		}
		c.verified[seg.id.seq] = key
	}
	return nil
}
