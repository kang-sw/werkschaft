//go:build wsdev && windows

package execjob

import "os"

// devCheckRootOwner accepts any root on Windows: the per-user temp directory
// is not shared across accounts, and its ACLs are inherited from the profile.
func devCheckRootOwner(os.FileInfo) error { return nil }
