package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The unbootstrapped-project prompt: a live (running or asleep) hosted lead session whose
// project folder (a git repository, or a plain folder Git explicitly reports
// as no repository) holds neither ai-docs/WORKFLOW.md nor an AGENTS.md
// carrying a Template Version marker is offered the lead-bootstrap playbook as
// an inline card in its conversation.
//
// File-touch budget (performance.md: Windows antivirus makes every stat and
// read costly): the check is memory-first. Per session root the result is
// cached; one os.Stat of WORKFLOW.md runs first, and only when it is missing
// is AGENTS.md read, boundedly. Nothing polls. The cache drops when the git
// watcher reports a change for that root (a bootstrap writes files, so the
// badge differs), is distrusted once the watcher has re-read the badge since
// (GitBadge.At), when a caller asks for a fresh check (the click, or the page
// seeing its conversation change while the card shows), and after
// bootstrapCacheTTL as a backstop that only matters to the next request. A
// check racing an invalidation is never cached. A plain folder has no git
// watcher notification, so its staleness is bounded by the fresh checks and
// the TTL alone. A dismissal is a memory map loaded from the wsmeta store at
// start; nothing is ever written into the user's project folder.

const (
	// bootstrapCommand is the playbook command a one-click start runs.
	bootstrapCommand = "lead-bootstrap"
	// bootstrapFallbackText is the plain message sent where the host adapter
	// registers no playbook commands (Codex). It must not start with "/", or
	// a LAN viewer's message would be refused as a slash command.
	bootstrapFallbackText = `Bootstrap this project for the ws workflow: read the "lead-bootstrap" playbook with ws/playbook.read(name: "lead-bootstrap") and follow it.`
	// bootstrapCacheTTL bounds how long an unrefreshed check is trusted.
	bootstrapCacheTTL = 10 * time.Minute
	// bootstrapReadLimit bounds the AGENTS.md read.
	bootstrapReadLimit = 1 << 20
	// bootstrapDismissLimit bounds the dismiss route's body.
	bootstrapDismissLimit = 1 << 10
)

// bootstrapMarker mirrors internal/mcp/bootstrap_alarm.go's
// templateVersionMarker (that package cannot be imported here);
// TestBootstrapMarkerMatchesMCP pins the two literals together.
var bootstrapMarker = regexp.MustCompile(`<!--\s*Template Version:`)

// bootstrapPrompt is the daemon's prompt state; its zero value works.
type bootstrapPrompt struct {
	mu        sync.Mutex
	dismissed map[string]int64          // canonical repo key, or "plain:"+project key -> dismissed at (ms)
	checked   map[string]bootstrapCheck // gitKey(session root) -> last disk check
	gen       map[string]uint64         // gitKey(session root) -> invalidations so far
	// exists, readHead, and now are test seams (nil in production).
	exists   func(path string) bool
	readHead func(path string) ([]byte, error)
	now      func() time.Time
}

// bootstrapCheck is one cached disk check.
type bootstrapCheck struct {
	top            string
	unbootstrapped bool
	at             time.Time
	badgeAt        int64 // the git badge's At when the check ran
}

// bootstrapAnswer is the GET route's JSON.
type bootstrapAnswer struct {
	Show bool `json:"show"`
	// Mode is "command" (send Command as a slash command) or "message" (send
	// Message as plain text); empty when Show is false.
	Mode    string `json:"mode,omitempty"`
	Command string `json:"command,omitempty"`
	Message string `json:"message,omitempty"`
}

func (b *bootstrapPrompt) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

// load replaces the dismissals with those the wsmeta snapshot holds.
func (b *bootstrapPrompt) load(dismissals map[string]int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.dismissed = make(map[string]int64, len(dismissals))
	for k, at := range dismissals {
		b.dismissed[k] = at
	}
}

// invalidate drops root's cached check; the next request re-reads the disk.
func (b *bootstrapPrompt) invalidate(root string) {
	if root == "" {
		return
	}
	key := gitKey(root)
	b.mu.Lock()
	delete(b.checked, key)
	if b.gen == nil {
		b.gen = map[string]uint64{}
	}
	b.gen[key]++
	b.mu.Unlock()
}

func (b *bootstrapPrompt) isDismissed(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.dismissed[key]
	return ok
}

// dismissedAt is key's dismissal time, and whether key is dismissed.
func (b *bootstrapPrompt) dismissedAt(key string) (int64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	at, ok := b.dismissed[key]
	return at, ok
}

// detect reports whether the project folder at top is unbootstrapped, reading
// the disk only as the file-touch budget allows: a WORKFLOW.md stat first,
// then AGENTS.md when that is missing. An AGENTS.md that cannot be read for
// a reason other than absence reads as bootstrapped: no prompt on doubt.
func (b *bootstrapPrompt) detect(top string) bool {
	exists := b.exists
	if exists == nil {
		exists = func(p string) bool { _, err := os.Stat(p); return err == nil }
	}
	if exists(filepath.Join(top, "ai-docs", "WORKFLOW.md")) {
		return false
	}
	read := b.readHead
	if read == nil {
		read = readBootstrapHead
	}
	raw, err := read(filepath.Join(top, "AGENTS.md"))
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	return !bootstrapMarker.Match(raw)
}

// readBootstrapHead reads at most bootstrapReadLimit bytes of path.
func readBootstrapHead(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, bootstrapReadLimit))
}

// check is root's cached detection for the project folder at top, reading the
// disk when fresh is set or no trusted entry exists.
//
// badgeAt is the git badge's read time (GitBadge.At; 0 without a watcher). A
// cached entry is stale once the badge was re-read since: the watcher reads on
// its own interval, so a clean repo bootstrapped and committed between wakes
// is noticed at the next read, which touches no file here until a request asks.
// A check that raced an invalidate (the generation moved while it read the
// disk) answers but is not cached, so a pre-bootstrap result never outlives it.
func (b *bootstrapPrompt) check(root, top string, badgeAt int64, fresh bool) bool {
	key, now := gitKey(root), b.clock()
	b.mu.Lock()
	c, ok := b.checked[key]
	gen := b.gen[key]
	b.mu.Unlock()
	if ok && !fresh && c.top == top && c.badgeAt == badgeAt && now.Sub(c.at) < bootstrapCacheTTL {
		return c.unbootstrapped
	}
	c = bootstrapCheck{top: top, unbootstrapped: b.detect(top), at: now, badgeAt: badgeAt}
	b.mu.Lock()
	if b.gen[key] == gen {
		if b.checked == nil {
			b.checked = map[string]bootstrapCheck{}
		}
		b.checked[key] = c
	}
	b.mu.Unlock()
	return c.unbootstrapped
}

// canonRepoKey is the dismissal key of a repository path: cleaned,
// symlinks resolved when possible, and lower-cased on Windows, whose paths
// compare case-insensitively.
func canonRepoKey(path string) string {
	if path == "" {
		return ""
	}
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

// bootstrapRepoKey is the key a session's repository dismisses under: its
// git common dir (shared by every worktree of the repository), else, for a
// registration without one, <main repository>/.git as the memoized no-git
// lookup railFallbackRoot finds it (so sibling worktrees still share the key),
// else the git top level. A relative common dir resolves against top.
func bootstrapRepoKey(reg Registration, top string) string {
	if c := reg.GitCommonDir; c != "" {
		if !filepath.IsAbs(c) && top != "" {
			c = filepath.Join(top, c)
		}
		return canonRepoKey(c)
	}
	if main := railFallbackRoot(reg.Project); main != "" {
		return canonRepoKey(filepath.Join(main, ".git"))
	}
	return canonRepoKey(top)
}

// bootstrapLeadSession reports whether s is a session the prompt may show
// in: a live hosted lead, running (active_on) or wakeable (asleep: a lead
// registered but not yet launched, or idle-slept; its first message starts the
// process). Not a child, companion, closed, archived, stopped, or ended
// session, and not an external (non-hosted) one.
func bootstrapLeadSession(s Session, agents AgentHost, cardBound func(string) bool, now time.Time) bool {
	reg := registrationClosedAt(s.Registration, agentClosedAt(agents, s.ReplyID))
	if !reg.Hosted || reg.Project == "" {
		return false
	}
	switch DeriveSessionLifecycle(reg, s.Hidden, now) {
	case SessionActiveOn, SessionAsleep:
	default:
		return false
	}
	if cardBound != nil && cardBound(reg.ReplyID) {
		return false
	}
	if metaHost, ok := agents.(AgentSessionMetaHost); ok {
		if meta, found := metaHost.SessionMeta(reg.ReplyID); found {
			return meta.Hosted && !meta.IsChild && !meta.IsCompanion && !meta.Closed
		}
	}
	if recHost, ok := agents.(AgentMetadataHost); ok {
		if rec, found := recHost.AgentRecord(reg.ReplyID); found {
			return rec.Lead && rec.Parent == nil && rec.CompanionRole == ""
		}
	}
	// No runner metadata: a registration-only view (no host attached) is
	// trusted; with a runner attached an unknown session is not a lead.
	return agents == nil
}

// bootstrapPlainKeyPrefix namespaces a plain folder's dismissal key. Git keys
// are absolute paths (canonRepoKey), so a "plain:" key can never equal one.
const bootstrapPlainKeyPrefix = "plain:"

// bootstrapPlainKey is the dismissal key of the plain folder whose canonical
// path is canonical: the wsstate path-hash project key, which is the same one
// `git init` in that folder later yields. "" when it cannot be resolved.
func bootstrapPlainKey(canonical string) string {
	layout, _, _, err := wsstate.NewManager(wsstate.Options{}).Resolve(canonical)
	if err != nil || layout.ProjectKey == "" {
		return ""
	}
	return bootstrapPlainKeyPrefix + layout.ProjectKey
}

// bootstrapTopLevel is the directory the prompt inspects for root's last badge
// read, or "": pending or an unreadable read all read as no project. A git
// top level (an unborn HEAD still has one) is returned as is; a folder Git
// explicitly reports as no repository (gitNoRepo) that wsstate also resolves
// as a plain folder is its canonical path, and plainKey is then its
// namespaced dismissal key. at is the badge's read time, which a cached check
// is keyed to.
func (d *Daemon) bootstrapTopLevel(root string) (top string, at int64, plainKey string) {
	badge := d.git.badge(root)
	if badge == nil || badge.State == gitPending {
		return "", 0, ""
	}
	if badge.State == gitNoRepo {
		canonical, err := wsstate.PlainRoot(nil, root)
		if err != nil {
			return "", 0, ""
		}
		key := bootstrapPlainKey(canonical)
		if key == "" {
			return "", 0, ""
		}
		return canonical, badge.At, key
	}
	return badge.TopLevel, badge.At, ""
}

// bootstrapAnswerFor is the prompt's state for one session: whether to show
// it and how a start is sent. local says whether the viewer may run slash
// commands (a browser on this machine); fresh bypasses the cached check.
func (d *Daemon) bootstrapAnswerFor(replyID string, local, fresh bool) bootstrapAnswer {
	if d.index == nil || !ValidReplyID(replyID) {
		return bootstrapAnswer{}
	}
	s, ok := d.index.Session(replyID)
	if !ok || !bootstrapLeadSession(s, d.agents, d.cardBound, d.bootstrap.clock()) {
		return bootstrapAnswer{}
	}
	top, at, plainKey := d.bootstrapTopLevel(s.Project)
	if top == "" {
		return bootstrapAnswer{}
	}
	key := plainKey
	if key == "" {
		key = bootstrapRepoKey(s.Registration, top)
	}
	if d.bootstrap.isDismissed(key) {
		return bootstrapAnswer{}
	}
	if !d.bootstrap.check(s.Project, top, at, fresh) {
		return bootstrapAnswer{}
	}
	snap := d.pages().readSnapshot(replyID)
	if fresh {
		snap = d.pages().readFreshSnapshot(replyID)
	}
	if local && snap != nil && slices.ContainsFunc(snap.Commands, func(c wslive.SlashCommand) bool { return c.Name == bootstrapCommand }) {
		return bootstrapAnswer{Show: true, Mode: "command", Command: bootstrapCommand}
	}
	return bootstrapAnswer{Show: true, Mode: "message", Message: bootstrapFallbackText}
}

// handleBootstrapPrompt serves GET /s/<reply-id>/bootstrap-prompt[?fresh=1].
func (d *Daemon) handleBootstrapPrompt(w http.ResponseWriter, r *http.Request, replyID string) {
	if !readMethod(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, d.bootstrapAnswerFor(replyID, localViewer(r), r.URL.Query().Get("fresh") == "1"))
}

// handleBootstrapDismiss serves POST /s/<reply-id>/bootstrap-prompt/dismiss:
// it keeps "Don't ask for this project" in the wsmeta store (memory only when
// the daemon runs without one) and in the live state.
func (d *Daemon) handleBootstrapDismiss(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !localViewer(r) {
		http.NotFound(w, r) // a LAN token viewer cannot persist the choice
		return
	}
	if !sameOrigin(r) || crossSiteFetch(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if d.index == nil || !ValidReplyID(replyID) {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	s, ok := d.index.Session(replyID)
	if !ok || s.Project == "" {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	if !bootstrapLeadSession(s, d.agents, d.cardBound, d.bootstrap.clock()) {
		http.Error(w, "only a live hosted lead session can dismiss this", http.StatusForbidden)
		return
	}
	_, _ = io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, bootstrapDismissLimit))
	top, _, key := d.bootstrapTopLevel(s.Project)
	if key == "" {
		key = bootstrapRepoKey(s.Registration, top)
	}
	if key == "" {
		http.Error(w, "this session is in no project folder", http.StatusConflict)
		return
	}
	at := d.bootstrap.clock().UnixMilli()
	if d.meta != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := d.meta.PutBootstrapDismissal(ctx, key, at); err != nil {
			fmt.Fprintf(d.log, "dashboard: save bootstrap dismissal: %v\n", err)
			http.Error(w, "the choice could not be saved", http.StatusInternalServerError)
			return
		}
	}
	d.bootstrap.mu.Lock()
	if d.bootstrap.dismissed == nil {
		d.bootstrap.dismissed = map[string]int64{}
	}
	if _, kept := d.bootstrap.dismissed[key]; !kept {
		d.bootstrap.dismissed[key] = at
	}
	d.bootstrap.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, bootstrapAnswer{})
}
