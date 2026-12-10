package wsdashboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
)

func TestAgyBackgroundUsageAndFallback(t *testing.T) {
	payload := validAgyFixtureJSON("2026-11-19T17:00:00Z", "2026-11-26T12:00:00Z")
	for _, tc := range []struct {
		name, first, final string
		calls              int
		hold               bool
	}{
		{"success", "", "cat <<'EOF'\n" + payload + "\nEOF", 1, false},
		{"sign in", "", "echo 'Error: Please sign in to view account usage. Launch the CLI without arguments to sign in.' >&2; exit 1", 1, true},
		{"legacy success", "unknown command", "cat <<'EOF'\n" + payload + "\nEOF", 2, false},
		{"legacy auth", "unknown flag", "echo 'Authentication required. Please visit the URL' >&2; exit 1", 2, true},
		{"auth with unknown", "", "echo 'unknown command: authentication required' >&2; exit 1", 1, false},
		{"generic error", "", "echo 'network failed' >&2; exit 1", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `[ "$SSH_CONNECTION" = 1 ] && [ "$SSH_TTY" = 1 ] && [ "$AGY_CLI_DISABLE_AUTO_UPDATE" = true ] && [ -z "$WS_MCP_HARNESS" ] || exit 9
if [ "$1" = usage ]; then
 [ "$2" = --json ] && [ "$#" = 2 ] || exit 9
`
			if tc.first != "" {
				body += "echo '" + tc.first + " usage' >&2; exit 1\n"
			} else {
				body += tc.final + "\nexit 0\n"
			}
			body += "fi\n"
			body += `[ "$*" = "-p /usage --output-format json --print-timeout 20s" ] || exit 9
` + tc.final
			s, count, _ := fakeAgyEnv(t, body)
			t.Setenv("WS_MCP_HARNESS", "agy")
			s.refreshAgy()
			s.probes.Wait()
			if got := fakeAgyCallCount(count); got != tc.calls {
				t.Fatalf("calls=%d want %d", got, tc.calls)
			}
			if s.agyAuthHold != tc.hold {
				t.Fatalf("hold=%v want %v; status=%s", s.agyAuthHold, tc.hold, s.agyStatus)
			}
			if tc.hold && s.agyStatus != agyStatusSignInRequired {
				t.Fatal(s.agyStatus)
			}
			if strings.Contains(tc.name, "success") && len(s.agyGroups) != 2 {
				t.Fatalf("groups=%+v", s.agyGroups)
			}
			s.refreshAgy()
			s.probes.Wait()
			if fakeAgyCallCount(count) != tc.calls {
				t.Fatal("unexpected retry")
			}
		})
	}
}

func TestAgyNamedMissingTokenAndReverify(t *testing.T) {
	s, count, _ := fakeAgyEnv(t, "cat <<'EOF'\n"+validAgyFixtureJSON("2026-11-19T17:00:00Z", "2026-11-26T12:00:00Z")+"\nEOF")
	dirs := wireAgySlots(t, s, "work")
	token := filepath.Join(wscred.AgyCLIDir(dirs["work"]), "antigravity-oauth-token")
	if err := os.Remove(token); err != nil {
		t.Fatal(err)
	}
	s.refreshAgy()
	s.probes.Wait()
	if fakeAgyCallCount(count) != 0 || !s.agyAuthHold || s.agyStatus != agyStatusSignInRequired {
		t.Fatal("missing token did not hold without spawn")
	}
	if err := os.WriteFile(token, []byte(`{"token":"fixture"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !s.clearAgyAuthHoldAndReverify() {
		t.Fatal("reverify refused")
	}
	s.probes.Wait()
	if fakeAgyCallCount(count) != 1 || s.agyAuthHold || len(s.agyGroups) != 2 {
		t.Fatal("reverify failed")
	}
}

func TestAgyExplicitAuthRetainsInteractiveCommand(t *testing.T) {
	s := newTestPlanUsageStore(t.TempDir(), t.TempDir(), func(string) string { return "" })
	s.resolveAgy = func() (string, []string, error) { return "agy", []string{"prefix"}, nil }
	s.agyEnv = []string{"OTHER=kept"}
	_, args, env, err := s.harnessAuthProviders()[0].resolveCmd(wscred.SlotLoginModeBrowser)
	if err != nil || strings.Join(args, " ") != "prefix -p /usage --output-format json" {
		t.Fatalf("args=%v err=%v", args, err)
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "SSH_") {
			t.Fatal(env)
		}
	}
}
