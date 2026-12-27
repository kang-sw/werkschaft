//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// This synthetic agent-host boundary holds a canned creation response. It
// starts no harness/provider. The browser still uses the real served modal,
// routing, completion callback and shell navigation, not an extracted script.
type effectsBrowserAgents struct {
	mu      sync.Mutex
	pending chan struct{}
	count   int
}

func (a *effectsBrowserAgents) Start(func(string, string)) {}
func (a *effectsBrowserAgents) InboxChanged(string)        {}
func (a *effectsBrowserAgents) Close()                     { a.complete() }
func (a *effectsBrowserAgents) complete() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending != nil {
		close(a.pending)
		a.pending = nil
	}
}
func (a *effectsBrowserAgents) requests() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.count
}
func (a *effectsBrowserAgents) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/agents/leads" {
			http.NotFound(w, r)
			return
		}
		a.mu.Lock()
		if a.pending != nil {
			a.mu.Unlock()
			http.Error(w, "duplicate fixture creation", http.StatusConflict)
			return
		}
		ready := make(chan struct{})
		a.pending = ready
		a.count++
		a.mu.Unlock()
		select {
		case <-ready:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"createdsession"}`))
		case <-r.Context().Done():
		}
	})
}

// Uses installed Playwright/Chromium and a durable artifact
// directory. Merely compiling/default package tests never launch this fixture.
// All page/stream/history handlers and rendering are production code. Only
// synthetic store writes and canned agent-host choices/completion are fixtures.
func TestWhiteboardEffectsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	// Unset keeps the run disposable; set, it must name an absolute retained directory.
	artifacts := os.Getenv("WS_WHITEBOARD_EFFECTS_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	} else if !filepath.IsAbs(artifacts) {
		t.Fatal("WS_WHITEBOARD_EFFECTS_ARTIFACTS must be an absolute retained output directory")
	}
	if err := os.MkdirAll(artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	cache, config := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", config)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	backend, _ := workflowModeTestBackend(t)
	backend.Options = wsconfig.Options{CacheHome: cache, ConfigHome: config}
	// The project snapshot reads every live session; an empty available layer
	// serves it without sharing the store's maps across requests.
	backend.Session = func(Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
		return wsconfigservice.SessionLayer{}, nil, "", true
	}
	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	// Rail repository recognition needs no Git process or real repository.
	for _, dir := range []string{".git/objects", ".git/refs"} {
		if err := os.MkdirAll(filepath.Join(f.project, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.project, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"effectsession", "othersession", "createdsession"} {
		register(t, f.dir, id, f.project, time.Now())
	}
	boardState := &wswhiteboard.State{}
	body := "[Jump to target](#p1)\n\n" + strings.Repeat("Navigation context above the target.\n\n", 40)
	_, problems := wswhiteboard.Apply(boardState, `<wb:topic name="navigation" label="Navigation"><wb:body>`+body+`</wb:body><wb:panel recap="Jump target">Target panel content.</wb:panel></wb:topic>`, wswhiteboard.Env{Now: time.Now()})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(boardState, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"effectsession", "othersession", "createdsession"} {
		f.src.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: board})
	}
	agents := &effectsBrowserAgents{}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Agents = agents
		o.Tracker = &fakeTracker{}
		o.Config = backend
		o.Support = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/support/choices" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"harnesses":[{"harness":"claude","available":true,"models":[{"id":"fixture-model"}],"efforts":["default"]},{"harness":"pi","available":true,"models":[{"id":"fixture-model"}],"efforts":["default"]}]}`))
		})
	})
	bindGalleryShellServices(t, f.d)
	t.Cleanup(agents.Close) // Release a held synthetic response before d.Close.
	f.base = endpointURL(f.d.Endpoint(), "")
	if u, err := url.Parse(f.base); err != nil || u.Port() == "29417" {
		t.Fatal("fixture must use an ephemeral port, never the shared daemon port")
	}
	waitFor(t, "effects browser sessions to be indexed", func() bool {
		_, ok := f.d.Index().Session("effectsession")
		return ok
	})
	ringDir := wslive.RingDir(SessionDir(f.dir, "effectsession"))
	setAdapter := func(mode string) error {
		path := wslive.SnapshotPath(SessionDir(f.dir, "effectsession"))
		if mode == "absent" {
			err := os.Remove(path)
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		updated := time.Now()
		if mode == "stale" {
			updated = updated.Add(-time.Hour)
		}
		snap := wslive.Snapshot{SchemaVersion: 1, ReplyID: "effectsession", Adapter: "pi", UpdatedAt: updated.UnixMilli(), HeartbeatMs: 30000, Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}}
		raw, err := json.Marshal(snap)
		if err != nil {
			return err
		}
		if err := os.WriteFile(path+".effects.tmp", raw, 0o600); err != nil {
			return err
		}
		return wsstate.AtomicReplaceFile(path+".effects.tmp", path)
	}
	var mu sync.Mutex
	seq := 1
	publish := func() {
		seq++
		f.src.setPage("effectsession", PageContent{HasBoard: true, Seq: seq, Board: board})
		f.d.Index().Refresh()
		f.d.broker.wake(ringDep("effectsession"))
	}
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		result := map[string]any{}
		var err error
		switch r.URL.Query().Get("action") {
		case "reset":
			err = os.RemoveAll(ringDir)
			if err == nil {
				err = setAdapter("absent")
			}
			valid, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
				{Kind: "panel", Topic: "effects", EntryID: "e1", PanelID: "p1", Field: "payload", After: `PANEL-PAYLOAD-ONLY <script>window.effectsAttack=1</script>`},
				{Kind: "panel", Topic: "effects", EntryID: "e1", PanelID: "p1", Field: "recap", After: "Panel recap only"},
				{Kind: "log", Topic: "effects", EntryID: "e2", Field: "text", After: `<img src=x onerror="window.effectsAttack=1"><script>window.effectsAttack=1</script> hostile-effect-marker **plain text**`},
			})
			navValid, _ := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
				{Kind: "panel", Topic: "navigation", EntryID: "e1", PanelID: "p1", Field: "payload", After: "History preview body with [Ext](https://example.com) link."},
				{Kind: "panel", Topic: "navigation", EntryID: "e1", PanelID: "p1", Field: "recap", After: "Jump target"},
			})
			entries := []wslive.RingEntry{{Kind: wslive.RingUser, Text: "old-history-marker"}}
			for i := 0; i < 64; i++ {
				entries = append(entries, wslive.RingEntry{Kind: wslive.RingReply, Text: strings.Repeat(fmt.Sprintf("History %02d has enough text to create real scroll height. ", i), 8)})
			}
			entries = append(entries, valid, wslive.RingEntry{Kind: wslive.RingWhiteboardEffects, Caption: "Unsupported", Text: `{"v":99,"effects":[{"kind":"panel","topic":"effects","entryId":"e2","panelId":"p2","field":"payload","after":"<img src=x onerror=attack()> unsupported-effect-marker"}]}`}, navValid)
			for i := 0; i < 8; i++ {
				entries = append(entries, wslive.RingEntry{Kind: wslive.RingReply, Text: fmt.Sprintf("Tail %d", i)})
			}
			if err == nil {
				err = wslive.AppendRing(ringDir, entries)
			}
			if err == nil {
				var names []string
				names, err = wslive.RingNames(ringDir)
				if err == nil {
					result["focus"], result["fallback"], result["navFocus"] = names[65], names[66], names[67]
				}
			}
		case "append", "append_nav":
			marker := fmt.Sprintf("refresh-marker-%d", seq)
			payload := `<img src=x onerror="window.effectsAttack=1"><script>window.effectsAttack=1</script> ` + marker + ` **plain text**`
			entryID := fmt.Sprintf("e%d", seq+1)
			// Model a newly projected post-commit carrier through the real
			// builder and ring writer; this does not simulate an MCP commit.
			var entry wslive.RingEntry
			if r.URL.Query().Get("action") == "append_nav" {
				entry, _ = wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
					{Kind: "panel", Topic: "navigation", EntryID: entryID, PanelID: "p1", Field: "payload", After: "Live preview " + marker + " with [Ext](https://example.com) link."},
					{Kind: "panel", Topic: "navigation", EntryID: entryID, PanelID: "p1", Field: "recap", After: "Jump target " + marker},
				})
			} else {
				entry, _ = wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
					{Kind: "panel", Topic: "effects", EntryID: entryID, PanelID: "p1", Field: "payload", After: "PANEL-PAYLOAD-ONLY " + payload},
					{Kind: "panel", Topic: "effects", EntryID: entryID, PanelID: "p1", Field: "recap", After: marker},
					{Kind: "log", Topic: "effects", EntryID: fmt.Sprintf("e%d", seq+1000), Field: "text", After: payload},
				})
			}
			err = wslive.AppendRing(ringDir, []wslive.RingEntry{entry})
			if err == nil {
				var names []string
				names, err = wslive.RingNames(ringDir)
				if err == nil && len(names) == 0 {
					err = fmt.Errorf("appended effects carrier has no ring key")
				}
				if err == nil {
					result["key"] = names[len(names)-1]
				}
			}
			result["marker"], result["payload"] = marker, payload
		case "live", "stale", "absent":
			err = setAdapter(r.URL.Query().Get("action"))
		case "complete":
			agents.complete()
		case "requests":
			result["count"] = agents.requests()
		default:
			http.Error(w, "unknown fixture action", http.StatusBadRequest)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if action := r.URL.Query().Get("action"); action != "requests" && action != "complete" {
			publish()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}))
	t.Cleanup(control.Close)
	if u, err := url.Parse(control.URL); err != nil || u.Port() == "29417" {
		t.Fatal("fixture control must never use the shared daemon port")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/whiteboard-effects-browser.cjs", f.base, control.URL, artifacts)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if writeErr := os.WriteFile(filepath.Join(artifacts, "browser-process.log"), out, 0o600); writeErr != nil {
		t.Error(writeErr)
	}
	if err != nil {
		t.Fatalf("isolated effects browser acceptance: %v", err)
	}
}

// Uses the production saved-chat page and receipt builder, isolated from the
// broader effects navigation/modal acceptance fixture above.
func TestWhiteboardEffectsViewPreviewBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	artifacts := os.Getenv("WS_WHITEBOARD_EFFECTS_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	}
	if !filepath.IsAbs(artifacts) {
		t.Fatal("WS_WHITEBOARD_EFFECTS_ARTIFACTS must be absolute")
	}
	if err := os.MkdirAll(artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	// Seed history before daemon startup so its first cached page includes it.
	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	register(t, f.dir, "boardsession", f.project, time.Now())
	f.src.setPage("boardsession", PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "Board context")})
	view := "<ws:view>\n" + strings.Repeat("<v:row/>\n", 20) +
		`<v:article title="Receipt &amp; summary" subtitle="Readable subtitle" eyebrow="Context"><v:lead>Keep the <b>important</b> point.</v:lead><p>BODY-SECRET</p></v:article></ws:view>`
	payloads := []string{
		view,
		"Before prose.\n\n" + view + "\n\nAfter prose.",
		`<ws:view><v:mermaid title="System architecture">flowchart TD; BODY-SECRET-->B</v:mermaid></ws:view>`,
		`<ws:view><v:article title="` + strings.Repeat("雪", 200) + `"><v:lead>` + strings.Repeat("Lead words ", 60) + `</v:lead>` + strings.Repeat("<p>BODY-SECRET</p>", 300) + `</v:article></ws:view>`,
	}
	var entries []wslive.RingEntry
	for i, payload := range payloads {
		entry, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{
			{Kind: "panel", Topic: "preview", EntryID: fmt.Sprintf("e%d", i+1), PanelID: fmt.Sprintf("p%d", i+1), Field: "payload", After: payload},
			{Kind: "panel", Topic: "preview", EntryID: fmt.Sprintf("e%d", i+1), PanelID: fmt.Sprintf("p%d", i+1), Field: "recap", After: fmt.Sprintf("View receipt %d", i+1)},
		})
		if !ok {
			t.Fatal("view effects fixture was rejected")
		}
		entries = append(entries, entry)
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "boardsession")), entries); err != nil {
		t.Fatal(err)
	}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Tracker = &fakeTracker{}
		o.Config, _ = workflowModeTestBackend(t)
	})
	bindGalleryShellServices(t, f.d)
	f.base = endpointURL(f.d.Endpoint(), "")
	waitFor(t, "view preview session to be indexed", func() bool {
		_, ok := f.d.Index().Session("boardsession")
		return ok
	})
	if code, page := get(t, f.base+"/s/boardsession?frame=1"); code != http.StatusOK || strings.Count(page, `class="wbupdate-panel-body md"`) != len(payloads) {
		_ = os.WriteFile(filepath.Join(artifacts, "view-preview-preflight.html"), []byte(page), 0o600)
		t.Fatalf("receipt browser preflight: status=%d, missing cards (see view-preview-preflight.html)", code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/whiteboard-view-preview-browser.cjs", f.base, artifacts)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if writeErr := os.WriteFile(filepath.Join(artifacts, "view-preview-browser.log"), out, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if err != nil {
		t.Fatalf("view receipt Chromium acceptance: %v", err)
	}
}

// The paired reply card (Option B) and the "re:" chips on the production
// saved-chat page, in Dark and Light: bar, band and preview geometry, static
// header jump to the paired panel, resolved/pending chips, quiet chip navigation.
func TestWhiteboardReplyPairBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	artifacts := os.Getenv("WS_WHITEBOARD_EFFECTS_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	}
	if !filepath.IsAbs(artifacts) {
		t.Fatal("WS_WHITEBOARD_EFFECTS_ARTIFACTS must be absolute")
	}
	if err := os.MkdirAll(artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	state := &wswhiteboard.State{}
	now := time.Now()
	// Update A writes the notes panel; update B (the card under test) writes
	// analysis v1 with a first reply (merges), a second reply to it, and a
	// later-turn reply to the notes panel (both stay standalone with a chip).
	if _, problems := wswhiteboard.Apply(state, `<wb:topic name="pair" label="Pair"><wb:log>start</wb:log><wb:panel name="notes" recap="Notes recap">`+"### Notes\n\n- notes-body-marker\n"+`</wb:panel></wb:topic>`, wswhiteboard.Env{Now: now}); len(problems) != 0 {
		t.Fatal(problems)
	}
	body := "PAIRED-REPLY **first** answer " + strings.Repeat("with enough prose to wrap on a narrow pane. ", 4)
	out, problems := wswhiteboard.Apply(state, `<wb:topic name="pair"><wb:panel name="analysis" recap="Analysis v1">`+"### Analysis\n\n- step one\n- step two\n- analysis-v1-marker\n\n"+strings.Repeat("Preview prose that is long enough to be clipped at four lines. ", 12)+`</wb:panel>`+
		`<wb:reply panel="analysis" about="Why pair the panel and the reply?">`+body+`</wb:reply>`+
		`<wb:reply panel="analysis">SECOND-REPLY to the same version.</wb:reply>`+
		`<wb:reply panel="notes">LATER-REPLY to the earlier notes.</wb:reply></wb:topic>`, wswhiteboard.Env{Now: now.Add(time.Minute)})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	entry, ok := wslive.NewWhiteboardEffects(out.Effects)
	if !ok {
		t.Fatal("pair effects fixture was rejected")
	}
	// Update C writes a panel in another topic ("design"); Update D emits a
	// cross-topic reply in "pair" pinning that panel by its board-wide pN ID.
	if _, problems := wswhiteboard.Apply(state, `<wb:topic name="design" label="Design"><wb:panel name="arch" recap="Design arch">`+"### Design arch\n\n- design-arch-marker\n"+`</wb:panel></wb:topic>`, wswhiteboard.Env{Now: now.Add(2 * time.Minute)}); len(problems) != 0 {
		t.Fatal(problems)
	}
	var designPID string
	for _, topic := range state.Topics {
		for _, e := range topic.Entries {
			if e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "design-arch-marker") {
				designPID = e.PanelID
			}
		}
	}
	if designPID == "" {
		t.Fatal("design panel id not found")
	}
	crossOut, problems := wswhiteboard.Apply(state, `<wb:topic name="pair"><wb:reply panel="`+designPID+`">CROSS-REPLY to design arch.</wb:reply></wb:topic>`, wswhiteboard.Env{Now: now.Add(3 * time.Minute)})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	crossEntry, ok := wslive.NewWhiteboardEffects(crossOut.Effects)
	if !ok {
		t.Fatal("cross-topic reply effects fixture was rejected")
	}
	// A reply to a stem no panel has taken keeps its inert pending chip; Apply
	// would flag the dangling selector, so commit that effect by hand.
	ghost := replyEffect("e90", "PENDING-REPLY waits for its panel.", "")
	ghost.Topic, ghost.ForPanel = "pair", "ghost"
	pending, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{ghost})
	if !ok {
		t.Fatal("pending effects fixture was rejected")
	}
	ids := map[string]string{"designPanel": designPID}
	for _, topic := range state.Topics {
		for _, e := range topic.Entries {
			switch {
			case e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "notes-body-marker"):
				ids["notes"] = e.ID
			case e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "analysis-v1-marker"):
				ids["v1"] = e.ID
			case e.Kind == wswhiteboard.EntryPanel && strings.Contains(e.Text, "design-arch-marker"):
				ids["design"] = e.ID
			}
		}
	}
	if ids["notes"] == "" || ids["v1"] == "" || ids["design"] == "" {
		t.Fatalf("fixture entry ids not found: %v", ids)
	}
	idJSON, err := json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}
	board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
	if err != nil {
		t.Fatal(err)
	}
	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	register(t, f.dir, "boardsession", f.project, time.Now())
	f.src.setPage("boardsession", PageContent{HasBoard: true, Seq: 1, Board: board})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "boardsession")), []wslive.RingEntry{entry, crossEntry, pending}); err != nil {
		t.Fatal(err)
	}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Tracker = &fakeTracker{}
	})
	f.base = endpointURL(f.d.Endpoint(), "")
	waitFor(t, "pair session to be indexed", func() bool {
		_, ok := f.d.Index().Session("boardsession")
		return ok
	})
	if code, page := get(t, f.base+"/s/boardsession?frame=1"); code != http.StatusOK || strings.Count(page, `class="wbupdate-pair"`) != 1 || strings.Count(page, `<div class="wbupdate-reply"`) != 5 {
		_ = os.WriteFile(filepath.Join(artifacts, "pair-preflight.html"), []byte(page), 0o600)
		t.Fatalf("pair browser preflight: status=%d, want one pair card and five reply blocks (see pair-preflight.html)", code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/whiteboard-reply-pair-browser.cjs", f.base, artifacts, string(idJSON))
	cmd.WaitDelay = 5 * time.Second
	output, err := cmd.CombinedOutput()
	t.Log(string(output))
	if writeErr := os.WriteFile(filepath.Join(artifacts, "reply-pair-browser.log"), output, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if err != nil {
		t.Fatalf("reply pair Chromium acceptance: %v", err)
	}
}

// Chat projection of committed wb:reply entries (R1-a) on the production
// saved-chat page: rails, placement, clamp/expander, cut marker, jump and the
// clamp module's DOM/layout budget, in Dark and Light.
func TestWhiteboardReplyBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	artifacts := os.Getenv("WS_WHITEBOARD_EFFECTS_ARTIFACTS")
	if artifacts == "" {
		artifacts = t.TempDir()
	}
	if !filepath.IsAbs(artifacts) {
		t.Fatal("WS_WHITEBOARD_EFFECTS_ARTIFACTS must be absolute")
	}
	if err := os.MkdirAll(artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	long := "LONG-REPLY Three keeps the **latest context** visible, so the fold only hides older logs. See <ws:wref topic=\"replies\"/>.\n\n" +
		"- replies never fold\n- logs past three fold into one bar\n- `wb:reply` stays immutable\n\n" + strings.Repeat("The rest of the explanation continues with enough prose to overflow five lines. ", 6)
	medium := "MEDIUM-REPLY " + strings.Repeat("Wide panes keep this reply within five lines. ", 7)
	cut := "CUT-REPLY " + strings.Repeat("Bounded carrier body. ", 240)
	state := &wswhiteboard.State{}
	out, problems := wswhiteboard.Apply(state, `<wb:topic name="replies" label="Replies"><wb:log>log before the reply</wb:log>`+
		`<wb:reply about="Why does the &lt;b&gt;fold&lt;/b&gt; keep three logs when the owner asked for a much longer window of context that would never fit on one line?">`+long+`</wb:reply>`+
		`<wb:log>log after the reply</wb:log><wb:reply>SHORT-REPLY Done.</wb:reply><wb:reply about="Medium?">`+medium+`</wb:reply>`+
		`<wb:reply about="Cut?">`+cut+`</wb:reply></wb:topic>`, wswhiteboard.Env{Now: time.Now()})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	entry, ok := wslive.NewWhiteboardEffects(out.Effects)
	if !ok {
		t.Fatal("reply effects fixture was rejected")
	}
	board, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
	if err != nil {
		t.Fatal(err)
	}
	f := &pageFixture{dir: t.TempDir(), project: t.TempDir(), src: newPageFake()}
	register(t, f.dir, "boardsession", f.project, time.Now())
	f.src.setPage("boardsession", PageContent{HasBoard: true, Seq: 1, Board: board})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "boardsession")), []wslive.RingEntry{entry}); err != nil {
		t.Fatal(err)
	}
	f.d = startIndexedDaemon(t, f.dir, f.src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Tracker = &fakeTracker{}
		o.Config, _ = workflowModeTestBackend(t)
	})
	f.base = endpointURL(f.d.Endpoint(), "")
	waitFor(t, "reply session to be indexed", func() bool {
		_, ok := f.d.Index().Session("boardsession")
		return ok
	})
	if code, page := get(t, f.base+"/s/boardsession?frame=1"); code != http.StatusOK || strings.Count(page, `<div class="wbupdate-reply"`) != 4 || strings.Contains(page, "/s/wbupdate-reply-") || strings.Contains(page, "wbupdate-reply-more") {
		_ = os.WriteFile(filepath.Join(artifacts, "reply-preflight.html"), []byte(page), 0o600)
		t.Fatalf("reply browser preflight: status=%d, missing reply blocks or module (see reply-preflight.html)", code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/whiteboard-reply-browser.cjs", f.base, artifacts)
	cmd.WaitDelay = 5 * time.Second
	output, err := cmd.CombinedOutput()
	t.Log(string(output))
	if writeErr := os.WriteFile(filepath.Join(artifacts, "reply-browser.log"), output, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if err != nil {
		t.Fatalf("reply Chromium acceptance: %v", err)
	}
}
