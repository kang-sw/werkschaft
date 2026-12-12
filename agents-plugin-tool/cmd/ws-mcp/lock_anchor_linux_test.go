package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func lockTestAnchorImage(pid int) (string, error) {
	return os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
}
func lockTestAnchorBase() string { p, _ := filepath.EvalSymlinks("/bin/sh"); return filepath.Base(p) }

func lockTestAnchorCommand() []string { return []string{"/bin/sh", "-c", "printf anchor-payload"} }
