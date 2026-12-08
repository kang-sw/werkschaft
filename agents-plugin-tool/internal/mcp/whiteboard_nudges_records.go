package mcp

import (
	"errors"
	"io/fs"
	"path/filepath"
)

// initialIdentity is pre-lock evidence. The delivery closure keeps identity's
// uncached, sharing-violation-retrying read immediately before enqueue.
func (n *WhiteboardNudges) initialIdentity(t nudgeTarget) (sessionRecord, bool) {
	if n.records == nil {
		return n.identity(t)
	}
	d := n.dirs()
	r, _, err := loadRecordWith(d, t.key, partKey, nil, n.records.cache(d).read)
	return r, err == nil && r.Scope == string(roleLead) && r.Parent == "" && r.Root == t.root && filepath.IsAbs(r.Root)
}

func (n *WhiteboardNudges) pokedRecord(t nudgeTarget) (nudgeKeyIdentity, *nudgeIdentity, bool) {
	if n.records == nil {
		return n.discoverRecord(n.dirs(), t.key, n.identities[t.key], nil)
	}
	d := n.dirs()
	c := n.records.cache(d)
	r, _, err := loadRecordWith(d, t.key, partKey, nil, c.read)
	// Unreadable records also match errSessionNotFound for legacy callers.
	// Only true absence warrants the one disk recheck before forgetting a key.
	if errors.Is(err, errSessionNotFound) && !errors.Is(err, errSessionUnreadable) {
		c.forgetKey(t.key)
		r, _, err = loadRecordWith(d, t.key, partKey, nil, c.read)
	}
	if err != nil {
		return nudgeKeyIdentity{}, nil, false
	}
	identity := nudgeKeyIdentity{r.Root, r.Scope, r.Parent}
	// RAM-only pokes must retain discovery's stamp, so the next unchanged
	// recovery pass still takes its directory gate. A changed identity cannot
	// inherit an older identity's metadata evidence.
	if prior, ok := n.identities[t.key]; ok && prior.key == identity {
		return identity, &prior, true
	}
	return identity, nil, true
}

type nudgeRecordBytes struct {
	data    []byte
	missing bool
}

type nudgeDiscoveryRecords struct {
	cache *sessionRecordCache
	split string
	seq   map[string]uint64
	reads map[string]nudgeRecordBytes
}

func (n *WhiteboardNudges) discoveryRecords(d sessionDirs, key string) *nudgeDiscoveryRecords {
	if n.records == nil {
		return nil
	}
	c := n.records.cache(d)
	split, legacy := d.partPath(key, partKey), d.legacyPath(key)
	return &nudgeDiscoveryRecords{
		cache: c, split: split,
		seq:   map[string]uint64{split: c.seqOf(split), legacy: c.seqOf(legacy)},
		reads: map[string]nudgeRecordBytes{},
	}
}

func (f *nudgeDiscoveryRecords) reader(read recordFileReader) recordFileReader {
	if f == nil {
		return read
	}
	return func(path string, newValue func() any) ([]byte, any, error) {
		data, value, err := read(path, newValue)
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			f.reads[path] = nudgeRecordBytes{data, errors.Is(err, fs.ErrNotExist)}
		}
		return data, value, err
	}
}

func (f *nudgeDiscoveryRecords) install() {
	if f == nil {
		return
	}
	for path, read := range f.reads {
		f.cache.installIfUnchanged(path, read.data, read.missing, f.seq[path])
	}
}

func (f *nudgeDiscoveryRecords) discard() {
	if f == nil {
		return
	}
	// A failed validation must not leave older cached authority available to
	// the next poke. Preserve any concurrent write-through or invalidation.
	for path, seq := range f.seq {
		f.cache.forgetIfUnchanged(path, seq)
	}
}

func (f *nudgeDiscoveryRecords) renew(path string) {
	if f == nil {
		return
	}
	// Discovery fed these bytes on its last reread. Every in-tree writer
	// renames within the key directory and moves its stamp; the existing
	// hour-bounded window for foreign in-place edits is unchanged. A sequence
	// change means a write-through or forget superseded this verification.
	f.cache.renewIfUnchanged(path, f.seq[path])
	if path != f.split {
		// Legacy resolution also verified the split file's absence.
		f.cache.installIfUnchanged(f.split, nil, true, f.seq[f.split])
	}
}
