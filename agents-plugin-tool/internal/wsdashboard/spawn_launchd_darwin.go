package wsdashboard

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/childenv"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wspathenv"
)

// Relay job labels. Production relays use relayLabelPrefix plus 32 random hex
// digits; the retired direct-job shape dev.ws.dashboard.<pid>.<12 hex> is
// still swept once idle. Test-scoped labels never share the production
// prefix, so the production sweep can never see them.
const (
	relayLabelPrefix     = "dev.ws.dashboard.relay."
	relayTestLabelPrefix = "dev.ws.dashboard-test."
	// launchctlTimeout bounds every launchctl invocation.
	launchctlTimeout = 5 * time.Second
	// relayStaleSweepMax bounds the labels one sweep may inspect.
	relayStaleSweepMax = 16
	// relayStaleSweepBudget bounds one whole sweep.
	relayStaleSweepBudget = 20 * time.Second
)

var (
	relayLabelPattern     = regexp.MustCompile(`^dev\.ws\.dashboard\.relay\.[0-9a-f]{32}$`)
	relayTestLabelPattern = regexp.MustCompile(`^dev\.ws\.dashboard-test\.[a-z0-9]{1,16}\.[0-9a-f]{32}$`)
	legacyLabelPattern    = regexp.MustCompile(`^dev\.ws\.dashboard\.[0-9]{1,10}\.[0-9a-f]{12}$`)
)

func launchdDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

// launchctlRun runs one bounded launchctl command and returns its combined
// output.
func launchctlRun(ctx context.Context, launchctl string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, launchctlTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, launchctl, args...)
	cmd.Env = childenv.ScrubInheritedGoTmp(os.Environ(), false)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("launchctl %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// relayPlist renders the relay job: the canonical image runs argv directly
// (no shell), at ProcessType Interactive, once (RunAtLoad, no KeepAlive).
// launchd keeps ownership of the job's process group, whose only member is
// the relay: the daemon it starts is in its own session. env is the
// starter's inherited environment.
func relayPlist(label, program string, argv []string, dir string, env []string) []byte {
	var w bytes.Buffer
	str := func(s string) {
		w.WriteString("<string>")
		_ = xml.EscapeText(&w, []byte(s))
		w.WriteString("</string>")
	}
	w.WriteString(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>`)
	w.WriteString("<key>Label</key>")
	str(label)
	w.WriteString("<key>ProgramArguments</key><array>")
	for _, a := range append([]string{program}, argv...) {
		str(a)
	}
	w.WriteString("</array><key>EnvironmentVariables</key><dict>")
	for _, kv := range wspathenv.DarwinFallback(childenv.ScrubInheritedGoTmp(env, false)) {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" || k == wsexecidentity.ExpectedEnvironment {
			continue
		}
		w.WriteString("<key>")
		_ = xml.EscapeText(&w, []byte(k))
		w.WriteString("</key>")
		str(v)
	}
	w.WriteString("</dict><key>WorkingDirectory</key>")
	str(dir)
	w.WriteString("<key>ProcessType</key><string>Interactive</string>")
	w.WriteString("<key>AbandonProcessGroup</key><false/><key>RunAtLoad</key><true/>")
	w.WriteString("<key>StandardOutPath</key><string>/dev/null</string><key>StandardErrorPath</key>")
	str(filepath.Join(dir, "dashboard.stderr.log"))
	w.WriteString("</dict></plist>")
	return w.Bytes()
}

// launchdJobState is the top-level state of one `launchctl print` job.
type launchdJobState struct {
	state string
	pid   int // 0 when no pid line is present
	runs  int // -1 when no runs line is present
}

// parseLaunchdJob reads the job's own top-level properties (one leading
// tab). A duplicate or unparsable property makes the state ambiguous.
func parseLaunchdJob(out string) (launchdJobState, bool) {
	st := launchdJobState{runs: -1}
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "\t\t") {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimSpace(line), " = ")
		if !ok || (key != "state" && key != "pid" && key != "runs") {
			continue
		}
		if seen[key] {
			return st, false
		}
		seen[key] = true
		switch key {
		case "state":
			st.state = value
		case "pid":
			n, err := strconv.Atoi(value)
			if err != nil || n <= 1 {
				return st, false
			}
			st.pid = n
		case "runs":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return st, false
			}
			st.runs = n
		}
	}
	return st, st.state != ""
}

// relaySelfBootout boots out label only when it is a relay label and
// launchd reports this process as the job's running pid.
func relaySelfBootout(ctx context.Context, launchctl, domain, label string, pid int) error {
	if !relayLabelPattern.MatchString(label) && !relayTestLabelPattern.MatchString(label) {
		return errors.New("refusing to boot out a non-relay label")
	}
	out, err := launchctlRun(ctx, launchctl, "print", domain+"/"+label)
	if err != nil {
		return err
	}
	st, ok := parseLaunchdJob(out)
	if !ok || st.state != "running" || st.pid != pid {
		return fmt.Errorf("launchd does not report this process (pid %d) as the running job", pid)
	}
	_, err = launchctlRun(ctx, launchctl, "bootout", domain+"/"+label)
	return err
}

// sweepStaleRelayLabels boots out at most relayStaleSweepMax relay (and
// retired direct-job) labels whose job has already run and has no process.
// Running, never-run (just bootstrapped), unrelated, and ambiguous labels
// are left alone. It returns the labels it booted out.
func sweepStaleRelayLabels(ctx context.Context, launchctl, domain string) []string {
	out, err := launchctlRun(ctx, launchctl, "list")
	if err != nil {
		return nil
	}
	var candidates []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) != 3 || f[0] != "-" {
			continue
		}
		if relayLabelPattern.MatchString(f[2]) || legacyLabelPattern.MatchString(f[2]) {
			candidates = append(candidates, f[2])
		}
		if len(candidates) == relayStaleSweepMax {
			break
		}
	}
	var swept []string
	for _, label := range candidates {
		if ctx.Err() != nil {
			break
		}
		out, err := launchctlRun(ctx, launchctl, "print", domain+"/"+label)
		if err != nil {
			continue
		}
		if st, ok := parseLaunchdJob(out); !ok || st.state == "running" || st.pid != 0 || st.runs < 1 {
			continue
		}
		if _, err := launchctlRun(ctx, launchctl, "bootout", domain+"/"+label); err == nil {
			swept = append(swept, label)
		}
	}
	return swept
}
