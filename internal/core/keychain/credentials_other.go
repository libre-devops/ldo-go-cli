//go:build !windows

package keychain

import "errors"

// systemCredentials are Credential Manager's, which only Windows has.
type systemCredentials struct{}

var errNotWindows = errors.New("only Windows has it")

func (systemCredentials) Read(string) ([]byte, bool, error)  { return nil, false, errNotWindows }
func (systemCredentials) Write(string, string, []byte) error { return errNotWindows }
func (systemCredentials) Delete(string) (bool, error)        { return false, errNotWindows }
func (systemCredentials) Turn(string) func()                 { return func() {} }
func (systemCredentials) Settle()                            {}
