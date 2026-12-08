package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func dashboardProcessIdentity(pid int) (string, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", err
	}
	f := strings.Fields(string(raw)[strings.LastIndexByte(string(raw), ')')+1:])
	if len(f) < 20 {
		return "", fmt.Errorf("short process stat")
	}
	if f[0] == "Z" {
		return "", nil
	}
	return f[19], nil
}

func dashboardProcessImage(pid int) (string, error) {
	return os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
}
