//go:build !windows

package wsholdergo

import (
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
)

func transientAcceptSample() error {
	return &net.OpError{Op: "accept", Net: "tcp", Err: &os.SyscallError{Syscall: "accept", Err: syscall.EMFILE}}
}

func TestTransientAcceptErrorClassificationUnix(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "emfile", err: syscall.EMFILE, want: true},
		{name: "enfile", err: syscall.ENFILE, want: true},
		{name: "operror-emfile", err: &net.OpError{Op: "accept", Net: "tcp", Err: syscall.EMFILE}, want: true},
		{name: "syscall-enfile", err: &os.SyscallError{Syscall: "accept", Err: syscall.ENFILE}, want: true},
		{name: "operror-syscall-emfile", err: &net.OpError{Op: "accept", Net: "tcp", Err: &os.SyscallError{Syscall: "accept", Err: syscall.EMFILE}}, want: true},
		{name: "econnreset", err: &net.OpError{Op: "accept", Net: "tcp", Err: syscall.ECONNRESET}, want: false},
		{name: "econnaborted", err: &net.OpError{Op: "accept", Net: "tcp", Err: syscall.ECONNABORTED}, want: false},
		{name: "econnrefused", err: &net.OpError{Op: "accept", Net: "tcp", Err: syscall.ECONNREFUSED}, want: false},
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
