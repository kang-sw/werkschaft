//go:build !unix

package wsattach

import "os"

func openRegular(path string) (*os.File, error) { return os.Open(path) }
