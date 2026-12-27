package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsnote"
	"github.com/kang-sw/devenv/internal/wsrationale"
)

const (
	prepareNoteSummaryMaxByte = 160
	// prepareNoteIndexMaxByte bounds the note list in a Selector prompt.
	prepareNoteIndexMaxByte = 8 << 10
	// prepareNoteMatchMax bounds how many notes the keyword match suggests.
	prepareNoteMatchMax = 8

	prepareRationaleSummaryMaxByte = 280
	prepareRationaleErrorMaxByte   = 200
	// prepareRationaleThreadItems is how many sources one thread contributes.
	prepareRationaleThreadItems = 2
)

// prepareSessionRoot is the root whose notes and history a session reads, or
// "" when it has none.
func (s *Server) prepareSessionRoot(entry sessionEntry) string {
	if entry.root == "" && s.root != "." {
		return s.root
	}
	return entry.root
}

// --- notes ---

// prepareNotes indexes the notes the session may see, in the order the ambient
// notes block lists them: machine notes, then all others merged. Every call
// reads the stores again, because another process may have changed them. It
// leaves out a layer it cannot read.
func (s *Server) prepareNotes(key string, entry sessionEntry, isLead bool) []PrepareNoteIndexEntry {
	paths, err := wsnote.ReadPaths(s.prepareSessionRoot(entry), s.sessionConfigOptions(key), s.stateOptions())
	if err != nil {
		s.debugEvent("prepare.notes", map[string]any{"error": err.Error()})
	}
	type layered struct {
		wsnote.Record
		layer wsnote.Layer
	}
	read := func(layers ...wsnote.Layer) []layered {
		var out []layered
		for _, layer := range layers {
			if paths[layer] == "" {
				continue
			}
			records, err := s.readPrepareNoteLayer(layer, paths[layer])
			if err != nil {
				s.debugEvent("prepare.notes", map[string]any{"layer": string(layer), "error": err.Error()})
				continue
			}
			for _, rec := range records {
				if rec.Visible && (isLead || rec.ExposeToWorkers) {
					out = append(out, layered{rec, layer})
				}
			}
		}
		// Stable, so equal records keep the layer order.
		sort.SliceStable(out, func(i, j int) bool { return wsnote.CompareRecords(out[i].Record, out[j].Record) })
		return out
	}
	var notes []PrepareNoteIndexEntry
	for _, rec := range append(read(wsnote.LayerMachine), read(wsnote.LayerWorktree, wsnote.LayerClone, wsnote.LayerRepo)...) {
		notes = append(notes, PrepareNoteIndexEntry{
			Key: rec.Key, Layer: string(rec.layer), Priority: rec.Priority,
			Summary: prepareOneLine(rec.Value, prepareNoteSummaryMaxByte),
			Value:   rec.Value, Hash: prepareContentHash(rec.Value),
			ExposeToWorkers: rec.ExposeToWorkers, WrittenAt: rec.WrittenAt,
		})
	}
	return notes
}

func (s *Server) readPrepareNoteLayer(layer wsnote.Layer, path string) ([]wsnote.Record, error) {
	repo := layer == wsnote.LayerRepo
	if s.notes != nil {
		return s.notes.Read(path, repo, true)
	}
	load := wsnote.Load
	if repo {
		load = wsnote.RepoLoad
	}
	byKey, err := load(path)
	records := make([]wsnote.Record, 0, len(byKey))
	for _, rec := range byKey {
		records = append(records, rec)
	}
	return records, err
}

// id names the note in a Selector prompt and in the ledger.
func (n PrepareNoteIndexEntry) id() string { return n.Layer + ":" + n.Key }

// undeliveredNotes returns the palette's notes that keys select, by ID or by
// bare key, and whose current text the ledger has not delivered.
func (p *PreparePalette) undeliveredNotes(l *PrepareLedger, keys []string) []PrepareNoteIndexEntry {
	var out []PrepareNoteIndexEntry
	for _, note := range p.Notes {
		if (slices.Contains(keys, note.id()) || slices.Contains(keys, note.Key)) && l.DeliveredNotes[note.id()] != note.Hash {
			out = append(out, note)
		}
	}
	return out
}

// writePrepareNoteIndex lists notes for the Selector within
// prepareNoteIndexMaxByte, most important first.
func writePrepareNoteIndex(b *strings.Builder, notes []PrepareNoteIndexEntry) {
	if len(notes) == 0 {
		return
	}
	b.WriteString("\nNotes:\n")
	size, left := 0, 0
	for _, note := range notes {
		line := fmt.Sprintf("- %s (priority %d): %s\n", note.id(), note.Priority, note.Summary)
		if size+len(line) > prepareNoteIndexMaxByte {
			left++
			continue
		}
		size += len(line)
		b.WriteString(line)
	}
	if left > 0 {
		fmt.Fprintf(b, "(%d more notes are not listed)\n", left)
	}
}

// prepareNoteStopWords are words too common to relate a note to an intent.
var prepareNoteStopWords = func() map[string]bool {
	words := map[string]bool{}
	for _, word := range strings.Fields(`about after all also always and any are before but can does don for from has have how into
		its make may must need never new not note notes now off one only our out please policy rule rules run should some than
		that the them then there these they this those too under use used user using via was what when where which while who
		why will with without you your`) {
		words[word] = true
	}
	return words
}()

// prepareNoteWords returns the distinct telling words of text in any script.
func prepareNoteWords(text string) map[string]bool {
	words := map[string]bool{}
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		// Two letters are often a full word outside ASCII.
		runes := utf8.RuneCountInString(word)
		if (runes >= 3 || runes == 2 && len(word) > 2) && !prepareNoteStopWords[word] {
			words[word] = true
		}
	}
	return words
}

// matchPrepareNotes returns the IDs of the notes that share a telling word with
// the intent or step in their key, or two in their summary: the closest matches
// first, at most prepareNoteMatchMax.
func matchPrepareNotes(intent, step string, palette *PreparePalette) []string {
	if palette == nil || len(palette.Notes) == 0 {
		return nil
	}
	asked := prepareNoteWords(intent + "\n" + step)
	shared := func(text string) (n int) {
		for word := range prepareNoteWords(text) {
			if asked[word] {
				n++
			}
		}
		return n
	}
	type match struct {
		id    string
		score int
	}
	var matches []match
	for _, note := range palette.Notes {
		inKey, inSummary := shared(note.Key), shared(note.Summary)
		if inKey > 0 || inSummary > 1 {
			matches = append(matches, match{note.id(), 2*inKey + inSummary})
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int { return b.score - a.score })
	var ids []string
	for _, m := range matches[:min(len(matches), prepareNoteMatchMax)] {
		ids = append(ids, m.id)
	}
	return ids
}

// fitPrepareItems returns, in order, the items whose JSON array takes at most
// limit bytes. It skips an item that does not fit and tries the next.
func fitPrepareItems[T any](items []T, limit int, wire func(T) any) ([]T, error) {
	var kept []T
	size := len("[]")
	for _, item := range items {
		data, err := json.Marshal(wire(item))
		if err != nil {
			return nil, err
		}
		add := len(data)
		if len(kept) > 0 {
			add += len(",")
		}
		if size+add <= limit {
			size += add
			kept = append(kept, item)
		}
	}
	return kept, nil
}

// prepareOneLine folds text onto one line of at most limit bytes and marks a
// cut with an ellipsis.
func prepareOneLine(text string, limit int) string {
	const mark = "…"
	line := strings.Join(strings.Fields(text), " ")
	if len(line) <= limit {
		return line
	}
	end := limit - len(mark)
	for end > 0 && !utf8.RuneStart(line[end]) {
		end--
	}
	return strings.TrimRight(line[:end], " ") + mark
}

// --- rationale ---

// sanitizePrepareRationaleQueries trims the Selector's queries, drops empty
// ones, and keeps the first PrepareRationaleMaxQueries. wsrationale refuses a
// query that combines paths, site, and pickaxe, so only the first of them
// stays; conflict reports whether a kept query lost one.
func sanitizePrepareRationaleQueries(queries []PrepareRationaleQuery) (kept []PrepareRationaleQuery, conflict bool) {
	for _, raw := range queries {
		if len(kept) == PrepareRationaleMaxQueries {
			break
		}
		q := PrepareRationaleQuery{
			Query: strings.TrimSpace(raw.Query), Site: strings.TrimSpace(raw.Site), Pickaxe: strings.TrimSpace(raw.Pickaxe),
		}
		for _, path := range raw.Paths {
			if path = strings.TrimSpace(path); path != "" {
				q.Paths = append(q.Paths, path)
			}
		}
		switch {
		case len(q.Paths) > 0:
			conflict = conflict || q.Site != "" || q.Pickaxe != ""
			q.Site, q.Pickaxe = "", ""
		case q.Site != "":
			conflict = conflict || q.Pickaxe != ""
			q.Pickaxe = ""
		case q.Query == "" && q.Pickaxe == "":
			continue
		}
		kept = append(kept, q)
	}
	return kept, conflict
}

// queryPrepareRationale runs the Selector's rationale queries under one shared
// deadline, PrepareRationaleSubTimeout or what deadline leaves if that is less.
// A query that fails or runs late only adds a notice. The error is ctx's.
func (s *Server) queryPrepareRationale(ctx context.Context, clock PrepareClock, deadline time.Time, key string, requested []PrepareRationaleQuery) (items []PrepareRationaleItem, notices []string, err error) {
	queries, conflict := sanitizePrepareRationaleQueries(requested)
	if len(queries) == 0 {
		return nil, nil, ctx.Err()
	}
	if conflict {
		notices = append(notices, "Rationale query narrowed: paths, site, and pickaxe cannot be combined, so only the first was used.")
	}
	entry, _ := s.lookupSession(key)
	root := s.prepareSessionRoot(entry)
	if root == "" {
		return nil, append(notices, "Rationale query omitted: this session has no project root."), ctx.Err()
	}
	remaining := deadline.Sub(clock.Now())
	if remaining <= 0 {
		return nil, append(notices, "Rationale query omitted: no time left."), ctx.Err()
	}
	sub, stop := withPrepareTimeout(ctx, clock, min(PrepareRationaleSubTimeout, remaining))
	defer stop()

	runner := s.rationaleGitRunner()
	seen := map[string]bool{}
	const timedOut = "Rationale query omitted: timed out."
	for _, q := range queries {
		if sub.Err() != nil { // the query before used up the time
			notices = append(notices, timedOut)
			break
		}
		opts := wsrationale.Options{
			Query: q.Query, Paths: q.Paths, Site: q.Site, Pickaxe: q.Pickaxe,
			Limit: PrepareRationaleMaxThreads, Detail: wsrationale.DetailCompact,
			CommitSource: s.rationaleCommitSource(runner),
		}
		// As in rationale.query, only the default, path, and text scans use it.
		if opts.Pickaxe == "" && opts.Site == "" {
			opts.CorpusCache = s.rationaleCorpusCache()
		}
		result, err := wsrationale.Query(sub, runner, root, opts)
		if err == nil {
			items = appendPrepareRationale(items, result, seen)
			continue
		}
		if sub.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			notices = append(notices, timedOut)
			break
		}
		notices = append(notices, "Rationale query omitted: "+prepareOneLine(err.Error(), prepareRationaleErrorMaxByte))
	}
	return items, notices, ctx.Err()
}

// withPrepareTimeout is context.WithTimeout on clock. stop ends the context and
// waits for its goroutine.
func withPrepareTimeout(parent context.Context, clock PrepareClock, d time.Duration) (ctx context.Context, stop func()) {
	ctx, cancel := context.WithCancel(parent)
	timer := clock.NewTimer(d)
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-timer.C():
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		cancel()
		<-done
		timer.Stop()
	}
}

// appendPrepareRationale adds result's best sources to items, one per commit or
// ticket section not in seen.
func appendPrepareRationale(items []PrepareRationaleItem, result wsrationale.Result, seen map[string]bool) []PrepareRationaleItem {
	for _, thread := range result.Threads {
		// Records come newest first. A text query also scores them.
		records := slices.Clone(thread.Records)
		sort.SliceStable(records, func(i, j int) bool { return records[i].Score > records[j].Score })
		added := 0
		for _, rec := range records {
			pointer := rec.Pointer()
			if added == prepareRationaleThreadItems {
				break
			}
			if seen[pointer] {
				continue
			}
			seen[pointer] = true
			added++
			source := pointer
			if rec.Kind == "commit" {
				source = pointer[:min(len(pointer), 8)]
			}
			summary := rec.Text
			if rec.Subject != "" {
				summary = rec.Subject + " — " + summary
			}
			items = append(items, PrepareRationaleItem{Commit: source, Summary: prepareOneLine(rec.Date+" "+summary, prepareRationaleSummaryMaxByte)})
		}
	}
	return items
}
