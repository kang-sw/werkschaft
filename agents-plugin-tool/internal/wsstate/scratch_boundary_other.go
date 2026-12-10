//go:build !windows

package wsstate

import "os"

func scratchReparsePoint(info os.FileInfo) bool { return false }
