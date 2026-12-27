//go:build windows

package wsdashboard

import (
	"fmt"
	"os"
	"runtime"

	"golang.org/x/sys/windows"
)

// modelLinkFileIDFlags are the file system flags with which os.File.ReadDir
// reads each entry's file ID along with its name, so os.SameFile on the
// entry's Info compares identities without opening the file by name.
const modelLinkFileIDFlags = windows.FILE_SUPPORTS_OBJECT_IDS | windows.FILE_SUPPORTS_OPEN_BY_FILE_ID

// modelLinkVolume is the destination's volume for one link walk. Hard links
// never cross volumes, so only protected roots on that volume are walked.
type modelLinkVolume struct {
	query  modelVolumeQuery
	serial uint32
}

// prove reads the destination volume once, from the already open handle,
// and refuses a file system whose directory entries carry no file IDs.
func (v *modelLinkVolume) prove(file *os.File, query modelVolumeQuery) error {
	if query == nil {
		query = queryModelVolume
	}
	v.query = query
	serial, flags, err := query(file)
	if err != nil {
		return modelLinkUnproven(fmt.Sprintf("cannot read the destination volume's file system capabilities: %v", err))
	}
	if flags&modelLinkFileIDFlags != modelLinkFileIDFlags {
		return modelLinkUnproven("the destination volume's file system does not report file IDs for directory entries, so its hard links cannot be compared")
	}
	v.serial = serial
	return nil
}

// holds reports whether an opened protected root directory lies on the
// destination's volume. A root whose volume cannot be read is unproven.
func (v *modelLinkVolume) holds(dir *os.File) (bool, error) {
	serial, _, err := v.query(dir)
	if err != nil {
		return false, modelLinkUnproven(fmt.Sprintf("cannot read the volume of protected directory %s: %v", dir.Name(), err))
	}
	return serial == v.serial, nil
}

func queryModelVolume(file *os.File) (serial, flags uint32, err error) {
	err = windows.GetVolumeInformationByHandle(windows.Handle(file.Fd()), nil, 0, &serial, nil, &flags, nil, 0)
	runtime.KeepAlive(file)
	return serial, flags, err
}
