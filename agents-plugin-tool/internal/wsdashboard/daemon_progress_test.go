package wsdashboard

import (
	"reflect"
	"sync"
	"testing"
)

func TestStartDaemonProgressStages(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()

	var (
		mu     sync.Mutex
		stages []string
	)
	d, err := StartDaemon(DaemonOptions{
		Dir:     dir,
		Home:    home,
		Port:    0,
		Version: "0.55.8-dev",
		OnStartupProgress: func(stage string) {
			mu.Lock()
			stages = append(stages, stage)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	defer d.Close()

	mu.Lock()
	got := append([]string(nil), stages...)
	mu.Unlock()

	want := []string{"lock", "metadata", "subsystems", "agents", "server"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("startup progress stages = %v, want %v", got, want)
	}
}

func TestStartDaemonProgressNilCallback(t *testing.T) {
	d, err := StartDaemon(DaemonOptions{
		Dir:     t.TempDir(),
		Home:    t.TempDir(),
		Port:    0,
		Version: "0.55.8-dev",
	})
	if err != nil {
		t.Fatalf("StartDaemon with nil OnStartupProgress: %v", err)
	}
	defer d.Close()
}
