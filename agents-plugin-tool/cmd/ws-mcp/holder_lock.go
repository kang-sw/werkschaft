package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"

	"github.com/kang-sw/devenv/internal/wsholdergo"
)

// The common launch only stats the candidate and compares file identities.
// Copies of the same build pay one hash read per stable metadata identity;
// the bounded cache never contains executable bytes.
type holderLockStarter struct {
	native   wsholdergo.Starter
	identity wsholdergo.ExecutableIdentity
	own      os.FileInfo
	hash     [sha256.Size]byte
	dir      string
	mu       sync.Mutex
	cache    []holderLockIdentity
}
type holderLockIdentity struct {
	path string
	info os.FileInfo
	hash [sha256.Size]byte
}

func newHolderLockStarter() *holderLockStarter {
	s := &holderLockStarter{native: wsholdergo.NativeStarter()}
	s.dir, _ = os.Getwd()
	path, err := os.Executable()
	if err != nil {
		return s
	}
	s.own, s.hash, err = hashHolderLockImage(path)
	if err != nil {
		s.own = nil
	} else {
		s.identity = wsholdergo.ExecutableIdentity{Path: path, Hash: hex.EncodeToString(s.hash[:])}
	}
	return s
}
func hashHolderLockImage(path string) (os.FileInfo, [sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	f, err := os.Open(path)
	if err != nil {
		return nil, sum, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return nil, sum, err
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return nil, sum, err
	}
	after, err := f.Stat()
	if err != nil {
		return nil, sum, err
	}
	if !stableHolderLockImage(before, after) {
		return nil, sum, errors.New("executable changed while hashing")
	}
	copy(sum[:], h.Sum(nil))
	return after, sum, nil
}
func stableHolderLockImage(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().IsRegular() && b.Mode().IsRegular() &&
		os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
func (s *holderLockStarter) matches(path string) bool {
	if s.own == nil || !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if stableHolderLockImage(s.own, info) {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.cache {
		if entry.path == path && stableHolderLockImage(entry.info, info) {
			return entry.hash == s.hash
		}
	}
	after, sum, err := hashHolderLockImage(path)
	if err != nil || !stableHolderLockImage(info, after) {
		return false
	}
	const cacheEntries = 16
	if len(s.cache) == cacheEntries {
		s.cache = s.cache[1:]
	}
	s.cache = append(s.cache, holderLockIdentity{path, after, sum})
	return sum == s.hash
}
func (s *holderLockStarter) Start(ctx context.Context, spec wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
	if spec.Mode != "pipe" || len(spec.Argv) < 2 || spec.Argv[1] != "lock" || !s.matches(spec.Argv[0]) {
		// Native ws-mcp lock fallback (hash mismatch or non-pipe mode) has no
		// PayloadPIDNotifier, so Status.PID is the controller PID and payload_pid is omitted.
		return s.native.Start(ctx, spec)
	}
	if spec.Cwd == "" {
		spec.Cwd = s.dir
	}
	return startHolderLock(ctx, spec)
}

// lockForce serializes forced cleanup with resource retirement. Registering
// after KILL immediately fences the resource, including a racing anchor start.
// No callback outlives unregister or the controller's return.
type lockForce struct {
	mu        sync.Mutex
	killed    bool
	next      uint64
	callbacks map[uint64]func()
}

func (f *lockForce) register(fn func()) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.killed {
		fn()
		return func() {}
	}
	if f.callbacks == nil {
		f.callbacks = make(map[uint64]func())
	}
	f.next++
	id := f.next
	f.callbacks[id] = fn
	return func() { f.mu.Lock(); delete(f.callbacks, id); f.mu.Unlock() }
}
func (f *lockForce) kill() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.killed {
		return
	}
	f.killed = true
	for _, fn := range f.callbacks {
		fn()
	}
}

type holderLockProcess struct {
	in, out, errout  *os.File
	files            []*os.File
	stops            chan os.Signal
	payloadPIDs      chan int
	cancel           context.CancelCauseFunc
	force            lockForce
	done             chan struct{}
	mu               sync.Mutex
	finished, killed bool
	status           wsholdergo.ExitStatus
	closeOnce        sync.Once
}

var _ wsholdergo.PayloadPIDNotifier = (*holderLockProcess)(nil)

func startHolderLock(parent context.Context, spec wsholdergo.SpawnSpec) (*holderLockProcess, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	p := &holderLockProcess{
		stops:       make(chan os.Signal, 1),
		payloadPIDs: make(chan int, 1),
		done:        make(chan struct{}),
	}
	pipe := func() (*os.File, *os.File, error) {
		r, w, e := os.Pipe()
		if e == nil {
			p.files = append(p.files, r, w)
		}
		return r, w, e
	}
	in, input, err := pipe()
	if err != nil {
		return nil, err
	}
	out, output, err := pipe()
	if err != nil {
		for _, f := range p.files {
			f.Close()
		}
		return nil, err
	}
	er, errorsOut, err := pipe()
	if err != nil {
		for _, f := range p.files {
			f.Close()
		}
		return nil, err
	}
	p.in, p.out, p.errout = input, out, er
	ctx, cancel := context.WithCancelCause(parent)
	p.cancel = cancel
	var payloadPIDOnce sync.Once
	rt := lockRuntime{
		Env:            append([]string{}, spec.Env...),
		Dir:            spec.Cwd,
		HostedInHolder: true,
		Stdin:          in,
		Stdout:         output,
		Stderr:         errorsOut,
		Stops:          p.stops,
		Force:          &p.force,
		OnPayloadPID: func(pid int) {
			if pid <= 0 {
				return
			}
			payloadPIDOnce.Do(func() {
				p.payloadPIDs <- pid
			})
		},
	}
	go func() {
		code := runLockCommand(ctx, spec.Argv[2:], rt)
		cancel(nil)
		close(p.payloadPIDs)
		in.Close()
		output.Close()
		errorsOut.Close()
		p.mu.Lock()
		p.status = wsholdergo.ExitStatus{Code: code}
		if p.killed {
			// Match a native controller killed before it could write a trailer.
			if runtime.GOOS == "windows" {
				p.status.Code = 1
			} else {
				p.status.Code = -1
				p.status.Signal = "KILL"
			}
		}
		p.finished = true
		close(p.done)
		p.mu.Unlock()
	}()
	return p, nil
}
func (p *holderLockProcess) PID() int                { return os.Getpid() }
func (p *holderLockProcess) PayloadPIDs() <-chan int { return p.payloadPIDs }
func (p *holderLockProcess) Stdin() io.WriteCloser   { return p.in }
func (p *holderLockProcess) Stdout() io.ReadCloser   { return p.out }
func (p *holderLockProcess) Stderr() io.ReadCloser   { return p.errout }
func (p *holderLockProcess) Wait() wsholdergo.ExitStatus {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}
func (p *holderLockProcess) SignalTree(name string) error {
	p.mu.Lock()
	if p.finished {
		p.mu.Unlock()
		return nil
	}
	if name == "KILL" {
		p.killed = true
		p.cancel(lockStopped{syscall.SIGKILL})
		p.mu.Unlock()
		p.force.kill()
		return nil
	}
	var sig os.Signal
	switch name {
	case "TERM":
		sig = syscall.SIGTERM
	case "INT":
		sig = os.Interrupt
	case "HUP":
		sig = syscall.SIGHUP
	case "QUIT":
		sig = syscall.SIGQUIT
	default:
		p.mu.Unlock()
		return errors.New("unsupported lock signal")
	}
	select {
	case p.stops <- sig:
	default:
	}
	p.mu.Unlock()
	return nil
}
func (p *holderLockProcess) Close() error {
	p.SignalTree("KILL")
	<-p.done
	p.closeOnce.Do(func() {
		for _, f := range p.files {
			f.Close()
		}
	})
	return nil
}
