package wslockremote

import "errors"

// ErrAccessDenied means the target host refused authority to fence a domain.
// Dashboard callers map it to uac_elevation_required.
var ErrAccessDenied = errors.New("remote lock access denied")

// ErrFenceNotFound means the remote worker found no domain for the requested
// fence. Missing local files or transport failures never establish this proof.
var ErrFenceNotFound = errors.New("remote fence domain not found")
