//go:build browser

package wsdashboard

import (
	"testing"
)

func TestComposerBoardlessSteerOmitsIncarnation(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := mustAsset(t, "dashboard.js")
	runNode(t, "boardless steer", composerToastPrelude+composerFunc(t, src, "post")+`
var rid = "session", boardIncarnation = null, captured;
var fetch = function (url, options) {
  captured = JSON.parse(options.body);
  return Promise.resolve({ ok: true, text: function () { return Promise.resolve("{}"); } });
};
window.fetch = fetch;
post("steer", { id: "plain" }, function () {});
check("no tag without a rendered board incarnation", Object.hasOwn(captured, "boardIncarnation"), false);
boardIncarnation = "";
post("steer", { id: "board-chip" }, function () {});
check("never-loaded board retains its valid empty token", captured.boardIncarnation, "");
boardIncarnation = "current";
post("steer", { id: "board-chip" }, function () {});
check("loaded board retains incarnation protection", captured.boardIncarnation, "current");
process.stdout.write(bad.join("\n"));
`)
}
