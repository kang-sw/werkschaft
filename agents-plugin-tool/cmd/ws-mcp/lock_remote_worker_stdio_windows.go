//go:build windows

package main

import "io"

func remoteWorkerStdio(stdin io.Reader, stdout io.Writer) (io.Reader, io.Writer, error) {
	return stdin, stdout, nil
}
