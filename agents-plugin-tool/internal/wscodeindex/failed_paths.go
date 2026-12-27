package wscodeindex

import (
	"maps"
	"slices"
	"strings"
)

// has reports whether rel may have failed to parse, so a narrowed text scan
// must read it. An overflowed set no longer knows its paths and has them all.
func (f failedPaths) has(rel string) bool {
	if f.overflow {
		return true
	}
	_, ok := f.paths[rel]
	return ok
}

// add records p in a set the caller still owns. Passing either bound drops
// every path and leaves only overflow, which no later add or update clears.
func (f *failedPaths) add(p string) {
	if f.has(p) {
		return
	}
	if len(f.paths) >= maxFailedPaths || f.bytes+len(p) > maxFailedPathBytes {
		*f = failedPaths{overflow: true}
		return
	}
	if f.paths == nil {
		f.paths = map[string]struct{}{}
	}
	// Cloned, so the bytes bound holds even if p is cut from a larger buffer.
	f.paths[strings.Clone(p)] = struct{}{}
	f.bytes += len(p)
}

// update returns f without the removed paths and then with the added ones,
// so a replacement at the bound does not overflow. f may be shared: it is
// copied before the first change, and returned as is when nothing changes or
// it has overflowed.
func (f failedPaths) update(removed, added []string) failedPaths {
	if f.overflow {
		return f
	}
	if !slices.ContainsFunc(removed, f.has) && !slices.ContainsFunc(added, func(p string) bool { return !f.has(p) }) {
		return f
	}
	out := failedPaths{paths: maps.Clone(f.paths), bytes: f.bytes}
	for _, p := range removed {
		if out.has(p) {
			delete(out.paths, p)
			out.bytes -= len(p)
		}
	}
	for _, p := range added {
		out.add(p)
	}
	return out
}

// union returns the paths of both sets, changing neither.
func (f failedPaths) union(o failedPaths) failedPaths {
	if o.overflow {
		return o
	}
	return f.update(nil, sortedKeys(o.paths))
}

// WithUsageFailures returns r with the candidate files use failed to parse
// added to the files TextQuery keeps in the text tier. It changes nothing
// else: the caller merges rows, counts, status, and notes. A caller merging
// both results must start from the definition result, whose own failed files
// only a copy carries.
func (r Result) WithUsageFailures(use UsageResult) Result {
	r.failed = r.failed.union(use.failed)
	return r
}

// TextQuery returns q as the text tier behind r should run it. SkipIndexed is
// set when r answered for every file the index maps except files known to
// have failed to parse, which SearchText then still reads: Status "", no
// LowerBoundNote, and a complete set of failed files. Otherwise, or when
// respectIgnore is false (ignored files are never mapped), the whole scope
// is searched. Unlike ServedAll it tolerates parse failures, so it says
// nothing about completeness.
func (r Result) TextQuery(q Query, respectIgnore bool) Query {
	q.SkipIndexed, q.failed = false, failedPaths{}
	// ParseFailures beyond the known paths would be skipped silently.
	if respectIgnore && r.Status == "" && !r.failed.overflow && r.ParseFailures <= len(r.failed.paths) &&
		!slices.ContainsFunc(r.Notes, LowerBoundNote) {
		q.SkipIndexed, q.failed = true, r.failed
	}
	return q
}
