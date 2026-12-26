// Package wssensitive holds the home-relative sensitive path policy shared by
// local file access and remote attachment validation.
package wssensitive

import "github.com/kang-sw/devenv/internal/wsstate"

// HomeRelative returns a fresh list so a caller cannot mutate shared policy.
// Entries protect the named path and everything below it, relative to the
// user's home; they are not globally forbidden basenames.
func HomeRelative() []string {
	return []string{
		".ssh", ".gnupg", ".aws", ".config/gh", ".config/glab-cli", ".netrc", ".docker",
		".kube", ".git-credentials", ".codex/auth.json", ".claude/.credentials.json", ".pi/agent/auth.json",
		".config/gcloud", ".azure", ".npmrc", ".pypirc", ".cargo/credentials", ".cargo/credentials.toml",
		".vault-token", ".password-store", "Library/Keychains",
		".cache/" + wsstate.DefaultCacheDirName + "/dashboard",
		// Retain the pre-release provider credential location after migration.
		".cache/" + wsstate.DefaultCacheDirName + "/auth",
	}
}
