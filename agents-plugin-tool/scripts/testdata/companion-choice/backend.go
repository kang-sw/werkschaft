// This file exists only in isolated historical Go overlays, never in a shipped build.
package wsagent

import (
	"context"
	"fmt"
)

// CompanionCompatBackend keeps process execution fake and provider admission
// deterministic. The historical resolver, config writer and launch code stay real.
type CompanionCompatBackend struct {
	Backend
	Harness string
}

var _ leadProviderAdmitter = CompanionCompatBackend{}

func (CompanionCompatBackend) Executable() string { return "" }
func (CompanionCompatBackend) Choices(context.Context) ([]ModelChoice, []string, error) {
	return nil, []string{"high"}, nil
}
func (CompanionCompatBackend) leadProviders() ([]string, string) {
	return []string{"local/compat", "local/profile"}, ""
}
func (CompanionCompatBackend) leadCredentialGap() string { return "" }

func (b CompanionCompatBackend) admitLeadProvider(provider, model string) error {
	if b.Harness == "werk" && model == "" {
		return fmt.Errorf("werk requires a concrete model, as the historical provider admission does")
	}
	if b.Harness != "werk" && provider != "" {
		return fmt.Errorf("this synthetic non-provider harness takes no provider selection")
	}
	if provider != "" && provider != "local/compat" && provider != "local/profile" {
		return fmt.Errorf("unexpected synthetic provider")
	}
	return nil
}

// CompanionCompatRestore projects measured prior launch fields into a fresh fake
// session, keeping its newly minted identity/root. This models a prior running
// process without pretending that cross-version session-store reattachment ran.
// In particular an empty prior model must not be filled by the old profile.
func (r *Runner) CompanionCompatRestore(id string, prior Record) error {
	c := r.conv(id)
	if c == nil {
		return fmt.Errorf("missing synthetic predecessor")
	}
	var err error
	c.do(func() {
		err = c.update(func(rec *Record) {
			rec.Backend, rec.Model = prior.Backend, prior.Model
			rec.Provider, rec.Effort = prior.Provider, prior.Effort
			rec.CompanionSystemPrompt = prior.CompanionSystemPrompt
		})
	})
	return err
}
