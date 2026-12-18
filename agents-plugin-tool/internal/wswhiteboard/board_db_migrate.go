package wswhiteboard

// Migration stages the type-4 SQLite recovery store; the repository source is
// only ever read. The daemon's admission guard serializes this against legacy GC.
import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// MigrateLegacyBoardDir copies a repository board once into daemon-owned cache.
// Existing cache authority always wins, including over an unreadable source.
func MigrateLegacyBoardDir(legacyDir, cacheDir string, opts BoardDBOptions) (bool, error) {
	if legacyDir == "" || cacheDir == "" {
		return false, fmt.Errorf("whiteboard migration: source and cache directories are required")
	}
	if _, err := os.Lstat(cacheDir); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	info, err := os.Lstat(legacyDir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || unsafeMode(info.Mode()) {
		return false, fmt.Errorf("whiteboard migration: unsafe source directory %s", legacyDir)
	}
	if present, err := boardAuthorityPresent(legacyDir); err != nil || !present {
		return false, err
	}
	// Validate before reading authority (including pending.json): no source
	// entry may redirect a read outside this tree.
	if err := verifyMigrationTree(legacyDir); err != nil {
		return false, err
	}
	parentDir, boardID := filepath.Dir(cacheDir), filepath.Base(cacheDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return false, err
	}
	entries, err := os.ReadDir(parentDir)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if id, ok := migrateStagingBoardID(entry.Name()); ok && id == boardID {
			path := filepath.Join(parentDir, entry.Name())
			info, err := os.Lstat(path)
			if err != nil {
				return false, err
			}
			if info.IsDir() && !unsafeMode(info.Mode()) && plainTree(path) {
				if err := os.RemoveAll(path); err != nil {
					return false, err
				}
			}
		}
	}
	nonce, err := randomHexNonce()
	if err != nil {
		return false, err
	}
	stagingDir := filepath.Join(parentDir, "."+boardID+".migrate-"+nonce)
	if err := os.Mkdir(stagingDir, 0o755); err != nil {
		return false, err
	}
	keepStaging := false
	defer func() {
		if !keepStaging {
			_ = os.RemoveAll(stagingDir)
		}
	}()
	dbExists := false
	if _, err := os.Lstat(filepath.Join(legacyDir, boardDBName)); err == nil {
		dbExists = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	stagedSentinel := false
	if dbExists {
		if err := copyRegularFileVerified(filepath.Join(legacyDir, boardDBName), filepath.Join(stagingDir, boardDBName)); err != nil {
			return false, err
		}
		for _, name := range []string{boardDBName + "-wal", boardDBName + "-shm", boardDBName + "-journal", "pending.json"} {
			if err := copyOptionalMigrationFile(legacyDir, stagingDir, name); err != nil {
				return false, err
			}
		}
		stagedSentinel, err = boardHasSentinel(legacyDir)
		if err != nil {
			return false, err
		}
	}
	if !dbExists || !stagedSentinel {
		if err := copyLegacyMigrationFiles(legacyDir, stagingDir, !dbExists); err != nil {
			return false, err
		}
	}
	stageOpts := BoardDBOptions{Logf: opts.Logf, beforeSQLiteOpen: opts.beforeSQLiteOpen}
	if dbExists {
		board, err := openBoardDBHandle(stagingDir, stageOpts)
		if err != nil {
			return false, boardDBOpenError(filepath.Join(legacyDir, boardDBName), err, true)
		}
		loadErr := board.load()
		if loadErr == nil {
			if err := finishStagedMigration(board); err != nil {
				return false, err
			}
		} else {
			incomplete := false
			if !stagedSentinel {
				incomplete, _ = board.uncommitted()
			}
			if err := board.db.Close(); err != nil {
				return false, err
			}
			if !incomplete {
				return false, boardDBRollbackError(filepath.Join(legacyDir, boardDBName), loadErr.Error())
			}
			boardRemoveDBFiles(stagingDir)
			dbExists = false
		}
	}
	if !dbExists {
		if err := boardLegacyGuard(stagingDir); err != nil {
			return false, err
		}
		legacyStore := FolderStore{Dir: stagingDir}
		// Staging is not a live board and must never publish an incarnation.
		state, meta, err := legacyStore.loadWithoutIncarnation(nil)
		if err != nil || state == nil || meta == nil {
			return false, err
		}
		board, err := openBoardDBHandle(stagingDir, stageOpts)
		if err != nil {
			return false, boardDBOpenError(filepath.Join(stagingDir, boardDBName), err, false)
		}
		if err := board.importState(state, meta, legacyStore); err != nil {
			_ = board.db.Close()
			return false, err
		}
		if err := finishStagedMigration(board); err != nil {
			return false, err
		}
	}
	if err := removeStagedLegacyFiles(stagingDir); err != nil {
		return false, err
	}
	for _, name := range []string{boardDBName, "pending.json"} {
		if err := syncMigrationFile(filepath.Join(stagingDir, name)); err != nil {
			return false, err
		}
	}
	syncDirBestEffort(stagingDir)
	if opts.Observe != nil {
		opts.Observe("migrate-before-rename")
	}
	if opts.Fault != nil {
		if err := opts.Fault("migrate-crash-before-rename"); err != nil {
			keepStaging = true
			return false, err
		}
		if err := opts.Fault("migrate-before-rename"); err != nil {
			return false, err
		}
	}
	if err := os.Rename(stagingDir, cacheDir); err != nil {
		return false, fmt.Errorf("commit migrated whiteboard %s: %w", cacheDir, err)
	}
	keepStaging = true
	syncDirBestEffort(parentDir)
	return true, nil
}

func randomHexNonce() (string, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(nonce[:]), nil
}

func verifyMigrationTree(dir string) error {
	return filepath.WalkDir(dir, func(path string, _ os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if unsafeMode(info.Mode()) || !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("whiteboard migration: unsafe source entry %s", path)
		}
		return nil
	})
}

func copyRegularFileVerified(src, dst string) (err error) {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if unsafeMode(fi.Mode()) || !fi.Mode().IsRegular() {
		return fmt.Errorf("whiteboard migration: not a regular source file %s", src)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, in.Close()) }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, in)
	if copyErr == nil && n != fi.Size() {
		copyErr = fmt.Errorf("whiteboard migration: copied %d bytes from %s, expected %d", n, src, fi.Size())
	}
	if copyErr == nil {
		copyErr = out.Sync()
	}
	return errors.Join(copyErr, out.Close())
}

func copyPlainDirReadOnly(srcDir, dstDir string) error {
	info, err := os.Lstat(srcDir)
	if err != nil {
		return err
	}
	if !info.IsDir() || unsafeMode(info.Mode()) {
		return fmt.Errorf("whiteboard migration: unsafe source directory %s", srcDir)
	}
	if err := os.Mkdir(dstDir, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		src, dst := filepath.Join(srcDir, entry.Name()), filepath.Join(dstDir, entry.Name())
		info, err := os.Lstat(src)
		if err != nil {
			return err
		}
		if unsafeMode(info.Mode()) {
			return fmt.Errorf("whiteboard migration: unsafe source entry %s", src)
		}
		if info.IsDir() {
			err = copyPlainDirReadOnly(src, dst)
		} else {
			err = copyRegularFileVerified(src, dst)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func copyOptionalMigrationFile(srcDir, dstDir, name string) error {
	if _, err := os.Lstat(filepath.Join(srcDir, name)); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return copyRegularFileVerified(filepath.Join(srcDir, name), filepath.Join(dstDir, name))
}

func migrationLegacyName(name string) bool {
	return name == "meta.json" || name == "committed.json" || name == "_mockups" || name == "_rev" || folderDirID(name)
}

func copyLegacyMigrationFiles(srcDir, dstDir string, pending bool) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !migrationLegacyName(name) && !(pending && name == "pending.json") {
			continue
		}
		src, dst := filepath.Join(srcDir, name), filepath.Join(dstDir, name)
		info, err := os.Lstat(src)
		if err != nil {
			return err
		}
		if info.IsDir() {
			err = copyPlainDirReadOnly(src, dst)
		} else {
			err = copyRegularFileVerified(src, dst)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func finishStagedMigration(board *BoardDB) error {
	if _, err := board.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		_ = board.db.Close()
		return err
	}
	if err := os.WriteFile(filepath.Join(board.dir, "pending.json"), folderJSON(boardSentinel{SchemaVersion: boardSentinelSchemaVersion}), 0o644); err != nil {
		_ = board.db.Close()
		return err
	}
	err := syncMigrationFile(filepath.Join(board.dir, "pending.json"))
	return errors.Join(err, board.db.Close())
}

func removeStagedLegacyFiles(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if migrationLegacyName(entry.Name()) {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// Windows FlushFileBuffers requires a writable handle. Only staged cache
// files reach this helper; legacy sources always use os.Open.
func syncMigrationFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// Directory fsync is unavailable on some Windows filesystems. File fsync above
// remains mandatory; syncing directory entries is a best-effort durability aid.
func syncDirBestEffort(path string) {
	if f, err := os.Open(path); err == nil {
		_ = f.Sync()
		_ = f.Close()
	}
}
