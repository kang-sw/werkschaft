package wsdashboard

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode"
)

// marketplaceInstallKind distinguishes the two marketplace install surfaces.
// Policy is selected exclusively from this caller-side kind, never from
// manifest or request fields.
type marketplaceInstallKind int

const (
	marketplaceInstallKindCompanion marketplaceInstallKind = iota
	marketplaceInstallKindExtension
)

// marketplacePolicy governs how an install pipeline validates and extracts an
// entry's tree.
type marketplacePolicy struct {
	allowFlatAssetsOnly bool
	allowCodeTree       bool
	requireTrustConsent bool
}

func marketplacePolicyForKind(kind marketplaceInstallKind) marketplacePolicy {
	switch kind {
	case marketplaceInstallKindCompanion:
		return marketplacePolicy{
			allowFlatAssetsOnly: true,
			allowCodeTree:       false,
			requireTrustConsent: false,
		}
	case marketplaceInstallKindExtension:
		return marketplacePolicy{
			allowFlatAssetsOnly: false,
			allowCodeTree:       true,
			requireTrustConsent: true,
		}
	default:
		// Fail closed to the strictest flat-asset policy.
		return marketplacePolicy{allowFlatAssetsOnly: true}
	}
}

// Limits for code-extension trees extracted from zip archives or cloned Git
// repositories. Variables so tests can lower them.
var (
	extensionTreeEntryMax = 1024
	extensionFileByteCap  = 16 << 20 // 16 MiB per file
	extensionTreeByteCap  = 32 << 20 // 32 MiB total per extension
)

const (
	extensionMaxInstalled        = 32
	extensionMarketplaceEntryMax = 64
)

// extensionFileTree is a fully validated in-memory code tree ready for manifest
// validation and atomic staging. Every relative path is slash-separated, clean,
// regular-file-only, case-fold unique, and Windows-safe.
type extensionFileTree struct {
	files      map[string][]byte
	modes      map[string]fs.FileMode // normalized to 0o644 or 0o755
	names      []string               // sorted relative file paths
	totalBytes int
}

func normalizeExtensionFileMode(mode fs.FileMode) fs.FileMode {
	if mode.Perm()&0o111 != 0 {
		return 0o755
	}
	return 0o644
}

// revision returns a deterministic content hash (64 lowercase hex) over every
// file path and content in the tree using length-framed hashing.
func (t *extensionFileTree) revision() string {
	h := sha256.New()
	for _, name := range t.names {
		var nlen [8]byte
		binary.BigEndian.PutUint64(nlen[:], uint64(len(name)))
		_, _ = h.Write(nlen[:])
		_, _ = h.Write([]byte(name))
		hashCompanionPart(h, t.files[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// validateExtensionRelPath validates one slash-separated relative file path
// inside an extension tree, checking path cleanliness, Windows reserved names
// and trailing dots/spaces on every segment, case-insensitive collisions across
// files and directories, and reserved host filenames.
func validateExtensionRelPath(
	rel string,
	seenFolded map[string]string,
	seenDirs map[string]struct{},
	seenFiles map[string]struct{},
) error {
	if len(rel) > companionArchivePathMax {
		return fmt.Errorf("path exceeds %d bytes", companionArchivePathMax)
	}
	if strings.ContainsAny(rel, "\\\x00") {
		return errors.New("path must not contain backslashes or NUL")
	}
	if err := companionRelativePath(rel); err != nil {
		return err
	}
	if rel == "." {
		return errors.New("path must name a file")
	}
	if strings.EqualFold(rel, companionSidecarName) {
		return fmt.Errorf("%s is reserved for the installer receipt", companionSidecarName)
	}
	segments := strings.Split(rel, "/")
	var dirPrefix strings.Builder
	for i, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return errors.New("path contains an invalid segment")
		}
		if seg == ".git" {
			return errors.New(".git entries are not allowed inside an extension")
		}
		for _, r := range seg {
			if unicode.IsControl(r) {
				return errors.New("path must not contain control characters")
			}
		}
		if strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return errors.New("path segment must not end with a space or dot")
		}
		if companionReservedName(seg) {
			return errors.New("path contains a reserved device name")
		}
		if i < len(segments)-1 {
			if dirPrefix.Len() > 0 {
				dirPrefix.WriteByte('/')
			}
			dirPrefix.WriteString(seg)
			dirPath := dirPrefix.String()
			dirLower := strings.ToLower(dirPath)
			if _, isFile := seenFiles[dirLower]; isFile {
				return errors.New("path collides with a file of the same name")
			}
			if prev, exists := seenFolded[dirLower]; exists && prev != dirPath {
				return errors.New("directory names must not differ only by case")
			}
			seenFolded[dirLower] = dirPath
			seenDirs[dirLower] = struct{}{}
		}
	}
	lower := strings.ToLower(rel)
	if _, isDir := seenDirs[lower]; isDir {
		return errors.New("file path collides with a directory of the same name")
	}
	if _, exists := seenFolded[lower]; exists {
		return errors.New("file names must not differ only by case")
	}
	seenFolded[lower] = rel
	seenFiles[lower] = struct{}{}
	return nil
}

// extractExtensionZipTree validates and reads an extension code tree from a
// zip archive under policy. Only allowCodeTree may extract code trees.
func extractExtensionZipTree(a *companionArchive, id, prefix string, policy marketplacePolicy) (*extensionFileTree, error) {
	if !policy.allowCodeTree || policy.allowFlatAssetsOnly {
		return nil, companionFail(id, "", "installer policy does not permit code trees")
	}
	tree := &extensionFileTree{files: map[string][]byte{}, modes: map[string]fs.FileMode{}}
	seenFolded := map[string]string{}
	seenDirs := map[string]struct{}{}
	seenFiles := map[string]struct{}{}
	count := 0
	self := strings.TrimSuffix(prefix, "/")
	for _, name := range a.names {
		if prefix != "" && (name == self || !strings.HasPrefix(name, prefix)) {
			continue
		}
		if count++; count > extensionTreeEntryMax {
			return nil, companionFail(id, "", "extension tree holds more than %d entries", extensionTreeEntryMax)
		}
		if _, isDir := a.dirs[name]; isDir {
			continue
		}
		rel := name[len(prefix):]
		f := a.files[name]
		mode := f.Mode()
		if mode&fs.ModeSymlink != 0 {
			return nil, companionFail(id, rel, "symbolic links are not allowed")
		}
		if !mode.IsRegular() {
			return nil, companionFail(id, rel, "only regular files are allowed")
		}
		if err := validateExtensionRelPath(rel, seenFolded, seenDirs, seenFiles); err != nil {
			return nil, companionFail(id, rel, "%s", err.Error())
		}
		remaining := extensionTreeByteCap - tree.totalBytes
		if remaining <= 0 {
			return nil, companionFail(id, rel, "extension tree byte limit exceeded")
		}
		limit := min(extensionFileByteCap, remaining)
		data, err := a.read(f, limit)
		if errors.Is(err, errCompanionFileLimit) {
			if remaining < extensionFileByteCap {
				return nil, companionFail(id, rel, "extension tree byte limit exceeded")
			}
			return nil, companionFail(id, rel, "file byte limit exceeded")
		}
		if err != nil {
			return nil, companionFail(id, rel, "%s", err.Error())
		}
		tree.files[rel] = data
		tree.modes[rel] = normalizeExtensionFileMode(mode)
		tree.names = append(tree.names, rel)
		tree.totalBytes += len(data)
	}
	sort.Strings(tree.names)
	return tree, nil
}

// extractExtensionDirTree validates and reads an extension code tree from a
// local directory (such as a shallow Git clone) using the exact same path,
// symlink, reserved-name, case-fold, file-count, byte-cap, and long-path rules
// as extractExtensionZipTree.
func extractExtensionDirTree(rootDir, id, subPath string, policy marketplacePolicy, inflate *companionInflate) (*extensionFileTree, error) {
	if !policy.allowCodeTree || policy.allowFlatAssetsOnly {
		return nil, companionFail(id, "", "installer policy does not permit code trees")
	}
	if inflate == nil {
		inflate = newCompanionInflate()
	}
	targetRoot := rootDir
	if subPath != "" {
		if len(subPath) > companionArchivePathMax || strings.ContainsAny(subPath, "\\\x00") || companionRelativePath(subPath) != nil || subPath == "." {
			return nil, companionFail(id, subPath, "path must be a clean relative directory")
		}
		// Walk each segment of subPath with Lstat so a symlink inside the
		// cloned repo cannot escape the repository root.
		cur := rootDir
		for _, seg := range strings.Split(subPath, "/") {
			if seg == ".git" || companionReservedName(seg) {
				return nil, companionFail(id, subPath, "path contains a disallowed segment")
			}
			cur = filepath.Join(cur, seg)
			info, err := os.Lstat(extensionOSPath(cur))
			if err != nil {
				return nil, companionFail(id, subPath, "extension path does not exist")
			}
			if info.Mode()&fs.ModeSymlink != 0 || info.Mode().Type() != fs.ModeDir {
				return nil, companionFail(id, subPath, "extension path must be a plain directory")
			}
		}
		targetRoot = cur
	}
	rootInfo, err := os.Lstat(extensionOSPath(targetRoot))
	if err != nil || rootInfo.Mode()&fs.ModeSymlink != 0 || rootInfo.Mode().Type() != fs.ModeDir {
		return nil, companionFail(id, subPath, "extension path must be a plain directory")
	}

	tree := &extensionFileTree{files: map[string][]byte{}, modes: map[string]fs.FileMode{}}
	seenFolded := map[string]string{}
	seenDirs := map[string]struct{}{}
	seenFiles := map[string]struct{}{}
	count := 0

	var walk func(absDir, relPrefix string) error
	walk = func(absDir, relPrefix string) error {
		entries, err := os.ReadDir(extensionOSPath(absDir))
		if err != nil {
			return companionFail(id, relPrefix, "cannot read directory")
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			name := entry.Name()
			// Ignore top-level .git only when walking the repository root itself.
			if relPrefix == "" && subPath == "" && name == ".git" {
				continue
			}
			rel := name
			if relPrefix != "" {
				rel = relPrefix + "/" + name
			}
			if count++; count > extensionTreeEntryMax {
				return companionFail(id, "", "extension tree holds more than %d entries", extensionTreeEntryMax)
			}
			fullPath := filepath.Join(absDir, name)
			info, err := os.Lstat(extensionOSPath(fullPath))
			if err != nil {
				return companionFail(id, rel, "cannot inspect entry")
			}
			mode := info.Mode()
			if mode&fs.ModeSymlink != 0 {
				return companionFail(id, rel, "symbolic links are not allowed")
			}
			if mode.IsDir() {
				if mode.Type() != fs.ModeDir {
					return companionFail(id, rel, "only plain directories are allowed")
				}
				if len(rel) > companionArchivePathMax {
					return companionFail(id, rel, "path exceeds %d bytes", companionArchivePathMax)
				}
				if name == ".git" {
					return companionFail(id, rel, ".git entries are not allowed inside an extension")
				}
				for _, r := range name {
					if unicode.IsControl(r) {
						return companionFail(id, rel, "path must not contain control characters")
					}
				}
				if strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
					return companionFail(id, rel, "path segment must not end with a space or dot")
				}
				if companionReservedName(name) {
					return companionFail(id, rel, "path contains a reserved device name")
				}
				dirLower := strings.ToLower(rel)
				if _, isFile := seenFiles[dirLower]; isFile {
					return companionFail(id, rel, "path collides with a file of the same name")
				}
				if prev, exists := seenFolded[dirLower]; exists && prev != rel {
					return companionFail(id, rel, "directory names must not differ only by case")
				}
				seenFolded[dirLower] = rel
				seenDirs[dirLower] = struct{}{}
				if err := walk(fullPath, rel); err != nil {
					return err
				}
				continue
			}
			if !mode.IsRegular() {
				return companionFail(id, rel, "only regular files are allowed")
			}
			if err := validateExtensionRelPath(rel, seenFolded, seenDirs, seenFiles); err != nil {
				return companionFail(id, rel, "%s", err.Error())
			}
			if inflate.left <= 0 {
				return companionFail(id, rel, "install operation byte limit exceeded")
			}
			remaining := extensionTreeByteCap - tree.totalBytes
			if remaining <= 0 {
				return companionFail(id, rel, "extension tree byte limit exceeded")
			}
			allowed := min(extensionFileByteCap, remaining, inflate.left)
			if info.Size() > int64(allowed) {
				switch {
				case allowed == remaining && remaining < extensionFileByteCap && remaining <= inflate.left:
					return companionFail(id, rel, "extension tree byte limit exceeded")
				case allowed == inflate.left && inflate.left < extensionFileByteCap:
					return companionFail(id, rel, "install operation byte limit exceeded")
				default:
					return companionFail(id, rel, "file byte limit exceeded")
				}
			}
			data, err := readRegularFileBounded(extensionOSPath(fullPath), allowed)
			if err != nil {
				if errors.Is(err, errCompanionFileLimit) {
					if allowed == remaining && remaining < extensionFileByteCap {
						return companionFail(id, rel, "extension tree byte limit exceeded")
					}
					if allowed == inflate.left && inflate.left < extensionFileByteCap {
						return companionFail(id, rel, "install operation byte limit exceeded")
					}
					return companionFail(id, rel, "file byte limit exceeded")
				}
				return companionFail(id, rel, "%s", err.Error())
			}
			inflate.left -= min(len(data), inflate.left)
			tree.files[rel] = data
			tree.modes[rel] = normalizeExtensionFileMode(mode)
			tree.names = append(tree.names, rel)
			tree.totalBytes += len(data)
		}
		return nil
	}

	if err := walk(targetRoot, ""); err != nil {
		return nil, err
	}
	sort.Strings(tree.names)
	return tree, nil
}

func readRegularFileBounded(osPath string, limit int) ([]byte, error) {
	f, err := os.Open(osPath)
	if err != nil {
		return nil, errors.New("cannot open file")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("only regular files are allowed")
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, errors.New("cannot read file")
	}
	if len(data) > limit {
		return nil, errCompanionFileLimit
	}
	return data, nil
}

// extensionOSPath applies Windows extended-length path conversion on Windows
// when the cleaned absolute path reaches the MAX_PATH threshold. On non-Windows
// hosts it returns p unchanged.
func extensionOSPath(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return companionExtendedPath(abs)
}
