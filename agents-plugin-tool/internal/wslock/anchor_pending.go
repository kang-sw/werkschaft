package wslock

import "errors"

// startAnchor is replaced by the per-platform anchor implementations.
func startAnchor(string, AnchorSpec, StartDomainOptions) (Anchor, string, error) {
	return nil, "", errors.New("wslock: anchors are not implemented on this platform")
}
