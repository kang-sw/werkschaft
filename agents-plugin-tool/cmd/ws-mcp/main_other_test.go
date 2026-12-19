//go:build !(darwin || linux)

package main

// Only report the Wait4 audit on platforms that run it.
func auditDirectChildZombies(code int) int { return code }
