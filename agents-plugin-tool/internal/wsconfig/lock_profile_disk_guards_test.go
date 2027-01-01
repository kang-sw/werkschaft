package wsconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestDiskGuardGlobalOnly(t *testing.T) {
	key := wslockremote.DiskGuardsConfigKey
	sessions := newFakeSessionStore()
	r, opts := newTestResolver(t, nil, sessions)
	if !GlobalOnly(key) || RepoScoped(key, true) {
		t.Fatal("disk guards must be global-only")
	}
	for _, scope := range []Scope{ScopeSession, ScopeProject, ScopeRepo} {
		if err := r.Set(key, "{}", SetOptions{SessionKey: "session", ExplicitScope: scope}); err == nil {
			t.Fatalf("accepted %s write", scope)
		}
	}
	value := `{"build":{"min_free_bytes":123}}`
	if err := r.Set(key, value, SetOptions{}); err != nil {
		t.Fatal(err)
	}
	// Even stale narrower-scope values must not shadow the machine policy.
	if err := sessions.SetOverride("session", key, "malformed"); err != nil {
		t.Fatal(err)
	}
	_, projectRevision, err := ReadStoredConfig(opts, ScopeProject)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateStoredConfigIf(opts, ScopeProject, projectRevision, func(cfg *Config) error {
		cfg.Overrides = map[string]string{key: "malformed"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get("session", key)
	if err != nil || got.Scope != ScopeGlobal || got.Value != value {
		t.Fatalf("resolved=%+v err=%v", got, err)
	}
	for _, scope := range []Scope{ScopeSession, ScopeProject, ScopeRepo} {
		if err := r.Unset(key, SetOptions{SessionKey: "session", ExplicitScope: scope}); err == nil {
			t.Fatalf("accepted %s reset", scope)
		}
	}
	if err := r.Unset(key, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	got, err = r.Get("session", key)
	if err != nil || got.Value != "" {
		t.Fatalf("reset resolved=%+v err=%v", got, err)
	}
}

func TestDiskGuardV0571WriterRoundTrip(t *testing.T) {
	for _, edit := range []struct{ name, key, value string }{
		{"ordinary_scalar", "workflow.lang", "ko"},
		{"profile_map", "exec.lock_profiles", `{"build":{"host":"build-host","remote_root":"/srv/edited","warn_free_bytes":100}}`},
	} {
		t.Run(edit.name, func(t *testing.T) {
			r, opts := newTestResolver(t, nil, nil)
			key := wslockremote.DiskGuardsConfigKey
			// Deliberate formatting and an unknown field prove byte-for-byte
			// retention of the opaque scalar, not a new parser's re-encoding.
			policy := `{ "build": { "min_free_bytes": 123, "backing_mounts": [{"path":"/volume","min_free_bytes":456}], "future": true } }`
			if err := r.Set(key, policy, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			if err := r.Set("exec.lock_profiles", `{"build":{"host":"build-host","remote_root":"/srv/original"}}`, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			path, err := r.StructuredScopePath(ScopeGlobal)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			after, err := diskGuardV0571Write(before, edit.key, edit.value)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, after, 0600); err != nil {
				t.Fatal(err)
			}
			InvalidatePath(path)
			reopened := NewResolver(opts, nil, nil, nil)
			got, err := reopened.Get("", key)
			if err != nil || got.Value != policy || got.Scope != ScopeGlobal {
				t.Fatalf("reopen=%+v err=%v", got, err)
			}
			edited, err := reopened.Get("", edit.key)
			if err != nil || edited.Value != edit.value {
				t.Fatalf("old edit not persisted: %+v err=%v", edited, err)
			}
			guards, err := wslockremote.ParseDiskGuards(got.Value)
			if err != nil || guards["build"].MinFreeBytes == nil || *guards["build"].MinFreeBytes != 123 || len(guards["build"].BackingMounts) != 1 || guards["build"].BackingMounts[0].MinFreeBytes != 456 {
				t.Fatalf("new reader failed after downgrade: %+v err=%v", guards, err)
			}
			// A nested addition would hit the real old strict decoder's
			// whitelist, which is precisely why this policy is a sibling.
			if _, err := diskGuardV0571Write(before, "exec.lock_profiles", `{"build":{"host":"build-host","remote_root":"/srv/original","min_free_bytes":123}}`); err == nil {
				t.Fatal("frozen old profile shape accepted nested disk guard")
			}
		})
	}
}

// Frozen from v0.57.1 (60208b08d968863574000ebf7119045f79cc5710),
// inspected with git show for wsconfig/{config,resolver,preserve}.go and
// wslockremote/profile.go. These independent types and codec helpers must not
// call today's Config, profile validator, or config writer. The writer below
// extracts the scalar-map mutation and decode/encode callback; locking,
// atomic replacement, mirrors and unrelated-key checks are outside this
// single-writer fixture. Profile fixtures use known-valid old field values;
// the frozen strict decoder tests the old field whitelist, not all old
// semantic validation branches.
func diskGuardV0571Write(raw []byte, key, value string) ([]byte, error) {
	if key == "exec.lock_profiles" {
		if !strings.HasPrefix(strings.TrimSpace(value), "{") {
			return nil, fmt.Errorf("profile map must be an object")
		}
		var entries map[string]json.RawMessage
		if err := json.Unmarshal([]byte(value), &entries); err != nil {
			return nil, err
		}
		for _, data := range entries {
			var profile diskGuardV0571Profile
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&profile); err != nil {
				return nil, err
			}
		}
	}
	var cfg diskGuardV0571Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if cfg.Overrides == nil {
		cfg.Overrides = map[string]string{}
	}
	cfg.Overrides[key] = value
	cfg.SchemaVersion = 1
	payload, err := diskGuardV0571PreserveConfigMembers(raw, cfg)
	if err != nil {
		return nil, err
	}
	return append(payload, '\n'), nil
}

type diskGuardV0571Config struct {
	SchemaVersion int                        `json:"schema_version"`
	Agents        diskGuardV0571AgentsConfig `json:"agents"`
	// Overrides is a generic key→value overlay for scope-aware config items.
	// Keys are item identifiers; values are string-encoded config values.
	// The field is additive: existing configs without it parse with a nil map.
	Overrides map[string]string `json:"overrides,omitempty"`
	// StructuredOverrides holds JSON-object values (a worktree profile) keyed by
	// the full item key, mirroring Overrides. It is a separate top-level member,
	// never an object inside Overrides: an older ws decodes Overrides as
	// map[string]string and fails the whole resolution on an object there, while
	// its json.Unmarshal ignores this unknown member. The member name is a
	// committed on-disk format downstream repositories carry; do not rename it.
	StructuredOverrides map[string]json.RawMessage `json:"structured_overrides,omitempty"`
	// LegacyCopy marks a clone file copied from <CacheRoot>/config.json.
	// Only new binaries read clone files (T0).
	LegacyCopy *diskGuardV0571LegacyCopy `json:"legacy_copy,omitempty"`
}

type diskGuardV0571AgentsConfig struct {
	Tiers        map[string]diskGuardV0571AgentTier            `json:"tiers,omitempty"`
	ModelAliases map[string]map[string]diskGuardV0571AgentTier `json:"model_aliases,omitempty"`
}

type diskGuardV0571AgentTier struct {
	Provider string `json:"provider,omitempty"`
	Backend  string `json:"backend,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

type diskGuardV0571LegacyCopy struct {
	Source   string `json:"source"`
	CopiedAt string `json:"copied_at"`
}

type diskGuardV0571Profile struct {
	Host              string   `json:"host"`
	User              string   `json:"user,omitempty"`
	Port              int      `json:"port,omitempty"`
	IdentityFile      string   `json:"identity_file,omitempty"`
	RemoteRoot        string   `json:"remote_root"`
	KeepaliveSec      int      `json:"keepalive_sec,omitempty"`
	DefaultTimeoutSec int      `json:"default_timeout_sec,omitempty"`
	RemoteBinPath     string   `json:"remote_bin_path,omitempty"`
	SyncExcludes      []string `json:"sync_excludes,omitempty"`
	OSHint            string   `json:"os_hint,omitempty"`

	// Wave 2b additive fields. Lenient reads let older daemons ignore them.
	SyncDriver        string `json:"sync_driver,omitempty"`
	SyncExternalCmd   string `json:"sync_external_cmd,omitempty"`
	SymlinkPolicy     string `json:"symlink_policy,omitempty"`
	PruneTTLHours     int    `json:"prune_ttl_hours,omitempty"`
	PruneMaxBytes     int64  `json:"prune_max_bytes,omitempty"`
	ProbeCPUPercent   int    `json:"probe_cpu_percent,omitempty"`
	ProbeCPUWindowSec int    `json:"probe_cpu_window_sec,omitempty"`

	// Wave 2d additive fields. Lenient reads let older daemons ignore them.
	ControlTransport  string            `json:"control_transport,omitempty"`
	RemoteLinks       map[string]string `json:"remote_links,omitempty"`
	RemoteEnv         map[string]string `json:"remote_env,omitempty"`
	MaxCPUCount       int               `json:"max_cpu_count,omitempty"`
	GuardProcesses    []string          `json:"guard_processes,omitempty"`
	GuardProcessGlobs []string          `json:"guard_process_globs,omitempty"`
	GuardOverrideFile string            `json:"guard_override_file,omitempty"`
	FetchExcludes     []string          `json:"fetch_excludes,omitempty"`
	FetchIncludes     []string          `json:"fetch_includes,omitempty"`

	// Shared remote Go build cache pruning (T0 additive; lenient reads ignore).
	PruneGocacheMaxBytes     int64 `json:"prune_gocache_max_bytes,omitempty"`
	PruneGocacheProtectHours int   `json:"prune_gocache_protect_hours,omitempty"`

	// Transfer compression override (T0 additive; lenient reads normalize unknown values to auto).
	// Empty is CompressionAuto.
	Compression string `json:"compression,omitempty"`

	// Remote storage watermark and job-entry free-space warning (T0 additive;
	// lenient reads ignore). Zero disables each limit.
	PruneMinFreeBytes int64 `json:"prune_min_free_bytes,omitempty"`
	WarnFreeBytes     int64 `json:"warn_free_bytes,omitempty"`

	// Idle-workspace build-cache subpath budget (T0 additive; lenient reads
	// ignore). A zero cap or an empty list disables subpath trimming.
	PruneCacheSubpaths []string `json:"prune_cache_subpaths,omitempty"`
	PruneCacheMaxBytes int64    `json:"prune_cache_max_bytes,omitempty"`
}

// diskGuardV0571PreserveConfigMembers projects the edited known fields onto the original
// object. Agent tiers are typed, so preserve future fields inside the
// agents object and beside the fields of each surviving tier leaf.
func diskGuardV0571PreserveConfigMembers(original []byte, cfg diskGuardV0571Config) ([]byte, error) {
	var members map[string]json.RawMessage
	if len(original) > 0 {
		if err := json.Unmarshal(original, &members); err != nil {
			return nil, err
		}
	}
	if members == nil {
		members = make(map[string]json.RawMessage)
	}
	known, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var edited map[string]json.RawMessage
	if err := json.Unmarshal(known, &edited); err != nil {
		return nil, err
	}
	agents, err := diskGuardV0571PreserveAgentMembers(diskGuardV0571FoldedMember(members, "agents"), edited["agents"])
	if err != nil {
		return nil, err
	}
	edited["agents"] = agents
	for key := range members {
		if diskGuardV0571JsonNameIs(key, "schema_version", "agents", "overrides", "structured_overrides", "legacy_copy") {
			delete(members, key)
		}
	}
	for key, value := range edited {
		members[key] = value
	}
	return json.MarshalIndent(members, "", "  ")
}

func diskGuardV0571PreserveAgentMembers(original, edited json.RawMessage) (json.RawMessage, error) {
	return diskGuardV0571PreserveObject(original, edited, 0)
}

func diskGuardV0571PreserveObject(original, edited json.RawMessage, depth int) (json.RawMessage, error) {
	before, after := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if len(original) > 0 {
		if err := json.Unmarshal(original, &before); err != nil {
			return nil, err
		}
	}
	if err := json.Unmarshal(edited, &after); err != nil {
		return nil, err
	}
	switch depth {
	case 0:
		for key, value := range before {
			if !diskGuardV0571JsonNameIs(key, "tiers", "model_aliases") {
				after[key] = value
			}
		}
		for key, value := range after {
			if key != "tiers" && key != "model_aliases" {
				continue
			}
			next := 2
			if key == "model_aliases" {
				next = 1
			}
			merged, err := diskGuardV0571PreserveObject(diskGuardV0571FoldedMember(before, key), value, next)
			if err != nil {
				return nil, err
			}
			after[key] = merged
		}
	case 1, 2:
		for key, value := range after {
			merged, err := diskGuardV0571PreserveObject(before[key], value, depth+1)
			if err != nil {
				return nil, err
			}
			after[key] = merged
		}
	case 3:
		for key, value := range before {
			if !diskGuardV0571JsonNameIs(key, "backend", "model", "effort", "provider") {
				after[key] = value
			}
		}
	}
	return json.Marshal(after)
}

// diskGuardV0571JsonNameIs reports whether the object member key decodes into a struct
// field named one of names. encoding/json matches member names to field
// names case-insensitively (diskGuardV0571JsonFoldName), so a differently cased spelling of
// a known field is that field, not an unknown member to keep beside the
// canonical one: kept, the next load would merge it back.
func diskGuardV0571JsonNameIs(key string, names ...string) bool {
	folded := diskGuardV0571JsonFoldName(key)
	for _, name := range names {
		if folded == diskGuardV0571JsonFoldName(name) {
			return true
		}
	}
	return false
}

// diskGuardV0571FoldedMember merges every member spelled as name. The decoder fills one
// field from each spelling in turn, without zeroing it first, and a JSON
// null leaves a struct field as it was. So an older writer that kept a
// second spelling ("Agents" beside "agents") left members in either, and
// they merge here, nested objects member by member. The exact spelling is
// applied last, so it wins a conflicting leaf. A null spelling adds nothing
// and is skipped. On a conflicting leaf this differs from the decoder,
// which takes the spelling written last in the document; the known fields
// come from the decoded diskGuardV0571Config either way.
func diskGuardV0571FoldedMember(members map[string]json.RawMessage, name string) json.RawMessage {
	var keys []string
	for key := range members {
		if key != name && diskGuardV0571JsonNameIs(key, name) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	if _, ok := members[name]; ok {
		keys = append(keys, name)
	}
	var out json.RawMessage
	for _, key := range keys {
		if string(bytes.TrimSpace(members[key])) == "null" {
			continue
		}
		out = diskGuardV0571MergeJSONMembers(out, members[key])
	}
	return out
}

// diskGuardV0571MergeJSONMembers merges over into base: two objects merge member by
// member, recursively; anything else is over.
func diskGuardV0571MergeJSONMembers(base, over json.RawMessage) json.RawMessage {
	if base == nil {
		return over
	}
	var a, b map[string]json.RawMessage
	if json.Unmarshal(base, &a) != nil || json.Unmarshal(over, &b) != nil || a == nil || b == nil {
		return over
	}
	for key, value := range b {
		a[key] = diskGuardV0571MergeJSONMembers(a[key], value)
	}
	merged, err := json.Marshal(a)
	if err != nil {
		return over
	}
	return merged
}

// diskGuardV0571JsonFoldName folds name as encoding/json's appendFoldedName does: ASCII
// letters upper-cased, other runes to the smallest rune of their simple
// fold set (so U+017F long s matches s, U+212A Kelvin sign matches k).
func diskGuardV0571JsonFoldName(name string) string {
	out := make([]byte, 0, len(name))
	for i := 0; i < len(name); {
		if c := name[i]; c < utf8.RuneSelf {
			if 'a' <= c && c <= 'z' {
				c -= 'a' - 'A'
			}
			out = append(out, c)
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(name[i:])
		for {
			r2 := unicode.SimpleFold(r)
			if r2 <= r {
				r = r2
				break
			}
			r = r2
		}
		out = utf8.AppendRune(out, r)
		i += n
	}
	return string(out)
}
