//go:build linux || darwin || windows

package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

func nativePiFixture(t *testing.T, dir string, tap *termPTYTransport) *termFixture {
	t.Helper()
	h := newTermGoHub(t, dir, 0, tap)
	runtime := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()})
	seedInstalledPiRuntime(t, runtime)
	registry := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(registry.Close)
	shell := terminalNativeShell(t)
	f := startPageFixture(t, withHolders(h), func(o *DaemonOptions) {
		o.PiRuntime = runtime
		o.AccountSlots = registry
		o.terminalShell = func() terminalShell { return shell }
		o.piLoginCommand = func(string) (string, []string, error) { return shell.Argv[0], shell.Argv[1:], nil }
	})
	return &termFixture{pageFixture: f, manager: h}
}
func nativePiStart(t *testing.T, f *termFixture, slot string) piLoginStatus {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"slot_id": slot, "label": slot, "rows": 32, "cols": 99})
	code, answer := piLoginHTTPDo(t, f.pageFixture, http.MethodPost, accountPrefix+"pi/login/start", string(body))
	if code != http.StatusOK {
		t.Fatalf("start Pi login %d %s", code, answer)
	}
	var status piLoginStatus
	if err := json.Unmarshal([]byte(answer), &status); err != nil {
		t.Fatal(err)
	}
	return status
}
func TestPiLoginGoPTYNativeReconnectAndEphemeralReplacement(t *testing.T) {
	dir := filepath.Join(t.TempDir(), wsholder.DirName)
	tap := &termPTYTransport{}
	f := nativePiFixture(t, dir, tap)
	terminal := f.create(t, `{}`)
	terminalPID := terminalChild(t, f.manager, terminal.ID).PID
	status := nativePiStart(t, f, "native-slot")
	att := f.d.piLogin.activeByAttempt(status.Attempt)
	if att == nil {
		t.Fatal("active attempt not published")
	}
	pid := terminalChild(t, f.manager, att.holderID).PID
	a := dialPiLoginWS(t, f.base, f.d, status.WSPath)
	a.waitText(t, "READY[32,99]")
	for _, size := range [][2]int{{42, 110}, {25, 86}, {42, 110}} {
		raw, _ := json.Marshal(termInput{T: "size", Rows: size[0], Cols: size[1]})
		a.send(t, string(raw))
		terminalNativeSend(t, a, "size")
		a.waitText(t, fmtSize(size[0], size[1]))
	}
	terminalNativeSend(t, a, "before")
	a.waitText(t, "REPLY[before]")
	tap.disconnect()
	nativeTermWait(t, "Pi transport detached", func() bool { return errors.Is(f.manager.Input(att.holderID, nil, false), wsholder.ErrDetached) })
	f.manager.Scan()
	if terminalChild(t, f.manager, att.holderID).PID != pid || terminalChild(t, f.manager, terminal.ID).PID != terminalPID {
		t.Fatal("reconnect replaced a child")
	}
	terminalNativeSend(t, a, "after")
	a.waitText(t, "REPLY[after]")
	late := dialPiLoginWS(t, f.base, f.d, status.WSPath)
	late.waitText(t, "REPLY[after]")
	late.assertContiguous(t, "Pi ordered replay", 1)
	terminalNativeSend(t, late, "LOGIN")
	late.waitText(t, "AUTH_WRITTEN")
	code, body := piLoginHTTPDo(t, f.pageFixture, http.MethodPost, accountPrefix+"pi/login/complete", `{"attempt":"`+status.Attempt+`"}`)
	if code != http.StatusOK {
		t.Fatalf("complete %d %s", code, body)
	}
	if _, ok := f.d.accountSlots.ResolveSlot(piRPCHarnessName, status.SlotID); !ok {
		t.Fatal("credential commit lost")
	}
	second := nativePiStart(t, f, "ephemeral-slot")
	pending := f.d.piLogin.activeByAttempt(second.Attempt)
	staged := pending.dir
	f.d.Close()
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("teardown retained staging directory: %v", err)
	}
	next := terminalNativeFixture(t, dir, tap)
	nativeTermWait(t, "replacement retains terminal only", func() bool {
		list := next.manager.List().Holders
		return len(list) == 1 && list[0].ID == terminal.ID && list[0].Child.PID == terminalPID
	})
}
func fmtSize(rows, cols int) string { return fmt.Sprintf("SIZE[%d,%d]", rows, cols) }

func TestPiLoginGoPTYNativeOrphanSweepPreservesTerminal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), wsholder.DirName)
	before := newTermGoHub(t, dir, 0)
	terminalID, err := before.Launch(json.RawMessage(`{"kind":"terminal","reply_id":"livesession"}`))
	if err != nil {
		t.Fatal(err)
	}
	shell := terminalNativeShell(t)
	terminal, err := before.Spawn(terminalID, wsholder.SpawnSpec{Argv: shell.Argv, Env: shell.Env, Mode: "pty", Rows: 31, Cols: 97})
	if err != nil {
		t.Fatal(err)
	}
	orphanID, err := before.Launch(json.RawMessage(`{"kind":"pi-login","attempt":"orphan-native"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = before.Spawn(orphanID, wsholder.SpawnSpec{Argv: shell.Argv, Env: shell.Env, Mode: "pty", Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	before.Close() // abrupt controller loss: no piLogin.stop was available
	next := terminalNativeFixture(t, dir, &termPTYTransport{})
	nativeTermWait(t, "startup sweeps only orphan Go login", func() bool {
		list := next.manager.List().Holders
		return len(list) == 1 && list[0].ID == terminalID && list[0].Child.PID == terminal.PID
	})
	viewer := next.open(t, terminalID, 0)
	terminalNativeSend(t, viewer, "orphan-survivor")
	viewer.waitText(t, "REPLY[orphan-survivor]")
}
