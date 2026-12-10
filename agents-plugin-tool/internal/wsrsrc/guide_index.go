package wsrsrc

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

const GuideTopicsVar = "GuideTopics"
const GuideIndexVar = "GuideIndex"

// GuideTopic describes one manifest-backed root-level guide document.
type GuideTopic struct{ Stem, Summary string }

// GuideTopics indexes root-level base Markdown documents with guide summaries.
func GuideTopics(root fs.FS) ([]GuideTopic, error) {
	manifest, err := ReadManifestFS(root)
	if err != nil {
		return nil, err
	}
	var topics []GuideTopic
	for rel := range manifest.Files {
		if strings.Contains(rel, "/") || !strings.HasSuffix(rel, ".md") {
			continue
		}
		stem := strings.TrimSuffix(rel, ".md")
		if strings.Contains(stem, ".") {
			continue
		}
		data, err := fs.ReadFile(root, rel)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		fm, _ := parseFrontmatter(string(data))
		summary, ok := fm["guide_summary"].(string)
		if summary = strings.TrimSpace(summary); ok && summary != "" {
			topics = append(topics, GuideTopic{Stem: stem, Summary: summary})
		}
	}
	sort.Slice(topics, func(i, j int) bool { return topics[i].Stem < topics[j].Stem })
	return topics, nil
}

// GuideVars formats both implicit guide variables, including empty indexes.
func GuideVars(topics []GuideTopic) map[string]string {
	stems := make([]string, 0, len(topics))
	lines := make([]string, 0, len(topics))
	for _, topic := range topics {
		stems = append(stems, topic.Stem)
		lines = append(lines, "- `"+topic.Stem+"`: "+topic.Summary)
	}
	return map[string]string{GuideTopicsVar: strings.Join(stems, ", "), GuideIndexVar: strings.Join(lines, "\n")}
}
