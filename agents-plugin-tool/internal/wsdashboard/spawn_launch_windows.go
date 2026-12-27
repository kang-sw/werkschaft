package wsdashboard

import (
	"os"
	"os/exec"
	"strings"

	"github.com/kang-sw/devenv/internal/childenv"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

// startCanonicalDetached binds the published canonical image to sum through
// the child's environment. The caller holds the publisher lock.
func startCanonicalDetached(path, sum string, args []string, dir string, stdin, stdout *os.File, mode detachMode) (*exec.Cmd, error) {
	env := []string{}
	for _, e := range childenv.ScrubInheritedGoTmp(os.Environ(), true) {
		k, _, _ := strings.Cut(e, "=")
		if !strings.EqualFold(k, wsexecidentity.ExpectedEnvironment) {
			env = append(env, e)
		}
	}
	env = append(env, wsexecidentity.ExpectedEnvironment+"="+sum)
	return startDetachedWithEnvironment(path, args, dir, stdin, stdout, mode, env)
}
