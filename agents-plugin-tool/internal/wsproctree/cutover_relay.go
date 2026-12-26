package wsproctree

// Attested starter ancestry for a dashboard daemon launched through a
// per-launch relay process (the hidden DashboardRelayCommand
// subcommand). A relay-launched daemon's kernel parent chain is
// self -> relay -> launchd, so the starter that is still waiting for
// the daemon's handshake is outside cutoverAncestry and would be an
// ordinary kill root. The relay proves the starter from its socket's
// kernel peer credential plus a targeted Inspect (ProveRelayStarter)
// and hands the daemon one fixed-size {starter PID, birth} record over
// an inherited descriptor; the daemon accepts it only while its own
// kernel parent is a proven relay (AcceptRelayAttestation). Nothing
// here ever reads a PID from argv, env, or a record file.
//
// The committed state is immutable for the process lifetime: exactly
// one AcceptRelayAttestation or RejectRelayAttestation call wins. Every
// Census/ForceStop round re-proves the attested incarnation (PID +
// birth + same owner + canonical family image) against its fresh
// snapshot and widens the exclusion set by the starter and its kernel
// ancestor chain; a stale attestation contributes nothing, and an
// unprovable or incomplete one fails closed like an incomplete self
// chain. A rejected (or missing) attestation under a relay parent
// blocks every kill until no possibly-waiting older starter remains.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
)

// DashboardRelayCommand is the exact argv[1] of the per-launch relay
// process that fork/execs a dashboard daemon. A daemon treats its
// kernel parent as a relay only when that parent is a live same-user
// canonical family executable carrying exactly this argv[1].
const DashboardRelayCommand = "dashboard-relay"

// Relay attestation record wire format (RelayAttestationRecordSize
// bytes, written once by the relay, read once by the daemon):
//
//	[0:4]   magic "WSRA"
//	[4]     version (1)
//	[5]     birth token length n, 1..RelayAttestationMaxBirth
//	[6:8]   reserved, zero
//	[8:16]  starter PID, uint64 big-endian (> 1)
//	[16:80] starter birth token bytes [0:n], zero padded
//
// The birth token is the backend's ProcInfo.Birth string verbatim
// (Darwin: "<sec>.<usec6>" of kinfo_proc p_starttime). The daemon
// answers with the single byte RelayAttestationAck only after the
// attestation is committed; any other outcome closes the socket
// without an ack.
const (
	RelayAttestationRecordSize = 80
	RelayAttestationMaxBirth   = 64
	RelayAttestationAck        = byte(0x06)

	relayRecordMagic   = "WSRA"
	relayRecordVersion = 1
	relayRecordHeader  = 16
)

var (
	// ErrRelayAttestationRejected means the daemon refused a relay
	// attestation; its ancestry is committed as incomplete (cutover
	// kills disabled until no older starter remains).
	ErrRelayAttestationRejected = errors.New("wsproctree: relay starter attestation rejected")
	// ErrRelayAncestryCommitted means the process-lifetime relay
	// ancestry state was already committed; it never changes again.
	ErrRelayAncestryCommitted = errors.New("wsproctree: relay ancestry is already committed")
	// ErrRelayStarterUnproven means a relay starter candidate failed
	// the same-user, birth, or canonical-image proof.
	ErrRelayStarterUnproven = errors.New("wsproctree: relay starter is not proven")
)

// EncodeRelayAttestation renders the fixed-size relay attestation
// record for one proven starter incarnation.
func EncodeRelayAttestation(starterPID int, starterBirth string) ([]byte, error) {
	if starterPID <= 1 {
		return nil, fmt.Errorf("wsproctree: relay attestation starter pid %d is invalid", starterPID)
	}
	if n := len(starterBirth); n == 0 || n > RelayAttestationMaxBirth {
		return nil, fmt.Errorf("wsproctree: relay attestation birth length %d is outside 1..%d", n, RelayAttestationMaxBirth)
	}
	if bytes.IndexByte([]byte(starterBirth), 0) >= 0 {
		return nil, errors.New("wsproctree: relay attestation birth contains NUL")
	}
	rec := make([]byte, RelayAttestationRecordSize)
	copy(rec[0:4], relayRecordMagic)
	rec[4] = relayRecordVersion
	rec[5] = byte(len(starterBirth))
	binary.BigEndian.PutUint64(rec[8:16], uint64(starterPID))
	copy(rec[relayRecordHeader:], starterBirth)
	return rec, nil
}

// DecodeRelayAttestation parses and strictly validates one record:
// exact size, magic, version, zero reserved bytes and zero padding.
func DecodeRelayAttestation(rec []byte) (starterPID int, starterBirth string, err error) {
	if len(rec) != RelayAttestationRecordSize {
		return 0, "", fmt.Errorf("relay attestation record is %d bytes, want %d", len(rec), RelayAttestationRecordSize)
	}
	if string(rec[0:4]) != relayRecordMagic {
		return 0, "", errors.New("relay attestation record magic mismatch")
	}
	if rec[4] != relayRecordVersion {
		return 0, "", fmt.Errorf("relay attestation record version %d is unsupported", rec[4])
	}
	n := int(rec[5])
	if n == 0 || n > RelayAttestationMaxBirth {
		return 0, "", fmt.Errorf("relay attestation birth length %d is outside 1..%d", n, RelayAttestationMaxBirth)
	}
	if rec[6] != 0 || rec[7] != 0 {
		return 0, "", errors.New("relay attestation reserved bytes are nonzero")
	}
	pid := binary.BigEndian.Uint64(rec[8:16])
	if pid <= 1 || pid > math.MaxInt32 {
		return 0, "", fmt.Errorf("relay attestation starter pid %d is invalid", pid)
	}
	birth := rec[relayRecordHeader : relayRecordHeader+n]
	if bytes.IndexByte(birth, 0) >= 0 {
		return 0, "", errors.New("relay attestation birth contains NUL")
	}
	for _, b := range rec[relayRecordHeader+n:] {
		if b != 0 {
			return 0, "", errors.New("relay attestation padding is nonzero")
		}
	}
	return int(pid), string(birth), nil
}

// InspectRelayProcess is a targeted, read-only Inspect of one PID
// through the active cutover backend (the injected fake under tests;
// the kernel backend in production binaries). It never enumerates the
// process table and never signals.
func InspectRelayProcess(ctx context.Context, pid int) (ProcInfo, bool, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return ProcInfo{}, false, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return backend.Inspect(ctx, pid)
}

// ProveRelayStarter proves the process the relay's caller already
// identified through the kernel socket peer credential: a fresh
// targeted Inspect must find a live process owned by the current
// user, with a nonempty birth token and a canonical ws-mcp family
// executable. It never trusts argv0 for the image. The returned
// ProcInfo carries the PID and Birth to encode into the attestation.
func ProveRelayStarter(ctx context.Context, pid int) (ProcInfo, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return ProcInfo{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ownUser, err := backend.CurrentUser(ctx)
	if err != nil || ownUser == "" {
		return ProcInfo{}, fmt.Errorf("%w: current user is not proven", ErrRelayStarterUnproven)
	}
	return proveRelayStarterWith(ctx, backend, pid, ownUser)
}

func proveRelayStarterWith(ctx context.Context, backend CutoverBackend, pid int, ownUser string) (ProcInfo, error) {
	if pid <= 1 || pid == backend.SelfPID() {
		return ProcInfo{}, fmt.Errorf("%w: pid %d cannot be a starter", ErrRelayStarterUnproven, pid)
	}
	p, found, err := backend.Inspect(ctx, pid)
	if err != nil {
		return ProcInfo{}, fmt.Errorf("%w: inspect pid %d: %v", ErrRelayStarterUnproven, pid, err)
	}
	if !found || p.Zombie || p.PID != pid {
		return ProcInfo{}, fmt.Errorf("%w: pid %d is not alive", ErrRelayStarterUnproven, pid)
	}
	if ownUser == "" || p.UID == "" || p.UID != ownUser {
		return ProcInfo{}, fmt.Errorf("%w: pid %d owner %q is not proven same-user", ErrRelayStarterUnproven, pid, p.UID)
	}
	if p.Birth == "" {
		return ProcInfo{}, fmt.Errorf("%w: pid %d birth is unverifiable", ErrRelayStarterUnproven, pid)
	}
	if !canonicalFamilyImage(p) {
		return ProcInfo{}, fmt.Errorf("%w: pid %d is not a canonical ws-mcp family executable", ErrRelayStarterUnproven, pid)
	}
	return p, nil
}

// RelayParentStatus classifies a daemon's current kernel parent.
type RelayParentStatus int

const (
	// RelayParentNotRelay: the parent is a live process proven not to
	// be a relay; pure kernel-chain ancestry applies.
	RelayParentNotRelay RelayParentStatus = iota
	// RelayParentRelay: the parent is a live same-user canonical family
	// executable with exact argv[1] == DashboardRelayCommand, born no
	// later than this process.
	RelayParentRelay
	// RelayParentUnverifiable: the parent exited/reparented (PPID <= 1),
	// or its owner, birth, image, or argv could not be read well enough
	// to rule a relay in or out.
	RelayParentUnverifiable
)

func (s RelayParentStatus) String() string {
	switch s {
	case RelayParentNotRelay:
		return "not-relay"
	case RelayParentRelay:
		return "relay"
	case RelayParentUnverifiable:
		return "unverifiable"
	}
	return fmt.Sprintf("RelayParentStatus(%d)", int(s))
}

// ClassifyRelayParent reads this process and its kernel parent through
// targeted Inspects. The error is non-nil exactly when the status is
// RelayParentUnverifiable and names why.
func ClassifyRelayParent(ctx context.Context) (RelayParentStatus, ProcInfo, error) {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return RelayParentUnverifiable, ProcInfo{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return classifyRelayParentWith(ctx, backend)
}

func classifyRelayParentWith(ctx context.Context, backend CutoverBackend) (RelayParentStatus, ProcInfo, error) {
	selfPID := backend.SelfPID()
	self, found, err := backend.Inspect(ctx, selfPID)
	if err != nil {
		return RelayParentUnverifiable, ProcInfo{}, fmt.Errorf("inspect self pid %d: %w", selfPID, err)
	}
	if !found {
		return RelayParentUnverifiable, ProcInfo{}, fmt.Errorf("self pid %d is absent from the process table", selfPID)
	}
	if self.PPID <= 1 || self.PPID == selfPID {
		return RelayParentUnverifiable, ProcInfo{}, fmt.Errorf("kernel parent exited or was reparented (ppid %d)", self.PPID)
	}
	parent, found, err := backend.Inspect(ctx, self.PPID)
	if err != nil {
		return RelayParentUnverifiable, ProcInfo{}, fmt.Errorf("inspect parent pid %d: %w", self.PPID, err)
	}
	if !found || parent.Zombie {
		return RelayParentUnverifiable, ProcInfo{}, fmt.Errorf("kernel parent pid %d exited", self.PPID)
	}
	ownUser, err := backend.CurrentUser(ctx)
	if err != nil || ownUser == "" {
		return RelayParentUnverifiable, parent, fmt.Errorf("current user is not proven")
	}
	if parent.UID == "" {
		return RelayParentUnverifiable, parent, fmt.Errorf("parent pid %d owner is unverifiable", parent.PID)
	}
	if parent.UID != ownUser {
		return RelayParentNotRelay, parent, nil // a foreign parent can never be our relay
	}
	family := canonicalFamilyImage(parent)
	if !family {
		if isUnverifiedTruncatedCandidate(parent) || isTruncatedCutoverImageName(parent.Image) {
			return RelayParentUnverifiable, parent, fmt.Errorf("parent pid %d image %q is truncated and unverified", parent.PID, parent.Image)
		}
		return RelayParentNotRelay, parent, nil
	}
	if !parent.CmdlineKnown {
		return RelayParentUnverifiable, parent, fmt.Errorf("parent pid %d argv is unreadable", parent.PID)
	}
	if len(parent.Cmdline) < 2 || parent.Cmdline[1] != DashboardRelayCommand {
		return RelayParentNotRelay, parent, nil
	}
	if parent.Birth == "" {
		return RelayParentUnverifiable, parent, fmt.Errorf("relay parent pid %d birth is unverifiable", parent.PID)
	}
	if parentProvenAfterChild(parent, self) {
		return RelayParentUnverifiable, parent, fmt.Errorf("relay parent pid %d was born after this process (recycled pid)", parent.PID)
	}
	return RelayParentRelay, parent, nil
}

// AcceptRelayAttestation decodes one record and, only while this
// process's kernel parent is still a proven relay, re-proves the
// attested starter (live, exact birth, same user, canonical family
// image, not provably born after this process). On success it commits
// the accepted attestation; on any proof failure it commits the
// rejected (kills-disabled) state and returns an error wrapping
// ErrRelayAttestationRejected. A second commit of either kind returns
// ErrRelayAncestryCommitted and changes nothing.
func AcceptRelayAttestation(ctx context.Context, record []byte) error {
	backend, err := resolveCutoverBackend()
	if err != nil {
		return rejectRelay(fmt.Sprintf("cutover backend unavailable: %v", err))
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return acceptRelayAttestationWith(ctx, backend, record)
}

func acceptRelayAttestationWith(ctx context.Context, backend CutoverBackend, record []byte) error {
	if relayAncestryIsCommitted() {
		return ErrRelayAncestryCommitted
	}
	pid, birth, err := DecodeRelayAttestation(record)
	if err != nil {
		return rejectRelay(fmt.Sprintf("malformed attestation record: %v", err))
	}
	status, parent, perr := classifyRelayParentWith(ctx, backend)
	if status != RelayParentRelay {
		if perr == nil {
			perr = fmt.Errorf("kernel parent pid %d is not a relay", parent.PID)
		}
		return rejectRelay(fmt.Sprintf("relay parent proof failed: %v", perr))
	}
	ownUser, err := backend.CurrentUser(ctx)
	if err != nil || ownUser == "" {
		return rejectRelay("current user is not proven")
	}
	if pid == parent.PID {
		return rejectRelay(fmt.Sprintf("attested starter pid %d is the relay itself", pid))
	}
	starter, err := proveRelayStarterWith(ctx, backend, pid, ownUser)
	if err != nil {
		return rejectRelay(err.Error())
	}
	if starter.Birth != birth {
		return rejectRelay(fmt.Sprintf("attested starter pid %d birth %q does not match live incarnation %q", pid, birth, starter.Birth))
	}
	self, found, err := backend.Inspect(ctx, backend.SelfPID())
	if err != nil || !found {
		return rejectRelay("self incarnation is not readable")
	}
	if parentProvenAfterChild(starter, self) {
		return rejectRelay(fmt.Sprintf("attested starter pid %d was born after this process", pid))
	}
	return commitRelayAncestry(relayAncestryState{
		mode:         relayAncestryAccepted,
		starterPID:   pid,
		starterBirth: birth,
		starterUID:   ownUser,
	})
}

// RejectRelayAttestation commits the rejected (kills-disabled) relay
// ancestry state with reason, for a relay-parented daemon that has no
// acceptable attestation (descriptor missing, unreadable record, relay
// died or reparented before intake). It returns an error wrapping
// ErrRelayAttestationRejected, or ErrRelayAncestryCommitted when a
// state was already committed.
func RejectRelayAttestation(reason string) error {
	return rejectRelay(reason)
}

func rejectRelay(reason string) error {
	if err := commitRelayAncestry(relayAncestryState{mode: relayAncestryRejected, reason: reason}); err != nil {
		return err
	}
	return fmt.Errorf("%w: %s", ErrRelayAttestationRejected, reason)
}

type relayAncestryMode int

const (
	relayAncestryNone relayAncestryMode = iota
	relayAncestryAccepted
	relayAncestryRejected
)

// relayAncestryState is the immutable, process-lifetime relay
// ancestry input to every census.
type relayAncestryState struct {
	mode         relayAncestryMode
	starterPID   int
	starterBirth string
	starterUID   string
	reason       string
}

var (
	relayAncestryMu        sync.RWMutex
	relayAncestryCommitted bool
	relayAncestry          relayAncestryState
)

func commitRelayAncestry(s relayAncestryState) error {
	relayAncestryMu.Lock()
	defer relayAncestryMu.Unlock()
	if relayAncestryCommitted {
		return ErrRelayAncestryCommitted
	}
	relayAncestryCommitted = true
	relayAncestry = s
	return nil
}

func relayAncestryIsCommitted() bool {
	relayAncestryMu.RLock()
	defer relayAncestryMu.RUnlock()
	return relayAncestryCommitted
}

func loadRelayAncestry() relayAncestryState {
	relayAncestryMu.RLock()
	defer relayAncestryMu.RUnlock()
	return relayAncestry
}

// installRelayAncestry replaces the committed relay ancestry state
// (committed reports whether later commits are refused) and returns a
// function restoring the previous state. Test-only seam: production
// commits only through Accept/RejectRelayAttestation.
func installRelayAncestry(s relayAncestryState, committed bool) (restore func()) {
	relayAncestryMu.Lock()
	prevState, prevCommitted := relayAncestry, relayAncestryCommitted
	relayAncestry, relayAncestryCommitted = s, committed
	relayAncestryMu.Unlock()
	return func() {
		relayAncestryMu.Lock()
		relayAncestry, relayAncestryCommitted = prevState, prevCommitted
		relayAncestryMu.Unlock()
	}
}

// relayStarterArgv lists the exact argv[1] values of a possibly
// waiting starter: a daemon-start starter, or a running dashboard
// daemon respawning its successor.
func relayStarterArgv(arg string) bool {
	return arg == "daemon-start" || arg == "dashboard"
}

// applyRelayAncestry widens a complete self-ancestry set with the
// committed relay ancestry state against one fresh snapshot. It
// returns the (possibly widened) set, whether ancestry is complete,
// and the blocking reason when it is not. ancestry is mutated in place.
func applyRelayAncestry(byPID map[int]ProcInfo, selfPID int, ownUser string, ancestry map[int]bool, relay relayAncestryState) (map[int]bool, bool, string) {
	switch relay.mode {
	case relayAncestryAccepted:
		return applyAcceptedRelayAncestry(byPID, ownUser, ancestry, relay)
	case relayAncestryRejected:
		return applyRejectedRelayAncestry(byPID, selfPID, ownUser, ancestry, relay)
	}
	return ancestry, true, ""
}

func applyAcceptedRelayAncestry(byPID map[int]ProcInfo, ownUser string, ancestry map[int]bool, relay relayAncestryState) (map[int]bool, bool, string) {
	p, ok := byPID[relay.starterPID]
	if !ok || p.Zombie {
		return ancestry, true, "" // starter gone: nothing left to protect
	}
	if p.Birth == "" {
		return ancestry, false, fmt.Sprintf("attested starter pid %d birth is unverifiable", p.PID)
	}
	if p.Birth != relay.starterBirth {
		return ancestry, true, "" // PID reused by an unrelated incarnation
	}
	if p.UID == "" || ownUser == "" {
		return ancestry, false, fmt.Sprintf("attested starter pid %d owner is unverifiable", p.PID)
	}
	if p.UID != relay.starterUID || p.UID != ownUser {
		return ancestry, true, "" // foreign incarnations are never killed anyway
	}
	if !canonicalFamilyImage(p) {
		if p.ImageTruncatedUnverified || isTruncatedCutoverImageName(p.Image) || (p.ImagePath == "" && p.Image == "") {
			return ancestry, false, fmt.Sprintf("attested starter pid %d image is unverifiable", p.PID)
		}
		return ancestry, true, "" // the incarnation exec'd away from the family image
	}
	chain, complete := cutoverAncestryMode(byPID, relay.starterPID, cutoverExitedParentOK)
	if !complete {
		return ancestry, false, fmt.Sprintf("attested starter pid %d ancestry chain is absent or incomplete", p.PID)
	}
	for pid := range chain {
		ancestry[pid] = true
	}
	return ancestry, true, ""
}

// applyRejectedRelayAncestry keeps ancestry incomplete while any
// same-user process that may be a waiting starter (canonical family
// image with argv[1] daemon-start/dashboard, or one whose argv, image,
// owner, or birth cannot rule that out) and that was not proven born
// after this daemon is still alive outside self ancestry.
func applyRejectedRelayAncestry(byPID map[int]ProcInfo, selfPID int, ownUser string, ancestry map[int]bool, relay relayAncestryState) (map[int]bool, bool, string) {
	self, ok := byPID[selfPID]
	if !ok {
		return ancestry, false, "relay attestation rejected and self incarnation is absent; cutover kills disabled"
	}
	blocker := 0
	for pid, p := range byPID {
		if pid == selfPID || ancestry[pid] || p.Zombie {
			continue
		}
		family := canonicalFamilyImage(p)
		uncertainImage := !family && (isUnverifiedTruncatedCandidate(p) || isTruncatedCutoverImageName(p.Image))
		if !family && !uncertainImage {
			continue
		}
		if ownUser != "" && p.UID != "" && p.UID != ownUser {
			continue // proven foreign
		}
		if p.Birth != "" && parentProvenAfterChild(p, self) {
			continue // proven born after this daemon: cannot be its starter
		}
		starterShaped := family && p.CmdlineKnown && len(p.Cmdline) >= 2 && relayStarterArgv(p.Cmdline[1])
		uncertainArgv := uncertainImage || (family && !p.CmdlineKnown)
		if !starterShaped && !uncertainArgv {
			continue
		}
		if blocker == 0 || pid < blocker {
			blocker = pid
		}
	}
	if blocker == 0 {
		return ancestry, true, ""
	}
	reason := relay.reason
	if reason == "" {
		reason = "no accepted attestation"
	}
	return ancestry, false, fmt.Sprintf("relay starter attestation rejected (%s); cutover kills disabled while older possible starter pid %d remains", reason, blocker)
}
