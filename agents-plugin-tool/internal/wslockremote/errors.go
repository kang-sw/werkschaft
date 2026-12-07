package wslockremote

import "errors"

// ErrAccessDenied means the target host refused authority to fence a domain.
// Dashboard callers map it to uac_elevation_required.
var ErrAccessDenied = errors.New("remote lock access denied")
