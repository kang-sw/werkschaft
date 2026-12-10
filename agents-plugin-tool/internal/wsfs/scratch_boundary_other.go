//go:build !windows

package wsfs

import "os"

func scratchReparsePoint(os.FileInfo) bool { return false }
