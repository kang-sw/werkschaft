package wsdashboard

import (
	"os"
	"os/exec"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

// startCanonicalDetached keeps the direct setsid spawn so the starter stays in
// the child's kernel parent chain for cutover census and ForceStop. The caller
// holds the publisher lock; only the child's environment carries the hash.
func startCanonicalDetached(path, sum string, args []string, dir string, stdin, stdout *os.File, mode detachMode) (*exec.Cmd, error) {
	return startDetachedWithPipes(path, args, dir, stdin, stdout, mode, wsexecidentity.ExpectedEnvironment+"="+sum)
}
