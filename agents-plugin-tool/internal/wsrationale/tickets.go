package wsrationale

import (
	"context"
	"regexp"
	"strings"
	"unicode"
)

// ticketStatusDirs enumerates every status directory a recorded decision may
// live under, including the archive statuses. The status field drops the dot.
var ticketStatusDirs = []struct {
	dir    string
	status string
}{
	{"idea", "idea"},
	{"todo", "todo"},
	{"ready", "ready"},
	{"wip", "wip"},
	{".done", "done"},
	{".dropped", "dropped"},
}

// ticketSections are the level-2 rationale sections, addressed by exact heading.
var ticketSections = []struct {
	heading string
	prefix  string
}{
	{"## Decisions", "## "},
	{"## Cross-Child Decisions", "## "},
	{"## Rejected Alternatives", "## "},
	{"## Open Questions", "## "},
	{"## Resolution", "## "},
	{"### Confirmed Decisions", "### "},
}

// isResultHeading matches a per-phase Result heading, such as
// `### Result (<hash>) - <date>`: the word Result, whatever follows it.
func isResultHeading(trimmed string) bool {
	rest, ok := strings.CutPrefix(trimmed, "### Result")
	return ok && (rest == "" || !(isASCIIAlnum(rest[0]) || rest[0] == '_'))
}

// dateInTextRE finds an ISO date inside a heading line.
var dateInTextRE = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)

// An embedded @ alone is common in filenames such as icon@2x.png.
var packageVersionRE = regexp.MustCompile(`[^/]@[~^v]?\d+(\.\d+)*(-[0-9A-Za-z.-]+)?(/|$)`)

type rawTicket struct {
	stem   string
	status string
	title  string
	body   string
	paths  []string
}

const ticketScanCtxStride = 64

// liveTicketFile is one ticket file exactly as read from disk: the listing
// entry (stem, status directory) plus the current bytes. Corpus builds stream
// the files instead (see walkTicketFiles). This form serves uncached scans and
// in-memory fixtures.
type liveTicketFile struct {
	stem   string
	status string
	body   string
}

// readTicketFiles returns each ticket's stem, status, and exact bytes, in the
// order and with the ctx checkpoints of walkTicketFiles. A missing board
// directory yields no files rather than an error.
func readTicketFiles(ctx context.Context, root string) ([]liveTicketFile, error) {
	var files []liveTicketFile
	err := walkTicketFiles(ctx, root, func(_, status, _, stem string, raw []byte) error {
		files = append(files, liveTicketFile{stem: stem, status: status, body: string(raw)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// parseLiveTickets turns live-read ticket files into rawTickets, extracting
// the title and body paths from the already-read bytes.
func parseLiveTickets(files []liveTicketFile) []rawTicket {
	tickets, _ := parseLiveTicketsCtx(context.Background(), files)
	return tickets
}

// parseLiveTicketsCtx is parseLiveTickets with cancellation checkpoints at
// the ticket-scan stride, so a canceled query stops instead of parsing the
// whole board.
func parseLiveTicketsCtx(ctx context.Context, files []liveTicketFile) ([]rawTicket, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var tickets []rawTicket
	for i, f := range files {
		if i%ticketScanCtxStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		tickets = append(tickets, rawTicket{
			stem:   f.stem,
			status: f.status,
			title:  ticketTitle(f.body),
			body:   f.body,
			paths:  ticketBodyPaths(f.body),
		})
	}
	return tickets, nil
}

// scanTickets walks every status directory under ai-docs/tickets and returns
// one rawTicket per file. A missing board directory yields no tickets rather
// than an error: a repository may simply have no tickets.
func scanTickets(ctx context.Context, root string) ([]rawTicket, error) {
	files, err := readTicketFiles(ctx, root)
	if err != nil {
		return nil, err
	}
	return parseLiveTicketsCtx(ctx, files)
}

// ticketTitle reads the frontmatter `title:` scalar, falling back to the empty
// string. A minimal parser suffices: only the top-level title scalar is needed.
func ticketTitle(body string) string {
	if !strings.HasPrefix(body, "---") {
		return ""
	}
	_, rest, more := strings.Cut(body, "\n")
	for more {
		var line string
		line, rest, more = strings.Cut(rest, "\n")
		if strings.TrimSpace(line) == "---" {
			break
		}
		if title, ok := strings.CutPrefix(line, "title:"); ok {
			return unquote(strings.TrimSpace(title))
		}
	}
	return ""
}

func unquote(v string) string {
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}

// ticketBodyPaths extracts the backticked tokens that look like file paths
// (contain `/` and end in a file extension), plus `path#L` references, with the
// `#L...` suffix stripped to the bare path for glob matching. Order preserved,
// deduped.
func ticketBodyPaths(body string) []string {
	return appendTicketBodyPaths(nil, body, map[string]bool{})
}

// appendTicketBodyPaths is ticketBodyPaths appending to dst. seen is an empty
// scratch set. Paths added to either one alias body.
func appendTicketBodyPaths(dst []string, body string, seen map[string]bool) []string {
	for {
		// A token is one or more characters between two backticks, so of
		// several backticks in a row the last one opens it.
		open := strings.IndexByte(body, '`')
		if open < 0 {
			return dst
		}
		body = body[open+1:]
		end := strings.IndexByte(body, '`')
		if end < 0 {
			return dst
		}
		if end == 0 {
			continue
		}
		p := strings.TrimSpace(body[:end])
		body = body[end+1:]
		p, _, _ = strings.Cut(p, "#L")
		if validTicketBodyPath(p) && !seen[p] {
			seen[p] = true
			dst = append(dst, p)
		}
	}
}

// hasFileExtension reports whether p ends in a dot and ASCII letters or
// digits, not all digits as in `track/0.56`.
func hasFileExtension(p string) bool {
	i := len(p)
	for i > 0 && isASCIIAlnum(p[i-1]) {
		i--
	}
	return i > 0 && i < len(p) && p[i-1] == '.' && !allDigits(p[i:])
}

// validTicketBodyPath rejects unambiguous non-path tokens (shell commands,
// flags, URLs, placeholders, glob/shell metacharacters, npm @version suffixes,
// and numeric-only version extensions) while keeping repo-relative paths and
// framework route segments like app/[id]/page.tsx or app/@modal/page.tsx.
func validTicketBodyPath(p string) bool {
	if !hasFileExtension(p) || !strings.Contains(p, "/") {
		return false
	}
	if strings.HasPrefix(p, "-") || strings.HasPrefix(p, "~") {
		return false
	}
	if strings.Contains(p, "://") {
		return false
	}
	if strings.IndexFunc(p, unicode.IsSpace) >= 0 {
		return false
	}
	if strings.ContainsAny(p, "<>=;|&'\"*?{}") {
		return false
	}
	return strings.IndexByte(p, '@') < 0 || !packageVersionRE.MatchString(p)
}

// stemDate converts a stem's leading YYMMDD to 20YY-MM-DD.
func stemDate(stem string) string {
	if len(stem) < 6 {
		return ""
	}
	d := stem[:6]
	return sourceDate("20" + d[0:2] + "-" + d[2:4] + "-" + d[4:6])
}

// ticketRecords turns one ticket into its rationale records, one per bullet or
// paragraph across every recognized section.
func ticketRecords(t rawTicket) []Record {
	b := newRecordBuilder()
	b.addTicket(t)
	return b.records()
}

// addTicket appends one ticket's records. They carry the title as Subject, so
// that the ranking document is uniform with commits, and the paths of the
// commits already added that mention the ticket. Everything retained from t is
// detached, so t may alias a buffer that is reused afterwards.
func (b *recordBuilder) addTicket(t rawTicket) {
	var rec Record
	emit := func(heading string, lines []string) {
		section, date := "", ""
		b.split.each(lines, func(text string) {
			if rec.Kind == "" { // the ticket's first record
				rec = Record{
					Kind:    "ticket",
					Stem:    b.strings.intern(t.stem),
					Status:  b.strings.intern(t.status),
					Subject: strings.Clone(t.title),
					Paths:   b.ticketPaths(t),
				}
				rec.Stems = []string{rec.Stem}
			}
			if section == "" {
				section = b.strings.intern(strings.TrimSpace(strings.TrimLeft(heading, "#")))
				if date = dateInTextRE.FindString(heading); date != "" {
					date = sourceDate(date)
				} else {
					date = stemDate(t.stem)
				}
				date = b.strings.intern(date)
			}
			rec.Section, rec.Date, rec.Text = section, date, text
			b.out.add(rec)
		})
	}

	b.lines.reset(t.body)
	for _, s := range ticketSections {
		b.lines.eachSection(exactOrPrefixHeading(s.heading), headingPrefixLevel(s.prefix), emit)
	}
	// Every per-phase `### Result (<hash>) - <date>` heading is its own section.
	b.lines.eachSection(isResultHeading, 3, emit)
}
