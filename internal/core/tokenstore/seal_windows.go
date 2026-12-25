package tokenstore

import (
	"bytes"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
)

func systemSealer(keychain.Opener) Sealer { return accountSealer{} }

// accountSealer encrypts with Windows' own data protection (DPAPI), which keeps the key: only
// this Windows account on this machine can decrypt it. The header goes in as its extra
// entropy, so nothing else that was encrypted for the account passes for a sign-in file.
type accountSealer struct{}

func (accountSealer) Seal(data, header []byte) ([]byte, error) {
	sealed, err := protect(data, header)
	if err != nil {
		return nil, refused("encrypt", err)
	}
	return sealed, nil
}

func (accountSealer) Open(sealed, header []byte) ([]byte, bool, error) {
	data, err := unprotect(sealed, header)
	if err == nil {
		return data, true, nil
	}
	// Windows has many answers to bytes that are damaged, or that another account encrypted,
	// and they can be about anything. So it is asked about bytes that are neither: when those
	// come back, it is this file that is wrong, and when they do not, it is Windows.
	sample, works := protect(header, header)
	if works == nil {
		_, works = unprotect(sample, header)
	}
	if works != nil {
		return nil, false, refused("decrypt", works)
	}
	return nil, false, nil
}

func protect(data, header []byte) ([]byte, error) {
	var out windows.DataBlob
	err := windows.CryptProtectData(blobOf(data), nil, blobOf(header), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	return taken(out), err
}

func unprotect(sealed, header []byte) ([]byte, error) {
	var out windows.DataBlob
	err := windows.CryptUnprotectData(blobOf(sealed), nil, blobOf(header), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	return taken(out), err
}

func blobOf(data []byte) *windows.DataBlob {
	return &windows.DataBlob{Size: uint32(len(data)), Data: unsafe.SliceData(data)}
}

// taken is a copy of what Windows gave, which is then cleared and freed.
func taken(blob windows.DataBlob) []byte {
	if blob.Data == nil {
		return nil
	}
	given := unsafe.Slice(blob.Data, blob.Size)
	data := bytes.Clone(given)
	clear(given) // what is freed is not cleared
	_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(blob.Data)))
	return data
}

func refused(action string, err error) error {
	return errs.Authf("Windows cannot %s the sign-in for your account: %v", action, err).
		WithHint("it needs a normal sign-in to Windows, which a service or an SSH session may not have: there, %s", instead)
}
