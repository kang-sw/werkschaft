package wsrationale

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsprovenance"
)

const (
	compactQuoteCut = 300
	maxThreadPaths  = 5
)

func shortHash(hash string) string {
	if len(hash) >= 8 {
		return hash[:8]
	}
	return hash
}

func cut(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max])
}

// FormatText renders the compact default output. The `site:` line appears only
// in site mode; the `omitted:` line is always last and always carries the
// scanned-commit count, so it is never empty.
func FormatText(res Result) string {
	var b strings.Builder
	for _, th := range res.Threads {
		writeThread(&b, th)
	}
	if res.isSite && res.Site != nil {
		writeSiteLine(&b, res.Site)
	}
	writeOmitted(&b, res)
	return b.String()
}

func writeThread(b *strings.Builder, th Thread) {
	header := "(no ticket)"
	if th.Stem != "" {
		header = th.Stem
		if th.Status != "" {
			header += " (" + th.Status + ")"
		}
	}
	fmt.Fprintf(b, "thread: %s — %d records\n", header, len(th.Records))
	for _, rec := range th.Records {
		quote := cut(rec.Text, compactQuoteCut)
		if rec.Kind == "ticket" {
			fmt.Fprintf(b, "  %s ticket %s — %s\n", rec.Date, rec.Section, quote)
		} else {
			fmt.Fprintf(b, "  %s %s — %s\n", rec.Date, shortHash(rec.Hash), quote)
		}
		if rec.Kind == "commit" && rec.Provenance != nil {
			fmt.Fprintf(b, "    provenance: %s\n", CompactProvenance(*rec.Provenance))
		}
	}
	if paths := threadPaths(th); len(paths) > 0 {
		b.WriteString("  paths: ")
		b.WriteString(formatThreadPaths(paths))
		b.WriteString("\n")
	}
}

// threadPaths is the union of distinct touched paths across a thread's records,
// in first-seen order.
func threadPaths(th Thread) []string {
	seen := map[string]bool{}
	var out []string
	for _, rec := range th.Records {
		for _, p := range rec.Paths {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

func formatThreadPaths(paths []string) string {
	if len(paths) <= maxThreadPaths {
		return strings.Join(paths, " ")
	}
	shown := strings.Join(paths[:maxThreadPaths], " ")
	return fmt.Sprintf("%s +%d more", shown, len(paths)-maxThreadPaths)
}

func writeSiteLine(b *strings.Builder, site *SiteSummary) {
	intro := "unknown"
	if site.Introduced != nil {
		intro = fmt.Sprintf("%s %s", shortHash(site.Introduced.Hash), site.Introduced.Date)
	}
	last := "unknown"
	if site.LastChanged != nil {
		last = fmt.Sprintf("%s %s", shortHash(site.LastChanged.Hash), site.LastChanged.Date)
	}
	fmt.Fprintf(b, "site: introduced %s; last changed %s; %d changes\n", intro, last, site.Changes)
}

func writeOmitted(b *strings.Builder, res Result) {
	parts := []string{fmt.Sprintf("scanned %d commits", res.ScannedCommits)}
	parts = append(parts, res.Omitted...)
	fmt.Fprintf(b, "omitted: %s\n", strings.Join(parts, "; "))
}

// --- JSON output ---

type jsonResult struct {
	Threads        []jsonThread `json:"threads"`
	Site           *jsonSite    `json:"site"`
	ScannedCommits int          `json:"scanned_commits"`
	Truncated      bool         `json:"truncated"`
	Omitted        []string     `json:"omitted"`
}

type jsonThread struct {
	Stem    *string      `json:"stem"`
	Status  *string      `json:"status"`
	Title   *string      `json:"title"`
	Records []jsonRecord `json:"records"`
}

type jsonRecord struct {
	Provenance *wsprovenance.Provenance `json:"provenance,omitempty"`
	Kind       string                   `json:"kind"`
	Pointer    string                   `json:"pointer"`
	Date       string                   `json:"date"`
	Text       string                   `json:"text"`
	Subject    *string                  `json:"subject"`
	Paths      []string                 `json:"paths"`
	Stems      []string                 `json:"stems"`
	Score      float64                  `json:"score"`
}

type jsonSite struct {
	Introduced  *ChainPoint `json:"introduced"`
	LastChanged *ChainPoint `json:"last_changed"`
	Changes     int         `json:"changes"`
	Truncated   bool        `json:"truncated"`
}

// JSON returns the structured output value for format=json.
func JSON(res Result) any {
	out := jsonResult{
		ScannedCommits: res.ScannedCommits,
		Truncated:      res.Truncated,
		Omitted:        res.Omitted,
	}
	if out.Omitted == nil {
		out.Omitted = []string{}
	}
	for _, th := range res.Threads {
		jt := jsonThread{Records: []jsonRecord{}}
		if th.Stem != "" {
			jt.Stem = strPtr(th.Stem)
		}
		if th.Status != "" {
			jt.Status = strPtr(th.Status)
		}
		if th.Title != "" {
			jt.Title = strPtr(th.Title)
		}
		for _, rec := range th.Records {
			jr := jsonRecord{
				Kind:    rec.Kind,
				Pointer: rec.Pointer(),
				Date:    rec.Date,
				Text:    rec.Text,
				Paths:   rec.Paths,
				Stems:   rec.Stems,
				Score:   rec.Score,
			}
			if rec.Kind == "commit" {
				jr.Provenance = rec.Provenance
			}
			if rec.Kind == "commit" && rec.Subject != "" {
				jr.Subject = strPtr(rec.Subject)
			}
			if jr.Paths == nil {
				jr.Paths = []string{}
			}
			if jr.Stems == nil {
				jr.Stems = []string{}
			}
			jt.Records = append(jt.Records, jr)
		}
		out.Threads = append(out.Threads, jt)
	}
	if out.Threads == nil {
		out.Threads = []jsonThread{}
	}
	if res.Site != nil {
		out.Site = &jsonSite{
			Introduced:  res.Site.Introduced,
			LastChanged: res.Site.LastChanged,
			Changes:     res.Site.Changes,
			Truncated:   res.Site.Truncated,
		}
	}
	return out
}

func strPtr(s string) *string { return &s }

// FormatJSON renders the whole format=json value without any byte budget or
// record text cut. jsonResult holds only JSON-native fields, so encoding
// cannot fail.
func FormatJSON(res Result) string {
	b, _ := json.Marshal(JSON(res))
	return string(b)
}

// FormatTextBounded preserves complete records and the omission footer within
// maxBytes. Budgets too small for the footer return a compact omission shell.
func FormatTextBounded(res Result, maxBytes int) string {
	render := func(r Result) string { return FormatText(r) }
	if text := render(res); len(text) <= maxBytes {
		return text
	}
	out := boundResult(res, maxBytes, false, render)
	text := render(out)
	if len(text) <= maxBytes {
		return text
	}
	if maxBytes >= len("omitted:\n") {
		return "omitted:\n"
	}
	return ""
}

// FormatJSONBounded trims before serialization; it never slices JSON bytes.
// A positive budget smaller than the summary object returns valid JSON null
// or a numeric shell. A zero budget cannot contain any valid JSON value.
func FormatJSONBounded(res Result, maxBytes int) string {
	render := FormatJSON
	needsClip := false
	for _, th := range res.Threads {
		for _, rec := range th.Records {
			needsClip = needsClip || len(rec.Text) > 4096
		}
	}
	if !needsClip {
		if text := render(res); len(text) <= maxBytes {
			return text
		}
	}
	bounded := boundResult(res, maxBytes, true, render)
	text := render(bounded)
	if len(bounded.Threads) == 0 || len(text) > maxBytes {
		// Optional metadata can outweigh the record payload. Build the floor
		// from the real first record, retaining its address and scan accounting.
		total := 0
		for _, th := range res.Threads {
			total += len(th.Records)
		}
		for _, th := range res.Threads {
			if len(th.Records) == 0 {
				continue
			}
			rec := th.Records[0]
			rec.Paths, rec.Stems, rec.Text = nil, nil, ""
			rec.Subject, rec.Date, rec.Provenance = "", "", nil
			floor := Result{
				ScannedCommits: res.ScannedCommits,
				Truncated:      true,
				Threads:        []Thread{{Stem: th.Stem, Records: []Record{rec}}},
				Omitted:        []string{"record fields and metadata clipped by byte budget"},
			}
			if total > 1 {
				floor.Omitted = append(floor.Omitted, fmt.Sprintf("%d record entries omitted by byte budget (including thread duplicates)", total-1))
			}
			// The record pointer carries ticket identity even if its duplicated
			// thread label is too large for the remaining envelope.
			if minimal := render(floor); len(minimal) <= maxBytes {
				return minimal
			}
			floor.Threads[0].Stem = ""
			if minimal := render(floor); len(minimal) <= maxBytes {
				return minimal
			}
			break
		}
	}
	if len(text) <= maxBytes {
		return text
	}
	if maxBytes >= 4 {
		return "null"
	}
	if maxBytes >= 1 {
		return "0"
	}
	return ""
}

func boundResult(res Result, maxBytes int, jsonMode bool, render func(Result) string) Result {
	// Copy slices before trimming so direct library callers retain their data.
	out := res
	out.Threads = nil
	out.Omitted = append([]string(nil), res.Omitted...)
	total := 0
	for _, th := range res.Threads {
		total += len(th.Records)
	}
	kept := 0
	clipped := false
	fieldsClipped := false
	if jsonMode {
		for _, th := range res.Threads {
			for _, rec := range th.Records {
				fieldsClipped = fieldsClipped || len(rec.Paths) > maxThreadPaths || len(rec.Stems) > maxThreadPaths
			}
		}
	}
	summary := func(r Result, count int, trimmed bool) Result {
		r.Omitted = append([]string(nil), res.Omitted...)
		r.Truncated = res.Truncated || count > 0 || trimmed
		if count > 0 {
			r.Omitted = append(r.Omitted, fmt.Sprintf("%d record entries omitted by byte budget (including thread duplicates)", count))
		}
		if fieldsClipped {
			r.Truncated = true
			r.Omitted = append(r.Omitted, "record paths/stems clipped by byte budget")
		}
		if trimmed {
			r.Omitted = append(r.Omitted, "record text clipped by byte budget")
		}
		return r
	}
	for _, th := range res.Threads {
		next := th
		next.Records = nil
		for _, rec := range th.Records {
			trimmed := false
			if jsonMode {
				if len(rec.Paths) > maxThreadPaths {
					rec.Paths = rec.Paths[:maxThreadPaths]
					fieldsClipped = true
				}
				if len(rec.Stems) > maxThreadPaths {
					rec.Stems = rec.Stems[:maxThreadPaths]
					fieldsClipped = true
				}
			}
			if jsonMode && len(rec.Text) > 4096 {
				n := 4096 - len("…")
				for n > 0 && !utf8.RuneStart(rec.Text[n]) {
					n--
				}
				rec.Text = rec.Text[:n] + "…"
				trimmed = true
			}
			candidate := out
			candidate.Threads = append(append([]Thread(nil), out.Threads...), next)
			last := len(candidate.Threads) - 1
			candidate.Threads[last].Records = append(append([]Record(nil), next.Records...), rec)
			candidate = summary(candidate, total-kept-1, clipped || trimmed)
			if jsonMode && kept == 0 {
				for len(render(candidate)) > maxBytes {
					switch {
					case len(rec.Paths) > 0:
						rec.Paths = rec.Paths[:len(rec.Paths)/2]
						fieldsClipped = true
					case len(rec.Stems) > 0:
						rec.Stems = rec.Stems[:len(rec.Stems)/2]
						fieldsClipped = true
					case len(rec.Text) > 0:
						n := len(rec.Text) / 2
						for n > 0 && !utf8.RuneStart(rec.Text[n]) {
							n--
						}
						rec.Text = rec.Text[:n]
						trimmed = true
					default:
						goto fitted
					}
					candidate.Threads[last].Records[len(candidate.Threads[last].Records)-1] = rec
					candidate = summary(candidate, total-kept-1, clipped || trimmed)
				}
			}
		fitted:
			if len(render(candidate)) > maxBytes {
				continue
			}
			next = candidate.Threads[last]
			kept++
			clipped = clipped || trimmed
		}
		if len(next.Records) > 0 {
			out.Threads = append(out.Threads, next)
		}
	}
	return summary(out, total-kept, clipped)
}

// CompactProvenance renders a fixed, compact subset for local text output.
func CompactProvenance(p wsprovenance.Provenance) string {
	var parts []string
	for _, pair := range [][2]string{{"harness", p.Harness}, {"model", p.Model}, {"tier", p.Tier}, {"playbook", p.Playbook}, {"wt", p.WT}, {"kind", p.Kind}} {
		if pair[1] != "" {
			parts = append(parts, pair[0]+"="+strings.Join(strings.Fields(pair[1]), "_"))
		}
	}
	return strings.Join(parts, " ")
}
