package holderhub

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Bounds for the consented prior-minor holder stop. Holders and namespaces
// are handled one at a time (individual backpressure); every RPC and every
// wait stays inside the caller's context.
const (
	// cutoverDeadOwnerWait bounds how long the dead-owner variant waits for
	// the drained prior-minor daemon to actually exit before refusing.
	cutoverDeadOwnerWait = 15 * time.Second
	// cutoverStopPollInterval is the first Ack-wait poll delay; polls back
	// off exponentially to cutoverStopPollMaxInterval so a blocked original
	// owner is not inventoried at a fixed 10 Hz for the whole wait.
	cutoverStopPollInterval    = 100 * time.Millisecond
	cutoverStopPollMaxInterval = time.Second
)

// cutoverStopAckWait bounds the wait for the original consumer's Ack after
// a non-retiring orphan stop. A variable seam so package tests can shrink
// the stall case instead of waiting the production bound.
var cutoverStopAckWait = 15 * time.Second

// cutoverTerminateVerifiedHolder is the verified-termination seam of the
// dead-owner force fallback. Production uses
// wsholdergo.TerminateVerifiedHolderProcess, which re-proves the record's
// OS start+image identity bound to the target before signalling and
// verifies exit before reclaiming the record; package tests substitute a
// fake so no real process is ever signalled by this package's tests.
var cutoverTerminateVerifiedHolder = core.TerminateVerifiedHolderProcess

func nextCutoverStopPollInterval(d time.Duration) time.Duration {
	d *= 2
	if d > cutoverStopPollMaxInterval {
		return cutoverStopPollMaxInterval
	}
	return d
}

// StopPriorMinorHolders is the opt-in (--cutover-stop-holders) stop routine
// for Go holders, run under dashboard.lock on a first crossing. In this
// default form it never issues Ack and never fabricates consumption proof: a
// fresh starter cannot establish external proof that an exit was durably
// consumed by its original owner, so the only Ack accepted as proof is one
// already observed in the holder inventory after the current consumer issued
// it.
//
// The single scoped exception is StopPriorMinorHoldersForDeadOwner: when a
// validated proof shows the 0.55 daemon that owned the holders is OS-proven
// dead, a holder whose record BinaryHash matches the proof and whose complete
// inventory is exclusively exited may be retired without its dead owner's
// Ack, provided every unacked exited child is positively detached from any
// other consumer (see that function). The exception never issues Ack, never
// applies to a live or indeterminate owner, and leaves every other refusal
// below unchanged.
//
// Per namespace (both roots x core/pty/shard, validated exactly like the
// read-only preflight) it first reclaims only OS-proven-dead records through
// a stateless discover-and-reclaim helper (guarded unlink, no spawn), then
// per live holder:
//
//   - a complete validated inventory of only exited-and-acked children (or
//     no children) is retired with Client.Shutdown, the result is verified,
//     and the record unlink is awaited boundedly;
//   - any other child is tracked by ID, but only when every unacked child
//     is running. A pre-existing exited-unacked result (or any
//     pending/reserved/cleanup_pending child) refuses the holder intact
//     with no orphan stop of any sibling: stopping more children could
//     push terminal results past retention and evict the unacked result
//     the original owner has yet to settle. Running children may receive a
//     non-retiring orphan stop (Client.AttachOrphan + Client.Stop) only when
//     no other connection holds them; a refused AttachOrphan never displaces
//     the current consumer. The holder is then polled boundedly (per-child
//     Status for listed holders, backing-off full inventories for
//     tenant-capable Core holders, with a complete final revalidation
//     before any retirement) until the original consumer's own Ack is
//     observed for every tracked child. A tracked child that disappears
//     (missing/expired) or stays unacked fails closed without Shutdown,
//     preserving the holder and its RAM results for the original owner to
//     settle on a later restart.
//
// Unsupported or unauthenticated records, unknown child states, and any
// namespace change during the stop likewise fail closed.
func StopPriorMinorHolders(ctx context.Context, dir string) error {
	return stopPriorMinorHolders(ctx, dir, nil)
}

// DeadOwnerProof identifies the drained prior-minor daemon whose holders a
// consented legacy rescue may retire without that dead owner's Ack. It is
// an identity claim only: the caller must have obtained it from the
// authenticated prior-minor daemon before draining it, and this package
// re-validates its shape, proves the PID OS-dead, and matches ContentHash
// against each holder record before the exception can apply to that holder.
type DeadOwnerProof struct {
	PID         int    `json:"pid"`
	Version     string `json:"version"`
	ContentHash string `json:"content_hash"`
}

// cutoverDeadOwner carries a format-validated proof into the stop. Death
// itself is proven by waitForCutoverOwnerDeath before any namespace is
// touched, and re-verified immediately before an excepted retirement.
type cutoverDeadOwner struct {
	proof DeadOwnerProof
}

// cutoverProcessExited is the OS death seam. Production uses
// wsholdergo.ProcessExited, which wraps queryProcessIdentity and reports
// death only on positive absent proof; package tests substitute outcomes.
var cutoverProcessExited = core.ProcessExited

// ValidateDeadOwnerProof checks the proof shape strictly: version is
// exactly 0.55.<patch> with no prefix, suffix, or leading-zero patch;
// ContentHash is exactly 64 lowercase hex characters (the form holder
// record BinaryHash values take); PID is within the unsigned-32 range
// holder records themselves validate.
func ValidateDeadOwnerProof(proof DeadOwnerProof) error {
	if proof.PID <= 0 || int64(proof.PID) > int64(1<<32-1) {
		return fmt.Errorf("dead-owner pid %d is out of range", proof.PID)
	}
	if !validCutoverDeadOwnerVersion(proof.Version) {
		return fmt.Errorf("dead-owner version %q is not a 0.55.x release", proof.Version)
	}
	if !validCutoverContentHash(proof.ContentHash) {
		return fmt.Errorf("dead-owner content hash is not 64 lowercase hex characters")
	}
	return nil
}

func validCutoverDeadOwnerVersion(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 || parts[0] != "0" || parts[1] != "55" {
		return false
	}
	patch := parts[2]
	if patch == "" || (len(patch) > 1 && patch[0] == '0') {
		return false
	}
	for _, r := range patch {
		if r < '0' || r > '9' {
			return false
		}
	}
	_, err := strconv.Atoi(patch)
	return err == nil
}

// ValidateDeadOwnerProofForCandidate is the candidate-relative scoped
// alternative to ValidateDeadOwnerProof for the production locked start:
// the proof is valid only when its version names the minor immediately
// below the candidate's major.minor (same major, candidate minor minus
// one, canonical patch), so a 0.57 candidate accepts a 0.56.x drained
// owner while a 0.56 candidate accepts exactly the historical 0.55.x
// shape. The candidate version may itself carry a valid prerelease
// and/or build suffix (see candidatePriorMinor); the proof version
// stays strict and bare — no prefix or suffix is ever accepted there.
// The standalone ValidateDeadOwnerProof keeps its strict 0.55.x
// contract unchanged for direct callers and tests. PID range and the
// 64-lowercase-hex content hash rules are identical.
func ValidateDeadOwnerProofForCandidate(proof DeadOwnerProof, candidateVersion string) error {
	if proof.PID <= 0 || int64(proof.PID) > int64(1<<32-1) {
		return fmt.Errorf("dead-owner pid %d is out of range", proof.PID)
	}
	wantMajor, wantMinor, err := candidatePriorMinor(candidateVersion)
	if err != nil {
		return err
	}
	if !validCutoverDeadOwnerVersionFor(proof.Version, wantMajor, wantMinor) {
		return fmt.Errorf("dead-owner version %q is not the minor immediately below candidate %q", proof.Version, candidateVersion)
	}
	if !validCutoverContentHash(proof.ContentHash) {
		return fmt.Errorf("dead-owner content hash is not 64 lowercase hex characters")
	}
	return nil
}

// candidatePriorMinor parses a canonical major.minor.patch candidate
// version and returns the major.minor immediately below it. The numeric
// core must stay canonical (digits only, no leading zeros, minor > 0),
// and the candidate may carry an optional "-<prerelease>" and/or
// "+<build>" suffix. Suffix identifiers are validated exactly like
// wsdashboard's parseVersion (internal/wsdashboard/version.go): each
// dot-separated identifier is non-empty and drawn from [0-9A-Za-z-];
// build metadata is cut before the prerelease so combined suffixes
// such as "0.56.1-canary.1+build.42" parse. A malformed or empty
// suffix fails closed. This package cannot import wsdashboard (it
// imports holderhub), so the identifier rule is mirrored locally in
// validCutoverCandidateDotIdentifiers.
func candidatePriorMinor(candidateVersion string) (int, int, error) {
	core := candidateVersion
	if base, build, hasBuild := strings.Cut(core, "+"); hasBuild {
		if !validCutoverCandidateDotIdentifiers(build) {
			return 0, 0, fmt.Errorf("candidate version %q is not a canonical major.minor.patch release", candidateVersion)
		}
		core = base
	}
	if base, suffix, hasPre := strings.Cut(core, "-"); hasPre {
		if !validCutoverCandidateDotIdentifiers(suffix) {
			return 0, 0, fmt.Errorf("candidate version %q is not a canonical major.minor.patch release", candidateVersion)
		}
		core = base
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return 0, 0, fmt.Errorf("candidate version %q is not a major.minor.patch release", candidateVersion)
	}
	nums := make([]int, 3)
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return 0, 0, fmt.Errorf("candidate version %q is not a canonical major.minor.patch release", candidateVersion)
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return 0, 0, fmt.Errorf("candidate version %q is not a canonical major.minor.patch release", candidateVersion)
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return 0, 0, fmt.Errorf("candidate version %q is not a canonical major.minor.patch release", candidateVersion)
		}
		nums[i] = n
	}
	if nums[1] == 0 {
		return 0, 0, fmt.Errorf("candidate version %q has no prior minor", candidateVersion)
	}
	return nums[0], nums[1] - 1, nil
}

func validCutoverDeadOwnerVersionFor(version string, wantMajor, wantMinor int) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || major != wantMajor || minor != wantMinor {
		return false
	}
	if parts[0] != strconv.Itoa(major) || parts[1] != strconv.Itoa(minor) {
		return false
	}
	patch := parts[2]
	if patch == "" || (len(patch) > 1 && patch[0] == '0') {
		return false
	}
	for _, r := range patch {
		if r < '0' || r > '9' {
			return false
		}
	}
	_, err := strconv.Atoi(patch)
	return err == nil
}

// validCutoverCandidateDotIdentifiers mirrors wsdashboard's
// validDotIdentifiers (internal/wsdashboard/version.go): s is a
// non-empty dot-separated list of non-empty [0-9A-Za-z-] identifiers.
func validCutoverCandidateDotIdentifiers(s string) bool {
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if part == "" {
			return false
		}
		for i := 0; i < len(part); i++ {
			c := part[i]
			if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '-') {
				return false
			}
		}
	}
	return true
}

func validCutoverContentHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for _, r := range hash {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// StopPriorMinorHoldersForDeadOwner is StopPriorMinorHolders plus the one
// scoped dead-owner exception. The proof is format-validated, then the
// owner's PID must become OS-proven dead within a bounded wait (a drain
// still completing is waited for; a live owner after the wait, or any
// indeterminate identity query, refuses before any holder is touched).
// Per holder, the exception additionally requires the authenticated
// record's BinaryHash to equal the proof hash, a complete inventory of
// exclusively exited children, and a successful orphan-only claim
// (AttachOrphan from each unacked child's next sequence, avoiding replay)
// for every unacked exited child: success is positive proof no other
// connection holds that child, and any refusal, displacement, missing or
// changed child, or non-exited child preserves the ordinary refusal. Ack
// is never issued and no result is fabricated; retirement still goes
// through the same verified Shutdown and record-unlink wait, and every
// namespace recheck and launch bound of the default form is unchanged.
//
// Residual live holders (running or mixed running/unacked inventories)
// first go through the same graceful orphan stop; only when that fails
// or stalls without the dead owner's Ack may the verified-termination
// fallback fire (see forceTerminateCutoverHolder), which re-proves owner
// death, hash match, record validity, a fresh detached claim for every
// unacked child, and the holder's OS start+image identity before any
// signal. The default StopPriorMinorHolders API never takes this path.
func StopPriorMinorHoldersForDeadOwner(ctx context.Context, dir string, proof DeadOwnerProof) error {
	if err := ValidateDeadOwnerProof(proof); err != nil {
		return fmt.Errorf("holderhub: cutover dead-owner proof is invalid: %w", err)
	}
	return stopPriorMinorHolders(ctx, dir, &cutoverDeadOwner{proof: proof})
}

// StopPriorMinorHoldersForDeadOwnerCandidate is the candidate-relative
// scoped alternative used by the production locked start: the proof's
// version must name the minor immediately below candidateVersion (see
// ValidateDeadOwnerProofForCandidate). Every other safeguard of
// StopPriorMinorHoldersForDeadOwner is unchanged.
func StopPriorMinorHoldersForDeadOwnerCandidate(ctx context.Context, dir string, proof DeadOwnerProof, candidateVersion string) error {
	if err := ValidateDeadOwnerProofForCandidate(proof, candidateVersion); err != nil {
		return fmt.Errorf("holderhub: cutover dead-owner proof is invalid for candidate: %w", err)
	}
	return stopPriorMinorHolders(ctx, dir, &cutoverDeadOwner{proof: proof})
}

// waitForCutoverOwnerDeath polls until pid is OS-proven dead, bounded by
// cutoverDeadOwnerWait and the caller's context. An identity query error is
// indeterminate, never death, and refuses immediately.
func waitForCutoverOwnerDeath(ctx context.Context, pid int) error {
	wait := time.NewTimer(cutoverDeadOwnerWait)
	defer wait.Stop()
	pollInterval := cutoverStopPollInterval
	for {
		exited, err := cutoverProcessExited(pid)
		if err != nil {
			return fmt.Errorf("holderhub: cutover owner pid %d death is indeterminate: %w", pid, err)
		}
		if exited {
			return nil
		}
		poll := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			poll.Stop()
			return ctx.Err()
		case <-wait.C:
			poll.Stop()
			return fmt.Errorf("holderhub: cutover owner pid %d is still alive after bounded drain wait", pid)
		case <-poll.C:
		}
		pollInterval = nextCutoverStopPollInterval(pollInterval)
	}
}

// verifyCutoverOwnerStillDead is the single-query recheck used immediately
// before an excepted retirement, so a PID reused after the initial proof
// cannot silently inherit the exception.
func verifyCutoverOwnerStillDead(pid int) error {
	exited, err := cutoverProcessExited(pid)
	if err != nil {
		return fmt.Errorf("holderhub: cutover owner pid %d death is indeterminate: %w", pid, err)
	}
	if !exited {
		return fmt.Errorf("holderhub: cutover owner pid %d is not proven dead", pid)
	}
	return nil
}

func stopPriorMinorHolders(ctx context.Context, dir string, owner *cutoverDeadOwner) error {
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
	if owner != nil {
		if err := waitForCutoverOwnerDeath(ctx, owner.proof.PID); err != nil {
			return err
		}
	}
	for _, root := range holderPreflightRoots(abs) {
		for _, kind := range []string{"core", "pty", "shard"} {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := stopCutoverHolderNamespace(ctx, root.cacheDir, kind, owner); err != nil {
				return fmt.Errorf("holderhub: cutover stop %s %s namespace: %w", root.name, kind, err)
			}
		}
	}
	return nil
}

func stopCutoverHolderNamespace(ctx context.Context, cacheDir, kind string, owner *cutoverDeadOwner) error {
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

	// Dead-only guarded reclamation: discover the namespace and reclaim only
	// records whose holder process is OS-proven dead. Never constructs a
	// holder manager, never spawns, and never unlinks a live or
	// indeterminate record.
	discoverCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	entries, discoverErr := core.DiscoverAndReclaimDead(discoverCtx, core.DiscoveryOptions{Kind: kind, CacheDir: cacheDir})
	cancel()
	if discoverErr != nil {
		return fmt.Errorf("holder discovery failed: %w", discoverErr)
	}
	if len(entries) != len(before.json) {
		return fmt.Errorf("holder discovery returned an incomplete record set")
	}
	dead := make(map[string]bool)
	seen := make(map[string]bool, len(entries))
	seenIDs := make(map[string]bool, len(entries))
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
		if entry.Record.ID != "" {
			if seenIDs[entry.Record.ID] {
				return fmt.Errorf("holder record %s repeats a holder identity", entry.Name)
			}
			seenIDs[entry.Record.ID] = true
		}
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
		midInfo, present := mid.json[name]
		if dead[name] {
			if present {
				return fmt.Errorf("dead holder record %s was not reclaimed", name)
			}
			// Legitimate dead-record removal: no metadata expectation.
			continue
		}
		if !present {
			return fmt.Errorf("holder namespace changed while reading")
		}
		if !wsstate.SameFileMetadata(before.json[name], midInfo) {
			return fmt.Errorf("holder namespace changed while reading")
		}
	}

	retired := make(map[string]bool)
	for _, entry := range entries {
		if dead[entry.Name] {
			continue
		}
		if err := stopCutoverHolder(ctx, cacheDir, dir, kind, entry, owner); err != nil {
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

func stopCutoverHolder(ctx context.Context, cacheDir, dir, kind string, entry core.Discovered, owner *cutoverDeadOwner) error {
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
	// The same handler watches for a foreign consumer displacing one of
	// this connection's dead-owner orphan-only claims (a detached event
	// for a guarded child); AttachmentEpoch alone cannot prove this,
	// because it survives detach.
	var degradedMu sync.Mutex
	degraded := false
	guarded := make(map[string]bool)
	displaced := false
	eventHandler := func(ev core.Event) {
		if ev.Dropped != 0 || ev.LostBefore != 0 {
			degradedMu.Lock()
			degraded = true
			degradedMu.Unlock()
		}
		if ev.Op == "detached" {
			degradedMu.Lock()
			if guarded[ev.ChildID] {
				displaced = true
			}
			degradedMu.Unlock()
		}
	}
	client.SetEventHandler(eventHandler)
	isDegraded := func() bool {
		degradedMu.Lock()
		defer degradedMu.Unlock()
		return degraded
	}
	guardChild := func(id string) {
		degradedMu.Lock()
		guarded[id] = true
		degradedMu.Unlock()
	}
	isDisplaced := func() bool {
		degradedMu.Lock()
		defer degradedMu.Unlock()
		return displaced
	}

	children, err := collectCutoverInventory(ctx, client)
	if err != nil {
		return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
	}
	tracked := make(map[string]bool)
	var running []string
	var unackedExited []core.Status
	firstUnacked := ""
	var ordinaryRefusal error
	for _, st := range children {
		acked, known := cutoverChildAcked(st)
		if !known {
			return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
		}
		if st.State == "exited" && !st.Acked {
			if firstUnacked == "" {
				firstUnacked = st.ChildID
			}
			unackedExited = append(unackedExited, st)
			continue
		}
		if st.State == "running" {
			tracked[st.ChildID] = true
			running = append(running, st.ChildID)
		} else if !acked {
			if ordinaryRefusal == nil {
				ordinaryRefusal = fmt.Errorf("holder %s child %s is %s; refusing cutover stop until the original owner settles it", entry.Name, st.ChildID, st.State)
			}
		}
	}
	if firstUnacked != "" {
		// A pre-existing unacked exit refuses the ordinary path intact: no
		// orphan stop of siblings, because the new exits could push
		// terminal retention past its bound and evict the unacked result
		// the original owner has not settled. The dead-owner exception
		// below is the only way past this refusal, and only under its
		// full proof.
		if owner == nil || record.BinaryHash != owner.proof.ContentHash {
			return fmt.Errorf("holder %s child %s has a pre-existing unacked exit; refusing cutover stop until the original owner settles it", entry.Name, firstUnacked)
		}
		if ordinaryRefusal != nil {
			return ordinaryRefusal
		}
		if len(running) == 0 {
			return stopCutoverHolderForDeadOwner(ctx, client, dir, kind, entry, owner, children, unackedExited, isDegraded, guardChild, isDisplaced)
		}
		// Mixed dead-owner inventory: a pre-existing unacked exit plus
		// running siblings. The retention-preservation rationale above
		// protects the original owner's chance to settle, but the owner
		// is OS-proven dead under a hash-matched proof, so no Ack can
		// ever arrive. Orphan-stop each running sibling that is
		// provably detached (AttachOrphan success); a foreign-held
		// sibling refuses outright. A stop that fails or stalls falls
		// through to the verified-termination fallback, which re-proves
		// detachment for every unacked child before any signal.
		for _, id := range running {
			fence, err := attachOrphanCutoverHolder(ctx, client, id, 0)
			if err != nil {
				return fmt.Errorf("holder %s child %s is attached to another consumer; refusing dead-owner cutover stop", entry.Name, id)
			}
			if err := stopCutoverChild(ctx, client, id, fence.AttachmentEpoch); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
			}
		}
		// Release the orphan-stop attachments on a fresh connection so
		// the claims below are first claims on this connection (a
		// second AttachOrphan for the same child on one connection
		// would self-displace) and their events stay watched.
		_ = client.Close()
		client, err = attachCutoverHolder(ctx, record)
		if err != nil {
			return fmt.Errorf("holder %s authentication failed: %w", entry.Name, err)
		}
		client.SetEventHandler(eventHandler)
		current, err := collectCutoverInventory(ctx, client)
		if err != nil {
			return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
		}
		allExited := true
		var nowUnacked []core.Status
		for _, st := range current {
			acked, known := cutoverChildAcked(st)
			if !known {
				return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
			}
			if !acked && st.State == "exited" {
				nowUnacked = append(nowUnacked, st)
			}
			if st.State != "exited" {
				allExited = false
				if !acked && st.State != "running" {
					return fmt.Errorf("holder %s child %s is %s; refusing dead-owner cutover stop until the original owner settles it", entry.Name, st.ChildID, st.State)
				}
			}
		}
		if allExited {
			return stopCutoverHolderForDeadOwner(ctx, client, dir, kind, entry, owner, current, nowUnacked, isDegraded, guardChild, isDisplaced)
		}
		return forceTerminateCutoverHolder(ctx, client, cacheDir, dir, kind, entry, owner, isDegraded, guardChild, isDisplaced)
	}
	if ordinaryRefusal != nil {
		return ordinaryRefusal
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
		fence, err := attachOrphanCutoverHolder(ctx, client, id, 0)
		if err != nil {
			continue
		}
		stoppedOrphan = true
		if err := stopCutoverChild(ctx, client, id, fence.AttachmentEpoch); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if owner != nil && record.BinaryHash == owner.proof.ContentHash {
				// Graceful orphan stop failed after detachment was
				// proven: the verified-termination fallback re-proves
				// detachment and owner death before any signal.
				// Reconnect first, mirroring the mixed dead-owner path
				// above: this connection still holds the child from the
				// AttachOrphan claim, so the fallback's fresh claim on
				// the same connection would replace its own attachment
				// and self-deliver a detached event for the old epoch,
				// tripping isDisplaced and refusing an otherwise fully
				// proven fallback. Closing releases the claim so the
				// fallback claims are first claims on the fresh
				// connection; installing the same event handler keeps
				// the shared degraded/displaced evidence, so a genuine
				// foreign displacement still refuses.
				_ = client.Close()
				fresh, err := attachCutoverHolder(ctx, record)
				if err != nil {
					return fmt.Errorf("holder %s authentication failed: %w", entry.Name, err)
				}
				client = fresh
				client.SetEventHandler(eventHandler)
				return forceTerminateCutoverHolder(ctx, client, cacheDir, dir, kind, entry, owner, isDegraded, guardChild, isDisplaced)
			}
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
		client.SetEventHandler(eventHandler)
		if isDegraded() {
			return fmt.Errorf("holder %s child exit evidence had dropped or lost event counts", entry.Name)
		}
	}

	// Bounded wait for the original consumer's own Ack. This starter never
	// calls Ack, and Shutdown is permitted only after every tracked child
	// is observed exited-and-acked. Listed holders poll only the pending
	// tracked children by Status (with one complete final inventory
	// revalidation before retirement); tenant-capable Core holders, whose
	// children Status cannot address from the root client, poll complete
	// inventories. Either way polls back off exponentially, and timeout
	// diagnostics report a count and one ID, never every ID.
	wait := time.NewTimer(cutoverStopAckWait)
	defer wait.Stop()
	pollInterval := cutoverStopPollInterval
	ackedObserved := make(map[string]bool)
	pending := make(map[string]bool, len(tracked))
	for id := range tracked {
		pending[id] = true
	}
	for {
		waitCount := 0
		waitFirst := ""
		if tenantCapable(client) {
			current, err := collectCutoverInventory(ctx, client)
			if err != nil {
				return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
			}
			present := make(map[string]bool)
			unackedCount := 0
			for _, st := range current {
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
					if unackedCount == 0 {
						waitFirst = st.ChildID
					}
					unackedCount++
				}
			}
			for id := range tracked {
				if _, ok := present[id]; !ok && !ackedObserved[id] {
					return fmt.Errorf("holder %s child %s disappeared before original-consumer Ack", entry.Name, id)
				}
			}
			if unackedCount == 0 {
				return shutdownCutoverHolder(ctx, client, dir, kind, entry)
			}
			waitCount = unackedCount
		} else {
			for _, id := range running {
				if !pending[id] {
					continue
				}
				st, err := statusCutoverChild(ctx, client, id)
				if err != nil {
					return fmt.Errorf("holder %s child %s status: %w", entry.Name, id, err)
				}
				acked, known := cutoverChildAcked(st)
				if !known {
					return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
				}
				if acked {
					ackedObserved[st.ChildID] = true
					delete(pending, id)
				}
			}
			if len(pending) == 0 {
				// Complete final revalidation: any child not observed
				// exited-and-acked (including one that appeared or
				// exited during the stop) refuses retirement intact.
				finalChildren, err := collectCutoverInventory(ctx, client)
				if err != nil {
					return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
				}
				unackedCount := 0
				for _, st := range finalChildren {
					acked, known := cutoverChildAcked(st)
					if !known {
						return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
					}
					if !acked {
						if unackedCount == 0 {
							waitFirst = st.ChildID
						}
						unackedCount++
					}
				}
				if unackedCount > 0 {
					return fmt.Errorf("holder %s %d children remain without original-consumer Ack (first: %s)", entry.Name, unackedCount, waitFirst)
				}
				return shutdownCutoverHolder(ctx, client, dir, kind, entry)
			}
			waitCount = len(pending)
			for _, id := range running {
				if pending[id] {
					waitFirst = id
					break
				}
			}
		}
		poll := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			poll.Stop()
			return ctx.Err()
		case <-wait.C:
			poll.Stop()
			if owner != nil && record.BinaryHash == owner.proof.ContentHash {
				// The Ack wait stalled: under a hash-matched dead-owner
				// proof no original consumer can ever Ack, so the
				// verified-termination fallback is the remaining
				// consented path. It refuses unless every unacked
				// child is provably detached right now.
				return forceTerminateCutoverHolder(ctx, client, cacheDir, dir, kind, entry, owner, isDegraded, guardChild, isDisplaced)
			}
			return fmt.Errorf("holder %s %d children remain without original-consumer Ack (first: %s)", entry.Name, waitCount, waitFirst)
		case <-poll.C:
		}
		pollInterval = nextCutoverStopPollInterval(pollInterval)
	}
}

// stopCutoverHolderForDeadOwner retires one holder under the scoped
// dead-owner exception. Entry conditions already established by the caller:
// the proof is format-valid and its owner was OS-proven dead at stop start,
// the authenticated record's BinaryHash equals the proof hash, and the
// complete inventory contains at least one exited-unacked child and no
// non-exited child. This routine re-verifies death, then positively claims
// every unacked exited child with AttachOrphan from its next sequence (so
// no replay is consumed and no Ack is issued): the claim succeeds only
// while no other connection holds the child. A claim refusal, a foreign
// displacement observed on this connection, degraded event evidence, or a
// final inventory that is not exactly the initial exclusively-exited set
// refuses with the holder untouched (beyond admitting our own orphan-only
// attachments, which release when this client closes). Only then does the
// shared verified Shutdown retire the holder.
func stopCutoverHolderForDeadOwner(ctx context.Context, client *core.Client, dir, kind string, entry core.Discovered, owner *cutoverDeadOwner, children, unackedExited []core.Status, isDegraded func() bool, guardChild func(string), isDisplaced func() bool) error {
	if err := verifyCutoverOwnerStillDead(owner.proof.PID); err != nil {
		return fmt.Errorf("holder %s dead-owner cutover stop refused: %w", entry.Name, err)
	}
	if isDegraded() {
		return fmt.Errorf("holder %s child exit evidence had dropped or lost event counts", entry.Name)
	}
	for _, st := range unackedExited {
		guardChild(st.ChildID)
		fence, err := attachOrphanCutoverHolder(ctx, client, st.ChildID, st.NextSeq)
		if err != nil {
			return fmt.Errorf("holder %s child %s is not provably detached from another consumer; refusing dead-owner cutover stop: %w", entry.Name, st.ChildID, err)
		}
		if fence.Status.ChildID != st.ChildID || fence.Status.State != "exited" {
			return fmt.Errorf("holder %s child %s claim returned state %q; refusing dead-owner cutover stop", entry.Name, st.ChildID, fence.Status.State)
		}
	}
	if isDisplaced() {
		return fmt.Errorf("holder %s child attachment was displaced by another consumer; refusing dead-owner cutover stop", entry.Name)
	}
	if isDegraded() {
		return fmt.Errorf("holder %s child exit evidence had dropped or lost event counts", entry.Name)
	}
	finalChildren, err := collectCutoverInventory(ctx, client)
	if err != nil {
		return fmt.Errorf("holder %s inventory: %w", entry.Name, err)
	}
	if len(finalChildren) != len(children) {
		return fmt.Errorf("holder %s inventory changed during dead-owner cutover stop", entry.Name)
	}
	present := make(map[string]bool, len(finalChildren))
	for _, st := range finalChildren {
		if _, known := cutoverChildAcked(st); !known {
			return fmt.Errorf("holder %s child %s has unknown lifecycle state %q", entry.Name, st.ChildID, st.State)
		}
		if st.State != "exited" {
			return fmt.Errorf("holder %s child %s is %s; refusing dead-owner cutover stop without an exclusively exited inventory", entry.Name, st.ChildID, st.State)
		}
		present[st.ChildID] = true
	}
	for _, st := range children {
		if !present[st.ChildID] {
			return fmt.Errorf("holder %s child %s disappeared during dead-owner cutover stop", entry.Name, st.ChildID)
		}
	}
	if isDisplaced() {
		return fmt.Errorf("holder %s child attachment was displaced by another consumer; refusing dead-owner cutover stop", entry.Name)
	}
	if err := verifyCutoverOwnerStillDead(owner.proof.PID); err != nil {
		return fmt.Errorf("holder %s dead-owner cutover stop refused: %w", entry.Name, err)
	}
	return shutdownCutoverHolder(ctx, client, dir, kind, entry)
}

// forceTerminateCutoverHolder is the verified-termination fallback for a
// residual live prior-minor holder under the dead-owner exception: the
// graceful Protocol stop (orphan stop plus original-consumer Ack wait,
// or the exclusively-exited claim) failed or stalled. It may fire only
// when every guard holds at decision time:
//
//   - the proof hash equals the authenticated record's BinaryHash and
//     the record validates against its filename (authentication was
//     already required by the namespace census);
//   - the proof owner is re-verified OS-dead immediately before the
//     signal (a reused owner PID or indeterminate query refuses);
//   - a fresh complete inventory contains only exited-acked, exited-
//     unacked or running children, and every unacked child is positively
//     re-claimed detached (AttachOrphan succeeds now for each), so no
//     foreign consumer holds any child; degraded or displaced event
//     evidence on this connection also refuses.
//
// Only then is core.TerminateVerifiedHolderProcess invoked, which itself
// re-proves the record's OS start+image identity bound to the target
// (Windows process handle / POSIX leader guard), signals, verifies the
// exit, and reclaims the record. Ack is never issued and no exit is
// fabricated; the record unlink is awaited boundedly afterwards. Any
// refusal leaves the holder untouched.
func forceTerminateCutoverHolder(ctx context.Context, client *core.Client, cacheDir, dir, kind string, entry core.Discovered, owner *cutoverDeadOwner, isDegraded func() bool, guardChild func(string), isDisplaced func() bool) error {
	record := entry.Record
	if owner == nil || record.BinaryHash != owner.proof.ContentHash {
		return fmt.Errorf("holder %s verified termination refused: dead-owner proof does not match the authenticated holder", entry.Name)
	}
	if !entry.Authenticated {
		return fmt.Errorf("holder %s verified termination refused: holder record did not authenticate", entry.Name)
	}
	if err := record.Validate(entry.Name); err != nil {
		return fmt.Errorf("holder %s verified termination refused: holder record is invalid: %w", entry.Name, err)
	}
	if isDegraded() || isDisplaced() {
		return fmt.Errorf("holder %s verified termination refused: child attachment evidence is degraded or displaced", entry.Name)
	}
	if err := verifyCutoverOwnerStillDead(owner.proof.PID); err != nil {
		return fmt.Errorf("holder %s verified termination refused: %w", entry.Name, err)
	}
	children, err := collectCutoverInventory(ctx, client)
	if err != nil {
		return fmt.Errorf("holder %s verified termination refused: inventory recheck failed: %w", entry.Name, err)
	}
	claimed := 0
	for _, st := range children {
		acked, known := cutoverChildAcked(st)
		if !known {
			return fmt.Errorf("holder %s child %s has unknown lifecycle state %q; refusing verified termination", entry.Name, st.ChildID, st.State)
		}
		if acked {
			continue
		}
		guardChild(st.ChildID)
		switch st.State {
		case "exited":
			fence, err := attachOrphanCutoverHolder(ctx, client, st.ChildID, st.NextSeq)
			if err != nil {
				return fmt.Errorf("holder %s child %s is not provably detached from another consumer; refusing verified termination: %w", entry.Name, st.ChildID, err)
			}
			if fence.Status.ChildID != st.ChildID || fence.Status.State != "exited" {
				return fmt.Errorf("holder %s child %s claim returned state %q; refusing verified termination", entry.Name, st.ChildID, fence.Status.State)
			}
		case "running":
			if _, err := attachOrphanCutoverHolder(ctx, client, st.ChildID, 0); err != nil {
				return fmt.Errorf("holder %s child %s is not provably detached from another consumer; refusing verified termination: %w", entry.Name, st.ChildID, err)
			}
		default:
			return fmt.Errorf("holder %s child %s is %s; refusing verified termination", entry.Name, st.ChildID, st.State)
		}
		claimed++
	}
	if claimed == 0 {
		return fmt.Errorf("holder %s verified termination refused: no unacked child remained for the fallback", entry.Name)
	}
	if isDegraded() || isDisplaced() {
		return fmt.Errorf("holder %s verified termination refused: child attachment evidence is degraded or displaced", entry.Name)
	}
	if err := verifyCutoverOwnerStillDead(owner.proof.PID); err != nil {
		return fmt.Errorf("holder %s verified termination refused: %w", entry.Name, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cutoverTerminateVerifiedHolder(ctx, core.DiscoveryOptions{Kind: kind, CacheDir: cacheDir}, record); err != nil {
		return fmt.Errorf("holder %s verified termination failed: %w", entry.Name, err)
	}
	return waitCutoverRecordUnlink(ctx, dir, kind, entry.Name)
}

// shutdownCutoverHolder retires a holder whose complete inventory is already
// eligible (every child exited-and-acked, no children, or the dead-owner
// exclusively-exited exception verified by stopCutoverHolderForDeadOwner). The result is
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
	pollInterval := cutoverStopPollInterval
	for {
		scan, err := scanHolderPreflightNamespace(ctx, dir, kind)
		if err != nil {
			return err
		}
		if _, ok := scan.json[name]; !ok {
			return nil
		}
		poll := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			poll.Stop()
			return ctx.Err()
		case <-wait.C:
			poll.Stop()
			return fmt.Errorf("holder record %s still present after shutdown", name)
		case <-poll.C:
		}
		pollInterval = nextCutoverStopPollInterval(pollInterval)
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

func attachOrphanCutoverHolder(ctx context.Context, client *core.Client, id string, from uint64) (core.Fence, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return client.AttachOrphan(rpcCtx, id, from)
}

func stopCutoverChild(ctx context.Context, client *core.Client, id string, epoch uint64) error {
	return cutoverStopChild(ctx, client, id, epoch)
}

func statusCutoverChild(ctx context.Context, client *core.Client, id string) (core.Status, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return client.Status(rpcCtx, id)
}

// cutoverStopChild is the child Stop RPC seam: production forwards to
// Client.Stop under the holder preflight RPC timeout, while package tests
// substitute an injected failure so the verified-termination fallback after
// a failed orphan stop can be exercised without ever stopping (or
// signalling) a real child process.
var cutoverStopChild = func(ctx context.Context, client *core.Client, id string, epoch uint64) error {
	rpcCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	defer cancel()
	return client.Stop(rpcCtx, id, epoch)
}
