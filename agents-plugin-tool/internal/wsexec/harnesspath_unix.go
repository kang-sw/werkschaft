//go:build !windows

package wsexec

func nativeRegistryPathReader() func() ([]string, error) {
	return nil
}
