package wspiruntime

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed pi_login_bridge.mjs
var embeddedLoginBridgeSource []byte

var embeddedLoginBridgeHash = func() string {
	sum := sha256.Sum256(embeddedLoginBridgeSource)
	return hex.EncodeToString(sum[:])[:16]
}()

// LoginBridgeSource returns a copy of the embedded pi_login_bridge.mjs bytes.
func LoginBridgeSource() []byte {
	out := make([]byte, len(embeddedLoginBridgeSource))
	copy(out, embeddedLoginBridgeSource)
	return out
}

// LoginBridgePath extracts the embedded pi_login_bridge.mjs extension once to a
// content-hashed file under <CacheRoot>/runtimes/pi/login-bridge-<sha256[:16]>.mjs
// and memoizes the path in memory (zero file I/O on later calls).
func (m *Manager) LoginBridgePath() (string, error) {
	m.mu.Lock()
	if m.loginBridgePath != "" {
		path := m.loginBridgePath
		m.mu.Unlock()
		return path, nil
	}
	m.mu.Unlock()

	root, err := m.runtimesRoot()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", fmt.Errorf("create pi runtime dir: %w", err)
	}
	target := filepath.Join(root, "login-bridge-"+embeddedLoginBridgeHash+".mjs")

	m.bridgeWriteMu.Lock()
	defer m.bridgeWriteMu.Unlock()

	m.mu.Lock()
	if m.loginBridgePath != "" {
		path := m.loginBridgePath
		m.mu.Unlock()
		return path, nil
	}
	m.mu.Unlock()

	if info, statErr := os.Stat(target); statErr != nil || info.IsDir() || info.Size() != int64(len(embeddedLoginBridgeSource)) {
		if err := atomicWriteFile(target, embeddedLoginBridgeSource, 0o644); err != nil {
			return "", fmt.Errorf("write pi login bridge: %w", err)
		}
	}

	m.mu.Lock()
	m.loginBridgePath = target
	m.mu.Unlock()
	return target, nil
}
