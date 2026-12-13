package wsstate

import "sync"

type sessionImportRule struct {
	stagingDir   string
	isImportFile func(string) bool
}

var (
	sessionImportRulesMu sync.RWMutex
	sessionImportRules   []sessionImportRule
)

// RegisterSessionImportRule registers a daemon-state import staging directory
// name and a predicate matching session-private import artifact file names under
// sessions/<id>/. Common filesystem guards read these rules without importing
// harness-specific import packages.
func RegisterSessionImportRule(stagingDir string, isImportFile func(string) bool) {
	sessionImportRulesMu.Lock()
	defer sessionImportRulesMu.Unlock()
	if stagingDir != "" {
		for _, r := range sessionImportRules {
			if r.stagingDir == stagingDir {
				return
			}
		}
	}
	sessionImportRules = append(sessionImportRules, sessionImportRule{
		stagingDir:   stagingDir,
		isImportFile: isImportFile,
	})
}

// IsImportStagingDir reports whether dirName matches a registered import
// staging directory under the daemon state root.
func IsImportStagingDir(dirName string) bool {
	if dirName == "" {
		return false
	}
	sessionImportRulesMu.RLock()
	defer sessionImportRulesMu.RUnlock()
	for _, r := range sessionImportRules {
		if r.stagingDir == dirName {
			return true
		}
	}
	return false
}

// IsSessionImportFile reports whether fileName matches any registered
// session-private import artifact predicate.
func IsSessionImportFile(fileName string) bool {
	if fileName == "" {
		return false
	}
	sessionImportRulesMu.RLock()
	defer sessionImportRulesMu.RUnlock()
	for _, r := range sessionImportRules {
		if r.isImportFile != nil && r.isImportFile(fileName) {
			return true
		}
	}
	return false
}
