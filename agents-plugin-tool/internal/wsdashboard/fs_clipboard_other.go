//go:build !windows && !darwin

package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// writeFileClipboard puts the absolute paths on the clipboard as a
// text/uri-list through wl-copy or xclip, which the file managers of the
// common desktops paste as files. The tool is run directly with the list on
// stdin: no shell, and no path in any argument. It fails with a clear error
// when neither tool is installed.
func writeFileClipboard(ctx context.Context, paths []string) error {
	argv, err := linuxClipboardTool(os.Getenv("WAYLAND_DISPLAY"), exec.LookPath)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = strings.NewReader(buildURIList(paths))
	// Both tools fork to keep serving the clipboard; output pipes held by
	// that child would stall Wait, so they go to the null device.
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", argv[0], err)
	}
	return nil
}
