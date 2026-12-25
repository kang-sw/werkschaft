package wsconfig

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

// The code index keys are machine-wide: whether the daemon builds the shared
// symbol index, and where it may fetch or read pinned grammar blobs. A project
// or committed repo file must not redirect grammar bytes, so all three are
// global-only.
const (
	ItemCodeIndexEnabled          = "code_index.enabled"
	ItemCodeIndexGrammarMirrorURL = "code_index.grammar_mirror_url"
	ItemCodeIndexGrammarLocalDir  = "code_index.grammar_local_dir"
)

// CodeIndexKeys lists the code index keys in declaration order.
var CodeIndexKeys = []string{ItemCodeIndexEnabled, ItemCodeIndexGrammarMirrorURL, ItemCodeIndexGrammarLocalDir}

func init() {
	for _, key := range CodeIndexKeys {
		RegisterGlobalOnly(key)
		// Each check validates only its own key, so a hand-edited bad value
		// in one key never blocks writing or resetting another.
		RegisterSetCheck([]string{key}, func(values map[string]string) error {
			value, ok := values[key]
			if !ok {
				return nil
			}
			return ValidateCodeIndexConfig(key, value)
		})
	}
}

// ValidateCodeIndexConfig reports whether value is storable for a code index
// key. An empty string is always valid: it means unset for the string keys and
// the builtin true for code_index.enabled. The error never echoes the value,
// because a mirror URL may carry credentials.
func ValidateCodeIndexConfig(key, value string) error {
	switch key {
	case ItemCodeIndexEnabled:
		if _, ok := parseCodeIndexEnabled(value); !ok {
			return fmt.Errorf("%s must be true or false", key)
		}
	case ItemCodeIndexGrammarMirrorURL:
		if value != "" && !validCodeIndexMirrorURL(value) {
			return fmt.Errorf("%s requires an HTTPS base URL with a host and no credentials, query, or fragment", key)
		}
	case ItemCodeIndexGrammarLocalDir:
		if value != "" && !filepath.IsAbs(value) {
			return fmt.Errorf("%s requires an absolute local directory path", key)
		}
	}
	return nil
}

// validCodeIndexMirrorURL matches wscodeindex.ValidateMirrorURL, which the
// grammar loader re-applies at use. It is duplicated rather than imported so
// every wsconfig consumer does not link the grammar runtime and SQLite store;
// TestCodeIndexConfigMirrorValidationMatchesLoader pins the parity.
func validCodeIndexMirrorURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.Fragment == "" && u.RawQuery == "" && !u.ForceQuery
}

// parseCodeIndexEnabled accepts the canonical true/false a config.tune write
// stores, plus strconv.ParseBool spellings a hand edit may leave. Blank means
// the builtin true.
func parseCodeIndexEnabled(value string) (enabled, ok bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return true, true
	}
	b, err := strconv.ParseBool(value)
	if err != nil {
		return true, false
	}
	return b, true
}

// CodeIndexSettings is the resolved, use-time view of the code index keys.
// A stored value that fails validation at use is dropped (left empty) and
// described in Notes, so a hand-edited config degrades visibly instead of
// failing the request.
type CodeIndexSettings struct {
	Enabled   bool
	MirrorURL string
	LocalDir  string
	Notes     []string
}

// CodeIndexGetter is the resolver surface ReadCodeIndexSettings needs;
// *Resolver satisfies it.
type CodeIndexGetter interface {
	Get(sessionKey, itemKey string) (ResolvedValue, error)
}

// ReadCodeIndexSettings resolves the global-only code index keys and
// re-validates them for use. Only an explicit false disables the index: an
// unset key, a resolver built without builtin defaults, and an unparseable
// stored value all keep the builtin true (the last with a note).
func ReadCodeIndexSettings(r CodeIndexGetter) (CodeIndexSettings, error) {
	values := make(map[string]string, len(CodeIndexKeys))
	for _, key := range CodeIndexKeys {
		// Global-only keys ignore the session key.
		rv, err := r.Get("", key)
		if err != nil {
			return CodeIndexSettings{}, fmt.Errorf("%s: %w", key, err)
		}
		values[key] = rv.Value
	}
	out := CodeIndexSettings{Enabled: true}
	if enabled, ok := parseCodeIndexEnabled(values[ItemCodeIndexEnabled]); ok {
		out.Enabled = enabled
	} else {
		out.Notes = append(out.Notes, ItemCodeIndexEnabled+" is not true or false; using the builtin true")
	}
	for _, field := range []struct {
		key string
		dst *string
	}{
		{ItemCodeIndexGrammarMirrorURL, &out.MirrorURL},
		{ItemCodeIndexGrammarLocalDir, &out.LocalDir},
	} {
		value := strings.TrimSpace(values[field.key])
		if value == "" {
			continue
		}
		if err := ValidateCodeIndexConfig(field.key, value); err != nil {
			out.Notes = append(out.Notes, "skipped: "+err.Error())
			continue
		}
		*field.dst = value
	}
	return out, nil
}
