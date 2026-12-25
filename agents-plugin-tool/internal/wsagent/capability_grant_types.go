// capability_grant_types.go is the agent.grant / agent.revoke contract: the
// tool arguments and answers, the views agent.list and State expose, and the
// permission body member that stores grants.
package wsagent

// Grant access values (GrantPath.Access).
const (
	GrantAccessRead  = "read"
	GrantAccessWrite = "write"
)

// Native harness states a grant reports (AgentGrantView.Native and the
// agent.grant / agent.revoke answers). A daemon-only state names its harness:
// grantNativeDaemonOnly.
const (
	GrantNativeApplied = "applied"
	GrantNativePending = "pending-idle-restart"
)

// grantNativeDaemonOnly is the native state of a grant whose harness has no
// control for it: native harness tools keep their launch reach, and only ws
// exec.* and fs.* serve the granted reach.
func grantNativeDaemonOnly(harness string) string { return "daemon-only (" + harness + ")" }

// Revocation reasons kept in the grant history (capabilityGrantEvent.Reason).
const (
	GrantReasonExplicit        = "explicit"
	GrantReasonGranterNarrowed = "granter-narrowed"
	GrantReasonParentNarrowed  = "parent-narrowed"
	GrantReasonGranterClosed   = "granter-closed"
	GrantReasonSuperseded      = "superseded"
	// GrantReasonInvalid culls a malformed or wrong-origin grant (an Owner
	// grant off a top-level lead, or a lead-held grant not from the Owner).
	GrantReasonInvalid = "invalid"
	// GrantReasonRolledBack undoes an Owner lead grant whose paired child
	// grant could not be written.
	GrantReasonRolledBack = "rolled-back"
)

// Grant bounds: entries per dimension per call, active paths and commands per
// target, history entries kept, and subtree rows agent.list shows per child.
const (
	maxGrantEntriesPerCall = 16
	maxActiveGrantPaths    = 32
	maxActiveGrantCommands = 32
	maxGrantHistory        = 32
	maxSubtreeGrantRows    = 32
)

// GrantPath is one granted path and its access (GrantAccessRead or
// GrantAccessWrite). Stored and shown paths are canonical.
type GrantPath struct {
	Path   string `json:"path"`
	Access string `json:"access"`
}

// AgentGrantRequest is agent.grant's arguments.
type AgentGrantRequest struct {
	Address       string      `json:"address"`
	ExtraPaths    []GrantPath `json:"extra_paths,omitempty"`
	ExtraCommands []string    `json:"extra_commands,omitempty"`
	// Authority is workdir-write or full; empty requests no elevation.
	Authority string `json:"authority,omitempty"`
	Note      string `json:"note,omitempty"`
}

// AgentRevokeRequest is agent.revoke's arguments: exactly one of GrantID
// and All.
type AgentRevokeRequest struct {
	Address string `json:"address"`
	GrantID string `json:"grant_id,omitempty"`
	All     bool   `json:"all,omitempty"`
}

// AgentGrantView is one active grant as agent.grant, agent.list and State
// show it.
type AgentGrantView struct {
	ID string `json:"id"`
	// By is the granter's address (AgentAddress of its reply id), or "owner"
	// for a user-approved directory grant on a top-level lead.
	By        string      `json:"by"`
	At        string      `json:"at"`
	Paths     []GrantPath `json:"paths,omitempty"`
	Commands  []string    `json:"commands,omitempty"`
	Authority string      `json:"authority,omitempty"`
	// Applied reports an authority elevation the target already runs at;
	// false with Authority set is pending its next idle restart.
	Applied bool   `json:"applied,omitempty"`
	Note    string `json:"note,omitempty"`
	// Native is GrantNativeApplied, GrantNativePending or a daemon-only
	// state (grantNativeDaemonOnly).
	Native string `json:"native,omitempty"`
}

// AgentSubtreeGrant is one active grant on a deeper descendant of an
// agent.list child, so a grandparent granter can find what to revoke.
type AgentSubtreeGrant struct {
	Address string `json:"address"`
	Label   string `json:"label,omitempty"`
	GrantID string `json:"grant_id"`
	By      string `json:"by"`
	// Summary is the grant's one-line reach (paths, commands, authority).
	Summary string `json:"summary,omitempty"`
}

// AgentGrantResult is agent.grant's answer.
type AgentGrantResult struct {
	Address string         `json:"address"`
	Grant   AgentGrantView `json:"grant"`
	// NoOps names requested entries that changed nothing (for example a
	// command already on the read allowlist), each with its reason.
	NoOps  []string `json:"no_ops,omitempty"`
	Native string   `json:"native"`
}

// AgentRevokeResult is agent.revoke's answer.
type AgentRevokeResult struct {
	Address string   `json:"address"`
	Revoked []string `json:"revoked"`
	Native  string   `json:"native,omitempty"`
}

// capabilityGrants is the permission body's additive capability_grants
// member. Older binaries keep it as an unknown member on rewrite.
type capabilityGrants struct {
	NextID int `json:"next_id"`
	// BaseLevel is the level of the last non-grant level write; the applied
	// effective level is max(BaseLevel, applied authority grants).
	BaseLevel PermissionLevel        `json:"base_level,omitempty"`
	Active    []capabilityGrant      `json:"active,omitempty"`
	History   []capabilityGrantEvent `json:"history,omitempty"`
}

// capabilityGrant is one active grant. By is the granter's reply id, or
// ownerGrantBy for a user-approved lead grant, which OpenGen binds to the
// lead's open generation (older binaries purge it at recovery: fail closed).
type capabilityGrant struct {
	ID        string          `json:"id"`
	By        string          `json:"by"`
	At        string          `json:"at"`
	Paths     []GrantPath     `json:"paths,omitempty"`
	Commands  []string        `json:"commands,omitempty"`
	Authority PermissionLevel `json:"authority,omitempty"`
	Applied   bool            `json:"applied"`
	Note      string          `json:"note,omitempty"`
	OpenGen   uint64          `json:"open_gen,omitempty"`
}

// capabilityGrantEvent is one audit history entry (grant or revoke).
type capabilityGrantEvent struct {
	ID      string `json:"id"`
	Op      string `json:"op"`
	By      string `json:"by"`
	At      string `json:"at"`
	Reason  string `json:"reason,omitempty"`
	Summary string `json:"summary,omitempty"`
}
