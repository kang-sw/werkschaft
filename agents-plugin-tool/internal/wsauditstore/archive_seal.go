package wsauditstore

import (
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

var sealSegmentTime = func(path string, at time.Time) error {
	wsstate.CountFileIO("chtimes")
	return os.Chtimes(path, at, at)
}

func (s *Store) attachSegmentInventory(info *sessionInfo, r *ring) {
	r.invalidatePages = func() { s.clearPageReads(info, false) }
	r.seal = func(seg *segment) {
		at := s.opts.Now().Truncate(100 * time.Nanosecond)
		// Persist the generation identity once, at rotation, so startup can
		// match a committed gzip to the exact RAW file without a sidecar.
		if err := sealSegmentTime(filepath.Join(r.dir, segmentName(seg.seq)), at); err != nil {
			seg.modified = time.Time{}
			s.logf("session %s: cannot seal segment %d: %v", info.dir, seg.seq, err)
			return
		}
		seg.modified = at
	}
}
