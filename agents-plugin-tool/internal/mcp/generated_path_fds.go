package mcp

import (
	"container/list"
	"os"
	"sync"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

const maxOpenGeneratedPathFDs = 64

var processGeneratedPathFDs generatedPathFDCache

// mu serializes token-store commits/claims with cache publication and removal.
// grantMu bounds staged opens; neither lock covers write I/O.
type generatedPathFDCache struct {
	grantMu sync.Mutex
	mu      sync.Mutex
	entries map[wsmeta.GeneratedPathKey]*list.Element
	queue   list.List
}

type generatedPathFDEntry struct {
	key  wsmeta.GeneratedPathKey
	file *os.File
}

func (c *generatedPathFDCache) takeLocked(key wsmeta.GeneratedPathKey) *os.File {
	element := c.entries[key]
	if element == nil {
		return nil
	}
	delete(c.entries, key)
	c.queue.Remove(element)
	return element.Value.(generatedPathFDEntry).file
}

func (c *generatedPathFDCache) dropLocked(key wsmeta.GeneratedPathKey) {
	if file := c.takeLocked(key); file != nil {
		_ = file.Close()
	}
}

func (c *generatedPathFDCache) putLocked(key wsmeta.GeneratedPathKey, file *os.File) {
	c.dropLocked(key)
	if c.entries == nil {
		c.entries = make(map[wsmeta.GeneratedPathKey]*list.Element)
	}
	c.entries[key] = c.queue.PushBack(generatedPathFDEntry{key: key, file: file})
	if c.queue.Len() > maxOpenGeneratedPathFDs {
		c.dropLocked(c.queue.Front().Value.(generatedPathFDEntry).key)
	}
}
