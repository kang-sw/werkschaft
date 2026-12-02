package cfremoterelay

import "embed"

// TemplateFS contains the deployable Cloudflare relay template.
//
//go:embed wrangler.toml package.json src/*.js
var TemplateFS embed.FS
