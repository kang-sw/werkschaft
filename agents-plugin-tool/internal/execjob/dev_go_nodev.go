//go:build !wsdev

package execjob

import "github.com/kang-sw/devenv/internal/wsstate"

// Release builds carry no local Go env or per-job temp directory mechanism:
// these zero-size hooks keep the shared launch and cleanup paths unchanged.

type devHostedState struct{}

type devJobState struct{}

type devArtifact struct{}

func (h *Hosted) devInit() {}

func (h *Hosted) devStart() {}

func (h *Hosted) devPrepareLaunch(_ *hostedJob, _ string, environ []string) ([]string, bool) {
	return environ, false
}

func devLegacyLaunchEnv(environ []string, _ wsstate.Options) []string { return environ }

func devPendingLocked(*hostedJob) bool { return false }

func devClaimLocked(*hostedJob, *scriptCleanup) {}

func (h *Hosted) removeDevArtifact(*scriptCleanup) error { return nil }

func devHandbackLocked(*scriptCleanup, error) {}

func (h *Hosted) devCleanupFailed(*scriptCleanup, error, bool) {}
