package wsdashboard

import (
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

// defaultLoginProviders appends registered CLI providers after the probed
// providers, leaving their ordering and adapter-specific behavior intact.
func (d *Daemon) defaultLoginProviders(providers []harnessAuthProvider) []harnessAuthProvider {
	harnesses := wscred.SlotLoginHarnesses()
	slices.Sort(harnesses)
	for _, harness := range harnesses {
		_, _, envKey, err := wscred.SlotLoginCommandSpec(harness, wscred.SlotLoginModeBrowser)
		if err != nil || envKey == "" || d.harnessBinary(harness) == nil ||
			slices.ContainsFunc(providers, func(p harnessAuthProvider) bool { return p.harness == harness }) {
			continue
		}
		loginEnv := func() []string {
			var explicitHome string
			if d.planUsage != nil {
				explicitHome = d.planUsage.explicitHome
			}
			return d.harnesses[harness].defaultLoginEnv(harness, explicitHome, os.Environ(), os.Getenv, os.UserHomeDir)
		}
		providers = append(providers, harnessAuthProvider{
			harness: harness,
			label:   harness,
			// Default login adds no probe or single-slot claim to binary-only
			// snapshots. In particular this closure performs no file I/O.
			state:    func() harnessAuthSnapshot { return harnessAuthSnapshot{Harness: harness, Label: harness} },
			loginEnv: loginEnv,
			resolveCmd: func(mode wscred.SlotLoginMode) (string, []string, []string, error) {
				defaultCmd, args, _, err := wscred.SlotLoginCommandSpec(harness, mode)
				if err != nil {
					return "", nil, nil, err
				}
				var exe string
				if binary := d.harnessBinary(harness); binary != nil && binary.Launch != nil {
					var pre []string
					exe, pre, err = binary.Launch()
					args = append(pre, args...)
				} else {
					exe, err = exec.LookPath(defaultCmd)
				}
				if err != nil {
					return "", nil, nil, err
				}
				return exe, args, loginEnv(), nil
			},
		})
	}
	return providers
}

// defaultLoginEnv targets the D10 default home even while a managed slot is
// active. Claude inherits its config key verbatim when no explicit home is
// configured, matching default sessions and their Keychain service identity.
func (traits HarnessTraits) defaultLoginEnv(harness, explicitHome string, base []string, getenv func(string) string, userHome func() (string, error)) []string {
	if traits.PreserveDefaultLoginEnv && strings.TrimSpace(explicitHome) == "" {
		return slices.Clone(base)
	}
	envKey := wscred.SlotConfigEnvKey(harness)
	resolved := wscred.ResolveHarnessHome(wscred.HarnessHomeOptions{
		Harness: harness, ExplicitHome: explicitHome, Getenv: getenv, UserHomeDir: userHome,
	})
	builtin := wscred.ResolveHarnessHome(wscred.HarnessHomeOptions{
		Harness: harness, Getenv: func(string) string { return "" }, UserHomeDir: userHome,
	})
	if resolved == "" || sameSlotPath(resolved, builtin) {
		return applyEnvContract(base, nil, []string{envKey}, envFoldDefault())
	}
	return applyEnvContract(base, map[string]string{envKey: resolved}, nil, envFoldDefault())
}
