//go:build windows

package main

import "os"

// Go delivers both CTRL_C_EVENT and CTRL_BREAK_EVENT as os.Interrupt.
func lockStopSignals() []os.Signal { return []os.Signal{os.Interrupt} }
func lockSignalCode(os.Signal) int { return 1 }
