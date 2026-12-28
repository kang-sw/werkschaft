package wscodeindex

import (
	"context"
	"maps"
	"slices"
	"strings"
)

// has reports whether rel may be in f, so a narrowed text scan must read it.
// An overflowed set no longer knows its paths and has them all.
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

// addRowLine records line of path in lines, a set the caller still owns, when
// truncated names path. At RowCap it stops adding: the text tier then repeats
// a line, but never loses one. An overflowed set names no path.
func addRowLine(lines *map[rowLine]struct{}, truncated failedPaths, path string, line int) {
	if _, ok := truncated.paths[path]; !ok || len(*lines) >= RowCap {
		return
	}
	if *lines == nil {
		*lines = map[rowLine]struct{}{}
	}
	(*lines)[rowLine{path, line}] = struct{}{}
}

// WithUsageFailures returns r with the candidate files use failed to parse
// added to the files TextQuery keeps in the text tier, and the lines of use's
// rows in r's truncated files added to those it leaves out. It changes nothing
// else, and neither r nor use: the caller merges rows, counts, status, and
// notes. A caller merging both results must start from the definition result,
// whose own failed and truncated files only a copy carries.
func (r Result) WithUsageFailures(use UsageResult) Result {
	r.failed = r.failed.union(use.failed)
	if len(r.truncated.paths) != 0 && len(use.Rows) != 0 {
		r.matchedLines = maps.Clone(r.matchedLines)
		for _, row := range use.Rows {
			addRowLine(&r.matchedLines, r.truncated, row.Path, row.Start)
		}
	}
	return r
}

// inScope returns the paths of f that q.Scope and q.Include admit, so the
// answer to q reflects no file its caller may not see. Include runs only on
// paths within the scope, in path order; ctx ending stops it with its cause.
// f is returned as is when it is empty or has overflowed: it then names no
// path, and any file may be affected.
func (f failedPaths) inScope(ctx context.Context, q Query) (failedPaths, error) {
	if f.overflow || len(f.paths) == 0 {
		return f, nil
	}
	var out failedPaths
	for _, p := range sortedKeys(f.paths) {
		// The same selection as queryPlan.scopeFilter.
		if q.Scope != "" && (q.ScopeFile && p != q.Scope || !q.ScopeFile && !strings.HasPrefix(p, q.Scope+"/")) {
			continue
		}
		if err := context.Cause(ctx); err != nil {
			return failedPaths{}, err
		}
		if q.Include == nil || q.Include(p) {
			out.add(p)
		}
	}
	return out, nil
}

// TextQuery returns q as the text tier behind r should run it. SkipIndexed is
// set when r answered for every file the index maps except known files that
// failed to parse or whose extraction was truncated, which SearchText then
// still reads: Status "", no LowerBoundNote, and a complete set of those
// files within the failedPaths bounds. Otherwise, or when respectIgnore is
// false (ignored files are never mapped), the whole scope is searched. Unlike
// ServedAll it tolerates such files, so it says nothing about completeness.
// Either way SearchText leaves out the lines of truncated files that r's
// matched rows, on any page, already show.
func (r Result) TextQuery(q Query, respectIgnore bool) Query {
	q.SkipIndexed, q.failed, q.textExcluded = false, failedPaths{}, r.matchedLines
	// ParseFailures beyond the known paths would be skipped silently. Truncated
	// paths join only after this check, so they cannot stand in for one.
	if respectIgnore && r.Status == "" && !r.failed.overflow && r.ParseFailures <= len(r.failed.paths) &&
		!slices.ContainsFunc(r.Notes, LowerBoundNote) {
		if text := r.failed.union(r.truncated); !text.overflow {
			q.SkipIndexed, q.failed = true, text
		}
	}
	return q
}
