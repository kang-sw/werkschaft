//go:build !unix && !windows

package wsattach

import "os"

// Unknown link counts fail closed, like multiple links.
func singleLink(*os.File, os.FileInfo) bool { return false }
