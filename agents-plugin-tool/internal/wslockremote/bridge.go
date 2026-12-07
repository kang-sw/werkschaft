package wslockremote

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const maxBridgeRequest = 64 << 10

type bridgeRequest struct {
	Token string   `json:"token"`
	Argv  []string `json:"argv"`
}

// BridgeListener is a one-transfer rendezvous. Canceling Accept closes the
// listener. Close also removes its private directory; accepted streams belong
// to the caller and are not closed by Close.
type BridgeListener struct {
	listener           *net.UnixListener
	dir, socket, token string
	once               sync.Once
	closeErr           error
}

func ListenBridge() (*BridgeListener, error) {
	// /tmp avoids long per-user macOS temp paths exceeding sockaddr_un.sun_path.
	root := os.TempDir()
	if _, err := os.Stat("/tmp"); err == nil {
		root = "/tmp"
	}
	dir, err := os.MkdirTemp(root, "wsl-")
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*BridgeListener, error) { _ = os.RemoveAll(dir); return nil, err }
	if err := os.Chmod(dir, 0700); err != nil {
		return fail(err)
	}
	n, err := NewNonce()
	if err != nil {
		return fail(err)
	}
	socket := filepath.Join(dir, "s")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return fail(err)
	}
	return &BridgeListener{listener: l, dir: dir, socket: socket, token: n.String()}, nil
}
func (l *BridgeListener) Socket() string { return l.socket }
func (l *BridgeListener) Token() string  { return l.token }
func (l *BridgeListener) Close() error {
	l.once.Do(func() { l.closeErr = errors.Join(l.listener.Close(), os.RemoveAll(l.dir)) })
	return l.closeErr
}
func (l *BridgeListener) Accept(ctx context.Context) ([]string, net.Conn, error) {
	stop := context.AfterFunc(ctx, func() { _ = l.listener.Close() })
	defer stop()
	c, err := l.listener.AcceptUnix()
	if err != nil {
		return nil, nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = c.Close()
		}
	}()
	cancelRead := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer cancelRead()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	line, err := bridgeLine(c)
	if err != nil {
		return nil, nil, err
	}
	var req bridgeRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return nil, nil, err
	}
	if subtle.ConstantTimeCompare([]byte(req.Token), []byte(l.token)) != 1 {
		return nil, nil, errors.New("bridge token rejected")
	}
	if _, err := io.WriteString(c, "OK\n"); err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	_ = c.SetDeadline(time.Time{})
	ok = true
	return req.Argv, c, nil
}

// bridgeLine consumes exactly one line, leaving the following raw stream intact.
func bridgeLine(r io.Reader) ([]byte, error) {
	b := make([]byte, 0, 256)
	var one [1]byte
	for len(b) < maxBridgeRequest {
		if _, err := io.ReadFull(r, one[:]); err != nil {
			return nil, err
		}
		if one[0] == '\n' {
			return b, nil
		}
		b = append(b, one[0])
	}
	return nil, errors.New("bridge request exceeds limit")
}
func DialBridge(socket, token string, argv []string) (net.Conn, error) {
	b, err := json.Marshal(bridgeRequest{Token: token, Argv: argv})
	if err != nil {
		return nil, err
	}
	if len(b)+1 > maxBridgeRequest {
		return nil, errors.New("bridge request exceeds limit")
	}
	c, err := net.DialTimeout("unix", socket, 10*time.Second)
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err = io.Copy(c, bytes.NewReader(append(b, '\n'))); err == nil {
		var ack []byte
		ack, err = bridgeLine(c)
		if err == nil && string(ack) != "OK" {
			err = fmt.Errorf("bridge rejected request: %s", ack)
		}
	}
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}
