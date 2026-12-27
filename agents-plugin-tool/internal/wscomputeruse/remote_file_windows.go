//go:build windows

package wscomputeruse

import "os"

func openSeqFile(path string) (*os.File, error) { return os.Open(path) }
