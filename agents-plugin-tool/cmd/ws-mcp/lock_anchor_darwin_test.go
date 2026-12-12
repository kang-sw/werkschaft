package main

import (
	"os/exec"
	"strconv"
	"strings"
)

func lockTestAnchorImage(pid int) (string, error) {
	b, e := exec.Command("/bin/ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	return strings.TrimSpace(string(b)), e
}
func lockTestAnchorBase() string { return "sh" }

func lockTestAnchorCommand() []string { return []string{"/bin/sh", "-c", "printf anchor-payload"} }
