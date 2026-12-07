package wsagent

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

var _ slotHomeBinder = AgyBackend{}

func (b AgyBackend) withSlotHomeResolver(resolve func() string) Backend {
	if b.ResolveSlotHome == nil {
		b.ResolveSlotHome = resolve
	}
	return b
}

func normalizeAgySlotHome(home string) string {
	home = wscred.StripWindowsExtendedPrefix(strings.TrimSpace(home))
	if home == "" {
		return ""
	}
	return filepath.Clean(home)
}

func (b AgyBackend) choicesSlotHome() string {
	if b.ResolveSlotHome == nil {
		return ""
	}
	return normalizeAgySlotHome(b.ResolveSlotHome())
}

// agy models rejects --gemini-dir (verified against the installed CLI). Its
// one-shot listing reads <HOME>/.gemini, so only this subprocess uses the slot
// home, matching the usage probe. Hosted ACP sessions keep the real home.
func agyListingEnv(env []string, home string) []string {
	if home == "" {
		return env
	}
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if key == "HOME" || key == "USERPROFILE" || runtime.GOOS == "windows" && (strings.EqualFold(key, "HOME") || strings.EqualFold(key, "USERPROFILE")) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "HOME="+home, "USERPROFILE="+home)
}
