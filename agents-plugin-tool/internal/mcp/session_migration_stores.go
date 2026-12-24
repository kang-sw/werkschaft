package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// whiteboardRevisionDir is wswhiteboard's reserved bookkeeping directory name
// for revision receipts (folderRevisionDir in internal/wswhiteboard/folders.go).
const whiteboardRevisionDir = "t2147483647"

// SessionMigrationStoresOptions configures a SessionMigrationStores instance.
type SessionMigrationStoresOptions struct {
	// DashboardDir is the daemon state directory holding whiteboards/ and
	// sessions/<replyID>/inbox/attachments/. When empty, resolved via
	// wsdashboard.Dir("").
	DashboardDir string
	// Boards is the daemon's held whiteboard store registry.
	Boards *WhiteboardStores
	// Mailbox is the daemon's lead mailbox, used by TransferMail.
	Mailbox *LeadMailbox
	// SessionRecords is the daemon's shared session record cache, kept
	// coherent by CopyAgenda and DiscardDestination.
	SessionRecords *SessionRecordCaches
	// CacheHome overrides WS_CACHE_HOME for the session key store when set.
	CacheHome string
	// Git runs git commands for LeasedWorktrees. Defaults to wsgit.ExecRunner{}.
	Git wsgit.Runner
	// WorktreePool resolves the configured worktree_pool value for (root, keys).
	// When nil, resolved via wsconfig.Resolver with builtin defaults and the
	// session store's overrides.
	WorktreePool func(root string, keys []string) string
	// Log receives non-fatal diagnostic lines (for example, skipped irregular
	// attachment entries). When nil, diagnostics are discarded.
	Log io.Writer
}

// SessionMigrationStores implements wsagent.SessionMigrationStores over the
// daemon's MCP-owned stores (whiteboard boards, inbox attachments, per-key
// session agenda, mailbox queue, and pooled worktree leases).
type SessionMigrationStores struct {
	dashboardDir string
	boards       *WhiteboardStores
	mailbox      *LeadMailbox
	sessions     *sessionStore
	git          wsgit.Runner
	worktreePool func(root string, keys []string) string
	leases       *worktreeLeaseRegistry
	log          io.Writer
}

var _ wsagent.SessionMigrationStores = (*SessionMigrationStores)(nil)

// NewSessionMigrationStores constructs a SessionMigrationStores backed by the
// daemon's shared registries and store options.
func NewSessionMigrationStores(opts SessionMigrationStoresOptions) *SessionMigrationStores {
	dir := strings.TrimSpace(opts.DashboardDir)
	if dir == "" {
		dir, _ = wsdashboard.Dir("")
	} else {
		dir = filepath.Clean(dir)
	}
	sessions := newSessionStore()
	sessions.cacheHome = opts.CacheHome
	sessions.records = opts.SessionRecords
	sessions.boards = opts.Boards

	gitRunner := opts.Git
	if gitRunner == nil {
		gitRunner = wsgit.ExecRunner{}
	}
	return &SessionMigrationStores{
		dashboardDir: dir,
		boards:       opts.Boards,
		mailbox:      opts.Mailbox,
		sessions:     sessions,
		git:          gitRunner,
		worktreePool: opts.WorktreePool,
		leases:       childWorktreeLeases,
		log:          opts.Log,
	}
}

func (s *SessionMigrationStores) logf(format string, args ...any) {
	if s.log != nil {
		fmt.Fprintf(s.log, format+"\n", args...)
	}
}

func (s *SessionMigrationStores) attachmentsDir(replyID string) string {
	return wsinbox.AttachmentsDir(wsinbox.Dir(wsdashboard.SessionDir(s.dashboardDir, replyID)))
}

// LeasedWorktrees answers the pooled worktrees of root leased to any of keys,
// merging the in-memory child lease registry with an on-disk scan of pooled
// worktrees' ws-worktree-lease.json files. Returned paths are absolute,
// deduplicated, and sorted.
func (s *SessionMigrationStores) LeasedWorktrees(ctx context.Context, root string, keys []string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	keySet := make(map[string]struct{}, len(keys))
	ownerIDs := make([]string, 0, len(keys)*2)
	ownerSeen := make(map[string]struct{}, len(keys)*2)
	addOwner := func(id string) {
		if id == "" {
			return
		}
		if _, dup := ownerSeen[id]; dup {
			return
		}
		ownerSeen[id] = struct{}{}
		ownerIDs = append(ownerIDs, id)
	}
	for _, raw := range keys {
		k := strings.TrimSpace(raw)
		if k == "" {
			continue
		}
		if _, dup := keySet[k]; dup {
			continue
		}
		keySet[k] = struct{}{}
		addOwner(k)
		addOwner(wsmailbox.ReplyID(k))
	}
	if len(keySet) == 0 {
		return nil, nil
	}

	seen := make(map[string]struct{})
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		p = filepath.Clean(p)
		if realPath, err := filepath.EvalSymlinks(p); err == nil {
			p = filepath.Clean(realPath)
		}
		seen[p] = struct{}{}
	}

	// (a) In-memory child lease registry (confirmed against each lease's
	// admin-dir lease file, evicting out-of-band releases).
	if s.leases != nil {
		paths, err := s.leases.unreleasedPathsForKeys(keySet, ownerIDs)
		if err != nil {
			return nil, err
		}
		for _, p := range paths {
			addPath(p)
		}
	}

	// (b) On-disk scan of pooled worktrees of root: one `git worktree list`
	// plus one lease-file read per pooled worktree (no status/log probes).
	root = strings.TrimSpace(root)
	if root != "" {
		runner := worktreeListReadOnlyRunner{s.git}
		entries, err := listWorktrees(ctx, runner, root)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			if !isPlainFolderNotGitRepo(s.git, root, err) {
				return nil, err
			}
		} else if len(entries) > 0 {
			mainRoot := entries[0].Path
			poolValue := s.resolveWorktreePoolValue(root, keys)
			roots := ownedPoolRoots(poolValue, mainRoot)
			for i, e := range entries {
				if i == 0 || e.Path == mainRoot || e.Prunable || !underAnyPool(roots, e.Path) || inPoolTrash(roots, e.Path) {
					continue
				}
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				adminDir, err := worktreeAdminDir(ctx, runner, e.Path)
				if ctxErr := ctx.Err(); ctxErr != nil {
					return nil, ctxErr
				}
				if err != nil {
					return nil, &wsagent.MigrationLeaseUncertainError{Err: fmt.Errorf("admin directory for %s: %w", e.Path, err)}
				}
				lease, err := migrationWorktreeLease(adminDir)
				if err != nil {
					return nil, err
				}
				if lease == nil {
					continue
				}
				if _, ok := keySet[strings.TrimSpace(lease.WorkerKey)]; ok {
					addPath(e.Path)
					continue
				}
				if _, ok := keySet[strings.TrimSpace(lease.ParentKey)]; ok {
					addPath(e.Path)
				}
			}
		}
	}

	if len(seen) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

func (s *SessionMigrationStores) resolveWorktreePoolValue(root string, keys []string) string {
	if s.worktreePool != nil {
		return s.worktreePool(root, keys)
	}
	adapter := sessionConfigAdapter{s: s.sessions}
	resolver := wsconfig.NewResolver(wsconfig.Options{RepoRoot: root}, builtinConfigDefaults(), adapter, adapter)
	// Validate the config files once: a malformed file would otherwise be
	// re-read and re-rejected for every key below.
	if err := resolver.Check(); err != nil {
		return ""
	}
	for _, raw := range keys {
		k := strings.TrimSpace(raw)
		if k == "" {
			continue
		}
		if rv, err := resolver.Get(k, wsconfig.ItemWorktreePool); err == nil {
			return rv.Value
		}
	}
	if rv, err := resolver.Get("", wsconfig.ItemWorktreePool); err == nil {
		return rv.Value
	}
	return ""
}

func isPlainFolderNotGitRepo(runner wsgit.Runner, root string, gitErr error) bool {
	if gitErr == nil {
		return false
	}
	if wsstate.IsNotRepositoryOutput(gitErr.Error()) {
		return true
	}
	if filepath.IsAbs(root) {
		if _, err := wsstate.PlainRoot(runnerEnviron(runner), root); err == nil {
			return true
		}
	}
	return false
}

// unreleasedPathsForKeys confirms and returns the paths of tracked leases
// whose ParentKey or Conversation is in ownerIDs or whose WorkerKey is in
// keySet, evicting stale entries whose lease file is gone or reassigned.
func (r *worktreeLeaseRegistry) unreleasedPathsForKeys(keySet map[string]struct{}, ownerIDs []string) ([]string, error) {
	matched := r.owned(ownerIDs...)
	seenPath := make(map[string]struct{}, len(matched))
	for _, l := range matched {
		seenPath[l.Path] = struct{}{}
	}
	if len(keySet) > 0 {
		r.mu.Lock()
		for _, l := range r.byPath {
			if _, ok := seenPath[l.Path]; ok {
				continue
			}
			if _, ok := keySet[strings.TrimSpace(l.WorkerKey)]; ok {
				seenPath[l.Path] = struct{}{}
				matched = append(matched, l)
			}
		}
		r.mu.Unlock()
	}
	if len(matched) == 0 {
		return nil, nil
	}
	var out []string
	for _, l := range matched {
		lease, err := migrationWorktreeLease(l.AdminDir)
		if err != nil {
			return nil, err
		}
		if lease == nil || lease.WorkerKey != l.WorkerKey || lease.ParentKey != l.ParentKey {
			r.forgetIf(l.Path, l.WorkerKey)
			continue
		}
		out = append(out, l.Path)
	}
	return out, nil
}

// migrationWorktreeLease distinguishes absence from unreadable or incomplete ownership.
func migrationWorktreeLease(adminDir string) (*worktreeLease, error) {
	uncertain := func(err error) (*worktreeLease, error) { return nil, &wsagent.MigrationLeaseUncertainError{Err: err} }
	if strings.TrimSpace(adminDir) == "" {
		return uncertain(errors.New("missing worktree admin directory"))
	}
	data, err := readTrackedWorktreeFile(filepath.Join(adminDir, worktreeLeaseFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return uncertain(err)
	}
	var lease worktreeLease
	if err := json.Unmarshal(data, &lease); err != nil {
		return uncertain(err)
	}
	if strings.TrimSpace(lease.WorkerKey) == "" || strings.TrimSpace(lease.ParentKey) == "" {
		return uncertain(errors.New("missing worktree lease ownership"))
	}
	return &lease, nil
}

// CopyWhiteboard exports src's whiteboard through WhiteboardStores' exclusive
// slot machinery, rewrites exact /s/<src.ReplyID>/attachment/<name> URLs inside
// topic logs and panels while keeping other members and _mockups/ bundles
// byte-identical and resetting revision receipts, and installs the rewritten
// archive into dst's empty board directory via wswhiteboard.LoadNewBoardDB.
// A source with no board is a no-op; an existing destination board is refused.
func (s *SessionMigrationStores) CopyWhiteboard(ctx context.Context, src, dst wsagent.MigrationSessionRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.boards == nil {
		return errWhiteboardOwner
	}
	srcReplyID := strings.TrimSpace(src.ReplyID)
	dstReplyID := strings.TrimSpace(dst.ReplyID)
	if !wsdashboard.ValidReplyID(srcReplyID) || !wsdashboard.ValidReplyID(dstReplyID) {
		return fmt.Errorf("copy whiteboard: valid source and destination reply-id are required")
	}
	if srcReplyID == dstReplyID {
		return fmt.Errorf("copy whiteboard: source and destination reply-id must differ")
	}

	srcDir := s.boards.boardDirForReplyID(srcReplyID)
	var archiveBytes []byte
	var hasBoard bool
	err := s.boards.useDirectoryQuiet(srcDir, src.Root, src.WSKey, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return nil
		}
		hasBoard = true
		var exportErr error
		archiveBytes, exportErr = slot.board.ExportArchive()
		return exportErr
	})
	if err != nil {
		return fmt.Errorf("copy whiteboard: export source %s: %w", srcReplyID, err)
	}
	if !hasBoard {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if stage := wsagent.CloneStageFromContext(ctx); stage != nil {
		return stage.Write("board", func(w io.Writer) error {
			return rewriteWhiteboardArchive(w, archiveBytes, srcReplyID, dstReplyID, whiteboardMigrationArchiveMaxBytes)
		})
	}
	tmpDir, err := os.MkdirTemp("", "ws-board-migrate-*")
	if err != nil {
		return fmt.Errorf("copy whiteboard: create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	zipPath := filepath.Join(tmpDir, "board.zip")
	zf, err := os.OpenFile(zipPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("copy whiteboard: create temp archive: %w", err)
	}
	rewriteErr := rewriteWhiteboardArchive(zf, archiveBytes, srcReplyID, dstReplyID, whiteboardMigrationArchiveMaxBytes)
	closeErr := zf.Close()
	if rewriteErr != nil {
		return fmt.Errorf("copy whiteboard: rewrite archive: %w", rewriteErr)
	}
	if closeErr != nil {
		return fmt.Errorf("copy whiteboard: write temp archive: %w", closeErr)
	}
	// The rewritten archive is on disk; drop the export before the load
	// reads it back so the two copies are never resident together.
	archiveBytes = nil

	dstDir := s.boards.boardDirForReplyID(dstReplyID)
	err = s.boards.useDirectoryQuiet(dstDir, dst.Root, dst.WSKey, nil, false, func(slot *whiteboardSlot) error {
		if slot.board != nil {
			return fmt.Errorf("destination board already exists: %w", os.ErrExist)
		}
		board, _, loadErr := wswhiteboard.LoadNewBoardDB(dstDir, zipPath, s.boards.options)
		if loadErr != nil {
			return loadErr
		}
		slot.board = board
		return nil
	})
	if err != nil {
		return fmt.Errorf("copy whiteboard: load destination %s: %w", dstReplyID, err)
	}
	return nil
}
