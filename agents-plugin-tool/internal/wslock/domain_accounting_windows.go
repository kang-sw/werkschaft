//go:build windows

package wslock

import "golang.org/x/sys/windows"

// JobObjectHandle borrows the owned accounting handle. Callers must join their
// accounting readers before Close; they must neither close nor retain it later.
func (d *windowsDomain) JobObjectHandle() windows.Handle {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.job
}
