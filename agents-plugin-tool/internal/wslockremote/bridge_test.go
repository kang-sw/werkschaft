package wslockremote

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBridgeRawStreamAndHalfClose(t *testing.T) {
	l, err := ListenBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	info, err := os.Stat(filepath.Dir(l.Socket()))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0700 && os.PathSeparator != '\\' {
		t.Fatalf("private dir mode %v", info.Mode())
	}
	if len(l.Socket()) >= 104 {
		t.Fatalf("socket path too long: %s", l.Socket())
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	argv := []string{"wslock", "rsync", "--server", "-r", ".", "path with spaces"}
	type accepted struct {
		argv []string
		c    net.Conn
		err  error
	}
	got := make(chan accepted, 1)
	go func() { args, c, err := l.Accept(ctx); got <- accepted{args, c, err} }()
	c, err := DialBridge(l.Socket(), l.Token(), argv)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	remote := result(t, "accept", got)
	if remote.err != nil {
		t.Fatal(remote.err)
	}
	defer remote.c.Close()
	if !reflect.DeepEqual(remote.argv, argv) {
		t.Fatalf("%q", remote.argv)
	}
	_ = c.SetDeadline(wstestutil.Deadline(t, 0))
	_ = remote.c.SetDeadline(wstestutil.Deadline(t, 0))
	// A half-close from stdin still permits the opposite stdout stream.
	if _, err := io.WriteString(c, "raw\x00\nstream"); err != nil {
		t.Fatal(err)
	}
	if err := c.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(remote.c)
	if err != nil || string(raw) != "raw\x00\nstream" {
		t.Fatalf("%q %v", raw, err)
	}
	if _, err := io.WriteString(remote.c, "reply"); err != nil {
		t.Fatal(err)
	}
	_ = remote.c.(interface{ CloseWrite() error }).CloseWrite()
	raw, err = io.ReadAll(c)
	if err != nil || string(raw) != "reply" {
		t.Fatalf("%q %v", raw, err)
	}
	dir := filepath.Dir(l.Socket())
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("private dir retained: %v", err)
	}
}
func TestBridgeTokenRejected(t *testing.T) {
	l, err := ListenBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	accepted := make(chan error, 1)
	go func() {
		_, c, err := l.Accept(ctx)
		if c != nil {
			_ = c.Close()
		}
		accepted <- err
	}()
	c, err := DialBridge(l.Socket(), strings.Repeat("0", len(l.Token())), []string{"rsync"})
	if c != nil {
		_ = c.Close()
	}
	if err == nil {
		t.Fatal("dial accepted bad token")
	}
	if err := result(t, "token rejection", accepted); err == nil || !strings.Contains(err.Error(), "token rejected") {
		t.Fatal(err)
	}
}
func TestBridgeRequestBoundsAndRawTail(t *testing.T) {
	if _, err := bridgeLine(strings.NewReader(strings.Repeat("x", maxBridgeRequest))); err == nil {
		t.Fatal("accepted oversized line")
	}
	r := strings.NewReader("request\nraw bytes")
	line, err := bridgeLine(r)
	if err != nil || string(line) != "request" {
		t.Fatalf("%q %v", line, err)
	}
	tail, _ := io.ReadAll(r)
	if string(tail) != "raw bytes" {
		t.Fatalf("%q", tail)
	}
	if c, err := DialBridge("missing", "token", []string{strings.Repeat("x", maxBridgeRequest)}); err == nil {
		c.Close()
		t.Fatal("accepted oversized argv")
	}
}
func TestBridgeAcceptCancellation(t *testing.T) {
	l, err := ListenBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, c, err := l.Accept(ctx)
		if c != nil {
			c.Close()
		}
		done <- err
	}()
	cancel()
	if err := result(t, "canceled accept", done); err == nil {
		t.Fatal("accept succeeded after cancel")
	}
}
