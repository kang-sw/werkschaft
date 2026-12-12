//go:build !linux

package wsdirwatch

func platformStartWithNamespace(dir string, changed func(string), failed func()) (func(), error) {
	return startWithNamespace(dir, changed, failed, platformNamespaceStart, platformStart)
}
