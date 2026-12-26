package wsdashboard

import (
	"os"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

// startCanonicalDetached is the direct setsid launch: strict starts and the
// relay's pre-handoff fallback. The starter stays in the child's kernel
// parent chain. The caller holds the publisher lock; only the child's
// environment carries the hash.
func startCanonicalDetached(path, sum string, args []string, dir string, stdin, stdout *os.File, mode detachMode) (*launchHandle, error) {
	cmd, err := startDetachedWithPipes(path, args, dir, stdin, stdout, mode, wsexecidentity.ExpectedEnvironment+"="+sum)
	if err != nil {
		return nil, err
	}
	return newDirectLaunch(cmd), nil
}
