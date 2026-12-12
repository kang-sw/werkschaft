//go:build linux

package wsdirwatch

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/unix"
)

// Keep a single lazy inotify instance per process, not one per subscription.
// Callbacks are prompt/non-blocking by the Start contract. Holding the mutex
// through delivery makes unsubscribe a barrier against subsequent callbacks.
var linuxMux struct {
	sync.Mutex
	active *linuxEventQueue
}

type linuxEventQueue struct {
	fd          int
	file        *os.File
	done        chan struct{}
	paths       map[string]*linuxWatchPath
	descriptors map[int32]*linuxWatchPath
	refs        int
	broken      bool
}
type linuxWatchPath struct {
	path        string
	wd          int32
	mask        uint32
	subscribers map[*linuxSubscription]struct{}
}
type linuxSubscription struct {
	leaf    bool
	changed func(string)
	failed  func()
	invalid bool
}

func sharedLinuxSubscribe(path string, leaf bool, changed func(string), failed func()) (func(), error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	linuxMux.Lock()
	defer linuxMux.Unlock()
	q := linuxMux.active
	if q == nil {
		wsstate.CountFileIO("open")
		fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
		if err != nil {
			return nil, err
		}
		q = &linuxEventQueue{fd: fd, file: os.NewFile(uintptr(fd), "wsdirwatch-shared-inotify"), done: make(chan struct{}), paths: make(map[string]*linuxWatchPath), descriptors: make(map[int32]*linuxWatchPath)}
		linuxMux.active = q
	}
	if q.broken {
		return nil, errors.New("wsdirwatch: shared inotify queue failed")
	}
	p := q.paths[path]
	if p == nil {
		wsstate.CountFileIO("watch")
		// Ancestors need lifecycle invalidation only. IN_MASK_CREATE rejects
		// inode aliases without mutating an existing descriptor's mask.
		mask := uint32(linuxNamespaceMask)
		if leaf {
			mask = linuxWatchMask
		}
		wd, err := unix.InotifyAddWatch(q.fd, path, mask|unix.IN_MASK_CREATE)
		if err != nil {
			if q.refs == 0 {
				_ = q.file.Close()
				linuxMux.active = nil
				close(q.done)
			}
			return nil, err
		}
		// inotify keys descriptors by inode, including alternate path spellings.
		// Reject aliases without removing the descriptor owned by its first path.
		// Canonical admission rejects symlinks too, but only after arming guards.
		if q.descriptors[int32(wd)] != nil {
			return nil, errors.New("wsdirwatch: directory aliases an active watch")
		}
		p = &linuxWatchPath{path: path, wd: int32(wd), mask: mask, subscribers: make(map[*linuxSubscription]struct{})}
		q.paths[path], q.descriptors[p.wd] = p, p
	}
	if leaf && p.mask != linuxWatchMask {
		if err := q.setMask(p, linuxWatchMask); err != nil {
			return nil, err
		}
	}
	sub := &linuxSubscription{leaf: leaf, changed: changed, failed: failed}
	p.subscribers[sub] = struct{}{}
	q.refs++
	if q.refs == 1 {
		go q.run()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			linuxMux.Lock()
			delete(p.subscribers, sub)
			q.refs--
			if len(p.subscribers) == 0 && q.paths[path] == p {
				delete(q.paths, path)
				delete(q.descriptors, p.wd)
				if !q.broken {
					_, _ = unix.InotifyRmWatch(q.fd, uint32(p.wd))
				}
			}
			if len(p.subscribers) > 0 && q.paths[path] == p && !q.broken {
				leaf := false
				for s := range p.subscribers {
					leaf = leaf || s.leaf
				}
				if !leaf && p.mask != linuxNamespaceMask {
					if err := q.setMask(p, linuxNamespaceMask); err != nil {
						q.fail()
					}
				}
			}
			last := q.refs == 0
			if last {
				_ = q.file.Close()
				if linuxMux.active == q {
					linuxMux.active = nil
				}
			}
			linuxMux.Unlock()
			if last {
				<-q.done
			}
		})
	}, nil
}

func (s *linuxSubscription) invalidate() {
	if !s.invalid {
		s.invalid = true
		if s.failed != nil {
			s.failed()
		}
	}
}
func (q *linuxEventQueue) fail() {
	q.broken = true
	_ = q.file.Close()
	for _, p := range q.paths {
		for s := range p.subscribers {
			s.invalidate()
		}
	}
}
func (q *linuxEventQueue) run() {
	defer close(q.done)
	var buf [64 * 1024]byte
	for {
		n, err := q.file.Read(buf[:])
		linuxMux.Lock()
		if q.refs == 0 && linuxMux.active != q {
			linuxMux.Unlock()
			return
		}
		if err != nil {
			q.fail()
			linuxMux.Unlock()
			return
		}
		offset := 0
		for offset+unix.SizeofInotifyEvent <= n {
			e := (*unix.InotifyEvent)(unsafe.Pointer(&buf[offset]))
			step := unix.SizeofInotifyEvent + int(e.Len)
			if step < unix.SizeofInotifyEvent || offset+step > n {
				break
			}
			if e.Mask&unix.IN_Q_OVERFLOW != 0 {
				q.fail()
				break
			}
			if p := q.descriptors[e.Wd]; p != nil {
				var name string
				if e.Len > 0 {
					name = string(bytes.TrimRight(buf[offset+unix.SizeofInotifyEvent:offset+step], "\x00"))
				}
				if e.Mask&linuxFailMask != 0 {
					q.invalidateTree(p.path)
				} else {
					for s := range p.subscribers {
						if !s.invalid && s.leaf && e.Mask&linuxChangeMask != 0 && s.changed != nil {
							s.changed(name)
						}
					}
				}
			}
			offset += step
		}
		if offset != n && !q.broken {
			q.fail()
		}
		broken := q.broken
		linuxMux.Unlock()
		if broken {
			return
		}
	}
}

// Inode watches on descendants do not receive their ancestor's MOVE_SELF.
// Retire the entire cached subtree before admitting any replacement pathname;
// asynchronous subscriber cleanup must never make a detached inode reusable.
func (q *linuxEventQueue) invalidateTree(path string) {
	prefix := path
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	for name, p := range q.paths {
		if name != path && !strings.HasPrefix(name, prefix) {
			continue
		}
		for s := range p.subscribers {
			s.invalidate()
		}
		delete(q.paths, name)
		delete(q.descriptors, p.wd)
		_, _ = unix.InotifyRmWatch(q.fd, uint32(p.wd))
	}
}

// setMask is called with linuxMux held; membership and kernel mask change
// atomically with respect to event delivery and other subscriptions.
func (q *linuxEventQueue) setMask(p *linuxWatchPath, mask uint32) error {
	wsstate.CountFileIO("watch")
	wd, err := unix.InotifyAddWatch(q.fd, p.path, mask)
	if err != nil {
		return err
	}
	if int32(wd) != p.wd {
		_, _ = unix.InotifyRmWatch(q.fd, uint32(wd))
		q.invalidateTree(p.path)
		return errors.New("wsdirwatch: directory replaced during mask update")
	}
	p.mask = mask
	return nil
}
