package wsrsrc

import "io/fs"

// BootstrapTemplatePath maps public infra stems to the single canonical skill files.
func BootstrapTemplatePath(stem string) string {
	switch stem {
	case "lead-bootstrap-agents-template":
		return "lead-bootstrap/AGENTS.template.md"
	case "lead-bootstrap-workflow":
		return "lead-bootstrap/WORKFLOW.md"
	}
	return ""
}

// ReadBootstrapTemplate returns raw bytes, bypassing playbook template and block processing.
func ReadBootstrapTemplate(namespace, stem string) (string, error) {
	root, err := PackageSkills(namespace)
	if err != nil {
		return "", err
	}
	data, err := fs.ReadFile(root, BootstrapTemplatePath(stem))
	return string(data), err
}
