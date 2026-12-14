//go:build !windows

package wssplash

import "os/exec"

func applySplashProcAttr(_ *exec.Cmd) {}
