package wsholdergo

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

func queryProcessIdentity(pid int) (processIdentity, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return processIdentity{}, err
	}
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 {
		return processIdentity{}, errors.New("unreadable process identity")
	}
	f := strings.Fields(string(b[end+1:]))
	if len(f) <= 19 {
		return processIdentity{}, errors.New("short process identity")
	}
	if f[0] == "Z" || f[0] == "X" {
		return processIdentity{}, os.ErrNotExist
	}
	ticks, err := strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return processIdentity{}, err
	}
	// Linux USER_HZ is 100 on supported Go architectures. Wall-clock creation
	// is descriptive; start ticks alone decide identity despite clock changes.
	b, err = os.ReadFile("/proc/stat")
	if err != nil {
		return processIdentity{}, err
	}
	var boot int64
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "btime ") {
			boot, err = strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "btime ")), 10, 64)
			break
		}
	}
	if err != nil || boot == 0 {
		return processIdentity{}, errors.New("missing Linux boot time")
	}
	return processIdentity{started: time.Unix(boot+int64(ticks/100), int64(ticks%100)*int64(time.Second)/100).UTC(), ticks: ticks}, nil
}

// processImagePath returns the executable path of pid from /proc. A
// deleted image (" (deleted)" suffix) is unverifiable: hashing whatever
// now lives at the path would prove nothing about the running image.
func processImagePath(pid int) (string, error) {
	path, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(path, " (deleted)") {
		return "", errors.New("process image is deleted")
	}
	return path, nil
}
