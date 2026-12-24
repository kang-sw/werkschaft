package wsdashboard

import (
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// File-backed text and binary attachments have the same wire shape but
// independent marker numbers. A cancel returns their tags in heldAnswer.text.
type fileUpload struct {
	Name string  `json:"name"`
	Data *string `json:"data"`
	N    int     `json:"n"`
}

type fileRef struct {
	Ref  string `json:"ref"`
	Name string `json:"name,omitempty"`
	N    int    `json:"n"`
}

func (req *messageRequest) attachmentCount() int {
	return len(req.Images) + len(req.Refs) + len(req.TextFiles) + len(req.TextFileRefs) + len(req.Files) + len(req.FileRefs)
}

// A messageFile is either a decoded upload or a reference to a prior send.
// Only the daemon fills path. Binary refs need just the opened file's size.
type messageFile struct {
	n               int
	name, ref, path string
	data            []byte
	size            int
	binary          bool
}

// decodeMessageFiles runs before taking inboxMu. Keep uploads in wire order
// for numbering on disk, even when their marker numbers are out of order.
func decodeMessageFiles(uploads []fileUpload, refs []fileRef, binary bool) ([]messageFile, int, string) {
	kind := "text file"
	validName := wsinbox.ValidTextAttachmentName
	if binary {
		kind = "binary file"
		validName = wsinbox.ValidBinaryAttachmentName
	}
	files := make([]messageFile, 0, len(uploads)+len(refs))
	for _, up := range uploads {
		label := up.Name[:min(len(up.Name), 80)]
		if up.N < 1 || up.N > 9999 {
			return nil, http.StatusBadRequest, fmt.Sprintf("%s attachment number %d is invalid", kind, up.N)
		}
		var encoded string
		if up.Data != nil {
			encoded = *up.Data
		} else if binary {
			return nil, http.StatusBadRequest, "missing binary file data"
		}
		// DecodedLen includes up to two padding bytes.
		if base64.StdEncoding.DecodedLen(len(encoded)) > maxImageBytes+2 {
			return nil, http.StatusRequestEntityTooLarge, fmt.Sprintf("%s %q is larger than %d MiB", kind, label, maxImageBytes>>20)
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, http.StatusBadRequest, fmt.Sprintf("%s %q is not valid base64 data", kind, label)
		}
		if len(data) > maxImageBytes {
			return nil, http.StatusRequestEntityTooLarge, fmt.Sprintf("%s %q is larger than %d MiB", kind, label, maxImageBytes>>20)
		}
		if !binary && !utf8.Valid(data) {
			return nil, http.StatusUnsupportedMediaType, fmt.Sprintf("text file %q is not valid UTF-8 text", label)
		}
		files = append(files, messageFile{n: up.N, name: wsinbox.CleanTextFileName(up.Name), data: data, size: len(data), binary: binary})
	}
	for _, ref := range refs {
		if !validName(ref.Ref) {
			return nil, http.StatusBadRequest, fmt.Sprintf("attachment %q is not a %s of this session", ref.Ref, kind)
		}
		files = append(files, messageFile{n: ref.N, name: wsinbox.CleanTextFileName(ref.Name), ref: ref.Ref, binary: binary})
	}
	return files, http.StatusOK, ""
}

// A client restoring a cancelled send can check the session suffix but
// cannot verify the daemon's cache root. Reserve matching top-level tags for
// the daemon even when the page supplies a fake root or Windows separators.
func targetsSessionFile(attachDir, replyID, path string) bool {
	if _, ok := wsinbox.BinAttachmentName(attachDir, path); ok {
		return true
	}
	path = strings.ReplaceAll(path, `\`, "/")
	name := filepath.Base(path)
	return wsinbox.ValidBinaryAttachmentName(name) && strings.HasSuffix(path, "/sessions/"+replyID+"/inbox/attachments/"+name)
}

func validateFilePairing(dir, replyID, text string, texts, binaries []messageFile) error {
	if len(texts)+len(binaries) == 0 && !strings.Contains(text, `<file id="#`) {
		return nil
	}
	parts := wsinbox.ParseTextBlocks(text)
	textNums := map[int]bool{}
	for _, part := range parts {
		if part.TextRef != nil {
			textNums[part.TextRef.Num] = true
		}
		if part.BinFile != nil && targetsSessionFile(wsinbox.AttachmentsDir(dir), replyID, part.BinFile.Path) {
			return fmt.Errorf("use files or fileRefs to attach a binary file")
		}
	}
	check := func(files []messageFile, kind string, seen map[int]bool) error {
		for _, file := range files {
			n := file.n
			if n < 1 || n > 9999 {
				return fmt.Errorf("%s attachment number %d is invalid", kind, n)
			}
			if seen[n] {
				return fmt.Errorf("%s attachment #%d given twice", kind, n)
			}
			seen[n] = true
			marker := fmt.Sprintf("[%s #%d]", kind, n)
			if !slices.ContainsFunc(parts, func(p wsinbox.TextBlockPart) bool {
				return p.TextRef == nil && p.TextFile == nil && p.BinFile == nil && strings.Contains(p.Text, marker)
			}) {
				return fmt.Errorf("%s attachment #%d has no %s marker", kind, n, marker)
			}
		}
		return nil
	}
	if err := check(texts, "Text", textNums); err != nil {
		return err
	}
	return check(binaries, "File", map[int]bool{})
}

// resolveRef runs under inboxMu before the sweep. Only text previews need
// the body. Reusing a binary attachment never reads its contents.
func (file *messageFile) resolveRef(attachDir string) (int, string) {
	file.path = filepath.Join(attachDir, file.ref)
	f, info, ok := openAttachment(file.path)
	if !ok {
		return http.StatusBadRequest, fmt.Sprintf("attachment %q no longer exists: attach the file again", file.ref)
	}
	defer f.Close()
	if info.Size() > maxImageBytes {
		return http.StatusRequestEntityTooLarge, fmt.Sprintf("file %q is larger than %d MiB", file.ref, maxImageBytes>>20)
	}
	if file.binary {
		file.size = int(info.Size())
		return http.StatusOK, ""
	}
	data, err := io.ReadAll(io.LimitReader(f, maxImageBytes+1))
	if err != nil {
		return http.StatusInternalServerError, "could not read the text attachment"
	}
	if len(data) > maxImageBytes {
		return http.StatusRequestEntityTooLarge, fmt.Sprintf("text file %q is larger than %d MiB", file.ref, maxImageBytes>>20)
	}
	if !utf8.Valid(data) {
		return http.StatusUnsupportedMediaType, fmt.Sprintf("text file %q is not valid UTF-8 text", file.ref)
	}
	file.data = data
	return http.StatusOK, ""
}

// writeAttachments uses a single upload ID and consecutive indices across
// images, text and binary files. Even on failure, written lists exactly the
// files this request created, so the caller can roll back through Send.
func writeAttachments(attachDir string, images []decodedImage, files []messageFile) (written []string, err error) {
	if len(images) == 0 && !slices.ContainsFunc(files, func(f messageFile) bool { return f.ref == "" }) {
		return nil, nil
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return nil, err
	}
	uploadID := hex.EncodeToString(buf[:])
	if err := os.MkdirAll(attachDir, 0o700); err != nil {
		return nil, err
	}
	writeOne := func(ext string, data []byte) (string, error) {
		path := filepath.Join(attachDir, fmt.Sprintf("%s-%d.%s", uploadID, len(written)+1, ext))
		f, err := wsstate.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return "", err
		}
		written = append(written, path)
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return path, err
	}
	for _, img := range images {
		if _, err := writeOne(img.ext, img.data); err != nil {
			return written, err
		}
	}
	for i := range files {
		file := &files[i]
		if file.ref != "" {
			continue
		}
		ext := "txt"
		if file.binary {
			ext = "bin"
		}
		file.path, err = writeOne(ext, file.data)
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

// appendFileBlocks preserves text-before-binary ordering, sorting each
// independent sequence by marker number. Both serializers include the two
// separator bytes in their 4096-byte reserve.
func appendFileBlocks(text string, files []messageFile) (string, error) {
	if len(files) == 0 {
		return text, nil
	}
	slices.SortFunc(files, func(a, b messageFile) int {
		if a.binary != b.binary {
			if a.binary {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.n, b.n)
	})
	var out strings.Builder
	out.WriteString(strings.TrimRight(text, "\r\n"))
	for _, file := range files {
		var block string
		var err error
		if file.binary {
			block, err = wsinbox.BinFileBlock(file.n, file.name, file.path, file.size)
		} else {
			block, err = wsinbox.TextFileBlock(file.n, file.name, file.path, file.data)
		}
		if err != nil {
			return "", err
		}
		if out.Len() > 0 {
			out.WriteString("\n\n")
		}
		out.WriteString(block)
	}
	return out.String(), nil
}

// imageUpload is one new image: the browser's file name, used in refusals
// and routing metadata, the file's bytes as standard base64, and its image
// number (0, or absent, lets the inbox number it).
type imageUpload struct {
	Name string `json:"name"`
	Data string `json:"data"`
	N    int    `json:"n"`
}

// decodedImage is an upload that passed the checks, with its sniffed type
// and that type's extension.
type decodedImage struct {
	name, mime, ext string
	data            []byte
	n               int
}

// sniffedExt maps the content types the route accepts, as
// http.DetectContentType sniffs them, to the file extension it writes: the
// formats both hosts' read tools open as images.
var sniffedExt = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/gif":  "gif",
	"image/webp": "webp",
}

// imageMIME is the content type of a stored image attachment, by the
// extension its write gave it.
func imageMIME(name string) string {
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	for mime, e := range sniffedExt {
		if e == ext {
			return mime
		}
	}
	return ""
}

// decodeImage checks one new image: valid base64, at most maxImageBytes
// decoded, and content that sniffs as one of sniffedExt's types, whatever
// the browser labelled it.
func decodeImage(up imageUpload) (decodedImage, int, string) {
	label := up.Name
	if len(label) > 80 {
		label = label[:80]
	}
	if base64.StdEncoding.DecodedLen(len(up.Data)) > maxImageBytes+2 {
		return decodedImage{}, http.StatusRequestEntityTooLarge, fmt.Sprintf("image %q is larger than %d MiB", label, maxImageBytes>>20)
	}
	data, err := base64.StdEncoding.DecodeString(up.Data)
	if err != nil || len(data) == 0 {
		return decodedImage{}, http.StatusBadRequest, fmt.Sprintf("image %q is not valid base64 data", label)
	}
	if len(data) > maxImageBytes {
		return decodedImage{}, http.StatusRequestEntityTooLarge, fmt.Sprintf("image %q is larger than %d MiB", label, maxImageBytes>>20)
	}
	mime := http.DetectContentType(data)
	ext, ok := sniffedExt[mime]
	if !ok {
		return decodedImage{}, http.StatusUnsupportedMediaType, fmt.Sprintf("image %q is not a PNG, JPEG, GIF, or WebP image", label)
	}
	return decodedImage{name: wsinbox.CleanTextFileName(up.Name), mime: mime, ext: ext, data: data, n: up.N}, http.StatusOK, ""
}
