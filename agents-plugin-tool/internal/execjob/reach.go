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
	// environment guards only; no per-program flag table applies, and every
	// path-like word is confined (readOnlyOperands).
	Programs []string
	// Cache classifies one absolute path spelling against the guarded ws
	// cache and daemon state roots, exactly as spelled (it resolves
	// nothing). A read-only launch passes it each lexical and resolved
	// spelling of each path operand (confineOperands). internal/mcp builds
	// it per call from the caller-key-bound fs.* cache guard, so execjob
	// never imports internal/mcp. Nil knows no guarded roots: every
	// spelling is CacheOutside and no cache artifact is admitted. Its
	// verdict does not depend on grants, so the spawn-lock re-check does
	// not call it again; CurrentReach may leave it nil.
	Cache func(path string) CacheVerdict
}

// CacheVerdict is Reach.Cache's judgement of one path spelling.
type CacheVerdict int

const (
	// CacheOutside: the spelling lies beneath no guarded cache or state
	// root. It is admitted only inside the session root or a Reach root.
	CacheOutside CacheVerdict = iota
	// CacheArtifact: a sanctioned workflow artifact the fs.* read tools
	// also admit (review, report and prompt paths, shared docs, scratch,
	// and the caller's own attachments, screenshots and import files).
	CacheArtifact
	// CacheProtected: protected ws cache or daemon state (the dashboard
	// secret, endpoint files, stores, another project's cache, another
	// session's files). Refused wherever else the spelling lies.
	CacheProtected
)
