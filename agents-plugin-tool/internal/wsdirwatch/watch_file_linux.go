//go:build linux

package wsdirwatch

// platformFileLeaf watches the parent directory through the ordinary inotify
// directory watch and forwards only events that name base. inotify names the
// entry on write, create, unlink, and rename into or away from the directory,
// so a replaced file needs no re-arm.
func platformFileLeaf(base string) directoryStarter {
	return func(dir string, changed func(string), failed func()) (func(), error) {
		return platformStart(dir, fileNameFilter(base, sameName, changed), failed)
	}
}
