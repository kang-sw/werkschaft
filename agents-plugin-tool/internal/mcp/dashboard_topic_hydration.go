package mcp

import (
	"encoding/json"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var _ wsdashboard.TopicTailSource = (*DashboardSessionSource)(nil)
var _ wsdashboard.TopicEntrySource = (*DashboardSessionSource)(nil)

func (src *DashboardSessionSource) ReadTopicTail(reg wsdashboard.Registration, lang string, names []string, limit int) ([]wswhiteboard.TopicFragment, bool) {
	return src.readTopicRequest(reg, lang, topicReadRequest{Mode: "tail", Names: names, Tail: wswhiteboard.ClampDisplayLimit(limit)})
}
func (src *DashboardSessionSource) ReadTopicEntry(reg wsdashboard.Registration, lang, name, entry string) (wsdashboard.TopicEntry, bool) {
	frags, ok := src.readTopicRequest(reg, lang, topicReadRequest{Mode: "entry", Names: []string{name}, Entry: entry})
	var out wsdashboard.TopicEntry
	if !ok || len(frags) != 1 || json.Unmarshal([]byte(frags[0].HTML), &out) != nil {
		return out, false
	}
	return out, true
}
