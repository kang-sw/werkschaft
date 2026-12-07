package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// rsync appends host and server argv. FlagSet stops at the first positional
// argument so that every byte of the appended argv survives the rendezvous.
func lockBridgeMain(argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("lock-bridge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socket := fs.String("socket", "", "local bridge socket")
	token := fs.String("token", "", "local bridge token")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	c, err := wslockremote.DialBridge(*socket, *token, fs.Args())
	if err != nil {
		fmt.Fprintln(stderr, "ws-mcp lock-bridge:", err)
		return 1
	}
	defer c.Close()
	stdin, stdout, cleanup, err := lockBridgeStreams(stdin, stdout)
	if err != nil {
		fmt.Fprintln(stderr, "ws-mcp lock-bridge stdio:", err)
		return 1
	}
	defer cleanup()
	sent := make(chan error, 1)
	go func() {
		_, err := io.Copy(c, stdin)
		if half, ok := c.(interface{ CloseWrite() error }); ok {
			if closeErr := half.CloseWrite(); err == nil {
				err = closeErr
			}
		}
		sent <- err
	}()
	_, err = io.Copy(stdout, c)
	if err != nil {
		fmt.Fprintln(stderr, "ws-mcp lock-bridge:", err)
		return 1
	}
	// A server may finish before rsync closes stdin. Process exit owns that
	// blocked stdin reader; waiting for it would deadlock rsync's shutdown.
	select {
	case err := <-sent:
		if err != nil {
			fmt.Fprintln(stderr, "ws-mcp lock-bridge:", err)
			return 1
		}
	default:
	}
	return 0
}
