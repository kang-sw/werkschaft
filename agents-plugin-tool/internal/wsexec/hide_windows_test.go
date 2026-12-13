package wsexec

import (
	"context"
	"os/exec"
	"syscall"
	"testing"
)

func TestHideWindowPreservesAttributes(t *testing.T) {
	attr := &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP, Token: syscall.Token(123), CmdLine: "original"}
	cmd := &exec.Cmd{SysProcAttr: attr}
	if HideWindow(cmd) != cmd || cmd.SysProcAttr != attr {
		t.Fatal("replaced command or attributes")
	}
	if !attr.HideWindow || attr.CreationFlags != syscall.CREATE_NEW_PROCESS_GROUP|0x08000000 || attr.Token != 123 || attr.CmdLine != "original" {
		t.Fatalf("attributes lost: %+v", attr)
	}
	HideWindow(cmd)
	if attr.CreationFlags != syscall.CREATE_NEW_PROCESS_GROUP|0x08000000 {
		t.Fatal("not idempotent")
	}
}
func TestCommandsHideWindow(t *testing.T) {
	for _, cmd := range []*exec.Cmd{Command(nil, "cmd.exe"), Command([]string{}, "missing-program"), CommandContext(context.Background(), nil, "cmd.exe"), CommandContext(context.Background(), []string{}, "git")} {
		if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow || cmd.SysProcAttr.CreationFlags&0x08000000 == 0 {
			t.Fatal("background command can create a console")
		}
	}
}
