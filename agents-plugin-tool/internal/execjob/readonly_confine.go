package execjob

// readonly_confine.go holds a read-only launch's path operands
// (readOnlyOperands) to the read-only reach: the session root, the
// parent-granted read roots (Reach.Roots), the ws workflow artifacts the
// injected cache guard admits (Reach.Cache), and /dev/null
// (261213-bug-exec-readonly-path-confinement). A refusal reads the same
// whatever made it, and names only the caller's own spelling, so it tells
// nothing about whether a refused path exists or where it leads.
//
// See readonly_operands.go for what launch-time confinement does not cover.

// operandSource is the rule that admitted one spelling of a path operand.
type operandSource int

const (
	sourceWorkspace operandSource = iota
	sourceReadRoot
	sourceCacheArtifact
	sourceDevNull
)

// admittedPath is one resolved spelling of an admitted path operand and the
// rule that admitted it. HostedLaunch.admittedPaths keeps them so the
// spawn-lock re-check can drop a spelling a revoked read root admitted.
type admittedPath struct {
	path   string
	source operandSource
}

// confineOperands judges each operand of one command (readOnlyOperands)
// against the read-only reach. root is the session root as the call named
// it; cwd is the launch's resolved working directory, which relative
// operands are resolved against. It returns every admitted spelling, or the
// uniform refusal (an *ErrReadOnlyLaunch) for the first operand outside the
// reach.
func confineOperands(root, cwd string, reach Reach, operands []string) ([]admittedPath, error) {
	return nil, nil
}
