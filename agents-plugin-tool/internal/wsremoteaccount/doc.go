// Package wsremoteaccount implements the pure account-directory wire and roster
// rules in ../wsremoterelay/README.md, "ws-remote-relay/v2 (account directory)".
// It performs no I/O and owns no clocks, replay caches or persistence.
// Roster is not safe for concurrent access; callers serialize its operations.
package wsremoteaccount
