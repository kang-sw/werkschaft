//go:build !windows

package wsdashboard

import "os"

// modelLinkVolume needs no volume check here: directory entries are compared
// by device and inode, and every protected root is walked.
type modelLinkVolume struct{}

func (*modelLinkVolume) prove(*os.File, modelVolumeQuery) error { return nil }

func (*modelLinkVolume) holds(*os.File) (bool, error) { return true, nil }
