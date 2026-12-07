//go:build windows

package main

import (
	"errors"
	"fmt"
	"io"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBridgeOverlappedNamedPipeStreams(t *testing.T) {
	name, err := windows.UTF16PtrFromString(fmt.Sprintf(`\\.\pipe\ws-lock-bridge-test-%d-%p`, windows.GetCurrentProcessId(), t))
	if err != nil {
		t.Fatal(err)
	}
	server, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED, windows.PIPE_TYPE_BYTE|windows.PIPE_WAIT, 1, 4096, 4096, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(server)
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(event)
	o := windows.Overlapped{HEvent: event}
	connectErr := windows.ConnectNamedPipe(server, &o)
	if connectErr != nil && !errors.Is(connectErr, windows.ERROR_IO_PENDING) {
		t.Fatal(connectErr)
	}
	client, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		t.Fatal(err)
	}
	clientClosed := false
	defer func() {
		if !clientClosed {
			_ = windows.CloseHandle(client)
		}
	}()
	if errors.Is(connectErr, windows.ERROR_IO_PENDING) {
		var n uint32
		if err := windows.GetOverlappedResult(server, &o, &n, true); err != nil {
			t.Fatal(err)
		}
	}
	s, err := newOverlappedBridgeFile(server)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := newOverlappedBridgeFile(client)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, pair := range [][2]*overlappedBridgeFile{{s, c}, {c, s}} {
		done := make(chan error, 1)
		go func() {
			b := make([]byte, 7)
			_, err := io.ReadFull(pair[1], b)
			if err == nil && string(b) != "payload" {
				err = fmt.Errorf("received %q", b)
			}
			done <- err
		}()
		if _, err := pair[0].Write([]byte("payload")); err != nil {
			t.Fatal(err)
		}
		if err := spikeResult(t, "overlapped pipe read", done); err != nil {
			t.Fatal(err)
		}
	}
	if err := windows.CloseHandle(client); err != nil {
		t.Fatal(err)
	}
	clientClosed = true
	if _, err := s.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("closed peer read=%v, want EOF", err)
	}
}
