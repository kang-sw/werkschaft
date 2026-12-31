package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// The cache holds derived response blobs, never cold board records.
const boardTopicsResponseMaxEntries = 16
const boardTopicsResponseMaxBytes = 4 << 20
const boardTopicsResponseIdle = time.Minute

var boardTopicResponses boardTopicsResponseCache

type boardTopicsResponseEntry struct {
	raw  []byte
	used time.Time
}
type boardTopicsResponseCache struct {
	mu      sync.Mutex
	entries map[string]boardTopicsResponseEntry
	bytes   int
	flights map[string]*boardTopicsFlight
}

type boardTopicsFlight struct {
	done chan struct{}
	raw  []byte
}

func boardTopicsETag(pr pageRender, names []string) (int, string) {
	if pr.err != nil && (!pr.ok || pr.regions == nil) {
		return http.StatusServiceUnavailable, ""
	}
	if !pr.ok || pr.regions == nil {
		return http.StatusNotFound, ""
	}
	h := sha256.New()
	// The immutable publication identity also separates sessions, themes and assets.
	fmt.Fprintf(h, "%s;", pr.regions[regionBoard].Hash)
	want := make(map[string]bool, len(names))
	for _, name := range names {
		want[name] = true
	}
	board, _ := pr.boardTopics(context.Background(), nil)
	if board != nil {
		for _, name := range board.order {
			if want[name] {
				fmt.Fprintf(h, "%d:%s%d:%s", len(name), name, len(board.topics[name].Hash), board.topics[name].Hash)
			}
		}
	}
	return http.StatusOK, "W/\"" + hex.EncodeToString(h.Sum(nil)[:16]) + "\""
}

func (c *boardTopicsResponseCache) answer(ctx context.Context, key string, marshal func() []byte, now time.Time) []byte {
	c.mu.Lock()
	for k, e := range c.entries {
		if now.Sub(e.used) >= boardTopicsResponseIdle {
			c.bytes -= len(e.raw)
			delete(c.entries, k)
		}
	}
	if e, ok := c.entries[key]; ok {
		e.used = now
		c.entries[key] = e
		c.mu.Unlock()
		return e.raw
	}
	if f := c.flights[key]; f != nil {
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case <-f.done:
			return f.raw
		}
	}
	if c.flights == nil {
		c.flights = make(map[string]*boardTopicsFlight)
	}
	f := &boardTopicsFlight{done: make(chan struct{})}
	c.flights[key] = f
	c.mu.Unlock()
	// Publish and release waiters even if assembly panics.
	defer func() {
		c.mu.Lock()
		delete(c.flights, key)
		close(f.done)
		c.mu.Unlock()
	}()
	raw := marshal()
	f.raw = raw
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(raw) > boardTopicsResponseMaxBytes {
		return raw
	}
	if c.entries == nil {
		c.entries = map[string]boardTopicsResponseEntry{}
	}
	for len(c.entries) >= boardTopicsResponseMaxEntries || c.bytes+len(raw) > boardTopicsResponseMaxBytes {
		var victim string
		var oldest time.Time
		for k, e := range c.entries {
			if victim == "" || e.used.Before(oldest) {
				victim, oldest = k, e.used
			}
		}
		c.bytes -= len(c.entries[victim].raw)
		delete(c.entries, victim)
	}
	c.entries[key] = boardTopicsResponseEntry{raw: raw, used: now}
	c.bytes += len(raw)
	return raw
}
