package wsrationale

import (
	"context"
	"os"
	"path/filepath"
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

// resultHeadingRE matches a per-phase Result heading, `### Result (<hash>) - <date>`.
var resultHeadingRE = regexp.MustCompile(`^### Result\b.*$`)

// dateInTextRE finds an ISO date inside a heading line.
var dateInTextRE = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)

// backtickTokenRE captures backticked tokens; pathRefRE and extRE then decide
// which are file paths.
var backtickTokenRE = regexp.MustCompile("`([^`]+)`")

// extRE matches a path that ends in a file extension.
var extRE = regexp.MustCompile(`\.[A-Za-z0-9]+$`)

// numericExtRE matches a numeric-only trailing extension such as `track/0.56`.
var numericExtRE = regexp.MustCompile(`\.[0-9]+$`)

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
// entry (stem, status directory) plus the current bytes. Parsing (title,
// body paths) is deferred to parseLiveTickets so a corpus-cache hit can
// validate listing+bytes and skip parsing entirely.
type liveTicketFile struct {
	stem   string
	status string
	body   string
}

// readTicketFiles walks every status directory under ai-docs/tickets and
// returns each .md file's stem, status, and exact bytes, in the same order
// (and with the same ctx checkpoints) scanTickets has always used. A
// missing board directory yields no files rather than an error.
func readTicketFiles(ctx context.Context, root string) ([]liveTicketFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	base := filepath.Join(root, "ai-docs", "tickets")
	var files []liveTicketFile
	scanned := 0
	for _, sd := range ticketStatusDirs {
		dir := filepath.Join(base, sd.dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // absent status directory
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".md" {
				continue
			}
			if scanned%ticketScanCtxStride == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			scanned++
			raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				return nil, err
			}
			files = append(files, liveTicketFile{
				stem:   strings.TrimSuffix(entry.Name(), ".md"),
				status: sd.status,
				body:   string(raw),
			})
		}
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
	lines := strings.Split(body, "\n")
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			break
		}
		line := lines[i]
		if strings.HasPrefix(line, "title:") {
			return unquote(strings.TrimSpace(strings.TrimPrefix(line, "title:")))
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
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, m := range backtickTokenRE.FindAllStringSubmatch(body, -1) {
		token := strings.TrimSpace(m[1])
		p := token
		if idx := strings.Index(p, "#L"); idx >= 0 {
			p = p[:idx]
		}
		if !validTicketBodyPath(p) {
			continue
		}
		add(p)
	}
	return out
}

// validTicketBodyPath rejects unambiguous non-path tokens (shell commands,
// flags, URLs, placeholders, glob/shell metacharacters, npm @version suffixes,
// and numeric-only version extensions) while keeping repo-relative paths and
// framework route segments like app/[id]/page.tsx or app/@modal/page.tsx.
func validTicketBodyPath(p string) bool {
	if !strings.Contains(p, "/") {
		return false
	}
	if !extRE.MatchString(p) || numericExtRE.MatchString(p) {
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
	return !packageVersionRE.MatchString(p)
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
	fallbackDate := stemDate(t.stem)
	var records []Record
	stems := []string{t.stem} // one slice shared by every record of this ticket

	emit := func(secs []section) {
		for _, sec := range secs {
			sectionText := strings.TrimSpace(strings.TrimLeft(sec.heading, "#"))
			date := fallbackDate
			if d := dateInTextRE.FindString(sec.heading); d != "" {
				date = sourceDate(d)
			}
			for _, text := range splitRecords(sec.lines) {
				records = append(records, Record{
					Kind:    "ticket",
					Stem:    t.stem,
					Status:  t.status,
					Section: sectionText,
					Date:    date,
					Text:    text,
					Paths:   t.paths,
					Stems:   stems,
				})
			}
		}
	}

	for _, s := range ticketSections {
		emit(collectSections(t.body, exactOrPrefixHeading(s.heading), s.prefix))
	}
	// Every per-phase `### Result (<hash>) - <date>` heading is its own section.
	emit(collectSections(t.body, func(trimmed string) bool {
		return resultHeadingRE.MatchString(trimmed)
	}, "### "))
	return records
}
