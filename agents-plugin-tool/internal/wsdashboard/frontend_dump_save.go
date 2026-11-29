// Frontend dump disk save: POST /api/frontend-dump?save=1 writes the zip to
// the daemon user's Downloads folder and answers the path it wrote.
//
// Why a daemon-side save: a webview download is not observable from the page.
// The desktop shell silently drops a blob: download, and it only knows to save
// a dashboard-origin URL when the page is recognised as the desktop shell, so
// the page can claim "saved" with nothing on disk. A route that writes the file
// itself gives a truthful path (or a truthful error) on every shell, with or
// without a rebuilt desktop binary.
//
// Gate: the same as the in-memory echo (handleFrontendDump): a viewer on this
// machine (404 otherwise), the daemon's own Origin and no cross-site fetch
// (403), a zip body of at most frontendDumpMaxBytes, and a name matching
// frontendDumpNameRE. The request never names a directory: the folder is the
// daemon user's Downloads, the file is created exclusively (never
// overwritten; a taken name gets " (n)"), and one click writes one file. It
// runs on an explicit click, never on a poll or an interactive path.

package wsdashboard

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// frontendDumpSuffixMax bounds the " (n)" names tried before the save is refused.
const frontendDumpSuffixMax = 100

// frontendDumpDownloads names the folder a dump is saved to. A test replaces it.
var frontendDumpDownloads = func() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Downloads"), nil
}

// saveFrontendDump writes data to dir under name, or " (n)" before the
// extension when taken, and returns the path written. The file is created
// with O_EXCL so a concurrent save or an existing file is never overwritten;
// a failed write removes the partial file.
func saveFrontendDump(dir, name string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	stem := strings.TrimSuffix(name, ".zip")
	for n := 0; n <= frontendDumpSuffixMax; n++ {
		candidate := name
		if n > 0 {
			candidate = fmt.Sprintf("%s (%d).zip", stem, n)
		}
		path := filepath.Join(dir, candidate)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.Write(data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			_ = os.Remove(path)
			return "", werr
		}
		return path, nil
	}
	return "", errors.New("every candidate name is taken")
}

// answerFrontendDumpSave saves an already validated dump and writes the reply.
func answerFrontendDumpSave(w http.ResponseWriter, name string, body []byte) {
	dir, err := frontendDumpDownloads()
	if err != nil || dir == "" {
		http.Error(w, "downloads folder unavailable", http.StatusInternalServerError)
		return
	}
	path, err := saveFrontendDump(dir, name, body)
	if err != nil {
		// The error text carries absolute paths (the user's home); keep it out of the reply.
		http.Error(w, "could not save the dump", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "name": filepath.Base(path), "bytes": len(body)})
}
