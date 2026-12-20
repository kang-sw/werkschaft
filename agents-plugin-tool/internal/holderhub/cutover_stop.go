package holderhub

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// Bounds for the consented prior-minor holder stop. Holders and namespaces
// are handled one at a time (individual backpressure); every RPC and every
// wait stays inside the caller's context.
const (
	cutoverStopAckWait      = 15 * time.Second
	cutoverStopPollInterval = 100 * time.Millisecond
)

// StopPriorMinorHolders is the opt-in (--cutover-stop-holders) stop routine
// for Go holders, run under dashboard.lock on a first crossing. It never
// issues Ack and never fabricates consumption proof: a fresh starter cannot
// establish external proof that an exit was durably consumed by its original
// owner, so the only Ack accepted as proof is one already observed in the
// holder inventory after the current consumer issued it.
//
// Per namespace (both roots x core/pty/shard, validated exactly like the
// read-only preflight) it first reclaims only OS-proven-dead records through
// a DrainOnly Manager (guarded unlink, no spawn), then per live holder:
//
//   - a complete validated inventory of only exited-and-acked children (or
//     no children) is retired with Client.Shutdown, the result is verified,
//     and the record unlink is awaited boundedly;
//   - any other child is tracked by ID. Running children may receive a
//     non-retiring orphan stop (Client.AttachOrphan + Client.Stop) only when
//     no other connection holds them; a refused AttachOrphan never displaces
//     the current consumer. The holder is then polled boundedly until the
//     original consumer's own Ack is observed for every tracked child. A
//     tracked child that disappears (missing/expired) or stays unacked
//     fails closed without Shutdown, preserving the holder and its RAM
//     results for the original owner to settle on a later restart.
//
// Unsupported or unauthenticated records, unknown child states, and any
// namespace change during the stop likewise fail closed.
func StopPriorMinorHolders(ctx context.Context, dir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir == "" {
		return fmt.Errorf("holderhub: cutover stop requires a dashboard directory")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("holderhub: resolve dashboard directory: %w", err)
	}
	for _, root := range holderPreflightRoots(abs) {
		for _, kind := range []string{"core", "pty", "shard"} {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := stopCutoverHolderNamespace(ctx, root.cacheDir, kind); err != nil {
				return fmt.Errorf("holderhub: cutover stop %s %s namespace: %w", root.name, kind, err)
			}
		}
	}
	return nil
}

func stopCutoverHolderNamespace(ctx context.Context, cacheDir, kind string) error {
	dir, err := holderPreflightNamespaceDir(cacheDir, kind)
	if err != nil {
		return err
	}
	exists, err := holderPreflightOptionalDir(cacheDir)
	if err != nil || !exists {
		return err
	}
	holdersRoot := filepath.Join(cacheDir, holderPreflightHoldersGoDir)
	rootExists, err := holderPreflightOptionalDir(holdersRoot)
	if err != nil || !rootExists {
		return err
	}
	dirExists, err := holderPreflightOptionalDir(dir)
	if err != nil || !dirExists {
		return err
	}
	before, err := scanHolderPreflightNamespace(ctx, dir, kind)
	if err != nil {
		return err
	}
	if len(before.json) == 0 {
		after, err := scanHolderPreflightNamespace(ctx, dir, kind)
		if err != nil {
			return err
		}
		if !sameHolderPreflightScan(before, after) {
			return fmt.Errorf("holder namespace changed while reading")
		}
		return nil
	}

	// Dead-only guarded reclamation: a DrainOnly Manager discovers the
	// namespace and reclaims only records whose holder process is OS-proven
	// dead. It never spawns and never unlinks a live or indeterminate record.
	manager, err := core.NewManager(core.EnsureOptions{Kind: kind, CacheDir: cacheDir, DrainOnly: true})
	if err != nil {
		return fmt.Errorf("holder namespace manager: %w", err)
	}
	discoverCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	entries, discoverErr := manager.Discover(discoverCtx)
	cancel()
	_ = manager.Close()
	if discoverErr != nil {
		return fmt.Errorf("holder discovery failed: %w", discoverErr)
	}
	if len(entries) != len(before.json) {
		return fmt.Errorf("holder discovery returned an incomplete record set")
	}
	dead := make(map[string]bool)
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Name == "" || seen[entry.Name] {
			return fmt.Errorf("holder discovery returned a duplicate or unnamed record")
		}
		if _, ok := before.json[entry.Name]; !ok {
			return fmt.Errorf("holder discovery returned unexpected record %s", entry.Name)
		}
		seen[entry.Name] = true
		if entry.Dead {
			dead[entry.Name] = true
			continue
		}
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
	}
	mid, err := scanHolderPreflightNamespace(ctx, dir, kind)
	if err != nil {
		return err
	}
	for name := range mid.json {
		if _, ok := before.json[name]; !ok {
			return fmt.Errorf("holder namespace changed while reading")
		}
	}
	for name := range before.json {
		_, present := mid.json[name]
		if dead[name] && present {
			return fmt.Errorf("dead holder record %s was not reclaimed", name)
		}
		if !dead[name] && !present {
			return fmt.Errorf("holder namespace changed while reading")
		}
	}

	retired := make(map[string]bool)
	for _, entry := range entries {
		if dead[entry.Name] {
			continue
		}
		if err := stopCutoverHolder(ctx, dir, kind, entry); err != nil {
			return err
		}
		retired[entry.Name] = true
	}
	after, err := scanHolderPreflightNamespace(ctx, dir, kind)
	if err != nil {
		return err
	}
	for name := range after.json {
		if retired[name] || dead[name] {
			return fmt.Errorf("holder record %s remains after cutover stop", name)
		}
		if _, ok := before.json[name]; !ok {
			return fmt.Errorf("holder namespace changed while reading")
		}
	}
	return nil
}

// cutoverChildAcked classifies one inventory child. acked is true only for
// an exited child whose exit the original consumer already acknowledged;
// known is false for empty or unknown lifecycle states, which are never
// eligible for retirement.
func cutoverChildAcked(st core.Status) (acked, known bool) {
	switch st.State {
	case "exited":
		return st.Acked, true
	case "pending", "running", "cleanup_pending", "reserved":
		return false, true
	default:
		return false, false
	}
}

func stopCutoverHolder(ctx context.Context, dir, kind string, entry core.Discovered) error {
	record := entry.Record
	client, err := attachCutoverHolder(ctx, record)
	if err != nil {
		return fmt.Errorf("holder %s authentication failed: %w", entry.Name, err)
	}
	defer func() {
		if client != nil {
			_ = client.Close()
		}
	}()

	// Any dropped or lost event count on our intervening connection voids
	// the orphan-stop evidence; the holder is still preserved untouched.
	var degradedMu sync.Mutex
	degraded := false
	client.SetEventHandler(func(ev core.Event) {
		if ev.Dropped == 0 && ev.LostBefore == 0 {
			return
		}
		degradedMu.Lock()
		degraded = true
		degradedMu.Unlock()
	})
	isDegraded := func() bool {
		degradedMu.Lock()
		defer degradedMu.Unlock()
		return degraded
	}

	children, err := collectCutoverInventory(ctx, client)
	if err != nil {
		return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
	}
	tracked := make(map[string]bool)
	var running []string
	for _, st := range children {
		acked, known := cutoverChildAcked(st)
		if !known {
			return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
		}
		if !acked {
			tracked[st.ChildID] = true
		}
		if st.State == "running" {
			running = append(running, st.ChildID)
		}
	}
	if len(tracked) == 0 {
		return shutdownCutoverHolder(ctx, client, dir, kind, entry)
	}

	// Non-retiring orphan stop, only where safe: AttachOrphan succeeds only
	// while no connection holds the child, so a refusal (owned, unsupported,
	// or ordering uncertain) never displaces the current consumer. The
	// holder stays alive either way and the exit stays in its RAM.
	stoppedOrphan := false
	for _, id := range running {
		fence, err := attachOrphanCutoverHolder(ctx, client, id)
		if err != nil {
			continue
		}
		stoppedOrphan = true
		if err := stopCutoverChild(ctx, client, id, fence.AttachmentEpoch); err != nil {
			return fmt.Errorf("holder %s child %s orphan stop failed: %w", entry.Name, id, err)
		}
	}
	if stoppedOrphan {
		// Release our attachment so the original consumer can reclaim and
		// Ack through its normal durable path, then poll on a fresh client.
		_ = client.Close()
		client, err = attachCutoverHolder(ctx, record)
		if err != nil {
			return fmt.Errorf("holder %s authentication failed: %w", entry.Name, err)
		}
		if isDegraded() {
			return fmt.Errorf("holder %s child exit evidence had dropped or lost event counts", entry.Name)
		}
	}

	// Bounded wait for the original consumer's own Ack. This starter never
	// calls Ack, and Shutdown is permitted only after every tracked child
	// is observed exited-and-acked in a complete inventory.
	wait := time.NewTimer(cutoverStopAckWait)
	defer wait.Stop()
	ackedObserved := make(map[string]bool)
	for {
		children, err := collectCutoverInventory(ctx, client)
		if err != nil {
			return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
		}
		present := make(map[string]bool)
		var unacked []string
		for _, st := range children {
			acked, known := cutoverChildAcked(st)
			if !known {
				return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
			}
			present[st.ChildID] = acked
			if acked {
				ackedObserved[st.ChildID] = true
			}
			if !acked {
				tracked[st.ChildID] = true
				unacked = append(unacked, st.ChildID)
			}
		}
		for id := range tracked {
			if _, ok := present[id]; !ok && !ackedObserved[id] {
				return fmt.Errorf("holder %s child %s disappeared before original-consumer Ack", entry.Name, id)
			}
		}
		if len(unacked) == 0 {
			return shutdownCutoverHolder(ctx, client, dir, kind, entry)
		}
		poll := time.NewTimer(cutoverStopPollInterval)
		select {
		case <-ctx.Done():
			poll.Stop()
			return ctx.Err()
		case <-wait.C:
			poll.Stop()
			sort.Strings(unacked)
			return fmt.Errorf("holder %s children remain without original-consumer Ack: %s", entry.Name, strings.Join(unacked, ","))
		case <-poll.C:
		}
	}
}

// shutdownCutoverHolder retires a holder whose complete inventory is already
// eligible (every child exited-and-acked, or no children). The result is
// verified rather than trusted to Remaining accounting: retirement must be
// shutting down with nothing remaining and nothing newly stopped, because a
// newly stopped child would have an unconsumed exit. The record unlink is
// then awaited boundedly.
func shutdownCutoverHolder(ctx context.Context, client *core.Client, dir, kind string, entry core.Discovered) error {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	result, err := client.Shutdown(rpcCtx, core.ShutdownOptions{})
	cancel()
	if err != nil {
		return fmt.Errorf("holder %s shutdown failed: %w", entry.Name, err)
	}
	if !result.ShuttingDown || len(result.Remaining) > 0 || len(result.Stopped) > 0 {
		return fmt.Errorf("holder %s shutdown was not verified idle: shutting_down=%v stopped=%v remaining=%d", entry.Name, result.ShuttingDown, result.Stopped, len(result.Remaining))
	}
	return waitCutoverRecordUnlink(ctx, dir, kind, entry.Name)
}

func waitCutoverRecordUnlink(ctx context.Context, dir, kind, name string) error {
	wait := time.NewTimer(holderPreflightRPCTimeout)
	defer wait.Stop()
	for {
		scan, err := scanHolderPreflightNamespace(ctx, dir, kind)
		if err != nil {
			return err
		}
		if _, ok := scan.json[name]; !ok {
			return nil
		}
		poll := time.NewTimer(cutoverStopPollInterval)
		select {
		case <-ctx.Done():
			poll.Stop()
			return ctx.Err()
		case <-wait.C:
			poll.Stop()
			return fmt.Errorf("holder record %s still present after shutdown", name)
		case <-poll.C:
		}
	}
}

func attachCutoverHolder(ctx context.Context, record core.Record) (*core.Client, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return core.Attach(rpcCtx, record)
}

func collectCutoverInventory(ctx context.Context, client *core.Client) ([]core.Status, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return collectHolderInventory(rpcCtx, client)
}

func attachOrphanCutoverHolder(ctx context.Context, client *core.Client, id string) (core.Fence, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return client.AttachOrphan(rpcCtx, id, 0)
}

func stopCutoverChild(ctx context.Context, client *core.Client, id string, epoch uint64) error {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return client.Stop(rpcCtx, id, epoch)
}
