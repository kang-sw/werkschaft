package wswhiteboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// topicRevision hashes the complete projected topic, including derived
// reverse waiters and the private full-history selector. Reference dependencies
// include historical item snapshots and folded system rows; unrelated lookup
// changes leave this topic reusable. Function-backed inputs use their source key.
func (p *pageData) topicRevision(t TopicView) string {
	if p.topicContext == "" {
		raw, _ := json.Marshal(struct {
			Lang, ReplyID string
			LazyHistory   bool
		}{p.Lang, p.ReplyID, p.LazyHistory})
		sum := sha256.Sum256(raw)
		p.topicContext = hex.EncodeToString(sum[:])
	}
	stream := newRevisionHasher()
	h := stream.hash
	h.Write([]byte(p.topicContext))
	stream.topic(&t)
	if stream.err != nil {
		// json.Marshal used to contribute no topic bytes on any failure.
		h.Reset()
		h.Write([]byte(p.topicContext))
	}
	referenceKey := func(source string) { h.Write([]byte(referenceDependencyKey(source, p.References))) }
	referenceKey(t.Doc)
	referenceKey(t.Recap)
	itemReferences := func(item ItemView) {
		referenceKey(item.Title)
		referenceKey(item.Answer)
		referenceKey(item.RecText)
		referenceKey(item.Rationale)
		for _, option := range item.Options {
			referenceKey(option.Text)
		}
		for _, source := range item.Links {
			referenceKey(source)
		}
	}
	for _, list := range [][]ItemView{t.Policy, t.Acks, t.Checks, t.Expanded, t.Collapsed} {
		for _, item := range list {
			itemReferences(item)
		}
	}
	entryReferences := func(e EntryView) {
		referenceKey(EntryReferenceSource(e.Entry))
		referenceKey(e.Recap)
		if e.Item != nil {
			itemReferences(*e.Item)
		}
	}
	for _, page := range append([]EntryPage{t.Stream}, t.Older...) {
		for _, run := range page.Runs {
			entryReferences(run.Entry)
			for _, e := range run.Systems {
				entryReferences(e)
			}
		}
	}
	if p.MockupSrc != nil {
		for _, page := range append([]EntryPage{t.Stream}, t.Older...) {
			for _, run := range page.Runs {
				if run.Entry.Kind == EntryPanel && run.Entry.Mockup != nil {
					h.Write([]byte("\x00" + run.Entry.ID + "=" + p.MockupSrc(run.Entry.ID, run.Entry.Mockup.SHA256)))
				}
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// collectTopicRegions verifies the embedded template's contiguous topic run
// without tokenizing HTML. A dev template with an unfamiliar layout offers no
// units; the dashboard then keeps its existing parser/full-region fallback.
func collectTopicRegions(board template.HTML, topics []TopicView, rendered map[string]TopicUnit) *TopicRegions {
	units := make([]TopicUnit, 0, len(topics))
	var shell strings.Builder
	rest := board
	for _, t := range topics {
		u, ok := rendered[t.Name]
		if !ok || u.HTML == "" || !strings.HasPrefix(string(rest), string(u.HTML)) {
			return nil
		}
		rest = rest[len(u.HTML):]
		if !strings.HasPrefix(string(rest), string(u.after)) {
			return nil
		}
		rest = rest[len(u.after):]
		units = append(units, u)
		shell.WriteString(string(u.after))
	}
	shell.WriteString(string(rest))
	return &TopicRegions{Board: board, Topics: units, Shell: template.HTML(shell.String())}
}

func topicHTMLHash(html template.HTML) string {
	_, rest, _ := strings.Cut(string(html), ` data-th="`)
	hash, _, _ := strings.Cut(rest, `"`)
	return hash
}

// lazyLiveEntries is the set of entry IDs a lazy render shows in its live
// timeline rows, the only rows whose panel bodies it renders; nil when the
// render is not lazy, which renders every body.
func lazyLiveEntries(t TopicView, lazy bool) map[string]bool {
	if !lazy {
		return nil
	}
	live := map[string]bool{}
	for _, part := range t.Timeline {
		if part.Gap {
			continue
		}
		for _, row := range part.Rows {
			for _, e := range timelineEntries(row.Page) {
				live[e.ID] = true
			}
		}
	}
	return live
}

// TopicFragment is one topic section rendered in full for the served page's
// lazy history (RenderTopicFragments).
type TopicFragment struct {
	Name string
	HTML template.HTML
}

// FragmentReuse reuses a full-history fragment by its complete render
// revision (topicRevision under the fragment render's own page context).
// The caller owns the cache and must also invalidate it when an external
// input the revision does not cover changes: a file image's version
// (ImageSrc). Ticket statuses are resolved into the view, so the revision
// covers them.
type FragmentReuse func(name, revision string, render func() (template.HTML, error)) (template.HTML, error)

// RenderTopicFragments renders the named topics of view (shown or capped
// closed, in the order given; unknown names are skipped) as framed sections
// with their complete history: the inert gap payloads, earlier panel
// versions and capped closed topics a LazyHistory render leaves out.
// Only the named topics' bodies and panels render.
func RenderTopicFragments(view View, names []string) ([]TopicFragment, error) {
	return RenderTopicFragmentsReuse(view, names, nil)
}

// RenderTopicFragmentsReuse is RenderTopicFragments with source-owned
// fragment reuse: a hit skips the topic's markdown, panel diffs, and
// template.
func RenderTopicFragmentsReuse(view View, names []string, reuse FragmentReuse) ([]TopicFragment, error) {
	return RenderTopicFragmentsReuseFor(wsdevassets.Current(), view, names, reuse)
}

// RenderTopicFragmentsReuseFor uses the captured source for every asset in this render.
func RenderTopicFragmentsReuseFor(snap *wsdevassets.Snapshot, view View, names []string, reuse FragmentReuse) ([]TopicFragment, error) {
	view.LazyHistory = false
	return renderTopicFragmentsReuse(snap, view, names, reuse)
}

func renderTopicFragmentsReuse(snap *wsdevassets.Snapshot, view View, names []string, reuse FragmentReuse) ([]TopicFragment, error) {
	a, err := loadAssetsFor(snap)
	if err != nil {
		return nil, fmt.Errorf("whiteboard page assets: %w", err)
	}
	view.Layout = LayoutFull
	p := pageDataBase(view, a)
	byName := map[string]TopicView{}
	for _, t := range append(append([]TopicView(nil), view.Topics...), view.DeferredTopics...) {
		byName[t.Name] = t
	}
	var out []TopicFragment
	seen := map[string]bool{}
	for _, name := range names {
		t, ok := byName[name]
		if !ok || seen[name] {
			continue
		}
		seen[name] = true
		render := func() (template.HTML, error) {
			p.prepareTopic(t, a)
			html, err := p.renderTopicHTML(t)
			if err != nil {
				return "", err
			}
			return template.HTML(strings.TrimRight(string(html), " \t\r\n\f")), nil
		}
		var html template.HTML
		if reuse == nil {
			html, err = render()
		} else {
			html, err = reuse(name, p.topicRevision(t), render)
		}
		if err != nil {
			return nil, fmt.Errorf("whiteboard topic %s: %w", name, err)
		}
		out = append(out, TopicFragment{Name: name, HTML: html})
	}
	return out, nil
}
