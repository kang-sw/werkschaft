package main

import (
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func enableDaemonProcessCaches() {
	wsmailbox.EnablePersistent()
	wsstate.EnableGitIdentityWindow()
}
