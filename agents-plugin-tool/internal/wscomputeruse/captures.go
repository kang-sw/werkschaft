package wscomputeruse

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const imageLimit = 10 * 1024 * 1024

// openCaptureDir creates a per-call capture dir and marks it live until
// releaseCaptureDir, so concurrent local and remote calls of one conversation
// never prune a directory another call is still writing or reading.
func (m *Manager) openCaptureDir(root, id string) (string, error) {
	m.init()
	m.captureMu.Lock()
	defer m.captureMu.Unlock()
	dir, err := newCaptureDirKeep(root, id, func(path string) bool {
		_, live := m.liveCaptures[path]
		return live
	})
	if err == nil {
		m.liveCaptures[dir] = struct{}{}
	}
	return dir, err
}

func (m *Manager) releaseCaptureDir(dir string) {
	m.captureMu.Lock()
	defer m.captureMu.Unlock()
	delete(m.liveCaptures, dir)
}

func newCaptureDir(root, id string) (string, error) { return newCaptureDirKeep(root, id, nil) }

// newCaptureDirKeep retains the 20 newest capture dirs; live dirs are never
// pruned (they may temporarily raise the count above 20).
func newCaptureDirKeep(root, id string, live func(path string) bool) (string, error) {
	parent, err := conversationDir(root, id)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(parent)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("capture conversation path must be a directory")
	}
	dir, err := os.MkdirTemp(parent, time.Now().UTC().Format("20060102T150405.000000000")+"-")
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return "", err
	}
	var dirs []string
	total := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		total++
		path := filepath.Join(parent, e.Name())
		if path == dir || live != nil && live(path) {
			continue
		}
		dirs = append(dirs, e.Name())
	}
	sort.Strings(dirs)
	for total > 20 && len(dirs) > 0 {
		if err = os.RemoveAll(filepath.Join(parent, dirs[0])); err != nil {
			return "", err
		}
		dirs = dirs[1:]
		total--
	}
	return dir, nil
}

func readImages(dir string) []Image {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.EqualFold(filepath.Ext(e.Name()), ".png") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) > 4 {
		names = names[len(names)-4:]
	}
	var images []Image
	for _, name := range names {
		path := filepath.Join(dir, name)
		before, err := os.Lstat(path)
		if err != nil || !before.Mode().IsRegular() || before.Size() > imageLimit {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		info, statErr := f.Stat()
		if statErr != nil || !os.SameFile(before, info) || !info.Mode().IsRegular() {
			f.Close()
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(f, imageLimit+1))
		f.Close()
		if readErr != nil || len(data) > imageLimit || http.DetectContentType(data) != "image/png" {
			continue
		}
		images = append(images, Image{Data: data, MIME: "image/png"})
	}
	return images
}
