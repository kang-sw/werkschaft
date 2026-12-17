package wsdashboard

import (
	"fmt"
	"html/template"
	"regexp"
	"strconv"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// BinFileView contains only the metadata needed for a direct download.
type BinFileView struct {
	Num, Bytes                 int
	Name, Label, SizeText, Src string
}

// stripMessageAttachments projects held and delivered attachments in one pass.
// Keep rejected tags in the prose. The download route checks the actual file.
func stripMessageAttachments(text, attachDir, replyID string) (string, []TextRefView, []TextFileView, []BinFileView) {
	var bins []BinFileView
	acceptBin := func(f wsinbox.BinFile) bool {
		name, ok := wsinbox.BinAttachmentName(attachDir, f.Path)
		if !ok || !ValidReplyID(replyID) {
			return false
		}
		label := f.Name
		if label == "" {
			label = fmt.Sprintf("File #%d", f.Num)
		}
		bins = append(bins, BinFileView{
			Num: f.Num, Bytes: f.Bytes, Name: f.Name, Label: label,
			SizeText: formatTextRefBytes(f.Bytes), Src: AttachmentSrc(replyID, name),
		})
		return true
	}
	prose, refs, files, _ := wsinbox.StripAttachmentBlocksWhere(text, textFileAccept(attachDir, replyID), acceptBin)
	return prose, textRefViews(refs), textFileViews(files, attachDir, replyID), bins
}

// Legacy merged sends can reuse a number. Match the first occurrence of
// each kind, independently for text and binary markers.
func indexAttachmentViews[T any](views []T, number func(T) int) map[int]T {
	if len(views) == 0 {
		return nil
	}
	byNum := make(map[int]T, len(views))
	for _, view := range views {
		n := number(view)
		if _, ok := byNum[n]; !ok {
			byNum[n] = view
		}
	}
	return byNum
}

var inlineAttachmentAnchorRe = regexp.MustCompile(`^\[(Text|File) #([1-9][0-9]{0,5})\]`)

func (h *inlineHydrator) renderAttachmentTag(prose string) (string, int) {
	m := inlineAttachmentAnchorRe.FindStringSubmatch(prose)
	if m == nil {
		return "", 0
	}
	n, _ := strconv.Atoi(m[2])
	if m[1] == "File" {
		if file, ok := h.binFiles[n]; ok {
			return renderBinFileTag(file), len(m[0])
		}
	} else if ref, ok := h.textRefs[n]; ok {
		return h.renderTextTag(ref), len(m[0])
	} else if file, ok := h.textFiles[n]; ok {
		return h.renderTextFileTag(file), len(m[0])
	}
	return "", 0
}

func renderBinFileTag(f BinFileView) string {
	esc := template.HTMLEscapeString
	src := esc(f.Src)
	num := strconv.Itoa(f.Num)
	return `<a class="txttag" data-binfile-src="` + src + `" data-binfile-n="` + num + `" data-binfile-bytes="` + strconv.Itoa(f.Bytes) +
		`" href="` + src + `" download="` + esc(f.Name) + `" title="` + esc(f.Label+" · "+f.SizeText) + `">` +
		`<svg class="li" aria-hidden="true"><use href="#l-download"/></svg><span>File #` + num + `</span></a>`
}
