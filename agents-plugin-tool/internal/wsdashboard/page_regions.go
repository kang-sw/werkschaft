// Page regions render session and index templates.

package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// renderedRegion is one region's HTML and its content hash.
type renderedRegion struct {
	HTML template.HTML
	Hash string
	lazy *lazyRegion
}

// regionSet is a page's rendered regions by name.
type regionSet map[string]renderedRegion

func newRegion(html string) renderedRegion {
	sum := sha256.Sum256([]byte(html))
	return renderedRegion{HTML: template.HTML(html), Hash: hex.EncodeToString(sum[:8])}
}

// regionHost is page data that carries rendered regions.
type regionHost interface {
	regionByName(name string) renderedRegion
}

// renderRegionElement wraps a rendered region in the element the page swaps.
func renderRegionElement(host regionHost, name string) template.HTML {
	r := host.regionByName(name)
	return template.HTML(`<div id="r-`+name+`" class="region r-`+name+`" data-region="`+name+`" data-h="`+r.Hash+`">`) + r.content() + `</div>`
}

type sessionPageData struct {
	resolvedAssets *dashboardAssets
	SessionView
	Assets pageAssetsData
	// LAN is used only by standalone local Settings, never a shared region.
	LAN *LANAccess
	// SysOpen offers the link menu's "open with system" item: the
	// page was asked for by a browser on this machine. It is outside every
	// region, since regions are shared by every viewer's stream.
	SysOpen bool
	// Terminal offers terminals: it is the emulator script's name beside
	// the page (XtermAsset) when the daemon runs terminals and the page
	// was asked for by a browser on this machine, and empty otherwise.
	Terminal string
	// Worktree selects the session-less consumer of the files and card columns.
	Worktree                  string
	Workspace, WorktreeBranch string
	// Frame renders the session page as the iframe shell frames it
	// (?frame=1, shellPageData): the shell's rail and header stand over
	// it, so the page keeps both only as invisible placeholders that lay
	// it out as before. Without it the page stands alone (the tests'
	// renders).
	Frame bool
	// Compact renders the framed session page in Messenger-density single-column
	// layout (?frame=1&compact=1): emits data-compact="1" on <html> so
	// dashboard-compact.css hides shell chrome, styles chat bubbles, compacts
	// #agcompact, and disables shell header/companion relay.
	Compact bool
	// HideComposer suppresses rendering and mounting the session's inner composer
	// DOM in a framed session page (?frame=1&compact=1&hide_composer=1, T0 additive):
	// emits data-hide-composer="1" on <html>, omits data-has-composer on #grid and
	// omits #composer and all composer controls, rendering only a hidden #r-ctx
	// region carrier for live context reads.
	HideComposer bool
	Companion    CompanionConfig
	// Kind is a framed page's frameKind, on <html> as data-kind: a frame
	// swaps only to a session page of its own kind (fragment_route.go).
	Kind      string
	MemoCount int
	regions   regionSet
}

func (p sessionPageData) regionByName(name string) renderedRegion { return p.regions[name] }

func (p sessionPageData) Mode() string {
	if p.Worktree != "" {
		return "worktree"
	}
	return p.SessionView.Mode()
}

// shellPageData is the iframe shell (the "shell" template): the session
// rail and the top header, which stay across navigations, over the frames
// the dashboard's pages load in (shell.js, dashboard.js). RID is the
// session it opens on, empty at the root; Src is the first frame's path,
// Title the tab's title until that frame names one. Its regions are the
// rail and, on a session, the opening session's head; later heads come
// from the frames. Settings and its local-only LAN block are outside those
// regions, so no shared stream ever discloses the token.
type shellPageData struct {
	resolvedAssets        *dashboardAssets
	Agents                bool
	Lang, LangPref, Theme string
	Assets                pageAssetsData
	SysOpen, OwnHead      bool
	RemoteBridge          bool
	Holders               bool // the bottom bar's Holders trigger (holdersOffered)
	EphemeralCalls        bool // the bottom bar's EphemeralPool trigger (local + offered)
	Locks                 bool // the bottom bar's execution-lock trigger (local + lock service)
	RID, Src, Title       string
	Version               string
	LAN                   *LANAccess
	Companion             CompanionConfig
	CompanionRemoteInit   *CompanionRemoteInit
	MemoCount             int
	regions               regionSet
}

func (p shellPageData) regionByName(name string) renderedRegion { return p.regions[name] }

// LoginLocal keeps the Settings action outside shared regions and LAN pages.
func (p shellPageData) LoginLocal() bool   { return p.SysOpen }
func (p sessionPageData) LoginLocal() bool { return p.SysOpen }
func (p indexPageData) LoginLocal() bool   { return p.Local }

type indexPageData struct {
	IndexView
	Assets pageAssetsData
	// LAN is only used if rendering standalone local Settings. The root's
	// framed response gets none; the owning shell has the local-only block.
	LAN *LANAccess
	// Local marks a page asked for by a browser on this machine, like
	// sessionPageData.SysOpen.
	Local bool
	// Frame marks the index as the iframe shell frames it (?frame=1): laid
	// out beside a placeholder for the shell's rail, under its own header.
	Frame     bool
	MemoCount int
	regions   regionSet
}

func (p indexPageData) regionByName(name string) renderedRegion { return p.regions[name] }

// regionTimingMetric maps each session region name to its exclusive leaf
// Server-Timing bucket so every region template and hash is accounted for.
func regionTimingMetric(name string) string {
	switch name {
	case regionEntries:
		return "conv"
	case regionBoard:
		return "theme"
	case regionTree:
		return "tree"
	default:
		return "regions"
	}
}

// renderSessionRegions renders every region of a session page, taking each
// conversation entry from cache (nil renders every entry).
func renderSessionRegions(view SessionView, cache *entryCache, timings ...*ServerTiming) (regionSet, error) {
	regions, _, err := renderSessionRegionsWithBoard(view, cache, timings...)
	return regions, err
}

// renderSessionRegionsWithBoard renders every region of a session page and,
// when view carries structured BoardUnits, returns its themed boardTopics from
// a single BoardUnits.rendered lookup (nil otherwise). Input conversation
// slices are cloned before per-render decoration so callers sharing view never
// observe concurrent mutation.
func renderSessionRegionsWithBoard(view SessionView, cache *entryCache, timings ...*ServerTiming) (regionSet, *boardTopics, error) {
	return renderSessionRegionsWithBoardFor(wsdevassets.Current(), view, cache, timings...)
}

func renderSessionRegionsWithBoardFor(snap *wsdevassets.Snapshot, view SessionView, cache *entryCache, timings ...*ServerTiming) (regionSet, *boardTopics, error) {
	var timing *ServerTiming
	if len(timings) > 0 {
		timing = timings[0]
	}
	setupStart := timing.Start()
	a, err := loadDashboardAssetsFor(snap)
	if err != nil {
		timing.End("regions", setupStart, "")
		return nil, nil, err
	}
	timing.End("regions", setupStart, "")
	return renderSessionRegionsWithAssets(a, view, cache, timing)
}

func renderSessionRegionsWithAssets(a *dashboardAssets, view SessionView, cache *entryCache, timing *ServerTiming) (regionSet, *boardTopics, error) {
	regions, board, _, err := renderSessionRegionsWithEntryPlan(a, view, cache, timing)
	return regions, board, err
}

// renderSessionRegionsWithEntryPlan also supplies a bounded immutable plan for
// lazy entries splitting. It leaves all region bytes and hashing on the existing
// template path; unknown or unsafe output still uses splitEntryRows.
func renderSessionRegionsWithEntryPlan(a *dashboardAssets, view SessionView, cache *entryCache, timing *ServerTiming) (regionSet, *boardTopics, *entryRowPlan, error) {
	setupStart := timing.Start()
	tmpl := a.templateFor(view.Lang)
	regions := regionSet{regionMode: newRegion(view.Mode())}
	timing.End("regions", setupStart, "")

	convStart := timing.Start()
	view.Conversation.Lang = view.Lang
	view.Conversation.MailboxCtx = view.viewingMailboxContext()
	if len(view.Conversation.Held) > 0 {
		held := make([]HeldView, len(view.Conversation.Held))
		copy(held, view.Conversation.Held)
		for i := range held {
			held[i].Lang = view.Lang
			held[i].MailboxCtx = view.Conversation.MailboxCtx
		}
		view.Conversation.Held = held
	}
	fragments, err := renderEntryFragments(a, cache, view.ReplyID, &view.Conversation)
	timing.End("conv", convStart, "")
	if err != nil {
		return nil, nil, nil, err
	}

	var board *boardTopics
	var plan *entryRowPlan
	for _, name := range sessionRegions(view.Mode()) {
		if name == regionBoard && view.BoardProjection != nil {
			continue
		}
		if name == regionBoard && view.HasBoard && view.BoardUnits != nil {
			started := timing.Start()
			rendered := view.BoardUnits.rendered(view.Theme)
			regions[name] = rendered.region
			board = rendered.topics
			timing.End("theme", started, "")
			continue
		}
		metric := regionTimingMetric(name)
		started := timing.Start()
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "r-"+name, view); err != nil {
			timing.End(metric, started, "")
			return nil, nil, nil, fmt.Errorf("dashboard region %s: %w", name, err)
		}
		regions[name] = newRegion(buf.String())
		if name == regionEntries {
			plan = newEntryRowPlan(tmpl, view, fragments)
		}
		timing.End(metric, started, "")
	}
	return regions, board, plan, nil
}

// renderEntries sets each entry's Rendered element from cache, rendering it
// (a lead reply's markdown, then the entry template) only on a miss.
func renderEntries(a *dashboardAssets, cache *entryCache, replyID string, cv *ConversationView) error {
	_, err := renderEntryFragments(a, cache, replyID, cv)
	return err
}

func renderEntryFragments(a *dashboardAssets, cache *entryCache, replyID string, cv *ConversationView) ([]*entryRowFragment, error) {
	if len(cv.Entries) > 0 {
		entries := make([]ConvEntry, len(cv.Entries))
		copy(entries, cv.Entries)
		cv.Entries = entries
	}
	prepared := make([]ConvEntry, len(cv.Entries))
	var keys []string
	if cache != nil && len(cv.Entries) > 0 {
		keys = make([]string, len(cv.Entries))
	}
	hits := make([]*entryRowFragment, len(cv.Entries))
	var missIdxs []int
	for i := range cv.Entries {
		e := cv.Entries[i]
		e.Lang = cv.Lang
		e.MailboxCtx = cv.MailboxCtx
		if len(e.UserBlocks) > 0 {
			blocks := make([]ConvEntry, len(e.UserBlocks))
			copy(blocks, e.UserBlocks)
			for j := range blocks {
				blocks[j].Lang = cv.Lang
				blocks[j].MailboxCtx = cv.MailboxCtx
			}
			e.UserBlocks = blocks
		}
		prepared[i] = e
		if cache != nil {
			keys[i] = cache.cacheKey(a.generation, e)
			if frag, ok := cache.peekFragment(replyID, keys[i]); ok {
				hits[i] = frag
				continue
			}
		}
		missIdxs = append(missIdxs, i)
	}
	if len(missIdxs) > 0 {
		prefetchPanelPriorsForMisses(prepared, missIdxs)
	}
	var fragments []*entryRowFragment
	if len(cv.Entries) <= entryRowPlanCap {
		fragments = make([]*entryRowFragment, 0, len(cv.Entries))
	}
	charge := 0
	for i := range cv.Entries {
		e := prepared[i]
		fragment := hits[i]
		if fragment == nil {
			key := ""
			if cache != nil {
				key = keys[i]
			}
			var err error
			fragment, err = cache.renderFragmentWithKey(replyID, key, func() (template.HTML, error) {
				if e.Kind == wslive.RingReply && cv.markdown != nil {
					segments := wswhiteboard.SplitReplySegments(e.Text)
					e.ReplySegments = make([]template.HTML, 0, len(segments))
					for j, segment := range segments {
						salt := ""
						if len(segments) > 1 {
							salt = "entry:" + e.Key + ":" + strconv.Itoa(j)
						}
						e.ReplySegments = append(e.ReplySegments, cv.markdown(segment, salt, "reply:"+e.Key+":"+strconv.Itoa(j), cv.Lang))
					}
				}
				var buf bytes.Buffer
				if err := a.templateFor(cv.Lang).ExecuteTemplate(&buf, "entry", e); err != nil {
					return "", fmt.Errorf("dashboard conversation entry %s: %w", e.Key, err)
				}
				return template.HTML(buf.String()), nil
			})
			if err != nil {
				return nil, err
			}
		}
		cv.Entries[i].Rendered = fragment.html
		if fragments != nil {
			charge += fragment.byteCharge(e.Key)
			if charge > entryRowPlanBytes {
				fragments = nil
			} else {
				fragments = append(fragments, fragment)
			}
		}
	}
	return fragments, nil
}

// prefetchPanelPriorsForMisses resolves full prior body text once per batch
// across all cache-missed panel-bearing entries and their UserBlocks, replacing
// their resolvedPanelPriors with one shared merged PanelPriorMap per batch so
// repeated WhiteboardCard calls during template execution perform zero SQLite
// reads without O(N*M) map cloning.
func prefetchPanelPriorsForMisses(prepared []ConvEntry, missIdxs []int) {
	type priorBatchGroup struct {
		full     PanelPriorResolver
		baseMeta map[wswhiteboard.PanelPriorRequest]wswhiteboard.PanelPriorRevision
		reqs     []wswhiteboard.PanelPriorRequest
		seen     map[wswhiteboard.PanelPriorRequest]struct{}
		targets  []*ConvEntry
	}
	var groups []*priorBatchGroup
	byBatch := map[*panelPriorBatch]*priorBatchGroup{}

	var collect func(*ConvEntry)
	collect = func(e *ConvEntry) {
		if rp, ok := e.PanelPriors.(resolvedPanelPriors); ok {
			changes := e.WhiteboardChanges()
			hasPanelPayload := false
			for _, effect := range changes {
				if effect.Kind == "panel" && effect.Field == "payload" {
					hasPanelPayload = true
					break
				}
			}
			if hasPanelPayload {
				var g *priorBatchGroup
				if rp.batch != nil {
					g = byBatch[rp.batch]
					if g == nil {
						g = &priorBatchGroup{full: rp.full, baseMeta: rp.meta}
						byBatch[rp.batch] = g
						groups = append(groups, g)
					}
				} else {
					g = &priorBatchGroup{full: rp.full, baseMeta: rp.meta}
					groups = append(groups, g)
				}
				g.targets = append(g.targets, e)
				if rp.full != nil {
					for _, effect := range changes {
						if effect.Kind != "panel" || effect.Field != "payload" {
							continue
						}
						req, valid := panelPriorRequestFor(effect)
						if !valid {
							continue
						}
						meta, found := rp.meta[req]
						if !found || !meta.HasPrior || meta.Mockup || meta.Text != "" {
							continue
						}
						if g.seen == nil {
							g.seen = make(map[wswhiteboard.PanelPriorRequest]struct{})
						}
						if _, dup := g.seen[req]; dup {
							continue
						}
						g.seen[req] = struct{}{}
						g.reqs = append(g.reqs, req)
					}
				}
			}
		}
		for j := range e.UserBlocks {
			collect(&e.UserBlocks[j])
		}
	}

	for _, idx := range missIdxs {
		collect(&prepared[idx])
	}
	for _, g := range groups {
		var merged PanelPriorMap
		if len(g.reqs) > 0 && g.full != nil {
			fetched := g.full.Lookup(g.reqs)
			if len(fetched) > 0 {
				merged = make(PanelPriorMap, len(g.baseMeta))
				for k, v := range g.baseMeta {
					merged[k] = v
				}
				for k, v := range fetched {
					merged[k] = v
				}
			}
		}
		if merged == nil {
			merged = PanelPriorMap(g.baseMeta)
		}
		for _, target := range g.targets {
			target.PanelPriors = merged
		}
	}
}

// renderedEntries joins rendered entries into one fragment.
func renderedEntries(entries []ConvEntry) string {
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(string(e.Rendered))
	}
	return b.String()
}

// renderSessionPage renders the whole session page around its regions;
// sysOpen offers the system-open link action (sessionPageData.SysOpen), and
// terminal, when not empty, terminals (sessionPageData.Terminal).
func renderSessionPage(view SessionView, regions regionSet, sysOpen bool, terminal string) (string, error) {
	return renderSessionPageData(sessionPageData{SessionView: view, SysOpen: sysOpen, Terminal: terminal, regions: regions})
}

// renderSessionPageData renders the session template from p, filling in the
// assets.
func renderSessionPageData(p sessionPageData, origin ...string) (string, error) {
	return renderSessionPageDataFor(wsdevassets.Current(), p, origin...)
}

func renderSessionPageDataFor(snap *wsdevassets.Snapshot, p sessionPageData, origin ...string) (string, error) {
	a := p.resolvedAssets
	var err error
	if a == nil {
		a, err = loadDashboardAssetsFor(snap)
	}
	if err != nil {
		return "", err
	}
	p.Assets = a.data.withInlineOrigin(origin...)
	var buf bytes.Buffer
	err = a.templateFor(p.Lang).ExecuteTemplate(&buf, "session", p)
	return buf.String(), err
}

// renderShellPage renders the shell page p, filling in the assets. view,
// when not nil, is the session the shell opens on, whose head the shell
// shows until its frame hands over its own.
func renderShellPage(p shellPageData, view *SessionView, origin ...string) (string, error) {
	return renderShellPageFor(wsdevassets.Current(), p, view, origin...)
}

func renderShellPageFor(snap *wsdevassets.Snapshot, p shellPageData, view *SessionView, origin ...string) (string, error) {
	a := p.resolvedAssets
	var err error
	if a == nil {
		a, err = loadDashboardAssetsFor(snap)
	}
	if err != nil {
		return "", err
	}
	p.Assets = a.data.withInlineOrigin(origin...)
	t := a.templateFor(p.Lang)
	var buf bytes.Buffer
	head := renderedRegion{}
	if view != nil {
		if err := t.ExecuteTemplate(&buf, "r-"+regionHead, *view); err != nil {
			return "", fmt.Errorf("dashboard region %s: %w", regionHead, err)
		}
		head = newRegion(buf.String())
		buf.Reset()
	}
	regions := regionSet{regionHead: head}
	for name, r := range p.regions {
		regions[name] = r
	}
	p.regions = regions
	err = t.ExecuteTemplate(&buf, "shell", p)
	return buf.String(), err
}

func renderIndexRegions(view IndexView) (regionSet, error) {
	return renderIndexRegionsFor(wsdevassets.Current(), view)
}

func renderIndexRegionsFor(snap *wsdevassets.Snapshot, view IndexView) (regionSet, error) {
	a, err := loadDashboardAssetsFor(snap)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := a.templateFor(view.Lang).ExecuteTemplate(&buf, "r-"+regionSessions, view); err != nil {
		return nil, fmt.Errorf("dashboard region %s: %w", regionSessions, err)
	}
	return regionSet{regionSessions: newRegion(buf.String())}, nil
}

// renderIndexPage renders the index; frame renders it as the iframe shell
// frames it.
func renderIndexPage(view IndexView, regions regionSet, lan *LANAccess, local, frame bool, origin ...string) (string, error) {
	return renderIndexPageFor(wsdevassets.Current(), view, regions, lan, local, frame, origin...)
}

func renderIndexPageFor(snap *wsdevassets.Snapshot, view IndexView, regions regionSet, lan *LANAccess, local, frame bool, origin ...string) (string, error) {
	a, err := loadDashboardAssetsFor(snap)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	err = a.templateFor(view.Lang).ExecuteTemplate(&buf, "index", indexPageData{IndexView: view, Assets: a.data.withInlineOrigin(origin...), LAN: lan, Local: local, Frame: frame, regions: regions})
	return buf.String(), err
}
