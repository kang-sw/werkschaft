// Package wsexecidentity binds a mutable executable path to its startup bytes.
package wsexecidentity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const ExpectedEnvironment = "WS_DASHBOARD_EXPECTED_HASH"
const LinePrefix = "WS_EXECUTABLE_IDENTITY "

var verified struct {
	sync.Mutex
	path, hash string
	info       os.FileInfo
}

func Hash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Verify is called before any singleton, discovery, ownership or holder work.
// The parent still holds the publisher lock while this pathname is hashed.
func Verify(expected string, out io.Writer) error {
	p, err := os.Executable()
	if err != nil {
		return err
	}
	sum, err := Hash(p)
	if err != nil {
		return err
	}
	if sum != expected {
		return fmt.Errorf("executable identity mismatch: got %s, want %s", sum, expected)
	}
	verified.Lock()
	verified.path, verified.hash = p, sum
	verified.info, _ = os.Stat(p)
	verified.Unlock()
	_, err = fmt.Fprintln(out, LinePrefix+sum)
	return err
}

func Current() (path, hash string) {
	verified.Lock()
	defer verified.Unlock()
	return verified.path, verified.hash
}

func VerifyEnvironment(out io.Writer) error {
	expected := os.Getenv(ExpectedEnvironment)
	os.Unsetenv(ExpectedEnvironment)
	if expected == "" {
		return nil
	}
	return Verify(expected, out)
}

// ReadLine deliberately consumes no bytes after the identity line; the next
// byte may be the desktop readiness byte or the holder's JSON record.
func ReadLine(r io.Reader, expected string) error {
	var line strings.Builder
	var b [1]byte
	for line.Len() <= len(LinePrefix)+64 {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return err
		}
		if b[0] == '\n' {
			if line.String() != LinePrefix+expected {
				return fmt.Errorf("unexpected executable identity line")
			}
			return nil
		}
		line.WriteByte(b[0])
	}
	return fmt.Errorf("executable identity line too long")
}

// Await interrupts the inherited pipe on context expiry. The caller owns the
// specific child and kills it on failure before releasing the publisher lock.
func Await(ctx context.Context, r io.ReadCloser, expected string) error {
	done := make(chan error, 1)
	go func() { done <- ReadLine(r, expected) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		r.Close()
		<-done
		return ctx.Err()
	}
}

// MatchesPath accepts Win32 short/long aliases while the file exists and also
// preserves a replaced canonical pathname's original process identity.
func MatchesPath(a, b string) bool {
	aa, ae := filepath.Abs(a)
	bb, be := filepath.Abs(b)
	if ae == nil && be == nil {
		if runtime.GOOS == "windows" && strings.EqualFold(aa, bb) || aa == bb {
			return true
		}
	}
	ai, ae := os.Stat(a)
	bi, be := os.Stat(b)
	return ae == nil && be == nil && os.SameFile(ai, bi)
}

func Info() os.FileInfo { verified.Lock(); defer verified.Unlock(); return verified.info }
