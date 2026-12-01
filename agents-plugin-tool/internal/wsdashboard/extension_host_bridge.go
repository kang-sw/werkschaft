package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wsext"
)

// ToExtensionPluginSpec maps an installed extension scanned from
// <config-home>/extensions/<id>/ into a wsext.PluginSpec ready for the
// ws-ext/v1 Supervisor. TrustConsentValid is true only when a valid
// .ws-install.json receipt matches the manifest's runtime, entrypoint, and
// command.
func ToExtensionPluginSpec(ext InstalledExtension) wsext.PluginSpec {
	trustValid := ext.Receipt != nil && extensionConsentMatches(ext.Receipt.TrustConsent, ext.Manifest)
	var secretKeys []string
	if ext.Manifest.ConfigSchema != nil {
		for _, f := range ext.Manifest.ConfigSchema.Fields {
			if f.Type == "secret" || f.Type == "multiline_secret" {
				secretKeys = append(secretKeys, f.Key)
			}
		}
	}
	return wsext.PluginSpec{
		ID:                ext.ID,
		Dir:               ext.Dir,
		Runtime:           ext.Manifest.Runtime,
		Entrypoint:        ext.Manifest.Entrypoint,
		Command:           append([]string(nil), ext.Manifest.Command...),
		RunMode:           ext.Manifest.RunMode,
		WebhookIngress:    ext.Manifest.WebhookIngress,
		TrustConsentValid: trustValid,
		SecretConfigKeys:  secretKeys,
	}
}
