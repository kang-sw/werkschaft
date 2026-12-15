//go:build browser

package wsdashboard

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func runNodeTestSuite(t *testing.T, script string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not installed; run node --test %s locally", script)
	}
	out, err := exec.Command(node, "--test", filepath.FromSlash(script)).CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed: %v\n%s", script, err, out)
	}
	t.Log(string(out))
}

func TestBoardAnchorContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-anchor.test.cjs")
}

func TestBoardScrollStabilityContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-scroll-stability.test.cjs")
}

func TestBoardDialAndPreviewContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-dial-and-preview.test.cjs")
}

func TestBoardFreeCanvasContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-free-canvas.test.cjs")
}

func TestBoardVirtualizeContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-virtualize.test.cjs")
	runNodeTestSuite(t, "testdata/board-virtualize-r3.test.cjs")
}

func TestTitleClickScrollTopContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/title-click-scroll-top.test.cjs")
}

func TestBoardCvSkipsAsksContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/board-cv-asks.test.cjs")
}

func TestBoardViewportModelContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/board-viewport-model.test.cjs")
}

func TestBoardScrollControllerContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/board-scroll-controller.test.cjs")
	runNodeTestSuite(t, "testdata/board-scroll-ownership.test.cjs")
}
