package wsdashboard

import (
	"bytes"
	"html/template"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/net/html"
)

// Plans retain at most a live window's bounded fragments, never a view, request,
// cache key, or predecessor. Evicted cache fragments live only with their plans.
const (
	entryRowPlanCap   = entryCacheCap
	entryRowPlanBytes = 8 << 20
)

type entryRowFragment struct {
	html        template.HTML
	once        sync.Once
	row         keyedRow
	safe        bool
	validations atomic.Uint32
}

// byteCharge covers HTML, a decoded key no larger than that HTML, the caller's
// key, and fixed fragment/cache/plan metadata.
func (f *entryRowFragment) byteCharge(key string) int {
	return len(key) + 2*len(f.html) + 256
}

// keyed validates the immutable fragment once, even when several publications
// demand it concurrently. Nil/unsafe is a completed result, not pending work.
func (f *entryRowFragment) keyed() (keyedRow, bool) {
	f.once.Do(func() {
		f.row, f.safe = validateEntryRow(string(f.html))
		f.validations.Add(1)
	})
	return f.row, f.safe
}

// validateEntryRow accepts one complete, balanced root and no bytes outside it.
// Matching tags is deliberately stricter than splitEntryRows: malformed nesting,
// raw-text spill, and any nested centries must use the assembled tokenizer.
// Attribute values come from the tokenizer, including HTML entity decoding.
func validateEntryRow(raw string) (keyedRow, bool) {
	z := html.NewTokenizer(strings.NewReader(raw))
	var stack []string
	var key string
	offset := 0
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			if z.Err() != io.EOF || offset != len(raw) || len(stack) != 0 || key == "" || len(key) > len(raw) {
				return keyedRow{}, false
			}
			return keyedRow{Key: key, Hash: newRegion(raw).Hash, HTML: raw}, true
		}
		n := len(z.Raw())
		// The root must start at byte zero and end at the final byte.
		if len(stack) == 0 && offset != 0 {
			return keyedRow{}, false
		}
		switch kind {
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			var class, entry string
			for _, a := range tok.Attr {
				switch a.Key {
				case "class":
					class = a.Val
				case "data-entry":
					entry = a.Val
				}
			}
			if strings.Contains(" "+class+" ", " centries ") {
				return keyedRow{}, false
			}
			if offset == 0 {
				if kind != html.StartTagToken || voidBoardTag(tok.Data) || entry == "" {
					return keyedRow{}, false
				}
				key = entry
			}
			if kind == html.StartTagToken && !voidBoardTag(tok.Data) {
				stack = append(stack, tok.Data)
			}
		case html.EndTagToken:
			tok := z.Token()
			if len(stack) == 0 || stack[len(stack)-1] != tok.Data {
				return keyedRow{}, false
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 && offset+n != len(raw) {
				return keyedRow{}, false
			}
		default:
			if len(stack) == 0 {
				return keyedRow{}, false
			}
		}
		offset += n
	}
}

type entryRowInput struct {
	key      string
	fragment *entryRowFragment
}

type entryRowPlan struct {
	shell     string
	prefixLen int
	rows      []entryRowInput
}

// newEntryRowPlan renders the existing template with no entries for the exact
// shell. Inspect rendered bytes, never html/template's concurrently escaped AST.
// Unknown shells, extra inter-row markup, or context escaping fall back at build.
func newEntryRowPlan(tmpl *template.Template, view SessionView, fragments []*entryRowFragment) *entryRowPlan {
	if fragments == nil || len(fragments) != len(view.Conversation.Entries) || len(fragments) > entryRowPlanCap {
		return nil
	}
	entries := view.Conversation.Entries
	view.Conversation.Entries = nil
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "r-entries", view); err != nil {
		return nil
	}
	shell := buf.String()
	if !strings.HasPrefix(shell, `<div class="thead">`) ||
		!strings.HasSuffix(shell, `</div><div class="conv centries" data-wb-init="1"></div>`) {
		return nil
	}
	charge := len(shell)
	if charge > entryRowPlanBytes {
		return nil
	}
	for i, fragment := range fragments {
		charge += fragment.byteCharge(entries[i].Key)
		if charge > entryRowPlanBytes {
			return nil
		}
	}
	plan := &entryRowPlan{shell: shell, prefixLen: len(shell) - len("</div>"), rows: make([]entryRowInput, len(fragments))}
	for i, fragment := range fragments {
		plan.rows[i] = entryRowInput{key: strings.Clone(entries[i].Key), fragment: fragment}
	}
	return plan
}

// build proves the precise fragment boundaries against the original rendered
// region without joining or copying untrusted markup. The shell probe proves the
// insertion point really is the empty centries, including tokenizer state.
func (p *entryRowPlan) build(raw string) *keyedRows {
	if p == nil {
		return splitEntryRows(raw)
	}
	prefix, suffix := p.shell[:p.prefixLen], p.shell[p.prefixLen:]
	rest, ok := strings.CutPrefix(raw, prefix)
	if !ok {
		return splitEntryRows(raw)
	}
	for _, input := range p.rows {
		rest, ok = strings.CutPrefix(rest, string(input.fragment.html))
		if !ok {
			return splitEntryRows(raw)
		}
	}
	if rest != suffix {
		return splitEntryRows(raw)
	}
	const probe = `<span data-entry="entry-row-plan-probe"></span>`
	shell := splitEntryRows(prefix + probe + suffix)
	if shell == nil || len(shell.order) != 1 || shell.order[0] != "entry-row-plan-probe" ||
		len(shell.shell) != 2 || shell.shell[0] != prefix || shell.shell[1] != suffix ||
		shell.rows["entry-row-plan-probe"].HTML != probe {
		return splitEntryRows(raw)
	}
	out := &keyedRows{
		order: make([]string, 0, len(p.rows)),
		rows:  make(map[string]keyedRow, len(p.rows)),
		shell: make([]string, len(p.rows)+1),
	}
	if len(p.rows) == 0 {
		out.shell[0] = p.shell
		return out
	}
	out.shell[0], out.shell[len(p.rows)] = prefix, suffix
	for _, input := range p.rows {
		row, safe := input.fragment.keyed()
		if !safe || row.Key != input.key {
			return splitEntryRows(raw)
		}
		if _, duplicate := out.rows[row.Key]; duplicate {
			return splitEntryRows(raw)
		}
		out.order = append(out.order, row.Key)
		out.rows[row.Key] = row
	}
	return out
}
