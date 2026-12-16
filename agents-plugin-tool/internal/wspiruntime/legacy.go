package wspiruntime

import (
	"context"
	"errors"
)

// Transitional shims for the remaining backend, account routes and their
// fixtures. Remove with those callers. No standalone installer or extensions.
type Progress struct {
	Phase             string
	Downloaded, Total int64
}

type ProgressFunc func(Progress)

func (m *Manager) Install(context.Context, ProgressFunc) error {
	_, err := m.Resolve()
	return err
}

func (m *Manager) Uninstall(context.Context) error { return nil }

func (m *Manager) BinaryPath() string          { return m.Status().BinaryPath }
func (m *Manager) InstallDir() string          { return m.Status().InstallDir }
func (m *Manager) BridgePath() (string, error) { return "builtin:ws-bridge", nil }

func (m *Manager) LoginBridgePath() (string, error) {
	st, err := m.Resolve()
	return st.EntryPath, err
}

type AssetSpec struct{ SHA256 string }

func ResolveAsset(string, string) (AssetSpec, error) {
	return AssetSpec{}, errors.New("standalone Pi archives are no longer supported")
}
