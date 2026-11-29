package wsdashboard

import (
	"runtime"
	"sort"
	"strings"
)

// envFoldDefault reports whether environment variable names compare
// case-insensitively on this OS (Windows).
func envFoldDefault() bool { return runtime.GOOS == "windows" }

// envEntryName returns the variable name of one "NAME=value" environment
// entry. A leading '=' belongs to the name (Windows "=C:=C:\dir" entries).
func envEntryName(entry string) string {
	if entry == "" {
		return ""
	}
	i := strings.IndexByte(entry[1:], '=')
	if i < 0 {
		return entry
	}
	return entry[:i+1]
}

func envNameMatch(a, b string, fold bool) bool {
	if fold {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// setEnvVarFold replaces every entry named key with a single key=value entry
// (kept at the first match's position) and appends one when none exists. With
// fold set, names compare case-insensitively so a Windows "Path"/"HOME" spelling
// is replaced rather than duplicated.
func setEnvVarFold(env []string, key, value string, fold bool) []string {
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if envNameMatch(envEntryName(entry), key, fold) {
			if !replaced {
				out = append(out, key+"="+value)
				replaced = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !replaced {
		out = append(out, key+"="+value)
	}
	return out
}

// stripEnvVarsFold removes every entry whose name matches one of keys.
func stripEnvVarsFold(env []string, keys []string, fold bool) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name := envEntryName(entry)
		drop := false
		for _, key := range keys {
			if envNameMatch(name, key, fold) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, entry)
		}
	}
	return out
}

// applyEnvContract applies set (sorted for determinism) and strip lists to env.
func applyEnvContract(env []string, set map[string]string, strip []string, fold bool) []string {
	env = stripEnvVarsFold(env, strip, fold)
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = setEnvVarFold(env, k, set[k], fold)
	}
	return env
}
