package wsagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeDiscardSessionID(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"session-123", "thread_abc-9"} {
		if !validDiscardSessionID(id) {
			t.Errorf("validDiscardSessionID(%q) = false", id)
		}
	}
	for _, id := range []string{"", ".", "..", "../escape", `..\escape`, "a/b", `a\b`, "/absolute", `C:\absolute`, "a..b", " padded", "padded ", "nul\x00", "line\nfeed", "control\x1f", "delete\x7f", "a*b", "a?b", "a<b", "a>b", "a|b", `a"b`} {
		if validDiscardSessionID(id) {
			t.Errorf("validDiscardSessionID(%q) = true", id)
		}
	}
}

func TestNativeDiscardBackendsExactArtifactsAndSiblings(t *testing.T) {
	t.Parallel()
	const sessionID = "session-123"

	tests := []struct {
		name        string
		backend     nativeSessionDiscarder
		harness     string
		populate    func(t *testing.T, slot, sessionID string)
		assertGone  func(t *testing.T, slot, sessionID string)
		assertKeep  func(t *testing.T, slot, sessionID string)
		assertExact func(t *testing.T, slot, sessionID string)
	}{
		{
			name:    "agy",
			backend: AgyBackend{},
			harness: BackendAgy,
			populate: func(t *testing.T, slot, id string) {
				t.Helper()
				gemini := filepath.Join(slot, ".gemini")
				writeDiscardFile(t, filepath.Join(gemini, "antigravity-cli", "conversations", id+".db"))
				writeDiscardFile(t, filepath.Join(gemini, "antigravity-cli", "conversations", id+".db-wal"))
				writeDiscardFile(t, filepath.Join(gemini, "antigravity-cli", "conversations", id+".db-shm"))
				writeDiscardFile(t, filepath.Join(gemini, "antigravity-cli", "conversations", id+"-sibling.db"))
				writeDiscardFile(t, filepath.Join(gemini, "antigravity-cli", "conversations", "other.db"))
				writeDiscardFile(t, filepath.Join(gemini, "antigravity-cli", "conversations", "other.db-wal"))
				writeDiscardFile(t, filepath.Join(gemini, "antigravity-cli", "conversations", "other.db-shm"))
				writeDiscardFile(t, filepath.Join(gemini, "antigravity-cli", "brain", id, "trace.json"))
				writeDiscardFile(t, filepath.Join(gemini, "antigravity-cli", "brain", id+"-sibling", "trace.json"))
				writeDiscardFile(t, filepath.Join(gemini, "brain", id, "trace.json"))
				writeDiscardFile(t, filepath.Join(gemini, "brain", id+"-sibling", "trace.json"))
			},
			assertGone: func(t *testing.T, slot, id string) {
				t.Helper()
				gemini := filepath.Join(slot, ".gemini")
				assertDiscardMissing(t, filepath.Join(gemini, "antigravity-cli", "conversations", id+".db"))
				assertDiscardMissing(t, filepath.Join(gemini, "antigravity-cli", "conversations", id+".db-wal"))
				assertDiscardMissing(t, filepath.Join(gemini, "antigravity-cli", "conversations", id+".db-shm"))
				assertDiscardMissing(t, filepath.Join(gemini, "antigravity-cli", "brain", id))
				assertDiscardMissing(t, filepath.Join(gemini, "brain", id))
			},
			assertKeep: func(t *testing.T, slot, id string) {
				t.Helper()
				for _, path := range []string{
					filepath.Join(slot, ".gemini", "antigravity-cli", "conversations", id+"-sibling.db"),
					filepath.Join(slot, ".gemini", "antigravity-cli", "conversations", "other.db"),
					filepath.Join(slot, ".gemini", "antigravity-cli", "conversations", "other.db-wal"),
					filepath.Join(slot, ".gemini", "antigravity-cli", "conversations", "other.db-shm"),
					filepath.Join(slot, ".gemini", "antigravity-cli", "brain", id+"-sibling"),
					filepath.Join(slot, ".gemini", "brain", id+"-sibling"),
				} {
					assertDiscardPresent(t, path)
				}
			},
			assertExact: func(t *testing.T, slot, id string) {
				for _, suffix := range []string{".db", ".db-wal", ".db-shm"} {
					assertDiscardPresent(t, filepath.Join(slot, ".gemini", "antigravity-cli", "conversations", id+suffix))
				}
				assertDiscardPresent(t, filepath.Join(slot, ".gemini", "antigravity-cli", "brain", id))
				assertDiscardPresent(t, filepath.Join(slot, ".gemini", "brain", id))
			},
		},
		{
			name:    "claude",
			backend: ClaudeBackend{},
			harness: BackendClaude,
			populate: func(t *testing.T, slot, id string) {
				t.Helper()
				writeDiscardFile(t, filepath.Join(slot, "projects", "repo", id+".jsonl"))
				writeDiscardFile(t, filepath.Join(slot, "projects", "repo", id, "subagent.jsonl"))
				writeDiscardFile(t, filepath.Join(slot, "projects", "repo", id, "tool-results", "result.json"))
				writeDiscardFile(t, filepath.Join(slot, "projects", "repo", id+"-sibling.jsonl"))
				writeDiscardFile(t, filepath.Join(slot, "projects", "repo", "other.jsonl"))
				writeDiscardFile(t, filepath.Join(slot, "projects", "repo", id+"-sibling", "trace.jsonl"))
				writeDiscardFile(t, filepath.Join(slot, "file-history", id, "part-1"))
				writeDiscardFile(t, filepath.Join(slot, "file-history", id+"-sibling", "part-1"))
				writeDiscardFile(t, filepath.Join(slot, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"do-not-delete"}}`))
				writeDiscardFile(t, filepath.Join(slot, "settings.json"))
			},
			assertGone: func(t *testing.T, slot, id string) {
				t.Helper()
				for _, path := range []string{
					filepath.Join(slot, "projects", "repo", id+".jsonl"),
					filepath.Join(slot, "projects", "repo", id),
					filepath.Join(slot, "file-history", id),
				} {
					assertDiscardMissing(t, path)
				}
			},
			assertKeep: func(t *testing.T, slot, id string) {
				t.Helper()
				for _, path := range []string{
					filepath.Join(slot, "projects", "repo", id+"-sibling.jsonl"),
					filepath.Join(slot, "projects", "repo", "other.jsonl"),
					filepath.Join(slot, "projects", "repo", id+"-sibling"),
					filepath.Join(slot, "file-history", id+"-sibling"),
					filepath.Join(slot, ".credentials.json"),
					filepath.Join(slot, "settings.json"),
				} {
					assertDiscardPresent(t, path)
				}
			},
			assertExact: func(t *testing.T, slot, id string) {
				assertDiscardPresent(t, filepath.Join(slot, "projects", "repo", id+".jsonl"))
				assertDiscardPresent(t, filepath.Join(slot, "projects", "repo", id))
				assertDiscardPresent(t, filepath.Join(slot, "file-history", id))
			},
		},
		{
			name:    "codex",
			backend: CodexBackend{},
			harness: BackendCodex,
			populate: func(t *testing.T, slot, id string) {
				t.Helper()
				writeDiscardFile(t, filepath.Join(slot, "sessions", "2026", "01", id+".jsonl"))
				writeDiscardFile(t, filepath.Join(slot, "sessions", "2026", "02", "rollout-"+id+".jsonl"))
				writeDiscardFile(t, filepath.Join(slot, "sessions", "2026", "02", "rollout-foo-"+id+"-extra.jsonl"))
				writeDiscardFile(t, filepath.Join(slot, "sessions", "2026", "03", id+"-sibling.jsonl"))
				writeDiscardFile(t, filepath.Join(slot, "sessions", "2026", "04", "rollout-other.jsonl"))
				writeDiscardFile(t, filepath.Join(slot, "auth.json"), []byte(`{"tokens":{"access_token":"do-not-delete"}}`))
				writeDiscardFile(t, filepath.Join(slot, "config.toml"))
				writeDiscardFile(t, filepath.Join(slot, "state_5.sqlite"))
			},
			assertGone: func(t *testing.T, slot, id string) {
				t.Helper()
				assertDiscardMissing(t, filepath.Join(slot, "sessions", "2026", "01", id+".jsonl"))
				assertDiscardMissing(t, filepath.Join(slot, "sessions", "2026", "02", "rollout-"+id+".jsonl"))
			},
			assertKeep: func(t *testing.T, slot, id string) {
				t.Helper()
				for _, path := range []string{
					filepath.Join(slot, "sessions", "2026", "03", id+"-sibling.jsonl"),
					filepath.Join(slot, "sessions", "2026", "04", "rollout-other.jsonl"),
					filepath.Join(slot, "sessions", "2026", "02", "rollout-foo-"+id+"-extra.jsonl"),
					filepath.Join(slot, "auth.json"),
					filepath.Join(slot, "config.toml"),
					filepath.Join(slot, "state_5.sqlite"),
				} {
					assertDiscardPresent(t, path)
				}
			},
			assertExact: func(t *testing.T, slot, id string) {
				assertDiscardPresent(t, filepath.Join(slot, "sessions", "2026", "01", id+".jsonl"))
				assertDiscardPresent(t, filepath.Join(slot, "sessions", "2026", "02", "rollout-"+id+".jsonl"))
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			slotA := filepath.Join(root, tc.harness, "slot-a")
			slotB := filepath.Join(root, tc.harness, "slot-b")
			tc.populate(t, slotA, sessionID)
			tc.populate(t, slotB, sessionID)
			outside := filepath.Join(t.TempDir(), "outside")
			tc.populate(t, outside, sessionID)

			spec := DiscardSpec{
				SessionID:             sessionID,
				AccountSlotID:         "slot-a",
				SlotConfigDir:         slotA,
				ManagedSlotsRoot:      root,
				SearchAllManagedSlots: false,
			}
			if err := tc.backend.DiscardNativeSession(context.Background(), spec); err != nil {
				t.Fatalf("selected-slot discard: %v", err)
			}
			tc.assertGone(t, slotA, sessionID)
			tc.assertKeep(t, slotA, sessionID)
			tc.assertKeep(t, slotB, sessionID)
			tc.assertExact(t, slotB, sessionID)
			tc.assertKeep(t, outside, sessionID)

			spec.SearchAllManagedSlots = true
			if err := tc.backend.DiscardNativeSession(context.Background(), spec); err != nil {
				t.Fatalf("all-slot discard: %v", err)
			}
			tc.assertGone(t, slotB, sessionID)
			tc.assertKeep(t, outside, sessionID)
		})
	}
}

func TestNativeDiscardBackendsCapabilityThroughRunner(t *testing.T) {
	t.Parallel()
	r := &Runner{opts: Options{Backends: map[string]BackendRegistration{
		BackendAgy:    {Backend: AgyBackend{}},
		BackendClaude: {Backend: ClaudeBackend{}},
		BackendCodex:  {Backend: CodexBackend{}},
		BackendPiRPC:  {Backend: PiRPCBackend{}},
		BackendWerk:   {Backend: WerkBackend{}},
	}}}
	for _, backend := range []string{BackendAgy, BackendClaude, BackendCodex} {
		if r.nativeDiscarder(backend) == nil {
			t.Errorf("Runner.nativeDiscarder(%q) = nil", backend)
		}
	}
	for _, backend := range []string{BackendPi, BackendPiRPC, BackendWerk} {
		if r.nativeDiscarder(backend) != nil {
			t.Errorf("Runner.nativeDiscarder(%q) unexpectedly implements capability", backend)
		}
	}
}

func TestNativeDiscardBackendsRejectTraversalAndUnmanagedTargets(t *testing.T) {
	t.Parallel()
	backends := []struct {
		name    string
		backend nativeSessionDiscarder
		harness string
		file    func(string, string) string
	}{
		{"agy", AgyBackend{}, BackendAgy, func(slot, id string) string {
			return filepath.Join(slot, ".gemini", "antigravity-cli", "conversations", id+".db")
		}},
		{"claude", ClaudeBackend{}, BackendClaude, func(slot, id string) string {
			return filepath.Join(slot, "projects", "repo", id+".jsonl")
		}},
		{"codex", CodexBackend{}, BackendCodex, func(slot, id string) string {
			return filepath.Join(slot, "sessions", "2026", id+".jsonl")
		}},
	}
	for _, tc := range backends {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			slot := filepath.Join(root, tc.harness, "slot-a")
			outside := t.TempDir()
			path := tc.file(slot, "session-123")
			for _, id := range []string{"../escape", `..\escape`, "a/b", ".", ".."} {
				writeDiscardFile(t, path)
				if err := tc.backend.DiscardNativeSession(context.Background(), DiscardSpec{
					SessionID: id, SlotConfigDir: slot, ManagedSlotsRoot: root,
				}); err == nil {
					t.Errorf("invalid session ID %q was accepted", id)
				}
				assertDiscardPresent(t, path)
			}
			writeDiscardFile(t, path)
			if err := tc.backend.DiscardNativeSession(context.Background(), DiscardSpec{
				SessionID: "", SlotConfigDir: slot, ManagedSlotsRoot: root,
			}); err != nil {
				t.Fatalf("empty session ID no-op: %v", err)
			}
			assertDiscardPresent(t, path)

			outsidePath := tc.file(outside, "session-123")
			writeDiscardFile(t, outsidePath)
			if err := tc.backend.DiscardNativeSession(context.Background(), DiscardSpec{
				SessionID: "session-123", SlotConfigDir: outside, ManagedSlotsRoot: root,
			}); err != nil {
				t.Fatalf("unmanaged slot should be ignored: %v", err)
			}
			assertDiscardPresent(t, outsidePath)
		})
	}
}

func TestNativeDiscardBackendsCancellationAndIdempotence(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		backend nativeSessionDiscarder
		harness string
		file    func(string, string) string
	}{
		{"agy", AgyBackend{}, BackendAgy, func(slot, id string) string {
			return filepath.Join(slot, ".gemini", "antigravity-cli", "conversations", id+".db")
		}},
		{"claude", ClaudeBackend{}, BackendClaude, func(slot, id string) string {
			return filepath.Join(slot, "projects", "repo", id+".jsonl")
		}},
		{"codex", CodexBackend{}, BackendCodex, func(slot, id string) string {
			return filepath.Join(slot, "sessions", "2026", id+".jsonl")
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			slot := filepath.Join(root, tc.harness, "slot-a")
			path := tc.file(slot, "session-123")
			writeDiscardFile(t, path)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := tc.backend.DiscardNativeSession(ctx, DiscardSpec{
				SessionID: "session-123", SlotConfigDir: slot, ManagedSlotsRoot: root,
			}); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled discard error = %v, want context.Canceled", err)
			}
			assertDiscardPresent(t, path)

			if err := tc.backend.DiscardNativeSession(context.Background(), DiscardSpec{
				SessionID: "session-123", SlotConfigDir: slot, ManagedSlotsRoot: root,
			}); err != nil {
				t.Fatalf("first discard: %v", err)
			}
			if err := tc.backend.DiscardNativeSession(context.Background(), DiscardSpec{
				SessionID: "session-123", SlotConfigDir: slot, ManagedSlotsRoot: root,
			}); err != nil {
				t.Fatalf("missing discard should be idempotent: %v", err)
			}
		})
	}
}

func TestNativeDiscardBackendsSymlinkContainment(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		backend  nativeSessionDiscarder
		harness  string
		makeFile func(string, string) string
	}{
		{"agy", AgyBackend{}, BackendAgy, func(slot, id string) string {
			return filepath.Join(slot, ".gemini", "antigravity-cli", "conversations", id+".db")
		}},
		{"claude", ClaudeBackend{}, BackendClaude, func(slot, id string) string {
			return filepath.Join(slot, "projects", "repo", id+".jsonl")
		}},
		{"codex", CodexBackend{}, BackendCodex, func(slot, id string) string {
			return filepath.Join(slot, "sessions", "2026", id+".jsonl")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			slot := filepath.Join(root, tc.harness, "slot-a")
			external := t.TempDir()
			externalFile := filepath.Join(external, "session-123.jsonl")
			writeDiscardFile(t, externalFile)
			link := tc.makeFile(slot, "session-123")
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(externalFile, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			if err := tc.backend.DiscardNativeSession(context.Background(), DiscardSpec{
				SessionID: "session-123", SlotConfigDir: slot, ManagedSlotsRoot: root,
			}); err != nil {
				t.Fatalf("symlink-file discard: %v", err)
			}
			assertDiscardPresent(t, externalFile)

			outsideSlot := filepath.Join(external, "slot")
			outsideFile := tc.makeFile(outsideSlot, "session-123")
			writeDiscardFile(t, outsideFile)
			slotLink := filepath.Join(root, tc.harness, "slot-link")
			if err := os.Symlink(outsideSlot, slotLink); err != nil {
				t.Skipf("directory symlinks unavailable: %v", err)
			}
			if err := tc.backend.DiscardNativeSession(context.Background(), DiscardSpec{
				SessionID: "session-123", SlotConfigDir: slotLink, ManagedSlotsRoot: root,
			}); err != nil {
				t.Fatalf("slot ancestor symlink should be skipped: %v", err)
			}
			assertDiscardPresent(t, outsideFile)

			if tc.harness == BackendAgy {
				// Both the AGY brain directory and an intermediate conversations
				// directory may be linked outside the managed slot; neither link
				// may turn cleanup into an external deletion.
				externalBrain := filepath.Join(external, "brain", "session-123")
				writeDiscardFile(t, filepath.Join(externalBrain, "trace.json"))
				brainLink := filepath.Join(slot, ".gemini", "brain", "session-123")
				if err := os.MkdirAll(filepath.Dir(brainLink), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(externalBrain, brainLink); err != nil {
					t.Skipf("brain symlinks unavailable: %v", err)
				}
				if err := tc.backend.DiscardNativeSession(context.Background(), DiscardSpec{
					SessionID: "session-123", SlotConfigDir: slot, ManagedSlotsRoot: root,
				}); err != nil {
					t.Fatalf("AGY brain symlink discard: %v", err)
				}
				assertDiscardPresent(t, filepath.Join(externalBrain, "trace.json"))

				externalConversations := filepath.Join(external, "conversations")
				externalConversation := filepath.Join(externalConversations, "session-123.db")
				writeDiscardFile(t, externalConversation)
				conversations := filepath.Join(slot, ".gemini", "antigravity-cli", "conversations")
				if err := os.RemoveAll(conversations); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(externalConversations, conversations); err != nil {
					t.Skipf("intermediate symlinks unavailable: %v", err)
				}
				if err := tc.backend.DiscardNativeSession(context.Background(), DiscardSpec{
					SessionID: "session-123", SlotConfigDir: slot, ManagedSlotsRoot: root,
				}); err != nil {
					t.Fatalf("AGY intermediate symlink discard: %v", err)
				}
				assertDiscardPresent(t, externalConversation)
			}

			// A symlinked harness directory is excluded from all-slot scans.
			linkedRoot := t.TempDir()
			externalHarness := t.TempDir()
			externalHarnessFile := tc.makeFile(filepath.Join(externalHarness, "slot-a"), "session-123")
			writeDiscardFile(t, externalHarnessFile)
			if err := os.Symlink(externalHarness, filepath.Join(linkedRoot, tc.harness)); err != nil {
				t.Skipf("harness symlinks unavailable: %v", err)
			}
			if err := tc.backend.DiscardNativeSession(context.Background(), DiscardSpec{
				SessionID: "session-123", AccountSlotID: "slot-a", ManagedSlotsRoot: linkedRoot,
				SearchAllManagedSlots: true,
			}); err != nil {
				t.Fatalf("harness symlink discard: %v", err)
			}
			assertDiscardPresent(t, externalHarnessFile)
		})
	}
}

func TestNativeDiscardCopyHelpersRemainCopyOnly(t *testing.T) {
	t.Parallel()
	t.Run("claude", func(t *testing.T) {
		src, dst := t.TempDir(), t.TempDir()
		id := "session-123"
		srcFile := filepath.Join(src, "projects", "repo", id+".jsonl")
		writeDiscardFile(t, srcFile, []byte("claude transcript"))
		if err := copyClaudeTranscript(src, dst, id); err != nil {
			t.Fatal(err)
		}
		assertDiscardPresent(t, srcFile)
		assertDiscardPresent(t, filepath.Join(dst, "projects", "repo", id+".jsonl"))
	})
	t.Run("codex", func(t *testing.T) {
		src, dst := t.TempDir(), t.TempDir()
		id := "session-123"
		srcFile := filepath.Join(src, "sessions", "2026", "rollout-"+id+".jsonl")
		writeDiscardFile(t, srcFile, []byte("codex transcript"))
		if err := copyCodexRollout(src, dst, id); err != nil {
			t.Fatal(err)
		}
		assertDiscardPresent(t, srcFile)
		assertDiscardPresent(t, filepath.Join(dst, "sessions", "2026", "rollout-"+id+".jsonl"))
	})
}

func writeDiscardFile(t *testing.T, path string, contents ...[]byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	data := []byte("fixture")
	if len(contents) != 0 {
		data = contents[0]
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertDiscardPresent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("expected %q to remain: %v", path, err)
	}
}

func assertDiscardMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %q to be removed, err=%v", path, err)
	}
}
