package wsauditstore

import "path/filepath"

// remainingRaw reuses an existing failure/removal relist for inventory deltas.
// No successful append or interactive read uses this path.
func (s *Store) remainingRaw(info *sessionInfo) (int64, error) {
	segs, _, err := listSegments(filepath.Join(s.opts.Root, info.dir))
	var size int64
	for _, seg := range segs {
		size += seg.size
	}
	s.segments.syncRaw(info.dir, info.session, segs)
	return size, err
}
