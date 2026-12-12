package wsdashboard

import (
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
	if pr.board != nil {
		for _, name := range pr.board.order {
			if want[name] {
				fmt.Fprintf(h, "%d:%s%d:%s", len(name), name, len(pr.board.topics[name].Hash), pr.board.topics[name].Hash)
			}
		}
	}
	return http.StatusOK, "W/\"" + hex.EncodeToString(h.Sum(nil)[:16]) + "\""
}

func (c *boardTopicsResponseCache) answer(key string, marshal func() []byte, now time.Time) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.entries {
		if now.Sub(e.used) >= boardTopicsResponseIdle {
			c.bytes -= len(e.raw)
			delete(c.entries, k)
		}
	}
	if e, ok := c.entries[key]; ok {
		e.used = now
		c.entries[key] = e
		return e.raw
	}
	raw := marshal()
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
