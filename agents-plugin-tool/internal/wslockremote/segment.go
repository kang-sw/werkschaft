package wslockremote

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wslock"
)

// SafeSegment folds ASCII names into portable workspace segments. An empty
// result is left empty so callers can reject an absent project name.
func SafeSegment(name string) string {
	var b strings.Builder
	dash := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' {
			b.WriteByte(c)
			dash = false
		} else if b.Len() > 0 && !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	s = strings.TrimRight(s[:min(len(s), 64)], "-")
	if s != "" && wslock.ValidateLane(s) != nil {
		s = "x-" + s
	}
	return s
}

// WorktreeKey distinguishes same-named worktrees without sending their paths.
func WorktreeKey(absWorktree string) string {
	clean := filepath.Clean(absWorktree)
	seg := SafeSegment(filepath.Base(clean))
	seg = strings.TrimRight(seg[:min(len(seg), 55)], "-")
	if seg == "" {
		seg = "wt"
	}
	hash := sha256.Sum256([]byte(clean))
	return fmt.Sprintf("%s-%x", seg, hash[:4])
}
