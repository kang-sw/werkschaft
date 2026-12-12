package wsagent

// An explicit fixture capability proves high is supported for both the named
// model and the harness default. No cached machine model listing is consulted.
func (CompanionCompatBackend) refreshModelEfforts(models []ModelChoice) []ModelChoice {
	for i := range models {
		models[i].Efforts = []string{"high"}
	}
	return models
}
