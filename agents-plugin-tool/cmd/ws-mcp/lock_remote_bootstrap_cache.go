package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Platform hints are type-5 cache blobs: one read per attempt, atomic writes
// only after discovery, and no transfer with project or profile configuration.
type lockPlatformHint struct {
	OS        string
	Arch      string
	CacheRoot string `json:"CacheRoot,omitempty"`
}

func lockPlatformFile(p wslockremote.Profile, rts ...*lockRuntime) string {
	root, err := selectLockRuntime(rts...).userCache()
	if err != nil {
		return ""
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d", p.Host, p.User, p.Port))))
	return filepath.Join(root, "werkschaft", "ws-mcp", "hosts", key+".json")
}
func lockReadPlatform(p wslockremote.Profile, rts ...*lockRuntime) lockPlatformHint {
	var h lockPlatformHint
	b, err := lockReadFile(lockPlatformFile(p, rts...), 4096)
	if err != nil {
		return h
	}
	if json.Unmarshal(b, &h) != nil {
		return lockPlatformHint{}
	}
	if _, _, err = lockTarget(h.OS, h.OS+" "+h.Arch); err != nil {
		return lockPlatformHint{}
	}
	if h.CacheRoot != "" && (strings.Contains(h.CacheRoot, "%") || wslockremote.ValidateHostAbsPath(h.CacheRoot) != nil) {
		h.CacheRoot = ""
	}
	return h
}
func lockWritePlatform(p wslockremote.Profile, h lockPlatformHint, rts ...*lockRuntime) {
	path := lockPlatformFile(p, rts...)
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

func lockCachePathForPlatform(h lockPlatformHint) string {
	if h.OS == "windows" {
		if h.CacheRoot == "" {
			return ""
		}
		_, target := windowsBootstrapCachePaths(h.CacheRoot, version)
		return target
	}
	return lockCachePath(h.OS)
}
func prepareLockRemoteAttemptBinary(p wslockremote.Profile, remote *lockRemoteOptions, rts ...*lockRuntime) (needsBootstrap bool) {
	if p.RemoteBinPath != "" {
		return false
	}
	cached := lockReadPlatform(p, rts...)
	if p.OSHint != "" && cached.OS != p.OSHint {
		cached = lockPlatformHint{OS: p.OSHint}
	}
	remote.Platform = cached
	bin := lockCachePathForPlatform(cached)
	if bin == "" {
		return true
	}
	remote.Binary = bin
	return false
}
