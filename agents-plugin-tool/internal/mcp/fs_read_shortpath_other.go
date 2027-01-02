//go:build !windows

package mcp

func fsReadShortPathPrefix(root, path string) (string, string) { return "", "" }

func fsReadShortPathEqual(a, b string) bool { return false }

func fsReadShortPathCanonical(path string) string { return "" }

func fsReadWindowsNoReparseRaw(path string) bool { return true }
