package wsdashboard

import (
	"bytes"
	"container/list"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/gitbatch"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wslive"
)

// The session page's git handle: the drawer handle left of the side-panel
// handle shows the session root's branch (abbreviated, see GitHandle), its
// standing against its upstream, and whether its working tree is dirty, which
// the daemon reads itself, apart from the session's own ws-mcp figures (the
// snapshot's repo, which the status band's folder comes from). The handle
// opens the git drawer (gitdrawer.go); the badge type below is what the
// handle draws.
//
// The daemon reads a root only while some page of a session under it holds
// its SSE stream open (gitWatcher): once when the first such stream opens,
// then checks Git metadata each gitReadInterval until the last one closes.
// Unchanged metadata suppresses commands, never beyond five minutes; explicit
// refresh and resumption bypass the hint. When the last viewer leaves, a
// resolved worktree's last badge and gate stay in bounded passive RAM
// retention (gitbadge_cache.go) instead of being dropped, so a reconnect
// to the same worktree reuses them and spawns no git when nothing changed;
// no worker survives idle. It also reads at once when a
// page asks (POST /s/<reply-id>/git, which the drawer sends as it opens). One
// goroutine per watched root runs every read, so pages sharing a root share
// one read and a burst of refresh requests never runs git concurrently for
// one root. No read ever fetches, so behind reflects the last fetch.
//
// The badge follows the snapshot: when a session's live snapshot brings repo
// figures that differ from the ones it brought before and from the badge's
// last read, the stream that rendered it asks for a read (follow), so the
// two agree once the badge's read lands. The interval stays the fallback for
// a root whose session is gone.
//
// One exception reads git for roots no stream watches: the session rail's
// worktree lists (railworktrees.go) run git worktree list --porcelain for
// the repositories of the sessions the rail shows, while some page shows
// the rail. That command reads only the repository's worktree records,
// never a working tree, and never fetches; the rail's change counts come
// from the sessions' own snapshots.

const (
	// gitReadInterval is the period between a watched root's reads.
	gitReadInterval = 3 * time.Minute
	// gitRefreshGap is the least time between a read and the next one a
	// refresh request asks for; requests inside it wait for its end.
	gitRefreshGap = 2 * time.Second
	// gitReadTimeout bounds one read's git commands together.
	gitReadTimeout = 10 * time.Second
	// gitErrMax bounds a failed read's message, which the handle's title
	// shows.
	gitErrMax = 240
)

// The git badge's states.
const (
	gitPending = "pending" // watched, not read yet
	gitOK      = "ok"
	gitNoRepo  = "norepo"
	gitFailed  = "failed"
)

// GitBadge is the git handle's read of one session root.
type GitBadge struct {
	// State is gitPending, gitOK, gitNoRepo, or gitFailed.
	State string
	// Root is the session root the badge reads.
	Root string
	// WorktreeKey is an opaque digest of the worktree's canonical admin
	// identity (see gitBadgeWorktree), filled by gitWatcher.badge for
	// pending and completed badges alike; empty when the root does not
	// resolve. It never carries a path, so a page may compare it across a
	// swap without learning the worktree's location. Not serialized.
	WorktreeKey string `json:"-"`
	// TopLevel is the git worktree root, when known.
	TopLevel string
	// Repo holds the branch fields of an ok read; Folder stays empty.
	wslive.Repo
	// Ticket is the title of the ticket an impl or goal branch's stem
	// names, empty when none resolves.
	Ticket string
	// Err is a failed read's git message.
	Err string
	// At is when the read finished (epoch ms; 0 before the first). It is in
	// the badge's markup, but a read that differs from the last one only by
	// At wakes no page (sameBadge), so a page may show an older At.
	At int64
}

// readGitBadge reads root's branch standing and working-tree counts.
func readGitBadge(root string) GitBadge {
	ctx, cancel := context.WithTimeout(context.Background(), gitReadTimeout)
	defer cancel()
	return readGitBadgeWith(ctx, &gitBadgeRunner{}, root)
}

// One porcelain read covers both refs and working-tree state, unmerged
// entries included. HEAD/index metadata alone cannot prove freshness: the
// watcher retains a forced complete safety read for in-place edits/untracked
// contents and explicit refresh. A clean read spawns git twice; a tree with
// tracked changes adds one numstat for its line counts.
func readGitBadgeWith(ctx context.Context, run wsgit.Runner, root string) GitBadge {
	badge := GitBadge{State: gitOK, Root: root}
	out, err := run.RunGit(ctx, root, "--no-optional-locks", "status", "--porcelain=v2", "--branch", "--ahead-behind", "--untracked-files=normal")
	if err != nil {
		badge.State = gitFailed
		switch {
		case strings.Contains(err.Error(), "not a git repository"):
			badge.State = gitNoRepo
		default:
			badge.Err = gitErrText(err)
		}
		return badge
	}
	// The same spawn names this worktree's own git directory, where an
	// operation in progress keeps its marker files (gitOpState).
	gitDir := ""
	if top, err := run.RunGit(ctx, root, "rev-parse", "--show-toplevel", "--absolute-git-dir"); err == nil {
		badge.TopLevel, gitDir, _ = strings.Cut(strings.TrimSuffix(string(top), "\n"), "\n")
	}
	st := wsgit.ParseStatus(out)
	if st.Branch.OID == "(initial)" || st.Branch.OID == "" {
		badge.State, badge.Err = gitFailed, "HEAD names no commit"
		return badge
	}
	badge.Branch, badge.Upstream, badge.Ahead, badge.Behind = st.Branch.Head, st.Branch.Upstream, st.Branch.Ahead, st.Branch.Behind
	if st.Branch.Head == "(detached)" {
		short, err := run.RunGit(ctx, root, "rev-parse", "--short", "HEAD")
		if err != nil {
			badge.State, badge.Err = gitFailed, gitErrText(err)
			return badge
		}
		badge.Branch, badge.Detached = strings.TrimSpace(string(short)), true
	} else if h := branchHandle(st.Branch.Head, false); h.Impl || h.Goal {
		badge.Ticket = ticketTitles.title(root, h.Text, time.Now())
	}
	for _, file := range st.ChangedFiles {
		x, y := file.IndexStatus, file.WorktreeStatus
		switch {
		case file.Status == "?":
			badge.Untracked++
		case file.Status == "!":
		case x == "U" || y == "U" || file.Status == "AA" || file.Status == "DD":
			// Modified keeps counting an unmerged entry, as the Git page's
			// change count always has; Conflicted names it apart.
			badge.Modified++
			badge.Conflicted++
		default:
			if x != "." && x != "" {
				badge.Staged++
			}
			if y != "." && y != "" {
				badge.Modified++
			}
		}
	}
	badge.OpState = gitOpState(gitDir)
	// A clean tree spawns nothing more: only tracked changes have lines.
	if badge.Modified > 0 || badge.Staged > 0 {
		if numstat, err := run.RunGit(ctx, root, "--no-optional-locks", "diff", "--numstat", "--no-ext-diff", "--no-textconv", "HEAD", "--"); err == nil {
			badge.AddedLines, badge.DeletedLines = sumNumstat(numstat)
		}
	}
	return badge
}

// gitOpStates maps the marker an operation in progress leaves in its
// worktree's git directory to the state the badge names, in git's own
// precedence (a rebase stopped on a pick is still rebasing).
var gitOpStates = [...]struct{ marker, state string }{
	{"rebase-merge", "rebasing"},
	{"rebase-apply", "rebasing"},
	{"MERGE_HEAD", "merging"},
	{"CHERRY_PICK_HEAD", "cherry-picking"},
	{"REVERT_HEAD", "reverting"},
	{"BISECT_LOG", "bisecting"},
}

// gitOpState names the operation in progress in gitDir (a linked worktree's
// own directory under the common one, which keeps its markers apart), empty
// when none or when gitDir is unknown. One listing of the directory's names
// reads every marker at once, never a file's contents.
func gitOpState(gitDir string) string {
	if gitDir == "" {
		return ""
	}
	dir, err := os.Open(gitDir)
	if err != nil {
		return ""
	}
	names, _ := dir.Readdirnames(-1)
	dir.Close()
	present := make(map[string]bool, len(gitOpStates))
	for _, name := range names {
		present[name] = true
	}
	for _, op := range gitOpStates {
		if present[op.marker] {
			return op.state
		}
	}
	return ""
}

// sumNumstat sums git diff --numstat's added and deleted line counts. A
// binary file's "-" counts and any malformed line count nothing.
func sumNumstat(out []byte) (added, deleted int) {
	for _, line := range strings.Split(string(out), "\n") {
		a, rest, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		d, _, ok := strings.Cut(rest, "\t")
		if !ok {
			continue
		}
		na, errA := strconv.Atoi(a)
		nd, errD := strconv.Atoi(d)
		if errA != nil || errD != nil || na < 0 || nd < 0 {
			continue
		}
		added += na
		deleted += nd
	}
	return added, deleted
}

// gitBadgeRunner runs git as wsgit.ExecRunner does, but in the C locale, so
// a non-repository is told apart by git's message whatever the user's
// language, and it keeps the last failure for the badge's title. Its output
// is stdout alone, which the callers parse: a warning git writes to stderr
// on success (autocrlf's "LF will be replaced by CRLF", an unreadable
// directory) never reaches a parse, and a failure's message is stderr's.
type gitBadgeRunner struct {
	err error
	// timeout is the bound of the context the runner is given, which a
	// timed-out command's message names; zero is gitReadTimeout.
	timeout time.Duration
}

// badgeGitCommand is git in root under the C locale, run by the path
// wsgit.Executable resolved, so a badge read does not search PATH on every
// spawn. Its timeout ends git's whole process tree (gitbatch.Bound), so a
// timed-out read returns at its bound on Windows too.
func badgeGitCommand(ctx context.Context, root string, args ...string) *exec.Cmd {
	// Local browsing can ask git about an untrusted outside repository.
	// Never execute its configured filesystem monitor during a read.
	cmd := exec.CommandContext(ctx, wsgit.Executable(), append([]string{"-C", root, "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	gitbatch.Bound(cmd)
	return cmd
}

func (r *gitBadgeRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	cmd := badgeGitCommand(ctx, root, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			timeout := r.timeout
			if timeout == 0 {
				timeout = gitReadTimeout
			}
			err = fmt.Errorf("timed out after %s", timeout)
		} else if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%s", msg)
		} else if msg := strings.TrimSpace(string(out)); msg != "" {
			err = fmt.Errorf("%s", msg)
		}
		r.err = err
		return nil, err
	}
	return out, nil
}

// gitErrText is a failure's message for a title: its last line, bounded.
func gitErrText(err error) string {
	if err == nil {
		return "unknown error"
	}
	msg := strings.TrimSpace(err.Error())
	if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
		msg = strings.TrimSpace(msg[i+1:])
	}
	if r := []rune(msg); len(r) > gitErrMax {
		msg = string(r[:gitErrMax]) + "…"
	}
	return msg
}

// gitWatcher reads the roots open pages watch (see the file comment).
type gitWatcher struct {
	// read reads one root; it runs on the root's own goroutine, never under
	// mu.
	read func(root string) GitBadge
	// interval is the period between reads; gap the least time between a
	// read and the next a refresh asks for.
	interval, gap time.Duration
	// after is time.After, injected so a test drives the clock.
	after      func(time.Duration) <-chan time.Time
	now        func() time.Time
	probe      func(string) (string, error)
	probeFresh func(string) (string, error)
	// changed is told the root after each read.
	changed func(root string)
	// stop ends every root's goroutine.
	stop <-chan struct{}

	mu    sync.Mutex
	roots map[string]*gitRoot
	// idleTTL/idleCap bound the passive retention of resolved roots'
	// last badge+gate after their last viewer leaves (gitbadge_cache.go);
	// zero means the gitBadgeIdleTTL/gitBadgeIdleCap defaults.
	idleTTL  time.Duration
	idleCap  int
	idle     map[string]*list.Element
	idleList *list.List
	// aliases maps a watched spelling's gitKey to its canonical key, so
	// active and retained resolved roots are found without re-resolving
	// the filesystem on every render or passive read.
	aliases map[string]string
}

// gitRoot is one watched root.
type gitRoot struct {
	// viewers counts the streams watching it; at zero its goroutine ends.
	viewers int
	// wake carries a refresh request, or the last viewer's leaving; it holds
	// one pending signal, so requests that arrive together fold into one.
	wake chan struct{}
	// badge is the last read; nil before the first.
	badge *GitBadge
	// seen is the repo figures each session's snapshot last brought (by
	// reply-id), in comparable form (followRepo).
	seen map[string]wslive.Repo
	gate gitReadGate // owned by this root's worker, not the viewer goroutines
	// admin is the folded per-worktree admin identity ("" unresolved);
	// opRoot is the canonical worktree top probe/read calls run in (the
	// lexical fallback when unresolved); worktreeKey is admin's digest.
	admin       string
	opRoot      string
	worktreeKey string
	// aliasCounts counts viewers per watched spelling (gitKey form) of
	// this one canonical root, so a read wakes every spelling's pages;
	// aliasSet remembers every spelling ever watched here, for transfer
	// into idle retention. Both guarded by gitWatcher.mu.
	aliasCounts map[string]int
	aliasSet    map[string]struct{}
	// force is a coalesced forced wake (watchFresh/refresh/follow),
	// guarded by mu; ordinary wakes (first watch, release, interval)
	// never set it, so a restored or fast-reattached root probes
	// non-forced and its gate can suppress an unchanged read.
	force bool
	// lastRead is the last completed read's finish, for the refresh gap
	// across a worker restart from idle retention. Guarded by mu.
	lastRead time.Time
}

func newGitWatcher(read func(string) GitBadge, changed func(string), stop <-chan struct{}) *gitWatcher {
	return &gitWatcher{
		read:     read,
		interval: gitReadInterval,
		gap:      gitRefreshGap,
		after:    time.After,
		now:      time.Now,
		probe:    gitMetadataStamp,
		changed:  changed,
		stop:     stop,
		roots:    map[string]*gitRoot{},
		idleTTL:  gitBadgeIdleTTL,
		idleCap:  gitBadgeIdleCap,
		idle:     map[string]*list.Element{},
		idleList: list.New(),
		aliases:  map[string]string{},
	}
}

// gitKey is the map key of a root.
func gitKey(root string) string { return filepath.Clean(root) }

// watch adds a viewer of root and returns its release. The first viewer
// starts the root's goroutine, which reads at once.
func (g *gitWatcher) watch(root string) (release func()) { return g.watchWithRefresh(root, false) }

// A visible resumption refreshes even when another tab kept this root alive.
func (g *gitWatcher) watchFresh(root string) (release func()) { return g.watchWithRefresh(root, true) }

func (g *gitWatcher) watchWithRefresh(root string, fresh bool) (release func()) {
	alias := gitKey(root)
	// An already-active or retained spelling joins from RAM alone; only
	// a never-watched spelling pays the resolving lookup, off-lock.
	g.mu.Lock()
	if key, ok := g.aliases[alias]; ok && (g.roots[key] != nil || g.peekIdleLocked(key) != nil) {
		r, spawn := g.joinLocked(key, alias, gitIdentity{}, fresh)
		g.mu.Unlock()
		if spawn {
			go g.run(key, r)
		}
		return g.releaseFor(key, r, alias)
	} else if ok {
		delete(g.aliases, alias) // stale spelling: resolve it fresh below
	}
	g.mu.Unlock()

	id := gitIdentityFor(root)

	g.mu.Lock()
	key := id.key
	if k, ok := g.aliases[alias]; ok {
		key = k // a concurrent watch registered this spelling meanwhile
	}
	r, spawn := g.joinLocked(key, alias, id, fresh)
	g.mu.Unlock()
	if spawn {
		go g.run(key, r)
	}
	return g.releaseFor(key, r, alias)
}

// joinLocked attaches one viewer of alias to the root at key, creating
// (or restoring from idle retention, or adopting a legacy lexical-keyed
// entry) and reporting whether its worker must be spawned. A fresh join
// coalesces into the root's pending forced wake. Caller holds g.mu;
// id is the caller's resolution (zero on the RAM alias path, where the
// stored root or retained entry already carries the identity).
func (g *gitWatcher) joinLocked(key, alias string, id gitIdentity, fresh bool) (*gitRoot, bool) {
	if g.roots == nil {
		g.roots = map[string]*gitRoot{}
	}
	register := func(r *gitRoot) {
		if r.admin != "" {
			g.ensureIdleLocked()
			g.aliases[alias] = key
		}
	}
	if r := g.roots[key]; r != nil {
		r.addViewerLocked(alias)
		register(r)
		if fresh {
			r.force = true
			signal(r.wake)
		}
		return r, false
	}
	if alias != key {
		if r := g.roots[alias]; r != nil {
			// A legacy entry seeded under the lexical key: adopt it under
			// the canonical key so its badge (and this worker) is shared.
			delete(g.roots, alias)
			g.roots[key] = r
			if r.admin == "" {
				r.admin = id.admin
			}
			if r.opRoot == "" {
				r.opRoot = id.worktree
			}
			if r.opRoot == "" {
				r.opRoot = alias
			}
			if r.worktreeKey == "" {
				r.worktreeKey = id.worktreeKey
			}
			spawn := r.wake == nil
			if spawn {
				r.wake = make(chan struct{}, 1)
				signal(r.wake)
			}
			if fresh {
				r.force = true
			}
			r.addViewerLocked(alias)
			register(r)
			return r, spawn
		}
	}
	if e := g.takeIdleLocked(key); e != nil {
		badge := e.badge
		r := &gitRoot{
			wake:        make(chan struct{}, 1),
			badge:       &badge,
			gate:        e.gate,
			admin:       e.admin,
			opRoot:      e.opRoot,
			worktreeKey: e.worktreeKey,
			lastRead:    e.lastRead,
			force:       fresh,
		}
		signal(r.wake) // the restored worker's ordinary (non-forced) initial probe
		for _, a := range e.aliases {
			r.trackAliasLocked(a)
		}
		r.addViewerLocked(alias)
		g.roots[key] = r
		register(r)
		return r, true
	}
	opRoot := id.worktree
	if opRoot == "" {
		opRoot = alias
	}
	r := &gitRoot{
		wake:        make(chan struct{}, 1),
		admin:       id.admin,
		opRoot:      opRoot,
		worktreeKey: id.worktreeKey,
		force:       fresh,
	}
	signal(r.wake)
	r.addViewerLocked(alias)
	g.roots[key] = r
	register(r)
	return r, true
}

// trackAliasLocked remembers a spelling this root was ever watched under.
// Caller holds g.mu.
func (r *gitRoot) trackAliasLocked(alias string) {
	if r.aliasSet == nil {
		r.aliasSet = map[string]struct{}{}
	}
	r.aliasSet[alias] = struct{}{}
}

// addViewerLocked counts one viewer of alias. Caller holds g.mu.
func (r *gitRoot) addViewerLocked(alias string) {
	r.viewers++
	if r.aliasCounts == nil {
		r.aliasCounts = map[string]int{}
	}
	r.aliasCounts[alias]++
	r.trackAliasLocked(alias)
}

// releaseFor is the idempotent release of one watch of alias on r. Its
// last-viewer wake is ordinary, never forced: a fast reattach probes
// non-forced, and a worker that finds no viewer retains the root idle.
func (g *gitWatcher) releaseFor(key string, r *gitRoot, alias string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			r.viewers--
			if n := r.aliasCounts[alias]; n <= 1 {
				delete(r.aliasCounts, alias)
			} else {
				r.aliasCounts[alias] = n - 1
			}
			if r.viewers == 0 {
				signal(r.wake)
			}
		})
	}
}

// rootLockedForAlias returns the active root a watched spelling joins:
// the canonical root its alias registration names, else a legacy
// lexical-keyed entry. Caller holds g.mu.
func (g *gitWatcher) rootLockedForAlias(alias string) *gitRoot {
	if key, ok := g.aliases[alias]; ok {
		if r := g.roots[key]; r != nil {
			return r
		}
	}
	return g.roots[alias]
}

// refresh asks for an immediate read of root; false when no page watches
// it, which reads nothing. An unwatched refresh performs no hidden read:
// on a retained root it only invalidates the retained gate hint, so the
// next watch re-reads even when the metadata stamp is unchanged.
func (g *gitWatcher) refresh(root string) bool {
	if g == nil || root == "" {
		return false
	}
	alias := gitKey(root)
	forced := func(r *gitRoot) bool {
		if r == nil || r.viewers == 0 {
			return false
		}
		r.force = true
		signal(r.wake)
		return true
	}
	g.mu.Lock()
	if r := g.rootLockedForAlias(alias); forced(r) {
		g.mu.Unlock()
		return true
	}
	if key, ok := g.aliases[alias]; ok {
		if e := g.peekIdleLocked(key); e != nil {
			e.gate = gitReadGate{}
			g.mu.Unlock()
			return false
		}
	}
	g.mu.Unlock()

	id := gitIdentityFor(root)

	g.mu.Lock()
	defer g.mu.Unlock()
	key := id.key
	if k, ok := g.aliases[alias]; ok {
		key = k
	}
	if r := g.roots[key]; forced(r) {
		return true
	}
	if alias != key && forced(g.roots[alias]) {
		return true
	}
	if e := g.peekIdleLocked(key); e != nil {
		e.gate = gitReadGate{}
	}
	return false
}

// follow tells the watcher the repo figures replyID's live snapshot holds
// for root. It asks for a read of root, as refresh does, when they differ
// both from what that snapshot held before and from the last read; an
// unchanged snapshot asks for nothing, so a badge and a band that keep
// disagreeing never make the root read in a loop. A root no page watches, a
// root whose first read is still to land, and a snapshot without a branch
// ask for nothing.
func (g *gitWatcher) follow(root, replyID string, repo wslive.Repo) {
	if g == nil || root == "" || repo.Branch == "" {
		return
	}
	repo = followRepo(repo)
	alias := gitKey(root)
	apply := func(r *gitRoot) bool {
		if r == nil || r.viewers == 0 {
			return false
		}
		if seen, ok := r.seen[replyID]; ok && seen == repo {
			return true
		}
		if r.seen == nil {
			r.seen = map[string]wslive.Repo{}
		}
		r.seen[replyID] = repo
		if r.badge == nil || (r.badge.State == gitOK && followRepo(r.badge.Repo) == repo) {
			return true
		}
		r.force = true
		signal(r.wake)
		return true
	}
	g.mu.Lock()
	if apply(g.rootLockedForAlias(alias)) {
		g.mu.Unlock()
		return
	}
	g.mu.Unlock()

	id := gitIdentityFor(root)

	g.mu.Lock()
	defer g.mu.Unlock()
	key := id.key
	if k, ok := g.aliases[alias]; ok {
		key = k
	}
	if r := g.roots[key]; apply(r) {
		return
	}
	if alias != key {
		apply(g.roots[alias])
	}
}

// followRepo is r in the form follow compares: as a snapshot keeps it, and
// without the folder, which the badge never reads, or the figures only the
// badge reads (conflicts, operation, line counts), which no snapshot brings.
func followRepo(r wslive.Repo) wslive.Repo {
	r = wslive.CleanRepo(r)
	r.Folder = ""
	r.Conflicted, r.OpState, r.AddedLines, r.DeletedLines = 0, "", 0, 0
	return r
}

// badge is root's badge: its last read (active or retained idle), or
// pending before the first; nil for an empty root. The returned copy
// carries the requested spelling as Root and the resolved worktree's
// digest as WorktreeKey (empty when unresolved). An already-watched or
// retained spelling is served from RAM alone; only a never-watched
// spelling pays the resolving lookup, off-lock, so page renders of an
// active root touch no filesystem.
func (g *gitWatcher) badge(root string) *GitBadge {
	if g == nil || root == "" {
		return nil
	}
	alias := gitKey(root)
	g.mu.Lock()
	if b := g.cachedBadgeLocked(root, alias); b != nil {
		g.mu.Unlock()
		return b
	}
	g.mu.Unlock()

	id := gitIdentityFor(root)

	g.mu.Lock()
	defer g.mu.Unlock()
	if b := g.badgeForIdentityLocked(root, alias, id); b != nil {
		return b
	}
	return &GitBadge{State: gitPending, Root: root, WorktreeKey: id.worktreeKey}
}

// cachedBadge is badge's passive RAM-only form for non-render readers
// (overviews, alerts, history, the bootstrap prompt): it never resolves
// the filesystem, so a spelling no watch ever registered reads pending
// here even though badge could resolve it. Nil for an empty root.
func (g *gitWatcher) cachedBadge(root string) *GitBadge {
	if g == nil || root == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if b := g.cachedBadgeLocked(root, gitKey(root)); b != nil {
		return b
	}
	return &GitBadge{State: gitPending, Root: root}
}

// cachedBadgeLocked serves root from the alias registry, an active root,
// a retained idle entry, or a legacy lexical-keyed entry, RAM only.
// Caller holds g.mu.
func (g *gitWatcher) cachedBadgeLocked(root, alias string) *GitBadge {
	if key, ok := g.aliases[alias]; ok {
		if r := g.roots[key]; r != nil {
			return badgeCopyOf(r, root, "")
		}
		if e := g.peekIdleLocked(key); e != nil {
			return idleBadgeCopy(e, root)
		}
	}
	if r := g.roots[alias]; r != nil {
		return badgeCopyOf(r, root, "")
	}
	return nil
}

// badgeForIdentityLocked is badge's slow path once root resolved off-lock:
// the canonical root, a legacy lexical entry, or the retained entry.
// Caller holds g.mu.
func (g *gitWatcher) badgeForIdentityLocked(root, alias string, id gitIdentity) *GitBadge {
	if r := g.roots[id.key]; r != nil {
		return badgeCopyOf(r, root, id.worktreeKey)
	}
	if alias != id.key {
		if r := g.roots[alias]; r != nil {
			return badgeCopyOf(r, root, id.worktreeKey)
		}
	}
	if e := g.peekIdleLocked(id.key); e != nil {
		return idleBadgeCopy(e, root)
	}
	return nil
}

// badgeCopyOf copies r's last read (pending before its first), stamped
// with the requested spelling and the worktree digest.
func badgeCopyOf(r *gitRoot, root, digest string) *GitBadge {
	var b GitBadge
	if r.badge != nil {
		b = *r.badge
	} else {
		b = GitBadge{State: gitPending}
	}
	b.Root = root
	if r.worktreeKey != "" {
		b.WorktreeKey = r.worktreeKey
	} else if digest != "" {
		b.WorktreeKey = digest
	} else if r.badge == nil {
		b.WorktreeKey = ""
	}
	return &b
}

func idleBadgeCopy(e *gitBadgeIdleEntry, root string) *GitBadge {
	b := e.badge
	b.Root = root
	b.WorktreeKey = e.worktreeKey
	return &b
}

// run is a watched root's goroutine: it reads on each wake or interval
// while the root has a viewer, and ends once it has none, retaining a
// resolved root's last badge+gate idle (viewed). This worker alone owns
// r.gate; forced wakes (watchFresh/refresh/follow) coalesce in r.force,
// ordinary wakes never force, so a restored root's first probe stays
// non-forced and an unchanged stamp suppresses the read.
func (g *gitWatcher) run(key string, r *gitRoot) {
	opRoot := r.opRoot
	if opRoot == "" {
		opRoot = key
	}
	last := r.lastRead
	// tick is the interval wait since the last read; nil before the first,
	// which the first viewer's wake starts.
	var tick <-chan time.Time
	for {
		woken := false
		select {
		case <-g.stop:
			return
		case <-r.wake:
			woken = true
		case <-tick:
		}
		if !g.viewed(key, r) {
			return
		}
		forced := g.takeForce(r)
		if forced {
			woken = true
		}
		if wait := g.gap - g.now().Sub(last); woken && !last.IsZero() && wait > 0 {
			// A refresh inside the gap after a read waits for its end;
			// requests that arrive meanwhile fold into that one read.
			select {
			case <-g.stop:
				return
			case <-g.after(wait):
			}
			select {
			case <-r.wake:
			default:
			}
			if !g.viewed(key, r) {
				return
			}
			if g.takeForce(r) {
				forced = true
			}
		}
		probe := g.probe
		if forced && g.probeFresh != nil {
			probe = g.probeFresh
		}
		stamp, probeErr := probe(opRoot)
		if probeErr != nil {
			stamp = ""
		}
		if !r.gate.needed(stamp, g.now(), forced) {
			tick = g.after(r.gate.delay(g.now(), g.interval))
			continue
		}
		badge := g.read(opRoot)
		last = g.now()
		r.gate.complete(stamp, last, badge.State == gitOK)
		badge.At = last.UnixMilli()
		badge.WorktreeKey = r.worktreeKey
		tick = g.after(r.gate.delay(last, g.interval))
		g.mu.Lock()
		same := r.badge != nil && sameBadge(*r.badge, badge)
		stored := badge
		r.badge = &stored
		r.lastRead = last
		aliases := r.activeAliases()
		g.mu.Unlock()
		if len(aliases) == 0 {
			aliases = []string{opRoot}
		}
		// A read that found what the last one did wakes no page: every
		// session page on the root would re-render for nothing. A changed
		// read wakes every active spelling, outside the lock, so each
		// spelling's wake token, bootstrap check, and caches invalidate
		// exactly as its own watch would.
		if !same && g.changed != nil {
			for _, alias := range aliases {
				g.changed(alias)
			}
		}
	}
}

// takeForce consumes r's coalesced forced wake, if any.
func (g *gitWatcher) takeForce(r *gitRoot) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	forced := r.force
	r.force = false
	return forced
}

// sameBadge reports whether two reads found the same standing: every field
// but At, which each read stamps.
func sameBadge(a, b GitBadge) bool {
	a.At, b.At = 0, 0
	return a == b
}

// viewed reports whether r still has a viewer and the daemon runs. When
// the last viewer has left it drops r from the watched roots and, for a
// resolved root with a read, retains its badge+gate passive-idle (no
// worker, viewer, or seen state survives); an unresolved root is dropped
// outright, exactly as before retention existed, so lexical fixtures and
// false cross-spelling matches cannot form. Called only by r's worker,
// which owns r.gate.
func (g *gitWatcher) viewed(key string, r *gitRoot) bool {
	select {
	case <-g.stop:
		return false
	default:
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.viewers > 0 {
		return true
	}
	if g.roots[key] == r {
		delete(g.roots, key)
	}
	if r.admin != "" && r.badge != nil {
		opRoot := r.opRoot
		if opRoot == "" {
			opRoot = key
		}
		aliases := make([]string, 0, len(r.aliasSet))
		for alias := range r.aliasSet {
			aliases = append(aliases, alias)
		}
		g.insertIdleLocked(&gitBadgeIdleEntry{
			key:         key,
			admin:       r.admin,
			opRoot:      opRoot,
			worktreeKey: r.worktreeKey,
			badge:       *r.badge,
			gate:        r.gate,
			lastRead:    r.lastRead,
			aliases:     aliases,
		})
		g.ensureIdleLocked()
		for _, alias := range aliases {
			g.aliases[alias] = key
		}
	} else {
		for alias := range r.aliasSet {
			if g.aliases[alias] == key {
				delete(g.aliases, alias)
			}
		}
	}
	return false
}

// signal sends on a one-slot channel without blocking.
func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// handleGitRefresh serves POST /s/<reply-id>/git: an immediate re-read of
// the session root's git handle. It needs the daemon's own Origin, as the
// other browser writes do, and answers 204 once the read is asked for (it
// lands on the page through the stream), or as a no-op before a viewer attaches.
func (d *Daemon) handleGitRefresh(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if d.index == nil || !ValidReplyID(replyID) {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	s, ok := d.index.Session(replyID)
	if !ok || s.Project == "" || d.git == nil {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	d.gitReads.invalidate(s.Project)
	d.git.refresh(s.Project)
	w.WriteHeader(http.StatusNoContent)
}
