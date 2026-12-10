package wsagent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
)

func envValues(env []string, name string, fold bool) []string {
	var out []string
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if k == name || fold && strings.EqualFold(k, name) {
			out = append(out, v)
		}
	}
	return out
}

func TestAgyLaunchArgsDefaultVsNamedSlot(t *testing.T) {
	t.Parallel()
	pre := []string{"node", "agy.js"}
	home := filepath.Join(t.TempDir(), "slot")

	def := agyLaunchArgs(pre, StartSpec{})
	if want := []string{"node", "agy.js", "acp", "--process-per-session"}; !slices.Equal(def, want) {
		t.Fatalf("default args = %v, want %v", def, want)
	}
	named := agyLaunchArgs(pre, StartSpec{AccountConfigDir: home})
	want := []string{"node", "agy.js", "acp", "--process-per-session", "--gemini-dir", filepath.Join(home, ".gemini")}
	if !slices.Equal(named, want) {
		t.Fatalf("named slot args = %v, want %v", named, want)
	}
	if pre[0] != "node" || len(pre) != 2 {
		t.Fatalf("resolver args mutated: %v", pre)
	}
	// An ephemeral launch uses its own state directory even with named auth.
	eph := agyLaunchArgs(nil, StartSpec{Ephemeral: true, AccountConfigDir: home, ephemeralStateDir: "/state"})
	if want := []string{"acp", "--gemini-dir", "/state"}; !slices.Equal(eph, want) {
		t.Fatalf("ephemeral args = %v, want %v", eph, want)
	}
}

func TestAgyEnvDefaultVsNamedSlot(t *testing.T) {
	t.Parallel()
	base := []string{"PATH=/bin", "HOME=/home/u", "USERPROFILE=/home/u", "Agy_Cli_Force_File_Token_Storage=0"}

	def := agyEnv(StartSpec{Env: base})
	if got := envValues(def, agyFileTokenStorageEnv, true); !slices.Equal(got, []string{"0"}) {
		t.Fatalf("default env must pass the inherited value untouched, got %v", got)
	}

	home := filepath.Join(t.TempDir(), "slot")
	named := agyEnv(StartSpec{Env: base, AccountConfigDir: home})
	if got := envValues(named, agyFileTokenStorageEnv, false); !slices.Equal(got, []string{"1"}) {
		t.Fatalf("named slot env %s = %v, want [1]", agyFileTokenStorageEnv, got)
	}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if got := envValues(named, name, true); !slices.Equal(got, []string{"/home/u"}) {
			t.Fatalf("hosted ACP session must keep real %s, got %v", name, got)
		}
	}

	eph := agyEnv(StartSpec{Env: base, AccountConfigDir: home, Ephemeral: true, ephemeralStateDir: t.TempDir()})
	if got := envValues(eph, agyFileTokenStorageEnv, false); !slices.Equal(got, []string{"1"}) {
		t.Fatalf("named ephemeral launch must use file token storage, got %v", got)
	}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if got := envValues(eph, name, true); !slices.Equal(got, []string{"/home/u"}) {
			t.Fatalf("ephemeral launch changed %s: %v", name, got)
		}
	}
	anonymous := agyEnv(StartSpec{Env: base, Ephemeral: true})
	if got := envValues(anonymous, agyFileTokenStorageEnv, true); !slices.Equal(got, []string{"0"}) {
		t.Fatalf("anonymous ephemeral env changed token storage: %v", got)
	}
}

func TestAgyApplySlotEnvWindowsCaseInsensitive(t *testing.T) {
	t.Parallel()
	env := []string{"Path=C:\\bin", "agy_cli_force_file_token_storage=0", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=false"}
	got := agyApplySlotEnv(env, `C:\slots\work`, true)
	if vals := envValues(got, agyFileTokenStorageEnv, true); !slices.Equal(vals, []string{"1"}) {
		t.Fatalf("folded replace left %v, want a single 1", vals)
	}
	if vals := envValues(got, "Path", false); !slices.Equal(vals, []string{`C:\bin`}) {
		t.Fatalf("unrelated variable changed: %v", vals)
	}
	// Without folding, a differently cased name is a different variable.
	got = agyApplySlotEnv(env, `/slots/work`, false)
	if vals := envValues(got, agyFileTokenStorageEnv, true); !slices.Equal(vals, []string{"0", "1"}) {
		t.Fatalf("case-sensitive replace = %v, want the foreign spelling kept plus one exact 1", vals)
	}
	if same := agyApplySlotEnv(env, "", true); !slices.Equal(same, env) {
		t.Fatalf("empty slot home changed env: %v", same)
	}
}

func TestAgyStallLogDirFollowsSlot(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	slotHome := filepath.Join(tmp, "slots", "agy", "work")
	reg := wscred.NewAccountSlotRegistry(filepath.Join(tmp, wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "work", Harness: "agy", Label: "w", ConfigDir: slotHome, Managed: true}); err != nil {
		t.Fatal(err)
	}
	wantSlot := filepath.Join(slotHome, ".gemini", "antigravity-cli", "log")
	if got := agyLogDirFor(slotHome); got != wantSlot {
		t.Fatalf("agyLogDirFor(slot) = %q, want %q", got, wantSlot)
	}
	if got := agyLogDirFor(""); got != agyDefaultLogDir() {
		t.Fatalf("agyLogDirFor(\"\") = %q, want default %q", got, agyDefaultLogDir())
	}

	r := &Runner{opts: Options{AccountSlots: reg, Log: io.Discard}}
	c := &conv{r: r}
	log := c.newAgyLog(Record{Backend: "agy", AccountSlotID: "work"})
	if log.dir != wantSlot {
		t.Fatalf("slot conversation log dir = %q, want %q", log.dir, wantSlot)
	}
	log = c.newAgyLog(Record{Backend: "agy"})
	if log.dir != agyDefaultLogDir() {
		t.Fatalf("default conversation log dir = %q, want %q", log.dir, agyDefaultLogDir())
	}
	// An unknown slot id falls back to the default dir rather than a stale path.
	log = c.newAgyLog(Record{Backend: "agy", AccountSlotID: "gone"})
	if log.dir != agyDefaultLogDir() {
		t.Fatalf("unknown slot log dir = %q, want default", log.dir)
	}
	// An explicit AgyLogDir override wins for every conversation.
	r.opts.AgyLogDir = filepath.Join(tmp, "override")
	if log = c.newAgyLog(Record{Backend: "agy", AccountSlotID: "work"}); log.dir != r.opts.AgyLogDir {
		t.Fatalf("override log dir = %q, want %q", log.dir, r.opts.AgyLogDir)
	}
}

func TestAgyLaunchArgsStripsWindowsExtendedPrefix(t *testing.T) {
	t.Parallel()
	args := agyLaunchArgs([]string{"agy"}, StartSpec{
		AccountConfigDir: `\\?\C:\Users\me\.cache\ws\dashboard\slots\agy\work`,
	})
	idx := slices.Index(args, "--gemini-dir")
	if idx < 0 || idx+1 >= len(args) {
		t.Fatalf("missing --gemini-dir in %v", args)
	}
	got := args[idx+1]
	if strings.HasPrefix(got, `\\?\`) {
		t.Fatalf("--gemini-dir kept Windows extended prefix: %q", got)
	}
	if !strings.HasPrefix(got, `C:\Users\me\`) || !strings.HasSuffix(got, ".gemini") {
		t.Fatalf("--gemini-dir = %q, want clean C:\\Users\\me\\...\\.gemini", got)
	}

	uncArgs := agyLaunchArgs(nil, StartSpec{
		AccountConfigDir: `\\?\UNC\srv\share\slots\agy\team`,
	})
	uncIdx := slices.Index(uncArgs, "--gemini-dir")
	if uncIdx < 0 || uncIdx+1 >= len(uncArgs) {
		t.Fatalf("missing --gemini-dir in %v", uncArgs)
	}
	if strings.HasPrefix(uncArgs[uncIdx+1], `\\?\`) || !strings.HasPrefix(uncArgs[uncIdx+1], `\\srv\share\`) {
		t.Fatalf("UNC --gemini-dir = %q", uncArgs[uncIdx+1])
	}
}

// agySlotFixture uses only synthetic bytes; live credential contents are never
// inspected by these tests.
func agySlotFixture(t *testing.T) (string, map[string]string) {
	t.Helper()
	home := t.TempDir()
	files := map[string]string{
		"antigravity-cli/antigravity-oauth-token":   "synthetic-slot-token",
		"antigravity-cli/brain/persist/task.md":     "persistent brain",
		"antigravity-cli/conversations/persist.pb":  "persistent conversation",
		"antigravity-cli/log/persist.log":           "persistent log",
		"antigravity-cli/conversation_summaries.db": "persistent database",
		"antigravity-cli/installation_id":           "persistent installation",
		"antigravity-cli/jetski_state.pbtxt":        "persistent state",
		"config/config.json":                        "persistent settings",
		"config/mcp_config.json":                    "persistent MCP settings",
	}
	for name, body := range files {
		path := filepath.Join(wscred.AgyGeminiDir(home), filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home, files
}

func checkAgySlotFixture(t *testing.T, home string, files map[string]string) {
	t.Helper()
	var count int
	err := filepath.WalkDir(wscred.AgyGeminiDir(home), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		count++
		rel, err := filepath.Rel(wscred.AgyGeminiDir(home), path)
		if err != nil {
			return err
		}
		want, exists := files[filepath.ToSlash(rel)]
		if !exists {
			t.Errorf("unexpected persistent slot file: %s", rel)
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if string(body) != want {
			t.Errorf("persistent fixture changed: %s", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != len(files) {
		t.Fatalf("persistent files = %d, want %d", count, len(files))
	}
}

func TestAgyEphemeralSlotAuthSeedIsolation(t *testing.T) {
	t.Parallel()
	home, files := agySlotFixture(t)
	state := t.TempDir()
	spec := StartSpec{Ephemeral: true, AccountConfigDir: home, ephemeralStateDir: state}
	if err := agySeedEphemeralSlotAuth(spec); err != nil {
		t.Fatal(err)
	}
	var copied []string
	err := filepath.WalkDir(state, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(state, path)
		if err == nil {
			copied = append(copied, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(copied, []string{"antigravity-cli/antigravity-oauth-token"}) {
		t.Fatalf("copied files = %v, want only the token", copied)
	}
	tokenPath := filepath.Join(state, "antigravity-cli", "antigravity-oauth-token")
	info, err := os.Lstat(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatal("copied token is not a regular file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("token permissions = %o", info.Mode().Perm())
	}
	body, err := os.ReadFile(tokenPath)
	if err != nil || string(body) != files["antigravity-cli/antigravity-oauth-token"] {
		t.Fatal("synthetic token not copied intact", err)
	}
	// A refresh or session write in the temporary directory cannot reach home.
	if err := os.WriteFile(tokenPath, []byte("synthetic-refreshed-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(state, "antigravity-cli", "brain", "ephemeral"), 0o700); err != nil {
		t.Fatal(err)
	}
	checkAgySlotFixture(t, home, files)
}

func TestAgyEphemeralSlotAuthSeedGuards(t *testing.T) {
	t.Parallel()
	home, files := agySlotFixture(t)
	for _, spec := range []StartSpec{
		{AccountConfigDir: home},
		{Ephemeral: true},
		{Ephemeral: true, AccountConfigDir: "  "},
	} {
		if err := agySeedEphemeralSlotAuth(spec); err != nil {
			t.Fatal(err)
		}
	}
	if err := agySeedEphemeralSlotAuth(StartSpec{Ephemeral: true, AccountConfigDir: home}); err == nil {
		t.Fatal("named ephemeral auth accepted missing state directory")
	}
	// A mistakenly reused slot directory must never truncate its token.
	if err := agySeedEphemeralSlotAuth(StartSpec{Ephemeral: true, AccountConfigDir: home, ephemeralStateDir: wscred.AgyGeminiDir(home)}); err == nil {
		t.Fatal("accepted existing destination token")
	}
	checkAgySlotFixture(t, home, files)
	// Exercise the actual backend Start path: missing named credentials fail
	// before any command is resolved or an unauthenticated session is opened.
	_, err := (AgyBackend{Command: filepath.Join(t.TempDir(), "missing-command")}).Start(context.Background(),
		StartSpec{Ephemeral: true, AccountConfigDir: t.TempDir(), ephemeralStateDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "read named account token") {
		t.Fatalf("Start error = %v, want named token failure", err)
	}
}
