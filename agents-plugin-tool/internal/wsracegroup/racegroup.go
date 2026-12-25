// Package wsracegroup coordinates exec.locked race_group siblings: parallel
// host-tailored lock attempts submitted under one (session, race_group) token
// of which at most one proceeds past lock acquisition into sync_dirs and
// payload execution.
//
// The daemon's execjob.Hosted owns one Coordinator and one loopback grant
// Server. Each sibling's lock controller (a separate `ws-mcp lock` process)
// calls RequestGrant at its pre-sync / pre-exec gate: after local wslock
// acquisition and before payload admit, or after the remote worker reports
// "syncing" and before pushSync / ControlRun. Every failure to obtain an
// explicit win (dial error, unknown token, daemon restart, timeout) is a loss:
// the gate fails closed and the sibling never runs ungated.
//
// Lifecycle of one (session, race_group) group:
//   - Admit registers each sibling at launch. Before any winner is granted,
//     live (not ended) siblings count toward the configured cap; the next one
//     is rejected with *CapError. After a winner is granted and before the
//     group resolves, Admit short-circuits a newly submitted sibling to a
//     late race_lost without a cap check. After resolution, Admit rejects the
//     token with *ResolvedError.
//   - Grant (reached via the Server) decides the winner. When the requesting
//     sibling is the only live sibling it wins immediately. Otherwise the
//     coordinator collects grant requests for at most the tie-break window
//     after the first request (closing early once every live sibling has
//     requested), keeps the requester with the lowest Score (less congested
//     host; ties keep the earliest request) and answers the rest lost.
//     Live siblings that never requested are lost too: OnLose is called for
//     each so the owner cancels them while they are still queued.
//   - End records a sibling's terminal transition and returns its notice
//     Disposition. A sibling ending before it requested a grant while no
//     winner exists (pre-acquire failure, or a caller stop) leaves the group
//     and frees its cap slot. The group resolves when the winner ends, or
//     when the last live sibling ends with no winner (all-fail).
package wsracegroup

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

const (
	// ConfigKey is the global-only cap setting (additive T0 key).
	ConfigKey = "exec.race_group_max_siblings"
	// DefaultMaxSiblings, MinMaxSiblings and MaxMaxSiblings bound the cap.
	DefaultMaxSiblings = 2
	MinMaxSiblings     = 2
	MaxMaxSiblings     = 4

	// MaxTokenLen bounds a race_group token; its alphabet is [A-Za-z0-9._-].
	MaxTokenLen = 64

	// TieBreakWindow is the bounded collection window after the first grant
	// request of a group (decision (8088): at most 250ms).
	TieBreakWindow = 200 * time.Millisecond

	// GrantTimeout bounds a controller's whole grant exchange. It stays well
	// below the remote sync guard's 5m idle budget (decision (8089)).
	GrantTimeout = 30 * time.Second

	// OutcomeWinner and OutcomeLost are the additive race_outcome values.
	OutcomeWinner = "winner"
	OutcomeLost   = "race_lost"

	// LostNoticePrefix starts the lock_notice of a losing sibling:
	// "race_lost: winner=<exec_id>".
	LostNoticePrefix = "race_lost: winner="
)

// LostNotice is the lock_notice recorded on a losing sibling.
func LostNotice(winner string) string { return LostNoticePrefix + winner }

// ValidateToken checks a race_group token: 1-64 characters from
// [A-Za-z0-9._-]. The error names the race_group field and the rule.
func ValidateToken(group string) error {
	if group == "" || len(group) > MaxTokenLen {
		return fmt.Errorf("race_group must be 1-%d characters from [A-Za-z0-9._-]", MaxTokenLen)
	}
	for _, r := range group {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return fmt.Errorf("race_group must be 1-%d characters from [A-Za-z0-9._-]", MaxTokenLen)
		}
	}
	return nil
}

// ParseMaxSiblings resolves the configured cap. An empty raw value is the
// default; anything that is not an integer within [MinMaxSiblings,
// MaxMaxSiblings] is an error naming ConfigKey and the range. raw is the
// stored config value (JSON number text or a plain decimal string).
func ParseMaxSiblings(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultMaxSiblings, nil
	}
	n, err := strconv.Atoi(strings.Trim(raw, `"`))
	if err != nil || n < MinMaxSiblings || n > MaxMaxSiblings {
		return 0, fmt.Errorf("race_group: %s must be an integer from %d to %d (got %s)", ConfigKey, MinMaxSiblings, MaxMaxSiblings, raw)
	}
	return n, nil
}

// Key scopes a group to its owner session.
type Key struct{ Session, Group string }

// Candidate is one sibling: its exec id and target host.
type Candidate struct {
	ExecID  string
	Profile string // "" is the local host
	Lane    string
}

// CapError rejects a sibling beyond the cap while no winner is granted.
type CapError struct {
	Group string
	Max   int
}

func (e *CapError) Error() string {
	return fmt.Sprintf("race_group %q already has %d active siblings (cap %d, set by %s)", e.Group, e.Max, e.Max, ConfigKey)
}

// ResolvedError rejects reuse of a resolved token.
type ResolvedError struct{ Group string }

func (e *ResolvedError) Error() string {
	return fmt.Sprintf("race_group %q is already resolved; use a new race_group token", e.Group)
}

// ErrUnknownSibling fails a grant closed when the coordinator has no state
// for the requester (unknown token, daemon restart, or already ended).
var ErrUnknownSibling = errors.New("race_group: coordinator has no state for this sibling")

// AdmitResult tells the launcher how to record a newly admitted sibling.
type AdmitResult struct {
	// LateLost: a winner is already granted and the group is unresolved; the
	// sibling is recorded as race_lost with no execution and no mail. It is
	// already ended inside the coordinator (no End call is needed).
	LateLost bool
	Winner   string
}

// Decision is the answer to one grant request.
type Decision struct {
	Win    bool
	Winner string // the winner's exec id (also set when Win)
}

// Disposition says how the owner delivers a sibling's completion notice.
type Disposition struct {
	// Member is false when execID never belonged to a group.
	Member bool
	// Suppress: deliver no separate async completion mail.
	Suppress bool
	// Outcome is OutcomeWinner, OutcomeLost or "" (pre-acquire failure).
	Outcome string
	Winner  string
	// Extra holds complete lines (each ending in "\n") appended to the
	// delivered notice: "race_cancelled: ..." for a winner, or
	// "race_failed: ..." for the single all-fail notice.
	Extra string
}

// Options configures a Coordinator.
type Options struct {
	// Clock drives the tie-break window; nil uses real time.
	Clock wslockremote.Clock
	// Window overrides TieBreakWindow when positive.
	Window time.Duration
	// Score rates a candidate's host congestion; lower keeps the candidate.
	// Nil scores every candidate equal. It may run while the coordinator's
	// lock is held, so it must be cheap and must not call back into the
	// Coordinator.
	Score func(Candidate) float64
	// OnLose is called once, outside the coordinator lock, for each live
	// sibling that had not requested a grant when another sibling won.
	OnLose func(execID, winner string)
	// ResolvedRetention bounds remembered resolved tokens (0 = 4096).
	ResolvedRetention int
}

// Coordinator holds every group's state. It is concurrency-safe.
type Coordinator struct {
	opts Options
}

// NewCoordinator returns an empty coordinator.
func NewCoordinator(opts Options) *Coordinator {
	return &Coordinator{opts: opts}
}

// Admit registers cand under key with cap max (already validated).
func (c *Coordinator) Admit(key Key, cand Candidate, max int) (AdmitResult, error) {
	panic("wsracegroup: Admit not implemented")
}

// Grant blocks for at most the tie-break window (or ctx) and decides whether
// execID may proceed past its gate. An unknown or ended execID returns
// ErrUnknownSibling. A ctx cancelled before the decision withdraws the
// request; the sibling stays live until End.
func (c *Coordinator) Grant(ctx context.Context, execID string) (Decision, error) {
	panic("wsracegroup: Grant not implemented")
}

// End records execID's terminal transition. summary briefly describes how it
// ended (e.g. "exited with code 3") for the winner or all-fail notice. End is
// idempotent: repeated calls return the first Disposition.
func (c *Coordinator) End(execID, summary string) Disposition {
	panic("wsracegroup: End not implemented")
}

// Outcome reports execID's group token and current race outcome ("" while
// undecided) for views; ok is false when execID is not a member.
func (c *Coordinator) Outcome(execID string) (group, outcome, winner string, ok bool) {
	panic("wsracegroup: Outcome not implemented")
}

// Resolver answers one authenticated grant request on the Server.
type Resolver func(ctx context.Context, token string) (Decision, error)

// Server is the daemon's loopback (127.0.0.1) grant endpoint. Wire format,
// one request per connection: the client writes "grant <token>\n"; the server
// answers exactly one line: "win <winner>\n", "lost <winner>\n", or
// "error <text>\n". Anything else, or no answer, is a loss on the client.
type Server struct{}

// Listen starts a loopback grant server.
func Listen(resolve Resolver) (*Server, error) {
	panic("wsracegroup: Listen not implemented")
}

// Address is the server's "127.0.0.1:port" dial address.
func (s *Server) Address() string { panic("wsracegroup: Address not implemented") }

// Close stops accepting and closes open connections; it is idempotent.
func (s *Server) Close() error { panic("wsracegroup: Close not implemented") }

// RequestGrant asks the daemon whether this sibling may proceed. It applies
// GrantTimeout on top of ctx. Any error means the sibling must not proceed.
func RequestGrant(ctx context.Context, address, token string) (Decision, error) {
	panic("wsracegroup: RequestGrant not implemented")
}
