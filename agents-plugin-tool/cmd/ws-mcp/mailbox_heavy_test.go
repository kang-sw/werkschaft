//go:build heavy

package main

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestMailboxWaitRequiresSessionKey(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	cmd := exec.Command(bin, "mailbox", "wait", "--timeout", "1s")
	cmd.Env = mailboxTestEnv(t)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("mailbox wait without --session-key unexpectedly succeeded: %s", out)
	}
	if !strings.Contains(string(out), "--session-key is required") {
		t.Fatalf("mailbox wait error = %q, want a --session-key is required message", out)
	}
}

func TestMailboxWaitReturnsImmediatelyOnUnreadReplyMail(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)

	const sessionKey = "amber-tide-fox"
	seedReplyMail(t, env, sessionKey, "run ticket X")

	// A successful exit (rather than the timeout exit code) that reports the
	// pre-seeded mail proves the level-triggered return; the CLI timeout is
	// the global wait budget so a regression fails as a timeout exit.
	waitTimeout := time.Until(wstestutil.WaitDeadline(t)).Round(time.Millisecond)
	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", waitTimeout.String())
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mailbox wait failed (want an immediate level-triggered return for already-unread mail): %v\n%s", err, out)
	}
	text := string(out)
	if !strings.Contains(text, "unread 1") || !strings.Contains(text, "run ticket X") {
		t.Fatalf("mailbox wait output = %q, want it to report the pre-seeded mail", text)
	}
}

func TestMailboxWaitTimesOutCleanlyWithDistinguishableExitCode(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", "amber-tide-fox", "--timeout", "1s")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("mailbox wait on an empty queue exited without an ExitError: err=%v out=%s", err, out)
	}
	if exitErr.ExitCode() != mailboxWaitExitTimeout {
		t.Fatalf("mailbox wait exit code = %d, want %d (timeout)", exitErr.ExitCode(), mailboxWaitExitTimeout)
	}
	if !strings.Contains(string(out), "timeout") {
		t.Fatalf("mailbox wait timeout output = %q, want it to mention the timeout", out)
	}
}

func TestMailboxWaitJSONFormat(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)

	const sessionKey = "amber-tide-fox"
	seedReplyMail(t, env, sessionKey, "hello")

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "10s", "--format", "json")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mailbox wait --format json failed: %v\n%s", err, out)
	}
	var got struct {
		TimedOut bool                 `json:"timed_out"`
		Unread   int                  `json:"unread"`
		Reply    []wsmailbox.Envelope `json:"reply"`
		Named    []wsmailbox.Envelope `json:"named"`
	}
	if uerr := json.Unmarshal(bytes.TrimSpace(out), &got); uerr != nil {
		t.Fatalf("invalid mailbox wait JSON: %v\n%s", uerr, out)
	}
	if got.TimedOut || got.Unread != 1 || len(got.Reply) != 1 || got.Reply[0].Content != "hello" {
		t.Fatalf("mailbox wait JSON = %#v", got)
	}
}

// TestMailboxWaitListeningMarkerLifecycle exercises the discoverable armed-
// wait marker end to end: written while the CLI blocks on an empty queue,
// then cleared once it exits at the timeout deadline (Phase 1's own
// verification bullet: "written while armed and cleared on exit").
func TestMailboxWaitListeningMarkerLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)
	t.Setenv("WS_CACHE_HOME", cacheHomeFromEnv(t, env))

	const sessionKey = "amber-tide-fox"
	armed := func() bool {
		_, ok, err := wsmailbox.ReadListeningMarker(sessionKey)
		if err != nil {
			t.Fatalf("ReadListeningMarker: %v", err)
		}
		return ok
	}

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "3s")
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		t.Fatalf("start mailbox wait: %v", err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})

	wstestutil.Wait(t, "mailbox wait listening marker written", func() (bool, string) {
		return armed(), "listening marker absent"
	})

	waitErr := cmd.Wait()
	exitErr, ok := waitErr.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != mailboxWaitExitTimeout {
		t.Fatalf("mailbox wait ended unexpectedly (want timeout exit %d): err=%v", mailboxWaitExitTimeout, waitErr)
	}

	if armed() {
		t.Fatalf("listening marker still present after mailbox wait exited")
	}
}

// TestMailboxWaitSlugEndToEndThroughCLI exercises the --slug flag through the
// actual CLI binary (flag parsing -> WaitTarget -> owner-gated named-inbox
// peek), not just internal/wsmailbox's function-level tests: a flag-name
// typo or field-mapping bug in mailbox.go's CLI layer would otherwise go
// undetected (round-1 test review finding).
func TestMailboxWaitSlugEndToEndThroughCLI(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)

	const sessionKey = "amber-tide-fox"
	seedNamedInbox(t, env, "alice", sessionKey, "run ticket X")

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--slug", "alice@machine", "--timeout", "10s")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mailbox wait --slug failed: %v\n%s", err, out)
	}
	text := string(out)
	if !strings.Contains(text, "unread 1") || !strings.Contains(text, "run ticket X") {
		t.Fatalf("mailbox wait --slug output = %q, want it to report the named-inbox mail", text)
	}
}

// TestMailboxWaitWarnsWhenSlugIsNotOwned covers the round-1 correctness
// finding that an unreachable --slug (no presence yet, or owned by a
// different session_key) must not degrade to a silent reply-id-only wait:
// the CLI emits a one-time stderr diagnostic before it ever blocks.
func TestMailboxWaitWarnsWhenSlugIsNotOwned(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)

	seedNamedInbox(t, env, "alice", "someone-else-key", "not for you")

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", "amber-tide-fox", "--slug", "alice@machine", "--timeout", "1s")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if _, ok := err.(*exec.ExitError); !ok {
		t.Fatalf("mailbox wait with an unowned --slug did not time out as expected: err=%v out=%s", err, out)
	}
	if !strings.Contains(string(out), "not currently owned") {
		t.Fatalf("mailbox wait output = %q, want a stderr warning that the named inbox is not owned by this session", out)
	}
}

// TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival is the one CLI-level
// test that exercises the actual select/goroutine/polling wiring in
// mailbox.go against a real subprocess: start on an empty queue, deposit
// mail while it is genuinely blocked, and confirm it exits promptly with the
// mail rather than only at the timeout deadline. The unit-level equivalent
// (TestWaitBlocksThenReturnsOnArrivalDuringSleep) proves the same control
// flow with a fake clock; this proves the CLI wiring around it end to end
// (round-1 test review finding: the "arrival mid-block" case had no
// subprocess coverage).
func TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)
	t.Setenv("WS_CACHE_HOME", cacheHomeFromEnv(t, env))

	const sessionKey = "amber-tide-fox"
	// The CLI timeout is the global wait budget: a successful exit reporting
	// the mail proves it noticed the arrival rather than timing out.
	waitTimeout := time.Until(wstestutil.WaitDeadline(t)).Round(time.Millisecond)
	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", waitTimeout.String())
	cmd.Env = env
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Start(); err != nil {
		t.Fatalf("start mailbox wait: %v", err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})

	// The CLI writes its listening marker immediately before entering the
	// wait on the still-empty queue, so depositing mail after observing the
	// marker exercises "arrives while armed" rather than the pre-seeded
	// level-triggered path already covered elsewhere.
	wstestutil.Wait(t, "mailbox wait listening marker written", func() (bool, string) {
		_, ok, err := wsmailbox.ReadListeningMarker(sessionKey)
		if err != nil {
			return false, err.Error()
		}
		return ok, "listening marker absent"
	})
	seedReplyMail(t, env, sessionKey, "arrived mid-block")

	if waitErr := cmd.Wait(); waitErr != nil {
		t.Fatalf("mailbox wait failed (want a return on mail deposited mid-block, well before its %s timeout): %v\n%s", waitTimeout, waitErr, stdout.String())
	}
	text := stdout.String()
	if !strings.Contains(text, "unread 1") || !strings.Contains(text, "arrived mid-block") {
		t.Fatalf("mailbox wait output = %q, want it to report the mail deposited while blocked", text)
	}
}

// TestMailboxWaitRejectsNegativeTimeout covers the round-1 correctness
// finding that a negative --timeout was silently accepted as "block
// forever" instead of being rejected.
func TestMailboxWaitRejectsNegativeTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", "amber-tide-fox", "--timeout", "-5s")
	cmd.Env = mailboxTestEnv(t)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("mailbox wait with a negative --timeout unexpectedly succeeded: %s", out)
	}
	if !strings.Contains(string(out), "--timeout must be >= 0") {
		t.Fatalf("mailbox wait error = %q, want a --timeout must be >= 0 message", out)
	}
}

// TestMailboxWaitFailsWithGenericErrorExitCodeOnInvalidSessionKey drives the
// CLI's exit-code-1 "genuine error" path (round-1 test review finding: this
// had no coverage anywhere in the diff), using the same invalid session_key
// input the round-1 correctness fix now rejects at the marker-write step.
func TestMailboxWaitFailsWithGenericErrorExitCodeOnInvalidSessionKey(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", "../../escaped/pwned", "--timeout", "1s")
	cmd.Env = mailboxTestEnv(t)
	out, err := cmd.CombinedOutput()
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("mailbox wait with an invalid session_key exited without an ExitError: err=%v out=%s", err, out)
	}
	if exitErr.ExitCode() != 1 {
		t.Fatalf("mailbox wait exit code = %d, want 1 (generic error)", exitErr.ExitCode())
	}
	if !strings.Contains(string(out), "invalid session_key") {
		t.Fatalf("mailbox wait error output = %q, want it to mention the invalid session_key", out)
	}
}

// TestMailboxWaitRearmReminderOnMailExit asserts Phase 1 of 260917: when the
// wait returns because mail arrived, the text output appends a runnable re-arm
// command (its own binary + the wait-scoping flags it received) and the
// plain-language nudge, so the "one wait covers one wake" reminder is delivered
// at fire time rather than only when the arming guidance was first read.
func TestMailboxWaitRearmReminderOnMailExit(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)

	const sessionKey = "amber-tide-fox"
	seedReplyMail(t, env, sessionKey, "run ticket X")

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "10s")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mailbox wait failed: %v\n%s", err, out)
	}
	text := string(out)
	// The mail body must still print alongside the re-arm block: the reminder
	// rides the same stream as the result, it does not replace it.
	if !strings.Contains(text, "unread 1") || !strings.Contains(text, "run ticket X") {
		t.Fatalf("mailbox wait output = %q, want the mail result to still print alongside the re-arm block", text)
	}
	if !strings.Contains(text, "re-arm:") {
		t.Fatalf("mailbox wait output = %q, want a re-arm: line on the mail exit", text)
	}
	// The re-arm command reprints the launcher + the flags it was invoked with.
	if !strings.Contains(text, "mailbox wait --session-key "+sessionKey) || !strings.Contains(text, "--timeout 10s") {
		t.Fatalf("mailbox wait output = %q, want a runnable re-arm command carrying --session-key and --timeout", text)
	}
	// This invocation passed no --slug, so the re-arm command must not invent one.
	if strings.Contains(text, "--slug") {
		t.Fatalf("mailbox wait output = %q, want the re-arm command to omit --slug when none was passed", text)
	}
	if !strings.Contains(text, "re-run the re-arm command") {
		t.Fatalf("mailbox wait output = %q, want the re-arm nudge string", text)
	}
}

// TestMailboxWaitRearmReminderOnTimeoutExit asserts the same re-arm reminder is
// delivered on the timeout exit path, not only the mail-found path.
func TestMailboxWaitRearmReminderOnTimeoutExit(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)

	const sessionKey = "amber-tide-fox"
	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--slug", "alice@machine", "--timeout", "1s")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != mailboxWaitExitTimeout {
		t.Fatalf("mailbox wait did not time out as expected: err=%v out=%s", err, out)
	}
	text := string(out)
	if !strings.Contains(text, "re-arm:") || !strings.Contains(text, "re-run the re-arm command") {
		t.Fatalf("mailbox wait timeout output = %q, want the re-arm command and nudge", text)
	}
	// An explicit --slug is reprinted in the re-arm command so re-running it
	// re-arms an identical (named-inbox-covering) wait.
	if !strings.Contains(text, "--slug alice@machine") || !strings.Contains(text, "--timeout 1s") {
		t.Fatalf("mailbox wait timeout output = %q, want the re-arm command to reprint --slug and --timeout", text)
	}
}

// TestMailboxWaitRearmCommandName checks that re-arm guidance uses a safe
// Python launcher or declared shim, never the runtime executable or an unsafe override.
func TestMailboxWaitRearmCommandName(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	for _, tc := range []struct {
		cliName string
		want    string
	}{
		{"python3 /plugin/bin/ws-mcp-launcher.py", "re-arm: python3 /plugin/bin/ws-mcp-launcher.py mailbox wait --session-key "},
		{"ws-cli", "re-arm: ws-cli mailbox wait --session-key "},
		{"wsflow-cli", "re-arm: wsflow-cli mailbox wait --session-key "},
		{"/opt/homebrew/opt/python@3.13/bin/python3 /plugin/bin/ws-mcp-launcher.py", "re-arm: /opt/homebrew/opt/python@3.13/bin/python3 /plugin/bin/ws-mcp-launcher.py mailbox wait --session-key "},
		{"", "re-arm: python3 <plugin>/bin/ws-mcp-launcher.py mailbox wait --session-key "},
	} {
		env := append(mailboxTestEnv(t), "WS_MCP_CLI_NAME="+tc.cliName)
		cmd := exec.Command(bin, "mailbox", "wait", "--session-key", "amber-tide-fox", "--timeout", "1s")
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != mailboxWaitExitTimeout {
			t.Fatalf("mailbox wait did not time out as expected: err=%v out=%s", err, out)
		}
		if !strings.Contains(string(out), tc.want) {
			t.Fatalf("WS_MCP_CLI_NAME=%q: output = %q, want %q", tc.cliName, out, tc.want)
		}
	}
}

// TestMailboxWaitJSONCarriesRearmField asserts the --format json path gains the
// additive `rearm` object (command + nudge) without disturbing the existing
// fields, so machine callers see one new field rather than a changed shape.
func TestMailboxWaitJSONCarriesRearmField(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)

	const sessionKey = "amber-tide-fox"
	seedReplyMail(t, env, sessionKey, "hello")

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "10s", "--format", "json")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mailbox wait --format json failed: %v\n%s", err, out)
	}
	var got struct {
		TimedOut bool                 `json:"timed_out"`
		Unread   int                  `json:"unread"`
		Reply    []wsmailbox.Envelope `json:"reply"`
		Named    []wsmailbox.Envelope `json:"named"`
		Rearm    struct {
			Command string `json:"command"`
			Nudge   string `json:"nudge"`
		} `json:"rearm"`
	}
	if uerr := json.Unmarshal(bytes.TrimSpace(out), &got); uerr != nil {
		t.Fatalf("invalid mailbox wait JSON: %v\n%s", uerr, out)
	}
	// Existing fields stay structurally stable: reply carries the mail, and
	// named is still the normalized empty array (never null), not disturbed by
	// the additive rearm field.
	if got.TimedOut || got.Unread != 1 || len(got.Reply) != 1 || got.Reply[0].Content != "hello" || len(got.Named) != 0 {
		t.Fatalf("mailbox wait JSON existing fields changed: %#v", got)
	}
	if !strings.Contains(got.Rearm.Command, "mailbox wait --session-key "+sessionKey) || got.Rearm.Nudge == "" {
		t.Fatalf("mailbox wait JSON rearm = %#v, want a runnable command and a non-empty nudge", got.Rearm)
	}
}

// TestMailboxWaitJSONTimeoutCarriesRearmField asserts the timeout JSON exit
// also carries the additive `rearm` field.
func TestMailboxWaitJSONTimeoutCarriesRearmField(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", "amber-tide-fox", "--timeout", "1s", "--format", "json")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != mailboxWaitExitTimeout {
		t.Fatalf("mailbox wait --format json did not time out as expected: err=%v out=%s", err, out)
	}
	var got struct {
		TimedOut bool `json:"timed_out"`
		Unread   int  `json:"unread"`
		Rearm    struct {
			Command string `json:"command"`
			Nudge   string `json:"nudge"`
		} `json:"rearm"`
	}
	if uerr := json.Unmarshal(bytes.TrimSpace(out), &got); uerr != nil {
		t.Fatalf("invalid mailbox wait JSON: %v\n%s", uerr, out)
	}
	if !got.TimedOut || got.Unread != 0 {
		t.Fatalf("mailbox wait timeout JSON = %#v, want timed_out=true unread=0", got)
	}
	if got.Rearm.Command == "" || got.Rearm.Nudge == "" {
		t.Fatalf("mailbox wait timeout JSON rearm = %#v, want a command and nudge", got.Rearm)
	}
}

func TestMailboxWaitBoardInboxFlagWakesOnAnInboxEntry(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)
	const sessionKey = "amber-tide-fox"
	seedBoardMessage(t, env, sessionKey, "from the page")

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "10s", "--board-inbox", "--format", "json")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mailbox wait --board-inbox failed: %v\n%s", err, out)
	}
	var got struct {
		TimedOut bool     `json:"timed_out"`
		Unread   int      `json:"unread"`
		Board    int      `json:"board"`
		Kinds    []string `json:"kinds"`
		Rearm    struct {
			Command string `json:"command"`
		} `json:"rearm"`
	}
	if uerr := json.Unmarshal(bytes.TrimSpace(out), &got); uerr != nil {
		t.Fatalf("invalid mailbox wait JSON: %v\n%s", uerr, out)
	}
	if got.TimedOut || got.Unread != 0 || got.Board != 1 || len(got.Kinds) != 1 || got.Kinds[0] != "board" {
		t.Fatalf("mailbox wait JSON = %#v, want one board arrival", got)
	}
	if !strings.HasSuffix(got.Rearm.Command, " --board-inbox") {
		t.Fatalf("re-arm command = %q, want it to keep --board-inbox", got.Rearm.Command)
	}

	text := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "10s", "--board-inbox")
	text.Env = env
	out, err = text.CombinedOutput()
	if err != nil {
		t.Fatalf("mailbox wait --board-inbox (text) failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "unread 0\nboard 1\n") {
		t.Fatalf("text output = %q, want unread 0 then board 1", out)
	}
}

func TestMailboxWaitBoardSteerFlagWakesOnlyOnASteeredEntry(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)
	const sessionKey = "amber-tide-fox"
	seedBoardMessage(t, env, sessionKey, "held follow-up")

	// A held follow-up does not wake a --board-steer wait.
	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "1s", "--board-steer", "--format", "json")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != mailboxWaitExitTimeout {
		t.Fatalf("mailbox wait --board-steer over a held follow-up did not time out: err=%v out=%s", err, out)
	}

	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	inbox := wsinbox.Dir(wsdashboard.SessionDir(stateDir, wsmailbox.ReplyID(sessionKey)))
	names, _ := wsinbox.Names(inbox)
	if _, err := wsinbox.Steer(inbox, names[0]); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "10s", "--board-steer", "--format", "json")
	cmd.Env = env
	out, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mailbox wait --board-steer failed: %v\n%s", err, out)
	}
	var got struct {
		Board int      `json:"board"`
		Kinds []string `json:"kinds"`
		Rearm struct {
			Command string `json:"command"`
		} `json:"rearm"`
	}
	if uerr := json.Unmarshal(bytes.TrimSpace(out), &got); uerr != nil {
		t.Fatalf("invalid mailbox wait JSON: %v\n%s", uerr, out)
	}
	if got.Board != 1 || strings.Join(got.Kinds, ",") != "board" {
		t.Fatalf("mailbox wait JSON = %#v, want one board arrival", got)
	}
	if !strings.HasSuffix(got.Rearm.Command, " --board-steer") || strings.Contains(got.Rearm.Command, "--board-inbox") {
		t.Fatalf("re-arm command = %q, want it to keep --board-steer only", got.Rearm.Command)
	}

	both := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "1s", "--board-inbox", "--board-steer")
	both.Env = env
	if out, err := both.CombinedOutput(); err == nil || !strings.Contains(string(out), "cannot be combined") {
		t.Fatalf("--board-inbox with --board-steer = %v: %s, want a refusal", err, out)
	}
}

func TestMailboxWaitBoardInboxFlagReportsBothKinds(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)
	const sessionKey = "amber-tide-fox"
	seedReplyMail(t, env, sessionKey, "hello")
	seedBoardMessage(t, env, sessionKey, "from the page")

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "10s", "--board-inbox", "--format", "json")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mailbox wait failed: %v\n%s", err, out)
	}
	var got struct {
		Unread int      `json:"unread"`
		Board  int      `json:"board"`
		Kinds  []string `json:"kinds"`
	}
	if uerr := json.Unmarshal(bytes.TrimSpace(out), &got); uerr != nil {
		t.Fatalf("invalid mailbox wait JSON: %v\n%s", uerr, out)
	}
	if got.Unread != 1 || got.Board != 1 || strings.Join(got.Kinds, ",") != "mail,board" {
		t.Fatalf("mailbox wait JSON = %#v, want mail and board", got)
	}
}

func TestMailboxWaitWithoutBoardInboxFlagIgnoresAnInboxEntry(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)
	const sessionKey = "amber-tide-fox"
	seedBoardMessage(t, env, sessionKey, "from the page")

	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "1s", "--format", "json")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != mailboxWaitExitTimeout {
		t.Fatalf("mailbox wait did not time out: err=%v out=%s", err, out)
	}
	var got struct {
		TimedOut bool     `json:"timed_out"`
		Board    int      `json:"board"`
		Kinds    []string `json:"kinds"`
	}
	if uerr := json.Unmarshal(bytes.TrimSpace(out), &got); uerr != nil {
		t.Fatalf("invalid mailbox wait JSON: %v\n%s", uerr, out)
	}
	if !got.TimedOut || got.Board != 0 || got.Kinds == nil || len(got.Kinds) != 0 {
		t.Fatalf("timeout JSON = %#v, want timed_out with board 0 and kinds []", got)
	}
}

func TestMailboxWaitBoardInterruptFlagWakesOnAnInterruptEntry(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)
	const sessionKey = "amber-tide-fox"
	seedBoardMessage(t, env, sessionKey, "held follow-up")

	// A held follow-up wakes neither an interrupt-only wait nor an
	// interrupt-plus-steer wait.
	for _, flags := range [][]string{{"--board-interrupt"}, {"--board-steer", "--board-interrupt"}} {
		args := append([]string{"mailbox", "wait", "--session-key", sessionKey, "--timeout", "1s", "--format", "json"}, flags...)
		cmd := exec.Command(bin, args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != mailboxWaitExitTimeout {
			t.Fatalf("mailbox wait %v over a held follow-up did not time out: err=%v out=%s", flags, err, out)
		}
		var got mailboxWaitInterruptJSON
		if uerr := json.Unmarshal(bytes.TrimSpace(out), &got); uerr != nil || !got.TimedOut || got.Interrupt == nil || *got.Interrupt != 0 {
			t.Fatalf("timed-out JSON = %s (%v), want interrupt 0", out, uerr)
		}
	}

	// The interrupt takes the follow-up back and writes its entry.
	seedBoardInterrupt(t, env, sessionKey)
	for _, tc := range []struct {
		flags []string
		rearm string
	}{
		{[]string{"--board-interrupt"}, " --board-interrupt"},
		{[]string{"--board-inbox", "--board-interrupt"}, " --board-inbox --board-interrupt"},
		{[]string{"--board-interrupt", "--board-steer"}, " --board-steer --board-interrupt"},
	} {
		args := append([]string{"mailbox", "wait", "--session-key", sessionKey, "--timeout", "10s", "--format", "json"}, tc.flags...)
		cmd := exec.Command(bin, args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("mailbox wait %v failed: %v\n%s", tc.flags, err, out)
		}
		var got mailboxWaitInterruptJSON
		if uerr := json.Unmarshal(bytes.TrimSpace(out), &got); uerr != nil {
			t.Fatalf("invalid mailbox wait JSON: %v\n%s", uerr, out)
		}
		if got.TimedOut || got.Board != 0 || got.Interrupt == nil || *got.Interrupt != 1 || strings.Join(got.Kinds, ",") != "interrupt" {
			t.Fatalf("mailbox wait %v JSON = %s, want one interrupt arrival", tc.flags, out)
		}
		if !strings.HasSuffix(got.Rearm.Command, tc.rearm) {
			t.Fatalf("re-arm command = %q, want it to end with %q", got.Rearm.Command, tc.rearm)
		}
	}

	text := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "10s", "--board-interrupt")
	text.Env = env
	out, err := text.CombinedOutput()
	if err != nil {
		t.Fatalf("mailbox wait --board-interrupt (text) failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "unread 0\ninterrupt 1\n") || strings.Contains(string(out), "board ") {
		t.Fatalf("text output = %q, want unread 0 then interrupt 1", out)
	}
}

func TestMailboxWaitBoardInboxFlagIgnoresAnInterruptEntry(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := buildWsMCPMailboxTestBin(t)
	env := mailboxTestEnv(t)
	const sessionKey = "amber-tide-fox"
	seedBoardInterrupt(t, env, sessionKey)
	cmd := exec.Command(bin, "mailbox", "wait", "--session-key", sessionKey, "--timeout", "1s", "--board-inbox", "--format", "json")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != mailboxWaitExitTimeout {
		t.Fatalf("mailbox wait --board-inbox over an interrupt entry did not time out: err=%v out=%s", err, out)
	}
}
