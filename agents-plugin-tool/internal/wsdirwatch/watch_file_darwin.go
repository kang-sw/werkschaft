//go:build darwin

package wsdirwatch

// platformFileLeaf is a placeholder pending the single-file kqueue leaf: it
// reuses the directory watcher, which still opens one descriptor per sibling
// and refuses directories above maxDarwinFileHandles.
func platformFileLeaf(base string) directoryStarter {
	return func(dir string, changed func(string), failed func()) (func(), error) {
		return platformStart(dir, fileNameFilter(base, sameName, changed), failed)
	}
}
