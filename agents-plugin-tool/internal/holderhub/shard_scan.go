package holderhub

import "time"

// ScanForRunnerStartup lets the runner publish after Core, PTY and legacy
// recovery, then reconcile shard ownership separately. The channel signals
// the end of a pass. Only the corresponding inventory can prove absence.
func (h *Hub) ScanForRunnerStartup() <-chan struct{} {
	done := h.ScanShardsForStartup()
	h.scanNonShards(true)
	return done
}

// ScanForExec refreshes the namespaces that can contain hosted exec jobs.
// In particular an exec retry must not wait behind a foreign shard drain.
func (h *Hub) ScanForExec() {
	h.ScanShardsForStartup()
	h.scanNonShards(false)
}

// ScanShardsForStartup joins concurrent startup callers to one background
// scan. A successful pass is reusable. A failed pass may be retried without
// rescanning Core or taking startupMu. All scan state is protected by mu.
func (h *Hub) ScanShardsForStartup() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || (!h.opts.RequireCoreShards && h.shardDiscovery == nil) {
		return nil
	}
	if h.shardScanning || (h.shardScan != 0 && !h.shardIncomplete &&
		(!h.coreShards || !h.coreInventoryIncompleteLocked())) {
		return h.shardScanDone
	}
	done := h.beginShardScanLocked()
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		h.shardScanMu.Lock()
		defer h.shardScanMu.Unlock()
		// An explicit scan may have taken the lock first and fulfilled
		// this request. Never run a second discovery for the same pass.
		h.mu.Lock()
		pending := h.shardScanning && h.shardScanDone == done
		h.mu.Unlock()
		if pending {
			h.scanShardsLocked()
		}
	}()
	return done
}

func (h *Hub) beginShardScanLocked() chan struct{} {
	h.shardScanning = true
	h.shardScanDone = make(chan struct{})
	return h.shardScanDone
}

// The caller holds shardScanMu, never startupMu or scanMu. Keep in-flight
// uncertainty visible even while resetting the preceding pass's error bit.
func (h *Hub) scanShardsLocked() {
	h.mu.Lock()
	if !h.shardScanning {
		h.beginShardScanLocked()
	}
	h.shardIncomplete = false
	closed := h.closed
	requireCore := h.opts.RequireCoreShards
	coreShards := h.coreShards || requireCore
	h.mu.Unlock()
	if !closed && coreShards {
		// gs- recovery shares Core discovery. The pass channel must cover
		// its correlation too, including retries after an uncertain census.
		h.scanNonShards(true)
	}
	if !closed && !requireCore {
		ctx, cancel := h.scanContext(30 * time.Second)
		h.scanManager(ctx, h.shardDiscovery, nil, "shard")
		cancel()
	}
	h.mu.Lock()
	h.shardIncomplete = h.shardIncomplete || h.closed
	h.shardScan++
	h.shardScanning = false
	close(h.shardScanDone)
	h.mu.Unlock()
}

func (h *Hub) markIncompleteLocked(kind string) {
	if kind == "shard" {
		h.shardIncomplete = true
	} else {
		h.incomplete = true
		if kind == "" || kind == "core" {
			h.coreUncertain = true
			h.coreUncertainFailure++
		}
	}
}

// Caller holds Hub.mu. Core completeness is independent of PTY uncertainty so
// an unrelated PTY failure cannot make missing gs- children look incomplete.
func (h *Hub) coreInventoryIncompleteLocked() bool {
	return !h.initialScanned || h.coreUncertain || h.coreInventoryInFlight > 0 ||
		h.coreShardInventoryErrorLocked() != nil
}

func (h *Hub) incompleteForLocked(id string) bool {
	if IsShardID(id) {
		return h.shardScanning || h.shardIncomplete || (h.shardDiscovery != nil && h.shardScan == 0) ||
			(h.coreShards && h.coreInventoryIncompleteLocked())
	}
	return h.incomplete
}
