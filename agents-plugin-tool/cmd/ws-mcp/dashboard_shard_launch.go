package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/kang-sw/devenv/internal/wsholdergo"
)

type holderLaunch = func(context.Context) (wsholdergo.ExecutableIdentity, func(), error)

type shardLaunchEntry struct {
	identity wsholdergo.ExecutableIdentity
	info     os.FileInfo
}

type shardLaunchRefresh struct {
	done     chan struct{}
	err      error
	canceled bool
}

type shardLaunchCache struct {
	prepare   holderLaunch
	pin       func(string) (*os.File, error)
	readGuard func(context.Context, string) (func(), error)

	mu       sync.Mutex
	gen      uint64
	hasEntry bool
	entry    shardLaunchEntry
	refresh  *shardLaunchRefresh
}

// cachedShardLaunch wraps a canonical executable preparer with a one-entry
// pin-validated cache. Cold misses retain the publisher lock through caller
// release. Cache hits match file ID, size, and mtime without hashing; an optional
// read guard excludes publishers through caller release.
func cachedShardLaunch(prepare holderLaunch, pin func(string) (*os.File, error)) holderLaunch {
	if prepare == nil {
		return nil
	}
	c := &shardLaunchCache{
		prepare: prepare,
		pin:     pin,
	}
	return c.launch
}

func (c *shardLaunchCache) launch(ctx context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		if err := ctx.Err(); err != nil {
			return wsholdergo.ExecutableIdentity{}, nil, err
		}

		c.mu.Lock()
		if c.hasEntry && c.pin != nil {
			entry := c.entry
			seenGen := c.gen
			c.mu.Unlock()

			id, release, hit, err := c.tryHit(ctx, entry)
			if err != nil {
				return wsholdergo.ExecutableIdentity{}, nil, err
			}
			if hit {
				return id, release, nil
			}

			c.mu.Lock()
			if c.hasEntry && c.gen == seenGen {
				c.hasEntry = false
				c.gen++
			}
		}

		if c.hasEntry && c.pin != nil {
			c.mu.Unlock()
			continue
		}

		if c.pin == nil {
			c.mu.Unlock()
			return c.prepareVerified(ctx)
		}

		if c.refresh != nil {
			flight := c.refresh
			c.mu.Unlock()

			select {
			case <-flight.done:
			case <-ctx.Done():
				return wsholdergo.ExecutableIdentity{}, nil, ctx.Err()
			}
			if flight.err != nil {
				if flight.canceled {
					continue
				}
				return wsholdergo.ExecutableIdentity{}, nil, flight.err
			}
			continue
		}

		flight := &shardLaunchRefresh{done: make(chan struct{})}
		c.refresh = flight
		c.mu.Unlock()

		return c.runColdRefresh(ctx, flight)
	}
}

func (c *shardLaunchCache) tryHit(ctx context.Context, entry shardLaunchEntry) (wsholdergo.ExecutableIdentity, func(), bool, error) {
	releaseGuard := func() {}
	if c.readGuard != nil {
		release, err := c.readGuard(ctx, entry.identity.Path)
		if err != nil {
			if release != nil {
				release()
			}
			return wsholdergo.ExecutableIdentity{}, nil, false, err
		}
		releaseGuard = release
	}
	// Failed hits release the reader before refresh can acquire the publisher.
	retained := false
	defer func() {
		if !retained {
			releaseGuard()
		}
	}()
	f, err := c.pin(entry.identity.Path)
	if err != nil {
		if f != nil {
			_ = f.Close()
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return wsholdergo.ExecutableIdentity{}, nil, false, ctxErr
		}
		return wsholdergo.ExecutableIdentity{}, nil, false, nil
	}
	info, err := f.Stat()
	if err != nil || !stableHolderLockImage(entry.info, info) {
		_ = f.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return wsholdergo.ExecutableIdentity{}, nil, false, ctxErr
		}
		return wsholdergo.ExecutableIdentity{}, nil, false, nil
	}
	if err := ctx.Err(); err != nil {
		_ = f.Close()
		return wsholdergo.ExecutableIdentity{}, nil, false, err
	}
	retained = true
	return entry.identity, sync.OnceFunc(func() {
		_ = f.Close()
		releaseGuard()
	}), true, nil
}

func (c *shardLaunchCache) prepareVerified(ctx context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
	id, pubRelease, err := c.prepare(ctx)
	if err != nil {
		if pubRelease != nil {
			pubRelease()
		}
		return wsholdergo.ExecutableIdentity{}, nil, err
	}
	release := func() {}
	if pubRelease != nil {
		release = sync.OnceFunc(pubRelease)
	}
	if err := ctx.Err(); err != nil {
		release()
		return wsholdergo.ExecutableIdentity{}, nil, err
	}
	if id.Path == "" || id.Hash == "" {
		release()
		return wsholdergo.ExecutableIdentity{}, nil, errors.New("prepared shard launch missing executable identity")
	}
	return id, release, nil
}

func (c *shardLaunchCache) runColdRefresh(ctx context.Context, flight *shardLaunchRefresh) (wsholdergo.ExecutableIdentity, func(), error) {
	var finishOnce sync.Once
	finish := func(entry *shardLaunchEntry, err error, canceled bool) {
		finishOnce.Do(func() {
			c.mu.Lock()
			if entry != nil {
				c.entry = *entry
				c.hasEntry = true
				c.gen++
			}
			flight.err = err
			flight.canceled = canceled
			if c.refresh == flight {
				c.refresh = nil
			}
			close(flight.done)
			c.mu.Unlock()
		})
	}
	defer finish(nil, errors.New("shard launch preparation aborted"), false)

	id, releasePub, err := c.prepareVerified(ctx)
	if err != nil {
		finish(nil, err, ctx.Err() != nil)
		return wsholdergo.ExecutableIdentity{}, nil, err
	}

	f, err := c.pin(id.Path)
	if err != nil {
		if f != nil {
			_ = f.Close()
		}
		if errors.Is(err, errors.ErrUnsupported) {
			if ctxErr := ctx.Err(); ctxErr != nil {
				releasePub()
				finish(nil, ctxErr, true)
				return wsholdergo.ExecutableIdentity{}, nil, ctxErr
			}
			// Pinning is unsupported on this host/filesystem: retain the
			// publisher lock through identity verification with no memoization.
			finish(nil, nil, false)
			return id, releasePub, nil
		}
		releasePub()
		if ctxErr := ctx.Err(); ctxErr != nil {
			finish(nil, ctxErr, true)
			return wsholdergo.ExecutableIdentity{}, nil, ctxErr
		}
		finish(nil, err, false)
		return wsholdergo.ExecutableIdentity{}, nil, err
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		releasePub()
		if ctxErr := ctx.Err(); ctxErr != nil {
			finish(nil, ctxErr, true)
			return wsholdergo.ExecutableIdentity{}, nil, ctxErr
		}
		finish(nil, err, false)
		return wsholdergo.ExecutableIdentity{}, nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		releasePub()
		err := fmt.Errorf("pinned shard executable %q is not a regular file", id.Path)
		finish(nil, err, false)
		return wsholdergo.ExecutableIdentity{}, nil, err
	}
	if err := ctx.Err(); err != nil {
		_ = f.Close()
		releasePub()
		finish(nil, err, true)
		return wsholdergo.ExecutableIdentity{}, nil, err
	}

	// Keep publication excluded until the caller has verified child identity.
	// Close the pin first so the next publisher can replace the executable.
	entry := shardLaunchEntry{identity: id, info: info}
	finish(&entry, nil, false)
	return id, sync.OnceFunc(func() {
		_ = f.Close()
		releasePub()
	}), nil
}
