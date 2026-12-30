//go:build !darwin

package execjob

// No local Bash process is needed outside Darwin.
var localBash = &bashGuard{}
