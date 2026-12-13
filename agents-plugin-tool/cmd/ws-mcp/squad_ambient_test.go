package main

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestSquadAmbientRunnerHooksBeforeRegistration(t *testing.T) {
	readers := &daemonReaders{}
	hooks := readers.runnerHooks(nil, companionRunnerHooks{})
	if hooks.squadContext == nil {
		t.Fatal("missing projection callback")
	}
	if _, ok := hooks.squadContext("lead"); ok {
		t.Fatal("resolved before daemon registration")
	}
	readers.live.Store(&wsdashboard.Daemon{})
	if _, ok := hooks.squadContext(""); ok {
		t.Fatal("resolved empty identity")
	}
	rt := newCompanionRuntime(t.TempDir(), "", nil, func() *wsdashboard.Daemon { return readers.live.Load() }, nil)
	rt.installLiveHook(readers.live.Load())
	rt.Close()
}
