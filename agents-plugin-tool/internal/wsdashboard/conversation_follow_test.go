package wsdashboard

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func oneLineDashboardFunc(t *testing.T, src, name string) string {
	t.Helper()
	block := regexp.MustCompile(`(?m)^  function ` + name + `\(\) \{[^\n]*\}\n`).FindString(src)
	if block == "" {
		t.Fatalf("dashboard.js holds no one-line function %s", name)
	}
	return block
}

// TestConversationSendRearmsBottomFollow pins the send-owned conversation
// follow: a valid send from an upward-scrolled conversation moves to the
// bottom, the next live-region update stays there, and a later user scroll
// cancels follow. Empty and invalid sends do not arm it. The button and Enter
// paths are also pinned to the shared send function. The controller itself is
// replaced here by a two-state stand-in, since this case owns the send wiring
// (sendMessage -> followConvo -> ConvoScroll.follow); the controller's own
// states are covered by testdata/convo-scroll-lock.test.cjs.
func TestConversationSendRearmsBottomFollow(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := mustAsset(t, "dashboard.js")
	if !strings.Contains(src, `if (csend) csend.addEventListener("click", function () { sendMessage(); ctext.focus(); });`) {
		t.Fatal("the send button no longer routes through sendMessage")
	}
	if !strings.Contains(src, `var isSend = effMode === "enter" ? !e.shiftKey && !e.altKey : mod;`) ||
		!strings.Contains(src, `if (isSend) { e.preventDefault(); sendMessage(); return; }`) {
		t.Fatal("Enter no longer routes through sendMessage")
	}
	scrollSrc := mustAsset(t, "dashboard-convo-scroll.js")
	fns := strings.Join([]string{
		oneLineDashboardFunc(t, scrollSrc, "followConvo"),
		composerFunc(t, src, "submitCommand"),
		composerFunc(t, src, "sendCommand"),
		composerSendSource(t, src),
	}, "\n")
	runNode(t, "conversation send follow", selectionCodecSource(t)+composerToastPrelude+`var sending = false;
function noteWarn(t) { toasts.push([t, "warn"]); }
var convo = { scrollTop: 700, clientHeight: 100, scrollHeight: 1000 };
var stick = true;
var ConvoScroll = {
  follow: function () { stick = true; convo.scrollTop = convo.scrollHeight; },
  pin: function () { if (stick) convo.scrollTop = convo.scrollHeight; },
  following: function () { return stick; }
};
`+fns+`
function clearCommand() { cmdSel = null; }
function incomingReply(height) { var pin = ConvoScroll.following(); convo.scrollHeight = height; if (pin) ConvoScroll.pin(); }
function userScroll(top) { convo.scrollTop = top; stick = convo.scrollHeight - convo.clientHeight - top <= 24; }
function state() { return [convo.scrollTop, stick]; }

// A button send starts from above the bottom and follows its reply.
ctext.value = "button"; convo.scrollTop = 700; stick = false; answer = [true, { id: "20261122T000000.000000000Z-00000001" }];
sendMessage();
check("button send reaches bottom", state(), [1000, true]);
incomingReply(1400);
check("button send follows incoming reply", state(), [1400, true]);

// Enter uses the same send path after the user has cancelled follow again.
userScroll(400); check("user scroll cancels follow", state(), [400, false]);
ctext.value = "enter"; convo.scrollHeight = 1400; sendMessage();
check("Enter send re-arms after upward scroll", state(), [1400, true]);
incomingReply(1800);
check("Enter send follows incoming reply", state(), [1800, true]);
userScroll(500); incomingReply(2200);
check("later user scroll still cancels follow", state(), [500, false]);

// Guards do not re-arm follow.
convo.scrollHeight = 2200; convo.scrollTop = 500; stick = false; ctext.value = ""; sendMessage();
check("empty send does not arm follow", state(), [500, false]);
ctext.value = "invalid"; imgs = [{ ref: "", data: null }]; sendMessage();
check("invalid image send does not arm follow", state(), [500, false]);
imgs = [];

// A valid slash-command send follows too; its image guard does not.
cmdSel = { name: "compact", args: null }; ctext.value = "args"; convo.scrollHeight = 2400; sendCommand();
check("command send reaches bottom", state(), [2400, true]);
userScroll(600); cmdSel = { name: "compact", args: null }; imgs = [{ ref: "", data: null }]; sendCommand();
check("command image guard does not re-arm", state(), [600, false]);
process.stdout.write(bad.join("\n"));
`)
}

func TestConversationScrollLockClient(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/convo-scroll-lock.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/convo-scroll-lock.test.cjs", "testdata/convo-scroll-rest.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("convo scroll-lock cases: %v\n%s", err, out)
	}
	t.Log(string(out))
}
