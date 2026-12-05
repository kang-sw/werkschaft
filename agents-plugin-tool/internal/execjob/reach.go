package execjob

// Reach widens one hosted launch by a session's parent-granted exceptions.
// The zero Reach widens nothing, so every launch without grants keeps the
// single-root, fixed-allowlist behavior.
type Reach struct {
	// Roots are canonical (symlinks resolved) absolute directories outside
	// the session root that the launch's working directory may lie in.
	Roots []string
	// Programs are bare program names a read-only launch admits beside the
	// fixed read allowlist. They pass the generic parser, redirect and
	// environment guards only; no per-program flag table applies.
	Programs []string
}
