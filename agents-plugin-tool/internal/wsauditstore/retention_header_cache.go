package wsauditstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
)

// rawHeaderKey identifies one immutable RAW segment representation in
// inventory. It omits session revision and generation so freezing or appending
// to a sibling segment does not invalidate unchanged RAW headers.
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
// verifyArchive in this process. Only clean verification successes are stored.
type verifiedArchiveKey struct {
	id          segmentIdentity
	rawSize     int64
	archiveName string
	archiveSize int64
}

// rawHeaderCache is writer-owned, RAM-only, and never survives Open. It stores
// positive validations only; unreadable, corrupt, or newer-format segments are
// never cached and always fail closed.
type rawHeaderCache struct {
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

func (info *sessionInfo) headerCache() *rawHeaderCache {
	if info.retentionHeaders == nil {
		info.retentionHeaders = &rawHeaderCache{}
	}
	return info.retentionHeaders
}

func (info *sessionInfo) cachedRawHeader(seg retainedSegment) (rawHeaderEntry, bool) {
	if !seg.raw || info.retentionHeaders == nil || info.retentionHeaders.raw == nil {
		return rawHeaderEntry{}, false
	}
	entry, ok := info.retentionHeaders.raw[seg.id.seq]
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
	c := info.retentionHeaders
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

// validateRawHeader verifies one RAW segment's header, returning the cached
// validation when the segment's immutable inventory identity is unchanged.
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
	c := info.headerCache()
	if c.raw == nil {
		c.raw = make(map[uint64]rawHeaderEntry)
	}
	c.raw[seg.id.seq] = entry
	return entry, nil
}

// verifyArchiveCached runs verifyArchive unless this exact RAW+archive pair was
// already proven byte-identical in this process. Failures are never cached.
func (s *Store) verifyArchiveCached(info *sessionInfo, seg retainedSegment, raw string) error {
	if !seg.raw || seg.archiveName == "" {
		return errors.New("segment has no archive to verify")
	}
	key := makeVerifiedArchiveKey(seg)
	if c := info.retentionHeaders; c != nil && c.verified != nil {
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
	c := info.headerCache()
	if c.verified == nil {
		c.verified = make(map[uint64]verifiedArchiveKey)
	}
	c.verified[seg.id.seq] = key
	return nil
}
