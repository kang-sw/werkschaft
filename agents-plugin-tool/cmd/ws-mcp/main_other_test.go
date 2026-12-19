//go:build !(darwin || linux)

package main

// auditDirectChildZombies is a no-op off Unix: Wait4 does not exist there and
// Windows child handles are reaped by their owning cmd.Wait. The shared
// zombieAuditExitCode still reports an explicit zero for the suite log.
func auditDirectChildZombies() ([]int, error) {
	return nil, nil
}
