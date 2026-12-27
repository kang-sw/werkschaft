package wsdashboard

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

func TestLaunchdPlistEscapesAndRunsRelayDirectly(t *testing.T) {
	env := []string{"K=v&1", "bad", wsexecidentity.ExpectedEnvironment + "=secret"}
	p := string(relayPlist("l", "/x/a&b", []string{"--c=<d>"}, "/w", env))
	for _, want := range []string{
		"<key>ProgramArguments</key><array><string>/x/a&amp;b</string><string>--c=&lt;d&gt;</string></array>",
		"<key>K</key><string>v&amp;1</string>",
		"<key>ProcessType</key><string>Interactive</string>",
		"<key>AbandonProcessGroup</key><false/>",
		"<key>RunAtLoad</key><true/>",
		"<key>StandardOutPath</key><string>/dev/null</string>",
		"<key>StandardErrorPath</key><string>" + filepath.Join("/w", "dashboard.stderr.log") + "</string>",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("plist missing %q:\n%s", want, p)
		}
	}
	for _, reject := range []string{"<key>bad</key>", "secret", "/bin/sh", "bootout", "KeepAlive"} {
		if strings.Contains(p, reject) {
			t.Errorf("plist contains %q:\n%s", reject, p)
		}
	}

	// The relay job passes this environment on to the daemon.
	for value, kept := range map[string]bool{"/tmp/ws-gotmp-0123456789ab/exec_a": false, "/tmp/user-gotmp": true} {
		p := string(relayPlist("l", "/x", nil, "/w", []string{"GOTMPDIR=" + value}))
		if strings.Contains(p, "<key>GOTMPDIR</key><string>"+value+"</string>") != kept || strings.Contains(p, "GOTMPDIR") != kept {
			t.Errorf("plist GOTMPDIR for %q: want kept=%t", value, kept)
		}
	}
}

func TestLaunchdPlistParseJobRejectsAmbiguity(t *testing.T) {
	for _, tc := range []struct {
		name, out string
		want      launchdJobState
		ok        bool
	}{
		{"running", "x = {\n\tstate = running\n\tpid = 42\n\truns = 1\n\t\tstate = waiting\n}\n", launchdJobState{"running", 42, 1}, true},
		{"idle", "x = {\n\tstate = not running\n\truns = 2\n}\n", launchdJobState{"not running", 0, 2}, true},
		{"duplicate", "x = {\n\tstate = running\n\tstate = not running\n}\n", launchdJobState{}, false},
		{"bad pid", "x = {\n\tstate = running\n\tpid = 1\n}\n", launchdJobState{}, false},
		{"no state", "x = {\n\truns = 1\n}\n", launchdJobState{}, false},
	} {
		got, ok := parseLaunchdJob(tc.out)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("%s: got %+v ok=%v", tc.name, got, ok)
		}
	}
}

// fakeLaunchctl writes a launchctl stand-in that serves `list` and `print`
// from fixture files under dir and logs every invocation.
func fakeLaunchctl(t *testing.T, list string, prints map[string]string) (bin, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "argv.log")
	if err := os.WriteFile(filepath.Join(dir, "list"), []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	for label, out := range prints {
		if err := os.WriteFile(filepath.Join(dir, "print."+label), []byte(out), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := `#!/bin/sh
echo "$*" >> '` + log + `'
case "$1" in
list) cat '` + dir + `/list' ;;
print) f='` + dir + `/print.'"${2##*/}"; [ -f "$f" ] || exit 113; cat "$f" ;;
bootout) exit 0 ;;
*) exit 2 ;;
esac
`
	bin = filepath.Join(dir, "launchctl")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

func fakeLaunchctlBootouts(t *testing.T, log string) []string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if target, ok := strings.CutPrefix(line, "bootout "); ok {
			out = append(out, target)
		}
	}
	return out
}

func TestLaunchdPlistStaleSweepBootsOutOnlyIdleRelayLabels(t *testing.T) {
	const (
		idle    = relayLabelPrefix + "0123456789abcdef0123456789abcdef"
		legacy  = "dev.ws.dashboard.4242.0123456789ab"
		running = relayLabelPrefix + "11111111111111111111111111111111"
		fresh   = relayLabelPrefix + "22222222222222222222222222222222"
		vague   = relayLabelPrefix + "33333333333333333333333333333333"
		testJob = relayTestLabelPrefix + "scope.44444444444444444444444444444444"
		foreign = "com.example.agent"
	)
	idlePrint := "x = {\n\tstate = not running\n\truns = 1\n}\n"
	list := "PID\tStatus\tLabel\n" +
		"-\t0\t" + idle + "\n" +
		"-\t0\t" + legacy + "\n" +
		"77\t0\t" + running + "\n" +
		"-\t0\t" + fresh + "\n" +
		"-\t0\t" + vague + "\n" +
		"-\t0\t" + testJob + "\n" +
		"-\t0\t" + foreign + "\n" +
		"-\t0\t" + relayLabelPrefix + "BAD\n"
	bin, log := fakeLaunchctl(t, list, map[string]string{
		idle:    idlePrint,
		legacy:  idlePrint,
		running: "x = {\n\tstate = running\n\tpid = 77\n\truns = 1\n}\n",
		fresh:   "x = {\n\tstate = not running\n\truns = 0\n}\n",
		vague:   "x = {\n\tstate = not running\n\tstate = running\n\truns = 1\n}\n",
		testJob: idlePrint,
		foreign: idlePrint,
	})
	swept := sweepStaleRelayLabels(context.Background(), bin, "gui/501")
	want := []string{idle, legacy}
	if !slices.Equal(swept, want) {
		t.Fatalf("swept %v, want %v", swept, want)
	}
	if got := fakeLaunchctlBootouts(t, log); !slices.Equal(got, []string{"gui/501/" + idle, "gui/501/" + legacy}) {
		t.Fatalf("bootouts %v", got)
	}
}

func TestLaunchdPlistSelfBootoutRequiresOwnRunningPID(t *testing.T) {
	const label = relayLabelPrefix + "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		name, label, print string
		pid                int
		boot               bool
	}{
		{"own", label, "x = {\n\tstate = running\n\tpid = 4242\n}\n", 4242, true},
		{"other pid", label, "x = {\n\tstate = running\n\tpid = 4243\n}\n", 4242, false},
		{"not running", label, "x = {\n\tstate = not running\n}\n", 4242, false},
		{"foreign label", "com.example.agent", "x = {\n\tstate = running\n\tpid = 4242\n}\n", 4242, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, log := fakeLaunchctl(t, "", map[string]string{tc.label: tc.print})
			err := relaySelfBootout(context.Background(), bin, "gui/501", tc.label, tc.pid)
			if (err == nil) != tc.boot {
				t.Fatalf("err=%v want boot=%v", err, tc.boot)
			}
			var boots []string
			if _, statErr := os.Stat(log); statErr == nil {
				boots = fakeLaunchctlBootouts(t, log)
			}
			if tc.boot != (len(boots) == 1 && boots[0] == "gui/501/"+tc.label) || (!tc.boot && len(boots) != 0) {
				t.Fatalf("bootouts %v", boots)
			}
		})
	}
}

func TestSpawnEnvironmentLaunchctlDropsInheritedGoTmp(t *testing.T) {
	const user = "/tmp/user-gotmp"
	bin := filepath.Join(t.TempDir(), "launchctl")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s' \"${GOTMPDIR-}\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for inherited, want := range map[string]string{"/tmp/ws-gotmp-0123456789ab/exec_a": "", user: user} {
		t.Setenv("GOTMPDIR", inherited)
		got, err := launchctlRun(context.Background(), bin)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("launchctl GOTMPDIR = %q, want %q", got, want)
		}
	}
}
