package mcp

import (
	"encoding/json"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var _ wsdashboard.TopicRangeSource = (*DashboardSessionSource)(nil)

// ReadTopicRange shares topic-scoped admission, dependencies and singleflight
// with legacy, tail and entry reads. The whole query is part of the memo key,
// so eager, stub and fold answers never share an entry. HTTP applies the viewer's theme afterwards.
func (src *DashboardSessionSource) ReadTopicRange(reg wsdashboard.Registration, lang, name string, query wsdashboard.TopicRangeQuery) (wsdashboard.TopicRange, bool) {
	query.Limit = wswhiteboard.ClampDisplayLimit(query.Limit)
	frags, ok := src.readTopicRequest(reg, lang, topicReadRequest{Mode: "range", Names: []string{name}, Range: query})
	var out wsdashboard.TopicRange
	if !ok || len(frags) != 1 || json.Unmarshal([]byte(frags[0].HTML), &out) != nil {
		return out, false
	}
	return out, true
}
