//go:build !darwin

package wscred

func platformClaudeKeychain() ClaudeKeychain {
	return nil
}
