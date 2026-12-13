package wswhiteboard

import (
	"os/exec"
	"strings"
	"testing"
)

// TestRailHasNoMotion pins that rail.js animates and creates nothing: the
// rail is only the sticky head's shadow and the pill's offsets. Scrolling
// across topics moves the .wb-stuck shadow from head to head, and a size
// change redraws in place, with no element animation and no element created.
// The cases execute under node when it is installed.
func TestRailHasNoMotion(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	data, err := assetFS.ReadFile("assets/rail.js")
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; rail cases not executed")
	}
	script := railPrelude + `
var anims = 0, created = 0, listeners = {};
E.prototype.animate = function () { anims++; return {}; };
document.createElement = function (t) { created++; return new E(t); };
document.body.animate = function () { anims++; };
board.addEventListener = function (t, f) { listeners[t] = f; };
function stuckHeads() { return board.querySelectorAll("section.topic > .tophead").map(function (h) { return !!h.cls["wb-stuck"]; }); }
` + schedulerHarness(t) + string(data) + `
frame();
check("at rest no head is stuck", stuckHeads(), [false, false, false, false, false, false]);
board.scrollTop = 1250; listeners.scroll(); frame();
check("the current topic's head is stuck", stuckHeads(), [false, false, true, false, false, false]);
board.scrollTop = 1850; listeners.scroll(); frame();
check("the shadow follows the current topic", stuckHeads(), [false, false, false, true, false, false]);
ro(); frame();
check("a size change redraws in place", stuckHeads(), [false, false, false, true, false, false]);
board.scrollTop = 0; listeners.scroll(); frame();
check("back at rest the shadow is dropped", stuckHeads(), [false, false, false, false, false, false]);
check("nothing animates", anims, 0);
check("nothing is created", created, 0);
process.stdout.write(bad.join("\n"));`
	out, err := nodeScript(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Errorf("rail cases failed:\n%s", s)
	}
}
