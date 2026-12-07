//go:build !windows

package main

import "io"

func lockBridgeStreams(stdin io.Reader, stdout io.Writer) (io.Reader, io.Writer, func(), error) {
	return stdin, stdout, func() {}, nil
}
