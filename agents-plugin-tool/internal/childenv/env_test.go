package childenv

import (
	"os"
	"slices"
	"testing"
)

func TestScrubInheritedGoTmpValues(t *testing.T) {
	for _, tc := range []struct {
		name, value   string
		unix, windows bool // dropped under that platform's rules
	}{
		{"job directory", "/tmp/ws-gotmp-0123456789ab/exec_a", true, true},
		{"bare root", "/tmp/ws-gotmp-0123456789ab", true, true},
		{"foreign hash and temp", "/var/other/ws-gotmp-fedcba987654/exec_b", true, true},
		{"trailing separator", "/tmp/ws-gotmp-0123456789ab/exec_a/", true, true},
		{"unclean", "/tmp//ws-gotmp-0123456789ab/./exec_a", true, true},
		{"legacy job directory", "/c/dashboard/exec-exits/gotmp/exec_a", true, true},
		{"legacy bare root", "/c/dashboard/exec-exits/gotmp", true, true},
		{"windows separators", `C:\Temp\ws-gotmp-0123456789ab\exec_a`, false, true},
		{"windows bare root", `C:\Temp\ws-gotmp-0123456789ab`, false, true},
		{"windows trailing separator", `C:\Temp\ws-gotmp-0123456789ab\`, false, true},
		{"windows mixed separators", `C:\Temp/ws-gotmp-0123456789ab\exec_a`, false, true},
		{"windows legacy", `C:\ws\dashboard\exec-exits\gotmp\exec_a`, false, true},
		{"value case", "C:/Temp/WS-GoTmp-0123456789AB/exec_a", false, true},
		{"legacy value case", "C:/ws/Exec-Exits/GoTmp", false, true},

		{"empty", "", false, false},
		{"filesystem root", "/", false, false},
		{"user directory", "/tmp/custom-gotmp", false, false},
		{"user gotmp", "/home/u/gotmp", false, false},
		{"windows user directory", `D:\go\tmp`, false, false},
		{"short hash", "/tmp/ws-gotmp-0123456789a/exec_a", false, false},
		{"long hash", "/tmp/ws-gotmp-0123456789abc/exec_a", false, false},
		{"non-hex hash", "/tmp/ws-gotmp-0123456789ag/exec_a", false, false},
		{"prefixed root", "/tmp/my-ws-gotmp-0123456789ab/exec_a", false, false},
		{"below a job directory", "/tmp/ws-gotmp-0123456789ab/exec_a/mine", false, false},
		{"cleans out of the root", "/tmp/ws-gotmp-0123456789ab/../mine", false, false},
		{"legacy sibling", "/c/exec-exits/scripts/exec_a", false, false},
		{"legacy prefix sibling", "/c/exec-exits-old/gotmp/exec_a", false, false},
		{"legacy suffix sibling", "/c/my-exec-exits/gotmp", false, false},
		{"legacy reversed", "/c/gotmp/exec-exits/exec_a", false, false},
		{"below a legacy job directory", "/c/exec-exits/gotmp/exec_a/mine", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for windows, dropped := range map[bool]bool{false: tc.unix, true: tc.windows} {
				env := []string{"A=1", "GOTMPDIR=" + tc.value, "B=2"}
				want := slices.Clone(env)
				if dropped {
					want = []string{"A=1", "B=2"}
				}
				if got := ScrubInheritedGoTmp(env, windows); !slices.Equal(got, want) {
					t.Errorf("windows=%t: got %q, want %q", windows, got, want)
				}
			}
		})
	}
}

func TestScrubInheritedGoTmpEntries(t *testing.T) {
	const job = "/tmp/ws-gotmp-0123456789ab/exec_a"
	for _, tc := range []struct {
		name      string
		windows   bool
		env, want []string
	}{
		{"unix key case", false, []string{"gotmpdir=" + job}, []string{"gotmpdir=" + job}},
		{"windows key case", true, []string{"GoTmpDir=" + job, "K=v"}, []string{"K=v"}},
		{"other key", true, []string{"TMPDIR=" + job, "GOTMPDIR2=" + job}, []string{"TMPDIR=" + job, "GOTMPDIR2=" + job}},
		{"only the job duplicate", false, []string{"GOTMPDIR=/mine", "GOTMPDIR=" + job}, []string{"GOTMPDIR=/mine"}},
		{"hidden drive and malformed entries", true, []string{`=C:=C:\work`, "bad", "GOTMPDIR"}, []string{`=C:=C:\work`, "bad", "GOTMPDIR"}},
		{"daemon lifetime is kept", true, []string{"WS_MCP_DAEMON_JOB_LIFETIME=1", "GOTMPDIR=" + job}, []string{"WS_MCP_DAEMON_JOB_LIFETIME=1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.env)
			if got := ScrubInheritedGoTmp(tc.env, tc.windows); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if !slices.Equal(tc.env, before) {
				t.Errorf("input changed to %q", tc.env)
			}
		})
	}
	// os/exec inherits the process environment again for a nil Env.
	for _, env := range [][]string{nil, {"GOTMPDIR=" + job}} {
		if got := ScrubInheritedGoTmp(env, false); got == nil || len(got) != 0 {
			t.Errorf("scrubbed %q = %#v, want empty and not nil", env, got)
		}
	}
}

// Scrub also filters explicit job environments, so it must keep the job's own
// directory.
func TestScrubKeepsExplicitJobGoTmp(t *testing.T) {
	env := []string{"GOTMPDIR=/tmp/ws-gotmp-0123456789ab/exec_a", "WS_MCP_DAEMON_JOB_LIFETIME=1"}
	for _, windows := range []bool{false, true} {
		if got := Scrub(env, windows); !slices.Equal(got, env[:1]) {
			t.Errorf("windows=%t: got %q", windows, got)
		}
	}
}

func TestUnsetInheritedGoTmp(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		dropped     bool
	}{
		{"job directory", "/tmp/ws-gotmp-0123456789ab/exec_a", true},
		{"legacy root", "/c/exec-exits/gotmp", true},
		{"user directory", "/tmp/custom-gotmp", false},
		{"empty", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(goTmpKey, tc.value)
			got, dropped := UnsetInheritedGoTmp()
			if dropped != tc.dropped || (dropped && got != tc.value) {
				t.Errorf("UnsetInheritedGoTmp() = %q, %t", got, dropped)
			}
			if value, set := os.LookupEnv(goTmpKey); set == tc.dropped || (set && value != tc.value) {
				t.Errorf("environment after = %q, set %t", value, set)
			}
		})
	}
	t.Run("unset", func(t *testing.T) {
		t.Setenv(goTmpKey, "")
		if err := os.Unsetenv(goTmpKey); err != nil {
			t.Fatal(err)
		}
		if got, dropped := UnsetInheritedGoTmp(); dropped {
			t.Errorf("dropped %q", got)
		}
	})
}
