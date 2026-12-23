package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// legacyHolderScriptDirName is wsholder's staged-scripts directory name
// (its scriptDirName is unexported). Entries under it are inert scripts,
// never holder remnants, and are always left alone.
const legacyHolderScriptDirName = "bin"

// cutoverRemnantMove is one planned intact move into the quarantine batch.
type cutoverRemnantMove struct {
	path string
	meta map[string]string
}

// quarantineCutoverHolders is the post-floor holder-remnant quarantine step
// (decision (6685), holder half). It must be called ONLY under
// dashboard.lock, AFTER the trusted minor floor has been verified/committed
// and zero live prior-minor processes have been OS-verified, and BEFORE the
// caller re-stages cutover normally. It never runs from the strict
// no-consent preflight: VerifyCutoverQuiescent and PreflightGoHolders /
// PreflightLegacyHolders keep refusing these remnants for any caller
// without that proof.
//
// It plans the whole set before moving anything:
//   - Go holder records that are OS-proven dead-pending, plus unsupported/
//     unreadable (corrupt) records, in the live and legacy roots for the
//     core, pty and shard kinds (holderhub.PlanCutoverHolderRemnants — the
//     same census VerifyCutoverQuiescent runs, with those two classes
//     movable instead of refusing). A live or indeterminate record fails
//     the whole plan and nothing moves.
//   - Legacy Python holder remnants under <dir>/holders: every descriptor
//     file, holder directory and symlink, moved intact. The staged
//     scripts directory (holders/bin) is inert and left alone, as is every
//     unrelated file elsewhere.
//
// Each remnant moves intact by rename into the batch via batch.AddFile
// (timestamped, audited, never deleted). Inert coordination locks inside
// holder namespaces are not records and are left alone. Rerunning after an
// interruption is safe: moved remnants are absent and the plan converges to
// empty. Cancellation and transient IO abort before any move during
// planning; a remnant that vanishes between planning and its move is
// already-quarantined evidence and is skipped.
func quarantineCutoverHolders(ctx context.Context, dir string, batch *wsquarantine.Batch) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir == "" {
		return fmt.Errorf("holder cutover holder quarantine: empty dashboard directory")
	}
	if batch == nil {
		return fmt.Errorf("holder cutover holder quarantine: nil quarantine batch")
	}

	goRemnants, err := holderhub.PlanCutoverHolderRemnants(ctx, dir)
	if err != nil {
		return fmt.Errorf("holder cutover holder quarantine: %w", err)
	}
	pyRemnants, err := planLegacyPythonHolderRemnants(ctx, dir)
	if err != nil {
		return fmt.Errorf("holder cutover holder quarantine: %w", err)
	}

	remnants := make([]cutoverRemnantMove, 0, len(goRemnants)+len(pyRemnants))
	for _, r := range goRemnants {
		remnants = append(remnants, cutoverRemnantMove{path: r.Path, meta: map[string]string{
			"source": "go-holder-record",
			"root":   r.Root,
			"kind":   r.Kind,
			"class":  r.Reason,
		}})
	}
	remnants = append(remnants, pyRemnants...)

	for _, r := range remnants {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := batch.AddFile(r.path, r.meta); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue // vanished after planning: already quarantined
			}
			return fmt.Errorf("holder cutover holder quarantine: %w", err)
		}
	}
	return nil
}

// planLegacyPythonHolderRemnants lists the movable legacy Python remnants
// under <dir>/holders without mutating anything: every entry except the
// inert staged-scripts directory. A holders path that is itself a symlink
// or a non-directory is a single corrupt remnant and moves intact as a
// link/file. Unsupported entry types (devices, sockets, fifos) and any
// unreadable entry abort the plan before the caller moves anything.
func planLegacyPythonHolderRemnants(ctx context.Context, dir string) ([]cutoverRemnantMove, error) {
	holdersDir := filepath.Join(dir, wsholder.DirName)
	info, err := os.Lstat(holdersDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("legacy holders namespace is unreadable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return []cutoverRemnantMove{{path: holdersDir, meta: map[string]string{
			"source": "legacy-python-holder",
			"entry":  wsholder.DirName,
			"class":  "namespace",
		}}}, nil
	}
	entries, err := os.ReadDir(holdersDir)
	if err != nil {
		return nil, fmt.Errorf("legacy holders namespace is unreadable: %w", err)
	}
	var remnants []cutoverRemnantMove
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if name == legacyHolderScriptDirName {
			continue // inert staged scripts: never a remnant
		}
		path := filepath.Join(holdersDir, name)
		entryInfo, err := os.Lstat(path)
		if err != nil {
			return nil, fmt.Errorf("legacy holder entry %s is unreadable: %w", name, err)
		}
		if entryInfo.Mode()&os.ModeSymlink == 0 && !entryInfo.IsDir() && !entryInfo.Mode().IsRegular() {
			return nil, fmt.Errorf("legacy holder entry %s has an unsupported type %v", name, entryInfo.Mode())
		}
		remnants = append(remnants, cutoverRemnantMove{path: path, meta: map[string]string{
			"source": "legacy-python-holder",
			"entry":  name,
			"class":  "descriptor-or-directory",
		}})
	}
	sort.Slice(remnants, func(i, j int) bool { return remnants[i].path < remnants[j].path })
	return remnants, nil
}

// quarantineCutoverHosted is the post-floor hosted-exec quarantine step
// (decisions (6685)/(6732), hosted half). It must be called ONLY under
// dashboard.lock, AFTER the trusted minor floor has been verified/committed
// and zero live prior-minor processes have been OS-verified, and BEFORE the
// caller re-stages (PlanHostedCutover) and reconciles normally. That
// staging/reconciliation stays with the caller; this step moves nothing
// for a healthy store.
//
// It rechecks the store with execjob.PlanHostedCutoverQuarantine:
//   - healthy, including running rows: nothing moves; the caller stages
//     and reconciles the running rows normally afterwards.
//   - corrupt or orphaned: exec-jobs.db and ALL existing companions
//     (-wal/-shm/-journal) move together as ONE verified batch.AddGroup,
//     intact and audited. A sidecar-only orphan set moves as a group too.
//   - uncertain (cancellation, temporary SQLite locks, a source changed
//     while reading, transient IO, or any unclassified error): returns the
//     error and moves nothing, so a later retry can re-stage.
//
// Rerunning after an interruption is safe: after the group moves the store
// is cleanly missing (restart idempotent), and a crash mid-group leaves a
// remainder the next call classifies again.
func quarantineCutoverHosted(ctx context.Context, dir string, batch *wsquarantine.Batch) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir == "" {
		return fmt.Errorf("holder cutover hosted quarantine: empty dashboard directory")
	}
	if batch == nil {
		return fmt.Errorf("holder cutover hosted quarantine: nil quarantine batch")
	}

	paths, err := execjob.PlanHostedCutoverQuarantine(ctx, dir)
	if err != nil {
		return fmt.Errorf("holder cutover hosted quarantine: %w", err)
	}
	if len(paths) == 0 {
		return nil // healthy (running rows included): stage/reconcile normally
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := batch.AddGroup("exec-jobs", paths, map[string]string{
		"source": "hosted-exec-store",
		"class":  "corrupt-or-orphaned",
	}); err != nil {
		return fmt.Errorf("holder cutover hosted quarantine: %w", err)
	}
	return nil
}
