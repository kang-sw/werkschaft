package wsagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const (
	cloneStageRoot  = "clone-staging"
	cloneCreation   = "creation.jsonl"
	clonePublishing = "publishing.jsonl"
)

type cloneStageKey struct{}

// CloneStage owns the private copies for one synchronous Clone. The journal
// appends one digest per completed blob. Only numeric filenames are ever
// opened or removed, never paths read from a journal.
type CloneStage struct {
	owner      *conv
	dir        string
	dst        MigrationSessionRef
	blobs      []cloneBlob
	permission PermissionLevel
	strategy   strategyWriteMode
	label      string
	publishing bool
}

type cloneBlob struct {
	Name   string
	Digest string
}

// CloneStageFromContext returns the runner-owned stage during Clone copies.
// Move and direct store operations have no stage.
func CloneStageFromContext(ctx context.Context) *CloneStage {
	s, _ := ctx.Value(cloneStageKey{}).(*CloneStage)
	return s
}

func (s *CloneStage) begin(r *Runner, rec Record) error {
	s.dst = MigrationSessionRef{ReplyID: rec.ReplyID, WSKey: rec.WSKey, Root: rec.Root}
	r.mu.Lock()
	_, closed := r.closedRecordLocked(rec.ReplyID)
	used := closed || r.convs[rec.ReplyID] != nil || r.parked[rec.ReplyID]
	r.mu.Unlock()
	if used || r.provisionalMigrationDestination(rec.ReplyID) || r.migrationRecoveryPending(rec.ReplyID) {
		return os.ErrExist
	}
	if err := r.checkFreshClone(s.dst); err != nil {
		return err
	}
	root := filepath.Join(r.opts.Dir, cloneStageRoot)
	if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := cloneDirectory(root); err != nil {
		return err
	}
	s.dir = filepath.Join(root, rec.ReplyID)
	if err := os.Mkdir(s.dir, 0700); err != nil {
		return err
	}
	return s.appendManifest(s.dst, os.O_CREATE|os.O_EXCL)
}

func cloneDirectory(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("expected clone directory %s", path)
	}
	return nil
}

func (s *CloneStage) appendManifest(entry any, flags int) error {
	path := filepath.Join(s.dir, cloneCreation)
	if flags == os.O_APPEND {
		if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
			return errors.New("invalid clone creation journal")
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|flags, 0600)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(f).Encode(entry), f.Close())
}

// Write records one logical copy. The logical name never becomes a path.
func (s *CloneStage) Write(name string, write func(io.Writer) error) error {
	if s.publishing || name == "" {
		return errors.New("invalid clone stage write")
	}
	if err := s.checkDir(); err != nil {
		return err
	}
	path := filepath.Join(s.dir, strconv.Itoa(len(s.blobs)))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	digest := sha256.New()
	if err := errors.Join(write(io.MultiWriter(f, digest)), f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	blob := cloneBlob{Name: name, Digest: hex.EncodeToString(digest.Sum(nil))}
	if err := s.appendManifest(blob, os.O_APPEND); err != nil {
		return err
	}
	s.blobs = append(s.blobs, blob)
	return nil
}

// Install visits the verified private copies in their original order. The
// caller must install them without replacing any existing destination.
func (s *CloneStage) Install(dst MigrationSessionRef, fn func(name, path string) error) error {
	if !s.publishing || s.dst != dst {
		return errors.New("clone publication identity changed")
	}
	if err := s.checkDir(); err != nil {
		return err
	}
	for i, blob := range s.blobs {
		path := filepath.Join(s.dir, strconv.Itoa(i))
		if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
			return errors.New("invalid staged copy")
		}
		if err := fn(blob.Name, path); err != nil {
			return err
		}
	}
	return nil
}

func (s *CloneStage) checkDir() error {
	if err := cloneDirectory(filepath.Dir(s.dir)); err != nil {
		return err
	}
	return cloneDirectory(s.dir)
}

func openCloneFile(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("irregular clone file %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		_ = f.Close()
		return nil, fmt.Errorf("clone file changed %s", path)
	}
	return f, nil
}

func (s *CloneStage) verify(manifest string) error {
	if err := s.checkDir(); err != nil {
		return err
	}
	f, err := openCloneFile(filepath.Join(s.dir, manifest))
	if err != nil {
		return err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var dst MigrationSessionRef
	if err := dec.Decode(&dst); err != nil {
		return err
	}
	if dst.WSKey == "" || wsmailbox.ReplyID(dst.WSKey) != dst.ReplyID || dst.ReplyID != filepath.Base(s.dir) || !filepath.IsAbs(dst.Root) {
		return errors.New("invalid clone manifest identity")
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	var blobs []cloneBlob
	for {
		var blob cloneBlob
		err := dec.Decode(&blob)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		file, err := openCloneFile(filepath.Join(s.dir, strconv.Itoa(len(blobs))))
		if err != nil {
			return err
		}
		digest := sha256.New()
		_, err = io.Copy(digest, file)
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
		if blob.Name == "" || blob.Digest != hex.EncodeToString(digest.Sum(nil)) {
			return errors.New("clone copy changed")
		}
		blobs = append(blobs, blob)
	}
	if len(entries) != len(blobs)+1 || s.dst.ReplyID != "" && (dst != s.dst || !slices.Equal(blobs, s.blobs)) {
		return errors.New("clone stage contents changed")
	}
	s.dst, s.blobs = dst, blobs
	return nil
}

// Rename before installing anything. Even an old runner that opens, edits
// and then purges a published clone cannot turn this back into a creation.
func (s *CloneStage) markPublishing() error {
	if err := s.verify(cloneCreation); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(s.dir, cloneCreation), filepath.Join(s.dir, clonePublishing)); err != nil {
		return err
	}
	s.publishing = true
	return nil
}

func (s *CloneStage) removeVerified(manifest string) error {
	if err := s.checkDir(); err != nil {
		return err
	}
	for i := range s.blobs {
		if err := os.Remove(filepath.Join(s.dir, strconv.Itoa(i))); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(s.dir, manifest)); err != nil {
		return err
	}
	return os.Remove(s.dir)
}

func (s *CloneStage) discard() error {
	if s.publishing {
		return nil
	} // ambiguous until manually reconciled
	if err := s.verify(cloneCreation); err != nil {
		return err
	}
	return s.removeVerified(cloneCreation)
}

func (r *Runner) recoverCloneStages() {
	root := filepath.Join(r.opts.Dir, cloneStageRoot)
	if err := cloneDirectory(root); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(r.opts.Log, "agent: clone staging: %v\n", err)
		}
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent: list clone stages: %v\n", err)
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !wsdashboard.ValidReplyID(entry.Name()) {
			continue
		}
		s := CloneStage{dir: filepath.Join(root, entry.Name())}
		// Never delete final paths. A publishing journal may outlive both
		// publication and purge, so absence of a session is not cleanup proof.
		err := s.verify(cloneCreation)
		if err == nil {
			err = r.checkFreshClone(s.dst)
		}
		if err == nil {
			err = s.removeVerified(cloneCreation)
		}
		if err != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: retained ambiguous clone stage: %v\n", entry.Name(), err)
		}
	}
}
