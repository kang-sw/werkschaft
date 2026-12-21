package holderhub

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// ErrCutoverHoldersActive reports identified active Go holder child states
// (pending, running, cleanup_pending, reserved, or exited without ack) found
// by the cutover preflight. It deliberately does not wrap empty or unknown
// lifecycle states: those are identified only as unresolved, never modal.
var ErrCutoverHoldersActive = errors.New("prior-minor holders still active")

const (
	holderPreflightRPCTimeout    = 30 * time.Second
	maxHolderPreflightChildren   = 1 << 17
	holderPreflightHoldersGoDir  = "holders-go"
	holderPreflightLockStart     = ".start.lock"
	holderPreflightLockOwner     = ".owner.lock"
	holderPreflightRecordSuffix  = ".json"
	holderPreflightLiveCacheRoot = "live"
)

type holderPreflightRoot struct {
	name     string
	cacheDir string
}

// holderPreflightRoots are the two cache roots scanned by cutover census and
// the consented stop: the live <dir>/live root and the pre-cutover <dir> root.
func holderPreflightRoots(abs string) []holderPreflightRoot {
	return []holderPreflightRoot{
		{holderPreflightLiveCacheRoot, filepath.Join(abs, holderPreflightLiveCacheRoot)},
		{"legacy", abs},
	}
}

// PreflightGoHolders verifies every Go holder namespace under the dashboard
// state directory dir: the live <dir>/live root and the pre-cutover <dir> root,
// each for Core, PTY, and shard kinds. It only discovers, authenticates, and
// lists: it never reclaims records, attaches children, or mutates holders.
func PreflightGoHolders(ctx context.Context, dir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir == "" {
		return errors.New("holderhub: preflight requires a dashboard directory")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("holderhub: resolve dashboard directory: %w", err)
	}
	for _, root := range holderPreflightRoots(abs) {
		for _, kind := range []string{"core", "pty", "shard"} {
			if err := PreflightGoHolderNamespace(ctx, root.cacheDir, kind); err != nil {
				return fmt.Errorf("holderhub: %s %s namespace: %w", root.name, kind, err)
			}
		}
	}
	return nil
}

// PreflightGoHolderNamespace verifies one Go holder kind namespace rooted at
// cacheDir. It validates the directory layout (no symbolic links, no
// unexpected entries), runs raw wsholdergo.Discover without Manager reclamation,
// requires every record to authenticate, and validates every listed page.
func PreflightGoHolderNamespace(ctx context.Context, cacheDir, kind string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if cacheDir == "" || !filepath.IsAbs(cacheDir) {
		return errors.New("holderhub: holder namespace requires an absolute cache directory")
	}
	dir, err := holderPreflightNamespaceDir(cacheDir, kind)
	if err != nil {
		return err
	}
	exists, err := holderPreflightOptionalDir(cacheDir)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	holdersRoot := filepath.Join(cacheDir, holderPreflightHoldersGoDir)
	rootExists, err := holderPreflightOptionalDir(holdersRoot)
	if err != nil {
		return err
	}
	if !rootExists {
		return nil
	}
	dirExists, err := holderPreflightOptionalDir(dir)
	if err != nil {
		return err
	}
	if !dirExists {
		return nil
	}
	before, err := scanHolderPreflightNamespace(ctx, dir, kind)
	if err != nil {
		return err
	}
	if len(before.json) == 0 {
		// Still recheck after the empty scan to catch a racing publication.
		after, err := scanHolderPreflightNamespace(ctx, dir, kind)
		if err != nil {
			return err
		}
		if !sameHolderPreflightScan(before, after) {
			return errors.New("holder namespace changed while reading")
		}
		return nil
	}

	discoverCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	discovered, err := core.Discover(discoverCtx, core.DiscoveryOptions{Kind: kind, CacheDir: cacheDir})
	cancel()
	if err != nil {
		return fmt.Errorf("holder discovery failed: %w", err)
	}
	if len(discovered) != len(before.json) {
		return errors.New("holder discovery returned an incomplete record set")
	}
	seenNames := make(map[string]bool, len(discovered))
	seenIDs := make(map[string]bool, len(discovered))
	for _, entry := range discovered {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Name == "" || seenNames[entry.Name] {
			return errors.New("holder discovery returned a duplicate or unnamed record")
		}
		if _, ok := before.json[entry.Name]; !ok {
			return fmt.Errorf("holder discovery returned unexpected record %s", entry.Name)
		}
		seenNames[entry.Name] = true
		if !entry.Supported || entry.Err != nil {
			if entry.Err != nil {
				return fmt.Errorf("holder record %s is unsupported or unreadable: %w", entry.Name, entry.Err)
			}
			return fmt.Errorf("holder record %s is unsupported or unreadable", entry.Name)
		}
		if !entry.Authenticated {
			return fmt.Errorf("holder record %s did not authenticate", entry.Name)
		}
		if err := entry.Record.Validate(entry.Name); err != nil {
			return fmt.Errorf("holder record %s is invalid: %w", entry.Name, err)
		}
		if seenIDs[entry.Record.ID] {
			return fmt.Errorf("holder record %s repeats a holder identity", entry.Name)
		}
		seenIDs[entry.Record.ID] = true

		rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
		client, err := core.Attach(rpcCtx, entry.Record)
		if err != nil {
			cancel()
			return fmt.Errorf("holder %s authentication failed: %w", entry.Name, err)
		}
		validateErr := ValidateHolderClient(rpcCtx, client)
		_ = client.Close()
		cancel()
		if validateErr != nil {
			return fmt.Errorf("holder %s inventory: %w", entry.Name, validateErr)
		}
	}
	if len(seenNames) != len(before.json) {
		return errors.New("holder discovery omitted a record")
	}
	after, err := scanHolderPreflightNamespace(ctx, dir, kind)
	if err != nil {
		return err
	}
	if !sameHolderPreflightScan(before, after) {
		return errors.New("holder namespace changed while reading")
	}
	return nil
}

// ValidateHolderClient validates a pure, read-only inventory from an
// authenticated Go holder client. Tenant-capable Core holders use the shared
// correlated Core/tenant inventory; every other holder walks all List pages.
// Only exited-and-acknowledged children are allowed.
func ValidateHolderClient(ctx context.Context, c *core.Client) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil {
		return errors.New("holder client is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	kind := c.Endpoint().Kind
	if kind == "" {
		kind = "core"
	}
	if kind == "core" && tenantCapable(c) {
		children, err := collectHolderInventory(ctx, c)
		if err != nil {
			return err
		}
		return validateHolderChildren(children)
	}
	// Listed holders validate streaming, page by page, so a large inventory
	// is never accumulated just to classify each child.
	return walkListedHolderInventory(ctx, c, validateHolderChild)
}

// collectHolderInventory returns the complete holder child inventory:
// tenant-capable Core holders use the shared correlated Core/tenant
// inventory, every other holder walks all List pages. It validates paging,
// service-state consistency, and child cursor ordering, but not lifecycle
// eligibility; callers classify each returned child themselves.
func collectHolderInventory(ctx context.Context, c *core.Client) ([]core.Status, error) {
	kind := c.Endpoint().Kind
	if kind == "" {
		kind = "core"
	}
	if kind == "core" && tenantCapable(c) {
		inv, _, err := correlatedCoreInventory(ctx, c)
		if err != nil {
			return nil, fmt.Errorf("Core tenant inventory is incomplete: %w", err)
		}
		if !validHolderServiceState(inv.State) {
			return nil, errors.New("Core holder inventory has an invalid service state")
		}
		return inv.Children, nil
	}
	return collectListedHolderInventory(ctx, c)
}

func collectListedHolderInventory(ctx context.Context, c *core.Client) ([]core.Status, error) {
	var children []core.Status
	err := walkListedHolderInventory(ctx, c, func(st core.Status) error {
		children = append(children, st)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return children, nil
}

// walkListedHolderInventory walks every List page of a listed holder,
// validating paging, service-state consistency, and child cursor ordering
// exactly as collectListedHolderInventory does, and visits each child in
// page order without retaining the inventory. A visit error (or any paging
// error) stops the walk immediately.
func walkListedHolderInventory(ctx context.Context, c *core.Client, visit func(core.Status) error) error {
	state := ""
	after := ""
	last := ""
	count := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := c.List(ctx, core.ListOptions{After: after})
		if err != nil {
			return err
		}
		if page.Children == nil {
			return errors.New("holder inventory page has no children field")
		}
		if !validHolderServiceState(page.State) {
			return errors.New("holder inventory has an invalid service state")
		}
		if state == "" {
			state = page.State
		} else if page.State != state {
			return errors.New("holder inventory service state changed between pages")
		}
		if len(page.Children) == 0 {
			if page.Next != "" {
				return errors.New("empty holder inventory page carries a next cursor")
			}
			if after != "" {
				return errors.New("holder inventory is missing its continuation terminal page")
			}
			return nil
		}
		for _, st := range page.Children {
			if st.ChildID == "" || st.ChildID <= last || (after != "" && st.ChildID <= after) {
				return errors.New("holder inventory child cursor is not strictly increasing")
			}
			last = st.ChildID
			count++
			if count > maxHolderPreflightChildren {
				return errors.New("holder inventory exceeds the preflight bound")
			}
			if visit != nil {
				if err := visit(st); err != nil {
					return err
				}
			}
		}
		if page.Next == "" {
			return nil
		}
		if page.Next != last {
			return errors.New("holder inventory next cursor does not match the last child")
		}
		if page.Next <= after {
			return errors.New("holder inventory next cursor does not advance")
		}
		after = page.Next
	}
}

func validateHolderChildren(children []core.Status) error {
	for _, st := range children {
		if err := validateHolderChild(st); err != nil {
			return err
		}
	}
	return nil
}

func validateHolderChild(st core.Status) error {
	switch st.State {
	case "exited":
		if !st.Acked {
			return fmt.Errorf("%w: holder child %s has an unacknowledged exit", ErrCutoverHoldersActive, st.ChildID)
		}
		return nil
	case "reserved":
		return fmt.Errorf("%w: holder child %s still holds a reservation", ErrCutoverHoldersActive, st.ChildID)
	case "pending", "running", "cleanup_pending":
		return fmt.Errorf("%w: holder child %s is still %s", ErrCutoverHoldersActive, st.ChildID, st.State)
	case "":
		return fmt.Errorf("holder child %s has no lifecycle state", st.ChildID)
	default:
		return fmt.Errorf("holder child %s has unknown lifecycle state %q", st.ChildID, st.State)
	}
}

func validHolderServiceState(state string) bool {
	return state == "accepting" || state == "draining" || state == "closed"
}

func holderPreflightNamespaceDir(cacheDir, kind string) (string, error) {
	root := filepath.Join(cacheDir, holderPreflightHoldersGoDir)
	switch kind {
	case "core":
		return root, nil
	case "pty":
		return filepath.Join(root, "pty"), nil
	case "shard":
		return filepath.Join(root, "shards"), nil
	default:
		return "", fmt.Errorf("unsupported holder kind %q", kind)
	}
}

func holderPreflightOptionalDir(path string) (bool, error) {
	info, err := wsstate.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("holder namespace path is unreadable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("holder namespace path is unsafe: symbolic link")
	}
	if !info.IsDir() {
		return false, errors.New("holder namespace path is not a directory")
	}
	return true, nil
}

type holderPreflightScan struct {
	names map[string]bool
	json  map[string]os.FileInfo
}

func scanHolderPreflightNamespace(ctx context.Context, dir, kind string) (holderPreflightScan, error) {
	scan := holderPreflightScan{names: make(map[string]bool), json: make(map[string]os.FileInfo)}
	entries, err := wsstate.ReadDir(dir)
	if err != nil {
		return scan, fmt.Errorf("holder namespace is unreadable: %w", err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return scan, err
		}
		name := entry.Name()
		// Inert coordination locks need no per-file stat: hundreds of
		// stale zero-byte .owner.lock/.start.lock files otherwise cost
		// an lstat per scan, twice per namespace. The directory entry's
		// own type still proves a lock is not a symlink or directory
		// (POSIX lock opens additionally use O_NOFOLLOW), and the name
		// still participates in the before/after stability compare.
		if strings.HasSuffix(name, holderPreflightLockStart) || strings.HasSuffix(name, holderPreflightLockOwner) {
			typ := entry.Type()
			if typ&fs.ModeSymlink != 0 {
				return scan, fmt.Errorf("holder namespace entry %s is unsafe: symbolic link", name)
			}
			if typ&fs.ModeDir != 0 || typ&fs.ModeNamedPipe != 0 || typ&fs.ModeSocket != 0 || typ&fs.ModeDevice != 0 {
				return scan, fmt.Errorf("holder namespace has unexpected entry %s", name)
			}
			scan.names[name] = true
			continue
		}
		info, err := wsstate.Lstat(filepath.Join(dir, name))
		if err != nil {
			return scan, fmt.Errorf("holder namespace entry is unreadable: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return scan, fmt.Errorf("holder namespace entry %s is unsafe: symbolic link", name)
		}
		if info.IsDir() {
			if kind == "core" && (name == "pty" || name == "shards") {
				scan.names[name] = true
				continue
			}
			return scan, fmt.Errorf("holder namespace has unexpected directory %s", name)
		}
		if !info.Mode().IsRegular() {
			return scan, fmt.Errorf("holder namespace has unexpected entry %s", name)
		}
		switch {
		case strings.HasSuffix(name, holderPreflightRecordSuffix):
			scan.names[name] = true
			scan.json[name] = info
		case strings.HasSuffix(name, holderPreflightLockStart), strings.HasSuffix(name, holderPreflightLockOwner):
			scan.names[name] = true
		default:
			return scan, fmt.Errorf("holder namespace has unexpected entry %s", name)
		}
	}
	return scan, nil
}

func sameHolderPreflightScan(a, b holderPreflightScan) bool {
	if len(a.names) != len(b.names) || len(a.json) != len(b.json) {
		return false
	}
	for name := range a.names {
		if !b.names[name] {
			return false
		}
	}
	for name, before := range a.json {
		after, ok := b.json[name]
		if !ok || !wsstate.SameFileMetadata(before, after) {
			return false
		}
	}
	return true
}
