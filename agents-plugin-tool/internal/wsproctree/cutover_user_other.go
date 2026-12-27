//go:build !unix && !windows

package wsproctree

// osRealUserHomeDir fails safe on unsupported platforms so cutover
// treats every cache root as non-default rather than widening scope.
func osRealUserHomeDir() (string, error) {
	return "", ErrUnsupported
}
