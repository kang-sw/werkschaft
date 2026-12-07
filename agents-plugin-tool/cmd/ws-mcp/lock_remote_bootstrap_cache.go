package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Platform hints are type-5 cache blobs: one read per attempt, atomic writes
// only after discovery, and no transfer with project or profile configuration.
type lockPlatformHint struct {
	OS   string
	Arch string
}

func lockPlatformFile(p wslockremote.Profile) string {
	root, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d", p.Host, p.User, p.Port))))
	return filepath.Join(root, "werkschaft", "ws-mcp", "hosts", key+".json")
}
func lockReadPlatform(p wslockremote.Profile) lockPlatformHint {
	var h lockPlatformHint
	b, err := lockFetch(context.Background(), (&url.URL{Scheme: "file", Path: lockPlatformFile(p)}).String(), 4096)
	if err != nil {
		return h
	}
	if json.Unmarshal(b, &h) != nil {
		return lockPlatformHint{}
	}
	if _, _, err = lockTarget(h.OS, h.OS+" "+h.Arch); err != nil {
		return lockPlatformHint{}
	}
	return h
}
func lockWritePlatform(p wslockremote.Profile, h lockPlatformHint) {
	path := lockPlatformFile(p)
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return
	}
	b, _ := json.Marshal(h)
	f, err := os.CreateTemp(filepath.Dir(path), ".host-")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	e := f.Close()
	if err == nil && e == nil {
		_ = os.Rename(f.Name(), path)
	}
}
