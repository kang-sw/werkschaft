package wsdashboard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// parseSquadHotfixHEAD recognizes only the loose symbolic HEAD format. Unknown
// formats (including reftable placeholders) must never authorize hotfix mode.
func parseSquadHotfixHEAD(head string) string {
	const prefix = "ref: refs/heads/hotfix/"
	head = strings.TrimSuffix(strings.TrimSuffix(head, "\n"), "\r")
	if !strings.HasPrefix(head, prefix) {
		return ""
	}
	orig := strings.TrimPrefix(head, prefix)

	// Reject revision operators as well as invalid ref components: rev-parse
	// must verify a literal local branch, never an expression based on one.
	if orig == "" || strings.HasPrefix(orig, "hotfix/") || strings.ContainsAny(orig, " ~^:?*[\\") ||
		strings.Contains(orig, "..") || strings.Contains(orig, "@{") || strings.HasSuffix(orig, ".") {
		return ""
	}
	for _, c := range orig {
		if c <= 32 || c == 127 {
			return ""
		}
	}
	for _, part := range strings.Split(orig, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return ""
		}
	}
	return orig
}

func squadHotfixGitdir(path string) (string, error) {
	dot := filepath.Join(path, ".git")
	wsstate.CountFileIO("stat")
	info, err := os.Stat(dot)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return dot, nil
	}
	wsstate.CountFileIO("read_file")
	data, err := os.ReadFile(dot)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(string(data))
	if !strings.HasPrefix(text, "gitdir: ") {
		return "", os.ErrInvalid
	}
	dir := strings.TrimPrefix(text, "gitdir: ")
	if dir == "" || strings.ContainsAny(dir, "\r\n") {
		return "", os.ErrInvalid
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(path, dir)
	}
	return filepath.Clean(dir), nil
}

// HEAD evaluation costs one read and, only for a candidate, one local-only
// verification. arm admits ref watches before verification (additional setup
// I/O only for candidates). Removal/shutdown can terminate a stuck git.
func evaluateSquadHotfix(ctx context.Context, runner wsgit.Runner, path, gitdir string, arm func(string) bool) string {
	wsstate.CountFileIO("read_file")
	head, err := os.ReadFile(filepath.Join(gitdir, "HEAD"))
	if err != nil {
		if arm != nil {
			arm("")
		}
		return ""
	}
	orig := parseSquadHotfixHEAD(string(head))
	if arm != nil && !arm(orig) {
		return ""
	}
	if orig == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if runner == nil {
		runner = wsgit.ExecRunner{Env: []string{"GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"}}
	}
	_, err = runner.RunGit(ctx, path, "rev-parse", "--verify", "--quiet", "refs/heads/"+orig+"^{commit}")
	if err != nil {
		return ""
	}
	return orig
}

type squadHotfixWatch struct {
	cancel context.CancelFunc
	done   chan struct{}
	orig   string
}

type squadHotfixState struct {
	mu      sync.Mutex
	closed  bool
	watches map[string]*squadHotfixWatch
	workers sync.WaitGroup
	// Per-daemon seams are set before the first snapshot, never during use.
	startFile func(string, func(), func()) (func(), error)
	runner    wsgit.Runner
	evaluated func()
}

func (s *squadHotfixState) orig(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w := s.watches[key]; w != nil {
		return w.orig
	}
	return ""
}

func (d *Daemon) reconcileSquadHotfix(snap *squadSnapshot) {
	s := &d.hotfix
	s.mu.Lock()
	defer s.mu.Unlock()
	// Rebuild callbacks can overtake one another after releasing squad.mu.
	if s.closed || d.squad.snap.Load() != snap {
		return
	}
	for key, w := range s.watches {
		if _, ok := snap.worktrees[key]; !ok {
			delete(s.watches, key)
			w.cancel()
		}
	}
	for key, path := range snap.worktrees {
		if s.watches[key] != nil {
			continue
		}
		if s.watches == nil {
			s.watches = map[string]*squadHotfixWatch{}
		}
		ctx, cancel := context.WithCancel(context.Background())
		w := &squadHotfixWatch{cancel: cancel, done: make(chan struct{})}
		s.watches[key] = w
		s.workers.Add(1)
		go d.watchSquadHotfix(ctx, key, path, w)
	}
}

func (d *Daemon) publishSquadHotfix(key string, w *squadHotfixWatch, orig string, failed bool) {
	s := &d.hotfix
	s.mu.Lock()
	// Each allocated watch is a generation token: removed/replaced workers
	// cannot publish, even if their git verification completes late.
	if s.closed || s.watches[key] != w {
		s.mu.Unlock()
		return
	}
	changed := w.orig != orig
	w.orig = orig
	if failed {
		delete(s.watches, key)
	}
	s.mu.Unlock()
	if changed {
		d.squadDirty()
	}
}

func (d *Daemon) watchSquadHotfix(ctx context.Context, key, path string, w *squadHotfixWatch) {
	defer d.hotfix.workers.Done()
	defer close(w.done)
	gitdir, err := squadHotfixGitdir(path)
	if err != nil {
		d.publishSquadHotfix(key, w, "", true)
		return
	}
	events, failures := make(chan struct{}, 1), make(chan struct{}, 1)
	signal := func(ch chan struct{}) {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	start := d.hotfix.startFile
	if start == nil {
		start = wsdirwatch.StartFile
	}
	stop, err := start(filepath.Join(gitdir, "HEAD"), func() { signal(events) }, func() { signal(failures) })
	if stop != nil {
		defer stop()
	}
	if err != nil || stop == nil {
		d.publishSquadHotfix(key, w, "", true)
		return
	}
	// Ref watches belong to this worker and are joined before its done signal.
	var refStops []func()
	stopRefs := func() {
		for _, stop := range refStops {
			stop()
		}
		refStops = nil
	}
	defer stopRefs()
	armRefs := func(orig string) bool {
		stopRefs()
		if orig == "" {
			return true
		}
		common := gitdir
		wsstate.CountFileIO("read_file")
		data, err := os.ReadFile(filepath.Join(gitdir, "commondir"))
		if err == nil {
			common = strings.TrimSpace(string(data))
			if !filepath.IsAbs(common) {
				common = filepath.Join(gitdir, common)
			}
		} else if !os.IsNotExist(err) {
			return false
		}
		arm := func(dir, entry string) bool {
			stop, err := wsdirwatch.Start(dir, func(name string) {
				if name == "" || name == entry {
					signal(events)
				}
			}, func() { signal(events) })
			if stop != nil {
				refStops = append(refStops, stop)
			}
			return err == nil && stop != nil
		}
		if !arm(common, "packed-refs") {
			return false
		}
		// Watch the next missing component until the full loose-ref parent
		// exists. A removed directory invalidates only these ref watches.
		parent := filepath.Join(common, "refs", "heads", filepath.Dir(filepath.FromSlash(orig)))
		entry := filepath.Base(orig)
		for {
			wsstate.CountFileIO("stat")
			info, err := os.Stat(parent)
			if err == nil && info.IsDir() && arm(parent, entry) {
				return true
			}
			if err != nil && !os.IsNotExist(err) || parent == common || filepath.Dir(parent) == parent {
				return false
			}
			entry, parent = filepath.Base(parent), filepath.Dir(parent)
		}
	}
	evaluate := func() bool {
		for {
			orig := evaluateSquadHotfix(ctx, d.hotfix.runner, path, gitdir, armRefs)
			// Cancellation and HEAD watch failure outrank both a completed
			// probe and queued invalidations. Never publish a superseded probe.
			select {
			case <-ctx.Done():
				return false
			default:
			}
			select {
			case <-failures:
				d.publishSquadHotfix(key, w, "", true)
				return false
			default:
			}
			select {
			case <-events:
				continue
			default:
			}
			d.publishSquadHotfix(key, w, orig, false)
			if d.hotfix.evaluated != nil {
				d.hotfix.evaluated()
			}
			return true
		}
	}
	if !evaluate() {
		return
	}
	var timer *time.Timer
	var tick <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-failures:
			d.publishSquadHotfix(key, w, "", true)
			return
		case <-events:
			if timer == nil {
				timer = time.NewTimer(25 * time.Millisecond)
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(25 * time.Millisecond)
			}
			tick = timer.C
		case <-tick:
			tick = nil
			if !evaluate() {
				return
			}
		}
	}
}

func (s *squadHotfixState) close() {
	s.mu.Lock()
	s.closed = true
	for key, w := range s.watches {
		delete(s.watches, key)
		w.cancel()
	}
	s.mu.Unlock()
	s.workers.Wait()
}
