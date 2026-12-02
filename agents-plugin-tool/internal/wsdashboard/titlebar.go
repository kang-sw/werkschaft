package wsdashboard

import (
	"html/template"
	"strings"
)

// Crop the existing brand art to its square emblem for compact window chrome.
func desktopTitlebarLogo(raw string) template.HTML {
	return template.HTML(strings.Replace(raw, `viewBox="40 56 1300 272"`, `viewBox="40 56 272 272"`, 1))
}
