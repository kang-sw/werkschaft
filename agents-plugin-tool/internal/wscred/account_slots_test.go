package wscred

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestAccountSlotRegistryCRUDAndT0Preservation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, AccountSlotsFileName)
	slotA := filepath.Join(dir, "codex-a")
	slotB := filepath.Join(dir, "codex-b")

	reg := NewAccountSlotRegistry(path)
	t.Cleanup(reg.Close)

	// Implicit default slot always exists and starts active.
	slots := reg.Slots("codex")
	if len(slots) != 1 || slots[0].ID != DefaultAccountSlotID || !slots[0].Implicit || !slots[0].Active {
		t.Fatalf("initial slots: %+v", slots)
	}
	if active := reg.ActiveSlot("codex"); active.ID != DefaultAccountSlotID || active.ConfigDir != "" {
		t.Fatalf("initial active: %+v", active)
	}

	// Add two codex slots.
	addedA, err := reg.AddSlot(AccountSlot{ID: "work", Harness: "codex", Label: "Work", ConfigDir: slotA, Managed: true})
	if err != nil || addedA.ID != "work" || addedA.ConfigDir != slotA {
		t.Fatalf("add work: %+v %v", addedA, err)
	}
	if _, err := reg.AddSlot(AccountSlot{ID: "work", Harness: "codex", ConfigDir: slotA}); !errors.Is(err, ErrAccountSlotExists) {
		t.Fatalf("duplicate add should fail with ErrAccountSlotExists: %v", err)
	}
	if _, err := reg.AddSlot(AccountSlot{ID: "personal", Harness: "codex", Label: "Personal", ConfigDir: slotB}); err != nil {
		t.Fatalf("add personal: %v", err)
	}
	if !slices.Contains(RegisteredSlotDirs(), slotA) || !slices.Contains(RegisteredSlotDirs(), slotB) {
		t.Fatalf("RegisteredSlotDirs missing added slots: %v", RegisteredSlotDirs())
	}

	// Switch active to work, then back to implicit default, then to personal.
	if err := reg.SetActive("codex", "work"); err != nil {
		t.Fatalf("set active work: %v", err)
	}
	if got := reg.ActiveSlot("codex"); got.ID != "work" || got.ConfigDir != slotA {
		t.Fatalf("active after switch: %+v", got)
	}
	if err := reg.SetActive("codex", DefaultAccountSlotID); err != nil {
		t.Fatalf("set active default: %v", err)
	}
	if got := reg.ActiveSlot("codex"); got.ID != DefaultAccountSlotID || got.ConfigDir != "" {
		t.Fatalf("active after default switch: %+v", got)
	}
	if err := reg.SetActive("codex", "personal"); err != nil {
		t.Fatalf("set active personal: %v", err)
	}
	if err := reg.SetActive("codex", "missing"); !errors.Is(err, ErrAccountSlotNotFound) {
		t.Fatalf("set active missing: %v", err)
	}

	// Inject an unknown top-level field (simulating a newer daemon T0 write) and
	// verify reloading + mutating preserves it.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	top["future_feature"] = json.RawMessage(`{"enabled":true}`)
	patched, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, patched, 0o600); err != nil {
		t.Fatal(err)
	}

	reg2 := NewAccountSlotRegistry(path)
	t.Cleanup(reg2.Close)
	if got := reg2.ActiveSlot("codex"); got.ID != "personal" {
		t.Fatalf("reloaded active: %+v", got)
	}
	if err := reg2.UpdateSlotLabel("codex", "work", "Work Team"); err != nil {
		t.Fatalf("update label: %v", err)
	}
	raw2, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var top2 map[string]json.RawMessage
	if err := json.Unmarshal(raw2, &top2); err != nil {
		t.Fatal(err)
	}
	if string(top2["future_feature"]) == "" {
		t.Fatalf("T0 unknown field dropped: %s", raw2)
	}

	// Removing active slot falls back to default; removing default is refused.
	if err := reg2.RemoveSlot("codex", DefaultAccountSlotID); !errors.Is(err, ErrDefaultSlotImmutable) {
		t.Fatalf("remove default: %v", err)
	}
	if err := reg2.RemoveSlot("codex", "personal"); err != nil {
		t.Fatalf("remove personal: %v", err)
	}
	if got := reg2.ActiveSlot("codex"); got.ID != DefaultAccountSlotID {
		t.Fatalf("active after removing active slot: %+v", got)
	}

	// Close blocks subsequent writes and unregisters deny dirs.
	reg.Close()
	reg2.Close()
	if err := reg2.SetActive("codex", "work"); !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("write after close: %v", err)
	}
	if slices.Contains(RegisteredSlotDirs(), slotA) {
		t.Fatalf("RegisteredSlotDirs leaked after close: %v", RegisteredSlotDirs())
	}
}

func TestResolveHarnessHomePrecedenceD10(t *testing.T) {
	userHome := filepath.Join(t.TempDir(), "user-home")
	explicitHome := filepath.Join(t.TempDir(), "explicit-home")
	envDir := filepath.Join(t.TempDir(), "env-codex")
	slotDir := filepath.Join(t.TempDir(), "slot-codex")

	env := func(k string) string {
		if k == "CODEX_HOME" {
			return envDir
		}
		if k == "CLAUDE_CONFIG_DIR" {
			return filepath.Join(envDir, "claude")
		}
		return ""
	}
	userHomeFn := func() (string, error) { return userHome, nil }

	// 1. SlotConfigDir wins over everything (including ExplicitHome and env).
	if got := ResolveHarnessHome(HarnessHomeOptions{
		Harness: "codex", ExplicitHome: explicitHome, SlotConfigDir: slotDir, Getenv: env, UserHomeDir: userHomeFn,
	}); got != slotDir {
		t.Fatalf("slot config dir precedence: got %q want %q", got, slotDir)
	}

	// 2. ExplicitHome suppresses inherited CODEX_HOME / CLAUDE_CONFIG_DIR (075fa3ff).
	if got := ResolveHarnessHome(HarnessHomeOptions{
		Harness: "codex", ExplicitHome: explicitHome, Getenv: env, UserHomeDir: userHomeFn,
	}); got != filepath.Join(explicitHome, ".codex") {
		t.Fatalf("explicit home must suppress env: got %q", got)
	}
	if got := ResolveHarnessHome(HarnessHomeOptions{
		Harness: "claude", ExplicitHome: explicitHome, Getenv: env, UserHomeDir: userHomeFn,
	}); got != filepath.Join(explicitHome, ".claude") {
		t.Fatalf("explicit home claude must suppress env: got %q", got)
	}

	// 3. Without ExplicitHome or SlotConfigDir, inherited env wins over UserHomeDir.
	if got := ResolveHarnessHome(HarnessHomeOptions{
		Harness: "codex", Getenv: env, UserHomeDir: userHomeFn,
	}); got != envDir {
		t.Fatalf("env precedence: got %q want %q", got, envDir)
	}

	// 4. Without env, default home is UserHomeDir/.codex.
	if got := ResolveHarnessHome(HarnessHomeOptions{
		Harness: "codex", Getenv: func(string) string { return "" }, UserHomeDir: userHomeFn,
	}); got != filepath.Join(userHome, ".codex") {
		t.Fatalf("default home fallback: got %q", got)
	}
}

func TestCreateManagedSlotDirPermissions(t *testing.T) {
	cacheHome := t.TempDir()
	canonCache, err := filepath.EvalSymlinks(cacheHome)
	if err != nil {
		canonCache = cacheHome
	}
	dir, err := CreateManagedSlotDir(cacheHome, "codex", "slot-1")
	if err != nil {
		t.Fatalf("CreateManagedSlotDir: %v", err)
	}
	want := filepath.Join(canonCache, "dashboard", "slots", "codex", "slot-1")
	if dir != want {
		t.Fatalf("got %q want %q", dir, want)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("stat slot dir: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("slot dir perms: got %o want 0700", info.Mode().Perm())
	}
	if _, err := CreateManagedSlotDir(cacheHome, "codex", DefaultAccountSlotID); !errors.Is(err, ErrInvalidAccountSlot) {
		t.Fatalf("default id must be refused: %v", err)
	}
	if _, err := CreateManagedSlotDir(cacheHome, "codex", "../escape"); !errors.Is(err, ErrInvalidAccountSlot) {
		t.Fatalf("traversal id must be refused: %v", err)
	}
}

func TestAccountSlotLabelRuneBounds(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, AccountSlotsFileName)
	slotA := filepath.Join(dir, "codex-a")
	slotB := filepath.Join(dir, "codex-b")

	reg := NewAccountSlotRegistry(path)
	t.Cleanup(reg.Close)

	label80 := strings.Repeat("가", 80) // 240 UTF-8 bytes, 80 runes
	label81 := strings.Repeat("가", 81)

	added, err := reg.AddSlot(AccountSlot{
		ID:        "work",
		Harness:   "codex",
		Label:     "  " + label80 + "  ",
		ConfigDir: slotA,
	})
	if err != nil {
		t.Fatalf("AddSlot with 80 runes failed: %v", err)
	}
	if added.Label != label80 {
		t.Fatalf("AddSlot did not trim label: got %q", added.Label)
	}

	if _, err := reg.AddSlot(AccountSlot{
		ID:        "too-long",
		Harness:   "codex",
		Label:     label81,
		ConfigDir: slotB,
	}); !errors.Is(err, ErrInvalidAccountSlot) {
		t.Fatalf("AddSlot 81 runes = %v, want ErrInvalidAccountSlot", err)
	}

	if err := reg.UpdateSlotLabel("codex", "work", "  "+label80+"\t"); err != nil {
		t.Fatalf("UpdateSlotLabel 80 runes failed: %v", err)
	}
	if got, ok := reg.ResolveSlot("codex", "work"); !ok || got.Label != label80 {
		t.Fatalf("ResolveSlot after 80-rune rename: ok=%v got=%+v", ok, got)
	}
	if err := reg.UpdateSlotLabel("codex", "work", label81); !errors.Is(err, ErrInvalidAccountSlot) {
		t.Fatalf("UpdateSlotLabel 81 runes = %v, want ErrInvalidAccountSlot", err)
	}
	if err := reg.UpdateSlotLabel("codex", "work", "   "); !errors.Is(err, ErrInvalidAccountSlot) {
		t.Fatalf("UpdateSlotLabel blank = %v, want ErrInvalidAccountSlot", err)
	}
	if err := reg.UpdateSlotLabel("codex", DefaultAccountSlotID, "Renamed Default"); !errors.Is(err, ErrDefaultSlotImmutable) {
		t.Fatalf("UpdateSlotLabel default = %v, want ErrDefaultSlotImmutable", err)
	}
	if err := reg.UpdateSlotLabel("codex", "missing", "Valid"); !errors.Is(err, ErrAccountSlotNotFound) {
		t.Fatalf("UpdateSlotLabel missing = %v, want ErrAccountSlotNotFound", err)
	}
}

func TestStripWindowsExtendedPrefixAndAgyPaths(t *testing.T) {
	// Exact 247 vs 248 character boundary for drive paths (rest len 247 strips, 248 keeps).
	drive247 := `C:\` + strings.Repeat("a", 244)
	drive248 := `C:\` + strings.Repeat("a", 245)
	if len(drive247) != 247 || len(drive248) != 248 {
		t.Fatalf("unexpected drive boundary lengths: %d, %d", len(drive247), len(drive248))
	}
	// Exact 247 vs 248 character boundary for UNC paths (stripped len 247 strips, 248 keeps).
	uncTail247 := `s\h\` + strings.Repeat("b", 241) // `\\` + tail => 247
	uncTail248 := `s\h\` + strings.Repeat("b", 242) // `\\` + tail => 248
	if len(`\\`+uncTail247) != 247 || len(`\\`+uncTail248) != 248 {
		t.Fatalf("unexpected UNC boundary lengths: %d, %d", len(`\\`+uncTail247), len(`\\`+uncTail248))
	}
	longPath := `\\?\C:\` + strings.Repeat("a", 250)
	longUNC := `\\?\UNC\server\share\` + strings.Repeat("b", 240)
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{`slots/agy/work`, `slots/agy/work`},
		{`.\slots\agy\work`, `.\slots\agy\work`},
		{`..\slots\agy\work`, `..\slots\agy\work`},
		{`\\?\UNC\`, `\\?\UNC\`},
		{`\\?\` + drive247, drive247},
		{`\\?\` + drive248, `\\?\` + drive248},
		{`\\?\UNC\` + uncTail247, `\\` + uncTail247},
		{`\\?\UNC\` + uncTail248, `\\?\UNC\` + uncTail248},
		{`\\?\C:\Users\me\.cache\ws\slots\agy\work`, `C:\Users\me\.cache\ws\slots\agy\work`},
		{`\\?\d:\Workspace\slot`, `d:\Workspace\slot`},
		{`\\?\UNC\fileserver\share\slots\agy\work`, `\\fileserver\share\slots\agy\work`},
		{`\\?\unc\fileserver\share\dir`, `\\fileserver\share\dir`},
		{longPath, longPath},
		{longUNC, longUNC},
		{`/home/user/.cache/ws/slots/agy/work`, `/home/user/.cache/ws/slots/agy/work`},
		{`C:\Users\me\slots\agy\work`, `C:\Users\me\slots\agy\work`},
		{`\\?\Volume{1234}\foo`, `\\?\Volume{1234}\foo`},
		{`  \\?\C:\Users\me\slot  `, `C:\Users\me\slot`},
	}
	for _, tc := range cases {
		if got := StripWindowsExtendedPrefix(tc.in); got != tc.want {
			t.Errorf("StripWindowsExtendedPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// AgyGeminiDir and AgySlotLoginSpec strip the Windows extended-length prefix.
	geminiDir := AgyGeminiDir(`\\?\C:\Users\me\slots\agy\work`)
	if strings.HasPrefix(geminiDir, `\\?\`) || !strings.HasSuffix(geminiDir, ".gemini") {
		t.Fatalf("AgyGeminiDir did not strip prefix cleanly: %q", geminiDir)
	}
	args, _ := AgySlotLoginSpec(`\\?\C:\Users\me\slots\agy\work`)
	if len(args) < 3 || args[1] != "--gemini-dir" || strings.HasPrefix(args[2], `\\?\`) {
		t.Fatalf("AgySlotLoginSpec args = %v", args)
	}

	// Existing account-slots.json entries carrying \\?\ are normalized on load.
	p := filepath.Join(t.TempDir(), AccountSlotsFileName)
	raw := `{"schema_version":1,"slots":[{"id":"legacy","harness":"agy","label":"Legacy","config_dir":"\\\\?\\C:\\Users\\me\\slots\\agy\\legacy"}]}`
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := NewAccountSlotRegistry(p)
	defer reg.Close()
	slot, ok := reg.ResolveSlot("agy", "legacy")
	if !ok {
		t.Fatal("expected legacy slot to resolve")
	}
	if slot.ConfigDir != `C:\Users\me\slots\agy\legacy` {
		t.Fatalf("loaded legacy ConfigDir = %q, want %q", slot.ConfigDir, `C:\Users\me\slots\agy\legacy`)
	}
}

func TestAccountSlotRegistryActiveRevisionsT0(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, AccountSlotsFileName)
	slotA := filepath.Join(dir, "codex-a")
	slotB := filepath.Join(dir, "codex-b")

	reg := NewAccountSlotRegistry(path)
	t.Cleanup(reg.Close)

	if id, rev := reg.ActiveSlotState("codex"); id != DefaultAccountSlotID || rev != 0 {
		t.Fatalf("initial ActiveSlotState = (%q, %d), want (default, 0)", id, rev)
	}
	if _, err := reg.AddSlot(AccountSlot{ID: "slot-a", Harness: "codex", ConfigDir: slotA}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddSlot(AccountSlot{ID: "slot-b", Harness: "codex", ConfigDir: slotB}); err != nil {
		t.Fatal(err)
	}
	// Adding slots does not change active revision.
	if id, rev := reg.ActiveSlotState("codex"); id != DefaultAccountSlotID || rev != 0 {
		t.Fatalf("after AddSlot ActiveSlotState = (%q, %d), want (default, 0)", id, rev)
	}

	rev1, pub1, err := reg.SetActiveWithRevision("codex", "slot-a")
	if err != nil || !pub1 || rev1 != 1 {
		t.Fatalf("SetActiveWithRevision(slot-a) = (%d, %v, %v), want (1, true, nil)", rev1, pub1, err)
	}
	rev2, pub2, err := reg.SetActiveWithRevision("codex", DefaultAccountSlotID)
	if err != nil || !pub2 || rev2 != 2 {
		t.Fatalf("SetActiveWithRevision(default) = (%d, %v, %v), want (2, true, nil)", rev2, pub2, err)
	}
	rev3, pub3, err := reg.SetActiveWithRevision("codex", "slot-b")
	if err != nil || !pub3 || rev3 != 3 {
		t.Fatalf("SetActiveWithRevision(slot-b) = (%d, %v, %v), want (3, true, nil)", rev3, pub3, err)
	}
	// Removing an inactive slot keeps active revision at 3.
	if err := reg.RemoveSlot("codex", "slot-a"); err != nil {
		t.Fatal(err)
	}
	if id, rev := reg.ActiveSlotState("codex"); id != "slot-b" || rev != 3 {
		t.Fatalf("after removing inactive slot = (%q, %d), want (slot-b, 3)", id, rev)
	}
	// Removing the active slot falls back to default and increments revision to 4.
	if err := reg.RemoveSlot("codex", "slot-b"); err != nil {
		t.Fatal(err)
	}
	if id, rev := reg.ActiveSlotState("codex"); id != DefaultAccountSlotID || rev != 4 {
		t.Fatalf("after removing active slot = (%q, %d), want (default, 4)", id, rev)
	}

	// Simulate an older binary rewriting account-slots.json via schema_version/active/slots + extra:
	// active_revisions and active_rev_slots live in extra on the older binary and survive rewrite (T0).
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var oldTop map[string]json.RawMessage
	if err := json.Unmarshal(raw, &oldTop); err != nil {
		t.Fatal(err)
	}
	if string(oldTop["schema_version"]) != "1" {
		t.Fatalf("schema_version = %s, want 1", oldTop["schema_version"])
	}
	if len(oldTop["active_revisions"]) == 0 || len(oldTop["active_rev_slots"]) == 0 {
		t.Fatalf("missing active_revisions/active_rev_slots in persisted doc: %s", raw)
	}
	// Old binary mutates slots while keeping unknown top-level keys (extra).
	oldTop["slots"] = json.RawMessage(`[{"id":"slot-c","harness":"codex","label":"C","config_dir":` + mustJSONString(t, slotA) + `}]`)
	rewritten, err := json.MarshalIndent(oldTop, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, rewritten, 0o600); err != nil {
		t.Fatal(err)
	}

	reg2 := NewAccountSlotRegistry(path)
	t.Cleanup(reg2.Close)
	if id, rev := reg2.ActiveSlotState("codex"); id != DefaultAccountSlotID || rev != 4 {
		t.Fatalf("reloaded after old-binary rewrite = (%q, %d), want (default, 4)", id, rev)
	}
	rev5, pub5, err := reg2.SetActiveWithRevision("codex", "slot-c")
	if err != nil || !pub5 || rev5 != 5 {
		t.Fatalf("SetActiveWithRevision after reload = (%d, %v, %v), want (5, true, nil)", rev5, pub5, err)
	}
}

func TestAccountSlotRegistryDowngradeActiveProvenance(t *testing.T) {
	// Simulates a legacy 53ce28f95 daemon mutating account-slots.json active
	// (both SetActive and RemoveSlot active fallback) while preserving unknown
	// top-level keys active_revisions and active_rev_slots verbatim.
	legacyRewrite := func(t *testing.T, path string, mutate func(active map[string]string, slots *[]AccountSlot)) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var top map[string]json.RawMessage
		if err := json.Unmarshal(raw, &top); err != nil {
			t.Fatal(err)
		}
		var active map[string]string
		if err := json.Unmarshal(top["active"], &active); err != nil {
			t.Fatal(err)
		}
		if active == nil {
			active = map[string]string{}
		}
		var slots []AccountSlot
		if err := json.Unmarshal(top["slots"], &slots); err != nil {
			t.Fatal(err)
		}
		mutate(active, &slots)
		top["active"], _ = json.Marshal(active)
		top["slots"], _ = json.Marshal(slots)
		out, err := json.MarshalIndent(top, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("legacy_SetActive_advances_revision_on_reupgrade", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, AccountSlotsFileName)
		reg := NewAccountSlotRegistry(path)
		t.Cleanup(reg.Close)
		_, _ = reg.AddSlot(AccountSlot{ID: "slot-a", Harness: "codex", ConfigDir: filepath.Join(dir, "a")})
		_, _ = reg.AddSlot(AccountSlot{ID: "slot-b", Harness: "codex", ConfigDir: filepath.Join(dir, "b")})
		rev1, pub, err := reg.SetActiveWithRevision("codex", "slot-a")
		if err != nil || !pub || rev1 != 1 {
			t.Fatalf("SetActiveWithRevision = (%d, %v, %v)", rev1, pub, err)
		}
		// Legacy binary changes active["codex"] from slot-a to slot-b without touching active_revisions/active_rev_slots.
		legacyRewrite(t, path, func(active map[string]string, _ *[]AccountSlot) {
			active["codex"] = "slot-b"
		})
		reg2 := NewAccountSlotRegistry(path)
		t.Cleanup(reg2.Close)
		if err := reg2.Load(); err != nil {
			t.Fatal(err)
		}
		id, rev := reg2.ActiveSlotState("codex")
		if id != "slot-b" || rev != 2 {
			t.Fatalf("re-upgraded ActiveSlotState = (%q, %d), want (slot-b, 2)", id, rev)
		}
		// Next new-binary switch advances cleanly past the reconciled revision.
		rev3, pub3, err := reg2.SetActiveWithRevision("codex", "slot-a")
		if err != nil || !pub3 || rev3 != 3 {
			t.Fatalf("post-upgrade SetActiveWithRevision = (%d, %v, %v), want (3, true, nil)", rev3, pub3, err)
		}
	})

	t.Run("legacy_RemoveSlot_active_fallback_advances_revision_on_reupgrade", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, AccountSlotsFileName)
		reg := NewAccountSlotRegistry(path)
		t.Cleanup(reg.Close)
		_, _ = reg.AddSlot(AccountSlot{ID: "slot-a", Harness: "codex", ConfigDir: filepath.Join(dir, "a")})
		rev1, pub, err := reg.SetActiveWithRevision("codex", "slot-a")
		if err != nil || !pub || rev1 != 1 {
			t.Fatalf("SetActiveWithRevision = (%d, %v, %v)", rev1, pub, err)
		}
		// Legacy RemoveSlot deletes slot-a and removes active["codex"] without bumping active_revisions.
		legacyRewrite(t, path, func(active map[string]string, slots *[]AccountSlot) {
			delete(active, "codex")
			*slots = nil
		})
		reg2 := NewAccountSlotRegistry(path)
		t.Cleanup(reg2.Close)
		if err := reg2.Load(); err != nil {
			t.Fatal(err)
		}
		id, rev := reg2.ActiveSlotState("codex")
		if id != DefaultAccountSlotID || rev != 2 {
			t.Fatalf("re-upgraded ActiveSlotState after legacy RemoveSlot = (%q, %d), want (default, 2)", id, rev)
		}
	})
}

func TestAccountSlotRegistryActiveSlotStateMemoryOnlyAfterLoadFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, AccountSlotsFileName)
	if err := os.WriteFile(path, []byte("{corrupt-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := NewAccountSlotRegistry(path)
	t.Cleanup(reg.Close)
	if err := reg.Load(); err == nil {
		t.Fatal("expected Load error on corrupt account-slots.json")
	}
	opsAfterStartup := reg.ioOps.Load()
	if opsAfterStartup == 0 {
		t.Fatal("expected startup Load to record disk I/O")
	}
	// Replace the file on disk with valid JSON so any stray stat/read in
	// ActiveSlotState would both increment ioOps and observe the new file.
	validDoc := `{"schema_version":1,"active":{"codex":"slot-a"},"active_revisions":{"codex":7},"active_rev_slots":{"codex":"slot-a"},"slots":[{"id":"slot-a","harness":"codex","label":"A","config_dir":` + mustJSONString(t, filepath.Join(dir, "a")) + `}]}`
	if err := os.WriteFile(path, []byte(validDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		id, rev := reg.ActiveSlotState("codex")
		if id != DefaultAccountSlotID || rev != 0 {
			t.Fatalf("hot ActiveSlotState[%d] = (%q, %d), want memory-only fallback (default, 0)", i, id, rev)
		}
	}
	if got := reg.ioOps.Load(); got != opsAfterStartup {
		t.Fatalf("ActiveSlotState performed %d disk ops after failed startup Load, want 0", got-opsAfterStartup)
	}
	// Explicit recovery via Load() still retries and loads the repaired file.
	if err := reg.Load(); err != nil {
		t.Fatalf("explicit recovery Load: %v", err)
	}
	opsAfterRecovery := reg.ioOps.Load()
	if id, rev := reg.ActiveSlotState("codex"); id != "slot-a" || rev != 7 {
		t.Fatalf("ActiveSlotState after recovery = (%q, %d), want (slot-a, 7)", id, rev)
	}
	if got := reg.ioOps.Load(); got != opsAfterRecovery {
		t.Fatalf("ActiveSlotState performed disk ops after successful Load: %d", got-opsAfterRecovery)
	}
}

func mustJSONString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
