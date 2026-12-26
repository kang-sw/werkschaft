package wsauditstore

import "time"

// ScanBound is how much of a session's archived history one ReadPage may read.
type ScanBound uint8

const (
	// ScanBudgeted stops an archive-inclusive scan at the scan budget and marks
	// the page Incomplete. It is the zero value, so a caller that states no bound
	// cannot scan every archive.
	ScanBudgeted ScanBound = iota
	// ScanWholeHistory reads every archive the query needs, for callers that
	// take an empty page as proof of absence.
	ScanWholeHistory
)

const (
	// scanBudgetArchives and scanBudgetBytes bound the archives one page scan
	// opens for metadata past its cursor, and what it inflates from them.
	scanBudgetArchives = 8
	scanBudgetBytes    = 128 << 20
	// lineCaptureBytes bounds the archived lines one page attempt keeps for
	// decoding when the query sets no MaxBytes.
	lineCaptureBytes = 8 << 20
	// sinceSealMargin allows for clock differences between event times and seals.
	sinceSealMargin = 5 * time.Minute
)

// scanBudget belongs to one page attempt. It is checked before an open, so the
// first archive always completes.
type scanBudget struct {
	unbounded bool
	archives  int
	bytes     int64
	opened    int
	inflated  int64
}

func (s *Store) newScanBudget(q EventReadQuery) *scanBudget {
	b := &scanBudget{unbounded: q.Scan == ScanWholeHistory, archives: scanBudgetArchives, bytes: scanBudgetBytes}
	if s.opts.scanArchives > 0 {
		b.archives = s.opts.scanArchives
	}
	if s.opts.scanInflatedBytes > 0 {
		b.bytes = s.opts.scanInflatedBytes
	}
	return b
}

func (s *Store) lineCaptureBudget(q EventReadQuery) int64 {
	if q.MaxBytes > 0 {
		return q.MaxBytes
	}
	if s.opts.lineCaptureBytes > 0 {
		return s.opts.lineCaptureBytes
	}
	return lineCaptureBytes
}

func (b *scanBudget) allows() bool {
	return b.unbounded || (b.opened < b.archives && b.inflated < b.bytes)
}

func (b *scanBudget) spend(o ReadStats) {
	b.opened += o.ArchivesOpened
	b.inflated += o.BytesInflated
}

// sealedBeforeSince reports that no event of an archive can match q.Since: a
// seal is stamped at or after the segment's last write. An unknown seal proves
// nothing.
func sealedBeforeSince(seg retainedSegment, q EventReadQuery) bool {
	return q.Scan == ScanBudgeted && q.Since != nil && seg.id.seal != 0 && seg.sealTime().Add(sinceSealMargin).Before(*q.Since)
}
