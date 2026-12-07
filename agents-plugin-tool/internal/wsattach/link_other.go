//go:build !unix && !windows

package wsattach

import "os"

// Unknown link counts take the same fail-closed scan path as multiple links.
func singleLink(*os.File, os.FileInfo) bool { return false }
