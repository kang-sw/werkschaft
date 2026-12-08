//go:build !darwin && !linux && !windows

package main

import "fmt"

func dashboardProcessIdentity(pid int) (string, error) {
	return "", fmt.Errorf("process identity unsupported")
}

func dashboardProcessImage(pid int) (string, error) { return "", fmt.Errorf("unsupported") }
