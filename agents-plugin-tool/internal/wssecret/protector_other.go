//go:build !darwin && !linux && !windows

package wssecret

// SystemProtector returns this host's protector. No machine identity is read
// on this GOOS, so new keyrings record the reduced-protection salt-only
// scheme.
func SystemProtector() Protector { return SaltOnlyProtector() }
