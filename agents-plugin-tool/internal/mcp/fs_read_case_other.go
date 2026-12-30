//go:build !darwin

package mcp

func fsReadCasePrefix(root, path string) (string, string) { return "", "" }
