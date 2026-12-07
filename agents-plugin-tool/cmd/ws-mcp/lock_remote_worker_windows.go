//go:build windows

package main

import "os"

func remotePayloadExit(state *os.ProcessState) int { return state.ExitCode() }
