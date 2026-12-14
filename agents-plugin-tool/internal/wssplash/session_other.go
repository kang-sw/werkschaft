//go:build !windows

package wssplash

func osInteractiveSession() bool {
	return false
}
