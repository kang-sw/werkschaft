//go:build !unix

package wsdashboard

import "os"

// openNoFollow opens path for reading. This host has no O_NOFOLLOW or
// O_NONBLOCK open; the caller's checks of the opened handle (a regular
// file, the very file it planned) still refuse a swapped source.
func openNoFollow(path string) (*os.File, error) { return os.Open(path) }
