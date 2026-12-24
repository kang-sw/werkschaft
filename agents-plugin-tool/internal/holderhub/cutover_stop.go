package holderhub

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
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
