//go:build !windows

package mcp

func fsReadShortPathDefaultProbe() func(string) fsShortPathIdentity { return nil }

func fsReadShortPathEqual(a, b string) bool { return false }

func fsReadShortPathCanonical(path string) string { return "" }

func fsReadMetadataPathPlatform(path string) bool {
	real, ok := fsReadPhysicalPath(path)
	return ok && fsReadSamePath(path, real)
}
