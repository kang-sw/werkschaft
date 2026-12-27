package wsrationalecache

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// noShallow is the fingerprint of a clone without a shallow file.
const noShallow = "none"

const ctxCheckStride = 256

// headState is one synced view of a clone for a resolved HEAD.
type headState struct {
	store *store
	dir   string
	head  string
	fp    string
	// order is `git rev-list <head>`: the result order (parity with git log).
	order       []string
	truncatedAt int // zero for full history
	maxDBBytes  int64
	// pos is orderIndex(order), built once per call and shared by the
	// missing-OID scan and the load.
	pos map[string]int
	// complete says head was already a known-complete tip for fp.
	complete bool
	// incomplete says more than the caller's limit was missing; nothing was
	// fetched.
	incomplete bool
	// trimKey identifies the capped window even on a read without inserts.
	trimKey *staleKey
	// stale says capped delta inserts crossed the trim threshold.
	stale bool
}

// commits serves one pathless scan: sync the small delta inline, then load
// rows in rev-list order. A gap above DeltaLimit reports not-served.
func (m *Manager) commits(ctx context.Context, runner wsgit.StdinStreamRunner, root string, q wsrationale.CommitQuery) (wsrationale.CommitSet, bool, error) {
	st, release, err := m.syncHead(ctx, runner, root, m.opts.DeltaLimit)
	if err != nil {
		return wsrationale.CommitSet{}, false, err
	}
	if release == nil {
		return wsrationale.CommitSet{}, false, nil
	}
	defer release()
	if st.incomplete {
		m.onIncomplete(root, runner)
		return wsrationale.CommitSet{}, false, nil
	}
	// The committer_ts predicate applies whenever Since is set, even when
	// its boundary is at or before the epoch (SinceUnix <= 0).
	out, ok, err := st.store.load(ctx, st, q.Since != "", q.SinceUnix)
	// A budget refusal says nothing about tip completeness. Real pressure
	// and stale work remain eligible even for a previously checked scope.
	pagePressure := errors.Is(err, errPageBound)
	if pagePressure || errors.Is(err, errLoadBound) {
		if err := ctx.Err(); err != nil {
			return wsrationale.CommitSet{}, false, err
		}
		// A sibling trim can drop an uncapped tip while retaining its
		// rows. Repair the hint even if this refusal was already checked.
		if pagePressure || (st.truncatedAt == 0 && !st.complete) {
			m.onIncomplete(root, runner)
		} else {
			key := m.refusalKey(st.dir, st.head, q.Since)
			m.startLazy(root, runner, &key, st.trimKey, st.stale)
		}
		return wsrationale.CommitSet{}, false, nil
	}
	if err != nil {
		return wsrationale.CommitSet{}, false, err
	}
	if !ok {
		if st.complete {
			if err := st.store.dropTip(ctx, st.head); err != nil {
				fmt.Fprintf(m.opts.Log, "wsrationalecache: drop stale tip %s: %v\n", st.head, err)
			}
		}
		m.onIncomplete(root, runner)
		return wsrationale.CommitSet{}, false, nil
	}
	if st.trimKey != nil {
		m.startLazy(root, runner, nil, st.trimKey, st.stale)
	}
	if !st.complete && st.truncatedAt == 0 {
		// load verified every rev-list OID in its snapshot; the tip is only a
		// fast-path hint, so failing to record it never fails the query.
		if err := st.store.recordTip(ctx, st.head, st.fp, st.pos, m.opts.Now()); err != nil {
			fmt.Fprintf(m.opts.Log, "wsrationalecache: record tip %s: %v\n", st.head, err)
		}
	}
	return wsrationale.CommitSet{Commits: out, TruncatedAt: st.truncatedAt}, true, nil
}

// oidRefusalScope separates OID-load refusal checks from the date scopes of
// pathless scans in the lazy refusal memo.
const oidRefusalScope = "oids"

// commitsByOIDs returns exactly the requested commits in oids order. A cache
// that already holds them answers from one read snapshot without listing
// history or writing. Otherwise it syncs like commits and loads again; a
// capped history never takes that second step to a result.
func (m *Manager) commitsByOIDs(ctx context.Context, runner wsgit.StdinStreamRunner, root string, oids []string) ([]wsrationale.Commit, bool, error) {
	checkOpen := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closed {
			return ErrClosed
		}
		return nil
	}
	if len(oids) == 0 {
		if err := checkOpen(); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	pos := orderIndex(oids)
	if len(pos) != len(oids) {
		return nil, false, nil
	}
	for _, oid := range oids {
		if !isOID(oid) {
			return nil, false, nil
		}
	}
	dir, err := wsstate.CloneProjectDir(m.opts.State, root)
	if err != nil {
		return nil, false, err
	}
	if err := checkOpen(); err != nil {
		return nil, false, err
	}
	if m.oversized(dir) {
		return nil, false, ctx.Err()
	}
	head, shallowPath, err := resolveHead(ctx, runner, root)
	if err != nil {
		return nil, false, err
	}
	fp, err := shallowFingerprint(shallowPath)
	if err != nil {
		return nil, false, err
	}
	h, err := m.acquire(ctx, dir)
	if err != nil {
		return nil, false, err
	}
	out, ok, err := h.st.loadByOIDs(ctx, fp, oids, pos, m.opts.MaxDBBytes)
	m.release(h)
	pagePressure := errors.Is(err, errPageBound)
	if pagePressure || errors.Is(err, errLoadBound) {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if pagePressure {
			m.onIncomplete(root, runner)
		} else {
			key := m.refusalKey(dir, head, oidRefusalScope)
			m.startLazy(root, runner, &key, nil, false)
		}
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if ok {
		return out, true, nil
	}

	// A commit is absent or the shallow boundary changed.
	st, release, err := m.syncHead(ctx, runner, root, m.opts.DeltaLimit)
	if err != nil {
		return nil, false, err
	}
	if release == nil {
		return nil, false, nil
	}
	defer release()
	if st.incomplete {
		m.onIncomplete(root, runner)
		return nil, false, nil
	}
	if st.truncatedAt != 0 {
		if st.trimKey != nil {
			m.startLazy(root, runner, nil, st.trimKey, st.stale)
		}
		return nil, false, nil
	}
	out, ok, err = st.store.loadByOIDs(ctx, st.fp, oids, pos, st.maxDBBytes)
	pagePressure = errors.Is(err, errPageBound)
	if pagePressure || errors.Is(err, errLoadBound) {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if pagePressure || !st.complete {
			m.onIncomplete(root, runner)
		} else {
			key := m.refusalKey(st.dir, st.head, oidRefusalScope)
			m.startLazy(root, runner, &key, nil, false)
		}
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !ok {
		if st.complete {
			if err := st.store.dropTip(ctx, st.head); err != nil {
				fmt.Fprintf(m.opts.Log, "wsrationalecache: drop stale tip %s: %v\n", st.head, err)
			}
		}
		m.onIncomplete(root, runner)
		return nil, false, nil
	}
	if !st.complete {
		// recordTip rechecks the whole window, not only the loaded OIDs.
		if err := st.store.recordTip(ctx, st.head, st.fp, st.pos, m.opts.Now()); err != nil {
			fmt.Fprintf(m.opts.Log, "wsrationalecache: record tip %s: %v\n", st.head, err)
		}
	}
	return out, true, nil
}

// syncHead resolves root's HEAD and shallow state, syncs the shallow
// fingerprint, lists rev-list order, and fetches missing commits inline when
// at most limit are missing (limit < 0: no limit). The returned release
// must be called when the caller is done with st.store.
func (m *Manager) syncHead(ctx context.Context, runner wsgit.StdinStreamRunner, root string, limit int) (headState, func(), error) {
	dir, err := wsstate.CloneProjectDir(m.opts.State, root)
	if err != nil {
		return headState{}, nil, err
	}
	if err := ctx.Err(); err != nil {
		return headState{}, nil, err
	}
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return headState{}, nil, ErrClosed
	}
	if m.oversized(dir) {
		return headState{}, nil, ctx.Err()
	}
	head, shallowPath, err := resolveHead(ctx, runner, root)
	if err != nil {
		return headState{}, nil, err
	}
	fp, err := shallowFingerprint(shallowPath)
	if err != nil {
		return headState{}, nil, err
	}
	h, err := m.acquire(ctx, dir)
	if err != nil {
		return headState{}, nil, err
	}
	release := func() { m.release(h) }
	fail := func(err error) (headState, func(), error) {
		release()
		return headState{}, nil, err
	}
	st := headState{store: h.st, dir: dir, head: head, fp: fp, maxDBBytes: m.opts.MaxDBBytes}
	if m.opts.MaxDBBytes > 0 {
		live, _, err := h.st.pageBytes(ctx)
		if err != nil {
			return fail(err)
		}
		if live > m.opts.MaxDBBytes {
			st.incomplete = true
			return st, release, nil
		}
	}
	if err := h.st.syncShallow(ctx, fp); err != nil {
		return fail(err)
	}
	if st.order, st.truncatedAt, err = m.window(ctx, runner, root, head); err != nil {
		return fail(err)
	}
	st.pos = orderIndex(st.order)
	if st.truncatedAt == 0 {
		if st.complete, err = h.st.tipComplete(ctx, head, fp); err != nil {
			return fail(err)
		}
		if st.complete {
			return st, release, nil
		}
	}
	missing, err := h.st.missing(ctx, st.order, st.pos)
	if err != nil {
		return fail(err)
	}
	if limit >= 0 && len(missing) > limit {
		st.incomplete = true
		return st, release, nil
	}
	if st.truncatedAt > 0 && len(st.order) > 0 {
		key := newStaleKey(dir, root, head, fp, st.order[len(st.order)-1])
		st.trimKey = &key
	}
	if len(missing) > 0 {
		if err := m.fetchAndInsert(ctx, h, writeInline, runner, root, fp, missing, m.opts.ChunkSize); err != nil {
			// A busy cache yields to Git. Preserve caller cancellation even
			// when the Git runner wraps it on a streamed flush.
			if ctxErr := ctx.Err(); ctxErr != nil || errors.Is(err, errResetBusy) ||
				errors.Is(err, errMaintenanceBusy) || errors.Is(err, ErrRepoTooLarge) {
				return fail(ctxErr)
			}
			return fail(err)
		}
		if m.opts.MaxDBBytes > 0 {
			live, _, err := h.st.pageBytes(ctx)
			if err != nil {
				return fail(err)
			}
			if live > m.opts.MaxDBBytes {
				st.incomplete = true
				return st, release, nil
			}
		}
		if st.trimKey != nil {
			p := m.protectedCount(dir, root)
			st.stale, err = h.st.staleProbe(ctx, st.trimKey.boundary, p+m.opts.TrimBatch)
			if err != nil {
				return fail(err)
			}
			if st.stale {
				m.markStale(*st.trimKey)
			}
		}
	}
	return st, release, nil
}

// resolveHead returns HEAD's commit OID and the clone's shallow file path in
// one git process. rev-parse prints --git-path output as it parses options
// and the --verify revision last (checked against git 2.50).
func resolveHead(ctx context.Context, runner wsgit.StreamRunner, root string) (head, shallowPath string, err error) {
	var out bytes.Buffer
	err = runner.StreamGit(ctx, root, func(rd io.Reader) error {
		_, err := io.Copy(&out, io.LimitReader(rd, 64<<10))
		return err
	}, "rev-parse", "--git-path", "shallow", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", "", err
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(out.String(), "\r\n", "\n"), "\n"), "\n")
	if len(lines) != 2 || !isOID(lines[1]) || lines[0] == "" {
		return "", "", fmt.Errorf("wsrationalecache: unexpected rev-parse output %q", out.String())
	}
	shallowPath = lines[0]
	if !filepath.IsAbs(shallowPath) {
		shallowPath = filepath.Join(root, filepath.FromSlash(shallowPath))
	}
	return lines[1], shallowPath, nil
}

// shallowFingerprint hashes the shallow file's content; an absent file is
// noShallow.
func shallowFingerprint(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return noShallow, nil
	}
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// window resolves head's rev-list window bounded by MaxHistoryCommits.
// When history exceeds MaxHistoryCommits, it returns the newest
// MaxHistoryCommits OIDs and truncatedAt == MaxHistoryCommits; otherwise it
// returns the full order and truncatedAt == 0.
func (m *Manager) window(ctx context.Context, runner wsgit.StreamRunner, root, head string) ([]string, int, error) {
	limit := m.opts.MaxHistoryCommits
	maxCount := 0
	if limit > 0 {
		maxCount = limit + 1
	}
	order, err := revList(ctx, runner, root, head, maxCount)
	if err != nil {
		return nil, 0, err
	}
	if limit > 0 && len(order) > limit {
		return order[:limit], limit, nil
	}
	return order, 0, nil
}

// revList streams `git rev-list` for head (bounded to maxCount when > 0);
// its order is git log's default order.
func revList(ctx context.Context, runner wsgit.StreamRunner, root, head string, maxCount int) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	args := []string{"rev-list", head}
	if maxCount > 0 {
		args = []string{"rev-list", fmt.Sprintf("--max-count=%d", maxCount), head}
	}
	var order []string
	err := runner.StreamGit(ctx, root, func(rd io.Reader) error {
		sc := bufio.NewScanner(rd)
		for n := 0; sc.Scan(); n++ {
			if n%ctxCheckStride == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			if !isOID(line) {
				return fmt.Errorf("wsrationalecache: unexpected rev-list line %q", line)
			}
			order = append(order, line)
		}
		return sc.Err()
	}, args...)
	if err != nil {
		return nil, err
	}
	return order, nil
}

func isOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}
