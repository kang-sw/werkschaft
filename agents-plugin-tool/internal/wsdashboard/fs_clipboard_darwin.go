//go:build darwin

package wsdashboard

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// darwinCopyJXA defines copyURLs(pb, argv): it clears the pasteboard pb and
// writes one file NSURL per absolute path in argv, which the Finder pastes
// as files (public.file-url). It throws when the pasteboard does not end up
// holding one item per path. JXA runs a method without arguments when it is
// read as a property (clearContents), and an NSURL pushed into a JS array
// is bridged to a plain dictionary the pasteboard refuses, so the URLs go
// into an NSMutableArray.
const darwinCopyJXA = `ObjC.import("AppKit");
function copyURLs(pb, argv) {
  var urls = $.NSMutableArray.alloc.init;
  for (var i = 0; i < argv.length; i++) urls.addObject($.NSURL.fileURLWithPath(argv[i]));
  pb.clearContents;
  var ok = pb.writeObjects(urls);
  var n = Number(pb.pasteboardItems.count);
  if (!ok || n !== argv.length) throw new Error("the pasteboard refused the file URLs");
  return n;
}
`

// darwinClipboardJXA is the script the writer runs: copyURLs on the general
// pasteboard, with the paths as the script's own arguments.
const darwinClipboardJXA = darwinCopyJXA + `function run(argv) { return String(copyURLs($.NSPasteboard.generalPasteboard, argv)); }`

// writeFileClipboard puts the absolute paths on the general pasteboard as
// file URLs through osascript's JavaScript for Automation. The paths are
// arguments of the process, after "--", never part of the script text and
// never through a shell.
func writeFileClipboard(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return fmt.Errorf("no paths to copy")
	}
	argv := append([]string{"-l", "JavaScript", "-e", darwinClipboardJXA, "--"}, paths...)
	out, err := exec.CommandContext(ctx, "osascript", argv...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("osascript: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
