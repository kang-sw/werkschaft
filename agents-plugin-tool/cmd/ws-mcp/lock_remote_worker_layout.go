package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Workspace data remain type-5 files. No persistent projection or sync index
// is added; the worker holds its Lock and uses its cached Snapshot identities.
func remoteLayout(s wslockremote.Control) (common, work string, err error) {
	common = filepath.Join(s.RemoteRoot, "Common", s.Project)
	work = filepath.Join(s.RemoteRoot, "Projects", s.Project, s.WorktreeKey+"__"+s.Lane)
	if s.SyncMode == "ephemeral" {
		work = filepath.Join(s.RemoteRoot, "Projects", s.Project, ".ws-ephemeral")
	}
	// Reject symlinks below remote_root, including a stale workspace root.
	for _, p := range []string{common, work} {
		if err = os.MkdirAll(s.RemoteRoot, 0755); err != nil {
			return
		}
		rel, e := filepath.Rel(s.RemoteRoot, p)
		if e != nil {
			err = e
			return
		}
		cur := s.RemoteRoot
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			cur = filepath.Join(cur, part)
			e = os.Mkdir(cur, 0755)
			if e != nil && !os.IsExist(e) {
				err = e
				return
			}
			info, e := os.Lstat(cur)
			if e != nil {
				err = e
				return
			}
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(cur, info) {
				err = fmt.Errorf("unsafe layout directory %q", cur)
				return
			}
		}
	}
	if s.SyncMode == "ephemeral" {
		work, err = os.MkdirTemp(work, s.WorktreeKey+"__"+s.Lane+"__")
	}
	return
}

const remoteGoCacheDirName = ".ws-go-build"

func remoteGoCacheDir(root string) string { return filepath.Join(root, remoteGoCacheDirName) }

// Go creates the cache lazily; GOENV file settings are intentionally not read on launch.
func remoteEnv(base []string, overrides map[string]string, root, common, work string) []string {
	values := make(map[string]string, len(overrides)+3)
	for k, v := range overrides {
		if !remotePayloadPrivateKey(k) {
			values[k] = v
		}
	}
	for key := range values {
		for _, mandatory := range []string{"WS_SYS_LOCK_CACHE_PATH", "WS_SYS_LOCK_COMMON_DIR", "WS_SYS_LOCK_WORK_DIR"} {
			if strings.EqualFold(key, mandatory) {
				delete(values, key)
			}
		}
	}
	effective := func(key string) string {
		value := ""
		for _, pair := range base {
			k, v, _ := strings.Cut(pair, "=")
			if strings.EqualFold(k, key) {
				value = v
			}
		}
		for k, v := range overrides {
			if strings.EqualFold(k, key) {
				value = v
			}
		}
		return value
	}
	canonical := func(key, value string) {
		for k := range values {
			if strings.EqualFold(k, key) {
				delete(values, k)
			}
		}
		values[key] = value
	}
	if root != "" && effective("GOCACHE") == "" {
		canonical("GOCACHE", remoteGoCacheDir(root))
	}
	if effective("WS_LOCK_DISABLE_TRIMPATH") != "1" {
		flags := effective("GOFLAGS")
		if !remoteGoFlagsTrimpath(flags) {
			flags = strings.TrimSpace(flags)
			if flags != "" {
				flags += " "
			}
			canonical("GOFLAGS", flags+"-trimpath")
		}
	}
	values["WS_SYS_LOCK_CACHE_PATH"] = root
	values["WS_SYS_LOCK_COMMON_DIR"] = common
	values["WS_SYS_LOCK_WORK_DIR"] = work
	out := make([]string, 0, len(base)+len(values))
	for _, pair := range base {
		key, _, _ := strings.Cut(pair, "=")
		if remotePayloadPrivateKey(key) {
			continue
		}
		found := false
		for k := range values {
			if strings.EqualFold(k, key) {
				found = true
				break
			}
		}
		if !found {
			out = append(out, pair)
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		out = append(out, key+"="+values[key])
	}
	return out
}

func remoteGoFlagsTrimpath(flags string) bool {
	var tokens []string
	var buf strings.Builder
	inToken := false
	var quote byte
	for i := 0; i < len(flags); i++ {
		c := flags[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			} else {
				buf.WriteByte(c)
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			inToken = true
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			if inToken {
				tokens = append(tokens, buf.String())
				buf.Reset()
				inToken = false
			}
			continue
		}
		buf.WriteByte(c)
		inToken = true
	}
	if quote != 0 {
		tokens = strings.Fields(flags)
	} else if inToken {
		tokens = append(tokens, buf.String())
	}
	for _, token := range tokens {
		if token == "-trimpath" || token == "--trimpath" ||
			strings.HasPrefix(token, "-trimpath=") || strings.HasPrefix(token, "--trimpath=") {
			return true
		}
	}
	return false
}

func remoteLockCode(err error) string {
	var nested *wslockremote.HoldNestingError
	if errors.As(err, &nested) {
		return "hold_nesting"
	}
	if errors.Is(err, wslock.ErrAccessDenied) || errors.Is(err, os.ErrPermission) {
		return "access_denied"
	}
	return "lock"
}

func remoteSnapshot(ctx context.Context, root, lane string) (json.RawMessage, error) {
	lanes := []string{lane}
	var err error
	if lane == "" {
		lanes, err = wslock.ListLanes(root)
	} else {
		lanes[0], err = wslock.NormalizeLane(lane)
	}
	if err != nil {
		return nil, err
	}
	snapshots := make(map[string]wslock.Snapshot, len(lanes))
	for _, name := range lanes {
		dir, _ := wslock.LaneDir(root, name)
		// A read-only request does not create an absent lane.
		if _, e := os.Stat(dir); os.IsNotExist(e) {
			snapshots[name] = wslock.Snapshot{Dir: dir, Attempts: []wslock.Attempt{}}
			continue
		}
		l, e := wslock.New(dir, wslock.Options{})
		if e != nil {
			return nil, e
		}
		snap, e := l.Snapshot(ctx)
		_ = l.Close()
		if e != nil {
			return nil, e
		}
		snapshots[name] = snap
	}
	return json.Marshal(snapshots)
}
