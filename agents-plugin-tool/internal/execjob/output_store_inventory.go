package execjob

import "database/sql"

// retainedColdBytes publishes retained uncompressed ChunkMeta.Size bytes. It
// never waits for a writer or GC, and remains zero if accounting is unavailable.
func (s *SQLiteColdOutputStore) retainedColdBytes() int64 {
	return s.coldBytes.Load()
}

// seedColdBytes runs only before the store escapes open. Diagnostic failures
// must not quarantine or disable otherwise usable cold history.
func (s *SQLiteColdOutputStore) seedColdBytes() {
	var total int64
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(size),0) FROM exec_output_chunks`).Scan(&total); err != nil {
		s.opts.Logf("cold output byte inventory unavailable: %v", err)
		return
	}
	s.coldBytes.Store(total)
	s.coldBytesValid = true
}

// coldByteDelta belongs to one transaction attempt. Scoped reads see preceding
// mutations in that transaction, including repeated upsert or deletion keys.
type coldByteDelta struct {
	bytes int64
	valid bool
	err   error
}

func (d *coldByteDelta) size(tx *sql.Tx, where string, args ...any) int64 {
	if !d.valid {
		return 0
	}
	var size int64
	if err := tx.QueryRow(`SELECT COALESCE(SUM(size),0) FROM exec_output_chunks WHERE `+where, args...).Scan(&size); err != nil {
		d.valid = false
		d.err = err
	}
	return size
}

func deleteColdChunks(tx *sql.Tx, delta *coldByteDelta, where string, args ...any) error {
	delta.bytes -= delta.size(tx, where, args...)
	_, err := tx.Exec(`DELETE FROM exec_output_chunks WHERE `+where, args...)
	return err
}

// publishColdBytes runs under the store mutex after each committed transaction,
// so earlier GC deletions stay visible even if a later GC step fails. A failed
// diagnostic query only disables accounting, never the underlying mutation.
func (s *SQLiteColdOutputStore) publishColdBytes(delta coldByteDelta) {
	if !delta.valid {
		s.coldBytesValid = false
		s.coldBytes.Store(0)
		if delta.err != nil {
			s.opts.Logf("cold output byte inventory unavailable: %v", delta.err)
		}
		return
	}
	s.coldBytes.Add(delta.bytes)
}
