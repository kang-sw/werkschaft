package wsstate

import "os"

// DirStamp is a restart-safe directory validation stamp (no extra file opens).
type DirStamp struct {
	Mode     uint32
	Size     int64
	MtimeNS  int64
	Identity string
}

// DirStampOf captures listing metadata. An unavailable identity never matches.
func DirStampOf(info os.FileInfo) DirStamp {
	if info == nil || !info.IsDir() {
		return DirStamp{}
	}
	id := dirIdentity(info)
	if id == "" {
		return DirStamp{}
	}
	return DirStamp{uint32(info.Mode()), info.Size(), info.ModTime().UnixNano(), id}
}

// MatchDirStamp compares the same evidence as SameDirMetadata.
func MatchDirStamp(stamp DirStamp, info os.FileInfo) bool {
	return stamp.Identity != "" && stamp == DirStampOf(info)
}
