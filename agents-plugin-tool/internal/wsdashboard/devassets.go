package wsdashboard

import (
	"errors"
	"fmt"
	"io"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// DevSourceEnv names the environment variable that turns dev assets on for a
// daemon: the agents-plugin-tool source root whose dashboard and whiteboard
// assets the daemon compiles per source revision instead of its
// embedded copies. It is read by `ws-mcp dashboard` only, so the MCP server's
// own whiteboard pages keep the embedded assets. Unset is off.
const DevSourceEnv = "WS_MCP_DASHBOARD_DEV_SOURCE"

// init registers every dashboard live cache for central clearing on
// revert-to-nil, including liveGeneratedModules (declared in
// generated_assets.go) and the live web card scripts, Insights shell, Rig
// Studio sources and state-machine reference script (declared beside their
// routes), without lazy registration on first use.
func init() {
	liveDashboard.RegisterRevertClear()
	liveGeneratedModules.RegisterRevertClear()
	previewResponders.RegisterRevertClear()
	captureSerializers.RegisterRevertClear()
	liveWebFrameScript.RegisterRevertClear()
	liveWebInjectScript.RegisterRevertClear()
	liveInsightsShells.RegisterRevertClear()
	liveRigStudioSources.RegisterRevertClear()
	liveStateMachineReference.RegisterRevertClear()
}

// liveBuildReporter retains a live cache build failure for /dev/ems and
// /api/dev/live-source even when Cache.Load answers with last-good output.
// A hold that a nested load met mid-build is not a build failure: hold state
// is reported through held/hold_reason instead.
func liveBuildReporter(snap *wsdevassets.Snapshot) func(error) {
	return func(err error) {
		if err != nil && !errors.Is(err, wsdevassets.ErrHeld) {
			snap.RecordError(err)
			recordLiveBuildError(snap, snap.BuildError())
		}
	}
}

// EnableDevAssets turns dev assets on for this process from source, the
// source root; an empty source leaves them off. It fails when the root or its
// asset directories do not exist, rather than serving the embedded copy while
// the caller believes it edits the served one. A root that is mid Git
// operation or carries conflict markers still mounts, held: live routes answer
// 503 until the tree is clean, never the embedded copy.
func EnableDevAssets(source string) (*wsdevassets.Root, error) {
	if source == "" {
		return nil, nil
	}
	root, err := wsdevassets.Open(source)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", DevSourceEnv, err)
	}
	wsdevassets.Swap(root)
	return root, nil
}

// Serialize source changes with teardown even if HTTP Shutdown exhausts its
// drain budget while a swap request is still validating a source path. The
// returned status pairs the swapped snapshot with its epoch and retiring
// count from the same publication instant, so callers need no second read.
func (d *Daemon) swapDevAssets(root *wsdevassets.Root) (wsdevassets.PublicationStatus, bool) {
	d.liveAssetsMu.Lock()
	defer d.liveAssetsMu.Unlock()
	select {
	case <-d.stop:
		return wsdevassets.CurrentStatus(), false
	default:
		return wsdevassets.SwapWithStatus(root), true
	}
}

// swapDevAssetsProbed publishes a preflighted clean root under the same
// teardown serialization as swapDevAssets. pre is consumed.
func (d *Daemon) swapDevAssetsProbed(pre *wsdevassets.Preflight) (wsdevassets.PublicationStatus, bool) {
	d.liveAssetsMu.Lock()
	defer d.liveAssetsMu.Unlock()
	select {
	case <-d.stop:
		return wsdevassets.CurrentStatus(), false
	default:
		return wsdevassets.SwapProbed(pre), true
	}
}

func (d *Daemon) closeDevAssets() {
	d.liveAssetsMu.Lock()
	owner := d.liveAssetWatcher
	d.liveAssetsMu.Unlock()
	// stop is already closed; later swaps are refused under liveAssetsMu.
	// Drain watchers without holding the request publication lock.
	owner.Close()
}

// LogDevAssets writes the one-line notice that the daemon serves dev assets.
func LogDevAssets(w io.Writer, root *wsdevassets.Root) {
	if root != nil && w != nil {
		fmt.Fprintf(w, "dashboard: dev assets on: serving dashboard and whiteboard assets from %s (compiled per source revision; mermaid stays embedded)\n", root.Dir())
		if status := wsdevassets.CurrentStatus(); status.Held && status.Snapshot.Root == root {
			fmt.Fprintf(w, "dashboard: dev assets held: %s (live routes answer 503 until the source tree is clean)\n", status.HoldReason)
		}
	}
}
