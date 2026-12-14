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

// headState is one synced view of a clone for a resolved HEAD.
type headState struct {
	store *store
	head  string
	fp    string
	// order is `git rev-list <head>`: the result order (parity with git log).
	order       []string
	truncatedAt int // zero for full history
	// pos is orderIndex(order), built once per call and shared by the
	// missing-OID scan and the load.
	pos map[string]int
	// complete says head was already a known-complete tip for fp.
	complete bool
	// incomplete says more than the caller's limit was missing; nothing was
	// fetched.
	incomplete bool
}

// commits serves one pathless scan: sync the small delta inline, then load
// rows in rev-list order. A gap above DeltaLimit reports not-served.
func (m *Manager) commits(ctx context.Context, runner wsgit.StdinStreamRunner, root string, q wsrationale.CommitQuery) (wsrationale.CommitSet, bool, error) {
	st, release, err := m.syncHead(ctx, runner, root, m.opts.DeltaLimit)
	if err != nil {
		return wsrationale.CommitSet{}, false, err
	}
	defer release()
	if st.incomplete {
		m.onIncomplete(root, runner)
		return wsrationale.CommitSet{}, false, nil
	}
	// The committer_ts predicate applies whenever Since is set, even when
	// its boundary is at or before the epoch (SinceUnix <= 0).
	out, ok, err := st.store.load(ctx, st, q.Since != "", q.SinceUnix)
	if err != nil {
		return wsrationale.CommitSet{}, false, err
	}
	if !ok {
		if st.complete {
			if err := st.store.dropTip(ctx, st.head); err != nil {
				fmt.Fprintf(m.opts.Log, "wsrationalecache: drop stale tip %s: %v\n", st.head, err)
			}
		}
		return wsrationale.CommitSet{}, false, nil
	}
	if !st.complete {
		// load verified every rev-list OID in its snapshot; the tip is only a
		// fast-path hint, so failing to record it never fails the query.
		if err := st.store.recordTip(ctx, st.head, st.fp, len(st.order), m.opts.Now()); err != nil {
			fmt.Fprintf(m.opts.Log, "wsrationalecache: record tip %s: %v\n", st.head, err)
		}
	}
	return wsrationale.CommitSet{Commits: out, TruncatedAt: st.truncatedAt}, true, nil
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
	st := headState{store: h.st, head: head, fp: fp}
	if err := h.st.syncShallow(ctx, fp); err != nil {
		return fail(err)
	}
	if st.order, err = revList(ctx, runner, root, head); err != nil {
		return fail(err)
	}
	st.pos = orderIndex(st.order)
	if st.complete, err = h.st.tipComplete(ctx, head, fp); err != nil {
		return fail(err)
	}
	if st.complete {
		return st, release, nil
	}
	missing, err := h.st.missing(ctx, st.order, st.pos)
	if err != nil {
		return fail(err)
	}
	if limit >= 0 && len(missing) > limit {
		st.incomplete = true
		return st, release, nil
	}
	if err := h.st.fetchAndInsert(ctx, runner, root, fp, missing, m.opts.ChunkSize); err != nil {
		return fail(err)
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

// revList streams `git rev-list <head>`; its order is git log's default order.
func revList(ctx context.Context, runner wsgit.StreamRunner, root, head string) ([]string, error) {
	var order []string
	err := runner.StreamGit(ctx, root, func(rd io.Reader) error {
		sc := bufio.NewScanner(rd)
		for sc.Scan() {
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
	}, "rev-list", head)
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
