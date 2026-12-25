package keychain

import (
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

// Credentials are Windows Credential Manager's calls for a generic credential. The real ones
// are in credentials_windows.go.
type Credentials interface {
	// Read is the bytes kept under target, and whether there is such a credential.
	Read(target string) ([]byte, bool, error)
	// Write keeps blob under target, replacing what was there.
	Write(target, user string, blob []byte) error
	// Delete removes target: true when there was one.
	Delete(target string) (bool, error)
	// Turn waits for whoever holds the lock called name, and holds it until release is called.
	Turn(name string) (release func())
	// Settle waits until a read shows what is kept, and not what a program was just told.
	Settle()
}

const (
	windowsTitle = "Windows Credential Manager"
	windowsLimit = 2560 // CRED_MAX_CREDENTIAL_BLOB_SIZE
)

// credentialManager keeps generic credentials called <service>:<name>. The secret is UTF-16, as
// Windows' own tools write it, so one added by hand in Credential Manager, or with cmdkey,
// is read as well.
//
// Windows mixes up credentials that several programs change at the same moment, whichever
// credentials they are: one that was saved can be gone, and one that was removed back, and a
// program that looks at once is told that all is well. Of those that six programs saved at once,
// 3 in 100 were lost, and of those they removed, 14 in 100 (Windows 11 build 26300, and Windows
// Server 2022 and 2025 do it too). So the tools that share these entries take turns to change them,
// and as no other program does, each change is looked at once Windows has settled, and made again
// when it is not there.
type credentialManager struct {
	api     Credentials
	service string
	hint    string
}

func newWindows(options Options) Store {
	api := options.Credentials
	if api == nil {
		api = systemCredentials{}
	}
	kept := &credentialManager{api: api, service: options.Service, hint: "it needs a normal sign-in to Windows, which a " +
		"service or an SSH session may not have: there, " + options.Instead}
	return &store{kept: kept, title: windowsTitle, limit: windowsLimit, utf16: true, again: 4}
}

func (w *credentialManager) target(name string) string { return w.service + ":" + name }

func (w *credentialManager) read(name string) ([]byte, bool, error) {
	data, found, err := w.api.Read(w.target(name))
	return data, found, w.refused("read", err)
}

func (w *credentialManager) write(name string, data []byte) error {
	return w.refused("write to", w.api.Write(w.target(name), name, data))
}

func (w *credentialManager) remove(name string) (bool, error) {
	removed, err := w.api.Delete(w.target(name))
	return removed, w.refused("write to", err)
}

func (w *credentialManager) turn() func() { return w.api.Turn(`Local\` + w.service + "-keychain") }

func (w *credentialManager) readBack(name string) ([]byte, bool, error) {
	w.api.Settle()
	return w.read(name)
}

func (w *credentialManager) refused(action string, err error) error {
	if err == nil {
		return nil
	}
	return errs.Authf("cannot %s %s: %v", action, windowsTitle, err).WithHint("%s", w.hint)
}
