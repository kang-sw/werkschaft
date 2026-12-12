package wsdashboard

import "github.com/kang-sw/devenv/internal/wsexecidentity"

// StartupExecutableHash preserves the process's verified identity after a
// canonical-path replacement. File hashing itself keeps its original meaning.
func StartupExecutableHash(path string) string {
	own, sum := wsexecidentity.Current()
	if sum != "" && wsexecidentity.MatchesPath(own, path) {
		return sum
	}
	return ExecutableContentHash(path)
}
