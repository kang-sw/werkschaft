//go:build windows

package wsholdergo

import (
	"net"
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestOwnerAttachRetriesWinsockConnectionRefused(t *testing.T) {
	err := &net.OpError{Op: "dial", Err: &os.SyscallError{Syscall: "connectex", Err: windows.WSAECONNREFUSED}}
	if !retryOwnerAttach(err) {
		t.Fatalf("Winsock retirement dial must wait for owner: %v", err)
	}
}
