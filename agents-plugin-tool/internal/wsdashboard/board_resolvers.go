package wsdashboard

import (
	"html/template"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// BoardTargetResolver resolves one item, entry or panel anchor.
type BoardTargetResolver interface{ Resolve(string) string }

// BoardTargetMap adapts complete-state and custom page sources.
type BoardTargetMap map[string]string

func (m BoardTargetMap) Resolve(id string) string { return m[id] }

func resolveBoardTarget(r BoardTargetResolver, id string) string {
	if r == nil {
		return ""
	}
	return r.Resolve(id)
}

// SystemEntryResolver retrieves authority only for a referenced system entry.
type SystemEntryResolver interface {
	Lookup(string) (wswhiteboard.Entry, bool)
}
type SystemEntryMap map[string]wswhiteboard.Entry

func (m SystemEntryMap) Lookup(id string) (wswhiteboard.Entry, bool) { e, ok := m[id]; return e, ok }

type systemEntryFunc func(string) (wswhiteboard.Entry, bool)

func (f systemEntryFunc) Lookup(id string) (wswhiteboard.Entry, bool) { return f(id) }

// ProjectedBoardNavigation retains only metadata destinations. Historical entry
// IDs resolve through the projection's generation-bound point cache.
func ProjectedBoardNavigation(p *wswhiteboard.BoardDisplayProjection) BoardTargetResolver {
	targets := BoardNavigationTargets(p.Metadata())
	for _, ref := range p.ReferencesFor("") {
		if ref.Kind == "p" {
			targets[ref.ID] = ref.Topic
		}
	}
	return projectedBoardTargetResolver{targets: targets, projection: p}
}

type projectedBoardTargetResolver struct {
	targets    BoardTargetMap
	projection *wswhiteboard.BoardDisplayProjection
}

func (r projectedBoardTargetResolver) Resolve(id string) string {
	if target := r.targets[id]; target != "" {
		return target
	}
	if !conversationEntryID.MatchString(id) {
		return ""
	}
	if target, ok := r.projection.LookupEntries([]string{id})[id]; ok {
		return boardTopicTarget(target.Topic)
	}
	return ""
}

func ProjectedSystemEntries(p *wswhiteboard.BoardDisplayProjection) SystemEntryResolver {
	return systemEntryFunc(func(id string) (wswhiteboard.Entry, bool) {
		if !conversationEntryID.MatchString(id) {
			return wswhiteboard.Entry{}, false
		}
		target, ok := p.LookupEntries([]string{id})[id]
		return target.Entry, ok && target.Entry.Kind == wswhiteboard.EntrySystem
	})
}

// PanelPriorResolver resolves batches of immediately preceding immutable panel revisions.
type PanelPriorResolver interface {
	Lookup([]wswhiteboard.PanelPriorRequest) map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision
}

// PanelPriorMap adapts pre-batched snapshots and custom/test PageContent sources.
type PanelPriorMap map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision

func (m PanelPriorMap) Lookup(reqs []wswhiteboard.PanelPriorRequest) map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision {
	if len(reqs) == 0 || len(m) == 0 {
		return nil
	}
	out := make(map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision, len(reqs))
	for _, req := range reqs {
		if rev, ok := m[req]; ok {
			out[req] = rev
		}
	}
	return out
}

type panelPriorMetaResolver interface {
	LookupMeta([]wswhiteboard.PanelPriorRequest) map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision
}

type projectedPanelPriorResolver struct {
	projection *wswhiteboard.BoardDisplayProjection
}

func (r projectedPanelPriorResolver) Lookup(reqs []wswhiteboard.PanelPriorRequest) map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision {
	if r.projection == nil || len(reqs) == 0 {
		return nil
	}
	return r.projection.LookupPanelPriors(reqs)
}

func (r projectedPanelPriorResolver) LookupMeta(reqs []wswhiteboard.PanelPriorRequest) map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision {
	if r.projection == nil || len(reqs) == 0 {
		return nil
	}
	return r.projection.LookupPanelPriorMeta(reqs)
}

// panelPriorBatch is a non-zero-sized token giving each attributeBoardNavigation
// pass a guaranteed distinct pointer identity for cache-miss prior batching.
type panelPriorBatch struct{ _ byte }

// resolvedPanelPriors keeps batched lightweight metadata for cache-key checks
// while deferring full prior body text lookups to cache-miss renders.
type resolvedPanelPriors struct {
	meta  map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision
	full  PanelPriorResolver
	batch *panelPriorBatch
}

func (r resolvedPanelPriors) Lookup(reqs []wswhiteboard.PanelPriorRequest) map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision {
	if len(reqs) == 0 {
		return nil
	}
	out := make(map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision, len(reqs))
	var need []wswhiteboard.PanelPriorRequest
	for _, req := range reqs {
		rev, ok := r.meta[req]
		if !ok {
			continue
		}
		if rev.HasPrior && !rev.Mockup && rev.Text == "" && r.full != nil {
			need = append(need, req)
			continue
		}
		out[req] = rev
	}
	if len(need) > 0 {
		for req, rev := range r.full.Lookup(need) {
			out[req] = rev
		}
	}
	return out
}

// ProjectedPanelPriors delegates batched prior-revision lookups to the
// projection's generation-bound resolver. Nil-safe when p is nil.
func ProjectedPanelPriors(p *wswhiteboard.BoardDisplayProjection) PanelPriorResolver {
	if p == nil {
		return nil
	}
	return projectedPanelPriorResolver{projection: p}
}

// pageReplyMarkdown resolves only tokens appearing in the requested reply.
func pageReplyMarkdown(root, replyID string, page PageContent, contexts ...streamingReplyContext) replyRender {
	render := pageReplyMarkdownUncached(root, replyID, page)
	if len(contexts) == 0 || contexts[0].cache == nil {
		return render
	}
	ctx := contexts[0]
	memo := ctx.cache.streamingSession(replyID)
	entry := ConvEntry{References: page.References, ResolveReferences: page.ResolveReferences, BoardTargets: page.BoardTargets}
	streaming := render.streaming
	render.streaming = func(s, salt string) template.HTML {
		if page.ResolveReferences != nil && strings.Contains(s, "<ws:wref") {
			if _, projected := page.BoardTargets.(projectedBoardTargetResolver); !projected {
				// A custom resolver can change between calls or reenter rendering.
				// Preserve its original single lookup, outside the memo lock.
				return streaming(s, salt)
			}
		}
		key := streamingReplyKey{
			text: s, salt: salt, root: root, replyID: replyID,
			references: entry.referenceDependencyKey(s), generation: ctx.generation,
			lang: ctx.lang, theme: ctx.theme, policy: "served-streaming:escaped-html:code-mermaid",
		}
		return ctx.cache.renderStreaming(memo, key, func() template.HTML { return streaming(s, salt) })
	}
	return render
}

func pageReplyMarkdownUncached(root, replyID string, page PageContent) replyRender {
	if page.ResolveReferences == nil {
		return replyMarkdown(root, replyID, page.References)
	}
	entry := ConvEntry{References: page.References, ResolveReferences: page.ResolveReferences}
	return replyRender{
		finished: func(s, salt, viewKey, lang string) template.HTML {
			return replyMarkdown(root, replyID, entry.referenceLookup(s)).finished(s, salt, viewKey, lang)
		},
		streaming: func(s, salt string) template.HTML {
			return replyMarkdown(root, replyID, entry.referenceLookup(s)).streaming(s, salt)
		},
	}
}

func (e ConvEntry) referenceLookup(source string) wswhiteboard.ReferenceLookup {
	if e.ResolveReferences != nil && strings.Contains(source, "<ws:wref") {
		return e.ResolveReferences(source)
	}
	return e.References
}

func (e ConvEntry) referenceDependencyKey(source string) string {
	if !strings.Contains(source, "<ws:wref") {
		return ""
	}
	if e.ResolveReferences != nil {
		if resolver, ok := e.BoardTargets.(projectedBoardTargetResolver); ok {
			return resolver.projection.ReferenceDependencyKey(source)
		}
	}
	return wswhiteboard.PrepareReferenceText(source, e.referenceLookup(source)).Key()
}

// Keep token construction in one place for the reference preview's fallback.
func entryReferenceToken(id string) string {
	return "<ws:wref e=" + strconv.Quote(strings.TrimPrefix(id, "e:")) + "/>"
}
