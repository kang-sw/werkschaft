//go:build windows

package wsholdergo

import (
	"errors"
	"net"
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func transientAcceptSample() error {
	return &net.OpError{Op: "accept", Net: "tcp", Err: &os.SyscallError{Syscall: "accept", Err: windows.WSAEMFILE}}
}

func TestTransientAcceptErrorClassificationWindows(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "wsaemfile", err: windows.WSAEMFILE, want: true},
		{name: "wsaenobufs", err: windows.WSAENOBUFS, want: true},
		{name: "errno-10024-wsaemfile", err: syscall.Errno(10024), want: true},
		{name: "errno-10055-wsaenobufs", err: syscall.Errno(10055), want: true},
		{name: "operror-wsaemfile", err: &net.OpError{Op: "accept", Net: "tcp", Err: windows.WSAEMFILE}, want: true},
		{name: "syscall-wsaenobufs", err: &os.SyscallError{Syscall: "accept", Err: windows.WSAENOBUFS}, want: true},
		{name: "operror-syscall-wsaemfile", err: &net.OpError{Op: "accept", Net: "tcp", Err: &os.SyscallError{Syscall: "accept", Err: windows.WSAEMFILE}}, want: true},
		{name: "wsaeconnreset", err: &net.OpError{Op: "accept", Net: "tcp", Err: windows.WSAECONNRESET}, want: false},
		{name: "wsaeconnrefused", err: &net.OpError{Op: "accept", Net: "tcp", Err: windows.WSAECONNREFUSED}, want: false},
		{name: "econnreset", err: &net.OpError{Op: "accept", Net: "tcp", Err: syscall.ECONNRESET}, want: false},
		{name: "permission", err: os.ErrPermission, want: false},
		{name: "other", err: errors.New("unexpected accept error"), want: false},
		{name: "net-err-closed", err: net.ErrClosed, want: false},
		{name: "operror-net-err-closed", err: &net.OpError{Op: "accept", Net: "tcp", Err: net.ErrClosed}, want: false},
		{name: "nil", err: nil, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransientAcceptError(tc.err); got != tc.want {
				t.Fatalf("isTransientAcceptError(%v) = %t, want %t", tc.err, got, tc.want)
			}
		})
	}
}
