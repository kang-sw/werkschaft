package wslockremote

import (
	"errors"
	"testing"
)

func TestCheckSyncSelection(t *testing.T) {
	cases := []struct {
		name       string
		syncMode   string
		syncDirs   []string
		wantNotice string
		wantErr    error
	}{
		{
			name:       "omitted both",
			wantNotice: EmptySyncNotice,
		},
		{
			name:       "omitted mode with explicit empty slice",
			syncDirs:   []string{},
			wantNotice: EmptySyncNotice,
		},
		{
			name:     "incremental with nil dirs",
			syncMode: SyncModeIncremental,
			wantErr:  ErrExplicitSyncModeWithoutDirs,
		},
		{
			name:     "incremental with empty dirs",
			syncMode: SyncModeIncremental,
			syncDirs: []string{},
			wantErr:  ErrExplicitSyncModeWithoutDirs,
		},
		{
			name:     "ephemeral with nil dirs",
			syncMode: SyncModeEphemeral,
			wantErr:  ErrExplicitSyncModeWithoutDirs,
		},
		{
			name:     "ephemeral with empty dirs",
			syncMode: SyncModeEphemeral,
			syncDirs: []string{},
			wantErr:  ErrExplicitSyncModeWithoutDirs,
		},
		{
			name:     "omitted mode with dirs",
			syncDirs: []string{"src"},
		},
		{
			name:     "incremental with dirs",
			syncMode: SyncModeIncremental,
			syncDirs: []string{"src"},
		},
		{
			name:     "ephemeral with root",
			syncMode: SyncModeEphemeral,
			syncDirs: []string{"."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			notice, err := CheckSyncSelection(tc.syncMode, tc.syncDirs)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err=%v want=%v", err, tc.wantErr)
			}
			if notice != tc.wantNotice {
				t.Fatalf("notice=%q want=%q", notice, tc.wantNotice)
			}
		})
	}
}
