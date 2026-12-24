package wswhiteboard

import (
	"strings"
)

// ScriptPart is one ordered source or synthetic fragment in a served classic
// script bundle. File is module-relative; synthetic wrappers and separators
// intentionally leave it empty.
type ScriptPart struct {
	File string
	Body string
}

// ScriptBundles returns the source fragments that are concatenated into the
// whiteboard's classic script bundles. Generated dashboard modules are not
// included: their TypeScript sources are checked directly by the caller.
func ScriptBundles() (map[string][]ScriptPart, error) {
	form, viewer, err := PageScriptFragments()
	if err != nil {
		return nil, err
	}
	docFrame, err := embeddedDocFrameParts()
	if err != nil {
		return nil, err
	}
	answers, err := embeddedAnswerParts()
	if err != nil {
		return nil, err
	}
	return map[string][]ScriptPart{
		"form":      convertScriptFragments(form),
		"viewer":    convertScriptFragments(viewer),
		"answers":   convertScriptFragments(answers),
		"doc-frame": convertScriptFragments(docFrame),
	}, nil
}

func answerScriptParts(answers string, popupParts, replyParts []ScriptFragment) []ScriptFragment {
	out := make([]ScriptFragment, 0, len(popupParts)+len(replyParts)+3)
	out = append(out,
		ScriptFragment{File: "answers.js", Body: answers},
		ScriptFragment{Body: "\n;\n"},
	)
	out = append(out, popupParts...)
	out = append(out, ScriptFragment{Body: "\n;\n"})
	out = append(out, replyParts...)
	return out
}

func convertScriptFragments(in []ScriptFragment) []ScriptPart {
	out := make([]ScriptPart, 0, len(in))
	for _, part := range in {
		if part.Generated {
			continue
		}
		file := part.File
		if file != "" {
			file = strings.TrimPrefix(file, "wb/")
			file = "internal/wswhiteboard/assets/" + file
		}
		out = append(out, ScriptPart{File: file, Body: part.Body})
	}
	return out
}

func docFrameScriptParts(layout, lease, shortcut, svgView, ago, chg, code, panelDiff, docFrame string) []ScriptFragment {
	return []ScriptFragment{
		{File: "layout-phase.js", Body: layout},
		{Body: "\n"},
		{File: "activity-lease.js", Body: lease},
		{Body: "\n"},
		{Body: shortcut, Generated: true},
		{Body: "\n;\n"},
		{File: "svg-view.js", Body: svgView},
		{Body: "\n"},
		{File: "ago.js", Body: ago},
		{Body: "\n"},
		{File: "chg.js", Body: chg},
		{Body: "\n"},
		{File: "code.js", Body: code},
		{Body: "\n"},
		{File: "panel-diff.js", Body: panelDiff},
		{Body: "\n"},
		{File: "doc-frame.js", Body: docFrame},
	}
}

func viewerScriptParts(svgView, overlay, viewer string) []ScriptFragment {
	return []ScriptFragment{
		{Body: "(function () {\n"},
		{File: "svg-view.js", Body: svgView},
		{Body: "\n"},
		{Body: overlay, Generated: true},
		{Body: "\n;\n"},
		{File: "viewer.js", Body: viewer},
		{Body: "})();\n"},
	}
}

func scriptFragmentsBody(parts []ScriptFragment) string {
	var out strings.Builder
	for _, part := range parts {
		out.WriteString(part.Body)
	}
	return out.String()
}

func embeddedDocFrameParts() ([]ScriptFragment, error) {
	get := func(name string) (string, error) {
		body, err := embeddedAsset(name)
		return string(body), err
	}
	layout, err := get("layout-phase.js")
	if err != nil {
		return nil, err
	}
	lease, err := get("activity-lease.js")
	if err != nil {
		return nil, err
	}
	svg, err := get("svg-view.js")
	if err != nil {
		return nil, err
	}
	ago, err := get("ago.js")
	if err != nil {
		return nil, err
	}
	chg, err := get("chg.js")
	if err != nil {
		return nil, err
	}
	code, err := get("code.js")
	if err != nil {
		return nil, err
	}
	panel, err := get("panel-diff.js")
	if err != nil {
		return nil, err
	}
	doc, err := get("doc-frame.js")
	if err != nil {
		return nil, err
	}
	return docFrameScriptParts(layout, lease, "", svg, ago, chg, code, panel, doc), nil
}

func embeddedAnswerParts() ([]ScriptFragment, error) {
	answers, err := embeddedAsset("answers.js")
	if err != nil {
		return nil, err
	}
	popupParts := make([]ScriptFragment, 0, len(boardPopupComposerFiles))
	for _, file := range boardPopupComposerFiles {
		body, err := embeddedAsset(file)
		if err != nil {
			return nil, err
		}
		popupParts = append(popupParts, ScriptFragment{File: file, Body: string(body)})
	}
	replyParts := make([]ScriptFragment, 0, len(topicReplyBarFiles))
	for _, file := range topicReplyBarFiles {
		body, err := embeddedAsset(file)
		if err != nil {
			return nil, err
		}
		replyParts = append(replyParts, ScriptFragment{File: file, Body: string(body)})
	}
	return answerScriptParts(string(answers), popupParts, replyParts), nil
}
