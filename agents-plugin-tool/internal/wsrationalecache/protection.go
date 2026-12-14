package wsrationalecache

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

type liveWorktree struct {
	path string
	head string
}

type worktreeStanza struct {
	path     string
	head     string
	bare     bool
	prunable bool
}

// liveWindows returns the union of commit OIDs across every live worktree's
// recent-N window (including t.order pinned against concurrent HEAD movement)
// and a map from each live worktree root (plus t.root's original spelling for
// alias handling) to its window's boundary (oldest) OID.
func (m *Manager) liveWindows(ctx context.Context, runner wsgit.StdinStreamRunner, t backfillTarget) (protected map[string]bool, boundaries map[string]string, err error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	worktrees, err := listLiveWorktrees(ctx, runner, t.root)
	if err != nil {
		return nil, nil, err
	}

	protected = make(map[string]bool, len(t.order))
	for i, oid := range t.order {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		protected[oid] = true
	}

	// Retain one boundary per HEAD. Keeping every order here would multiply
	// memory by the number of worktrees even when their histories overlap.
	windows := make(map[string]string)
	if len(t.order) > 0 {
		windows[t.head] = t.order[len(t.order)-1]
	}

	boundaries = make(map[string]string, len(worktrees)+1)
	for _, wt := range worktrees {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		last, ok := windows[wt.head]
		if !ok {
			order, err := revList(ctx, runner, t.root, wt.head, m.opts.MaxHistoryCommits)
			if err != nil {
				return nil, nil, err
			}
			if len(order) == 0 {
				return nil, nil, fmt.Errorf("wsrationalecache: empty history for worktree %q", wt.path)
			}
			last = order[len(order)-1]
			windows[wt.head] = last
			for i, oid := range order {
				if i%ctxCheckStride == 0 {
					if err := ctx.Err(); err != nil {
						return nil, nil, err
					}
				}
				protected[oid] = true
			}
		}
		boundaries[wt.path] = last
	}
	if t.root != "" && len(t.order) > 0 {
		if _, ok := boundaries[t.root]; !ok {
			boundaries[t.root] = t.order[len(t.order)-1]
		}
	}
	return protected, boundaries, nil
}

// listLiveWorktrees streams `git worktree list --porcelain -z` and returns
// every non-bare, non-unborn, non-prunable worktree. It fails closed on git
// errors or malformed porcelain output.
func listLiveWorktrees(ctx context.Context, runner wsgit.StreamRunner, root string) ([]liveWorktree, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []liveWorktree
	var cur *worktreeStanza
	var sawStanza bool

	flush := func() error {
		if cur == nil {
			return nil
		}
		defer func() { cur = nil }()
		if cur.bare || cur.prunable {
			return nil
		}
		if cur.head == "" {
			return fmt.Errorf("wsrationalecache: malformed worktree porcelain: missing HEAD for %q", cur.path)
		}
		if isZeroOID(cur.head) {
			return nil
		}
		out = append(out, liveWorktree{path: cur.path, head: cur.head})
		return nil
	}

	err := runner.StreamGit(ctx, root, func(rd io.Reader) error {
		sc := bufio.NewScanner(rd)
		sc.Split(splitNul)
		for n := 0; sc.Scan(); n++ {
			if n%ctxCheckStride == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			line := sc.Text()
			switch {
			case line == "":
				if err := flush(); err != nil {
					return err
				}
			case strings.HasPrefix(line, "worktree "):
				if cur != nil {
					return fmt.Errorf("wsrationalecache: malformed worktree porcelain: unexpected worktree header before stanza end")
				}
				rawPath := strings.TrimPrefix(line, "worktree ")
				if rawPath == "" {
					return fmt.Errorf("wsrationalecache: malformed worktree porcelain: empty worktree path")
				}
				cur = &worktreeStanza{path: filepath.Clean(filepath.FromSlash(rawPath))}
				sawStanza = true
			case cur == nil:
				return fmt.Errorf("wsrationalecache: malformed worktree porcelain: unexpected line %q before worktree header", line)
			case strings.HasPrefix(line, "HEAD "):
				oid := strings.TrimPrefix(line, "HEAD ")
				if !isOID(oid) {
					return fmt.Errorf("wsrationalecache: malformed worktree porcelain: invalid HEAD %q", oid)
				}
				cur.head = oid
			case line == "bare":
				cur.bare = true
			case line == "prunable" || strings.HasPrefix(line, "prunable "):
				cur.prunable = true
			}
		}
		if err := sc.Err(); err != nil {
			return err
		}
		if err := flush(); err != nil {
			return err
		}
		if !sawStanza {
			return fmt.Errorf("wsrationalecache: malformed worktree porcelain: empty output")
		}
		return nil
	}, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return out, nil
}

func splitNul(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return i + 1, data[0:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func isZeroOID(s string) bool {
	if !isOID(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}
