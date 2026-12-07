package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"html/template"
)

// TopicTailSource optionally serves bounded lazy sections with unthemed HTML.
// Sources without this interface answer 404 for tail requests.
type TopicTailSource interface {
	ReadTopicTail(reg Registration, lang string, names []string, limit int) ([]wswhiteboard.TopicFragment, bool)
}

// TopicEntry is one unthemed panel body for a lazy entry-body's contents.
// Incarnation and Revision have TopicRange's semantics.
type TopicEntry struct {
	Topic       string        `json:"topic"`
	Entry       string        `json:"entry"`
	BodyHTML    template.HTML `json:"body_html"`
	Incarnation string        `json:"incarnation"`
	Revision    int           `json:"revision"`
}

// TopicEntrySource optionally serves a panel body belonging to name.
// Unknown entries or entries outside name return false. Missing support is 404.
type TopicEntrySource interface {
	ReadTopicEntry(reg Registration, lang, name, entry string) (TopicEntry, bool)
}
