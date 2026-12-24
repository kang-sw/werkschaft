//go:build windows

package wssecret

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dpapiProtector wraps the master key with CryptProtectData under the
// current user profile, with the keyring salt as entropy and UI forbidden so
// a headless daemon never prompts.
type dpapiProtector struct{}

// SystemProtector returns this host's protector: Windows DPAPI. A DPAPI
// failure is an error, never a fallback to salt-only.
func SystemProtector() Protector { return dpapiProtector{} }

func (dpapiProtector) scheme() (string, error) { return ProtectorDPAPI, nil }

func (dpapiProtector) wrap(scheme string, dek, salt, _ []byte) ([]byte, []byte, error) {
	if scheme != ProtectorDPAPI {
		return nil, nil, errForeignProtector
	}
	wrapped, err := dpapiCall(true, dek, salt)
	return nil, wrapped, err
}

func (dpapiProtector) unwrap(scheme string, salt, nonce, wrapped, _ []byte) ([]byte, error) {
	if scheme != ProtectorDPAPI {
		return nil, errForeignProtector
	}
	if len(nonce) != 0 || len(wrapped) == 0 {
		return nil, errUnwrapFailed
	}
	dek, err := dpapiCall(false, wrapped, salt)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnwrapFailed, err)
	}
	if len(dek) != keySize {
		clear(dek)
		return nil, errUnwrapFailed
	}
	return dek, nil
}

func dataBlob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

// dpapiCall protects or unprotects in, copying the result out of the
// LocalAlloc buffer, which it zeroes and frees.
func dpapiCall(protect bool, in, entropy []byte) ([]byte, error) {
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(dataBlob(in), nil, dataBlob(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(dataBlob(in), nil, dataBlob(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	if out.Data == nil {
		return nil, errUnwrapFailed
	}
	buf := unsafe.Slice(out.Data, out.Size)
	result := make([]byte, len(buf))
	copy(result, buf)
	clear(buf)
	_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return result, nil
}
