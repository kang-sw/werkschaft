//go:build !windows && !linux && !darwin

package wsdirwatch

func platformFileLeaf(string) directoryStarter {
	return func(dir string, changed func(string), failed func()) (func(), error) {
		return platformStart(dir, changed, failed)
	}
}
