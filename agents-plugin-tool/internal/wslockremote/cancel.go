package wslockremote

import (
	"bufio"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

// Cancel endpoints are per-controller loopback sockets. The random token is
// carried in the holder's opaque session metadata, so daemon replacement and
// either holder implementation need no new holder protocol operation.
const cancelSilence = 10 * time.Second

func validCancelAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	n, e := strconv.Atoi(port)
	return err == nil && e == nil && host == "127.0.0.1" && n > 0 && n <= 65535
}

// ListenCancel returns a cancellation signal and a completion function. Calling
// complete means the controller has finished fetch/release (or failed cleanup).
// Heartbeats keep a live fetch outside the holder's ordinary kill grace.
func ListenCancel(address, token string) (<-chan struct{}, func(), error) {
	if !validCancelAddress(address) || len(token) < 32 {
		return nil, nil, errors.New("invalid remote cancellation endpoint")
	}
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		return nil, nil, err
	}
	cancelled, done, accepted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once, completeOnce sync.Once
	var active sync.WaitGroup
	slots := make(chan struct{}, 4)
	go func() {
		defer close(accepted)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
			default:
				conn.Close()
				continue
			}
			active.Add(1)
			go func() {
				defer active.Done()
				defer func() { <-slots }()
				defer conn.Close()
				_ = conn.SetReadDeadline(time.Now().Add(cancelSilence))
				line, err := bufio.NewReader(io.LimitReader(conn, 256)).ReadString('\n')
				if err != nil || subtle.ConstantTimeCompare([]byte(line), []byte(token+"\n")) != 1 {
					return
				}
				once.Do(func() { close(cancelled) })
				beat := time.NewTicker(time.Second)
				defer beat.Stop()
				for {
					_ = conn.SetWriteDeadline(time.Now().Add(cancelSilence))
					if _, err := io.WriteString(conn, "waiting\n"); err != nil {
						return
					}
					select {
					case <-done:
						_, _ = io.WriteString(conn, "done\n")
						return
					case <-beat.C:
					}
				}
			}()
		}
	}()
	complete := func() {
		completeOnce.Do(func() {
			close(done)
			listener.Close()
			<-accepted
			active.Wait()
		})
	}
	return cancelled, complete, nil
}

// RequestCancel waits for the controller's completion handshake. A stalled
// transport fails within cancelSilence; a live fetching controller keeps the
// connection alive regardless of the holder's five-second process kill grace.
func RequestCancel(ctx context.Context, address, token string) error {
	if !validCancelAddress(address) || len(token) < 32 {
		return errors.New("invalid remote cancellation endpoint")
	}
	ready, stopReady := context.WithTimeout(ctx, cancelSilence)
	defer stopReady()
	var conn net.Conn
	for {
		var err error
		conn, err = (&net.Dialer{Timeout: time.Second}).DialContext(ready, "tcp4", address)
		if err == nil {
			break
		}
		delay := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ready.Done():
			delay.Stop()
			return fmt.Errorf("remote cancellation endpoint unavailable: %w", ready.Err())
		case <-delay.C:
		}
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(cancelSilence))
	if _, err := io.WriteString(conn, token+"\n"); err != nil {
		return err
	}
	reader := bufio.NewReader(conn)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(cancelSilence))
		line, err := reader.ReadString('\n')
		if err != nil {
			return fmt.Errorf("remote cancellation completion not acknowledged: %w", err)
		}
		if line == "done\n" {
			return nil
		}
		if line != "waiting\n" {
			return errors.New("invalid remote cancellation response")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}
